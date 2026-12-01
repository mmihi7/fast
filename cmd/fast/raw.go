package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"time"

	"github.com/tabeza/fast/internal/config"
	"github.com/tabeza/fast/internal/logger"
	"github.com/tabeza/fast/internal/queue"
	"github.com/tabeza/fast/internal/textifier"
)

const rawEncodingGzip = "gzip"

// attachRaw keeps the original print job alongside the textified receipt.
//
// This is the difference between a bad decode being recoverable and being
// permanent. ESC/POS textification silently drops what it cannot read and never
// returns an error, so a wrong codepage produces plausible garbage and the real
// bytes are the only evidence of what the receipt said. Keeping them lets a
// venue's backlog be reprocessed later — by a repaired text pipeline, by a local
// renderer, or by a server-side vision model (see PARSING.md).
func attachRaw(log *logger.Logger, cfg *config.Config, q *queue.Queue, id int64, data []byte) {
	if id == 0 || !cfg.RetainRawBytes || len(data) == 0 {
		return
	}

	kind := "text"
	if textifier.LooksRaster(data) {
		kind = "raster"
	}

	truncated := false
	if max := cfg.RetainRawMaxKB * 1024; max > 0 && len(data) > max {
		data = data[:max]
		truncated = true
	}

	blob, err := gzipBytes(data)
	if err != nil {
		log.Warn("raw: compress failed", map[string]interface{}{"id": id, "error": err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := q.AttachRaw(ctx, id, kind, blob, rawEncodingGzip, truncated); err != nil {
		log.Warn("raw: attach failed", map[string]interface{}{"id": id, "error": err.Error()})
		return
	}
	log.Debug("raw: retained", map[string]interface{}{
		"id": id, "kind": kind, "bytes": len(data), "truncated": truncated,
	})
}

func gzipBytes(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// gunzipBytes restores a retained job for re-decoding (codepage change) or a
// server-side vision pass.
func gunzipBytes(b []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}

// pruneRawLoop enforces the retention window. Raw jobs contain customer data, so
// they expire; the textified receipt stays for reconciliation.
func pruneRawLoop(ctx context.Context, log *logger.Logger, cfg *config.Config, q *queue.Queue) {
	prune := func() {
		if !cfg.RetainRawBytes || cfg.RetainRawDays <= 0 {
			return
		}
		cutoff := time.Now().Add(-time.Duration(cfg.RetainRawDays) * 24 * time.Hour)
		pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		n, err := q.PruneRaw(pctx, cutoff)
		cancel()
		if err != nil {
			log.Warn("raw: prune failed", map[string]interface{}{"error": err.Error()})
			return
		}
		if n > 0 {
			log.Info("raw: pruned expired captures", map[string]interface{}{"rows": n, "days": cfg.RetainRawDays})
		}
	}

	prune()
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			prune()
		}
	}
}
