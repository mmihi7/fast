# Docket — Quick Start

## Prerequisites

- Go 1.22+
- Docker + Docker Compose (optional — only for the container shapes)
- AI-driven format learning happens once; the learned template runs locally
- No model runtime, no Ollama, no model download

## 1. Build

```bash
cd fast          # repo name stays "fast"; the product is Docket
go mod tidy
make all         # builds bin/docket plus the test tools
```

## 2. Unit tests

```bash
go test ./...
```

## 3. Local end-to-end test (no Docker)

```bash
./test-local.sh
```

The script builds everything, starts a mock printer on `:9102`, a mock cloud on
`:8081`, and the agent on `:9101` (capture) / `:8082` (admin) / `:3000` (GUI),
sends a receipt through the pipeline, prints the queue and cloud state, then
cleans up.

**Open http://localhost:3000 to see the GUI.**

## 4. Docker test (dev profile)

```bash
./test-docker.sh
```

Or manually:

```bash
docker compose -f compose.yaml --profile dev up --build -d
docker compose -f compose.yaml --profile dev run --rm sender docket:9100 thermal
curl http://localhost:8082/readyz
curl http://localhost:8082/status
curl http://localhost:8081/receipts/list
docker compose -f compose.yaml --profile dev down
```

## 5. Manual test

**Terminal 1 — mock printer**
```bash
./bin/mock-printer :9102
```

**Terminal 2 — mock cloud**
```bash
./bin/mock-cloud :8081
```

**Terminal 3 — Docket**
```bash
cat > test-config.json <<'EOF'
{
  "bar_id": "manual-test",
  "api_key": "test",
  "cloud_endpoint": "http://localhost:8081/api/printer/relay",
  "capture_mode": "tcp",
  "listen_addr": ":9101",
  "printer_addr": "localhost:9102",
  "printer_type": "thermal",
  "printer_code_page": "windows-1252",
  "online_parse_enabled": false,
  "db_path": "test.db"
}
EOF

./bin/docket -config test-config.json -admin 127.0.0.1:8082 -gui 127.0.0.1:3000
```

**Terminal 4 — send a receipt**
```bash
./bin/test-sender localhost:9101 thermal     # or: inkjet
```

**Terminal 5 — check results**
```bash
curl http://127.0.0.1:8082/status
curl http://127.0.0.1:3000/api/receipts
curl http://localhost:8081/receipts/list
```

## 6. Enrol the venue's format

Enrolment is the only "learning" step, and it runs at install:

From a source build:

```bash
# stop the agent first — both need the capture port
./bin/docket enrol -config test-config.json -samples 5
```

On an installed agent:

```bash
sudo systemctl stop docket
docket enrol -config /etc/docket/config.json -samples 5
sudo systemctl start docket
```

Output tells you the format key and whether the venue is:

- `enrolled` — there is a working parse path (local template or server-side)
- `learning` — receipts are captured but unparsed; they still sync, marked
  `learning`, and appear in Tabeza's unmatched receipts

`GET /status` reports the same state plus `learning_count` and the formats seen.

## 7. Testing capture modes

### USB mode

```bash
ls /dev/usb/lp*          # find the printer device

# config: "capture_mode": "usb", "usb_device": "/dev/usb/lp0", "printer_type": "inkjet"
sudo ./bin/docket -config usb-config.json
```

USB may require root or `lp` group membership. Raw USB mode is for lab work
only: the agent holds the device open, which blocks the POS or CUPS from writing
to it. On a live till use a network printer, or a USB-to-Ethernet print server
with TCP mode.

### File mode (safest for testing)

```bash
cat > file-config.json <<'EOF'
{
  "bar_id": "file-test",
  "capture_mode": "file",
  "file_path": "/tmp/test-receipt.bin",
  "printer_type": "inkjet",
  "db_path": "file-test.db"
}
EOF

./bin/docket -config file-config.json -gui 127.0.0.1:3000
```

Then write a receipt to the file; the agent picks it up within two seconds.

### Sending a receipt to a running agent (TCP)

With `capture_mode: tcp`, the agent reads a job from `listen_addr` and forwards
it to `printer_addr`. Pipe a plain-text receipt in and close the connection so
Docket sees the end of the job:

```bash
nc -N 127.0.0.1 9101 < demo-receipt.txt
```

The receipt appears at `http://localhost:3000` and syncs to Tabeza. Send text:
raw ESC/POS piped into a CUPS bridge renders as control characters.

Check the printer itself with `curl http://localhost:3000/api/printer-check` —
with `cups_queue` set it reports the CUPS queue state, not just whether the
bridge socket is open.

## 8. Adding a POS format

Two options, in order of preference:

1. **Let the library learn it** — capture samples and run `docket enrol` against
   a Tabeza that has online parsing enabled. The format is promoted to the
   shared template library and every venue on that POS inherits it.
2. **Add a template by hand** — edit `internal/format/extract.go` (item-line
   regexes) and `internal/format/detect.go` (shape detection). Rebuild and run
   `go test ./internal/format/`.

Do not add a model. See `PARSING.md`.

## 9. Production deployment

### Venue (native)

On Debian/Ubuntu, install the release package:

```bash
sudo dpkg -i docket-linux-arm64.deb   # or docket-linux-amd64.deb
sudo nano /etc/docket/config.json
sudo systemctl enable --now docket
```

From a source build, copy the binary and installer files to the target:

```bash
GOOS=linux GOARCH=arm64 make build-linux
scp bin/docket-linux-arm64 install.sh docket.service config.json pi@venue:/tmp/
ssh pi@venue "cd /tmp && sudo ./install.sh ./docket-linux-arm64 ./config.json"
ssh pi@venue "sudo nano /etc/docket/config.json"
ssh pi@venue "sudo systemctl enable --now docket"
```

The build output is named `docket-*`; `install.sh` installs the `docket`
command, `/etc/docket`, `/var/lib/docket` and `docket.service`, with `fast`
aliases for existing installs.

### Store gateway (container)

```bash
export DOCKET_BAR_ID=<store-venue-id>
export DOCKET_DEVICE_ID=store-01
export DOCKET_API_KEY=<venue-key>
docker compose --profile gateway up -d
```

The gateway listens on `:9100` in capture-only mode (no `DOCKET_PRINTER_ADDR`),
so many tills with their own printers share one container. It is distroless,
non-root and read-only, with only `/data` writable. Health: `docket -healthcheck`.

## Troubleshooting

| Issue | Solution |
|-------|----------|
| `listen :9100: bind: address already in use` | Change `listen_addr`, or stop the running agent before `enrol`. |
| `dial printer: connection refused` | Printer address wrong, or mock printer isn't running. Set `printer_addr: ""` for capture-only. |
| `permission denied on /dev/usb/lp0` | `sudo usermod -a -G lp $USER` |
| Receipts not syncing | Check `cloud_endpoint` and `api_key`; check the mock cloud logs. |
| `enrolment.state` is `learning` | No template for this format yet. Submit a sample from Tabeza or add a template. |
| Queue growing indefinitely | Sync worker failing — check the agent logs and `/status`. |
| GUI not accessible | Check the `-gui` flag (default `0.0.0.0:3000`). |
| Container can't write its database | Named volume not in use, or bind mount owned by root. Use the compose volumes, or `chown 65532:65532` a bind mount. |

## Next steps

1. **Enrol every POS format you sell into** — that is the accuracy win, not a model.
2. **Connect the real cloud API** and verify `parsing_state` reaches Tabeza.
3. **Test on target hardware** (Pi, mini PC, Windows till) for resource usage.
4. **Wire the store-gateway pilot**: one store, several tills, aggregated baskets.
