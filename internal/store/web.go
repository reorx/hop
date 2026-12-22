package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// WebSessionLife is how long a browser stays logged in without being used.
const WebSessionLife = 7 * 24 * time.Hour

// WebSession is a browser in which somebody is logged in. Who has been removed
// has none.
type WebSession struct {
	ID         int64
	PersonID   int64
	Person     string
	LastUsedAt time.Time
}

// NewWebSession only has the hash of what the browser keeps.
type NewWebSession struct {
	TokenHash string
	PersonID  int64
	RemoteIP  string
	UserAgent string
}

// StartWebSession returns ErrNotFound if the person has been removed.
func (s *Store) StartWebSession(ctx context.Context, n NewWebSession, at time.Time) (id int64, err error) {
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := first(people(ctx, tx, "p.id = ?", n.PersonID)); err != nil {
			return err
		}
		id, err = insertedID(tx.ExecContext(ctx, `
INSERT INTO web_sessions (token_hash, person_id, created_at, last_used_at, remote_ip, user_agent) VALUES (?, ?, ?, ?, ?, ?)`,
			n.TokenHash, n.PersonID, formatTime(at), formatTime(at), n.RemoteIP, n.UserAgent))
		if err != nil {
			return err
		}
		return addEvent(ctx, tx, NewEvent{At: at, Kind: EventWebLogin, PersonID: n.PersonID, Detail: map[string]any{"ip": n.RemoteIP}})
	})
	return id, err
}

// WebSession finds a session that was used after the given moment, or returns
// ErrNotFound.
func (s *Store) WebSession(ctx context.Context, tokenHash string, usedAfter time.Time) (w WebSession, err error) {
	err = s.db.QueryRowContext(ctx, `
SELECT w.id, p.id, p.name, w.last_used_at FROM web_sessions w JOIN people p ON p.id = w.person_id
WHERE w.token_hash = ? AND w.last_used_at > ? AND p.removed_at IS NULL`, tokenHash, formatTime(usedAfter)).
		Scan(&w.ID, &w.PersonID, &w.Person, into(&w.LastUsedAt))
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return w, err
}

func (s *Store) TouchWebSession(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE web_sessions SET last_used_at = ? WHERE id = ?", formatTime(at), id)
	return err
}

func (s *Store) EndWebSession(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM web_sessions WHERE id = ?", id)
	return err
}

// EndWebSessions logs a person out of all browsers.
func (s *Store) EndWebSessions(ctx context.Context, personID int64) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM web_sessions WHERE person_id = ?", personID)
	return err
}
