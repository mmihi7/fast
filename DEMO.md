# Docket — Demo with Real Epson Inkjet Printer

## Quick Demo (File Mode — 2 minutes)

### 1. Start everything

```bash
cd ~/Documents/Tabeza-Local/faster

# Start mock cloud
./bin/mock-cloud :8081 &

# Start Docket in FILE mode
./bin/fast -config demo-file-config.json -admin 127.0.0.1:8082 -gui 0.0.0.0:3000 &
```

### 2. Print the demo receipt

```bash
./print-demo.sh
```

You get:
- A physical print from your Epson
- The receipt captured in the Docket GUI at http://localhost:3000

### 3. View on your phone

```bash
ip addr show | grep "inet " | grep -v 127.0.0.1
# e.g. 192.168.1.45
```

On your phone (same WiFi): `http://192.168.1.45:3000`

---

## How It Works

```
./print-demo.sh
    |
    ├──> Copies receipt to /tmp/fast-receipt.bin
    |    └──> Docket (file mode) detects → parses → queues → syncs
    |        └──> GUI at http://localhost:3000
    |
    └──> Calls `lp` → CUPS → Epson inkjet → paper
```

---

## Production: CUPS Backend

For real venues, install the CUPS backend so Docket captures automatically:

```bash
sudo cp fast-cups-backend /usr/lib/cups/backend/fast-capture
sudo chmod 755 /usr/lib/cups/backend/fast-capture
sudo lpadmin -p FastCapture -E -v fast-capture:/dev/null -m raw
sudo lpadmin -d FastCapture
```

Now every print job is captured before reaching the printer.
