package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"golang.org/x/crypto/ssh"
)

// Person is somebody who has not been removed. Removed people only remain as
// names in the history.
type Person struct {
	ID        int64
	Name      string
	CreatedAt time.Time // when they were added, or added again after a removal
	Keys      []PersonKey
}

type PersonKey struct {
	PublicKey   string // "type base64"
	Fingerprint string // SHA256:…
	Comment     string
	CreatedAt   time.Time
	LastUsedAt  *time.Time
}

// people runs a query for people with their keys; where may use p, the person.
func people(ctx context.Context, q querier, where string, args ...any) ([]Person, error) {
	type row struct {
		person Person
		key    PersonKey
	}
	rows, err := collect(ctx, q, func(rows *sql.Rows) (r row, err error) {
		err = rows.Scan(&r.person.ID, &r.person.Name, into(&r.person.CreatedAt),
			&r.key.PublicKey, &r.key.Fingerprint, &r.key.Comment, into(&r.key.CreatedAt), intoPtr(&r.key.LastUsedAt))
		return r, err
	}, `
SELECT p.id, p.name, p.created_at, k.public_key, k.fingerprint, k.comment, k.created_at, k.last_used_at
FROM people p JOIN person_keys k ON k.person_id = p.id
WHERE p.removed_at IS NULL AND (`+where+`)
ORDER BY p.name, k.id`, args...)
	var out []Person
	for _, r := range rows {
		if len(out) == 0 || out[len(out)-1].ID != r.person.ID {
			out = append(out, r.person)
		}
		last := &out[len(out)-1]
		last.Keys = append(last.Keys, r.key)
	}
	return out, err
}

// ListPeople sorts by name.
func (s *Store) ListPeople(ctx context.Context) ([]Person, error) {
	return people(ctx, s.db, "TRUE")
}

func (s *Store) PersonByName(ctx context.Context, name string) (Person, error) {
	return first(people(ctx, s.db, "p.name = ?", name))
}

// PersonByFingerprint finds who may log in with a key.
func (s *Store) PersonByFingerprint(ctx context.Context, fingerprint string) (Person, error) {
	return first(people(ctx, s.db, "p.id = (SELECT person_id FROM person_keys WHERE fingerprint = ?)", fingerprint))
}

// AddPerson adds a person, or one more key to the person of that name, and
// returns them with all their keys. Checking the name is up to the caller. A key
// that somebody has is a *KeyInUseError.
func (s *Store) AddPerson(ctx context.Context, name string, key ssh.PublicKey, comment string, by int64, at time.Time) (p Person, err error) {
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
		text, fingerprint, err := claimKey(ctx, tx, key)
		if err != nil {
			return err
		}
		id, kind, err := putPerson(ctx, tx, name, at)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO person_keys (person_id, public_key, fingerprint, comment, created_at) VALUES (?, ?, ?, ?, ?)",
			id, text, fingerprint, comment, formatTime(at)); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, NewEvent{At: at, Kind: kind, PersonID: by, Detail: map[string]any{"name": name, "fingerprint": fingerprint}}); err != nil {
			return err
		}
		p, err = first(people(ctx, tx, "p.id = ?", id))
		return err
	})
	return p, err
}

// putPerson finds or makes the row for name, and says which event that is.
func putPerson(ctx context.Context, tx *sql.Tx, name string, at time.Time) (id int64, kind string, err error) {
	var removed bool
	err = tx.QueryRowContext(ctx, "SELECT id, removed_at IS NOT NULL FROM people WHERE name = ?", name).Scan(&id, &removed)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		id, err = insertedID(tx.ExecContext(ctx, "INSERT INTO people (name, created_at) VALUES (?, ?)", name, formatTime(at)))
		return id, EventPersonAdded, err
	case err == nil && removed:
		_, err = tx.ExecContext(ctx, "UPDATE people SET created_at = ?, removed_at = NULL WHERE id = ?", formatTime(at), id)
		return id, EventPersonAdded, err
	}
	return id, EventPersonKeyAdded, err
}

// RemovePerson deletes a person's keys, logs them out of the web pages and keeps
// the name for the history.
func (s *Store) RemovePerson(ctx context.Context, id, by int64, at time.Time) error {
	return inTx(ctx, s.db, func(tx *sql.Tx) error {
		p, err := first(people(ctx, tx, "p.id = ?", id))
		if err != nil {
			return err
		}
		for _, table := range []string{"person_keys", "web_sessions"} {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE person_id = ?", id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE people SET removed_at = ? WHERE id = ?", formatTime(at), id); err != nil {
			return err
		}
		return addEvent(ctx, tx, NewEvent{At: at, Kind: EventPersonRemoved, PersonID: by, Detail: map[string]any{"name": p.Name}})
	})
}

// TouchKey notes that a key was used to log in. Call it after the handshake: a
// client may offer keys it does not hold.
func (s *Store) TouchKey(ctx context.Context, fingerprint string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE person_keys SET last_used_at = ? WHERE fingerprint = ?", formatTime(at), fingerprint)
	return err
}
