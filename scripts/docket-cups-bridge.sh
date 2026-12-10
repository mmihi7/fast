#!/usr/bin/env bash
# Docket → CUPS bridge (raster for text, pass-through for documents).
#
# Docket's TCP proxy forwards each POS print job here. This script turns the
# job into something a CUPS inkjet (Epson L3210 / ESC/P-R) can actually print:
#
#   * text and ESC/P2/ESC/POS text jobs   -> control sequences are stripped and
#     the text is rendered to a PDF page. Raw text through the Epson driver is
#     what produced blank pages.
#   * PDF / PostScript                    -> rasterised to page images, then
#     wrapped back into PDF (the driver's Ghostscript path is reliable; its
#     image path and some source PDFs are not).
#   * PNG / JPEG                          -> wrapped in PDF and printed. The
#     driver's direct image path prints blank on the L3210.
#   * jobs with no readable text at all   -> forwarded raw, so a raster job is
#     never silently replaced by a blank generated page.
#
# This is configured by the docket-cups-bridge service:
#   Environment=DOCKET_PRINTER_QUEUE=L3210
#   Environment=DOCKET_SPOOL_DIR=/run/docket
set -euo pipefail

queue="${DOCKET_PRINTER_QUEUE:-L3210}"
spool="${DOCKET_SPOOL_DIR:-/run/docket}"
log="${DOCKET_BRIDGE_LOG:-}"
mkdir -p "$spool"
logline() { [ -n "$log" ] && echo "$(date -Is) $*" >> "$log" || true; }

# The Epson driver's image (imagetoraster) path prints blank pages on this
# model; the same page sent as a PDF prints. Wrap every image in a PDF before
# submitting it.
image_to_pdf() {
  python3 - "$1" "$2" <<'PY'
import sys
from PIL import Image
src, out = sys.argv[1], sys.argv[2]
Image.open(src).convert('RGB').save(out, 'PDF', resolution=200.0)
PY
}

script="$(cd "$(dirname "$0")" && pwd)/$(basename "$0")"
mode="${1:-listen}"

if [ "$mode" = "--worker" ]; then
  # Detached worker: the client socket may already be gone (CUPS can close or
  # reset it as soon as the spool is written). Printing must not die with it.
  work="${2:?worker needs a work directory}"
else
  work="$spool/$(date +%s)-$$"
  mkdir -p "$work"

  # Read the whole job before detaching: socat/CUPS can close the socket as soon
  # as the bytes are delivered, so the worker must own the data from here on.
  cat > "$work/in.bin"
  bytes=$(wc -c < "$work/in.bin")
  logline "job start bytes=$bytes queue=$queue"

  # Empty connection (health probe): nothing to print.
  if [ ! -s "$work/in.bin" ]; then
    logline "empty job"
    rm -rf "$work"
    exit 0
  fi

  if [ "${DOCKET_BRIDGE_DETACH:-1}" = "1" ] && command -v setsid >/dev/null 2>&1; then
    setsid "$script" --worker "$work" >/dev/null 2>&1 < /dev/null &
    exit 0
  fi
fi

kind="$(python3 - "$work/in.bin" <<'PY'
import sys
p = sys.argv[1]
head = open(p, 'rb').read(8)
if head.startswith(b'%PDF'):
    print('pdf')
elif head.startswith(b'\x89PNG'):
    print('png')
elif head.startswith(b'\xff\xd8\xff'):
    print('jpeg')
elif head.startswith(b'%!PS'):
    print('ps')
else:
    print('text')
PY
)"

