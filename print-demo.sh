#!/bin/bash
# print-demo.sh — Print a demo receipt to both Docket and your real printer

set -e

RECEIPT_FILE="${1:-demo-receipt.txt}"
FAST_FILE="${2:-/tmp/fast-receipt.bin}"
PRINTER_NAME="${3:-}"

if [ ! -f "$RECEIPT_FILE" ]; then
    echo "Error: Receipt file not found: $RECEIPT_FILE"
    echo "Usage: $0 [receipt-file] [fast-file] [printer-name]"
    exit 1
fi

echo "=== Docket Demo Print ==="
echo "Receipt: $RECEIPT_FILE"
echo "Receipt file: $FAST_FILE"

echo "[1/2] Sending receipt to Docket..."
cp "$RECEIPT_FILE" "$FAST_FILE"
echo "Done. Docket will detect the file change and process it."

echo ""
echo "[2/2] Printing to physical printer..."
if [ -n "$PRINTER_NAME" ]; then
    lp -d "$PRINTER_NAME" "$RECEIPT_FILE"
    echo "Sent to printer: $PRINTER_NAME"
else
    if lpstat -d > /dev/null 2>&1; then
        lp "$RECEIPT_FILE"
        echo "Sent to default CUPS printer."
    else
        echo "No CUPS printer found. Install your Epson in CUPS: http://localhost:631/admin"
        echo "Or specify: $0 receipt.txt /tmp/fast.bin YOUR_PRINTER"
    fi
fi

echo ""
echo "Check the Docket GUI at http://localhost:3000"
