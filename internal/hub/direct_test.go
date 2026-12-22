package hub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/store"
)

// network is where the machines are that hop connects to. Nothing answers at an
// address that is not in hosts.
type network struct {
	mu    sync.Mutex
	hosts map[string]*fakeLink
	dials []dialed
	now   int // attempts that go on
	most  int // at the same time
}

type dialed struct {
	address string
	at      time.Time
}

func (n *network) dial(ctx context.Context, address string) (io.ReadWriteCloser, error) {
	n.mu.Lock()
	n.dials = append(n.dials, dialed{address, time.Now()})
	n.now++
	n.most = max(n.most, n.now)
	l := n.hosts[address]
	n.mu.Unlock()
	defer func() { n.mu.Lock(); n.now--; n.mu.Unlock() }()
	if l == nil || l.silent.Load() {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if l.refuse.Load() {
		return nil, fmt.Errorf("connect: %w", syscall.ECONNREFUSED)
	}
	ours, theirs := newDuplex()
	go func() {
		io.WriteString(theirs, l.greeting())
		if l.hangsUp.Load() {
			theirs.Close()
		}
	}()
	select {
	case l.sshd <- theirs:
	default:
	}
	return checkedChannel{ours, l}, nil
}

// to lists when hop connected to an address, counted from start.
func (n *network) to(address string, start time.Time) (all []time.Duration) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, d := range n.dials {
		if d.address == address && !d.at.Before(start) {
			all = append(all, d.at.Sub(start))
		}
	}
	return all
}

// host makes something answer at an address.
func (w *world) host(address string) *fakeLink {
	l := newLink("")
	w.net.mu.Lock()
	defer w.net.mu.Unlock()
	w.net.hosts[address] = l
	return l
}

func addressOf(name string) string { return name + ".example.com:22" }

// added is a machine that hop does not connect to yet.
func (w *world) added(name string) store.Machine {
	w.Helper()
	return made(w.store.AddDirect(context.Background(), store.Direct{Name: name, LoginUser: "root", Address: addressOf(name),
		HostKeys: []ssh.PublicKey{w.newKey()}}, 0, time.Now()))
}

// direct is a machine that hop has connected to.
func (w *world) direct(name string) (store.Machine, *fakeLink) {
	w.Helper()
	m, l := w.added(name), w.host(addressOf(name))
	w.hub.Watch(m.ID)
	w.wantState(m, StateOnline)
	return m, l
}

// loginDirect leaves out the connections of the checks before it.
func (w *world) loginDirect(p *PersonConn, m store.Machine, l *fakeLink) *session {
	w.Helper()
	for len(l.sshd) > 0 {
		<-l.sshd
	}
	return w.login(p, m, l)
}

// directEvents lists what was recorded after adding it, oldest first.
func (w *world) directEvents() string {
	w.Helper()
	return strings.TrimPrefix(strings.ReplaceAll(w.events(), "added ", ""), "added")
}

func TestDirectMachineIsWatched(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.added("web-1"), w.host(addressOf("web-1"))
		w.wantState(m, StateOffline) // nobody has asked to watch it
		start := time.Now()
		w.hub.Watch(m.ID)
		w.wantState(m, StateOnline)
		s := w.hub.Status(m.ID)
		if !s.Since.Equal(start) || s.RemoteIP != "" || !s.Check.OK || !s.Check.HostKeyOK || !s.Check.At.Equal(start) {
			t.Fatalf("%+v, %+v", s, s.Check)
		}
		if p := w.presence(m); len(p) != 1 || p[0].OfflineAt != nil || p[0].RemoteIP != "" {
			t.Fatalf("presence: %+v", p)
		}

		time.Sleep(time.Hour)
		synctest.Wait()
		dials := w.net.to(addressOf("web-1"), start)
		for i, at := range dials[1:] {
			if wait := at - dials[i]; wait > checkDirectEvery || wait < checkDirectEvery*9/10 {
				t.Errorf("a check %s after the one before", wait)
			}
		}
		if len(dials) < 13 || len(dials) > 15 {
			t.Errorf("%d checks in an hour", len(dials))
		}

		alice, _ := w.newPerson("alice")
		login := w.loginDirect(alice, m, l)
		if logins := w.hub.Status(m.ID).Logins; len(logins) != 1 || logins[0].Person != "alice" {
			t.Errorf("logins: %+v", logins)
		}
		login.person.Close()
		login.sshd.Close()
		synctest.Wait()
		if got := w.events(); got != "added online login logout" {
			t.Errorf("events: %s", got)
		}
	})
}

