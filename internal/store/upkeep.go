package store

import (
	"context"
	"database/sql"
	"time"
)

// MarkAlive notes that hop is running. After a crash, the last mark is the best
// guess for when everything that was open came to an end.
func (s *Store) MarkAlive(ctx context.Context, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO meta (key, value) VALUES ('last_alive', ?)
ON CONFLICT (key) DO UPDATE SET value = excluded.value`, formatTime(at))
	return err
}

// Recover ends the presence and sessions that the last run left open, at the
// last mark or, for what began after it, at their start.
//
// Only hop serve calls it, once, after it has the SSH port to itself and before
// it accepts anyone. While another hop is serving, it would end what is open there.
func (s *Store) Recover(ctx context.Context) error {
	return inTx(ctx, s.db, func(tx *sql.Tx) error {
		for _, statement := range []string{
			`INSERT INTO events (at, kind, person_id, machine_id, detail)
SELECT ` + lastSeen("started_at") + `, 'logout', person_id, machine_id, json_object('reason', 'server_stop', 'started_at', started_at) FROM sessions WHERE ended_at IS NULL ORDER BY id`,
			`UPDATE sessions SET ended_at = ` + lastSeen("started_at") + `, reason = 'server_stop' WHERE ended_at IS NULL`,
			`INSERT INTO events (at, kind, machine_id, detail)
SELECT ` + lastSeen("online_at") + `, 'offline', machine_id, '{"reason":"server_stop"}' FROM presence WHERE offline_at IS NULL ORDER BY id`,
			`UPDATE presence SET offline_at = ` + lastSeen("online_at") + `, reason = 'server_stop' WHERE offline_at IS NULL`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
}

// lastSeen is SQL for the last mark, but not before the time in column start.
func lastSeen(start string) string {
	return "MAX(" + start + ", COALESCE((SELECT value FROM meta WHERE key = 'last_alive'), " + start + "))"
}

// Cleanup deletes web sessions that have run out and history older than a year,
// alerts included. What is still going on stays, however long ago it began, and so
// does the latest presence of each machine: it tells since when the machine is
// offline, and that it has been online at all.
func (s *Store) Cleanup(ctx context.Context, now time.Time) error {
	limit := formatTime(now.AddDate(-1, 0, 0))
	return inTx(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM web_sessions WHERE last_used_at <= ?", formatTime(now.Add(-WebSessionLife))); err != nil {
			return err
		}
		for _, statement := range []string{
			"DELETE FROM presence WHERE offline_at < ? AND id NOT IN (SELECT MAX(id) FROM presence GROUP BY machine_id)",
			"DELETE FROM sessions WHERE ended_at < ?",
			"DELETE FROM events WHERE at < ?",
			"DELETE FROM alerts WHERE ended_at < ?",
		} {
			if _, err := tx.ExecContext(ctx, statement, limit); err != nil {
				return err
			}
		}
		return nil
	})
}
