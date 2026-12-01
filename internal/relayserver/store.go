// Package relayserver implements the FAST relay: a minimal hosted service that
// coordinates venue sessions, connected-customer presence, and receipt transfer
// for non-Tabeza venues. It is independent of Tabeza — no account, no tab.
package relayserver

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Receipt status lifecycle: pending -> accepted | declined | expired.
const (
	StatusPending  = "pending"
	StatusAccepted = "accepted"
	StatusDeclined = "declined"
	StatusExpired  = "expired"
)

// Session is a venue session identified by a human-friendly slug.
type Session struct {
	Slug      string    `json:"slug"`
	VenueName string    `json:"venue_name"`
	Token     string    `json:"-"`
	CreatedAt time.Time `json:"created_at"`
	LastSeen  time.Time `json:"last_seen"`
}

// Receipt is a generic receipt awaiting delivery to a connected customer.
type Receipt struct {
	ID         string     `json:"id"`
	Slug       string     `json:"session_slug"`
	DeviceID   string     `json:"device_id"`
	Payload    string     `json:"payload"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	AcceptedAt *time.Time `json:"accepted_at,omitempty"`
}

// Store persists sessions and receipts. Device presence is ephemeral and lives
// in the Hub, not here.
type Store struct {
	db *sql.DB
}

func NewStore(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS sessions (
    slug        TEXT PRIMARY KEY,
    venue_name  TEXT NOT NULL DEFAULT '',
    token       TEXT NOT NULL,
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_seen   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS receipts (
    id          TEXT PRIMARY KEY,
    session_slug TEXT NOT NULL,
    device_id   TEXT NOT NULL DEFAULT '',
    payload     TEXT NOT NULL DEFAULT '{}',
    status      TEXT NOT NULL DEFAULT 'pending',
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at  DATETIME NOT NULL,
    accepted_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_receipts_status ON receipts(status);
CREATE INDEX IF NOT EXISTS idx_receipts_expires ON receipts(expires_at);
`
	_, err := s.db.Exec(schema)
	return err
}

func (s *Store) Close() error { return s.db.Close() }

// CreateSession registers a venue session, generating a slug and secret token.
func (s *Store) CreateSession(venueName string, slugHint string) (*Session, error) {
	slug := strings.TrimSpace(slugHint)
	if slug == "" {
		slug = randomSlug(6)
	}
	token := randomHex(16)

	_, err := s.db.Exec(
		`INSERT INTO sessions (slug, venue_name, token) VALUES (?, ?, ?)`,
		slug, venueName, token)
	if err != nil {
		return nil, err
	}
	return s.GetSession(slug)
}

func (s *Store) GetSession(slug string) (*Session, error) {
	row := s.db.QueryRow(
		`SELECT slug, venue_name, token, created_at, last_seen FROM sessions WHERE slug = ?`, slug)
	var sess Session
	if err := row.Scan(&sess.Slug, &sess.VenueName, &sess.Token, &sess.CreatedAt, &sess.LastSeen); err != nil {
		return nil, err
	}
	return &sess, nil
}

func (s *Store) TouchSession(slug string) {
	s.db.Exec(`UPDATE sessions SET last_seen = CURRENT_TIMESTAMP WHERE slug = ?`, slug)
}

// CreateReceipt stores an offered receipt with a TTL.
func (s *Store) CreateReceipt(slug, deviceID, payload string, ttl time.Duration) (*Receipt, error) {
	id := randomHex(16)
	now := time.Now()
	exp := now.Add(ttl)
	_, err := s.db.Exec(
		`INSERT INTO receipts (id, session_slug, device_id, payload, status, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, slug, deviceID, payload, StatusPending, now, exp)
	if err != nil {
		return nil, err
	}
	return s.GetReceipt(id)
}

func (s *Store) GetReceipt(id string) (*Receipt, error) {
	row := s.db.QueryRow(
		`SELECT id, session_slug, device_id, payload, status, created_at, expires_at, accepted_at
		 FROM receipts WHERE id = ?`, id)
	var r Receipt
	if err := row.Scan(&r.ID, &r.Slug, &r.DeviceID, &r.Payload, &r.Status, &r.CreatedAt, &r.ExpiresAt, &r.AcceptedAt); err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Store) SetReceiptStatus(id, status string, accepted bool) error {
	if accepted {
		_, err := s.db.Exec(
			`UPDATE receipts SET status = ?, accepted_at = CURRENT_TIMESTAMP WHERE id = ?`, status, id)
		return err
	}
	_, err := s.db.Exec(`UPDATE receipts SET status = ? WHERE id = ?`, status, id)
	return err
}

// ExpirePending marks pending receipts past their TTL as expired and returns
// their count. It never touches accepted receipts.
func (s *Store) ExpirePending(now time.Time) (int, error) {
	res, err := s.db.Exec(
		`UPDATE receipts SET status = ? WHERE status = ? AND expires_at <= ?`,
		StatusExpired, StatusPending, now)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// DeleteExpired purges expired/declined receipts older than now.
func (s *Store) DeleteExpired(now time.Time) error {
	_, err := s.db.Exec(
		`DELETE FROM receipts WHERE status IN (?, ?) AND expires_at <= ?`,
		StatusExpired, StatusDeclined, now)
	return err
}

// --- helpers ---------------------------------------------------------------

const slugAlphabet = "abcdefghjkmnpqrstuvwxyz23456789" // no i/l/o/0/1

func randomSlug(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	for i := range b {
		b[i] = slugAlphabet[int(b[i])%len(slugAlphabet)]
	}
	return string(b)
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
