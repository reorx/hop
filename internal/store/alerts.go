package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Kinds of alerts, the way that people write them in --notify.
const (
	AlertOffline   = "offline"    // nobody can log in, because the machine is away or its sshd does not answer
	AlertPending   = "pending"    // a machine waits for confirmation
	AlertHostKey   = "host-key"   // a machine has another host key than when it enrolled
	AlertKeyReused = "key-reused" // the key of a machine is in use in two places
	AlertExpiring  = "expiring"   // a machine will be revoked soon
	AlertLogin     = "login"      // somebody logs in
)

// AlertKinds are all of them.
var AlertKinds = []string{AlertOffline, AlertPending, AlertHostKey, AlertKeyReused, AlertExpiring, AlertLogin}

// Alert is something that people are told about, or will be if it lasts. Only
// internal/notify makes them, and only an offline one has an end that people are
// told about, too.
type Alert struct {
	ID        int64
	MachineID int64
	Kind      string
	Detail    AlertDetail
	StartedAt time.Time  // offline: from when the wait counts, which leaves out the time when hop was not running
	SentAt    *time.Time // when it first arrived anywhere
	EndedAt   *time.Time // offline: when the machine was back. Others: when there was nobody left to tell
	EndSentAt *time.Time // offline only: when nobody was left to tell that the machine is back
}

type AlertDetail struct {
	Since          time.Time `json:"since,omitzero"`           // offline: when it really began
	NeverConnected bool      `json:"never_connected,omitzero"` // offline: ever since it was confirmed
	ExpiresAt      time.Time `json:"expires_at,omitzero"`      // expiring
	Person         string    `json:"person,omitempty"`         // login
	IP             string    `json:"ip,omitempty"`             // pending, key-reused, login
	Hostname       string    `json:"hostname,omitempty"`       // pending
	SentTo         []string  `json:"sent_to,omitempty"`        // where it has arrived, ntfy or webhook
	EndSentTo      []string  `json:"end_sent_to,omitempty"`
}

// AlertPlace is how far internal/notify has come.
type AlertPlace struct {
	EventID  int64     // events up to this one have been read
	LookedAt time.Time // reminders up to this moment have been noticed
}

const alertColumns = "id, machine_id, kind, detail, started_at, sent_at, ended_at, end_sent_at"

func scanAlert(rows *sql.Rows) (a Alert, err error) {
	var detail []byte
	if err := rows.Scan(&a.ID, &a.MachineID, &a.Kind, &detail, into(&a.StartedAt), intoPtr(&a.SentAt), intoPtr(&a.EndedAt), intoPtr(&a.EndSentAt)); err != nil {
		return a, err
	}
	return a, json.Unmarshal(detail, &a.Detail)
}

// OpenAlerts are those about which somebody may still have to be told something,
// oldest first.
func (s *Store) OpenAlerts(ctx context.Context) ([]Alert, error) {
	return collect(ctx, s.db, scanAlert, "SELECT "+alertColumns+` FROM alerts
WHERE ended_at IS NULL OR kind = 'offline' AND end_sent_at IS NULL ORDER BY started_at, id`)
}

// AlertsSince are those of one kind about a machine that started at that time or later.
func (s *Store) AlertsSince(ctx context.Context, machineID int64, kind string, since time.Time) ([]Alert, error) {
	return collect(ctx, s.db, scanAlert, "SELECT "+alertColumns+` FROM alerts
WHERE machine_id = ? AND kind = ? AND started_at >= ? ORDER BY started_at, id`, machineID, kind, formatTime(since))
}

// SaveAlerts adds the alerts without an ID, which gives them one, changes the
// others and deletes some, all together with the place or not at all: otherwise a
// crash could lose an event, or tell people about it twice.
func (s *Store) SaveAlerts(ctx context.Context, place AlertPlace, put []*Alert, drop []int64) error {
	ids := make([]int64, len(put))
	err := inTx(ctx, s.db, func(tx *sql.Tx) (err error) {
		for i, a := range put {
			if ids[i], err = putAlert(ctx, tx, a); err != nil {
				return err
			}
		}
		for _, id := range drop {
			if _, err := tx.ExecContext(ctx, "DELETE FROM alerts WHERE id = ?", id); err != nil {
				return err
			}
		}
		if err := setMeta(ctx, tx, metaAlertEvent, strconv.FormatInt(place.EventID, 10)); err != nil {
			return err
		}
		return setMeta(ctx, tx, metaAlertLook, formatTime(place.LookedAt))
	})
	if err != nil {
		return err
	}
	for i, a := range put {
		a.ID = ids[i]
	}
	return nil
}