// The random part makes hop check a bit too often, never too late.
func TestDirectChecksDoNotAllHappenAtOnce(t *testing.T) {
	inWorld(t, func(w *world) {
		start := time.Now()
		var machines []store.Machine
		for i := range 15 {
			m, _ := w.direct(fmt.Sprintf("web-%d", i))
			machines = append(machines, m)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		seen := map[time.Duration]bool{}
		for _, m := range machines {
			dials := w.net.to(m.Address, start)
			seen[dials[len(dials)-1].Round(time.Second)] = true
		}
		if len(seen) < 8 {
			t.Errorf("after an hour the 15 machines are checked at only %d different times", len(seen))
		}
	})
}

func TestDirectSSHDStopsAndComesBack(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.direct("web-1")
		time.Sleep(time.Minute)
		stopped := time.Now()
		l.refuse.Store(true)
		for w.hub.Status(m.ID).State == StateOnline {
			time.Sleep(time.Second)
		}
		if took := time.Since(stopped); took > 5*time.Minute {
			t.Errorf("noticed after %s", took)
		}
		w.wantState(m, StateUnresponsive)
		if s := w.hub.Status(m.ID); s.Check.OK || s.Check.Unreachable {
			t.Errorf("%+v", s.Check)
		}

		silent := time.Now()
		time.Sleep(time.Hour)
		synctest.Wait()
		if n := len(w.net.to(m.Address, silent)); n < 60 || n > 67 {
			t.Errorf("%d checks in an hour without an answer", n)
		}
		l.refuse.Store(false)
		time.Sleep(time.Minute)
		w.wantState(m, StateOnline)
		if got := w.directEvents(); got != "online sshd_down sshd_up" {
			t.Errorf("events: %s", got)
		}
		if len(w.presence(m)) != 1 {
			t.Errorf("presence: %+v", w.presence(m))
		}
	})
}

func TestDirectMachineGoesAwayAndComesBack(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.direct("web-1")
		alice, _ := w.newPerson("alice")
		login := w.loginDirect(alice, m, l)
		time.Sleep(time.Second)
		gone := time.Now()
		l.silent.Store(true)
		for w.hub.Status(m.ID).State == StateOnline {
			time.Sleep(time.Second)
		}
		dials := w.net.to(m.Address, gone)
		if took := time.Since(gone); took > 6*time.Minute || len(dials) != 2 || dials[1]-dials[0] != 40*time.Second {
			t.Errorf("offline after %s, tried at %v", took, dials)
		}
		w.wantState(m, StateOffline)
		if s := w.hub.Status(m.ID); s.Check == nil || !s.Check.Unreachable || s.Check.OK || !s.Since.IsZero() {
			t.Errorf("%+v, %+v", s, s.Check)
		}
		if p := w.presence(m); len(p) != 1 || p[0].Reason != store.ReasonUnreachable {
			t.Errorf("presence: %+v", p)
		}
		if !login.ended() || w.sessions(m)[0].Reason != store.ReasonMachineOffline {
			t.Errorf("sessions: %+v", w.sessions(m))
		}

		away := time.Now()
		time.Sleep(time.Hour)
		synctest.Wait()
		if n := len(w.net.to(m.Address, away)); n < 50 || n > 60 { // each takes 10 seconds
			t.Errorf("%d checks in an hour without an answer", n)
		}
		l.silent.Store(false)
		back := time.Now()
		for w.hub.Status(m.ID).State != StateOnline {
			time.Sleep(time.Second)
		}
		if took := time.Since(back); took > checkSilentEvery+checkTimeout {
			t.Errorf("online again after %s", took)
		}
		if s := w.hub.Status(m.ID); s.Since.Before(back) {
			t.Errorf("online since %s, came back at %s", s.Since, back)
		}
		if got := w.directEvents(); got != "online login logout offline online" {
			t.Errorf("events: %s", got)
		}
		w.loginDirect(alice, m, l)
	})
}

