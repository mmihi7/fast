package queue

import (
	"context"
	"os"
	"testing"
)

// A venue that loses its connection must keep its backlog. Transient upload
// failures stay pending indefinitely; only a permanent failure goes to review.
func TestMarkFailedRetrySemantics(t *testing.T) {
	dbPath := "test_queue_failure.db"
	defer os.Remove(dbPath)
	defer os.Remove(dbPath + "-shm")
	defer os.Remove(dbPath + "-wal")

	q, err := New(dbPath)
	if err != nil {
		t.Fatalf("new queue: %v", err)
	}
	defer q.Close()

	ctx := context.Background()
	id, err := q.Enqueue(ctx, "venue-1", "raw text", `{"total":1}`, 1.0, "v1-abc", false)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	for i := 0; i < 50; i++ {
		if err := q.MarkFailed(ctx, id, "offline", false); err != nil {
			t.Fatalf("mark failed (transient): %v", err)
		}
	}
	pending, err := q.Pending(ctx, 10)
	if err != nil {
		t.Fatalf("pending: %v", err)
	}
	if len(pending) != 1 {
		t.Fatalf("transient failures must stay pending, got %d pending", len(pending))
	}

	if err := q.MarkFailed(ctx, id, "bad request", true); err != nil {
		t.Fatalf("mark failed (permanent): %v", err)
	}
	pending, err = q.Pending(ctx, 10)
	if err != nil {
		t.Fatalf("pending: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("permanent failure must leave the pending queue, got %d", len(pending))
	}

	r, err := q.Get(ctx, id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if r.SyncStatus != "review" {
		t.Fatalf("expected sync_status=review, got %q", r.SyncStatus)
	}
}
