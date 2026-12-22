package store

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

const week = 7 * 24 * time.Hour

func TestWebSessionsLastWhileTheyAreUsed(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice := must(s.AddPerson(ctx, "alice", testKey(t, 1), "", 0, t0))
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
	alice, bob := must(s.AddPerson(ctx, "alice", testKey(t, 1), "", 0, t0)), must(s.AddPerson(ctx, "bob", testKey(t, 2), "", 0, t0))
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
	check(t, s.RemovePerson(ctx, alice.ID, bob.ID, t0))
	want("alice was removed", "b1")
	_, err := s.StartWebSession(ctx, NewWebSession{TokenHash: "a2", PersonID: alice.ID}, t0)
	wantErr(t, err, ErrNotFound)
	must(s.AddPerson(ctx, "alice", testKey(t, 1), "", bob.ID, t0))
	want("alice is back", "b1")
	if got := eventKinds(t, s); got != "person_added person_added web_login web_login web_login web_login web_login person_removed person_added" {
		t.Errorf("events: %s", got)
	}
}

func TestCleanupDeletesUnusedWebSessions(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice := must(s.AddPerson(ctx, "alice", testKey(t, 1), "", 0, t0))
	now := t0.Add(week)
	must(s.StartWebSession(ctx, NewWebSession{TokenHash: "old", PersonID: alice.ID}, t0))
	must(s.StartWebSession(ctx, NewWebSession{TokenHash: "new", PersonID: alice.ID}, t0.Add(time.Millisecond)))
	check(t, s.Cleanup(ctx, now))
	_, err := s.WebSession(ctx, "old", time.Time{})
	wantErr(t, err, ErrNotFound)
	must(s.WebSession(ctx, "new", time.Time{}))
}

// A database of the first phase gets the new table and keeps everything it has.
func TestUpgradeFromTheFirstPhase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hop.db")
	db := emptyDatabase(t, path)
	check(t, migrate(t.Context(), db, migrations[:1]))
	old := &Store{db: db}
	m := activeMachine(t, old, "vendor-a", 1)
	alice := must(old.AddPerson(t.Context(), "alice", testKey(t, 2), "alice@laptop", 0, t0))
	p := must(old.StartPresence(t.Context(), m.ID, "192.0.2.1", t0))
	check(t, old.EndPresence(t.Context(), p, ReasonTimeout, t0.Add(time.Hour)))
	l := must(old.StartSession(t.Context(), alice.ID, m.ID, "192.0.2.2", t0))
	check(t, old.EndSession(t.Context(), l, SessionEnd{At: t0.Add(time.Minute), Reason: ReasonClosed}))
	type content struct {
		machines []Machine
		people   []Person
		presence []Presence
		sessions []Session
		events   []Event
	}
	read := func(s *Store) content {
		ctx := t.Context()
		return content{must(s.ListMachines(ctx, true)), must(s.ListPeople(ctx)), must(s.Presence(ctx, m.ID)), must(s.Sessions(ctx, m.ID)), must(s.Events(ctx, EventFilter{}))}
	}
	before := read(old)
	check(t, old.Close())

	s := must(Open(path))
	defer s.Close()
	if after := read(s); !reflect.DeepEqual(before, after) {
		t.Errorf("before %+v\nafter %+v", before, after)
	}
	must(s.StartWebSession(t.Context(), NewWebSession{TokenHash: "a", PersonID: alice.ID}, t0))
	// The program of the first phase must not touch it any more.
	wantErr(t, migrate(t.Context(), s.db, migrations[:1]), ErrNewerDatabase)
}