// It takes two attempts that fail, 30 seconds apart, however many people try in
// the meantime.
func TestShortInterruptionIsNotOffline(t *testing.T) {
	inWorld(t, func(w *world) {
		ctx := context.Background()
		m, l := w.direct("web-1")
		alice, _ := w.newPerson("alice")
		login := w.loginDirect(alice, m, l)
		time.Sleep(time.Minute)

		l.silent.Store(true)
		start := time.Now()
		wantErr(t, w.hub.Open(ctx, alice, m.ID, notAccepted(t)), ErrUnreachable)
		if took := time.Since(start); took != openTimeout {
			t.Errorf("gave up after %s", took)
		}
		time.Sleep(5 * time.Second)
		if s := must(w.hub.Check(ctx, m.ID)); s.State != StateOnline || s.Check.OK || !s.Check.Unreachable {
			t.Errorf("checking while it cannot be reached: %+v, %+v", s, s.Check)
		}
		l.silent.Store(false)
		time.Sleep(time.Hour)
		w.wantState(m, StateOnline)
		if s := w.hub.Status(m.ID); !s.Check.OK || s.Check.Unreachable {
			t.Errorf("%+v", s.Check)
		}
		if login.ended() || len(w.presence(m)) != 1 {
			t.Error("the interruption had consequences")
		}
	})
}

// Whoever cannot log in makes hop look right away.
func TestLoginThatFailsStartsACheck(t *testing.T) {
	for _, c := range []struct {
		name string
		stop func(l *fakeLink)
		says error
		want State
		by   time.Duration
	}{
		{"sshd stopped", func(l *fakeLink) { l.refuse.Store(true) }, ErrSSHD, StateUnresponsive, 0},
		{"gone", func(l *fakeLink) { l.silent.Store(true) }, ErrUnreachable, StateOffline, time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			inWorld(t, func(w *world) {
				m, l := w.direct("web-1")
				alice, _ := w.newPerson("alice")
				time.Sleep(time.Minute)
				c.stop(l)
				wantErr(t, w.hub.Open(context.Background(), alice, m.ID, notAccepted(t)), c.says)
				synctest.Wait()
				time.Sleep(c.by)
				w.wantState(m, c.want)
			})
		})
	}
}

// While it is shown as offline, a login or a check does not wait for the next
// attempt, and any number of them make only one.
func TestOfflineMachineIsTriedAgainAtOnce(t *testing.T) {
	inWorld(t, func(w *world) {
		ctx := context.Background()
		m, l := w.direct("web-1")
		alice, _ := w.newPerson("alice")
		l.silent.Store(true)
		time.Sleep(10 * time.Minute)
		w.wantState(m, StateOffline)

		// Get out of the way of an attempt that goes on by itself.
		quiet := func() {
			for {
				w.net.mu.Lock()
				busy := w.net.now > 0
				w.net.mu.Unlock()
				if !busy {
					return
				}
				time.Sleep(time.Second)
			}
		}
		quiet()
		start := time.Now()
		wantErr(t, w.hub.Open(ctx, alice, m.ID, notAccepted(t)), ErrOffline)
		if s := must(w.hub.Check(ctx, m.ID)); s.State != StateOffline || !s.Check.Unreachable || !s.Check.At.Equal(time.Now()) {
			t.Errorf("%+v, %+v", s, s.Check)
		}
		if n := len(w.net.to(m.Address, start)); n != 2 {
			t.Errorf("connected %d times for a login and a check", n)
		}

		quiet()
		l.silent.Store(false)
		start = time.Now()
		login := w.loginAfterCheck(alice, m)
		w.wantState(m, StateOnline)
		if login.ended() || time.Since(start) != 0 {
			t.Errorf("logged in after %s", time.Since(start))
		}

		l.silent.Store(true)
		time.Sleep(10 * time.Minute)
		quiet()
		w.wantState(m, StateOffline)
		start = time.Now()
		var all sync.WaitGroup
		for range 10 {
			all.Go(func() {
				if s := must(w.hub.Check(ctx, m.ID)); s.State != StateOffline {
					t.Errorf("%+v", s)
				}
			})
			all.Go(func() { wantErr(t, w.hub.Open(ctx, alice, m.ID, notAccepted(t)), ErrOffline) })
		}
		all.Wait()
		if dials := w.net.to(m.Address, start); len(dials) != 1 {
			t.Errorf("connected at %v for 20 requests at once", dials)
		}
		quiet()
		l.silent.Store(false)
		if s := must(w.hub.Check(ctx, m.ID)); s.State != StateOnline || !s.Check.OK {
			t.Errorf("%+v", s)
		}
	})
}