case "$kind" in
  png|jpeg)
    # The driver's direct image path prints blank on this model; use PDF.
    logline "image -> pdf kind=$kind"
    image_to_pdf "$work/in.bin" "$work/page.pdf"
    lp -d "$queue" -t "Docket" "$work/page.pdf" >/dev/null
    find "$spool" -mindepth 1 -maxdepth 1 -type d -mmin +360 -exec rm -rf {} + 2>/dev/null || true
    exit 0
    ;;
  pdf)
    # Ghostscript in the Epson chain can drop some PDFs (embedded fonts / text
    # editors) and produce a blank page. Rasterise each page first; a page image
    # is the form that prints reliably on this inkjet.
    logline "rasterising pdf"
    if command -v pdftoppm >/dev/null 2>&1; then
      pdftoppm -png -r 200 "$work/in.bin" "$work/page" >/dev/null 2>&1 || true
      for f in "$work"/page-*.png; do
        if [ -f "$f" ]; then
          image_to_pdf "$f" "${f%.png}.pdf"
          lp -d "$queue" -t "Docket" "${f%.png}.pdf" >/dev/null
        fi
      done
      find "$spool" -mindepth 1 -maxdepth 1 -type d -mmin +360 -exec rm -rf {} + 2>/dev/null || true
      exit 0
    fi
    logline "pdftoppm missing, pass-through"
    lp -d "$queue" -t "Docket" "$work/in.bin" >/dev/null
    find "$spool" -mindepth 1 -maxdepth 1 -type d -mmin +360 -exec rm -rf {} + 2>/dev/null || true
    exit 0
    ;;
  ps)
    logline "rasterising postscript"
    if command -v gs >/dev/null 2>&1; then
      gs -q -dNOPAUSE -dBATCH -sDEVICE=png16m -r200 \
        -sOutputFile="$work/page-%d.png" "$work/in.bin" >/dev/null 2>&1 || true
      for f in "$work"/page-*.png; do
        if [ -f "$f" ]; then
          image_to_pdf "$f" "${f%.png}.pdf"
          lp -d "$queue" -t "Docket" "${f%.png}.pdf" >/dev/null
        fi
      done
      find "$spool" -mindepth 1 -maxdepth 1 -type d -mmin +360 -exec rm -rf {} + 2>/dev/null || true
      exit 0
    fi
    logline "gs missing, pass-through"
    lp -d "$queue" -t "Docket" "$work/in.bin" >/dev/null
    find "$spool" -mindepth 1 -maxdepth 1 -type d -mmin +360 -exec rm -rf {} + 2>/dev/null || true
    exit 0
    ;;
esac

render_rc=0
python3 - "$work/in.bin" "$work/page.pdf" <<'PY' || render_rc=$?
import re
import sys
from PIL import Image, ImageDraw, ImageFont

src, out = sys.argv[1], sys.argv[2]
raw = open(src, 'rb').read()

# Decode the print stream as bytes, then strip printer control sequences. Do not
# decode as UTF-8 with replacement: ESC/P2 text is single-byte (usually CP437 or
# Windows-1252), and replacement characters render as noise.
text = raw.decode('latin-1', errors='ignore')
# CSI and two-byte ESC sequences (ESC/POS, ESC/P2 graphics/control).
text = re.sub(r'\x1b\[[0-9;?]*[A-Za-z]', '', text)
text = re.sub(r'\x1b[@-Z\\-_]', '', text)
# ESC commands with a numeric parameter, e.g. ESC x 1, ESC a 0, ESC ! 16.
text = re.sub(r'\x1b[ -/][0-9;]*', '', text)
text = text.replace('\r\n', '\n').replace('\r', '\n')
# Drop remaining C0 controls except tab/newline.
text = ''.join(ch for ch in text if ch in '\n\t' or ord(ch) >= 0x20)

lines = text.split('\n')
if not any(line.strip() for line in lines):
    # No readable text: signal the shell to pass the original bytes through.
    sys.exit(3)

# A4 at 200 dpi.
W, H = 1654, 2339
img = Image.new('RGB', (W, H), 'white')
draw = ImageDraw.Draw(img)
font = ImageFont.truetype('/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf', 26)

y = 90
line_h = 34
max_w = W - 160
for line in lines:
    while line and draw.textlength(line, font=font) > max_w:
        line = line[:-1]
    draw.text((80, y), line, fill='black', font=font)
    y += line_h
    if y > H - 90:
        break

img.save(out, 'PDF', resolution=200.0)
PY

if [ "$render_rc" -eq 3 ]; then
  # Binary/raster job: preserve the original bytes for the printer driver.
  logline "no text, raw pass-through"
  lp -d "$queue" -t "Docket" -o raw "$work/in.bin" >/dev/null
elif [ "$render_rc" -ne 0 ]; then
  logline "render failed rc=$render_rc, raw pass-through"
  lp -d "$queue" -t "Docket" -o raw "$work/in.bin" >/dev/null
else
  logline "raster text pdf"
  lp -d "$queue" -t "Docket" "$work/page.pdf" >/dev/null
fi
logline "job done"

# Keep recent spools for CUPS; prune old ones.
find "$spool" -mindepth 1 -maxdepth 1 -type d -mmin +360 -exec rm -rf {} + 2>/dev/null || true
