package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/tabeza/fast/internal/cloud"
	"github.com/tabeza/fast/internal/config"
	"github.com/tabeza/fast/internal/format"
	"github.com/tabeza/fast/internal/logger"
	"github.com/tabeza/fast/internal/queue"
	"github.com/tabeza/fast/internal/template"
)

const (
	// reparseInterval is how often the agent retries receipts that were captured
	// but never parsed. A venue's format usually gets learned within minutes.
	reparseInterval = 5 * time.Minute

	// reparseBatch bounds each cycle. Server-side parsing costs money, and the
	// backlog is not urgent: those receipts already reached the venue marked
	// "learning".
	reparseBatch = 10
)

// reparseLoop drains the "learning" backlog.
//
// A receipt that could not be parsed is still delivered to Tabeza with
// parsing_state=learning, so nothing is lost, but it is useless until a template
// exists. This loop is what turns a later template (added by staff, promoted by
// the shared library, or paid for with credits) into parsed receipts — without
// the venue having to touch the agent.
func reparseLoop(ctx context.Context, log *logger.Logger, cfg *config.Config, q *queue.Queue, cloudClient *cloud.Client, lookupClient *cloud.Client, tplStore *template.Store) {
	// One pass at startup: a template may already exist for the backlog.
	fetchMissingTemplates(ctx, log, q, lookupClient, tplStore)
	runReparse(ctx, log, cfg, q, cloudClient, tplStore)

	ticker := time.NewTicker(reparseInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// Pick up a template promoted since the last pass before trying to
			// reparse — this is what closes the learning loop without anyone
			// touching the box.
			fetchMissingTemplates(ctx, log, q, lookupClient, tplStore)
			runReparse(ctx, log, cfg, q, cloudClient, tplStore)
		}
	}
}

// fetchMissingTemplates asks the shared library for a promoted template for
// each format still in the learning backlog. A hit is saved to template_dir and
// the next runReparse pass parses the backlog offline with it.
func fetchMissingTemplates(ctx context.Context, log *logger.Logger, q *queue.Queue, lookupClient *cloud.Client, tplStore *template.Store) {
	if lookupClient == nil || tplStore == nil || !tplStore.Enabled() || q == nil {
		return
	}
	keys, err := q.PendingReparseFormats(ctx)
	if err != nil {
		log.Warn("reparse: cannot list pending formats", map[string]interface{}{"error": err.Error()})
		return
	}
	for _, key := range keys {
		if ctx.Err() != nil {
			return
		}
		if _, ok := tplStore.Load(key); ok {
			continue
		}
		lctx, cancel := context.WithTimeout(ctx, 50*time.Second)
		tmpl, lerr := lookupClient.LookupTemplate(lctx, key)
		cancel()
		if lerr != nil {
			log.Warn("reparse: template lookup failed", map[string]interface{}{"format_key": key, "error": lerr.Error()})
			continue
		}
		if tmpl == nil || tmpl.Descriptor == nil {
			continue
		}
		if _, serr := tplStore.SaveDescriptor(key, tmpl.Descriptor); serr != nil {
			log.Warn("reparse: template save failed", map[string]interface{}{"format_key": key, "error": serr.Error()})
			continue
		}
		log.Info("reparse: template downloaded", map[string]interface{}{"format_key": key, "version": tmpl.Version})
	}
}

