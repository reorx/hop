package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/store"
)

// A machine whose network has come back connects again while hop still believes
// in the old connection.
func TestReconnectingAfterLosingTheNetwork(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, m := h.person("alice"), h.machine("vendor-a")
	l := alice.login("vendor-a")
	before := m.lastPresence()

	m.freeze()
	m.dial()
	waitFor(t, "the new connection to replace the old one", func() bool { return m.lastPresence().ID != before.ID })
	if r := alice.run("vendor-a.hop", "echo in"); r.stdout != "in\n" {
		t.Errorf("%+v", r)
	}
	l.wantEndWithin(patience)
	all := must(h.Store.Presence(context.Background(), m.ID))
	if len(all) != 2 || all[0].OfflineAt == nil || all[0].Reason != store.ReasonReplaced || all[1].OfflineAt != nil {
		t.Errorf("%+v", all)
	}
	if s := m.sessions()[0]; s.Reason != store.ReasonMachineOffline {
		t.Errorf("%+v", s)
	}
}

func TestCheckingTheSSHD(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, m := h.person("alice"), h.machine("vendor-a")
	want := func(when string, state hub.State, ok bool) {
		t.Helper()
		s, err := h.Hub.Check(context.Background(), m.ID)
		if err != nil || s.State != state || s.State != hub.StateOffline && (s.Check == nil || s.Check.OK != ok || ok && !s.Check.HostKeyOK) {
			t.Errorf("%s: %+v, %+v, %v", when, s, s.Check, err)
		}
	}
	want("sshd runs", hub.StateOnline, true)
	m.sshd.kill()
	want("sshd is gone", hub.StateUnresponsive, false)
	if e := h.events(); e[store.EventSSHDDown] != 1 || e[store.EventSSHDUp] != 0 {
		t.Errorf("%v", e)
	}
	m.startSSHD()
	want("sshd is back", hub.StateOnline, true)
	if e := h.events(); e[store.EventSSHDDown] != 1 || e[store.EventSSHDUp] != 1 {
		t.Errorf("%v", e)
	}
	if r := alice.run("vendor-a.hop", "echo in"); r.stdout != "in\n" {
		t.Errorf("%+v", r)
	}
	m.dialer.kill()
	waitFor(t, "the machine to go offline", func() bool { return m.status().State == hub.StateOffline })
	want("not connected", hub.StateOffline, false)
}

// A login that fails because sshd is down makes hop look again, so that the list
// of machines says so too.
func TestFailedLoginUpdatesTheStatus(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, m := h.person("alice"), h.machine("vendor-a")
	m.sshd.kill()
	alice.run("vendor-a.hop", "true").wantRefused(t, "login", "its sshd is not responding")
	waitFor(t, "hop to notice", func() bool { return m.status().State == hub.StateUnresponsive })
}

// Since OpenSSH 9.8 an sshd shuts out an address after a few failed logins. All
// logins through hop come from the same one.
func TestSSHDThatShutsEverybodyOut(t *testing.T) {
	t.Parallel()
	if v := sshdVersion(); v < 908 {
		t.Skipf("OpenSSH %d.%d does not do that yet", v/100, v%100)
	}
	h := newHop(t)
	alice, m := h.person("alice"), h.offlineMachine("vendor-a")
	bob := h.userOf("bob", newKey(t, h.path("bob"))) // whom the machine does not know
	made(h.Store.AddPerson(context.Background(), "bob", bob.key.PublicKey(), "", anAdmin, 0, time.Now()))
	m.sshd.kill()
	m.startSSHD("PerSourcePenalties yes") // as it is by default
	m.dial()
	m.waitOnline()

	const says = "vendor-a's sshd refused the connection: Not allowed at this time\n"
	var r result
	for range 10 {
		if r = bob.run("vendor-a.hop", "true"); r.explains(says) {
			break
		}
	}
	r.wantRefused(t, "bob", says)
	alice.run("vendor-a.hop", "true").wantRefused(t, "alice, who did nothing", says)
	s, err := h.Hub.Check(context.Background(), m.ID)
	if err != nil || s.State != hub.StateUnresponsive || s.Check.Refused != "Not allowed at this time" {
		t.Errorf("%+v, %+v, %v", s, s.Check, err)
	}

	m.sshd.kill() // a new one has forgotten it all
	m.startSSHD()
	if s, err := h.Hub.Check(context.Background(), m.ID); err != nil || s.State != hub.StateOnline || s.Check.Refused != "" {
		t.Errorf("%+v, %+v, %v", s, s.Check, err)
	}
	alice.login("vendor-a").wantAlive()
}
