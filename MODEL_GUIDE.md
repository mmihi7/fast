# FAST — Ollama Model Selection Guide

Ollama is **mandatory** for FAST. The parser uses regex templates first (instant, free, deterministic), but falls back to Ollama for unknown POS formats. You need a model that can reliably extract `{items, subtotal, tax, total, receiptNumber}` from receipt text into valid JSON.

## Recommended: `qwen2.5:1.5b` (Default)

```bash
ollama pull qwen2.5:1.5b
```

| Spec | Value |
|------|-------|
| Parameters | 1.5B |
| RAM (Q4_K_M) | ~1.5 GB |
| JSON parse rate | 95.7% |
| Speed (CPU) | ~121 tok/s |
| Multilingual | Excellent (29+ languages) |

**Why this is the default:**
- Proven best sub-3B model for structured JSON extraction citeweb_search:32#2
- Excellent multilingual support — important for Kenya (English/Swahili receipts)
- Small enough for Raspberry Pi 4/5 (2GB+ RAM)
- FAST uses Ollama's `format: "json"` mode, which constrains token generation to valid JSON — this makes even small models reliable for this constrained task

## Ultra-Minimal: `llama3.2:1b`

```bash
ollama pull llama3.2:1b
```

| Spec | Value |
|------|-------|
| Parameters | 1B |
| RAM (Q4_K_M) | ~1.3 GB |
| Speed (CPU) | ~226 tok/s |
| JSON reliability | Moderate (improves with Ollama JSON mode) |

**Use this if:**
- You are running on the absolute cheapest hardware (Pi Zero 2W, old mini PC)
- Every megabyte of RAM matters
- You accept slightly lower accuracy on edge-case receipts

**Caution:** Without Ollama's JSON mode, parse rates are ~65%. With JSON mode enabled (which FAST does), reliability improves significantly. citeweb_search:32#2

## Higher Quality: `phi4-mini:3.8b`

```bash
ollama pull phi4-mini
```

| Spec | Value |
|------|-------|
| Parameters | 3.8B |
| RAM (Q4_K_M) | ~2.3 GB |
| Speed (CPU) | ~12 tok/s |
| Context | 128K tokens |
| JSON parse rate | 87% |

**Use this if:**
- You have 4GB+ RAM available
- You want the best CPU performance in the small-model class
- You process long receipts or complex multi-item bills
- You need 128K context for any reason

**Note:** Phi-4 Mini is primarily English-trained. For Swahili/English mixed receipts, `qwen2.5:1.5b` may still be better. citeweb_search:31#3

## Not Recommended

| Model | Why Avoid |
|-------|-----------|
| `gemma3:1b` | Poor structured output (4.3% schema compliance) citeweb_search:32#2 |
| `llama3.2:3b` | Surprisingly worse at JSON than the 1B version (47.8% parse rate) citeweb_search:32#2 |
| `smolLM2:1.7b` | Only 26% JSON parse rate — unusable for structured extraction citeweb_search:32#2 |
| `phi3.5:3.8b` | High repetition rate (5.2%), poor length compliance citeweb_search:32#2 |
| Models >8B | Overkill for receipt extraction; waste RAM and CPU on Pi-class hardware |

## How FAST Uses the Model

FAST sends a prompt like this to Ollama:

```
Extract receipt data from the following text into valid JSON.
The JSON must match this schema exactly:
{
  "items": [{"name": string, "quantity": number, "price": number, "total": number}],
  "subtotal": number,
  "tax": number,
  "total": number,
  "receipt_number": string,
  "date": string
}
Receipt text:
[TEXTIFIED RECEIPT HERE]
```

With `format: "json"` and `temperature: 0`, the model is heavily constrained:
- It **must** output valid JSON
- It **cannot** hallucinate outside the schema
- The task is Level 1 "extraction" — the easiest class of LLM task citeweb_search:32#1

This is why even a 1.5B model works reliably. The hard part (understanding receipt structure) is handled by your regex templates. Ollama only handles the unknown formats.

## Hardware Matching

| Your Hardware | Recommended Model | Expected Speed |
|---------------|-------------------|----------------|
| Pi Zero 2W (512MB RAM) | Not supported — need at least 2GB |
| Pi 4 (2GB RAM) | `llama3.2:1b` | ~9 tok/s |
| Pi 4/5 (4GB RAM) | `qwen2.5:1.5b` | ~8 tok/s |
| Pi 5 (8GB RAM) | `qwen2.5:1.5b` or `phi4-mini` | ~10-12 tok/s |
| Mini PC / old laptop (8GB, no GPU) | `qwen2.5:1.5b` | ~10 tok/s |
| Mini PC (16GB, no GPU) | `phi4-mini` | ~12 tok/s |
| Anything with 8GB+ VRAM | `phi4-mini` or larger | 40+ tok/s |

## Changing the Model

Edit your `config.json`:

```json
{
  "ollama_endpoint": "http://localhost:11434",
  "ollama_model": "qwen2.5:1.5b"
}
```

Then restart FAST. No rebuild needed.

## Testing Model Performance

```bash
# Time a single receipt extraction
ollama run qwen2.5:1.5b "Extract JSON: TABEZA CAFE\n1x Coffee 5.00\nTotal 5.00"

# Or use Ollama's API directly
curl http://localhost:11434/api/generate -d '{
  "model": "qwen2.5:1.5b",
  "prompt": "Extract receipt data...",
  "format": "json",
  "options": {"temperature": 0}
}'
```
