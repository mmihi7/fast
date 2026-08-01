package queue

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// Receipt represents a captured and optionally parsed receipt.
type Receipt struct {
	ID           int64          `json:"id"`
	BarID        string         `json:"bar_id"`
	CapturedAt   time.Time      `json:"captured_at"`
	RawText      string         `json:"raw_text"`
	ParsedJSON   sql.NullString `json:"parsed_json"`
	Confidence   float64        `json:"confidence"`
	SyncStatus   string         `json:"sync_status"`
	SyncedAt     sql.NullTime   `json:"synced_at"`
	RetryCount   int            `json:"retry_count"`
	LastError    sql.NullString `json:"last_error"`
}

// Queue manages the durable local SQLite store.
type Queue struct {
	db *sql.DB
}

// New opens (and migrates) the SQLite database.
func New(dbPath string) (*Queue, error) {
	db, err := sql.Open("sqlite3", dbPath+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	q := &Queue{db: db}
	if err := q.migrate(); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return q, nil
}

func (q *Queue) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS receipts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    venue_id TEXT NOT NULL,
    captured_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    raw_text TEXT NOT NULL,
    parsed_json TEXT,
    confidence REAL DEFAULT 0,
    sync_status TEXT DEFAULT 'pending',
    synced_at DATETIME,
    retry_count INTEGER DEFAULT 0,
    last_error TEXT
);
CREATE INDEX IF NOT EXISTS idx_sync_status ON receipts(sync_status);
CREATE INDEX IF NOT EXISTS idx_captured_at ON receipts(captured_at);
`
	_, err := q.db.Exec(schema)
	return err
}

// Enqueue inserts a new receipt into the queue.
func (q *Queue) Enqueue(ctx context.Context, barID, rawText string, parsedJSON string, confidence float64) (int64, error) {
	var parsed sql.NullString
	if parsedJSON != "" {
		parsed = sql.NullString{String: parsedJSON, Valid: true}
	}
	res, err := q.db.ExecContext(ctx,
		`INSERT INTO receipts (venue_id, raw_text, parsed_json, confidence, sync_status) VALUES (?, ?, ?, ?, 'pending')`,
		barID, rawText, parsed, confidence)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Pending returns up to limit receipts awaiting sync.
func (q *Queue) Pending(ctx context.Context, limit int) ([]Receipt, error) {
	rows, err := q.db.QueryContext(ctx,
		`SELECT id, venue_id, captured_at, raw_text, parsed_json, confidence, sync_status, synced_at, retry_count, last_error
		 FROM receipts WHERE sync_status = 'pending' ORDER BY captured_at ASC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanReceipts(rows)
}

// All returns up to limit receipts ordered by most recent first.
func (q *Queue) All(ctx context.Context, limit int) ([]Receipt, error) {
	rows, err := q.db.QueryContext(ctx,
		`SELECT id, venue_id, captured_at, raw_text, parsed_json, confidence, sync_status, synced_at, retry_count, last_error
		 FROM receipts ORDER BY captured_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanReceipts(rows)
}

// MarkSynced updates a receipt as successfully synced.
func (q *Queue) MarkSynced(ctx context.Context, id int64) error {
	_, err := q.db.ExecContext(ctx,
		`UPDATE receipts SET sync_status = 'synced', synced_at = CURRENT_TIMESTAMP WHERE id = ?`, id)
	return err
}

// MarkFailed increments retry count and optionally moves to review.
func (q *Queue) MarkFailed(ctx context.Context, id int64, errMsg string, maxRetries int) error {
	_, err := q.db.ExecContext(ctx,
		`UPDATE receipts SET retry_count = retry_count + 1, last_error = ?,
		 sync_status = CASE WHEN retry_count + 1 >= ? THEN 'review' ELSE 'pending' END
		 WHERE id = ?`, errMsg, maxRetries, id)
	return err
}

// Stats returns queue statistics.
func (q *Queue) Stats(ctx context.Context) (map[string]int64, error) {
	stats := map[string]int64{}
	rows, err := q.db.QueryContext(ctx, `SELECT sync_status, COUNT(*) FROM receipts GROUP BY sync_status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var count int64
		if err := rows.Scan(&status, &count); err != nil {
			return nil, err
		}
		stats[status] = count
	}
	return stats, rows.Err()
}

// Close closes the database.
func (q *Queue) Close() error {
	return q.db.Close()
}

func scanReceipts(rows *sql.Rows) ([]Receipt, error) {
	var out []Receipt
	for rows.Next() {
		var r Receipt
		if err := rows.Scan(&r.ID, &r.BarID, &r.CapturedAt, &r.RawText, &r.ParsedJSON,
			&r.Confidence, &r.SyncStatus, &r.SyncedAt, &r.RetryCount, &r.LastError); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
