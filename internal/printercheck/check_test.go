package printercheck

import (
	"strings"
	"testing"
)

// A disabled queue is the case that made the old check lie: the bridge socket
// answered, so the dashboard said "printer reachable" with no paper possible.
func TestParseLpstatPrinterDisabled(t *testing.T) {
	out := "printer L3210 disabled since Tue 08 Dec 2026 11:08:05 PM EAT -\n\tUnplugged or turned off\n"

	ok, detail := ParseLpstatPrinter(out, "L3210")
	if ok {
		t.Fatalf("expected printer_ok=false for a disabled queue, got true (%s)", detail)
	}
	if !strings.Contains(detail, "L3210") {
		t.Errorf("detail should name the queue: %q", detail)
	}
	if !strings.Contains(detail, "Unplugged or turned off") {
		t.Errorf("detail should carry the CUPS reason: %q", detail)
	}
}

func TestParseLpstatPrinterReady(t *testing.T) {
	cases := map[string]string{
		"idle":     "printer L3210 is idle.  enabled since Tue 08 Dec 2026 11:09:00 PM EAT\n",
		"printing": "printer L3210 now printing L3210-42.  enabled since Tue 08 Dec 2026 11:09:00 PM EAT\n",
	}
	for name, out := range cases {
		ok, detail := ParseLpstatPrinter(out, "L3210")
		if !ok {
			t.Errorf("%s: expected printer_ok=true, got false (%s)", name, detail)
		}
	}
}

func TestParseLpstatPrinterMissing(t *testing.T) {
	out := "lpstat: Invalid destination name in list \"NOPE\".\n"

	ok, detail := ParseLpstatPrinter(out, "NOPE")
	if ok {
		t.Fatal("expected printer_ok=false for an unknown queue")
	}
	if !strings.Contains(detail, "not found") {
		t.Errorf("detail should say the queue was not found: %q", detail)
	}
}

func TestParseLpstatPrinterEmpty(t *testing.T) {
	if ok, _ := ParseLpstatPrinter("", "L3210"); ok {
		t.Fatal("expected printer_ok=false when lpstat says nothing")
	}
}

func TestIsLoopbackAddr(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:9102":     true,
		"localhost:9102":     true,
		"[::1]:9102":         true,
		"192.168.1.100:9100": false,
		"printer.local:9100": false,
		"":                   false,
	}
	for addr, want := range cases {
		if got := IsLoopbackAddr(addr); got != want {
			t.Errorf("IsLoopbackAddr(%q) = %v, want %v", addr, got, want)
		}
	}
}
