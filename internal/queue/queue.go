package queue

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Receipt represents a captured and optionally parsed receipt.
type Receipt struct {
	ID              int64          `json:"id"`
	BarID           string         `json:"bar_id"`
	CapturedAt      time.Time      `json:"captured_at"`
	RawText         string         `json:"raw_text"`
	ParsedJSON      sql.NullString `json:"parsed_json"`
	Confidence      float64        `json:"confidence"`
	FormatKey       string         `json:"format_key"`
	ParserSource    string         `json:"parser_source"`
	ReparseAttempts int            `json:"reparse_attempts"`
	TemplateVersion int            `json:"template_version"`
	ReparsePending  bool           `json:"reparse_pending"`
	SyncStatus      string         `json:"sync_status"`
	SyncedAt        sql.NullTime   `json:"synced_at"`
	RetryCount      int            `json:"retry_count"`
	LastError       sql.NullString `json:"last_error"`
}

// Queue manages the durable local SQLite store.
type Queue struct {
	db *sql.DB
}

// New opens (and migrates) the SQLite database.
//
// Uses modernc.org/sqlite (pure Go) so FAST builds and cross-compiles without
// CGO — a static Linux binary and a native Windows binary from one checkout.
func New(dbPath string) (*Queue, error) {
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// A single connection avoids SQLITE_BUSY contention across the syncer, GUI,
	// and admin API goroutines. FAST's write volume is low.
	db.SetMaxOpenConns(1)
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
    format_key TEXT DEFAULT '',
    parser_source TEXT DEFAULT '',
    reparse_attempts INTEGER DEFAULT 0,
    template_version INTEGER DEFAULT 0,
    reparse_pending INTEGER DEFAULT 0,
    sync_status TEXT DEFAULT 'pending',
    synced_at DATETIME,
    retry_count INTEGER DEFAULT 0,
    last_error TEXT,
    raw_blob BLOB,
    raw_encoding TEXT DEFAULT '',
    raw_truncated INTEGER DEFAULT 0,
    capture_kind TEXT DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_sync_status ON receipts(sync_status);
CREATE INDEX IF NOT EXISTS idx_captured_at ON receipts(captured_at);
`
	_, err := q.db.Exec(schema)
	if err != nil {
		return err
	}

	// Idempotent column migrations for databases created before format tracking
	// was added. ALTER TABLE ADD COLUMN is a no-op error on SQLite when the
	// column already exists, so we tolerate the failure.
	for _, col := range []string{
		`ALTER TABLE receipts ADD COLUMN format_key TEXT DEFAULT ''`,
		`ALTER TABLE receipts ADD COLUMN parser_source TEXT DEFAULT ''`,
		`ALTER TABLE receipts ADD COLUMN reparse_attempts INTEGER DEFAULT 0`,
		`ALTER TABLE receipts ADD COLUMN template_version INTEGER DEFAULT 0`,
		`ALTER TABLE receipts ADD COLUMN reparse_pending INTEGER DEFAULT 0`,
		`ALTER TABLE receipts ADD COLUMN raw_blob BLOB`,
		`ALTER TABLE receipts ADD COLUMN raw_encoding TEXT DEFAULT ''`,
		`ALTER TABLE receipts ADD COLUMN raw_truncated INTEGER DEFAULT 0`,
		`ALTER TABLE receipts ADD COLUMN capture_kind TEXT DEFAULT ''`,
	} {
		q.db.Exec(col)
	}
	return nil
}

// Enqueue inserts a new receipt into the queue.
func (q *Queue) Enqueue(ctx context.Context, barID, rawText string, parsedJSON string, confidence float64, formatKey string, reparsePending bool) (int64, error) {
	return q.EnqueueWithSource(ctx, barID, rawText, parsedJSON, confidence, formatKey, "", reparsePending)
}

// EnqueueWithSource records which parser produced the extraction —
// "template" (built-in rules), "cloud" (online parse), or "manual" (nothing
// parsed yet). This replaces the old habit of inferring the parser from a
// confidence float, which could not tell a template from a cloud result.
func (q *Queue) EnqueueWithSource(ctx context.Context, barID, rawText string, parsedJSON string, confidence float64, formatKey, parserSource string, reparsePending bool) (int64, error) {
	var parsed sql.NullString
	if parsedJSON != "" {
		parsed = sql.NullString{String: parsedJSON, Valid: true}
	}
	res, err := q.db.ExecContext(ctx,
		`INSERT INTO receipts (venue_id, raw_text, parsed_json, confidence, format_key, parser_source, reparse_pending, sync_status)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 'pending')`,
		barID, rawText, parsed, confidence, formatKey, parserSource, boolToInt(reparsePending))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Pending returns up to limit receipts awaiting sync.
func (q *Queue) Pending(ctx context.Context, limit int) ([]Receipt, error) {
	rows, err := q.db.QueryContext(ctx,
		`SELECT id, venue_id, captured_at, raw_text, parsed_json, confidence, format_key, parser_source, reparse_attempts, template_version, reparse_pending, sync_status, synced_at, retry_count, last_error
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
		`SELECT id, venue_id, captured_at, raw_text, parsed_json, confidence, format_key, parser_source, reparse_attempts, template_version, reparse_pending, sync_status, synced_at, retry_count, last_error
		 FROM receipts ORDER BY captured_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanReceipts(rows)
}

// Get returns a single receipt by ID.
func (q *Queue) Get(ctx context.Context, id int64) (*Receipt, error) {
	row := q.db.QueryRowContext(ctx,
		`SELECT id, venue_id, captured_at, raw_text, parsed_json, confidence, format_key, parser_source, reparse_attempts, template_version, reparse_pending, sync_status, synced_at, retry_count, last_error
		 FROM receipts WHERE id = ?`, id)
	var r Receipt
	var reparse int64
	if err := row.Scan(&r.ID, &r.BarID, &r.CapturedAt, &r.RawText, &r.ParsedJSON,
		&r.Confidence, &r.FormatKey, &r.ParserSource, &r.ReparseAttempts, &r.TemplateVersion, &reparse, &r.SyncStatus, &r.SyncedAt, &r.RetryCount, &r.LastError); err != nil {
		return nil, err
	}
	r.ReparsePending = reparse != 0
	return &r, nil
}

// MarkSynced updates a receipt as successfully synced.
func (q *Queue) MarkSynced(ctx context.Context, id int64) error {
	_, err := q.db.ExecContext(ctx,
		`UPDATE receipts SET sync_status = 'synced', synced_at = CURRENT_TIMESTAMP WHERE id = ?`, id)
	return err
}

// maxReparseAttempts bounds how many times a receipt is sent for re-parsing.
// Server-side parsing costs money, so a format that keeps failing must stop
// asking; staff can still resolve it by hand in Tabeza.
const maxReparseAttempts = 3

// PendingReparse returns receipts that were captured but not parsed, oldest
// first. These are the "learning" rows: they have already been synced once so
// the venue can see the gap, and they wait for a template.
func (q *Queue) PendingReparse(ctx context.Context, limit int) ([]Receipt, error) {
	rows, err := q.db.QueryContext(ctx,
		`SELECT id, venue_id, captured_at, raw_text, parsed_json, confidence, format_key, parser_source, reparse_attempts, template_version, reparse_pending, sync_status, synced_at, retry_count, last_error
		   FROM receipts
		  WHERE reparse_pending = 1
		    AND reparse_attempts < ?
		  ORDER BY captured_at ASC
		  LIMIT ?`, maxReparseAttempts, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanReceipts(rows)
}

// PendingReparseFormats lists the distinct format keys that still have
// receipts waiting for a template. Used to poll the shared library.
func (q *Queue) PendingReparseFormats(ctx context.Context) ([]string, error) {
	rows, err := q.db.QueryContext(ctx,
		`SELECT DISTINCT format_key FROM receipts
		  WHERE reparse_pending = 1 AND format_key <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// PendingReparseForFormats returns pending receipts whose format has a local
