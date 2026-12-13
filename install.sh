#!/bin/bash
set -e

echo "=== Docket Agent Installer ==="

BINARY_PATH="${1:-./bin/fast}"
CONFIG_PATH="${2:-./config.json}"

if [ ! -f "$BINARY_PATH" ]; then
    echo "Error: Binary not found at $BINARY_PATH"
    echo "Usage: $0 <path-to-docket-binary> [path-to-config.json]"
    exit 1
fi

cp "$BINARY_PATH" /usr/local/bin/fast
chmod +x /usr/local/bin/fast

mkdir -p /etc/fast
mkdir -p /var/lib/fast

if [ -f "$CONFIG_PATH" ]; then
    cp "$CONFIG_PATH" /etc/fast/config.json
    chmod 600 /etc/fast/config.json
fi

useradd -r -s /bin/false fast 2>/dev/null || true
chown -R fast:fast /var/lib/fast
chmod 700 /var/lib/fast
# The admin API writes updated config back to /etc/fast/config.json, so the
# service user must own that directory too.
chown -R fast:fast /etc/fast

ln -sfn /etc/fast /etc/docket
ln -sfn /var/lib/fast /var/lib/docket
ln -sf /usr/local/bin/fast /usr/local/bin/docket

if [ -f "fast.service" ]; then
    cp fast.service /etc/systemd/system/
    ln -sf /etc/systemd/system/fast.service /etc/systemd/system/docket.service
    systemctl daemon-reload
    systemctl enable fast
    echo "Service installed. Start with: systemctl start docket"
fi

echo "Docket installed successfully."
echo ""
echo "To connect this computer to its venue, start the service and open"
echo "  http://localhost:3000/setup"
echo "in a browser on this computer, then enter the code from Tabeza."