// loginAfterCheck opens a session on a machine that is shown as offline.
func (w *world) loginAfterCheck(p *PersonConn, m store.Machine) *session {
	w.Helper()
	s := &session{done: make(chan error, 1)}
	near, person := newDuplex()
	s.person = person
	go func() {
		s.done <- w.hub.Open(context.Background(), p, m.ID, func() (io.ReadWriteCloser, error) { return near, nil })
	}()
	if got := make([]byte, len(greeting)); must(io.ReadFull(person, got)) != len(got) || string(got) != greeting {
		w.Fatalf("the person was greeted with %q", got)
	}
	synctest.Wait()
	return s
}

// Whoever gives up waiting does not take the attempt away from the others.
func TestGivingUpOnACheckOfADirectMachine(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.direct("web-1")
		time.Sleep(time.Second)
		l.silent.Store(true)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		result := make(chan Status, 1)
		go func() { result <- must(w.hub.Check(context.Background(), m.ID)) }()
		_, err := w.hub.Check(ctx, m.ID)
		wantErr(t, err, context.DeadlineExceeded)
		if s := <-result; !s.Check.Unreachable {
			t.Errorf("%+v", s.Check)
		}
	})
}

func TestDirectMachineIsNotWatchedAnyMore(t *testing.T) {
	for name, stop := range map[string]func(w *world, m store.Machine){
		"revoked": func(w *world, m store.Machine) {
			must(w.store.Revoke(context.Background(), m.ID, 0, time.Now()))
			w.hub.DropMachine(m.ID, store.ReasonRevoked)
		},
		"revoked, and somebody asks to watch it": func(w *world, m store.Machine) {
			must(w.store.Revoke(context.Background(), m.ID, 0, time.Now()))
			w.hub.Watch(m.ID)
			w.hub.DropMachine(m.ID, store.ReasonRevoked)
			w.hub.Watch(m.ID)
		},
		"hop stops": func(w *world, m store.Machine) { w.hub.Stop(); w.hub.Watch(m.ID) },
	} {
		for state, silent := range map[string]bool{"online": false, "offline": true} {
			t.Run(name+" while "+state, func(t *testing.T) {
				inWorld(t, func(w *world) {
					m, l := w.direct("web-1")
					other, _ := w.direct("web-2")
					l.silent.Store(silent)
					alice, _ := w.newPerson("alice")
					time.Sleep(10*time.Minute + time.Second)
					var login *session
					if !silent {
						login = w.loginDirect(alice, m, l)
					}
					stop(w, m)
					stopped := time.Now().Add(1)
					if login != nil && !login.ended() {
						t.Error("the session goes on")
					}
					w.wantState(m, StateOffline)
					l.silent.Store(false)
					time.Sleep(time.Hour)
					if s := must(w.hub.Check(context.Background(), m.ID)); s.State != StateOffline || s.Check != nil {
						t.Errorf("%+v", s)
					}
					w.hub.Open(context.Background(), alice, m.ID, notAccepted(t))
					if dials := w.net.to(m.Address, stopped); len(dials) != 0 {
						t.Errorf("connected again: %v", dials)
					}
					if name != "hop stops" {
						w.wantState(other, StateOnline)
					}
				})
			})
		}
	}
}

// Expiring is hop's own doing, a moment after the time is up.
func TestDirectMachineExpiresDuringACheck(t *testing.T) {
	inWorld(t, func(w *world) {
		ctx := context.Background()
		m, l := w.added("web-1"), w.host(addressOf("web-1"))
		l.silent.Store(true)
		until := time.Now().Add(5 * time.Second)
		must(w.store.UpdateMachine(ctx, m.ID, store.MachineUpdate{ExpiresAt: &until}, 0, time.Now()))
		w.hub.Watch(m.ID)
		synctest.Wait()
		time.Sleep(5 * time.Second)
		must(w.store.ExpireDue(ctx, time.Now()))
		w.hub.DropMachine(m.ID, store.ReasonRevoked)
		synctest.Wait()
		if w.net.now != 0 {
			t.Error("hop is still connecting to it")
		}
		w.wantState(m, StateOffline)
		if len(w.presence(m)) != 0 {
			t.Errorf("presence: %+v", w.presence(m))
		}
	})
}

