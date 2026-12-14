# Parsing model

Docket is AI-driven in one place: an unknown POS layout is learned once, then
the agent executes the learned template locally. It ships **no model**. The agent
is a single static Go binary (`CGO_ENABLED=0`), so a venue install is a download,
not a runtime.

The binary is still named `fast` (repo/module compatibility); the product is
Docket, so commands below read `fast enrol`.

The old Ollama integration is gone. It was a design decision from the period when
the agent was expected to parse unknown formats on the box. That put a 1.5 GB
runtime and a language model in the money path, where a hallucinated digit
corrupts a bill silently — and it made the installer depend on a second product.

## The ladder

| Tier | Runs where | What it does |
|---|---|---|
| 0 | agent | built-in templates (Kenyan / ESC-POS layouts), deterministic |
| 1 | agent | **venue profile** learned once at install (`fast enrol`) |
| 2 | Tabeza | online parse — a server-side model repairs broken text, authors a template, or reads a rasterised job |
| 3 | Tabeza | unmatched receipts surface as **learning** for staff review |
| 2b | agent | offline **profile pack** — templates, not weights (air-gapped venues) |

Tier 1 is the answer to "why not just run a small model": the durable artifact is
not weights, it is a template keyed by the receipt's structural shape. It is
kilobytes of JSON, it is diffable, a human can correct it, and it costs nothing
to run ten thousand times.

## What `fast enrol` does

```bash
docket enrol -config /etc/docket/config.json -samples 5
```

1. Captures N real receipts in the configured capture mode.
2. Derives each receipt's format key from its structural shape.
3. Asks Tabeza for a promoted template for the dominant format.
4. If none exists, parses one sample server-side and submits it so the shared
   library can learn the format.
5. Writes `enrolment: {state, format_key, template_version, samples, learned_at}`
   into the config file.

States:

- `unknown` — nothing captured yet
- `learning` — receipts captured, no template parses them; they still sync and
  appear in Tabeza's unmatched receipts. **Visible, not silent.**
- `enrolled` — a working path exists for this format

`fast enrol` must run while the agent is stopped: both need the capture port.

## Status

`GET /status` on the admin API reports the state:

```json
{
  "product": "docket",
  "enrolment": { "state": "learning", "format_key": "v1-..." },
  "learning_count": 3,
  "formats": [{ "format_key": "v1-...", "total": 3, "parsed": 0 }]
}
```

## When a model is appropriate

Only on the server, and only to author templates: one inference per *new POS
format*, amortised across every venue running that till. The labelled corpus for
this already accumulates from `SubmitSample` uploads plus staff corrections in
`/unmatched-receipts`. Induce templates from that corpus first; train a model
only if template induction plateaus.

## Two server-side tracks

Textification is lossy and, for ESC/POS, **never returns an error** — an
unrecognised codepage produces plausible garbage and the real bytes are gone.
So the server has to know what it is looking at. The agent records
`capture_kind` at capture time:

| `capture_kind` | What was captured | Server track |
|---|---|---|
| `text` | ESC/POS / ESC/P2 text stream | **Repair** the text (wrong codepage, merged columns, split totals), then run `Detect` → template. Cheap: ~1 credit. |
| `raster` | GS v 0 / ESC * / ESC ( G bit image — the receipt was never text | **Vision** — OCR-free document model reads the rendered page directly (Donut/Pix2Struct-style). More expensive: several credits. |

Why the split matters: a text model cannot recover a bitmap, and a vision model
is wasteful on a clean text stream. `textifier.LooksRaster` decides, and the
same shape/template library still serves the text track; the raster track is
keyed by POS/till instead, because there is no text to fingerprint.

Long supermarket receipts degrade vision models; tile them, or fall back to
high-resolution sections.

## Raw capture retention

`receive → textify → store raw_text` used to throw the original job away. That
made a silent decode error permanent and a vision track impossible. The agent now
keeps the bytes:

| Config | Default | Meaning |
|---|---|---|
| `retain_raw_bytes` | `true` | store the original print job with each receipt |
| `retain_raw_days` | `30` | retention window; a pruner runs at startup and every 6h |
| `retain_raw_max_kb` | `256` | per-job cap; larger jobs are stored truncated and flagged |

Stored gzip-compressed in `receipts.raw_blob`, with `raw_encoding`,
`raw_truncated` and `capture_kind`. `GET /status` reports `raw_retained`.
Pruning clears only the bytes — `raw_text` and the parsed receipt stay.

This is what makes the `learning` backlog reprocessable: when the server gains a
better model, or you switch a venue to the vision track, the original jobs are
still on the box instead of only their bad decode.

## The template contract

This is what the model must emit, and what the agent executes. It is plain JSON
so it can be reviewed, diffed and rolled back before it is trusted with money.

```json
{
  "version": 1,
  "name": "Supermarket Retail POS",
  "format_key": "v1-ffed311c…",
  "codepage": "cp437",
  "repair": [
    { "pattern": "\\s+", "replace": " " }
  ],
  "fields": {
    "total":      "TOTAL\\s+([\\d,]+\\.\\d{2})",
    "subtotal":   "SUBTOTAL\\s+([\\d,]+\\.\\d{2})",
    "tax":        "VAT\\s+([\\d,]+\\.\\d{2})",
    "receipt_no": "RECEIPT\\s*#\\s*([A-Z0-9-]+)",
    "date":       "(\\d{2}/\\d{2}/\\d{4})"
  },
  "items": [
    {
      "pattern": "^([A-Z][A-Za-z0-9 .'&/\\-]*?)\\s{2,}([\\d,]+\\.\\d{2})\\s*$",
      "groups": ["name", "total"]
    }
  ],
  "validate": { "sum_items": true, "tolerance": 1.0, "require_total": true }
}
```

Rules the agent enforces:

- **`codepage`** — when it differs from the configured `printer_code_page`, the
  agent re-decodes the **retained raw bytes** before parsing. A model can only
  fix a decode if the bytes still exist, which is why retention came first.
- **`repair`** — regex replacements applied in order before extraction.
- **`fields`** — first capture group is the value.
- **`items`** — each entry is a candidate line shape; the agent uses the one that
  matches the most lines. Lines whose name looks like `TOTAL`, `VAT`, `CHANGE`,
  `CASH`, `MPESA`… are filtered out, because a pattern that matches items will
  also match the footer.
- **`validate.sum_items`** — compares the item sum with subtotal (or total) and
  **downgrades confidence to 0.6** on a mismatch instead of rejecting. Tax,
  discounts and deposits legitimately break the naive sum; staff review is the
  right place for those.
- Every receipt parsed this way is stamped with `template_version`, so a bad
  template can be traced to the rows it produced.

Templates live in `template_dir` (default `/var/lib/docket/templates`), one file
per format key. `fast enrol` writes the file the server returns; the reparse
worker applies it to the backlog without any further server call.

A total with no line items is treated as a weak `heuristic` parse (confidence
0.5), never as a success — otherwise it would shadow a template that could
itemise the same receipt.
