package textifier

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Textifier converts raw printer bytes into clean plain text.
type Textifier struct {
	CodePage    string
	PrinterType string // "thermal" (ESC/POS) or "inkjet" (ESC/P2)
}

// New creates a Textifier.
func New(codePage, printerType string) *Textifier {
	if printerType == "" {
		printerType = "thermal"
	}
	return &Textifier{CodePage: codePage, PrinterType: printerType}
}

// Convert transforms printer bytes into plain text.
// Convert turns raw printer bytes into text.
func (t *Textifier) Convert(data []byte) (string, error) {
	switch t.PrinterType {
	case "inkjet", "escp2":
		return t.convertESCP2(data)
	default:
		return t.convertESCPOS(data)
	}
}

// LooksRaster reports whether a captured job is likely an image rather than text.
//
// ESC/POS bit-image commands mean the receipt was never text: the POS sent a
// bitmap row by row. No text parser — and no text-LLM repair step — can read
// that; it needs rendering or a vision model. Detecting it at capture is what
// lets the server choose the right track instead of guessing from noise.
func LooksRaster(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	for i := 0; i+2 < len(data); i++ {
		switch {
		case data[i] == 0x1D && data[i+1] == 0x76 && (data[i+2] == 0x30 || data[i+2] == 0x31):
			return true // GS v 0 / GS v 1 raster image
		case data[i] == 0x1B && data[i+1] == 0x2A:
			return true // ESC * bit-image
		case data[i] == 0x1B && data[i+1] == 0x28 && data[i+2] == 0x47:
			return true // ESC ( G graphics mode (ESC/P2)
		}
	}

	// Fallback: a stream that is mostly non-printable is not a text job.
	nonText := 0
	for _, b := range data {
		if b != 0x09 && b != 0x0A && b != 0x0D && (b < 0x20 || b == 0x7F) {
			nonText++
		}
	}
	return float64(nonText)/float64(len(data)) > 0.30
}

// convertESCPOS handles thermal receipt printers.
func (t *Textifier) convertESCPOS(data []byte) (string, error) {
	var out bytes.Buffer
	i := 0
	for i < len(data) {
		b := data[i]

		// Printable ASCII and whitespace
		if (b >= 0x20 && b <= 0x7E) || b == 0x09 || b == 0x0A || b == 0x0D {
			out.WriteByte(b)
			i++
			continue
		}

		// High bytes (code page)
		if b >= 0x80 {
			r, size, err := t.decodeRune(data[i:])
			if err != nil {
				i++
				continue
			}
			out.WriteRune(r)
			i += size
			continue
		}

		// ESC sequences
		if b == 0x1B {
			consumed := t.handleESC(data[i:])
			i += consumed
			continue
		}

		// GS sequences
		if b == 0x1D {
			consumed := t.handleGS(data[i:])
			i += consumed
			continue
		}

		// FS sequences
		if b == 0x1C {
			consumed := t.handleFS(data[i:])
			i += consumed
			continue
		}

		i++
	}

	text := out.String()
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return text, nil
}

// convertESCP2 handles Epson inkjet/ESC-P2 printers.
// ESC/P2 is more graphics-oriented, but text jobs still contain readable text.
func (t *Textifier) convertESCP2(data []byte) (string, error) {
	var out bytes.Buffer
	i := 0
	for i < len(data) {
		b := data[i]

		// Printable ASCII
		if b >= 0x20 && b <= 0x7E {
			out.WriteByte(b)
			i++
			continue
		}

		// Newlines and tabs
		if b == 0x0A || b == 0x0D || b == 0x09 {
			out.WriteByte(b)
			i++
			continue
		}

		// ESC sequences in ESC/P2
		if b == 0x1B {
			consumed := t.handleESCP2(data[i:])
			i += consumed
			continue
		}

		// Skip other control bytes and graphics data
		i++
	}

	text := out.String()
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return text, nil
}

func (t *Textifier) decodeRune(data []byte) (rune, int, error) {
	if len(data) == 0 {
		return utf8.RuneError, 0, fmt.Errorf("empty")
	}
	b := data[0]
	if b < 0x80 {
		return rune(b), 1, nil
	}

	// The codepage is part of the learned template, not a guess: a POS that
	// prints CP437 through a windows-1252 decoder produces mojibake that no
	// repair rule can recover.
	switch strings.ToLower(strings.TrimSpace(t.CodePage)) {
	case "utf-8", "utf8":
		r, size := utf8.DecodeRune(data)
		if r == utf8.RuneError && size <= 1 {
			return utf8.RuneError, 1, nil
		}
		return r, size, nil
	case "cp437", "ibm437", "437":
		return cp437ToRune(b), 1, nil
	default:
		return windows1252ToRune(b), 1, nil
	}
}

