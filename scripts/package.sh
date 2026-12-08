#!/usr/bin/env bash
# Build downloadable Docket install packages.
#
# Produces, under dist/:
#   Linux   fast_<ver>_amd64.deb | _arm64.deb      (dpkg install — recommended)
#           fast-<ver>-x86_64.AppImage            (portable, single file)
#           fast-linux-amd64.tar.gz | -arm64.tar.gz (raw fallback)
#   Windows fast-windows-amd64.zip | -arm64.zip
#
# Docket uses modernc.org/sqlite (pure Go), so CGO_ENABLED=0 cross-compiles
# cleanly: static Linux binaries (no glibc) and native Windows binaries from one
# Linux checkout — no mingw, no CGO toolchain required.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-0.1.0}"
DIST="$ROOT/dist"
STAGE="$DIST/.stage"
APPIMAGETOOL="${APPIMAGETOOL:-/tmp/appimagetool}"

rm -rf "$DIST"
mkdir -p "$STAGE"

echo "Building Docket $VERSION"

ldflags() { echo "-s -w -X main.version=$VERSION"; }

build_binary() {
  local os="$1" arch="$2" out="$3"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -ldflags "$(ldflags)" -o "$out" "$ROOT/cmd/fast"
}

build_relay_binary() {
  local os="$1" arch="$2" out="$3"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -ldflags "$(ldflags)" -o "$out" "$ROOT/cmd/fast-relay"
}

# --------------------------------------------------------------------------
# Icon (used by AppImage + .deb)
# --------------------------------------------------------------------------
make_icon() {
  local out="$1"
  convert -size 256x256 xc:'#0f172a' \
    -fill '#38bdf8' -draw 'roundrectangle 48,24 208,232 16,16' \
    -fill '#0f172a' -draw 'line 80,72 176,72 line 80,104 176,104 line 80,136 176,136 line 80,168 140,168' \
    "$out"
}

# --------------------------------------------------------------------------
# Windows
# --------------------------------------------------------------------------
package_windows() {
  local arch="$1"
  local dir="$STAGE/windows-$arch/docket"
  mkdir -p "$dir"
  build_binary windows "$arch" "$dir/docket.exe"
  cp "$ROOT/install.ps1" "$dir/"
  cat > "$dir/config.json" <<'CFG'
{
  "bar_id": "venue-123",
  "api_key": "",
  "cloud_endpoint": "https://tabeza.co.ke/api/printer/relay",
  "online_parse_enabled": false,
  "capture_mode": "tcp",
  "listen_addr": ":9100",
  "printer_addr": "192.168.1.100:9100",
  "printer_type": "thermal",
  "printer_code_page": "windows-1252",
  "db_path": "C:\\ProgramData\\Docket\\docket.db",
  "template_dir": "C:\\ProgramData\\Docket\\templates"
}
CFG
  cp "$ROOT/README.md" "$dir/README.txt"
  ( cd "$STAGE/windows-$arch" && zip -qr "$DIST/docket-windows-$arch.zip" docket )
}

