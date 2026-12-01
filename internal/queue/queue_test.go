package queue

import (
	"context"
	"os"
	"testing"
)

func TestQueue(t *testing.T) {
	dbPath := "test_queue.db"
	defer os.Remove(dbPath)
	defer os.Remove(dbPath + "-shm")
	defer os.Remove(dbPath + "-wal")

	q, err := New(dbPath)
	if err != nil {
		t.Fatalf("new queue: %v", err)
	}
	defer q.Close()

	ctx := context.Background()

	// Enqueue
	id, err := q.Enqueue(ctx, "venue-1", "raw text", `{"total":10.00}`, 1.0, "v1-abc", false)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if id == 0 {
		t.Error("expected non-zero ID")
	}

	// Check pending
	pending, err := q.Pending(ctx, 10)
	if err != nil {
		t.Fatalf("pending: %v", err)
	}
	if len(pending) != 1 {
		t.Fatalf("expected 1 pending, got %d", len(pending))
	}

	// Mark synced
	if err := q.MarkSynced(ctx, id); err != nil {
		t.Fatalf("mark synced: %v", err)
	}

	// Check stats
	stats, err := q.Stats(ctx)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats["synced"] != 1 {
		t.Errorf("expected 1 synced, got %v", stats)
	}
}
