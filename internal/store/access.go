package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Roles of people.
const (
	RoleAdmin  = "admin"  // may log in to every machine and change everything
	RoleMember = "member" // may log in to what is granted to them, and change nothing
)

// Values of Access.Via. They sort in the order in which people are told about them.
const (
	ViaAdmin   = "admin"
	ViaGroup   = "group"   // the group of the machine is granted to them
	ViaMachine = "machine" // the machine by itself is
)

var (
	ErrNotAllowed   = errors.New("only administrators may do this")
	ErrIsAdmin      = errors.New("an administrator may log in to every machine, so nothing can be granted or taken away")
	ErrPersonExists = errors.New("a person with this name already exists")
)

// Access is one reason why a person may log in to a machine. There can be two for
// the same machine. The view access in the database has the rules; nothing else does.
type Access struct {
	PersonID  int64
	Person    string
	MachineID int64
	Machine   string
	Group     string // of the machine
	LoginUser string
	Status    string // of the machine: nobody can log in before it is let in
	Via       string
}

// AccessChange is the access of one person or to one machine, whichever a change
// was about, before and after it. Revoked machines are left out.
type AccessChange struct{ Before, After []Access }

// AccessEdit changes what a person is and may log in to: first the role, then
// what is added, then what is dropped.
type AccessEdit struct {
	Role         string // "" leaves it as it is; for a new person it is RoleMember
	AddGroups    []string
	DropGroups   []string
	AddMachines  []int64
	DropMachines []int64
	DropAll      bool
}

func (e AccessEdit) grants() bool {
	return e.DropAll || len(e.AddGroups)+len(e.DropGroups)+len(e.AddMachines)+len(e.DropMachines) > 0
}

// MayLogin tells whether a person may log in to a machine now.
func (s *Store) MayLogin(ctx context.Context, personID, machineID int64) (may bool, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM access WHERE person_id = ? AND machine_id = ?)", personID, machineID).Scan(&may)
	return may, err
}

// Role of a person who has not been removed; hop itself, which is 0, counts as an
// administrator.
func (s *Store) Role(ctx context.Context, personID int64) (role string, err error) {
	if personID == 0 {
		return RoleAdmin, nil
	}
	err = s.db.QueryRowContext(ctx, "SELECT role FROM people WHERE id = ? AND removed_at IS NULL", personID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return role, err
}

// RequireAdmin returns ErrNotAllowed unless by is an administrator, or 0 for hop itself.
func (s *Store) RequireAdmin(ctx context.Context, by int64) error { return requireAdmin(ctx, s.db, by) }

func requireAdmin(ctx context.Context, q querier, by int64) error {
	if by == 0 {
		return nil
	}
	var admin bool
	err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM people WHERE id = ? AND role = 'admin' AND removed_at IS NULL)", by).Scan(&admin)
	if err == nil && !admin {
		return ErrNotAllowed
	}
	return err
}

// AccessOf lists what a person may log in to, by the name of the machine.
func (s *Store) AccessOf(ctx context.Context, personID int64) ([]Access, error) {
	return access(ctx, s.db, "p.id = ?", personID)
}

// AccessTo lists who may log in to a machine that is not revoked, by their name.
func (s *Store) AccessTo(ctx context.Context, machineID int64) ([]Access, error) {
	return access(ctx, s.db, "m.id = ?", machineID)
}

// access asks who may log in where; where may use p, the person, and m, the machine.
func access(ctx context.Context, q querier, where string, arg any) ([]Access, error) {
	return collect(ctx, q, func(rows *sql.Rows) (a Access, err error) {
		err = rows.Scan(&a.PersonID, &a.Person, &a.MachineID, &a.Machine, &a.Group, &a.LoginUser, &a.Status, &a.Via)
		return a, err
	}, `
SELECT p.id, p.name, m.id, m.name, m.group_name, m.login_user, m.status, a.via
FROM access a JOIN people p ON p.id = a.person_id JOIN machines m ON m.id = a.machine_id
WHERE m.status <> 'revoked' AND `+where+`
ORDER BY p.name, m.name, a.via`, arg)
}