// The machine is the same one at another place, so whoever is logged in stays.
func TestMovingADirectMachine(t *testing.T) {
	for _, before := range []string{"online", "unresponsive", "offline"} {
		t.Run(before, func(t *testing.T) {
			inWorld(t, func(w *world) {
				ctx := context.Background()
				m, old := w.direct("web-1")
				alice, _ := w.newPerson("alice")
				login := w.loginDirect(alice, m, old)
				old.silent.Store(before == "offline")
				old.refuse.Store(before == "unresponsive")
				time.Sleep(10*time.Minute + time.Second)

				const to = "192.0.2.31:2222"
				moved := w.host(to)
				must(w.store.UpdateMachine(ctx, m.ID, store.MachineUpdate{Address: new(to)}, 0, time.Now()))
				w.hub.Watch(m.ID)
				start := time.Now().Add(1)
				w.wantState(m, StateOnline)
				if ended := login.ended(); ended != (before == "offline") {
					t.Errorf("the session has ended: %v", ended)
				}
				old.silent.Store(false)
				time.Sleep(time.Hour)
				w.loginDirect(alice, m, moved)
				if dials := w.net.to(m.Address, start); len(dials) != 0 {
					t.Errorf("connected to the old address: %v", dials)
				}
				if n := len(w.net.to(to, start)); n < 12 || n > 15 {
					t.Errorf("connected to the new address %d times", n)
				}
				periods := map[string]int{"online": 1, "unresponsive": 1, "offline": 2}[before]
				if p := w.presence(m); len(p) != periods {
					t.Errorf("presence: %+v", p)
				}
			})
		})
	}
}

// Somebody waits for the machine when its address changes.
func TestMovingWhileSomebodyWaits(t *testing.T) {
	inWorld(t, func(w *world) {
		ctx := context.Background()
		m := w.added("web-1") // nothing is there
		w.hub.Watch(m.ID)
		result := make(chan Status, 1)
		go func() { result <- must(w.hub.Check(ctx, m.ID)) }()
		time.Sleep(time.Second)
		const to = "192.0.2.31:22"
		w.host(to)
		must(w.store.UpdateMachine(ctx, m.ID, store.MachineUpdate{Address: new(to)}, 0, time.Now()))
		w.hub.Watch(m.ID)
		if s := <-result; s.State != StateOnline {
			t.Errorf("%+v", s)
		}
		w.wantState(m, StateOnline)
	})
}

// After a restart hop does not know anything about its machines. What it finds
// out is not news, and until then it does not pretend to know.
func TestStartingWithManyDirectMachines(t *testing.T) {
	inWorld(t, func(w *world) {
		start := time.Now()
		var there, gone []store.Machine
		for i := range 25 {
			m := w.added(fmt.Sprintf("web-%d", i))
			w.host(m.Address)
			there = append(there, m)
			gone = append(gone, w.added(fmt.Sprintf("gone-%d", i)))
		}
		for i := range there {
			w.hub.Watch(gone[i].ID)
			w.hub.Watch(there[i].ID)
		}
		synctest.Wait()
		if n := w.net.most; n != 20 {
			t.Errorf("%d checks at the same time, want 20", n)
		}
		if s := w.hub.Status(gone[0].ID); s.State != StateConnecting || !s.Since.Equal(start) || s.Check != nil {
			t.Errorf("before the first check has finished: %+v", s)
		}
		if len(w.presence(gone[0])) != 0 {
			t.Errorf("recorded as online: %+v", w.presence(gone[0]))
		}
		time.Sleep(20 * time.Second)
		for _, m := range there {
			w.wantState(m, StateOnline)
		}
		time.Sleep(time.Minute)
		for _, m := range gone {
			w.wantState(m, StateOffline)
			if len(w.presence(m)) != 0 {
				t.Errorf("recorded as online: %+v", w.presence(m))
			}
		}
		if n := w.net.most; n != 20 {
			t.Errorf("%d checks at the same time, want at most 20", n)
		}
		if got := w.events("online", "offline", "sshd_down"); got != strings.TrimSpace(strings.Repeat("online ", 25)) {
			t.Errorf("events: %s", got)
		}
	})
}

// Whoever wants to log in does not wait in line behind machines that are gone.
func TestLoginDuringTheStart(t *testing.T) {
	inWorld(t, func(w *world) {
		for i := range 60 {
			w.hub.Watch(w.added(fmt.Sprintf("gone-%d", i)).ID)
		}
		synctest.Wait()
		last := w.added("web-1")
		w.host(last.Address)
		w.hub.Watch(last.ID)
		w.wantState(last, StateConnecting)
		alice, _ := w.newPerson("alice")
		start := time.Now()
		w.loginAfterCheck(alice, last)
		if took := time.Since(start); took != 0 {
			t.Errorf("it took %s", took)
		}
		gone := must(w.store.MachineByName(context.Background(), "gone-59"))
		wantErr(t, w.hub.Open(context.Background(), alice, gone.ID, notAccepted(t)), ErrUnreachable)
	})
}