// template. They must be processed even when the general reparse batch is full
// of receipts that can never be parsed (e.g. PDF captures that went to learning).
func (q *Queue) PendingReparseForFormats(ctx context.Context, formats []string, limit int) ([]Receipt, error) {
	if len(formats) == 0 || limit <= 0 {
		return nil, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(formats)), ",")
	args := make([]interface{}, 0, len(formats)+2)
	args = append(args, maxReparseAttempts)
	for _, f := range formats {
		args = append(args, f)
	}
	args = append(args, limit)
	query := fmt.Sprintf(`SELECT id, venue_id, captured_at, raw_text, parsed_json, confidence, format_key, parser_source, reparse_attempts, template_version, reparse_pending, sync_status, synced_at, retry_count, last_error
		 FROM receipts WHERE reparse_pending = 1 AND reparse_attempts < ? AND format_key IN (%s)
		 ORDER BY captured_at ASC LIMIT ?`, ph)
	rows, err := q.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanReceipts(rows)
}

// MarkParsed records a successful (re)parse of a previously unparsed receipt and
// clears the reparse flag. sync_status goes back to pending so the richer payload
// is delivered; the sync idempotency key is unchanged, so the venue dedupes it
// against the earlier "learning" delivery instead of creating a second job.
func (q *Queue) MarkParsed(ctx context.Context, id int64, parsedJSON string, confidence float64, parserSource string) error {
	_, err := q.db.ExecContext(ctx,
		`UPDATE receipts
		    SET parsed_json = ?, confidence = ?, parser_source = ?,
		        reparse_pending = 0, sync_status = 'pending',
		        retry_count = 0, last_error = NULL
		  WHERE id = ?`,
		parsedJSON, confidence, parserSource, id)
	return err
}

