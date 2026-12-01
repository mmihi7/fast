package queue

import (
	"context"
	"os"
	"testing"
)

// The "learning" backlog: a receipt is delivered unparsed, then re-parsed later
// once a template exists. These are the hooks the reparse loop depends on.
func TestReparseLifecycle(t *testing.T) {
	dbPath := "test_reparse.db"
	defer os.Remove(dbPath)
	defer os.Remove(dbPath + "-shm")
	defer os.Remove(dbPath + "-wal")

	q, err := New(dbPath)
	if err != nil {
		t.Fatalf("new queue: %v", err)
	}
	defer q.Close()

	ctx := context.Background()

	id, err := q.EnqueueWithSource(ctx, "venue-1", "NAIVAS\nBREAD\n", "", 0, "v1-abc", "manual", true)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	pending, err := q.PendingReparse(ctx, 10)
	if err != nil {
		t.Fatalf("pending reparse: %v", err)
	}
	if len(pending) != 1 || pending[0].ID != id {
		t.Fatalf("expected the queued receipt in the backlog, got %+v", pending)
	}

	if err := q.MarkParsed(ctx, id, `{"total":42.00}`, 1.0, "cloud"); err != nil {
		t.Fatalf("mark parsed: %v", err)
	}

	pending, err = q.PendingReparse(ctx, 10)
	if err != nil {
		t.Fatalf("pending reparse after parse: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("receipt should have left the backlog, got %d", len(pending))
	}

	got, err := q.Get(ctx, id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ReparsePending {
		t.Error("reparse_pending should be cleared")
	}
	if got.Confidence != 1.0 {
		t.Errorf("confidence: got %v", got.Confidence)
	}
	if got.ParserSource != "cloud" {
		t.Errorf("parser_source: got %q", got.ParserSource)
	}
	if got.SyncStatus != "pending" {
		t.Errorf("sync_status: got %q, want pending so the richer payload is delivered", got.SyncStatus)
	}
}

// A format that keeps failing must stop asking: server-side parsing costs money.
func TestReparseAttemptsAreBounded(t *testing.T) {
	dbPath := "test_reparse_bound.db"
	defer os.Remove(dbPath)
	defer os.Remove(dbPath + "-shm")
	defer os.Remove(dbPath + "-wal")

	q, err := New(dbPath)
	if err != nil {
		t.Fatalf("new queue: %v", err)
	}
	defer q.Close()

	ctx := context.Background()
	id, err := q.EnqueueWithSource(ctx, "venue-1", "mystery receipt", "", 0, "v1-x", "manual", true)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	for i := 0; i < maxReparseAttempts; i++ {
		pending, err := q.PendingReparse(ctx, 10)
		if err != nil {
			t.Fatalf("pending: %v", err)
		}
		if len(pending) != 1 {
			t.Fatalf("attempt %d: expected the receipt to still be eligible", i+1)
		}
		if err := q.BumpReparseAttempt(ctx, id, "no luck"); err != nil {
			t.Fatalf("bump: %v", err)
		}
	}

	pending, err := q.PendingReparse(ctx, 10)
	if err != nil {
		t.Fatalf("pending: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("after %d attempts the receipt must stop being retried, got %d", maxReparseAttempts, len(pending))
	}

	got, err := q.Get(ctx, id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	// Nothing is lost: the venue still has the learning delivery.
	if got.SyncStatus == "failed" {
		t.Errorf("sync_status should be untouched by reparse attempts, got %q", got.SyncStatus)
	}
}
