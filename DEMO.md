# Docket — Demo with Real Epson Inkjet Printer

## Quick Demo (File Mode — 2 minutes)

### 1. Start everything

```bash
cd ~/Documents/Tabeza-Local/faster

# Start mock cloud
./bin/mock-cloud :8081 &

# Start Docket in FILE mode
./bin/docket -config demo-file-config.json -admin 127.0.0.1:8082 -gui 0.0.0.0:3000 &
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

## Production: a CUPS inkjet (Epson L3210 and similar)

A POS that prints straight to a CUPS inkjet by queue name bypasses Docket, so
Tabeza sees nothing. Raw ESC/P2 text sent through the vendor driver can also
come out blank. Use `scripts/install-docket-cups.sh` to put Docket in front of
the existing queue and print through a real driver queue:

```bash
cd fast
sudo bash scripts/install-docket-cups.sh ./bin/docket
```

The resulting path is:

```
POS -> Tabeza-Docket / L3210 (raw) -> Docket :9101 -> bridge :9102 -> Epson (vendor driver)
```

`Tabeza-Docket` and `L3210` both point at Docket, so either queue captures. Staff
printing from an app should choose **Tabeza-Docket**; `Epson` and `L3210-Series`
are the direct queues and bypass Docket.

The installer sets `cups_queue` to `Epson` so the agent's heartbeat reports the
real printer state. Without that, the status check asks CUPS about `L3210` or
`Tabeza-Docket` — queues that always accept jobs — and a disconnected printer
looks connected.

The bridge renders text/ESC/P2/ESC/POS and PDF/PostScript/image jobs to a PDF
page before printing. The Epson L3210 driver prints blank when it receives a
PNG directly (`imagetoraster`), but prints the same page correctly when it is
wrapped in PDF. Follow `/run/docket/bridge.log` and `http://localhost:3000`
when testing.

The old `fast-cups-backend` is retired: it copied jobs to a spool directory but
never fed Docket, and forwarding to the default queue could recurse into the
capture queue itself.
