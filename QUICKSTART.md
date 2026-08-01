# FAST — Quick Start Guide

## Prerequisites

- Go 1.22+ installed
- Ollama installed and running (mandatory)
- (Optional) Docker & Docker Compose for containerized testing

## 1. Install Ollama

```bash
curl -fsSL https://ollama.com/install.sh | sh
ollama pull qwen2.5:1.5b
```

Verify: `ollama run llama3.2 "Hello"`

## 2. Clone and Build

```bash
cd fast

# Download dependencies
go mod tidy

# Build FAST + test tools
make all
```

## 3. Run Unit Tests

```bash
go test ./...
```

## 4. Local End-to-End Test (No Docker)

```bash
./test-local.sh
```

This script will:
1. Build everything
2. Start a mock printer on `:9102`
3. Start a mock cloud on `:8081`
4. Start FAST on `:9101` (interceptor) + `:8082` (admin API) + `:3000` (GUI)
5. Send a test receipt through the pipeline
6. Show queue status, GUI receipts, and cloud receipts
7. Clean up

**Open http://localhost:3000 to see the GUI.**

## 5. Docker Test

```bash
./test-docker.sh
```

Or manually:

```bash
# Start everything
docker-compose up --build -d

# Send a test receipt
docker-compose run --rm test-sender fast:9100

# Check status
curl http://localhost:8082/status

# View GUI
open http://localhost:3000

# View received receipts
curl http://localhost:8081/receipts/list

# View logs
docker-compose logs -f fast

# Stop
docker-compose down
```

## 6. Manual Testing

### Start components individually:

**Terminal 1 — Mock Printer:**
```bash
./bin/mock-printer :9102
```

**Terminal 2 — Mock Cloud:**
```bash
./bin/mock-cloud :8081
```

**Terminal 3 — Ollama:**
```bash
ollama serve
```

**Terminal 4 — FAST Agent:**
```bash
# Create a test config
cat > test-config.json <<'EOF'
{
  "venue_id": "manual-test",
  "api_key": "test",
  "cloud_endpoint": "http://localhost:8081",
  "capture_mode": "tcp",
  "listen_addr": ":9101",
  "printer_addr": "localhost:9102",
  "printer_type": "thermal",
  "printer_code_page": "windows-1252",
  "ollama_endpoint": "http://localhost:11434",
  "ollama_model": "qwen2.5:1.5b",
  "db_path": "test.db"
}
EOF

./bin/fast -config test-config.json -admin 127.0.0.1:8082 -gui 127.0.0.1:3000
```

**Terminal 5 — Send Receipt:**
```bash
# Thermal mode (default)
./bin/test-sender localhost:9101 thermal

# Or inkjet mode
./bin/test-sender localhost:9101 inkjet
```

**Terminal 6 — Check Results:**
```bash
# Queue status
curl http://127.0.0.1:8082/status

# GUI receipts
curl http://127.0.0.1:3000/api/receipts

# Open GUI in browser
open http://127.0.0.1:3000

# Cloud receipts
curl http://localhost:8081/receipts/list
```

## 7. Testing with USB / Epson Inkjet

### USB Mode

```bash
# Find your USB printer device
ls /dev/usb/lp*

# Update config:
# "capture_mode": "usb"
# "usb_device": "/dev/usb/lp0"
# "printer_type": "inkjet"
# "ollama_endpoint": "http://localhost:11434"

# Run FAST
sudo ./bin/fast -config usb-config.json
```

Note: USB mode may require root or `lp` group membership to access `/dev/usb/lp0`.

### File Mode (Safest for Testing)

```bash
# Create config with file mode
cat > file-config.json <<'EOF'
{
  "venue_id": "file-test",
  "api_key": "test",
  "cloud_endpoint": "http://localhost:8081",
  "capture_mode": "file",
  "file_path": "/tmp/test-receipt.bin",
  "printer_type": "inkjet",
  "ollama_endpoint": "http://localhost:11434",
  "db_path": "file-test.db"
}
EOF

# Start FAST
./bin/fast -config file-config.json -gui 127.0.0.1:3000

# In another terminal, write test data to the file
cat > /tmp/test-receipt.bin <<'EOF'
TABEZA CAFE
1x Cappuccino        250.00
2x Samosa            200.00
TOTAL                450.00
EOF

# FAST will detect the file change and process it
# Check the GUI at http://localhost:3000
```

## 8. Adding a New POS Template

Edit `internal/parser/parser.go` and add to `buildTemplates()`:

```go
{
    Name:    "my-pos",
    TotalRe: regexp.MustCompile(`(?i)GRAND TOTAL\s+KShs?\s*([0-9,]+\.[0-9]{2})`),
    TaxRe:   regexp.MustCompile(`(?i)VAT\s+KShs?\s*([0-9,]+\.[0-9]{2})`),
    ItemRe:  regexp.MustCompile(`(?m)^\s*(\d+)\s+x\s+(.+?)\s+KShs?\s*([0-9,]+\.[0-9]{2})`),
},
```

Rebuild and test. If the regex matches, parsing is instant and confidence = 1.0.

## 9. Production Deployment

See `README.md` for systemd installation. Key steps:

```bash
# Build for target architecture (e.g., Raspberry Pi)
GOOS=linux GOARCH=arm64 make build-linux

# Copy to device and install
scp bin/fast-linux-arm64 pi@venue:/tmp/
ssh pi@venue "sudo /tmp/install.sh /tmp/fast-linux-arm64"

# Configure
sudo nano /etc/fast/config.json

# Start
sudo systemctl start fast
sudo systemctl enable fast
```

## Troubleshooting

| Issue | Solution |
|-------|----------|
| `ollama_endpoint is mandatory` | Set `ollama_endpoint` in config. Ollama is required. |
| `listen :9100: bind: address already in use` | Change `listen_addr` in config. |
| `dial printer: connection refused` | Mock printer isn't running, or `printer_addr` is wrong. |
| `permission denied on /dev/usb/lp0` | Add user to `lp` group: `sudo usermod -a -G lp $USER` |
| Receipts not syncing | Check `cloud_endpoint` and `api_key`. Check mock cloud logs. |
| Queue growing indefinitely | Sync worker may be failing. Check FAST logs. |
| Parser returns low confidence | Add a regex template for your POS format. |
| GUI not accessible | Check `-gui` flag. Default is `0.0.0.0:3000`. |

## Next Steps

1. **Add POS regex templates** for your target venues (biggest accuracy/speed win)
2. **Connect to your real cloud API** (update `syncer/uploadOne()` payload shape)
3. **Test on target hardware** (Pi, mini PC) to validate resource usage
4. **Test with your actual Epson inkjet** using USB or file mode
