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
	Role      string    // RoleAdmin or RoleMember
	CreatedAt time.Time // when they were added, or added again after a removal
	Keys      []PersonKey
	Groups    []string // granted to them, sorted; none for an administrator
	Machines  []string // granted to them by themselves, sorted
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
		err = rows.Scan(&r.person.ID, &r.person.Name, &r.person.Role, into(&r.person.CreatedAt),
			&r.key.PublicKey, &r.key.Fingerprint, &r.key.Comment, into(&r.key.CreatedAt), intoPtr(&r.key.LastUsedAt))
		return r, err
	}, `
SELECT p.id, p.name, p.role, p.created_at, k.public_key, k.fingerprint, k.comment, k.created_at, k.last_used_at
FROM people p JOIN person_keys k ON k.person_id = p.id
WHERE p.removed_at IS NULL AND (`+where+`)
ORDER BY p.name, k.id`, args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	var out []Person
	for _, r := range rows {
		if len(out) == 0 || out[len(out)-1].ID != r.person.ID {
			out = append(out, r.person)
		}
		last := &out[len(out)-1]
		last.Keys = append(last.Keys, r.key)
	}
	return out, withGrants(ctx, q, out)
}

// withGrants fills in Groups and Machines.
func withGrants(ctx context.Context, q querier, people []Person) error {
	type grant struct {
		personID       int64
		group, machine string
	}
	only := int64(0) // or all
	if len(people) == 1 {
		only = people[0].ID
	}
	grants, err := collect(ctx, q, func(rows *sql.Rows) (g grant, err error) {
		err = rows.Scan(&g.personID, &g.group, &g.machine)
		return g, err
	}, `
SELECT g.person_id, COALESCE(g.group_name, ''), COALESCE(m.name, '')
FROM grants g LEFT JOIN machines m ON m.id = g.machine_id
WHERE ?1 = 0 OR g.person_id = ?1
ORDER BY g.group_name, m.name`, only)
	for _, g := range grants {
		for i := range people {
			switch p := &people[i]; {
			case p.ID != g.personID:
			case g.group != "":
				p.Groups = append(p.Groups, g.group)
			default:
				p.Machines = append(p.Machines, g.machine)
			}
		}
	}
	return err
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

// AddPerson adds a person with the access of e, or one more key to the person of
// that name, and returns them with all their keys. For somebody who is there
// already, e has to be empty, or it is ErrPersonExists. Checking the name is up to
// the caller. A key that somebody has is a *KeyInUseError.
func (s *Store) AddPerson(ctx context.Context, name string, key ssh.PublicKey, comment string, e AccessEdit, by int64, at time.Time) (p Person, c AccessChange, err error) {
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
		c, err = change(ctx, tx, by, "p.name = ?", name, func() error {
			p, err = addPerson(ctx, tx, name, key, comment, e, by, at)
			return err
		})
		return err
	})
	if err != nil {
		return Person{}, AccessChange{}, err
	}
	return p, c, nil
}

func addPerson(ctx context.Context, tx *sql.Tx, name string, key ssh.PublicKey, comment string, e AccessEdit, by int64, at time.Time) (p Person, err error) {
	text, fingerprint, err := claimKey(ctx, tx, key)
	if err != nil {
		return p, err
	}
	id, kind, err := putPerson(ctx, tx, name, at)
	if err != nil {
		return p, err
	}
	event := NewEvent{At: at, Kind: kind, PersonID: by, Detail: map[string]any{"name": name, "fingerprint": fingerprint}}
	if kind == EventPersonAdded {
		if e.Role == "" {
			e.Role = RoleMember
		}
		event.Detail["role"] = e.Role
	} else if e.Role != "" || e.grants() {
		return p, ErrPersonExists
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO person_keys (person_id, public_key, fingerprint, comment, created_at) VALUES (?, ?, ?, ?, ?)",
		id, text, fingerprint, comment, formatTime(at)); err != nil {
		return p, err
	}
	if err := addEvent(ctx, tx, event); err != nil {
		return p, err
	}
	if kind == EventPersonAdded {
		// The event has the role already, so it is not a change of the role.
		if _, err := tx.ExecContext(ctx, "UPDATE people SET role = ? WHERE id = ?", e.Role, id); err != nil {
			return p, err
		}
		if err := editAccess(ctx, tx, id, e, by, at); err != nil {
			return p, err
		}
	}
	return first(people(ctx, tx, "p.id = ?", id))
}

// putPerson finds or makes the row for name, and says which event that is. New
// people are members without any access.
func putPerson(ctx context.Context, tx *sql.Tx, name string, at time.Time) (id int64, kind string, err error) {
	var removed bool
	err = tx.QueryRowContext(ctx, "SELECT id, removed_at IS NOT NULL FROM people WHERE name = ?", name).Scan(&id, &removed)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		id, err = insertedID(tx.ExecContext(ctx, "INSERT INTO people (name, created_at) VALUES (?, ?)", name, formatTime(at)))
		return id, EventPersonAdded, err
	case err == nil && removed:
		_, err = tx.ExecContext(ctx, "UPDATE people SET created_at = ?, removed_at = NULL, role = 'member' WHERE id = ?", formatTime(at), id)
		return id, EventPersonAdded, err
	}
	return id, EventPersonKeyAdded, err
}

// RemovePerson deletes a person's keys and grants, logs them out of the web pages
// and keeps the name for the history.
func (s *Store) RemovePerson(ctx context.Context, id, by int64, at time.Time) (c AccessChange, err error) {
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
		c, err = change(ctx, tx, by, "p.id = ?", id, func() error { return removePerson(ctx, tx, id, by, at) })
		return err
	})
	return c, err
}

func removePerson(ctx context.Context, tx *sql.Tx, id, by int64, at time.Time) error {
	p, err := first(people(ctx, tx, "p.id = ?", id))
	if err != nil {
		return err
	}
	for _, table := range []string{"person_keys", "web_sessions", "grants"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE person_id = ?", id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE people SET removed_at = ? WHERE id = ?", formatTime(at), id); err != nil {
		return err
	}
	return addEvent(ctx, tx, NewEvent{At: at, Kind: EventPersonRemoved, PersonID: by, Detail: map[string]any{"name": p.Name}})
}

// TouchKey notes that a key was used to log in. Call it after the handshake: a
// client may offer keys it does not hold.
func (s *Store) TouchKey(ctx context.Context, fingerprint string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE person_keys SET last_used_at = ? WHERE fingerprint = ?", formatTime(at), fingerprint)
	return err
}
