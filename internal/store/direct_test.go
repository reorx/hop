package store

import (
	"reflect"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func direct(t *testing.T, name string) Direct {
	t.Helper()
	return Direct{Name: name, LoginUser: "root", Address: name + ".example.com:22", HostKeys: []ssh.PublicKey{testKey(t, 200), testKey(t, 201)}}
}

func TestAddDirect(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice := made(s.AddPerson(ctx, "alice", testKey(t, 9), "", anAdmin, 0, t0))
	made(s.AddPerson(ctx, "bob", testKey(t, 8), "", AccessEdit{AddGroups: []string{"own"}}, 0, t0))
	until := t0.AddDate(0, 6, 0)
	d := direct(t, "web-1")
	d.Group, d.Note, d.LoginUser, d.ExpiresAt = "own", "first floor", "ubuntu", &until

	m, change, err := s.AddDirect(ctx, d, alice.ID, t0)
	check(t, err)
	want := Machine{
		ID: m.ID, Name: "web-1", Group: "own", Note: "first floor", Status: StatusActive, Mode: ModeDirect, Address: "web-1.example.com:22",
		LoginUser: "ubuntu", HostKeys: []string{keyText(testKey(t, 200)), keyText(testKey(t, 201))}, ExpiresAt: &until,
		CreatedAt: t0, EnrolledAt: &t0, ConfirmedAt: &t0,
	}
	if got := must(s.MachineByID(ctx, m.ID)); !reflect.DeepEqual(m, want) || !reflect.DeepEqual(got, want) {
		t.Errorf("added %+v\nstored %+v\nwant %+v", m, got, want)
	}
	if got, want := accessTexts(change.After), []string{"alice web-1 admin", "bob web-1 group"}; len(change.Before) != 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("the change was %+v", change)
	}
	e := must(s.Events(ctx, EventFilter{Limit: 1}))[0]
	if want := (map[string]any{"address": "web-1.example.com:22", "user": "ubuntu", "group": "own", "expires_at": "2026-09-01T08:30:00Z"}); e.Kind != EventAdded ||
		e.Person != "alice" || e.Machine != "web-1" || !e.At.Equal(t0) || !reflect.DeepEqual(e.Detail, want) {
		t.Errorf("recorded %+v, want the detail %v", e, want)
	}

	// Any number of them have no key of their own.
	made(s.AddDirect(ctx, direct(t, "web-2"), alice.ID, t0))
	if e := must(s.Events(ctx, EventFilter{Limit: 1}))[0]; !reflect.DeepEqual(e.Detail, map[string]any{"address": "web-2.example.com:22", "user": "root"}) {
		t.Errorf("recorded %+v", e)
	}
}

func TestAddDirectNeedsAFreeName(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	made(s.Invite(ctx, invite("invited"), 0, t0))
	pendingMachine(t, s, "pending", 1)
	old := activeMachine(t, s, "active", 2)
	made(s.AddDirect(ctx, direct(t, "direct"), 0, t0))
	before := dumpAll(t, s)
	for _, name := range []string{"invited", "pending", "active", "direct"} {
		_, _, err := s.AddDirect(ctx, direct(t, name), 0, t0)
		wantErr(t, err, ErrNameTaken)
	}
	_, _, err := s.Invite(ctx, invite("direct"), 0, t0)
	wantErr(t, err, ErrNameTaken)
	if after := dumpAll(t, s); after != before {
		t.Errorf("before\n%s\nafter\n%s", before, after)
	}
	check(t, noChange(s.Revoke(ctx, old.ID, 0, t0)))
	if m := made(s.AddDirect(ctx, direct(t, "active"), 0, t0)); m.ID == old.ID || must(s.MachineByName(ctx, "active")).ID != m.ID {
		t.Errorf("added %+v", m)
	}
}

func TestPresenceOfADirectMachine(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	m := made(s.AddDirect(ctx, direct(t, "web-1"), 0, t0))
	id := must(s.StartPresence(ctx, m.ID, "", t0))
	if e := must(s.Events(ctx, EventFilter{Limit: 1}))[0]; e.Kind != EventOnline || !reflect.DeepEqual(e.Detail, map[string]any{"address": "web-1.example.com:22"}) {
		t.Errorf("recorded %+v", e)
	}
	check(t, s.EndPresence(ctx, id, ReasonUnreachable, t0.Add(time.Hour)))
	if p := must(s.Presence(ctx, m.ID)); len(p) != 1 || p[0].Reason != ReasonUnreachable || p[0].RemoteIP != "" {
		t.Errorf("presence: %+v", p)
	}
}
