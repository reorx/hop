package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// History is what is known about when a machine was connected, oldest first.
type History struct {
	ConfirmedAt *time.Time
	Connections []Connection
	Checks      []SSHDChange
}

// Connection is one period during which a machine was connected.
type Connection struct {
	From    time.Time
	To      *time.Time // nil while it lasts
	HopDown bool       // it ended because hop stopped, not because of the machine
}

// SSHDChange is the sshd of a connected machine beginning or ceasing to answer.
// The first check after connecting always leaves one if there is no answer, see
// hub, so a connection without any is one with a working sshd.
type SSHDChange struct {
	At   time.Time
	Down bool
}

// Histories reads all that decides what the machines were doing from that time
// on: it begins with the last connection before it. Machines are missing if hop
// does not know them.
func (s *Store) Histories(ctx context.Context, machineIDs []int64, from time.Time) (map[int64]*History, error) {
	ids, err := json.Marshal(machineIDs)
	if err != nil {
		return nil, err
	}
	since := formatTime(from)
	out := make(map[int64]*History, len(machineIDs))
	_, err = collect(ctx, s.db, func(rows *sql.Rows) (none struct{}, err error) {
		var id int64
		h := &History{}
		err = rows.Scan(&id, intoPtr(&h.ConfirmedAt))
		out[id] = h
		return none, err
	}, "SELECT id, confirmed_at FROM machines WHERE id IN (SELECT value FROM json_each(?))", string(ids))
	if err != nil {
		return nil, err
	}
	_, err = collect(ctx, s.db, func(rows *sql.Rows) (none struct{}, err error) {
		var id int64
		var c Connection
		if err = rows.Scan(&id, into(&c.From), intoPtr(&c.To), &c.HopDown); err == nil {
			out[id].Connections = append(out[id].Connections, c)
		}
		return none, err
	}, `
SELECT p.machine_id, p.online_at, p.offline_at, p.reason = 'server_stop'
FROM machines m JOIN presence p ON p.machine_id = m.id AND p.online_at >= COALESCE(
	(SELECT MAX(online_at) FROM presence WHERE machine_id = m.id AND online_at < ?2), '')
WHERE m.id IN (SELECT value FROM json_each(?1))
ORDER BY p.machine_id, p.online_at, p.id`, string(ids), since)
	if err != nil {
		return nil, err
	}
	_, err = collect(ctx, s.db, func(rows *sql.Rows) (none struct{}, err error) {
		var id int64
		var c SSHDChange
		if err = rows.Scan(&id, into(&c.At), &c.Down); err == nil {
			out[id].Checks = append(out[id].Checks, c)
		}
		return none, err
	}, `
SELECT e.machine_id, e.at, e.kind = 'sshd_down'
FROM machines m JOIN events e INDEXED BY events_sshd ON e.kind IN ('sshd_down', 'sshd_up') AND e.machine_id = m.id AND e.at >= COALESCE(
	(SELECT MAX(at) FROM events INDEXED BY events_sshd WHERE kind IN ('sshd_down', 'sshd_up') AND machine_id = m.id AND at < ?2), '')
WHERE m.id IN (SELECT value FROM json_each(?1))
ORDER BY e.machine_id, e.at, e.id`, string(ids), since)
	return out, err
}

// Outage is a time during which hop itself was not running.
type Outage struct{ From, To time.Time }

// Outages lists when hop was down, oldest first, beginning with the run that was
// going on at that time. After a crash nothing tells when it happened except the
// connections that Recover ended. If there were none, the outage is missing.
func (s *Store) Outages(ctx context.Context, since time.Time) ([]Outage, error) {
	return collect(ctx, s.db, func(rows *sql.Rows) (o Outage, err error) {
		err = rows.Scan(into(&o.From), into(&o.To))
		return o, err
	}, `
WITH runs AS (
	SELECT at AS began, LEAD(at) OVER (ORDER BY at, id) AS next FROM events
	WHERE kind = 'started' AND at >= COALESCE((SELECT MAX(at) FROM events WHERE kind = 'started' AND at <= ?1), '')
), ends AS (
	SELECT COALESCE(
		(SELECT MAX(at) FROM events WHERE kind = 'stopped' AND at BETWEEN began AND next),
		(SELECT MAX(offline_at) FROM presence WHERE reason = 'server_stop' AND offline_at BETWEEN began AND next)) AS ended, next
	FROM runs WHERE next IS NOT NULL
)
SELECT ended, next FROM ends WHERE ended IS NOT NULL ORDER BY next`, formatTime(since))
}