# --------------------------------------------------------------------------
# Linux .deb
# --------------------------------------------------------------------------
package_deb() {
  local arch="$1"
  local pkg="$STAGE/deb-$arch"
  local bindir="$pkg/usr/local/bin"
  mkdir -p "$bindir" "$pkg/etc/fast" "$pkg/lib/systemd/system" "$pkg/DEBIAN"

  build_binary linux "$arch" "$bindir/fast"
  cat > "$pkg/etc/fast/config.json" <<'CFG'
{
  "bar_id": "venue-123",
  "api_key": "",
  "cloud_endpoint": "https://tabeza.co.ke/api/printer/relay",
  "online_parse_enabled": false,
  "capture_mode": "tcp",
  "listen_addr": ":9100",
  "printer_addr": "192.168.1.100:9100",
  "printer_type": "thermal",
  "printer_code_page": "windows-1252",
  "db_path": "/var/lib/docket/docket.db",
  "template_dir": "/var/lib/docket/templates"
}
CFG
  chmod 0644 "$pkg/etc/fast/config.json"
  cp "$ROOT/fast.service" "$pkg/lib/systemd/system/fast.service"

  cat > "$pkg/DEBIAN/control" <<EOF
Package: docket
Version: $VERSION
Section: utils
Priority: optional
Architecture: $arch
Maintainer: Tabeza <support@tabeza.co.ke>
Homepage: https://tabeza.co.ke
Description: Docket receipt capture agent
 Captures POS printer traffic locally, parses receipts, and syncs structured
 data to the venue's Tabeza dashboard. Runs as a systemd service.
EOF

  cat > "$pkg/DEBIAN/postinst" <<'EOF'
#!/bin/sh
set -e
useradd -r -s /bin/false fast 2>/dev/null || true
mkdir -p /var/lib/fast
chown -R fast:fast /var/lib/fast
chmod 700 /var/lib/fast
chown -R fast:fast /etc/fast
# Docket-facing aliases: the product is Docket even though the service and
# binary keep the compatibility name "fast".
ln -sfn /etc/fast /etc/docket
ln -sfn /var/lib/fast /var/lib/docket
ln -sf /usr/local/bin/fast /usr/local/bin/docket
if command -v systemctl >/dev/null 2>&1; then
  ln -sf /lib/systemd/system/fast.service /lib/systemd/system/docket.service 2>/dev/null || true
  systemctl daemon-reload >/dev/null 2>&1 || true
  systemctl enable fast >/dev/null 2>&1 || true
fi
exit 0
EOF

  cat > "$pkg/DEBIAN/prerm" <<'EOF'
#!/bin/sh
set -e
if command -v systemctl >/dev/null 2>&1; then
  systemctl disable --now fast >/dev/null 2>&1 || true
fi
exit 0
EOF

  cat > "$pkg/DEBIAN/postrm" <<'EOF'
#!/bin/sh
set -e
rm -f /usr/local/bin/docket /lib/systemd/system/docket.service
if [ -L /etc/docket ]; then rm -f /etc/docket; fi
if [ -L /var/lib/docket ]; then rm -f /var/lib/docket; fi
if command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload >/dev/null 2>&1 || true
fi
exit 0
EOF

  printf '/etc/fast/config.json\n' > "$pkg/DEBIAN/conffiles"
  chmod 0755 "$pkg/DEBIAN/postinst" "$pkg/DEBIAN/prerm" "$pkg/DEBIAN/postrm" "$bindir/fast"

  dpkg-deb --root-owner-group --build "$pkg" "$DIST/docket-linux-${arch}.deb" >/dev/null
}

