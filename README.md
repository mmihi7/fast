# FAST — Receipt Capture Agent

FAST is a local network agent that captures receipt data from POS printer traffic, parses it locally, and delivers structured JSON to the venue's tabeza-staff dashboard — without any cooperation from the POS vendor.

## Features

- **Multiple capture modes**: TCP proxy, USB device, serial port, or file-based (for testing)
- **Multi-protocol support**: ESC/POS (thermal) and ESC/P2 (Epson inkjet)
- **Offline-first**: SQLite WAL-mode queue with automatic sync to tabeza-staff
- **Local parsing**: Regex templates for known POS formats + Ollama LLM fallback for unknown formats
- **Web GUI**: Built-in receipt viewer at `http://host:3000`
- **Zero POS cooperation**: Works at the network/device layer

## Architecture

- **Network Interceptor**: TCP proxy that tees printer traffic without breaking the print path
- **USB/Serial/File Interceptor**: Reads from raw devices or files
- **Textifier**: Converts ESC/POS or ESC/P2 bytes to plain text
- **Parser**: Regex fast-path for known POS formats, Ollama LLM fallback for unknown formats
- **Local Queue**: SQLite-based durable offline-first queue
- **Sync Worker**: Batched upload to the venue's tabeza-staff `POST /api/printer/relay` endpoint
- **Admin API**: Local HTTP API for setup and observability
- **Web GUI**: Visual receipt browser with search, filter, and detail view
- **mDNS Discovery**: Auto-discovery on the local network

## Data Flow

1. POS sends data to FAST (TCP/USB/Serial/File)
2. FAST forwards to real printer (paper prints normally)
3. At end-of-job, FAST converts printer bytes → text → structured JSON
4. Result is written to local SQLite queue
5. Sync worker delivers parsed receipt to venue's tabeza-staff dashboard
6. Receipt appears in the POS Alerts tab for staff to assign to customer tabs

## What FAST Captures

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

FAST is a pure capture-and-forward agent. It never touches customers, loyalty tiers, points, or tab matching. All customer assignment happens in tabeza-staff.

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
- [NSSM](https://nssm.cc/download) (Non-Sucking Service Manager) — for running FAST as a Windows service
- [Ollama for Windows](https://ollama.com/download/windows)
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
netsh advfirewall firewall add rule name="FAST GUI" dir=in action=allow protocol=TCP localport=3000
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
  "capture_mode": "tcp",
  "listen_addr": ":9100",
  "printer_addr": "192.168.1.100:9100",
  "usb_device": "/dev/usb/lp0",
  "usb_forward": "",
  "file_path": "/tmp/fast-receipt.bin",
  "serial_port": "/dev/ttyUSB0",
  "serial_baud": 9600,
  "redirect_mode": "proxy",
  "printer_type": "thermal",
  "printer_code_page": "windows-1252",
  "ollama_endpoint": "http://localhost:11434",
  "ollama_model": "qwen2.5:1.5b",
  "db_path": "/var/lib/fast/fast.db"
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
  "ollama_endpoint": "http://localhost:11434",
  "cloud_endpoint": "https://tabeza.co.ke/api/printer/relay"
}
```

### File Mode Example (Testing)

```json
{
  "capture_mode": "file",
  "file_path": "/tmp/test-receipt.bin",
  "printer_type": "inkjet",
  "ollama_endpoint": "http://localhost:11434",
  "cloud_endpoint": "https://tabeza.co.ke/api/printer/relay"
}
```

## Ollama (Mandatory)

Ollama is required for parsing fallback. Install and configure:

```bash
# Install Ollama
curl -fsSL https://ollama.com/install.sh | sh

# Pull a model
ollama pull qwen2.5:1.5b

# Verify
ollama run qwen2.5:1.5b "Hello"
```

Set `ollama_endpoint` in your config. FAST will fail to start without it.

## Web GUI

FAST serves a built-in receipt viewer at `http://host:3000` (configurable via `-gui` flag).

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
- Runs as unprivileged `fast` user under systemd

## API Endpoints

### Admin API (`:8080`)

| Endpoint | Method | Description |
|----------|--------|-------------|
| `/health` | GET | Health check |
| `/status` | GET | Queue stats and config summary |
| `/config` | GET/POST | Read/update configuration |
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
- SQLite3 (for CGO build)
- systemd (for service management on Linux)
- Ollama (mandatory for parsing)

## License

Proprietary — Tabeza