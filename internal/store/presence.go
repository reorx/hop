package store

import (
	"context"
	"database/sql"
	"time"
)

// Reasons why a machine's connection or a person's session ended.
const (
	ReasonClosed         = "closed"
	ReasonTimeout        = "timeout"         // presence only
	ReasonReplaced       = "replaced"        // presence only
	ReasonUnreachable    = "unreachable"     // presence only, of a machine that hop connects to
	ReasonKicked         = "kicked"          // sessions only
	ReasonPersonRemoved  = "person_removed"  // sessions only
	ReasonUngranted      = "ungranted"       // sessions only
	ReasonMachineOffline = "machine_offline" // sessions only
	ReasonRevoked        = "revoked"
	ReasonServerStop     = "server_stop"
)

// Presence is one period during which a machine was connected.
type Presence struct {
	ID        int64
	MachineID int64
	OnlineAt  time.Time
	OfflineAt *time.Time
	RemoteIP  string
	Reason    string
}

// StartPresence records that a machine connected, and returns the ID for
// EndPresence. remoteIP is empty for a machine that hop connects to, and then the
// event has its address.
func (s *Store) StartPresence(ctx context.Context, machineID int64, remoteIP string, at time.Time) (id int64, err error) {
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
		id, err = insertedID(tx.ExecContext(ctx, "INSERT INTO presence (machine_id, online_at, remote_ip) VALUES (?, ?, ?)",
			machineID, formatTime(at), remoteIP))
		if err != nil {
			return err
		}
		m, err := first(machines(ctx, tx, "WHERE id = ?", machineID))
		if err != nil {
			return err
		}
		detail := map[string]any{"ip": remoteIP}
		if m.Mode == ModeDirect {
			detail = map[string]any{"address": m.Address}
		}
		return addEvent(ctx, tx, NewEvent{At: at, Kind: EventOnline, MachineID: machineID, Detail: detail})
	})
	return id, err
}

// EndPresence records that a machine disconnected. Only the first call for an ID counts.
func (s *Store) EndPresence(ctx context.Context, id int64, reason string, at time.Time) error {
	return inTx(ctx, s.db, func(tx *sql.Tx) error {
		ended, err := collect(ctx, tx, scanInt, "UPDATE presence SET offline_at = ?, reason = ? WHERE id = ? AND offline_at IS NULL RETURNING machine_id",
			formatTime(at), reason, id)
		if err != nil || len(ended) == 0 {
			return err
		}
		return addEvent(ctx, tx, NewEvent{At: at, Kind: EventOffline, MachineID: ended[0], Detail: map[string]any{"reason": reason}})
	})
}

func scanInt(rows *sql.Rows) (n int64, err error) {
	err = rows.Scan(&n)
	return n, err
}

// Presence lists a machine's connections, oldest first.
func (s *Store) Presence(ctx context.Context, machineID int64) ([]Presence, error) {
	return collect(ctx, s.db, func(rows *sql.Rows) (p Presence, err error) {
		err = rows.Scan(&p.ID, &p.MachineID, into(&p.OnlineAt), intoPtr(&p.OfflineAt), &p.RemoteIP, &p.Reason)
		return p, err
	}, "SELECT id, machine_id, online_at, offline_at, remote_ip, reason FROM presence WHERE machine_id = ? ORDER BY online_at, id", machineID)
}

// LastOffline tells when each machine last disconnected, by machine ID.
// Machines that never did are missing.
func (s *Store) LastOffline(ctx context.Context) (map[int64]time.Time, error) {
	type row struct {
		id int64
		at time.Time
	}
	rows, err := collect(ctx, s.db, func(rows *sql.Rows) (r row, err error) {
		err = rows.Scan(&r.id, into(&r.at))
		return r, err
	}, `
SELECT id, offline_at FROM (
	SELECT id, (SELECT offline_at FROM presence WHERE machine_id = machines.id AND offline_at IS NOT NULL ORDER BY online_at DESC, id DESC LIMIT 1) AS offline_at
	FROM machines
) WHERE offline_at IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	last := make(map[int64]time.Time, len(rows))
	for _, r := range rows {
		last[r.id] = r.at
	}
	return last, nil
}