// change is how everything is changed that people ask for: it makes sure that by
// is an administrator, and tells who could log in where before and after fn. The
// condition says whose access or the access to which machine that is about.
func change(ctx context.Context, tx *sql.Tx, by int64, where string, arg any, fn func() error) (c AccessChange, err error) {
	if err := requireAdmin(ctx, tx, by); err != nil {
		return c, err
	}
	before, err := access(ctx, tx, where, arg)
	if err != nil {
		return c, err
	}
	if err := fn(); err != nil {
		return c, err
	}
	after, err := access(ctx, tx, where, arg)
	if err != nil {
		return c, err
	}
	return AccessChange{before, after}, nil
}

// EditAccess changes a person's role and what is granted to them. What they have
// already is not granted again, and what they do not have is not taken away, but
// neither is an error. For an administrator, anything but the role is ErrIsAdmin.
// Whoever becomes an administrator or a member starts with no grants.
func (s *Store) EditAccess(ctx context.Context, personID int64, e AccessEdit, by int64, at time.Time) (c AccessChange, err error) {
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
		c, err = change(ctx, tx, by, "p.id = ?", personID, func() error { return editAccess(ctx, tx, personID, e, by, at) })
		return err
	})
	return c, err
}

// PreviewAccess tells what EditAccess would change, or AddPerson if personID is 0:
// then the name is empty in the answer. It changes nothing.
func (s *Store) PreviewAccess(ctx context.Context, personID int64, e AccessEdit, by int64) (c AccessChange, err error) {
	err = dryRun(ctx, s.db, func(tx *sql.Tx) error {
		if personID != 0 {
			c, err = change(ctx, tx, by, "p.id = ?", personID, func() error { return editAccess(ctx, tx, personID, e, by, time.Time{}) })
			return err
		}
		c, err = change(ctx, tx, by, "p.name = ?", "", func() error {
			id, _, err := putPerson(ctx, tx, "", time.Time{})
			if err != nil {
				return err
			}
			return editAccess(ctx, tx, id, e, by, time.Time{})
		})
		return err
	})
	return c, err
}

// PreviewGroup tells what changes when a machine moves to a group, or when a new
// one is invited into it if machineID is 0: then the name is empty in the answer.
// It changes nothing.
func (s *Store) PreviewGroup(ctx context.Context, machineID int64, group string, by int64) (c AccessChange, err error) {
	err = dryRun(ctx, s.db, func(tx *sql.Tx) error {
		if machineID != 0 {
			c, err = change(ctx, tx, by, "m.id = ?", machineID, func() error {
				return updateMachine(ctx, tx, machineID, MachineUpdate{Group: &group}, by, time.Time{})
			})
			return err
		}
		c, err = change(ctx, tx, by, "m.name = ?", "", func() error {
			_, err := putInvitation(ctx, tx, Invitation{Group: group}, time.Time{})
			return err
		})
		return err
	})
	return c, err
}

// dryRun does what fn does and takes it back.
func dryRun(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return fn(tx)
}

