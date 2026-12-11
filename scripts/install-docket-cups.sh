#!/usr/bin/env bash
# Install Docket in front of a local CUPS inkjet (Epson L3210 and similar).
#
# Why this exists
# ---------------
# A POS that prints to a CUPS inkjet by name bypasses Docket, so Tabeza sees
# nothing, and raw ESC/P2 text sent through the vendor driver can print blank.
# This script makes the existing queue go through Docket, and gives the bridge
# a real queue to print on:
#
#   POS -> L3210 (raw) -> Docket :9101 -> bridge :9102 -> Epson (real driver)
#
# Run as root, from the fast/ directory, after building the agent:
#   sudo bash scripts/install-docket-cups.sh ./bin/fast
#
# Revert with:
#   sudo lpadmin -p L3210 -E -v "usb://..." -m "<original ppd>"
#   sudo rm -rf /etc/systemd/system/docket-cups-bridge.service.d
#   sudo systemctl daemon-reload && sudo systemctl restart docket-cups-bridge fast
set -euo pipefail

if [ "$(id -u)" -ne 0 ]; then
  echo "Run this script with sudo/root." >&2
  exit 1
fi

BIN="${1:-./bin/fast}"
BRIDGE_SRC="$(cd "$(dirname "$0")" && pwd)/docket-cups-bridge.sh"
CONFIG="${DOCKET_CONFIG:-/etc/fast/config.json}"

[ -f "$BIN" ] || { echo "Docket binary not found: $BIN" >&2; exit 1; }
[ -f "$BRIDGE_SRC" ] || { echo "Bridge script not found: $BRIDGE_SRC" >&2; exit 1; }
[ -f "$CONFIG" ] || { echo "Docket config not found: $CONFIG" >&2; exit 1; }

echo "==> Installing Docket binary and CUPS bridge"
install -m 0755 "$BIN" /usr/local/bin/fast
install -m 0755 "$BRIDGE_SRC" /usr/local/bin/docket-cups-bridge.sh

# ── 1. Keep the real driver on a separate queue ──────────────────────────────
if lpstat -v Epson >/dev/null 2>&1; then
  echo "==> Real printer queue 'Epson' already exists"
else
  echo "==> Creating real printer queue 'Epson'"
  URI="$(lpstat -v L3210 2>/dev/null | sed -n 's/^device for L3210: //p')"
  if [ -z "$URI" ]; then
    echo "Could not read the L3210 device URI. Create a queue named Epson" >&2
    echo "pointing at the printer, then re-run this script." >&2
    exit 1
  fi
  PPD=""
  for q in L3210 L3210-Series Epson; do
    if [ -f "/etc/cups/ppd/$q.ppd" ]; then PPD="/etc/cups/ppd/$q.ppd"; break; fi
  done
  if [ -z "$PPD" ]; then
    echo "Could not find the L3210 PPD. Re-add the printer in CUPS, then re-run." >&2
    exit 1
  fi
  lpadmin -p Epson -E -v "$URI" -P "$PPD"
fi

# ── 2. Point the POS-facing queue at Docket ──────────────────────────────────
echo "==> Pointing L3210 at Docket (:9101)"
lpadmin -p L3210 -E -v socket://127.0.0.1:9101 -m raw

# A clearly named queue for staff to choose in print dialogs. Scope/desk apps
# cannot be relied on to pick a queue called "L3210".
if ! lpstat -v Tabeza-Docket >/dev/null 2>&1; then
  echo "==> Creating staff-facing queue 'Tabeza-Docket'"
  lpadmin -p Tabeza-Docket -E -v socket://127.0.0.1:9101 -m raw
fi

# ── 3. Tell the bridge which real queue to print on ──────────────────────────
echo "==> Configuring the Docket CUPS bridge"
mkdir -p /etc/systemd/system/docket-cups-bridge.service.d
cat > /etc/systemd/system/docket-cups-bridge.service.d/queue.conf <<'EOF'
[Service]
Environment=DOCKET_PRINTER_QUEUE=Epson
Environment=DOCKET_BRIDGE_LOG=/run/docket/bridge.log
EOF

# ── 4. Docket forwards to the bridge ────────────────────────────────────────
echo "==> Setting Docket printer address to the bridge (:9102)"
python3 - "$CONFIG" <<'PY'
import json, sys
path = sys.argv[1]
with open(path) as f:
    cfg = json.load(f)
cfg['printer_addr'] = '127.0.0.1:9102'
# The real driver queue, not the capture queue. Without this, printer-check
# asks CUPS about Tabeza-Docket (which is always "ready") and reports a
# disconnected printer as connected.
cfg['cups_queue'] = 'Epson'
with open(path, 'w') as f:
    json.dump(cfg, f, indent=2)
    f.write('\n')
PY
chown fast:fast "$CONFIG" 2>/dev/null || true
chmod 600 "$CONFIG" 2>/dev/null || true

# ── 5. Restart ──────────────────────────────────────────────────────────────
systemctl daemon-reload
systemctl reset-failed docket-cups-bridge 2>/dev/null || true
systemctl restart docket-cups-bridge
systemctl restart fast
lpadmin -d Tabeza-Docket 2>/dev/null || true

echo
echo "==> Done"
lpstat -v L3210 Epson 2>/dev/null || true
echo
echo "Print a receipt from the POS. It should print and appear at"
echo "http://localhost:3000 within a few seconds."
echo "Bridge log: /run/docket/bridge.log"