func runReparse(ctx context.Context, log *logger.Logger, cfg *config.Config, q *queue.Queue, cloudClient *cloud.Client, tplStore *template.Store) {
	if q == nil {
		return
	}
	// Receipts whose format now has a local template come first. Otherwise a
	// full batch of receipts that cannot be parsed (PDF captures, etc.) sits at
	// the front of the queue forever and starves the ones a template can parse.
	var pending []queue.Receipt
	seen := map[int64]bool{}
	if tplStore != nil {
		if keys, kerr := tplStore.Keys(); kerr == nil && len(keys) > 0 {
			if tplPending, terr := q.PendingReparseForFormats(ctx, keys, reparseBatch); terr == nil {
				for _, r := range tplPending {
					pending = append(pending, r)
					seen[r.ID] = true
				}
			}
		}
	}
	rest, err := q.PendingReparse(ctx, reparseBatch)
	if err != nil {
		log.Warn("reparse: cannot read backlog", map[string]interface{}{"error": err.Error()})
		return
	}
	for _, r := range rest {
		if !seen[r.ID] {
			pending = append(pending, r)
		}
	}
	if len(pending) == 0 {
		return
	}
	log.Info("reparse: attempting backlog", map[string]interface{}{"count": len(pending)})

	for _, r := range pending {
		if ctx.Err() != nil {
			return
		}

		// A receipt whose textify failed has no usable text to re-parse. Do not
		// burn attempts (or model credits) on it; it needs a human or a different
		// capture point.
		if strings.HasPrefix(r.RawText, "[RAW:") {
			_ = q.BumpReparseAttempt(ctx, r.ID, "textify produced no text")
			continue
		}

		// 1. Local engine first: free, and a newer binary may parse it now. Items
		// are required; a total alone is not a resolution.
		if rec, _ := format.Extract(r.RawText); len(rec.Items) > 0 && rec.Total > 0 {
			body, _ := json.Marshal(rec)
			if err := q.MarkParsed(ctx, r.ID, string(body), 1.0, "template"); err != nil {
				log.Warn("reparse: mark parsed failed", map[string]interface{}{"id": r.ID, "error": err.Error()})
				continue
			}
			log.Info("reparse: parsed locally", map[string]interface{}{"id": r.ID, "format_key": r.FormatKey})
			markEnrolment(log, cfg, config.StateEnrolled, r.FormatKey, 0)
			continue
		}

		// 2. A learned template. This is the path that makes a topped-up or
		// newly-promoted format drain the backlog without any server call.
		if tplStore != nil {
			if compiled, ok := tplStore.Load(r.FormatKey); ok {
				var raw []byte
				if _, _, blob, _, rerr := q.RawFor(ctx, r.ID); rerr == nil && len(blob) > 0 {
					if plain, gerr := gunzipBytes(blob); gerr == nil {
						raw = plain
					}
				}
				if rec, conf, ok := applyTemplate(compiled, cfg, raw, r.RawText); ok {
					body, _ := json.Marshal(rec)
					if err := q.MarkParsed(ctx, r.ID, string(body), conf, "template"); err != nil {
						log.Warn("reparse: mark parsed failed", map[string]interface{}{"id": r.ID, "error": err.Error()})
						continue
					}
					stampTemplateVersion(log, q, r.ID, compiled.T.Version)
					log.Info("reparse: parsed with template", map[string]interface{}{
						"id": r.ID, "format_key": r.FormatKey, "confidence": conf,
					})
					markEnrolment(log, cfg, config.StateEnrolled, r.FormatKey, compiled.T.Version)
					continue
				}
			}
		}

		// 3. Server-side parse. Skipped when writing offline or standalone.
		if cloudClient == nil || !cfg.Get().OnlineParseEnabled {
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		res, perr := cloudClient.Parse(pctx, r.RawText, r.FormatKey)
		cancel()

		if perr != nil || res == nil || (len(res.Items) == 0 && res.Total == 0) {
			msg := "online parse returned nothing"
			if perr != nil {
				msg = perr.Error()
			}
			log.Warn("reparse: online parse failed", map[string]interface{}{
				"id": r.ID, "format_key": r.FormatKey, "error": msg,
			})
			if err := q.BumpReparseAttempt(ctx, r.ID, msg); err != nil {
				log.Warn("reparse: bump attempt failed", map[string]interface{}{"id": r.ID, "error": err.Error()})
			}
			continue
		}

		fr := format.Receipt{
			Items:         itemsFromOnline(res.Items),
			Subtotal:      res.Subtotal,
			Total:         res.Total,
			ReceiptNumber: res.ReceiptNumber,
			Date:          res.Date,
			Shape:         format.Detect(r.RawText),
		}
		body, _ := json.Marshal(fr)
		conf := 0.9
		if res.Source == "deterministic" {
			conf = 1.0
		}
		if err := q.MarkParsed(ctx, r.ID, string(body), conf, "cloud"); err != nil {
			log.Warn("reparse: mark parsed failed", map[string]interface{}{"id": r.ID, "error": err.Error()})
			continue
		}
		log.Info("reparse: parsed online", map[string]interface{}{"id": r.ID, "format_key": r.FormatKey})
		markEnrolment(log, cfg, config.StateEnrolled, r.FormatKey, 0)

		// Feed the shared library so the next venue on this POS starts enrolled.
		sctx, scancel := context.WithTimeout(ctx, 10*time.Second)
		if serr := cloudClient.SubmitSample(sctx, r.FormatKey, fr.Shape, fr, r.RawText, "reparse"); serr != nil {
			log.Warn("reparse: sample submit failed", map[string]interface{}{"error": serr.Error()})
		}
		scancel()
	}
}