// cp437Upper is bytes 0x80–0xFF of code page 437, the classic DOS/printer
// codepage many POS systems still emit.
const cp437Upper = "ÇüéâäàåçêëèïîìÄÅÉæÆôöòûùÿÖÜ¢£¥₧ƒáíóúñÑªº¿⌐¬½¼¡«»" +
	"░░▓│┤╡╢╖╕╣║╗╝╜╛┐└┴┬├─┼╞╟╚╔╩╦╠═╬╧" +
	"╨╤╥╙╘╒╓╫╪┘┌█▄▌▐▀αßΓπΣσµτΦΘ" +
	"Ωδ∞φε∩≡±≥≤⌠⌡÷≈°∙·√ⁿ²■\u00a0"

var cp437Table = []rune(cp437Upper)

// cp437ToRune maps a high byte to its CP437 rune.
func cp437ToRune(b byte) rune {
	i := int(b) - 0x80
	if i < 0 || i >= len(cp437Table) {
		return rune(b)
	}
	return cp437Table[i]
}

// CodePage437Len is exported for tests: the table must cover exactly 0x80–0xFF.
func CodePage437Len() int { return len(cp437Table) }

func (t *Textifier) handleESC(data []byte) int {
	if len(data) < 2 {
		return len(data)
	}
	switch data[1] {
	case '@', 'E', 'F', 'G', 'H', 'M', 'a', 'd', '{', '2', '3', '0', '1', 'A', 'B', 'C', 'D':
		return 2
	case '-', 't':
		if len(data) > 2 {
			return 3
		}
	}
	return min(2, len(data))
}

func (t *Textifier) handleGS(data []byte) int {
	if len(data) < 2 {
		return len(data)
	}
	switch data[1] {
	case 'V':
		if len(data) > 2 && (data[2] == 0 || data[2] == 1) {
			return 3
		}
		return 2
	case 'k':
		if len(data) > 3 {
			return 4 + int(data[3])
		}
	case '!', 'L', 'l':
		return 2
	}
	return min(2, len(data))
}

func (t *Textifier) handleFS(data []byte) int {
	if len(data) < 2 {
		return len(data)
	}
	return 2
}

// handleESCP2 handles ESC/P2 specific sequences.
func (t *Textifier) handleESCP2(data []byte) int {
	if len(data) < 2 {
		return len(data)
	}
	switch data[1] {
	case '@': // Initialize
		return 2
	case 'G': // Set graphics mode
		if len(data) > 2 {
			return 3
		}
	case '*': // Graphics data
		if len(data) > 4 {
			// Skip large graphics blocks
			return 5 + int(data[2]) + int(data[3])*256
		}
	case 'K', 'L', 'Y', 'Z': // Raster graphics
		if len(data) > 2 {
			return 3 + int(data[2]) + int(data[3])*256
		}
	case 'x': // Select LQ/Draft
		if len(data) > 2 {
			return 3
		}
	case 'p': // Proportional mode
		if len(data) > 2 {
			return 3
		}
	case 'l': // Left margin
		if len(data) > 2 {
			return 3
		}
	case 'Q': // Right margin
		if len(data) > 2 {
			return 3
		}
	case 'k': // Select font
		if len(data) > 2 {
			return 3
		}
	}
	// Default: skip ESC + next byte
	return min(2, len(data))
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func windows1252ToRune(b byte) rune {
	switch b {
	case 0x80:
		return '\u20AC'
	case 0x82:
		return '\u201A'
	case 0x83:
		return '\u0192'
	case 0x84:
		return '\u201E'
	case 0x85:
		return '\u2026'
	case 0x86:
		return '\u2020'
	case 0x87:
		return '\u2021'
	case 0x88:
		return '\u02C6'
	case 0x89:
		return '\u2030'
	case 0x8A:
		return '\u0160'
	case 0x8B:
		return '\u2039'
	case 0x8C:
		return '\u0152'
	case 0x8E:
		return '\u017D'
	case 0x91:
		return '\u2018'
	case 0x92:
		return '\u2019'
	case 0x93:
		return '\u201C'
	case 0x94:
		return '\u201D'
	case 0x95:
		return '\u2022'
	case 0x96:
		return '\u2013'
	case 0x97:
		return '\u2014'
	case 0x98:
		return '\u02DC'
	case 0x99:
		return '\u2122'
	case 0x9A:
		return '\u0161'
	case 0x9B:
		return '\u203A'
	case 0x9C:
		return '\u0153'
	case 0x9E:
		return '\u017E'
	case 0x9F:
		return '\u0178'
	default:
		return rune(b)
	}
}
