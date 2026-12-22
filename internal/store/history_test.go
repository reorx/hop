package store

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestPresenceAndSessions(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	m := activeMachine(t, s, "vendor-a", 1)
	alice := made(s.AddPerson(ctx, "alice", testKey(t, 2), "", anAdmin, 0, t0))
	before := eventKinds(t, s)

	online := must(s.StartPresence(ctx, m.ID, "192.0.2.10", t0))
	login := must(s.StartSession(ctx, alice.ID, m.ID, "198.51.100.7", t0.Add(time.Minute)))
	check(t, s.EndSession(ctx, login, SessionEnd{At: t0.Add(2 * time.Minute), Reason: ReasonKicked, BytesUp: 10, BytesDown: 1 << 40}))
	check(t, s.EndPresence(ctx, online, ReasonTimeout, t0.Add(3*time.Minute)))
	// A second end, for example while shutting down, keeps the first.
	check(t, s.EndSession(ctx, login, SessionEnd{At: t0.Add(time.Hour), Reason: ReasonServerStop}))
	check(t, s.EndPresence(ctx, online, ReasonServerStop, t0.Add(time.Hour)))

	offline, ended := t0.Add(3*time.Minute), t0.Add(2*time.Minute)
	if got, want := must(s.Presence(ctx, m.ID)), []Presence{{online, m.ID, t0, &offline, "192.0.2.10", ReasonTimeout}}; !reflect.DeepEqual(got, want) {
		t.Errorf("presence: %+v, want %+v", got, want)
	}
	if got, want := must(s.Sessions(ctx, m.ID)), []Session{{login, alice.ID, m.ID, t0.Add(time.Minute), &ended, 10, 1 << 40, ReasonKicked}}; !reflect.DeepEqual(got, want) {
		t.Errorf("sessions: %+v, want %+v", got, want)
	}
	if got := eventKinds(t, s); got != before+" online login logout offline" {
		t.Errorf("events: %s", got)
	}
	want := []Event{
		{At: offline, Kind: EventOffline, Machine: "vendor-a", Detail: map[string]any{"reason": "timeout"}},
		{At: ended, Kind: EventLogout, Machine: "vendor-a", Person: "alice", Detail: map[string]any{"reason": "kicked", "started_at": "2026-03-01T08:31:00.000Z", "bytes_up": 10.0, "bytes_down": float64(1 << 40)}},
		{At: t0.Add(time.Minute), Kind: EventLogin, Machine: "vendor-a", Person: "alice", Detail: map[string]any{"ip": "198.51.100.7"}},
		{At: t0, Kind: EventOnline, Machine: "vendor-a", Detail: map[string]any{"ip": "192.0.2.10"}},
	}
	got := must(s.Events(ctx, EventFilter{Since: t0, Machine: "vendor-a"}))
	got = slices.DeleteFunc(got, func(e Event) bool {
		return !slices.Contains([]string{EventOnline, EventOffline, EventLogin, EventLogout}, e.Kind)
	})
	if !slices.IsSortedFunc(got, func(a, b Event) int { return int(b.ID - a.ID) }) {
		t.Errorf("events are not in the order of their IDs: %+v", got)
	}
	for i := range got {
		got[i].ID = 0
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events: %+v\nwant %+v", got, want)
	}
}

func TestLastOffline(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	a, b, c := activeMachine(t, s, "a", 1), activeMachine(t, s, "b", 2), activeMachine(t, s, "c", 3)
	for i := range 3 {
		at := t0.Add(time.Duration(i) * time.Hour)
		check(t, s.EndPresence(ctx, must(s.StartPresence(ctx, a.ID, "", at)), ReasonClosed, at.Add(time.Minute)))
	}
	must(s.StartPresence(ctx, b.ID, "", t0))
	want := map[int64]time.Time{a.ID: t0.Add(2*time.Hour + time.Minute)}
	if got := must(s.LastOffline(ctx)); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v (b=%d is still online, c=%d never was)", got, want, b.ID, c.ID)
	}
}