func putAlert(ctx context.Context, tx *sql.Tx, a *Alert) (int64, error) {
	detail, err := json.Marshal(a.Detail)
	if err != nil {
		return 0, err
	}
	values := []any{a.MachineID, a.Kind, string(detail), formatTime(a.StartedAt), formatTimePtr(a.SentAt), formatTimePtr(a.EndedAt), formatTimePtr(a.EndSentAt)}
	if a.ID == 0 {
		return insertedID(tx.ExecContext(ctx, `
INSERT INTO alerts (machine_id, kind, detail, started_at, sent_at, ended_at, end_sent_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, values...))
	}
	_, err = tx.ExecContext(ctx, `
UPDATE alerts SET machine_id = ?, kind = ?, detail = ?, started_at = ?, sent_at = ?, ended_at = ?, end_sent_at = ? WHERE id = ?`, append(values, a.ID)...)
	return a.ID, err
}

const (
	metaAlertEvent = "alerts_event"
	metaAlertLook  = "alerts_looked_at"
)

func setMeta(ctx context.Context, q querier, key, value string) error {
	_, err := q.ExecContext(ctx, "INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value", key, value)
	return err
}

// meta is "" if nothing has been stored under the key.
func meta(ctx context.Context, q querier, key string) (value string, err error) {
	err = q.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = ?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return value, err
}

// AlertPlace is not found if alerts were off the last time that hop ran.
func (s *Store) AlertPlace(ctx context.Context) (p AlertPlace, found bool, err error) {
	event, err := meta(ctx, s.db, metaAlertEvent)
	if err != nil || event == "" {
		return p, false, err
	}
	look, err := meta(ctx, s.db, metaAlertLook)
	if err != nil {
		return p, false, err
	}
	if p.EventID, err = strconv.ParseInt(event, 10, 64); err != nil {
		return p, false, err
	}
	p.LookedAt, err = parseTime(look)
	return p, err == nil, err
}

// ForgetAlerts is for running without alerts. If they are on again later, nobody
// is told about what happened in between.
func (s *Store) ForgetAlerts(ctx context.Context) error {
	return inTx(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM alerts"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM meta WHERE key IN (?, ?)", metaAlertEvent, metaAlertLook)
		return err
	})
}

// EventWithIDs is an event that also says which machine it is about, whatever
// that is called.
type EventWithIDs struct {
	Event
	MachineID int64
}

// LastEventID is 0 if there are no events.
func (s *Store) LastEventID(ctx context.Context) (id int64, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(id), 0) FROM events").Scan(&id)
	return id, err
}

// EventsAfter returns the events of these kinds that were recorded after the one
// with that ID, in this order. It leaves out what happened before since.
func (s *Store) EventsAfter(ctx context.Context, id int64, kinds []string, since time.Time) ([]EventWithIDs, error) {
	args := []any{id, formatTime(since)}
	for _, k := range kinds {
		args = append(args, k)
	}
	return collect(ctx, s.db, func(rows *sql.Rows) (e EventWithIDs, err error) {
		var detail []byte
		if err := rows.Scan(&e.ID, into(&e.At), &e.Kind, &e.Machine, &e.Person, &detail, &e.MachineID); err != nil {
			return e, err
		}
		return e, json.Unmarshal(detail, &e.Detail)
	}, `
SELECT e.id, e.at, e.kind, COALESCE(m.name, ''), COALESCE(p.name, ''), e.detail, COALESCE(e.machine_id, 0)
FROM events e LEFT JOIN machines m ON m.id = e.machine_id LEFT JOIN people p ON p.id = e.person_id
WHERE e.id > ? AND e.at >= ? AND e.kind IN (`+strings.TrimPrefix(strings.Repeat(", ?", len(kinds)), ", ")+`) ORDER BY e.id`, args...)
}

// LastAlive is the last mark of MarkAlive, or zero if there is none.
func (s *Store) LastAlive(ctx context.Context) (time.Time, error) {
	at, err := meta(ctx, s.db, "last_alive")
	if err != nil || at == "" {
		return time.Time{}, err
	}
	return parseTime(at)
}