// A first attempt that fails can be hop's own network, which is not up yet.
func TestFirstCheckIsRepeatedToo(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.added("web-1"), w.host(addressOf("web-1"))
		l.silent.Store(true)
		w.hub.Watch(m.ID)
		time.Sleep(15 * time.Second)
		w.wantState(m, StateConnecting)
		if s := w.hub.Status(m.ID); s.Check == nil || !s.Check.Unreachable {
			t.Errorf("%+v", s)
		}
		l.silent.Store(false)
		time.Sleep(25 * time.Second)
		w.wantState(m, StateOnline)
	})
}

func TestDirectMachineThatStartsWithoutItsSSHD(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.added("web-1"), w.host(addressOf("web-1"))
		l.greets.Store(new("Not allowed at this time\r\n"))
		l.hangsUp.Store(true)
		w.hub.Watch(m.ID)
		w.wantState(m, StateUnresponsive)
		if s := w.hub.Status(m.ID); s.Check.Refused != "Not allowed at this time" {
			t.Errorf("%+v", s.Check)
		}
		if got := w.directEvents(); got != "online sshd_down" {
			t.Errorf("events: %s", got)
		}
	})
}

func TestDirectMachineWithAnotherHostKey(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.direct("web-1")
		l.hostKey.Store(new("SHA256:second"))
		time.Sleep(time.Hour)
		w.wantState(m, StateOnline)
		if s := w.hub.Status(m.ID); !s.Check.OK || s.Check.HostKeyOK {
			t.Errorf("%+v", s.Check)
		}
		if got := w.directEvents(); got != "online host_key_changed" {
			t.Errorf("events: %s", got)
		}
		if e := must(w.store.Events(context.Background(), store.EventFilter{}))[0]; e.Detail["address"] != m.Address || e.Detail["fingerprint"] != "SHA256:second" {
			t.Errorf("recorded %+v", e)
		}
	})
}

func TestProbe(t *testing.T) {
	inWorld(t, func(w *world) {
		keys := []string{"ssh-ed25519 AAAA"}
		for _, c := range []struct {
			name  string
			set   func(l *fakeLink)
			want  error
			after time.Duration
		}{
			{"right", func(*fakeLink) {}, nil, 0},
			{"another host key", func(l *fakeLink) { l.hostKey.Store(new("SHA256:other")) }, ErrHostKey, 0},
			{"no host key to compare", func(l *fakeLink) { l.hostKey.Store(new("")) }, ErrNoHostKey, 0},
			{"gone", func(l *fakeLink) { l.silent.Store(true) }, ErrUnreachable, 10 * time.Second},
			{"nothing listens", func(l *fakeLink) { l.refuse.Store(true) }, ErrNotListening, 0},
			{"says nothing", func(l *fakeLink) { l.greets.Store(new("")) }, ErrSSHD, 10 * time.Second},
			{"hangs up", func(l *fakeLink) { l.greets.Store(new("")); l.hangsUp.Store(true) }, ErrSSHD, 0},
		} {
			l := w.host("192.0.2.31:22")
			c.set(l)
			start := time.Now()
			if err := w.hub.Probe(context.Background(), "192.0.2.31:22", keys); !errors.Is(err, c.want) || time.Since(start) != c.after {
				t.Errorf("%s: %v after %s", c.name, err, time.Since(start))
			}
		}
		// Without any keys to compare with, no machine is the right one.
		w.host("192.0.2.31:22")
		if err := w.hub.Probe(context.Background(), "192.0.2.31:22", nil); !errors.Is(err, ErrHostKey) {
			t.Errorf("without host keys: %v", err)
		}
		if !errors.Is(ErrNotListening, ErrSSHD) {
			t.Error("a port that nothing listens on is not a silent sshd")
		}

		l := w.host("192.0.2.31:25")
		l.greets.Store(new("220 mail.example.com ESMTP\r\n"))
		var refused *RefusedError
		if err := w.hub.Probe(context.Background(), "192.0.2.31:25", keys); !errors.As(err, &refused) || refused.Line != "220 mail.example.com ESMTP" {
			t.Errorf("not SSH: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := w.hub.Probe(ctx, "192.0.2.99:22", keys); !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled: %v", err)
		}
		if got := w.events(); got != "" || len(w.hub.machines) != 0 {
			t.Errorf("probing left something behind: %q, %d machines", got, len(w.hub.machines))
		}
	})
}
