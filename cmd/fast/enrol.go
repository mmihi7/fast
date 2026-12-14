package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/tabeza/fast/internal/cloud"
	"github.com/tabeza/fast/internal/config"
	"github.com/tabeza/fast/internal/format"
	"github.com/tabeza/fast/internal/interceptor"
	"github.com/tabeza/fast/internal/logger"
	"github.com/tabeza/fast/internal/template"
	"github.com/tabeza/fast/internal/textifier"
)

// runEnrol is the install-time learning step.
//
// This is the only place in Docket's lifetime where a model may be involved, and
// it runs on the server: the agent captures a handful of real receipts, derives
// each format's structural key, asks Tabeza for a matching template (which the
// server may have authored with a model), and stores a small profile. Runtime
// parsing stays deterministic — no model, no weights, no download.
//
// Exit codes: 0 enrolled/learning profile written, 1 error, 2 no samples.
func runEnrol(args []string) int {
	fs := flag.NewFlagSet("enrol", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	configDefault := "/etc/docket/config.json"
	if v := os.Getenv("DOCKET_CONFIG"); v != "" {
		configDefault = v
	}

	var (
		configPath = fs.String("config", configDefault, "Path to config file (DOCKET_CONFIG)")
		want       = fs.Int("samples", 5, "Number of receipts to capture")
		timeout    = fs.Duration("timeout", 10*time.Minute, "Give up after this long")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *want < 1 {
		fmt.Fprintln(os.Stderr, "enrol: -samples must be at least 1")
		return 2
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "enrol: %v\n", err)
		return 1
	}
	if cfg.ConfigPath == "" {
		cfg.ConfigPath = *configPath
	}

	log, err := logger.New("", logger.InfoLevel)
	if err != nil {
		fmt.Fprintf(os.Stderr, "enrol: logger: %v\n", err)
		return 1
	}

	txt := textifier.New(cfg.PrinterCodePage, cfg.PrinterType)
	tplStore := template.NewStore(cfg.TemplateDir)
	ch := make(chan []byte, 8)

	icpt, err := interceptor.New(
		string(cfg.CaptureMode),
		cfg.ListenAddr,
		cfg.PrinterAddr,
		cfg.USBDevice,
		cfg.USBForward,
		cfg.FilePath,
		cfg.SerialPort,
		cfg.SerialBaud,
		func(data []byte) {
			select {
			case ch <- data:
			default:
				log.Warn("enrol: sample dropped (buffer full)")
			}
		},
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "enrol: %v\n", err)
		return 1
	}
	if err := icpt.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "enrol: cannot capture in %s mode: %v\n", cfg.CaptureMode, err)
		fmt.Fprintln(os.Stderr, "       if the agent is already running, stop it first — it owns the capture port.")
		return 1
	}
	defer icpt.Stop()

	fmt.Printf("%s enrolment\n", product)
	fmt.Printf("  capture: %s (%s)\n", cfg.CaptureMode, deviceDesc(cfg))
	fmt.Printf("  need:    %d receipt(s), timeout %s\n\n", *want, *timeout)
	fmt.Println("Print real receipts at the till now (or replay a sample file). Ctrl-C to stop.")
	fmt.Println()

	keys := map[string]int{}
	parsed := map[string]int{}
	examples := map[string]string{}
	got := 0

	deadline := time.After(*timeout)