// BumpReparseAttempt records a failed re-parse attempt so the row eventually
// stops being retried. It leaves sync_status alone: the venue already has the
// "learning" delivery and nothing is lost.
func (q *Queue) BumpReparseAttempt(ctx context.Context, id int64, errMsg string) error {
	_, err := q.db.ExecContext(ctx,
		`UPDATE receipts
		    SET reparse_attempts = reparse_attempts + 1, last_error = ?
		  WHERE id = ?`, errMsg, id)
	return err
}

// SetTemplateVersion stamps which template revision parsed a receipt, so a bad
// template can be traced to the rows it produced.
func (q *Queue) SetTemplateVersion(ctx context.Context, id int64, version int) error {
	_, err := q.db.ExecContext(ctx,
		`UPDATE receipts SET template_version = ? WHERE id = ?`, version, id)
	return err
}

// AttachRaw stores the original print job for a receipt.
//
// Textification is lossy and (for ESC/POS) never reports an error, so a bad
// decode is silent. Keeping the bytes is what makes the receipt re-readable
// later — by a repaired text pipeline, by a renderer, or by a vision model.
// The caller compresses; see cmd/fast/raw.go.
func (q *Queue) AttachRaw(ctx context.Context, id int64, kind string, blob []byte, encoding string, truncated bool) error {
	_, err := q.db.ExecContext(ctx,
		`UPDATE receipts
		    SET raw_blob = ?, raw_encoding = ?, capture_kind = ?, raw_truncated = ?
		  WHERE id = ?`,
		blob, encoding, kind, boolToInt(truncated), id)
	return err
}

// RawFor returns the retained print job for a receipt.
func (q *Queue) RawFor(ctx context.Context, id int64) (kind, encoding string, blob []byte, truncated bool, err error) {
	var trunc int64
	err = q.db.QueryRowContext(ctx,
		`SELECT capture_kind, raw_encoding, raw_blob, raw_truncated FROM receipts WHERE id = ?`, id).
		Scan(&kind, &encoding, &blob, &trunc)
	return kind, encoding, blob, trunc != 0, err
}

