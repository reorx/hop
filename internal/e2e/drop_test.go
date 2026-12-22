package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/reorx/hop/internal/store"
)

func TestRevokingDisconnects(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, a, b := h.person("alice"), h.machine("vendor-a"), h.machine("vendor-b")
	toA, alsoToA, toB := alice.login("vendor-a"), alice.login("vendor-a"), alice.login("vendor-b")

	check(t, h.Store.Revoke(context.Background(), a.ID, 0, time.Now()))
	h.Hub.DropMachine(a.ID, store.ReasonRevoked)
	limit := time.Now().Add(time.Second)
	toA.wantEndWithin(time.Until(limit))
	alsoToA.wantEndWithin(time.Until(limit))
	a.dialer.wantExitWithin(t, time.Until(limit))
	toB.wantAlive()
	if b.dialer.hasExited() || b.lastPresence().OfflineAt != nil {
		t.Error("vendor-b should stay connected")
	}

	if p := a.lastPresence(); p.OfflineAt == nil || p.Reason != store.ReasonRevoked {
		t.Errorf("%+v", p)
	}
	for _, s := range a.sessions() {
		if s.EndedAt == nil || s.Reason != store.ReasonRevoked || s.BytesUp == 0 || s.BytesDown == 0 {
			t.Errorf("%+v", s)
		}
	}
	a.dial()
	a.dialer.wantExitWithin(t, patience)
	if !a.dialer.logContains("Permission denied") {
		t.Error("the key should be refused from now on")
	}
	alice.run("vendor-a.hop", "true").wantRefused(t, "login", "vendor-a has been revoked")
}

func TestKickingKeepsTheMachine(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, a := h.person("alice"), h.machine("vendor-a")
	h.machine("vendor-b")
	toA, toB := alice.login("vendor-a"), alice.login("vendor-b")

	if n := h.Hub.DropSessions(a.ID); n != 1 {
		t.Errorf("%d sessions, want 1", n)
	}
	toA.wantEndWithin(time.Second)
	toB.wantAlive()
	if s := a.sessions(); len(s) != 1 || s[0].Reason != store.ReasonKicked {
		t.Errorf("%+v", s)
	}
	alice.login("vendor-a").wantAlive()
	if a.dialer.hasExited() || a.lastPresence().OfflineAt != nil {
		t.Error("the machine should stay connected")
	}
}

func TestRemovingAPersonDisconnectsThem(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, bob, a := h.person("alice"), h.person("bob"), h.machine("vendor-a")
	ofAlice, ofBob := alice.login("vendor-a"), bob.login("vendor-a")

	check(t, h.Store.RemovePerson(context.Background(), alice.id, 0, time.Now()))
	h.Hub.DropPerson(alice.id)
	ofAlice.wantEndWithin(time.Second)
	ofBob.wantAlive()
	if a.dialer.hasExited() {
		t.Error("the machine should stay connected")
	}
	if s := a.sessions(); len(s) != 2 || s[0].Reason != store.ReasonPersonRemoved || s[1].EndedAt != nil {
		t.Errorf("%+v", s)
	}
	alice.run("vendor-a.hop", "true").wantRefused(t, "login", "Permission denied")
	alice.run("hop", "ls").wantRefused(t, "command", "Permission denied")
}
