# Docket (`fast/`) — Agent Guide

Docket is Tabeza's receipt-capture agent. It runs on a venue's POS computer (or as a
containerised store gateway), reads the POS print stream, itemises receipts
deterministically, and synchronises them to Tabeza (`tabeza-staff`). It never
assigns tabs or touches customers/loyalty — all assignment is server-side.

**Brand & naming (locked):** the product is **Docket**. The directory `fast/`, the
Go module path (`github.com/tabeza/fast`), and the wire identifier `"fast"`
(`metadata.source` in relay payloads, `print_jobs.source`) stay as they are.
**`FAST` and `send2me` must not appear in customer-facing copy, installer
output, UI, or training material.** `"docket"` is additive; normalise on read,
never rewrite history. Never put "POS" in the product name (Docket sits beside
the till).

---

## Build, test, install

```bash
go build -o bin/docket ./cmd/fast        # or: make build
go test ./...                            # or: make test
./cmd/mock-printer / ./cmd/mock-cloud    # local test helpers (bin/ has builds)
```

- **Go 1.24+** required (`go.mod` bumped for `github.com/ledongthuc/pdf`).
- Binary is **static, `CGO_ENABLED=0`** — do not add cgo / native deps.
- `make build-linux` / `build-windows` / `build-darwin` for cross builds.
- Install locally (Docket-primary; legacy `fast` aliases kept by the installer):
  ```bash
  sudo ./install.sh ./bin/docket ./config.json          # installs /usr/local/bin/docket, /etc/docket/config.json,
  sudo systemctl restart docket                          # /var/lib/docket, user docket, unit docket.service
  ```
- Windows install: `install.ps1` (NSSM service `Docket`, config at
  `C:\ProgramData\Docket\config.json`). Linux .deb / `install.sh` config:
  `/etc/docket/config.json`, service `docket.service`, service user `docket`,
  state in `/var/lib/docket`. Legacy aliases: `/usr/local/bin/fast`,
  `/etc/fast`, `/var/lib/fast`, `fast.service`.
- **Always rebuild `bin/docket` after changes** — the repo-root `fast` binary is
  stale (Jul 2025); installs use `bin/docket`.

---

## Layout

| Path | What |
|---|---|
| `cmd/fast/main.go` | startup, `handleCapture` (the parse ladder), flags |
| `cmd/fast/reparse.go` | 5-min reparse loop, template download, backlog replay |
| `cmd/fast/enrol.go` | `docket enrol` install-time sample capture |
| `internal/config` | config file + `DOCKET_*` env (also `FAST_*` legacy); `Save()` atomic 0600 |
| `internal/interceptor` | capture: TCP proxy, USB, file, serial |
| `internal/textifier` | codepage/raster text extraction for ESC/POS bytes |
| `internal/pdftext` | **PDF receipt text extraction** (pure Go) — `%PDF-` jobs |
| `internal/format` | built-in deterministic parser + `DeriveKey`/`Detect` (format key) |
| `internal/template` | local templates (`template_dir`), `Compile`/`Apply`, `Store` |
| `internal/queue` | SQLite queue (`modernc.org/sqlite`), receipts, raw blobs, reparse state |
| `internal/syncer` | sync loop (30s), heartbeat (60s), payload build, online parse, sample submit |
| `internal/cloud` | HTTP client for Tabeza: `/api/printer/parse`, `/templates/lookup`, `/templates/submit` |
| `internal/api` | local admin API `127.0.0.1:8080` (status, logs, config, pair) |
| `internal/gui` | local web GUI `0.0.0.0:3000` (+ `/setup` first-run page, loopback-only) |
| `internal/printercheck` | printer/CUPS health used in heartbeat |
| `internal/discovery` | mDNS (`_docket._tcp`) |
| `internal/standalone`, `internal/relay`, `internal/relayserver` | standalone mode (no Tabeza) |
| `install.sh`, `install.ps1`, `docket.service`, `Dockerfile`, `compose.yaml`, `fly.toml` | packaging/deploy |