// PruneRaw drops retained bytes older than the cutoff and returns how many rows
// were cleared. The textified receipt stays; only the original job goes.
func (q *Queue) PruneRaw(ctx context.Context, before time.Time) (int64, error) {
	res, err := q.db.ExecContext(ctx,
		`UPDATE receipts SET raw_blob = NULL, raw_encoding = '', raw_truncated = 0
		  WHERE raw_blob IS NOT NULL AND captured_at < ?`,
		before.UTC().Format("2006-01-02 15:04:05"))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RawRetainedCount reports how many receipts still carry their original bytes.
func (q *Queue) RawRetainedCount(ctx context.Context) (int64, error) {
	var n int64
	err := q.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM receipts WHERE raw_blob IS NOT NULL`).Scan(&n)
	return n, err
}

// MarkFailed increments retry count and optionally moves to review.
// MarkFailed records a failed upload. A transient failure (offline venue,
// 5xx, timeout) stays pending so the backlog drains when the connection
// returns. A permanent failure (4xx, malformed payload) goes to review
// immediately instead of retrying forever.
func (q *Queue) MarkFailed(ctx context.Context, id int64, errMsg string, permanent bool) error {
	status := "pending"
	if permanent {
		status = "review"
	}
	_, err := q.db.ExecContext(ctx,
		`UPDATE receipts SET retry_count = retry_count + 1, last_error = ?, sync_status = ?
		 WHERE id = ?`, errMsg, status, id)
	return err
}

// LearningCount returns how many receipts were captured but not parsed. This is
// the number surfaced to staff as the visible "learning" state: the agent is
// still working the format out, and nothing is silently lost.
func (q *Queue) LearningCount(ctx context.Context) (int64, error) {
	var n int64
	err := q.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM receipts WHERE confidence = 0 AND reparse_pending = 1`).Scan(&n)
	return n, err
}

// FormatCount summarises one detected receipt format.
type FormatCount struct {
	FormatKey string `json:"format_key"`
	Total     int64  `json:"total"`
	Parsed    int64  `json:"parsed"`
}

// SampleCount returns how many receipts of one format this box has captured.
// It drives the venue dashboard's learning progress (target: 5 samples).
func (q *Queue) SampleCount(ctx context.Context, formatKey string) (int64, error) {
	if formatKey == "" {
		return 0, nil
	}
	var n int64
	err := q.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM receipts WHERE format_key = ?`, formatKey).Scan(&n)
	return n, err
}

// FormatKeys returns the formats seen locally, most frequent first. Used by the
// status API and by enrolment diagnostics.
func (q *Queue) FormatKeys(ctx context.Context, limit int) ([]FormatCount, error) {
	rows, err := q.db.QueryContext(ctx,
		`SELECT format_key,
		        COUNT(*),
		        SUM(CASE WHEN confidence > 0 THEN 1 ELSE 0 END)
		   FROM receipts
		  WHERE format_key <> ''
		  GROUP BY format_key
		  ORDER BY COUNT(*) DESC
		  LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []FormatCount{}
	for rows.Next() {
		var f FormatCount
		var parsed sql.NullInt64
		if err := rows.Scan(&f.FormatKey, &f.Total, &parsed); err != nil {
			return nil, err
		}
		f.Parsed = parsed.Int64
		out = append(out, f)
	}
	return out, rows.Err()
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
		var reparse int64
		if err := rows.Scan(&r.ID, &r.BarID, &r.CapturedAt, &r.RawText, &r.ParsedJSON,
			&r.Confidence, &r.FormatKey, &r.ParserSource, &r.ReparseAttempts, &r.TemplateVersion, &reparse, &r.SyncStatus, &r.SyncedAt, &r.RetryCount, &r.LastError); err != nil {
			return nil, err
		}
		r.ReparsePending = reparse != 0
		out = append(out, r)
	}
	return out, rows.Err()
}
