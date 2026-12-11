// Package printercheck answers one question honestly: can paper actually come
// out of the printer right now?
//
// The agent being alive is not the same as the printer being reachable. In TCP
// mode the configured address may be a local CUPS bridge, which accepts
// connections whether or not the printer is plugged in. That is why the check
// prefers lpstat on the real CUPS queue (cups_queue) and only dials a network
// printer when there is no queue to ask.
package printercheck

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/tabeza/fast/internal/config"
)

// Result is the printer verdict plus enough context for a dashboard tooltip.
type Result struct {
	OK          bool
	Detail      string
	Check       string // "cups", "tcp", "usb", "serial", "file", or ""
	Queue       string
	CaptureMode string
}

// Check inspects the printer for the given configuration. It never panics and
// never assumes success: an unknown state is reported as not-OK.
func Check(ctx context.Context, c config.Config) Result {
	res := Result{CaptureMode: string(c.CaptureMode)}

	switch c.CaptureMode {
	case config.ModeTCP:
		// A CUPS queue is the honest check. The bridge socket answers whether
		// or not the printer is plugged in, so dialling it only proves the
		// bridge is running. Ask CUPS first.
		if queue := ResolveCUPSQueue(&c); queue != "" {
			ok, detail, err := CheckCUPSQueue(ctx, queue)
			if err == nil {
				res.Check = "cups"
				res.Queue = queue
				res.OK = ok
				res.Detail = detail
				return res
			}
			if strings.TrimSpace(c.CUPSQueue) != "" {
				// Explicitly configured: never fall back to a dial that cannot
				// prove anything about paper.
				res.Check = "cups"
				res.Queue = queue
				res.Detail = fmt.Sprintf("Cannot query CUPS queue %s: %v", queue, err)
				return res
			}
		}

		conn, err := net.DialTimeout("tcp", c.PrinterAddr, 2*time.Second)
		if err != nil {
			res.Check = "tcp"
			res.Detail = fmt.Sprintf("Cannot reach printer at %s: %v", c.PrinterAddr, err)
			return res
		}
		conn.Close()
		res.Check = "tcp"
		res.OK = true
		res.Detail = fmt.Sprintf("Printer reachable at %s", c.PrinterAddr)
		return res

	case config.ModeUSB:
		res.Check = "usb"
		if _, err := os.Stat(c.USBDevice); err != nil {
			res.Detail = fmt.Sprintf("USB device not found: %s", c.USBDevice)
			return res
		}
		res.OK = true
		res.Detail = fmt.Sprintf("USB device present: %s", c.USBDevice)
		return res

	case config.ModeSerial:
		res.Check = "serial"
		if _, err := os.Stat(c.SerialPort); err != nil {
			res.Detail = fmt.Sprintf("Serial port not found: %s", c.SerialPort)
			return res
		}
		res.OK = true
		res.Detail = fmt.Sprintf("Serial port present: %s", c.SerialPort)
		return res

	case config.ModeFile:
		res.Check = "file"
		if _, err := os.Stat(c.FilePath); os.IsNotExist(err) {
			res.Detail = fmt.Sprintf("File path configured: %s (file does not exist yet)", c.FilePath)
		} else {
			res.Detail = fmt.Sprintf("File path configured: %s", c.FilePath)
		}
		// File mode always reports ok — it is a testing mode.
		res.OK = true
		return res
	}

	res.Detail = "Unknown capture mode"
	return res
}

// ResolveCUPSQueue returns the CUPS destination the check should inspect.
// An explicit cups_queue always wins. Otherwise a loopback printer_addr is a
// local print bridge, never the printer itself, so the system default is the
// only thing that might know whether paper can come out.
func ResolveCUPSQueue(c *config.Config) string {
	if q := strings.TrimSpace(c.CUPSQueue); q != "" {
		return q
	}
	if c.CaptureMode != config.ModeTCP || !IsLoopbackAddr(c.PrinterAddr) {
		return ""
	}
	return DefaultCUPSQueue()
}

// IsLoopbackAddr reports whether host:port points at this machine.
func IsLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		host = strings.TrimSpace(addr)
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// DefaultCUPSQueue reads "lpstat -d". Empty when CUPS has no default or lpstat
// is not installed (distroless containers).
func DefaultCUPSQueue() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "lpstat", "-d").Output()
	if err != nil {
		return ""
	}
	const prefix = "system default destination:"
	line := strings.TrimSpace(string(out))
	if !strings.HasPrefix(line, prefix) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(line, prefix))
}

// CheckCUPSQueue asks lpstat for one queue's state. lpstat exits 0 even when a
// queue is disabled, so the output text is the signal, not the status code.
func CheckCUPSQueue(ctx context.Context, queue string) (bool, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "lpstat", "-p", queue).CombinedOutput()
	if errors.Is(err, exec.ErrNotFound) {
		return false, "", err
	}
	text := string(out)
	if err != nil && strings.TrimSpace(text) == "" {
		return false, fmt.Sprintf("lpstat failed: %v", err), nil
	}
	ok, detail := ParseLpstatPrinter(text, queue)
	return ok, detail, nil
}

// ParseLpstatPrinter turns "lpstat -p <queue>" output into a verdict. Kept pure
// so it can be tested without a CUPS server.
func ParseLpstatPrinter(out, queue string) (bool, string) {
	text := strings.TrimSpace(out)
	lower := strings.ToLower(text)

	switch {
	case text == "":
		return false, fmt.Sprintf("CUPS queue %s reported no state", queue)
	case strings.Contains(lower, "invalid destination"),
		strings.Contains(lower, "unknown destination"),
		strings.Contains(lower, "not found"):
		return false, fmt.Sprintf("CUPS queue %s not found", queue)
	case strings.Contains(lower, "disabled since"):
		return false, fmt.Sprintf("CUPS queue %s is disabled%s", queue, CupsReason(text))
	case strings.Contains(lower, " is idle"),
		strings.Contains(lower, "now printing"),
		strings.Contains(lower, "is processing"):
		return true, fmt.Sprintf("CUPS queue %s is ready", queue)
	}
	return false, fmt.Sprintf("CUPS queue %s is not accepting jobs: %s", queue, FirstLine(text))
}

// CupsReason extracts the reason lpstat prints after the disabled timestamp:
// "printer L3210 disabled since ... - Unplugged or turned off".
func CupsReason(out string) string {
	idx := strings.Index(out, " -")
	if idx < 0 {
		return ""
	}
	reason := strings.Join(strings.Fields(out[idx+2:]), " ")
	if reason == "" {
		return ""
	}
	return ": " + reason
}

// FirstLine returns the first non-empty line of s.
func FirstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}