func TestEvents(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	a := activeMachine(t, s, "vendor-a", 1)
	b := activeMachine(t, s, "vendor-b", 2)
	alice := made(s.AddPerson(ctx, "alice", testKey(t, 3), "", anAdmin, 0, t0))
	base := t0.Add(24 * time.Hour)
	check(t, s.AddEvent(ctx, NewEvent{At: base, Kind: EventStarted, Detail: map[string]any{"version": "v1"}}))
	check(t, s.AddEvent(ctx, NewEvent{At: base.Add(time.Second), Kind: EventSSHDDown, MachineID: a.ID}))
	check(t, s.AddEvent(ctx, NewEvent{At: base.Add(time.Second), Kind: EventSSHDUp, MachineID: a.ID}))
	check(t, s.AddEvent(ctx, NewEvent{At: base.Add(2 * time.Second), Kind: EventKicked, MachineID: b.ID, PersonID: alice.ID}))

	kinds := func(f EventFilter) (out []string) {
		for _, e := range must(s.Events(ctx, f)) {
			out = append(out, e.Kind)
		}
		return out
	}
	if got, want := kinds(EventFilter{Since: base}), []string{EventKicked, EventSSHDUp, EventSSHDDown, EventStarted}; !slices.Equal(got, want) {
		t.Errorf("since base: %v, want %v", got, want)
	}
	if got, want := kinds(EventFilter{Since: base.Add(time.Millisecond), Limit: 2}), []string{EventKicked, EventSSHDUp}; !slices.Equal(got, want) {
		t.Errorf("newest two: %v, want %v", got, want)
	}
	if got, want := kinds(EventFilter{Machine: "vendor-a", Limit: 3}), []string{EventSSHDUp, EventSSHDDown, EventConfirmed}; !slices.Equal(got, want) {
		t.Errorf("of vendor-a: %v, want %v", got, want)
	}
	if got, want := kinds(EventFilter{Kinds: []string{EventSSHDUp, EventStarted}}), []string{EventSSHDUp, EventStarted}; !slices.Equal(got, want) {
		t.Errorf("of two kinds: %v, want %v", got, want)
	}
	all := must(s.Events(ctx, EventFilter{}))
	for i, e := range all { // two of them happened at the same time
		older := kinds(EventFilter{Before: e.Place()})
		if want := kinds(EventFilter{})[i+1:]; !slices.Equal(older, want) {
			t.Errorf("older than number %d: %v, want %v", i, older, want)
		}
	}

	// The history of a name goes on after the machine is replaced.
	check(t, noChange(s.Revoke(ctx, a.ID, alice.ID, base.Add(time.Hour))))
	again := invite("vendor-a")
	again.CodeHash = "second"
	made(s.Invite(ctx, again, alice.ID, base.Add(2*time.Hour)))
	if got, want := kinds(EventFilter{Machine: "vendor-a", Limit: 3}), []string{EventInvited, EventRevoked, EventSSHDUp}; !slices.Equal(got, want) {
		t.Errorf("after replacing vendor-a: %v, want %v", got, want)
	}
	if got, want := kinds(EventFilter{MachineID: a.ID, Limit: 2}), []string{EventRevoked, EventSSHDUp}; !slices.Equal(got, want) {
		t.Errorf("of the first vendor-a only: %v, want %v", got, want)
	}
}

func TestRecoverEndsWhatTheLastRunLeftOpen(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	a, b := activeMachine(t, s, "a", 1), activeMachine(t, s, "b", 2)
	alice := made(s.AddPerson(ctx, "alice", testKey(t, 3), "", anAdmin, 0, t0))
	base := t0.Add(time.Hour)

	done := must(s.StartPresence(ctx, a.ID, "", base))
	check(t, s.EndPresence(ctx, done, ReasonClosed, base.Add(time.Second)))
	must(s.StartPresence(ctx, a.ID, "", base.Add(time.Minute)))
	must(s.StartSession(ctx, alice.ID, a.ID, "", base.Add(2*time.Minute)))
	check(t, s.MarkAlive(ctx, base))
	alive := base.Add(10 * time.Minute)
	check(t, s.MarkAlive(ctx, alive))
	late := base.Add(10*time.Minute + 20*time.Second) // connected after the last mark
	must(s.StartPresence(ctx, b.ID, "", late))
	before := eventKinds(t, s)

	for range 2 { // the second time there is nothing left to do
		check(t, s.Recover(ctx))
		pa, pb, sa := must(s.Presence(ctx, a.ID)), must(s.Presence(ctx, b.ID)), must(s.Sessions(ctx, a.ID))
		if len(pa) != 2 || !pa[0].OfflineAt.Equal(base.Add(time.Second)) || pa[0].Reason != ReasonClosed {
			t.Fatalf("the finished row changed: %+v", pa)
		}
		if !pa[1].OfflineAt.Equal(alive) || pa[1].Reason != ReasonServerStop {
			t.Fatalf("presence of a: %+v", pa[1])
		}
		if len(pb) != 1 || !pb[0].OfflineAt.Equal(late) || pb[0].Reason != ReasonServerStop {
			t.Fatalf("presence of b: %+v", pb)
		}
		if len(sa) != 1 || !sa[0].EndedAt.Equal(alive) || sa[0].Reason != ReasonServerStop {
			t.Fatalf("session: %+v", sa)
		}
		if got := eventKinds(t, s); got != before+" logout offline offline" {
			t.Fatalf("events: %s", got)
		}
	}
	// Newest first: b went offline and online, then a's connection, then the login.
	e := must(s.Events(ctx, EventFilter{Limit: 4}))[3]
	if !e.At.Equal(alive) || e.Machine != "a" || e.Person != "alice" {
		t.Fatalf("recorded %+v", e)
	}
	if want := (map[string]any{"reason": "server_stop", "started_at": "2026-03-01T09:32:00.000Z"}); !reflect.DeepEqual(e.Detail, want) {
		t.Fatalf("recorded %v, want %v", e.Detail, want)
	}
}

func TestRecoverWithoutAMark(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	m := activeMachine(t, s, "a", 1)
	must(s.StartPresence(ctx, m.ID, "", t0))
	check(t, s.Recover(ctx))
	if p := must(s.Presence(ctx, m.ID))[0]; !p.OfflineAt.Equal(t0) {
		t.Fatalf("ended at %v", p.OfflineAt)
	}
}