Docs: `README.md`, `PARSING.md`, `QUICKSTART.md`, `DEMO.md`, `API_CONTRACT.yaml`.

---

## Configuration

File: `/etc/docket/config.json` (Linux, `/etc/fast` is a compatibility symlink) or `C:\ProgramData\Docket\config.json`
(Windows); override path with `-config`, `DOCKET_CONFIG`. Env overrides use
`DOCKET_` (or legacy `FAST_`) prefixes, e.g. `DOCKET_API_KEY`, `DOCKET_BAR_ID`,
`DOCKET_CLOUD_ENDPOINT`, `DOCKET_CAPTURE_MODE`, `DOCKET_DB_PATH`.

Key fields: `bar_id`, `api_key` (per-venue printer key), `cloud_endpoint`
(default `https://tabeza.co.ke/api/printer/relay`), `online_parse_enabled`,
`capture_mode` (`tcp` | `usb` | `file` | `serial`), `listen_addr` (`:9100`),
`printer_addr` (POS printer; **empty = capture-only** store-gateway mode),
`usb_device`/`usb_forward`, `file_path`, `serial_port`/`serial_baud`,
`printer_type` (`thermal` | `inkjet`), `printer_code_page`, `cups_queue`,
`db_path`, `template_dir`, `retain_raw_bytes`, `retain_raw_days` (default 30),
`retain_raw_max_kb`, `standalone`, `relay_endpoint`, `venue_name`/`venue_slug`,
`enrolment { state: unknown|learning|enrolled, format_key, template_version,
samples, learned_at }`.

**Never log or expose `api_key`.** Config saves are atomic (tmp + rename, 0600).
Env-only containers keep config in memory (source of truth = environment).

Ports: capture listen `9100`, admin API `127.0.0.1:8080`, GUI `0.0.0.0:3000`
(`/setup` and `/api/setup/claim` are **localhost-only** by design — the GUI is
LAN-visible for status but setup writes bar identity, so it must reject
non-loopback callers).

---

## The parse ladder (`cmd/fast/main.go` `handleCapture`)

1. **Capture bytes** from the interceptor. TCP mode is a proxy: POS → Docket
   `9100` (`listen_addr`) → forwards to `printer_addr`. Loopback printer addresses
   (the local CUPS bridge) wait up to 30 s for the bridge to close before the
   handler runs; a failed dial still drains and captures. Empty `printer_addr`
   = capture-only.
2. **PDF first:** if bytes start with `%PDF-`, run `pdftext.Extract` (pure Go
   `github.com/ledongthuc/pdf`). If it yields text, that text is the receipt.
   Image-only/scanned PDFs yield nothing → fall back to textifier (logged as
   learning with raw bytes).
3. **Textify** otherwise (`textifier.Convert`), using configured codepage.
4. **Format key** `format.DeriveKey(text)` → reported to syncer/heartbeat.
5. **Built-in parser** `format.Extract(text)` — accepted **only if
   `len(Items) > 0 && Total > 0`**. Never relax this: an item-only/zero-total
   "parse" marks the venue enrolled and blocks learning (fixed in `2bf993d`).
6. **Local template** `tplStore.Load(key)` → `applyTemplate`; on success
   `markEnrolment(StateEnrolled)`.
7. **Online parse** only if `cloudClient != nil && cfg.Get().OnlineParseEnabled`
   (also requires venue `bars.online_receipt_parsing_enabled`): POST
   `/api/printer/parse` (server-side deterministic + Kimi LLM). Success →
   enqueue parsed, mark enrolled, `SubmitSample` to `/templates/submit`.
8. **Total-only heuristic** (confidence 0.5, still learning) or **learning
   queue**: `enqueueReceipt(..., confidence 0, key, "manual", true)` +
   `attachRaw` + `markEnrolment(StateLearning)`. Nothing is guessed; unmatched
   receipts are the staff's job.

