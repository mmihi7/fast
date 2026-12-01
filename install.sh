#!/bin/bash
set -e

echo "=== Docket Agent Installer ==="

BINARY_PATH="${1:-./bin/fast}"
CONFIG_PATH="${2:-./config.json}"

if [ ! -f "$BINARY_PATH" ]; then
    echo "Error: Binary not found at $BINARY_PATH"
    echo "Usage: $0 <path-to-fast-binary> [path-to-config.json]"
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

if [ -f "fast.service" ]; then
    cp fast.service /etc/systemd/system/
    systemctl daemon-reload
    systemctl enable fast
    echo "Service installed. Start with: systemctl start fast"
fi

echo "Docket installed successfully."
