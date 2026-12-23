package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// Event kinds, with what Detail holds. The store records those marked * itself.
const (
	EventInvited      = "invited"       // * user; group and expires_at if set
	EventEnrolled     = "enrolled"      // * ip, hostname, os, arch; user and startup if not a system service; instead_of if that changed the login user
	EventCodeMismatch = "code_mismatch" //
	EventConfirmed    = "confirmed"     // *
	EventRefused      = "refused"       // *
	EventUpdated      = "updated"       // * the changed ones of group, note, address, expires_at (null when removed), alert_after (seconds, null for the default)
	EventRevoked      = "revoked"       // *
	EventExpired      = "expired"       // *
	EventAdded        = "added"         // * address, user; group and expires_at if set. A machine that hop connects to

	EventOnline         = "online"           // * ip; address instead if hop connects to it
	EventOffline        = "offline"          // * reason
	EventSSHDDown       = "sshd_down"        // refused if it is running but turned the check away: what it said
	EventSSHDUp         = "sshd_up"          //
	EventHostKeyChanged = "host_key_changed" // fingerprint of the key it has now; address if hop connects to it
	EventKeyReused      = "key_reused"       // ip of the connection that was turned away

	EventLogin  = "login"  // * ip
	EventLogout = "logout" // * reason, started_at, bytes_up, bytes_down (the last two missing after a crash)
	EventKicked = "kicked" // count of sessions ended

	EventWebLogin = "web_login" // * ip

	EventPersonAdded    = "person_added"     // * name, fingerprint, role
	EventPersonKeyAdded = "person_key_added" // * name, fingerprint
	EventPersonRemoved  = "person_removed"   // * name
	EventRoleChanged    = "role_changed"     // * name, role
	EventGranted        = "granted"          // * name, and group or machine
	EventUngranted      = "ungranted"        // * name, and group or machine

	EventStarted = "started" // version
	EventStopped = "stopped" //
)

// Event is a recorded event. Machine and Person are names, empty if none.
// Numbers in Detail are float64.
type Event struct {
	ID      int64
	At      time.Time
	Kind    string
	Machine string
	Person  string // who did it, or who logs in
	Detail  map[string]any
}

// NewEvent is an event to record. The IDs are 0 if none.
type NewEvent struct {
	At        time.Time
	Kind      string
	PersonID  int64
	MachineID int64
	Detail    map[string]any
}

// AddEvent records an event that the store does not record by itself.
func (s *Store) AddEvent(ctx context.Context, e NewEvent) error {
	return addEvent(ctx, s.db, e)
}

func addEvent(ctx context.Context, q querier, e NewEvent) error {
	if e.Detail == nil {
		e.Detail = map[string]any{}
	}
	detail, err := json.Marshal(e.Detail)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, "INSERT INTO events (at, kind, person_id, machine_id, detail) VALUES (?, ?, ?, ?, ?)",
		formatTime(e.At), e.Kind, idOrNull(e.PersonID), idOrNull(e.MachineID), string(detail))
	return err
}

func idOrNull(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// EventFilter selects events. The zero value selects all.
type EventFilter struct {
	Machine   string     // of every machine that ever had this name
	MachineID int64      // of this machine only
	Kinds     []string   // only these
	Since     time.Time  // at this time or later
	Before    EventPlace // only older ones, to go on where a list ended
	Limit     int        // only the newest ones
}

// EventPlace is where an event stands in the order of all events, which is not
// the order of their IDs: what a crash cut off is recorded later.
type EventPlace struct {
	At time.Time
	ID int64
}

func (e Event) Place() EventPlace { return EventPlace{e.At, e.ID} }

// Events returns the newest first.
func (s *Store) Events(ctx context.Context, f EventFilter) ([]Event, error) {
	where, args := []string{"e.at >= ?"}, []any{formatTime(f.Since)}
	only := func(condition string, values ...any) { where, args = append(where, condition), append(args, values...) }
	if f.Machine != "" {
		only("e.machine_id IN (SELECT id FROM machines WHERE name = ?)", f.Machine)
	}
	if f.MachineID != 0 {
		only("e.machine_id = ?", f.MachineID)
	}
	if len(f.Kinds) > 0 {
		kinds := make([]any, len(f.Kinds))
		for i, kind := range f.Kinds {
			kinds[i] = kind
		}
		only("e.kind IN (?"+strings.Repeat(", ?", len(kinds)-1)+")", kinds...)
	}
	if f.Before != (EventPlace{}) {
		only("(e.at, e.id) < (?, ?)", formatTime(f.Before.At), f.Before.ID)
	}
	limit := f.Limit
	if limit == 0 {
		limit = -1
	}
	return collect(ctx, s.db, scanEvent, `
SELECT e.id, e.at, e.kind, COALESCE(m.name, ''), COALESCE(p.name, ''), e.detail
FROM events e LEFT JOIN machines m ON m.id = e.machine_id LEFT JOIN people p ON p.id = e.person_id
WHERE `+strings.Join(where, " AND ")+`
ORDER BY e.at DESC, e.id DESC LIMIT ?`, append(args, limit)...)
}

func scanEvent(rows *sql.Rows) (e Event, err error) {
	var detail []byte
	if err := rows.Scan(&e.ID, into(&e.At), &e.Kind, &e.Machine, &e.Person, &detail); err != nil {
		return e, err
	}
	err = json.Unmarshal(detail, &e.Detail)
	if len(e.Detail) == 0 {
		e.Detail = nil
	}
	return e, err
}