`markEnrolment` advances `unknown → learning → enrolled` and persists.
`enrolment.samples` is not the learning countdown (server `samples` is).

---

## Queue, sync, heartbeat, reparse

- **Queue:** `receipts` table (SQLite, WAL); columns include `raw_text`,
  `parsed_json`, `confidence`, `format_key`, `parser_source`,
  `reparse_attempts`, `template_version`, `reparse_pending`, `sync_status`,
  `raw_blob` (gzipped original bytes), `capture_kind`. Raw blobs prune after
  `retain_raw_days` (`pruneRawLoop`).
- **Sync loop (30 s):** uploads pending receipts to `POST <cloud_endpoint>`
  (`/api/printer/relay`). Idempotency key `jobId = sha256(barID|formatKey|rawText)`.
  Payload `metadata` includes `source: "fast"`, `product: "docket"`, `jobId`,
  `parsing_state` (`parsed` unless confidence<=0 then `learning`), `format_key`,
  `device_id`, parser confidence/method. Server treats 4xx as permanent and 5xx
  as retryable.
- **Heartbeat (60 s):** `POST /api/printer/heartbeat` with barId, driverId,
  version, status, formatKey, printer health (`printerOk`, `detail`, `check`,
  `queue`, `captureMode`), `enrolment`, `learningCount`, `samples`. Server
  returns `online_parsing_enabled`; the agent reconciles that into
  `cfg.OnlineParseEnabled` (persisted) — existing installs pick up a venue flag
  change without re-claiming.
- **Reparse loop (5 min, also at startup):**
  1. `fetchMissingTemplates()` — for each pending format key without a local
     template, `GET /api/printer/templates/lookup?formatKey&barId`; save any
     promoted descriptor to `template_dir`. Lookup works even with
     `online_parse_enabled: false`. **Timeout is 50 s** (Kimi generation takes
     ~13 s; 10 s caused constant timeouts).
  2. `runReparse()` — process **receipts whose format has a local template
     first** (`PendingReparseForFormats`), then the general `PendingReparse`
     batch. This prevents unparseable receipts (PDFs etc. when cloud parse is
     off) from permanently starving the backlog at the front of the queue.
     Local parser → template → cloud parse (if enabled). `MarkParsed` sets
     `sync_status = pending`, so the parsed version re-uploads with the same
     `jobId`; the relay upgrades a `learning` duplicate to `parsed`.

---

## Cloud endpoints (owned by `tabeza-staff`)

- `POST /api/printer/relay` — receipt ingest. Requires `Authorization: Bearer
  <venue printer key>` (per-venue `bars.printer_api_key` issued via claim code,
  or env `PRINTER_API_KEY` fallback). Unauthorised gets **503** (retryable),
  not 401, so receipts are retained by the agent. Dupes by `bar_id + job_id`
  upgrade `learning → parsed`.
- `POST /api/printer/heartbeat` — requires bearer key; stores
  `printer_drivers` metadata (`samples` is the server-side distinct sample count).
- `POST /api/printer/parse` — online parse (gated per venue +
  `online_parse_enabled`).
- `GET /api/printer/templates/lookup` — promoted template; also triggers Kimi
  generation once ≥5 samples exist.
- `POST /api/printer/templates/submit` — sample upload.

Server config for Kimi lives in `platform_settings.receipt_llm_*` (admin
`/system` → Settings → Receipt learning): current model
`kimi-k2.7-code-highspeed`, **`temperature: 1`** (kimi-k2.6+ rejects 0 with
HTTP 400). Env `RECEIPT_LLM_*` overrides. Do not hard-code keys in `fast/`.

---

## First-run claim / setup flow

- A fresh install with no `bar_id` does **not** exit: it starts, queues
  receipts locally, logs the setup URL, tries to open a browser (best effort),
  and skips the syncer until it has an identity (`unconfigured := barid == ""`;
  a missing `api_key` only warns — a venue that never had a key must keep
  syncing).
