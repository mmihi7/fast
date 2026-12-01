# Docket — Receipt Capture Agent

Docket is a local network agent that captures receipt data from POS printer traffic, itemises it locally, and delivers structured JSON to the venue's tabeza-staff dashboard — without any cooperation from the POS vendor.

It runs beside the till, not as one: any POS that prints, works. The same agent serves hospitality venues and multi-till supermarkets.

> Repo name and Go module stay `fast`; the `"fast"` wire identifier stays for compatibility. The product is Docket. See *Brand & Naming* in the workspace `AGENTS.md`.

## Features

- **Multiple capture modes**: TCP proxy, USB device, serial port, or file-based (for testing)
- **Multi-protocol support**: ESC/POS (thermal) and ESC/P2 (Epson inkjet)
- **Offline-first**: SQLite WAL-mode queue with automatic sync to tabeza-staff
- **Deterministic parsing**: a template engine for known POS formats, plus an install-time enrolment step for new ones — **no model, no runtime, no weights on the box**
- **Honest learning state**: an unparsed format is queued and shown as *learning*, never guessed
- **Web GUI**: Built-in receipt viewer at `http://host:3000`
- **Zero POS cooperation**: Works at the network/device layer

## Architecture

- **Network Interceptor**: TCP proxy that tees printer traffic without breaking the print path (or capture-only, when no printer address is set)
- **USB/Serial/File Interceptor**: Reads from raw devices or files
- **Textifier**: Converts ESC/POS or ESC/P2 bytes to plain text
- **Parser**: Deterministic template engine over a structural format key, with server-side parsing for unseen formats
- **Local Queue**: SQLite-based durable offline-first queue
- **Sync Worker**: Batched upload to the venue's tabeza-staff `POST /api/printer/relay` endpoint
- **Admin API**: Local HTTP API for setup, health probes, and observability
- **Web GUI**: Visual receipt browser with search, filter, and detail view
- **mDNS Discovery**: `_docket._tcp` advertisement on the local network

## Data Flow

1. POS sends data to Docket (TCP/USB/Serial/File)
2. Docket forwards to the real printer (paper prints normally)
3. At end-of-job, Docket converts printer bytes → text → structured JSON
4. Result is written to local SQLite queue
5. Sync worker delivers parsed receipt to the venue's tabeza-staff dashboard
6. Receipt appears in the POS Alerts tab for staff to assign to customer tabs

## What Docket Captures

| Field | Source | Description |
|-------|--------|-------------|
| `items[].name, quantity, price, total` | Parsed from receipt | Line items purchased |
| `subtotal` | Parsed from receipt | Sum before tax and levies |
| `tax_amount` | Parsed from receipt | KES monetary amount of tax |
| `tax_type` | Parsed from receipt | e.g. "VAT", "CATERING_LEVY" |
| `tax_pin` | Parsed from receipt | KRA PIN (alphanumeric, e.g. "P051234567X") |
| `levies[]` | Parsed from receipt | Service charges, hotel levies |
| `total` | Parsed from receipt | Final amount paid |
| `receipt_number` | Parsed from receipt | POS receipt/invoice number |
| `date` | Parsed from receipt | Date printed on receipt |
| `vendor_name` | Parsed from receipt | Business name |
| `vendor_address` | Parsed from receipt | Street/building address |
| `vendor_phone` | Parsed from receipt | Contact number |
| `vendor_city` | Parsed from receipt | City/town |

Docket is a pure capture-and-forward agent. It never touches customers, loyalty tiers, points, or tab matching. All customer assignment happens in tabeza-staff.

## Capture Modes

| Mode | Config | Use Case |
|------|--------|----------|
| `tcp` | `listen_addr`, `printer_addr` | Network receipt printers (default) |
| `usb` | `usb_device`, `usb_forward` | USB thermal/inkjet printers |
| `serial` | `serial_port`, `serial_baud` | Serial/COM port printers |
| `file` | `file_path` | Testing with captured dumps |

## Printer Types

