#!/bin/bash
# Docket Agent installer (Linux).
#
# Docket is the primary identity everywhere: binary /usr/local/bin/docket,
# config /etc/docket/config.json, state /var/lib/docket, user docket, unit
# docket.service. The legacy `fast` names stay only as compatibility aliases
# (symlinks) so an existing install keeps working.
#
# Usage: sudo ./install.sh [path-to-docket-binary] [path-to-config.json]
set -e

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
BINARY_PATH="${1:-$SCRIPT_DIR/bin/docket}"
CONFIG_PATH="${2:-$SCRIPT_DIR/config.json}"
UNIT_SRC="$SCRIPT_DIR/docket.service"

if [ ! -f "$BINARY_PATH" ]; then
    echo "Error: Binary not found at $BINARY_PATH"
    echo "Usage: $0 <path-to-docket-binary> [path-to-config.json]"
    exit 1
fi

# Remember whether the old unit is running so we can hand the service over
# cleanly at the end (brief restart, same data/config).
WAS_ACTIVE=""
if command -v systemctl >/dev/null 2>&1; then
    if systemctl is-active --quiet fast.service 2>/dev/null || systemctl is-active --quiet docket.service 2>/dev/null; then
        WAS_ACTIVE="yes"
    fi
fi

echo "=== Docket Agent Installer ==="

# ── Migrate legacy fast-primary layout to Docket-primary ─────────────────────
# 1. Config dir: /etc/fast -> /etc/docket
if [ -L /etc/docket ]; then
    rm -f /etc/docket
fi
if [ -d /etc/fast ] && [ ! -L /etc/fast ]; then
    if [ ! -e /etc/docket ]; then
        mv /etc/fast /etc/docket
    else
        [ -f /etc/fast/config.json ] && [ ! -f /etc/docket/config.json ] \
            && cp -a /etc/fast/config.json /etc/docket/config.json
        rm -rf /etc/fast
    fi
fi
mkdir -p /etc/docket
ln -sfn /etc/docket /etc/fast          # legacy alias

# 2. State dir: /var/lib/fast -> /var/lib/docket
if [ -L /var/lib/docket ]; then
    rm -f /var/lib/docket
fi
if [ -d /var/lib/fast ] && [ ! -L /var/lib/fast ]; then
    if [ ! -e /var/lib/docket ]; then
        mv /var/lib/fast /var/lib/docket
    else
        rm -rf /var/lib/fast
    fi
fi
mkdir -p /var/lib/docket
ln -sfn /var/lib/docket /var/lib/fast  # legacy alias

# ── Service user ─────────────────────────────────────────────────────────────
groupadd -r docket 2>/dev/null || true
useradd -r -s /bin/false -g docket docket 2>/dev/null || true

# ── Binary (Docket primary, legacy `fast` symlink kept) ──────────────────────
install -m 0755 "$BINARY_PATH" /usr/local/bin/docket
ln -sfn /usr/local/bin/docket /usr/local/bin/fast

# ── Config (never overwrite an existing venue config) ────────────────────────
if [ ! -f /etc/docket/config.json ] && [ -f "$CONFIG_PATH" ]; then
    cp "$CONFIG_PATH" /etc/docket/config.json
    chmod 600 /etc/docket/config.json
    echo "Config installed at /etc/docket/config.json"
elif [ -f /etc/docket/config.json ]; then
    echo "Existing config kept at /etc/docket/config.json"
fi

# ── Ownership ────────────────────────────────────────────────────────────────
chown -R docket:docket /var/lib/docket /etc/docket
chmod 700 /var/lib/docket
# The admin API writes updated config back to /etc/docket/config.json, so the
# service user must own that directory too.
chmod 750 /etc/docket

# ── Systemd unit (Docket primary, legacy fast.service alias) ─────────────────
if [ -f "$UNIT_SRC" ] && command -v systemctl >/dev/null 2>&1; then
    # Brief handoff: stop the old unit while the legacy unit file still exists,
    # swap in docket.service, then bring it straight back on the same data.
    if [ "$WAS_ACTIVE" = "yes" ]; then
        systemctl stop fast.service 2>/dev/null || true
        systemctl stop docket.service 2>/dev/null || true
    fi
    install -m 0644 "$UNIT_SRC" /etc/systemd/system/docket.service
    rm -f /etc/systemd/system/fast.service
    ln -s docket.service /etc/systemd/system/fast.service
    systemctl daemon-reload
    systemctl enable docket.service
    if [ "$WAS_ACTIVE" = "yes" ]; then
        systemctl start docket.service || true
    fi
    echo "Service installed: docket.service (alias fast.service)"
else
    echo "Service unit not installed (systemctl unavailable or $UNIT_SRC missing)."
fi

echo "Docket installed successfully."
echo ""
echo "To connect this computer to its venue, open"
echo "  http://localhost:3000/setup"
echo "in a browser on this computer, then enter the code from Tabeza."