- Setup page: `http://localhost:3000/setup` (static embedded `setup.html`),
  served only to loopback. The venue owner creates an 8-character code in the
  staff app (`Settings → Docket → Get connection code`,
  `POST /api/bars/[id]/docket-claim`) and types it in.
- `POST /api/setup/claim` exchanges the code at the cloud claim endpoint for
  `{ bar_id, api_key, venue_name, online_parsing }`, writes `bar_id`, `api_key`,
  `online_parse_enabled` via `cfg.Update()`, then exits (systemd/NSSM restart
  the service; the syncer was built with the old identity).
- Never remove the loopback guard on `/setup` or `/api/setup/claim`; never
  accept a claim without a valid single-use code.

---

## Security rules (do not regress)

- `api_key` is per-venue; treat it as a secret (never log; never render in
  GUI/status responses). Config file mode 0600.
- Relay/heartbeat must send the bearer key; `DOCKET_AUTH_ENFORCE=false` is an
  audit-only server flag — do not ship with it relied on.
- Setup/claim endpoints localhost-only.
- No client-side LLM/ML runtime: no Ollama, no bundled weights, no llama.cpp/cgo,
  no cgo at all. `go build` must stay static.
- Do not store customer data beyond what the queue/raw retention needs; raw
  bytes carry customer data — retention is `retain_raw_days` (30) and pruning
  must keep working (`pruneRawLoop`).
- Do not reintroduce `FAST`/`send2me` in user-facing strings/UI/installer.
- GUI binds `0.0.0.0:3000` for LAN status; only `/setup` and
  `/api/setup/claim` must stay loopback-only.

---

## Known issues / regression traps

- **PDF:** image-only/scanned PDFs extract no text → stay `learning` with raw
  bytes; OCR/vision is out of scope.
- **Built-in parser** must require items **and** total; zero-total parses block
  learning and flip enrolment to `enrolled`.
- **Lookup timeout** must stay ≥ generation time (≥45–50 s); generation on the
  server can take ~13 s.
- **Reparse ordering:** template-backed formats must be processed before the
  general backlog (starvation fix). `reparseBatch` = 10; don't remove
  `PendingReparseForFormats`.
- **Heartbeat decode** must tolerate unknown/extra JSON fields (server adds
  fields over time); only reconcile `online_parse_enabled` when present.
- **Init order** in `main.go`: `cloudClient` is constructed whenever the venue
  has an API key (not only when online parse is enabled); gate actual online
  parse calls on `cfg.Get().OnlineParseEnabled` at call time, never at startup.
- `go.mod` go directive is 1.24.1 + `golang.org/x/text` upgraded via the pdf
  dependency; keep build reproducible (`go mod tidy`).
- The installed systemd unit is `docket.service` (`fast.service` is a
  compatibility alias); journal logs appear under `journalctl -u docket`. The
  default config path is `/etc/docket/config.json`; legacy `fast` paths are
  symlinks. Default state/db is `/var/lib/docket/docket.db` + `templates/`.
- `online_parse_enabled` in `/etc/fast/config.json` may still be `false` while
  `bars.online_receipt_parsing_enabled` is `true` — the heartbeat reconciles it
  within ~60 s after the next rebuild.

---

## Workflow for changes

1. Read `cmd/fast/main.go` (`handleCapture`) and `cmd/fast/reparse.go` before
   touching parsing/sync behaviour.
2. Make the smallest change; keep the parse ladder order.
3. `gofmt -w`, `go build ./...`, `go test ./internal/...`, then
   `go build -o bin/docket ./cmd/fast`.
4. Install on the test box (`sudo install … /usr/local/bin/fast && sudo
   systemctl restart docket`) and verify in `journalctl -u fast`:
   `receipt queued`, `syncer: uploading batch`, `reparse: template downloaded`,
   `reparse: parsed with template`, `enrolment state`.
5. Server-side expectations are documented in the workspace root `AGENTS.md`
   (§ Security Baseline, § Docket receipt learning) — keep both in sync.
