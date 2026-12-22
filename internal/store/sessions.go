package store

import (
	"context"
	"database/sql"
	"time"
)

// Session is one login of a person to a machine. Up is from the person to the machine.
type Session struct {
	ID        int64
	PersonID  int64
	MachineID int64
	StartedAt time.Time
	EndedAt   *time.Time
	BytesUp   int64
	BytesDown int64
	Reason    string
}

type SessionEnd struct {
	At        time.Time
	Reason    string
	BytesUp   int64
	BytesDown int64
}

// StartSession records a login, and returns the ID for EndSession. remoteIP is
// where the person connects from; it only goes into the event.
func (s *Store) StartSession(ctx context.Context, personID, machineID int64, remoteIP string, at time.Time) (id int64, err error) {
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
		id, err = insertedID(tx.ExecContext(ctx, "INSERT INTO sessions (person_id, machine_id, started_at) VALUES (?, ?, ?)",
			personID, machineID, formatTime(at)))
		if err != nil {
			return err
		}
		return addEvent(ctx, tx, NewEvent{At: at, Kind: EventLogin, PersonID: personID, MachineID: machineID, Detail: map[string]any{"ip": remoteIP}})
	})
	return id, err
}

// EndSession records the end of a login. Only the first call for an ID counts.
func (s *Store) EndSession(ctx context.Context, id int64, end SessionEnd) error {
	return inTx(ctx, s.db, func(tx *sql.Tx) error {
		ended, err := collect(ctx, tx, scanSession, `
UPDATE sessions SET ended_at = ?, reason = ?, bytes_up = ?, bytes_down = ? WHERE id = ? AND ended_at IS NULL
RETURNING `+sessionColumns, formatTime(end.At), end.Reason, end.BytesUp, end.BytesDown, id)
		if err != nil || len(ended) == 0 {
			return err
		}
		return addEvent(ctx, tx, NewEvent{At: end.At, Kind: EventLogout, PersonID: ended[0].PersonID, MachineID: ended[0].MachineID,
			Detail: map[string]any{"reason": end.Reason, "started_at": formatTime(ended[0].StartedAt), "bytes_up": end.BytesUp, "bytes_down": end.BytesDown}})
	})
}

const sessionColumns = "id, person_id, machine_id, started_at, ended_at, bytes_up, bytes_down, reason"

func scanSession(rows *sql.Rows) (s Session, err error) {
	err = rows.Scan(&s.ID, &s.PersonID, &s.MachineID, into(&s.StartedAt), intoPtr(&s.EndedAt), &s.BytesUp, &s.BytesDown, &s.Reason)
	return s, err
}

// Sessions lists the logins to a machine, oldest first.
func (s *Store) Sessions(ctx context.Context, machineID int64) ([]Session, error) {
	return collect(ctx, s.db, scanSession, "SELECT "+sessionColumns+" FROM sessions WHERE machine_id = ? ORDER BY started_at, id", machineID)
}