loop:
	for got < *want {
		select {
		case data := <-ch:
			text, cerr := txt.Convert(data)
			if cerr != nil || text == "" {
				log.Warn("enrol: could not textify sample", map[string]interface{}{"bytes": len(data)})
				continue
			}
			key := format.DeriveKey(text)
			rec, _ := format.Extract(text)
			ok := len(rec.Items) > 0 || rec.Total > 0

			keys[key]++
			if ok {
				parsed[key]++
			}
			if _, seen := examples[key]; !seen {
				examples[key] = text
			}
			got++

			status := "needs a template"
			if ok {
				status = fmt.Sprintf("%d item(s), %.2f", len(rec.Items), rec.Total)
			}
			fmt.Printf("  [%d/%d] %s  %s\n", got, *want, shortKey(key), status)
		case <-deadline:
			fmt.Fprintf(os.Stderr, "\nTimed out after %s with %d/%d samples.\n", *timeout, got, *want)
			break loop
		}
	}

	if got == 0 {
		fmt.Fprintln(os.Stderr, "\nNo receipts captured. Check the capture mode and that the till prints to the configured target.")
		return 2
	}

	dominant := dominantKey(keys)
	example := examples[dominant]

	// Ask Tabeza whether this format already has a promoted template, and submit
	// a sample when it does not so the shared library can learn it.
	templateVersion := 0
	cloudParsed := false
	var cloudClient *cloud.Client
	if !cfg.Standalone && cfg.OnlineParseEnabled {
		cloudClient = cloud.New(cfg.CloudEndpoint, cfg.APIKey, cfg.BarID)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		tmpl, lerr := cloudClient.LookupTemplate(ctx, dominant)
		cancel()
		switch {
		case lerr != nil:
			log.Warn("enrol: template lookup failed", map[string]interface{}{"error": lerr.Error()})
		case tmpl != nil:
			templateVersion = tmpl.Version
			fmt.Printf("\nTemplate found for %s (version %d, status %s).\n", shortKey(dominant), tmpl.Version, tmpl.Status)
			// Persist it: the model ran once, and every later receipt parses
			// offline from this file.
			if tplStore.Enabled() && tmpl.Descriptor != nil {
				if _, serr := tplStore.SaveDescriptor(dominant, tmpl.Descriptor); serr != nil {
					log.Warn("enrol: template save failed", map[string]interface{}{"error": serr.Error()})
					fmt.Printf("  could not save template: %v\n", serr)
				} else {
					fmt.Printf("  saved to %s\n", tplStore.Path(dominant))
				}
			}
		default:
			fmt.Printf("\nNo template yet for %s — submitting a sample for the shared library.\n", shortKey(dominant))
			pctx, pcancel := context.WithTimeout(context.Background(), 20*time.Second)
			res, perr := cloudClient.Parse(pctx, example, dominant)
			pcancel()
			if perr == nil && res != nil && (len(res.Items) > 0 || res.Total > 0) {
				cloudParsed = true
				shape := format.Detect(example)
				rec := format.Receipt{
					Items:         itemsFromOnline(res.Items),
					Subtotal:      res.Subtotal,
					Total:         res.Total,
					ReceiptNumber: res.ReceiptNumber,
					Date:          res.Date,
					Shape:         shape,
				}
				sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
				if serr := cloudClient.SubmitSample(sctx, dominant, shape, rec, example, "enrol"); serr != nil {
					log.Warn("enrol: sample submit failed", map[string]interface{}{"error": serr.Error()})
				}
				scancel()
				fmt.Println("Sample submitted — the format is now available to other venues on this POS.")
			} else if perr != nil {
				log.Warn("enrol: online parse failed", map[string]interface{}{"error": perr.Error()})
			}
		}
	}

	// Enrolled means: this venue has a working path for its format right now —
	// either a local template or a successful server-side parse. Otherwise the
	// profile is written as "learning" and stays visible.
	state := config.StateLearning
	if parsed[dominant] > 0 || templateVersion > 0 || cloudParsed {
		state = config.StateEnrolled
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if err := cfg.Update(func(c *config.Config) {
		c.Enrolment = config.Enrolment{
			State:           state,
			FormatKey:       dominant,
			TemplateVersion: templateVersion,
			Samples:         got,
			LearnedAt:       now,
		}
	}); err != nil {
		fmt.Fprintf(os.Stderr, "\nenrol: could not save profile: %v\n", err)
		return 1
	}

	fmt.Println()
	printFormatSummary(keys, parsed)
	fmt.Printf("Profile written to %s\n", profilePath(*configPath))
	fmt.Printf("  state:      %s\n", state)
	fmt.Printf("  format key: %s\n", dominant)
	if templateVersion > 0 {
		fmt.Printf("  template:   version %d\n", templateVersion)
	}
	fmt.Println()

	switch state {
	case config.StateEnrolled:
		fmt.Println("Ready. Start the agent and it will parse this format deterministically.")
	case config.StateLearning:
		fmt.Println("Captured, but no template parses this format yet.")
		fmt.Println("Receipts will still sync — marked \"learning\" — and appear in Tabeza's")
		fmt.Println("unmatched receipts for review. Re-run `docket enrol` once a template exists.")
	}
	return 0
}

// printFormatSummary shows every distinct format seen during enrolment. Two
// formats usually means two tills, or a POS printing different slip types.
func printFormatSummary(keys, parsed map[string]int) {
	type row struct {
		key    string
		total  int
		parsed int
	}
	rows := make([]row, 0, len(keys))
	for k, n := range keys {
		rows = append(rows, row{key: k, total: n, parsed: parsed[k]})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].total != rows[j].total {
			return rows[i].total > rows[j].total
		}
		return rows[i].key < rows[j].key
	})

	fmt.Printf("Formats seen (%d):\n", len(rows))
	for _, r := range rows {
		verdict := "needs template"
		if r.parsed > 0 {
			verdict = "parses locally"
		}
		fmt.Printf("  %s  %d/%d  %s\n", shortKey(r.key), r.parsed, r.total, verdict)
	}
	if len(rows) > 1 {
		fmt.Println("\nNote: more than one format was seen. Enrol on each till, or confirm")
		fmt.Println("      both formats are supported before rolling out.")
	}
	fmt.Println()
}

func dominantKey(keys map[string]int) string {
	best, bestCount := "", -1
	for k, n := range keys {
		if n > bestCount || (n == bestCount && k < best) {
			best, bestCount = k, n
		}
	}
	return best
}

func shortKey(key string) string {
	if len(key) > 16 {
		return key[:16]
	}
	return key
}

// profilePath reports where the enrolment profile lands, so an installer can
// verify the install instead of guessing.
func profilePath(configPath string) string {
	if configPath == "" {
		return "(environment only)"
	}
	return configPath
}