func editAccess(ctx context.Context, tx *sql.Tx, personID int64, e AccessEdit, by int64, at time.Time) error {
	var name, role string
	err := tx.QueryRowContext(ctx, "SELECT name, role FROM people WHERE id = ? AND removed_at IS NULL", personID).Scan(&name, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if e.Role != "" && e.Role != role {
		role = e.Role
		if _, err := tx.ExecContext(ctx, "UPDATE people SET role = ? WHERE id = ?", role, personID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM grants WHERE person_id = ?", personID); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, NewEvent{At: at, Kind: EventRoleChanged, PersonID: by, Detail: map[string]any{"name": name, "role": role}}); err != nil {
			return err
		}
	}
	if role == RoleAdmin && e.grants() {
		return ErrIsAdmin
	}
	return editGrants(ctx, tx, personID, name, e, by, at)
}

// editGrants records an event for each grant that was really added or dropped.
func editGrants(ctx context.Context, tx *sql.Tx, personID int64, name string, e AccessEdit, by int64, at time.Time) error {
	record := func(kind, group string, machineID int64) error {
		event := NewEvent{At: at, Kind: kind, PersonID: by, MachineID: machineID, Detail: map[string]any{"name": name}}
		if machineID == 0 {
			event.Detail["group"] = group
			return addEvent(ctx, tx, event)
		}
		m, err := first(machines(ctx, tx, "WHERE id = ?", machineID))
		if err != nil {
			return err
		}
		event.Detail["machine"] = m.Name
		return addEvent(ctx, tx, event)
	}
	for _, group := range e.AddGroups {
		added, err := changed(tx.ExecContext(ctx, "INSERT INTO grants (person_id, group_name, created_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING",
			personID, group, formatTime(at)))
		if err != nil {
			return fmt.Errorf("granting a group: %w", err)
		}
		if added {
			if err := record(EventGranted, group, 0); err != nil {
				return err
			}
		}
	}
	for _, id := range e.AddMachines {
		m, err := first(machines(ctx, tx, "WHERE id = ?", id))
		if err != nil {
			return err
		}
		if m.Status == StatusRevoked {
			return ErrWrongStatus
		}
		added, err := changed(tx.ExecContext(ctx, "INSERT INTO grants (person_id, machine_id, created_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING",
			personID, id, formatTime(at)))
		if err != nil {
			return err
		}
		if added {
			if err := record(EventGranted, "", id); err != nil {
				return err
			}
		}
	}
	drop := func(where string, args ...any) error {
		type grant struct {
			id, machineID int64
			group         string
		}
		// Not DELETE … RETURNING, whose order is not certain.
		found, err := collect(ctx, tx, func(rows *sql.Rows) (g grant, err error) {
			err = rows.Scan(&g.id, &g.machineID, &g.group)
			return g, err
		}, "SELECT id, COALESCE(machine_id, 0), COALESCE(group_name, '') FROM grants WHERE person_id = ? AND "+where+" ORDER BY id", append([]any{personID}, args...)...)
		if err != nil {
			return err
		}
		for _, g := range found {
			if _, err := tx.ExecContext(ctx, "DELETE FROM grants WHERE id = ?", g.id); err != nil {
				return err
			}
			if err := record(EventUngranted, g.group, g.machineID); err != nil {
				return err
			}
		}
		return nil
	}
	for _, group := range e.DropGroups {
		if err := drop("group_name = ?", group); err != nil {
			return err
		}
	}
	for _, id := range e.DropMachines {
		if err := drop("machine_id = ?", id); err != nil {
			return err
		}
	}
	if e.DropAll {
		return drop("TRUE")
	}
	return nil
}

// dropGrantsOfRevoked keeps a revoked machine from being granted to anybody: a
// machine that gets its name later is another one. Every revocation ends with it.
func dropGrantsOfRevoked(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM grants WHERE machine_id IN (SELECT id FROM machines WHERE status = 'revoked')")
	return err
}

// mayLogin is the condition that a machine is one that person ?1 may log in to.
// Administrators may, even if it is revoked, and so may hop itself, which is 0.
const mayLogin = "(?1 = 0 OR id IN (SELECT machine_id FROM access WHERE person_id = ?1))"

// MachineFor is MachineByName for a person. That they may not log in to a machine
// is ErrNotFound, as if it did not exist.
func (s *Store) MachineFor(ctx context.Context, personID int64, name string) (Machine, error) {
	return first(machines(ctx, s.db, "WHERE "+mayLogin+" AND name = ?2 ORDER BY status = 'revoked', id DESC LIMIT 1", personID, name))
}

// MachinesFor lists the machines that a person may log in to, by name; for an
// administrator and for hop itself, which is 0, these are all.
func (s *Store) MachinesFor(ctx context.Context, personID int64, withRevoked bool) ([]Machine, error) {
	return machines(ctx, s.db, "WHERE "+mayLogin+" AND (?2 OR status <> 'revoked') ORDER BY name, id", personID, withRevoked)
}

// MachinesUsedBy lists the machines that a person has logged in to, as far back
// as the history goes, unless they are revoked. Their keys may still be there.
func (s *Store) MachinesUsedBy(ctx context.Context, personID int64) ([]Machine, error) {
	return machines(ctx, s.db, "WHERE status <> 'revoked' AND id IN (SELECT machine_id FROM sessions WHERE person_id = ?) ORDER BY name, id", personID)
}