| Type | Protocol | Notes |
|------|----------|-------|
| `thermal` | ESC/POS | Standard thermal receipt printers |
| `inkjet` | ESC/P2 | Epson inkjet printers (L-series, etc.) |

## Building

```bash
# Local build
go build ./cmd/fast

# Cross-compile for Linux AMD64
make build-linux

# All targets
make build-linux build-windows build-darwin
```

## Installation (Linux)

Prebuilt packages are in `dist/` (build them with `scripts/package.sh`).

### Debian / Ubuntu (recommended)

```bash
sudo dpkg -i fast_0.1.0_amd64.deb   # or _arm64.deb
sudo systemctl enable --now fast
```

The package installs the binary to `/usr/local/bin/fast`, the config to
`/etc/fast/config.json`, and a `fast.service` systemd unit. It creates the
unprivileged `fast` user and pre-creates `/var/lib/fast`.

### AppImage (portable, no root)

```bash
chmod +x fast-0.1.0-x86_64.AppImage
./fast-0.1.0-x86_64.AppImage
```

Runs as the current user with config/data under `~/.config/fast` and
`~/.local/share/fast`, serves the web viewer on `http://127.0.0.1:3000`, and
opens it automatically. Use this for quick trials; use the `.deb` for a
production venue install (Docket is a system service).

### From source

```bash
# Build
make build

# Install binary, service, and directories
sudo ./install.sh ./bin/fast ./config.json

# Start
sudo systemctl start fast
sudo systemctl enable fast
```

## Installation (Windows)

