package store

import (
	"database/sql"
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

const week = 7 * 24 * time.Hour

func TestWebSessionsLastWhileTheyAreUsed(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice := made(s.AddPerson(ctx, "alice", testKey(t, 1), "", anAdmin, 0, t0))
	id := must(s.StartWebSession(ctx, NewWebSession{TokenHash: "a", PersonID: alice.ID, RemoteIP: "192.0.2.7", UserAgent: "Browser"}, t0))
	if e := must(s.Events(ctx, EventFilter{Limit: 1}))[0]; e.Kind != EventWebLogin || e.Person != "alice" || e.Detail["ip"] != "192.0.2.7" {
		t.Errorf("recorded %+v", e)
	}
	got := must(s.WebSession(ctx, "a", t0.Add(-time.Millisecond)))
	if want := (WebSession{ID: id, PersonID: alice.ID, Person: "alice", LastUsedAt: t0}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	for name, c := range map[string]struct {
		hash  string
		after time.Time
	}{"unknown": {"b", t0.Add(-time.Hour)}, "used last at the limit": {"a", t0}, "empty": {"", time.Time{}}} {
		if got, err := s.WebSession(ctx, c.hash, c.after); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	check(t, s.TouchWebSession(ctx, id, t0.Add(time.Hour)))
	if got := must(s.WebSession(ctx, "a", t0)); !got.LastUsedAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("after using it: %+v", got)
	}
}

func TestWebSessionsEnd(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice, bob := made(s.AddPerson(ctx, "alice", testKey(t, 1), "", anAdmin, 0, t0)), made(s.AddPerson(ctx, "bob", testKey(t, 2), "", anAdmin, 0, t0))
	start := func(hash string, person int64) int64 {
		return must(s.StartWebSession(ctx, NewWebSession{TokenHash: hash, PersonID: person}, t0))
	}
	want := func(when string, hashes ...string) {
		t.Helper()
		var left []string
		for _, h := range []string{"a1", "a2", "a3", "b1"} {
			if _, err := s.WebSession(ctx, h, time.Time{}); err == nil {
				left = append(left, h)
			}
		}
		if !reflect.DeepEqual(left, hashes) {
			t.Errorf("%s: %v are left, want %v", when, left, hashes)
		}
	}
	first := start("a1", alice.ID)
	start("a2", alice.ID)
	start("b1", bob.ID)
	check(t, s.EndWebSession(ctx, first))
	want("one of alice's ended", "a2", "b1")
	start("a3", alice.ID)
	check(t, s.EndWebSessions(ctx, alice.ID))
	want("all of alice's ended", "b1")

	start("a1", alice.ID)
	check(t, noChange(s.RemovePerson(ctx, alice.ID, bob.ID, t0)))
	want("alice was removed", "b1")
	_, err := s.StartWebSession(ctx, NewWebSession{TokenHash: "a2", PersonID: alice.ID}, t0)
	wantErr(t, err, ErrNotFound)
	made(s.AddPerson(ctx, "alice", testKey(t, 1), "", anAdmin, bob.ID, t0))
	want("alice is back", "b1")
	if got := eventKinds(t, s); got != "person_added person_added web_login web_login web_login web_login web_login person_removed person_added" {
		t.Errorf("events: %s", got)
	}
}

func TestCleanupDeletesUnusedWebSessions(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice := made(s.AddPerson(ctx, "alice", testKey(t, 1), "", anAdmin, 0, t0))
	now := t0.Add(week)
	must(s.StartWebSession(ctx, NewWebSession{TokenHash: "old", PersonID: alice.ID}, t0))
	must(s.StartWebSession(ctx, NewWebSession{TokenHash: "new", PersonID: alice.ID}, t0.Add(time.Millisecond)))
	check(t, s.Cleanup(ctx, now))
	_, err := s.WebSession(ctx, "old", time.Time{})
	wantErr(t, err, ErrNotFound)
	must(s.WebSession(ctx, "new", time.Time{}))
}

// What the programs of the first two phases wrote, in the columns they had.
const earlierRows = `
INSERT INTO machines (id, name, group_name, note, status, login_user, invite_hash, invite_expires_at, public_key, fingerprint, host_keys, hostname, os, arch, enrolled_ip, expires_at, created_at, enrolled_at, confirmed_at, revoked_at, revoke_reason) VALUES
	(1, 'vendor-a', '现场', '机房 3 楼', 'active', 'root', 'h1', '2026-03-02T08:30:00.000Z', 'ssh-ed25519 AAAA', 'SHA256:m1', 'ssh-ed25519 BBBB', 'node-1', 'Debian 12', 'x86_64', '192.0.2.10', '2027-03-01T08:30:00.000Z', '2026-03-01T08:30:00.000Z', '2026-03-01T08:31:00.000Z', '2026-03-01T08:32:00.000Z', NULL, ''),
	(2, 'vendor-b', '', '', 'invited', 'ubuntu', 'h2', '2026-03-02T08:30:00.000Z', NULL, NULL, '', '', '', '', '', NULL, '2026-03-01T08:30:00.000Z', NULL, NULL, NULL, ''),
	(3, 'old', '现场', '', 'revoked', 'root', 'h3', '2026-03-02T08:30:00.000Z', 'ssh-ed25519 CCCC', 'SHA256:m3', 'ssh-ed25519 DDDD', 'node-3', 'Debian 12', 'x86_64', '192.0.2.11', NULL, '2026-03-01T08:30:00.000Z', '2026-03-01T08:31:00.000Z', '2026-03-01T08:32:00.000Z', '2026-03-01T08:33:00.000Z', 'manual');
INSERT INTO people (id, name, created_at, removed_at) VALUES
	(1, 'alice', '2026-03-01T08:30:00.000Z', NULL), (2, 'bob', '2026-03-01T08:30:00.000Z', NULL), (3, 'gone', '2026-03-01T08:30:00.000Z', '2026-03-01T09:30:00.000Z');
INSERT INTO person_keys (person_id, public_key, fingerprint, comment, created_at, last_used_at) VALUES
	(1, 'ssh-ed25519 EEEE', 'SHA256:p1', 'alice@laptop', '2026-03-01T08:30:00.000Z', '2026-03-01T08:40:00.000Z'), (2, 'ssh-ed25519 FFFF', 'SHA256:p2', '', '2026-03-01T08:30:00.000Z', NULL);
INSERT INTO presence (machine_id, online_at, offline_at, remote_ip, reason) VALUES (1, '2026-03-01T08:33:00.000Z', '2026-03-01T09:33:00.000Z', '192.0.2.10', 'timeout'), (1, '2026-03-01T09:34:00.000Z', NULL, '192.0.2.10', '');
INSERT INTO sessions (person_id, machine_id, started_at, ended_at, bytes_up, bytes_down, reason) VALUES (1, 1, '2026-03-01T08:40:00.000Z', '2026-03-01T08:41:00.000Z', 10, 20, 'closed'), (3, 1, '2026-03-01T08:42:00.000Z', '2026-03-01T08:43:00.000Z', 1, 2, 'person_removed');
INSERT INTO events (at, kind, person_id, machine_id, detail) VALUES ('2026-03-01T08:30:00.000Z', 'person_added', NULL, NULL, '{"fingerprint":"SHA256:p1","name":"alice"}'), ('2026-03-01T08:32:00.000Z', 'confirmed', 1, 1, '{}');
INSERT INTO meta (key, value) VALUES ('last_alive', '2026-03-01T10:00:00.000Z');`

// What the third phase wrote besides, in its new columns.
const phaseThreeRows = `
UPDATE people SET role = 'admin' WHERE removed_at IS NULL;
INSERT INTO machines (id, name, status, mode, address, login_user, host_keys, created_at, enrolled_at, confirmed_at) VALUES
	(4, 'web-1', 'active', 'direct', 'web-1.example.com:22', 'deploy', 'ssh-ed25519 GGGG', '2026-03-01T08:30:00.000Z', '2026-03-01T08:30:00.000Z', '2026-03-01T08:30:00.000Z');`

// An older database gets the new tables and columns and keeps everything it has.
// Whoever was there may do as much as before.
func TestUpgrades(t *testing.T) {
	for version := 1; version < len(migrations); version++ {
		path := filepath.Join(t.TempDir(), "hop.db")
		db := emptyDatabase(t, path)
		check(t, migrate(t.Context(), db, migrations[:version]))
		_, err := db.Exec(earlierRows)
		check(t, err)
		rows := 15
		if version >= 3 {
			_, err := db.Exec(phaseThreeRows)
			check(t, err)
			rows++
		}
		columns := map[string]string{} // that the tables have so far
		for _, table := range []string{"machines", "people", "person_keys", "presence", "sessions", "events", "meta"} {
			var list string
			check(t, db.QueryRow("SELECT group_concat(name, ', ') FROM pragma_table_info(?)", table).Scan(&list))
			columns[table] = list
		}
		read := func(db *sql.DB) (all []string) {
			for _, table := range slices.Sorted(maps.Keys(columns)) {
				rows := must(db.Query("SELECT json_array(" + columns[table] + ") FROM " + table + " ORDER BY 1"))
				for rows.Next() {
					var row string
					check(t, rows.Scan(&row))
					all = append(all, table+" "+row)
				}
				check(t, rows.Err())
				rows.Close()
			}
			return all
		}
		before := read(db)
		check(t, db.Close())

		s := must(Open(path))
		defer s.Close()
		if after := read(s.db); !slices.Equal(before, after) || len(after) != rows {
			t.Errorf("version %d\nbefore %q\nafter  %q", version, before, after)
		}
		ctx := t.Context()
		for _, p := range must(s.ListPeople(ctx)) {
			if p.Role != RoleAdmin || !must(s.MayLogin(ctx, p.ID, 1)) || !must(s.MayLogin(ctx, p.ID, 2)) {
				t.Errorf("version %d: %+v", version, p)
			}
		}
		if must(s.MayLogin(ctx, 3, 1)) {
			t.Error("somebody who was removed may log in")
		}
		if back := made(s.AddPerson(ctx, "gone", testKey(t, 1), "", AccessEdit{}, 1, t0)); back.ID != 3 || back.Role != RoleMember {
			t.Errorf("version %d: came back as %+v", version, back)
		}
		if m := must(s.MachineByName(ctx, "vendor-a")); m.Mode != ModeDial || m.Address != "" || m.AlertAfter != nil || m.Note != "机房 3 楼" {
			t.Errorf("version %d: %+v", version, m)
		}
		for _, m := range must(s.ListMachines(ctx, true)) {
			if m.Startup != "" {
				t.Errorf("version %d: %s starts by %q, all of them are system services", version, m.Name, m.Startup)
			}
		}
		must(s.StartWebSession(ctx, NewWebSession{TokenHash: "a", PersonID: 1}, t0))
		// The earlier program must not touch it any more.
		wantErr(t, migrate(ctx, s.db, migrations[:version]), ErrNewerDatabase)
	}
}
