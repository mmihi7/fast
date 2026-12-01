package queue

import (
	"context"
	"os"
	"testing"
	"time"
)

// Retaining the original job is what makes a bad decode recoverable.
func TestRawRetentionAndPrune(t *testing.T) {
	dbPath := "test_raw.db"
	defer os.Remove(dbPath)
	defer os.Remove(dbPath + "-shm")
	defer os.Remove(dbPath + "-wal")

	q, err := New(dbPath)
	if err != nil {
		t.Fatalf("new queue: %v", err)
	}
	defer q.Close()

	ctx := context.Background()
	id, err := q.EnqueueWithSource(ctx, "venue-1", "garbled text", "", 0, "v1-x", "manual", true)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	blob := []byte{0x1f, 0x8b, 0x08, 0x00}
	if err := q.AttachRaw(ctx, id, "raster", blob, "gzip", false); err != nil {
		t.Fatalf("attach raw: %v", err)
	}

	kind, encoding, got, truncated, err := q.RawFor(ctx, id)
	if err != nil {
		t.Fatalf("raw for: %v", err)
	}
	if kind != "raster" || encoding != "gzip" || truncated {
		t.Errorf("metadata: kind=%q encoding=%q truncated=%v", kind, encoding, truncated)
	}
	if len(got) != len(blob) {
		t.Errorf("blob length: got %d want %d", len(got), len(blob))
	}

	n, err := q.RawRetainedCount(ctx)
	if err != nil {
		t.Fatalf("retained count: %v", err)
	}
	if n != 1 {
		t.Errorf("retained count: got %d want 1", n)
	}

	// Nothing expires yet.
	pruned, err := q.PruneRaw(ctx, time.Now().Add(-30*24*time.Hour))
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if pruned != 0 {
		t.Errorf("pruned %d rows that should have been in the window", pruned)
	}

	// Everything older than "now" expires.
	pruned, err = q.PruneRaw(ctx, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if pruned != 1 {
		t.Fatalf("pruned %d rows, want 1", pruned)
	}

	if _, _, remaining, _, err := q.RawFor(ctx, id); err != nil {
		t.Fatalf("raw for after prune: %v", err)
	} else if len(remaining) != 0 {
		t.Errorf("bytes should be gone, got %d", len(remaining))
	}

	// The textified receipt survives pruning.
	got2, err := q.Get(ctx, id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got2.RawText != "garbled text" {
		t.Errorf("raw_text should be retained: %q", got2.RawText)
	}
}