func TestCleanupDeletesOnlyWhatIsOlderThanAYear(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	m := activeMachine(t, s, "a", 1)
	alice := made(s.AddPerson(ctx, "alice", testKey(t, 2), "", anAdmin, 0, t0))
	now := t0.AddDate(2, 0, 0)
	limit := now.AddDate(-1, 0, 0)

	type row struct{ start, end time.Time }
	rows := []row{
		{limit.Add(-48 * time.Hour), limit.Add(-time.Millisecond)}, // ended just too long ago
		{limit.Add(-48 * time.Hour), limit},                        // began before the limit, ended on it
		{limit.Add(-48 * time.Hour), time.Time{}},                  // still going on
		{now.Add(-time.Hour), now},
	}
	for _, r := range rows {
		p := must(s.StartPresence(ctx, m.ID, "", r.start))
		l := must(s.StartSession(ctx, alice.ID, m.ID, "", r.start))
		if !r.end.IsZero() {
			check(t, s.EndPresence(ctx, p, ReasonClosed, r.end))
			check(t, s.EndSession(ctx, l, SessionEnd{At: r.end, Reason: ReasonClosed}))
		}
		var ended *time.Time
		if !r.end.IsZero() {
			ended = &r.end
		}
		_, err := s.db.Exec("INSERT INTO alerts (machine_id, kind, started_at, ended_at) VALUES (?, 'offline', ?, ?)", m.ID, formatTime(r.start), formatTimePtr(ended))
		check(t, err)
	}
	check(t, s.Cleanup(ctx, now))
	var alerts int
	check(t, s.db.QueryRow("SELECT COUNT(*) FROM alerts").Scan(&alerts))
	if alerts != 3 {
		t.Errorf("%d alerts are left, want 3", alerts)
	}

	presence, sessions := must(s.Presence(ctx, m.ID)), must(s.Sessions(ctx, m.ID))
	if len(presence) != 3 || len(sessions) != 3 {
		t.Fatalf("%d presence rows and %d sessions left, want 3 and 3", len(presence), len(sessions))
	}
	for i, p := range presence {
		if !p.OnlineAt.Equal(rows[i+1].start) || !sessions[i].StartedAt.Equal(rows[i+1].start) {
			t.Errorf("row %d is not the expected one: %+v %+v", i, p, sessions[i])
		}
	}
	for _, e := range must(s.Events(ctx, EventFilter{})) {
		if e.At.Before(limit) {
			t.Errorf("an event from %v is left", e.At)
		}
	}
	if got := eventKinds(t, s); got != "offline logout online login offline logout" {
		t.Errorf("events left: %s", got)
	}
	if len(must(s.ListMachines(ctx, true))) != 1 || len(must(s.ListPeople(ctx))) != 1 {
		t.Error("cleanup touched machines or people")
	}
}

func TestCleanupKeepsTheLatestPresenceOfEachMachine(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	a, b := activeMachine(t, s, "a", 1), activeMachine(t, s, "b", 2)
	for _, id := range []int64{a.ID, a.ID, b.ID} {
		p := must(s.StartPresence(ctx, id, "", t0))
		check(t, s.EndPresence(ctx, p, ReasonClosed, t0.Add(time.Duration(p)*time.Hour)))
	}
	before := must(s.LastOffline(ctx))
	check(t, s.Cleanup(ctx, t0.AddDate(5, 0, 0)))
	if got := must(s.LastOffline(ctx)); len(got) != 2 || !got[a.ID].Equal(before[a.ID]) || !got[b.ID].Equal(before[b.ID]) {
		t.Errorf("last offline %v, before the cleanup %v", got, before)
	}
	if n := len(must(s.Presence(ctx, a.ID))); n != 1 {
		t.Errorf("%d presence rows of a are left, want 1", n)
	}
}

// Rows are sorted and compared as text, so the text must sort like the time.
func TestStoredTimesSortLikeTimes(t *testing.T) {
	r := rand.New(rand.NewPCG(20261222, 1))
	zone := time.FixedZone("", 8*3600)
	random := func() time.Time {
		at := t0.Add(time.Duration(r.Int64N(int64(3 * time.Second)))).In([]*time.Location{time.UTC, zone}[r.IntN(2)])
		return at.Truncate([]time.Duration{time.Second, 100 * time.Millisecond, time.Nanosecond}[r.IntN(3)])
	}
	for range 20000 {
		a, b := random(), random()
		ta, tb := formatTime(a), formatTime(b)
		a, b = a.Truncate(time.Millisecond), b.Truncate(time.Millisecond)
		if a.Compare(b) != compareText(ta, tb) {
			t.Fatalf("%v and %v are stored as %s and %s", a, b, ta, tb)
		}
		if back := must(parseTime(ta)); !back.Equal(a) || back.Location() != time.UTC {
			t.Fatalf("%v came back as %v", a, back)
		}
		if _, err := time.Parse(time.RFC3339, ta); err != nil {
			t.Fatal(err)
		}
	}
}

func compareText(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