# --------------------------------------------------------------------------
# Linux AppImage (amd64 only — appimagetool runtime is host-arch)
# --------------------------------------------------------------------------
package_appimage() {
  if [ ! -x "$APPIMAGETOOL" ]; then
    echo "  skip AppImage: appimagetool not found at $APPIMAGETOOL"
    return 0
  fi
  local appdir="$STAGE/appimage"
  local desktop_id="co.ke.tabeza.fast"
  rm -rf "$appdir"
  mkdir -p "$appdir/usr/bin" "$appdir/usr/share/applications" \
           "$appdir/usr/share/metainfo" \
           "$appdir/usr/share/icons/hicolor/256x256/apps"

  build_binary linux amd64 "$appdir/usr/bin/fast"
  make_icon "$appdir/fast.png"
  cp "$appdir/fast.png" "$appdir/usr/share/icons/hicolor/256x256/apps/fast.png"

  cat > "$appdir/usr/share/applications/$desktop_id.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=Docket Receipt Agent
Comment=POS receipt capture agent
Exec=AppRun
Icon=fast
Categories=Utility;Office;
Terminal=false
EOF
  cp "$appdir/usr/share/applications/$desktop_id.desktop" "$appdir/$desktop_id.desktop"
  cp "$ROOT/co.ke.tabeza.fast.appdata.xml" "$appdir/usr/share/metainfo/$desktop_id.appdata.xml"

  cat > "$appdir/AppRun" <<'EOF'
#!/bin/sh
HERE="$(dirname "$(readlink -f "$0")")"
CONFIG_DIR="$HOME/.config/fast"
DATA_DIR="$HOME/.local/share/fast"
mkdir -p "$CONFIG_DIR" "$DATA_DIR"
if [ ! -f "$CONFIG_DIR/config.json" ]; then
  cat > "$CONFIG_DIR/config.json" <<CFG
{
  "bar_id": "venue-123",
  "api_key": "",
  "cloud_endpoint": "https://tabeza.co.ke/api/printer/relay",
  "online_parse_enabled": false,
  "capture_mode": "file",
  "file_path": "$DATA_DIR/receipt.bin",
  "printer_type": "thermal",
  "printer_code_page": "windows-1252",
  "db_path": "$DATA_DIR/fast.db"
}
CFG
fi
( sleep 2; command -v xdg-open >/dev/null 2>&1 && xdg-open http://127.0.0.1:3000 ) &
exec "$HERE/usr/bin/fast" -config "$CONFIG_DIR/config.json" -gui "127.0.0.1:3000"
EOF
  chmod +x "$appdir/AppRun"

  ARCH=x86_64 APPIMAGE_EXTRACT_AND_RUN=1 "$APPIMAGETOOL" "$appdir" \
    "$DIST/docket-linux-x86_64.AppImage" >/dev/null
}

# --------------------------------------------------------------------------
# Linux raw tarball
# --------------------------------------------------------------------------
package_tarball() {
  local arch="$1"
  local dir="$STAGE/tar-$arch/fast"
  mkdir -p "$dir"
  build_binary linux "$arch" "$dir/fast"
  cp "$ROOT/install.sh" "$dir/"
  cp "$ROOT/fast.service" "$dir/"
  cat > "$dir/config.json" <<'CFG'
{
  "bar_id": "venue-123",
  "api_key": "",
  "cloud_endpoint": "https://tabeza.co.ke/api/printer/relay",
  "online_parse_enabled": false,
  "capture_mode": "tcp",
  "listen_addr": ":9100",
  "printer_addr": "192.168.1.100:9100",
  "printer_type": "thermal",
  "printer_code_page": "windows-1252",
  "db_path": "/var/lib/docket/docket.db",
  "template_dir": "/var/lib/docket/templates"
}
CFG
  cp "$ROOT/README.md" "$dir/README.txt"
  chmod +x "$dir/fast" "$dir/install.sh"
  tar -czf "$DIST/docket-linux-$arch.tar.gz" -C "$STAGE/tar-$arch" fast
}

# --------------------------------------------------------------------------
# Relay (hosted service): tarball + deb
# --------------------------------------------------------------------------
package_relay_tarball() {
  local arch="$1"
  local dir="$STAGE/relay-tar-$arch/fast-relay"
  mkdir -p "$dir"
  build_relay_binary linux "$arch" "$dir/fast-relay"
  cp "$ROOT/fast-relay.service" "$dir/"
  cp "$ROOT/Dockerfile.relay" "$dir/"
  cp "$ROOT/README.md" "$dir/README.txt"
  chmod +x "$dir/fast-relay"
  tar -czf "$DIST/fast-relay-linux-$arch.tar.gz" -C "$STAGE/relay-tar-$arch" fast-relay
}

package_relay_deb() {
  local arch="$1"
  local pkg="$STAGE/relay-deb-$arch"
  local bindir="$pkg/usr/local/bin"
  mkdir -p "$bindir" "$pkg/lib/systemd/system" "$pkg/DEBIAN"

  build_relay_binary linux "$arch" "$bindir/fast-relay"
  cp "$ROOT/fast-relay.service" "$pkg/lib/systemd/system/fast-relay.service"

  cat > "$pkg/DEBIAN/control" <<EOF
Package: fast-relay
Version: $VERSION
Section: utils
Priority: optional
Architecture: $arch
Maintainer: Tabeza <support@tabeza.co.ke>
Homepage: https://tabeza.co.ke
Description: Docket receipt relay
 Minimal hosted service that coordinates venue sessions, connected-customer
 presence, and generic receipt transfer for non-Tabeza venues.
EOF

  cat > "$pkg/DEBIAN/postinst" <<'EOF'
#!/bin/sh
set -e
useradd -r -s /bin/false fast-relay 2>/dev/null || true
mkdir -p /var/lib/fast-relay
chown -R fast-relay:fast-relay /var/lib/fast-relay
chmod 700 /var/lib/fast-relay
exit 0
EOF

  cat > "$pkg/DEBIAN/prerm" <<'EOF'
#!/bin/sh
set -e
if command -v systemctl >/dev/null 2>&1; then
  systemctl disable --now fast-relay >/dev/null 2>&1 || true
fi
exit 0
EOF

  chmod 0755 "$pkg/DEBIAN/postinst" "$pkg/DEBIAN/prerm" "$bindir/fast-relay"
  dpkg-deb --root-owner-group --build "$pkg" "$DIST/fast-relay_${VERSION}_${arch}.deb" >/dev/null
}

# --------------------------------------------------------------------------
# Run everything
# --------------------------------------------------------------------------
package_windows amd64
package_windows arm64
package_deb amd64
package_deb arm64
package_tarball amd64
package_tarball arm64
package_appimage
package_relay_tarball amd64
package_relay_tarball arm64
package_relay_deb amd64
package_relay_deb arm64

rm -rf "$STAGE"

echo
echo "Packages written to $DIST:"
ls -lh "$DIST"