### Prerequisites
- [NSSM](https://nssm.cc/download) (Non-Sucking Service Manager) — for running Docket as a Windows service
- Administrator privileges for service installation and firewall rules

### Install

```powershell
# Build the Windows binary
make build-windows

# Run the installer (as Administrator)
.\install.ps1 -BinaryPath .\bin\fast-windows-amd64.exe -ConfigPath .\config.json
```

### Manual Install

```cmd
:: Copy binary
mkdir "C:\Program Files\fast"
copy bin\fast-windows-amd64.exe "C:\Program Files\fast\fast.exe"

:: Create config and data directories
mkdir C:\ProgramData\fast

:: Copy config
copy config.json C:\ProgramData\fast\config.json

:: Install as a Windows service
nssm install fast "C:\Program Files\fast\fast.exe" -config "C:\ProgramData\fast\config.json"
nssm set fast AppDirectory "C:\Program Files\fast"
nssm set fast AppStdout "C:\ProgramData\fast\stdout.log"
nssm set fast AppStderr "C:\ProgramData\fast\stderr.log"
nssm set fast Start SERVICE_AUTO_START
nssm start fast

:: Allow GUI port through firewall
netsh advfirewall firewall add rule name="Docket GUI" dir=in action=allow protocol=TCP localport=3000
```

### Uninstall

```cmd
nssm stop fast
nssm remove fast confirm
rmdir /s "C:\Program Files\fast"
rmdir /s C:\ProgramData\fast
```

## Configuration

### Linux
Create `/etc/fast/config.json`:

### Windows
Create `C:\ProgramData\fast\config.json`:

```json
{
  "venue_id": "venue-123",
  "api_key": "your-staff-api-key",
  "cloud_endpoint": "https://tabeza.co.ke/api/printer/relay",
  "online_parse_enabled": true,
  "capture_mode": "tcp",
  "listen_addr": ":9100",
  "printer_addr": "192.168.1.100:9100",
  "usb_device": "/dev/usb/lp0",
  "usb_forward": "",
  "file_path": "/tmp/docket-receipt.bin",
  "serial_port": "/dev/ttyUSB0",
  "serial_baud": 9600,
  "printer_type": "thermal",
  "printer_code_page": "windows-1252",
  "db_path": "/var/lib/fast/fast.db",
  "enrolment": {
    "state": "enrolled",
    "format_key": "v1-...",
    "template_version": 3,
    "samples": 5,
    "learned_at": "2026-12-01T10:00:00Z"
  }
}
```

`cloud_endpoint` should point to the venue's tabeza-staff instance: `https://<venue-domain>/api/printer/relay`.

### USB Mode Example

```json
{
  "capture_mode": "usb",
  "usb_device": "/dev/usb/lp0",
  "usb_forward": "/dev/usb/lp1",
  "printer_type": "thermal",
  "cloud_endpoint": "https://tabeza.co.ke/api/printer/relay"
}
```

### File Mode Example (Testing)

```json
{
  "capture_mode": "file",
  "file_path": "/tmp/test-receipt.bin",
  "printer_type": "inkjet",
  "cloud_endpoint": "https://tabeza.co.ke/api/printer/relay"
}
```

## Receipt Parsing & Format Templates

Docket extracts a structured receipt (items, quantities, totals, receipt number,
date) so it can be delivered to the authenticated customer. Parsing is a ladder,
and **no model runs on the box**:

0. **Install-time enrolment** — `fast enrol` captures a handful of real
   receipts, derives this venue's format key, and stores a small profile. That is
   the only "learning" step, and it stores a template reference, not weights.
1. **Local template engine (free, instant)** — Docket detects the receipt's
   format (item layout + total style) and parses it with the built-in engine.
   Known POS formats never leave the box.
2. **Online parsing (subscription)** — when Docket sees an unknown format and
   `online_parse_enabled` is set, it sends the textified receipt to Tabeza's
   `POST /api/printer/parse`. Tabeza returns the structured fields and stores a
   format *sample*. This is what keeps the binary small: any model work happens
   server-side, once per format.
3. **Shared template library** — Tabeza collects samples per format key. Once
   enough samples validate, the format is *promoted*, so the next venue on the
   same POS format inherits it instantly with zero online calls.

If nothing parses, the receipt is still queued — marked `learning` and sent to
Tabeza with `parsing_state: "learning"` — so staff see the gap instead of a
silently wrong number. See `PARSING.md` for the full model.

### Enrolling a new venue

```bash
# stop the agent first: both need the capture port
fast enrol -config /etc/fast/config.json -samples 5
```

The command prints each captured format, writes `enrolment` into the config, and
tells you whether the venue is `enrolled` or still `learning`.

## Standalone Mode (generic receipts, no Tabeza)

Docket can run **without Tabeza** — a venue captures receipts and hands them to
any walk-in customer over a simple phone app, LocalSend-style. It needs three
pieces:

1. **`fast-relay`** — a small hosted service (this repo, `cmd/fast-relay`) that
   coordinates sessions, presence, and receipt transfer. Serve the customer app
   and venue QR over HTTPS:

   ```bash
   ./fast-relay -addr :8080 -db relay.db -base-url https://relay.yourdomain.com
   ```

2. **Docket in standalone mode** — the venue agent. No `bar_id`; it registers a
   session with the relay and shows a venue screen with a QR + connected
   customers:

   ```json
   {
     "standalone": true,
     "relay_endpoint": "https://relay.yourdomain.com",
     "venue_name": "Acme Bar",
     "capture_mode": "tcp",
     "listen_addr": ":9100",
     "printer_addr": "192.168.1.100:9100",
     "printer_type": "thermal",
     "db_path": "/var/lib/fast/fast.db"
   }
   ```

   The venue screen is at `http://host:3000/standalone`.

3. **The Docket app** (customer PWA) — served by the relay. The customer scans the
   venue QR (or opens `https://relay.yourdomain.com/s/<slug>`), connects, and
   accepts receipts as they are sent.

Flow: customer scans QR → appears in the venue's "Connected customers" list →
venue one-clicks Send → customer Accepts on their phone. Receipts expire end of
day.

## Deployment shapes

One binary, three shapes. Pick the one that matches the site:

| Shape | Runs on | Capture | Typical use |
|---|---|---|---|
| Native installer | the till PC (Windows/Linux) | TCP proxy, USB, serial, file | hospitality venues |
| Store gateway container | one Linux box or VM per store | TCP capture-only | supermarkets, many tills |
| Relay container | Fly/VPS | n/a | standalone mode, no Tabeza |

### Why the venue is not a container

Venue tills run Windows. Docker Desktop there needs WSL2, Hyper-V and admin
rights, cannot pass through USB/serial devices, and has no host networking — so
the agent could neither read the printer nor be discovered on the LAN. Door-to-door
support cost would dwarf any packaging benefit. Use the native binary
(`install.ps1` / `install.sh`).

### Store gateway

One container per store. Tills send a copy of each print job to `:9100` and the
gateway captures without forwarding (`DOCKET_PRINTER_ADDR` empty), because each
till keeps its own printer:

```bash
export DOCKET_BAR_ID=<store-venue-id>     # the store, not the till
export DOCKET_DEVICE_ID=store-01
docker compose --profile gateway up -d
```

`-device-id` identifies the store; tills are distinguished upstream in Tabeza.
For a till whose printer you *do* want to proxy, run the gateway with one
container per till and set `DOCKET_PRINTER_ADDR` to that printer.

### Build and run

```bash
docker build -t docket:dev .
docker buildx build --platform linux/amd64,linux/arm64 -t ghcr.io/tabeza/docket:dev .
```

Images are distroless, non-root, read-only, with `/data` as the only writable
volume. The health check runs `docket -healthcheck`, because distroless has no
shell or `curl`.

### Configuration by environment

Containers are configured with `DOCKET_*` variables; a config file is optional.
`FAST_*` is accepted as a compatibility fallback. Common variables:

| Variable | Meaning |
|---|---|
| `DOCKET_BAR_ID` | venue or store id (required unless standalone) |
| `DOCKET_API_KEY` | venue-scoped bearer key |
| `DOCKET_CLOUD_ENDPOINT` | `https://<venue-domain>/api/printer/relay` |
| `DOCKET_CAPTURE_MODE` | `tcp` \| `usb` \| `serial` \| `file` |
| `DOCKET_LISTEN_ADDR` | capture listen address, default `:9100` |
| `DOCKET_PRINTER_ADDR` | printer to forward to — **empty means capture-only** |
| `DOCKET_DB_PATH` | SQLite path, default `/data/fast.db` in the image |
| `DOCKET_ONLINE_PARSE_ENABLED` | `true`/\`false\` |
| `DOCKET_STANDALONE` / `DOCKET_RELAY_ENDPOINT` | standalone mode |
| `DOCKET_CONFIG` | config file path, default `/etc/fast/config.json` |

## Web GUI

Docket serves a built-in receipt viewer at `http://host:3000` (configurable via `-gui` flag).

Features:
- Live dashboard with queue stats
- Filter by status (All, Pending, Synced, Review, Failed)
- Search receipts by content
- Click any receipt for detail view (raw text + parsed JSON)
- Auto-refreshes every 5 seconds

## Security

- Admin API binds to `127.0.0.1:8080` by default (localhost only)
- GUI binds to `0.0.0.0:3000` for LAN access
- LAN admin access requires a 6-digit pairing code shown on first boot
- Cloud sync uses TLS + venue-scoped API key
- Runs as unprivileged `fast` user under systemd, or `nonroot` in the container

## API Endpoints

### Admin API (`:8080`)

| Endpoint | Method | Description |
|----------|--------|-------------|
| `/healthz` | GET | Liveness probe (also `/health`) |
| `/readyz` | GET | Readiness — 503 while shutting down or if the queue is unreadable |
| `/status` | GET | Queue stats, enrolment state, formats seen |
| `/config` | GET/POST | Read/update configuration (`enrolment_state` resets learning) |
| `/logs` | GET | View logs |
| `/pair` | POST | Pair with pairing code |

### GUI API (`:3000`)

| Endpoint | Method | Description |
|----------|--------|-------------|
| `/` | GET | Web GUI (receipt viewer) |
| `/api/status` | GET | Queue stats |
| `/api/receipts` | GET | List all receipts |

## Requirements

- Go 1.22+
- SQLite (embedded via modernc.org/sqlite — no CGO or system libsqlite needed)
- systemd (for service management on Linux) or Docker (gateway/relay shapes)
- Nothing else: **no model runtime, no Ollama, no model download**

## License

Proprietary — Tabeza