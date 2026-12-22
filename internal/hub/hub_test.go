package hub

import (
	"context"
	"errors"
	"io"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/reorx/hop/internal/store"
)

func TestMachineComesAndGoes(t *testing.T) {
	inWorld(t, func(w *world) {
		m := w.newMachine("vendor-a")
		w.wantState(m, StateOffline)

		start := time.Now()
		l := newLink("192.0.2.10")
		check(w.T, w.attach(m, l))
		w.wantState(m, StateConnecting)
		if s := w.hub.Status(m.ID); s.RemoteIP != "192.0.2.10" || !s.Since.Equal(start) || s.Check != nil {
			t.Fatalf("just connected: %+v", s)
		}
		time.Sleep(2 * time.Second)
		w.wantState(m, StateOnline)
		if s := w.hub.Status(m.ID); !s.Since.Equal(start) || !s.Check.OK || !s.Check.HostKeyOK || !s.Check.At.Equal(start.Add(2*time.Second)) {
			t.Fatalf("after the first check: %+v, %+v", s, s.Check)
		}

		time.Sleep(time.Hour)
		l.Close()
		w.wantState(m, StateOffline)
		if s := w.hub.Status(m.ID); !s.Since.IsZero() {
			t.Fatalf("offline: %+v", s)
		}
		p := w.presence(m)
		if len(p) != 1 || p[0].Reason != store.ReasonClosed || p[0].OfflineAt.Sub(p[0].OnlineAt) != time.Hour+2*time.Second {
			t.Fatalf("presence: %+v", p)
		}
		if got := w.events(); got != "online offline" {
			t.Fatalf("events: %s", got)
		}
	})
}

func TestSecondConnectionIsRefusedWhileTheFirstAnswers(t *testing.T) {
	inWorld(t, func(w *world) {
		m, first := w.online("vendor-a", "192.0.2.10")
		alice, _ := w.newPerson("alice")
		s := w.login(alice, m, first)

		// systemd on the other side tries again every 10 seconds.
		for elapsed := time.Duration(0); elapsed < 2*time.Hour; elapsed += 10 * time.Second {
			second := newLink("203.0.113.5")
			before := time.Now()
			wantErr(t, w.attach(m, second), ErrAlreadyConnected)
			if waited := time.Since(before); waited != 0 {
				t.Fatalf("it took %s although the first connection answers at once", waited)
			}
			time.Sleep(10 * time.Second)
		}
		if first.isClosed() || s.ended() {
			t.Fatal("the first connection was disturbed")
		}
		if got := w.events("key_reused"); got != "key_reused key_reused" {
			t.Fatalf("in two hours: %s", got)
		}
		e := must(w.store.Events(context.Background(), store.EventFilter{}))[0]
		if e.Machine != "vendor-a" || e.Detail["ip"] != "203.0.113.5" {
			t.Fatalf("recorded %+v", e)
		}
	})
}

func TestDeadConnectionIsReplacedAfterFiveSeconds(t *testing.T) {
	inWorld(t, func(w *world) {
		m, first := w.online("vendor-a", "192.0.2.10")
		alice, _ := w.newPerson("alice")
		s := w.login(alice, m, first)
		time.Sleep(time.Second)
		first.silent.Store(true)

		second := newLink("192.0.2.11")
		before := time.Now()
		check(t, w.attach(m, second))
		if waited := time.Since(before); waited != 5*time.Second {
			t.Fatalf("replaced after %s", waited)
		}
		synctest.Wait()
		if !first.isClosed() || !s.ended() {
			t.Fatal("the dead connection or its session is still there")
		}
		w.wantState(m, StateConnecting)
		p := w.presence(m)
		if len(p) != 2 || p[0].Reason != store.ReasonReplaced || p[1].OfflineAt != nil {
			t.Fatalf("presence: %+v", p)
		}
		if got := w.sessions(m)[0].Reason; got != store.ReasonMachineOffline {
			t.Fatalf("the session ended because of %q", got)
		}
		if got := w.events(); got != "online login logout offline online" {
			t.Fatalf("events: %s", got)
		}
		w.login(alice, m, second)
	})
}

func TestTwoNewConnectionsAtOnce(t *testing.T) {
	for name, silentOld := range map[string]bool{"nothing before": false, "dead connection before": true} {
		t.Run(name, func(t *testing.T) {
			inWorld(t, func(w *world) {
				m := w.newMachine("vendor-a")
				if silentOld {
					old := newLink("192.0.2.1")
					check(t, w.attach(m, old))
					old.silent.Store(true)
				}
				results := make(chan error, 2)
				for range 2 {
					go func() { results <- w.attach(m, newLink("192.0.2.10")) }()
				}
				a, b := <-results, <-results
				if (a == nil) == (b == nil) || !errors.Is(errors.Join(a, b), ErrAlreadyConnected) {
					t.Fatalf("the two got %v and %v", a, b)
				}
				w.wantState(m, StateConnecting)
			})
		})
	}
}

func TestWaitingConnectionThatGivesUpChangesNothing(t *testing.T) {
	inWorld(t, func(w *world) {
		m, first := w.online("vendor-a", "192.0.2.10")
		first.silent.Store(true)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, err := w.hub.Attach(ctx, m.ID, newLink("192.0.2.11"))
		wantErr(t, err, context.DeadlineExceeded)
		if first.isClosed() {
			t.Fatal("the first connection was closed after one second of silence")
		}
		first.silent.Store(false)
		time.Sleep(time.Minute)
		w.wantState(m, StateOnline)
	})
}

func TestSilentMachineIsOfflineWithinThirtySeconds(t *testing.T) {
	r := rand.New(rand.NewPCG(20261222, 1))
	for range 20 {
		offset := time.Duration(r.Int64N(int64(time.Minute)))
		inWorld(t, func(w *world) {
			m, l := w.online("vendor-a", "192.0.2.10")
			alice, _ := w.newPerson("alice")
			s := w.login(alice, m, l)
			time.Sleep(offset)
			l.silent.Store(true)
			start := time.Now()
			<-l.closed
			if took := time.Since(start); took < 15*time.Second || took > 30*time.Second {
				t.Fatalf("silent from %s: offline after %s", offset, took)
			}
			w.wantState(m, StateOffline)
			if p := w.presence(m)[0]; p.Reason != store.ReasonTimeout || !p.OfflineAt.Equal(l.closeAt.Truncate(time.Millisecond)) {
				t.Fatalf("presence: %+v", p)
			}
			if !s.ended() || w.sessions(m)[0].Reason != store.ReasonMachineOffline {
				t.Fatalf("session: %+v", w.sessions(m)[0])
			}
			if got := w.events("sshd_down"); got != "" {
				t.Fatal("a lost connection was recorded as a silent sshd")
			}
		})
	}
}

func TestSilentPersonIsDisconnectedWithinThirtySeconds(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.online("vendor-a", "192.0.2.10")
		alice, laptop := w.newPerson("alice")
		s := w.login(alice, m, l)
		time.Sleep(7 * time.Second)
		laptop.silent.Store(true)
		start := time.Now()
		<-laptop.closed
		if took := time.Since(start); took > 30*time.Second {
			t.Fatalf("disconnected after %s", took)
		}
		if !s.ended() || w.sessions(m)[0].Reason != store.ReasonClosed {
			t.Fatalf("session: %+v", w.sessions(m)[0])
		}
		w.wantState(m, StateOnline)
	})
}

func TestChecksEveryTenMinutes(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.online("vendor-a", "192.0.2.10")
		time.Sleep(2*time.Second + time.Hour)
		synctest.Wait()
		if n := l.checks.Load(); n != 7 {
			t.Fatalf("%d checks in the first hour, want one after 2 seconds and 6 more", n)
		}

		time.Sleep(time.Minute)
		l.refuse.Store(true)
		down := time.Now()
		w.wantState(m, StateOnline)
		time.Sleep(9 * time.Minute)
		w.wantState(m, StateUnresponsive)
		if s := w.hub.Status(m.ID); !s.Since.Equal(down.Add(9*time.Minute)) || s.Check.OK {
			t.Fatalf("status: %+v, %+v", s, s.Check)
		}
		// From now on every minute, so that it is not reported as silent long
		// after it has come back.
		before := l.checks.Load()
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if n := l.checks.Load() - before; n != 10 {
			t.Fatalf("%d checks in ten minutes of silence", n)
		}
		l.refuse.Store(false)
		time.Sleep(time.Minute)
		w.wantState(m, StateOnline)
		before = l.checks.Load()
		time.Sleep(time.Hour)
		synctest.Wait()
		if n := l.checks.Load() - before; n != 6 {
			t.Fatalf("%d checks in the hour after it came back", n)
		}
		if got := w.events(); got != "online sshd_down sshd_up" {
			t.Fatalf("events: %s", got)
		}
	})
}

func TestCheckNow(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.online("vendor-a", "192.0.2.10")
		time.Sleep(time.Minute)
		l.refuse.Store(true)
		if s := must(w.hub.Check(context.Background(), m.ID)); s.State != StateUnresponsive || !s.Check.At.Equal(time.Now()) {
			t.Fatalf("%+v", s)
		}
		l.refuse.Store(false)
		if s := must(w.hub.Check(context.Background(), m.ID)); s.State != StateOnline {
			t.Fatalf("%+v", s)
		}
		never := w.newMachine("vendor-b")
		if s := must(w.hub.Check(context.Background(), never.ID)); s.State != StateOffline {
			t.Fatalf("%+v", s)
		}
	})
}

// Every connection starts a new period in the timeline of a machine, so each
// one that starts with a silent sshd has to say so.
func TestSilentSSHDIsRecordedAgainAfterReconnecting(t *testing.T) {
	inWorld(t, func(w *world) {
		m := w.newMachine("vendor-a")
		for _, refuse := range []bool{true, true, false} {
			l := newLink("192.0.2.10")
			l.refuse.Store(refuse)
			check(t, w.attach(m, l))
			time.Sleep(time.Hour)
			l.Close()
			synctest.Wait()
		}
		if got := w.events(); got != "online sshd_down offline online sshd_down offline online offline" {
			t.Fatalf("events: %s", got)
		}
	})
}

func TestCheckOnADeadConnectionFindsTheMachineOffline(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.online("vendor-a", "192.0.2.10")
		time.Sleep(time.Minute)
		l.silent.Store(true)
		if s := must(w.hub.Check(context.Background(), m.ID)); s.State != StateOffline {
			t.Fatalf("%+v", s)
		}
		if got := w.events(); got != "online offline" {
			t.Fatalf("events: %s", got)
		}
	})
}

func TestCancelledCheckIsNotAResult(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.online("vendor-a", "192.0.2.10")
		time.Sleep(3 * time.Second)
		l.silent.Store(true)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, err := w.hub.Check(ctx, m.ID)
		wantErr(t, err, context.DeadlineExceeded)
		l.silent.Store(false)
		w.wantState(m, StateOnline)
		if got := w.events(); got != "online" {
			t.Fatalf("events: %s", got)
		}
	})
}

func TestChangedHostKey(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.online("vendor-a", "192.0.2.10")
		time.Sleep(time.Minute)
		l.hostKey.Store(new("SHA256:second"))
		time.Sleep(time.Hour)
		w.wantState(m, StateOnline)
		if c := w.hub.Status(m.ID).Check; !c.OK || c.HostKeyOK {
			t.Fatalf("%+v", c)
		}
		if got := w.events("host_key_changed"); got != "host_key_changed" {
			t.Fatalf("one key for an hour: %s", got)
		}
		l.hostKey.Store(new("SHA256:third"))
		time.Sleep(time.Hour)
		if got := w.events("host_key_changed"); got != "host_key_changed host_key_changed" {
			t.Fatalf("after another key: %s", got)
		}
		if e := must(w.store.Events(context.Background(), store.EventFilter{}))[0]; e.Detail["fingerprint"] != "SHA256:third" {
			t.Fatalf("recorded %+v", e)
		}
		l.hostKey.Store(nil)
		time.Sleep(time.Hour)
		l.Close()
		synctest.Wait()

		again := newLink("192.0.2.10")
		again.hostKey.Store(new("SHA256:third"))
		check(t, w.attach(m, again))
		time.Sleep(time.Hour)
		if got := w.events("host_key_changed"); got != "host_key_changed host_key_changed host_key_changed" {
			t.Fatalf("after reconnecting: %s", got)
		}
	})
}

func TestAttachChecksAgain(t *testing.T) {
	inWorld(t, func(w *world) {
		ctx := context.Background()
		revoked, expired := w.newMachine("revoked"), w.newMachine("expired")
		must(w.store.Revoke(ctx, revoked.ID, 0, time.Now()))
		until := time.Now().Add(time.Hour)
		must(w.store.UpdateMachine(ctx, expired.ID, store.MachineUpdate{ExpiresAt: &until}, 0, time.Now()))
		time.Sleep(time.Hour)
		for _, m := range []store.Machine{revoked, expired} {
			wantErr(t, w.attach(m, newLink("192.0.2.10")), ErrNotAllowed)
			w.wantState(m, StateOffline)
		}

		key := w.newKey()
		alice := made(w.store.AddPerson(ctx, "alice", key, "", anAdmin, 0, time.Now()))
		must(w.store.RemovePerson(ctx, alice.ID, 0, time.Now()))
		_, err := w.hub.AttachPerson(ctx, alice.ID, alice.Keys[0].Fingerprint, newLink(""))
		wantErr(t, err, ErrNotAllowed)
		made(w.store.AddPerson(ctx, "bob", key, "", anAdmin, 0, time.Now())) // the key is somebody else's now
		_, err = w.hub.AttachPerson(ctx, alice.ID, alice.Keys[0].Fingerprint, newLink(""))
		wantErr(t, err, ErrNotAllowed)
	})
}

func TestKeysInUse(t *testing.T) {
	inWorld(t, func(w *world) {
		wants := func(when string, want ...string) {
			t.Helper()
			got := slices.Sorted(maps.Keys(w.hub.KeysInUse()))
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("%s: %v, want %v", when, got, want)
			}
		}
		wants("nobody is connected")
		alice := made(w.store.AddPerson(context.Background(), "alice", w.newKey(), "", anAdmin, 0, time.Now()))
		bob := made(w.store.AddPerson(context.Background(), "bob", w.newKey(), "", anAdmin, 0, time.Now()))
		_, first := w.connect(alice)
		_, second := w.connect(alice)
		w.connect(bob)
		wants("alice twice, bob once", alice.Keys[0].Fingerprint, bob.Keys[0].Fingerprint)
		first.Close()
		synctest.Wait()
		wants("alice once", alice.Keys[0].Fingerprint, bob.Keys[0].Fingerprint)
		second.Close()
		synctest.Wait()
		wants("only bob", bob.Keys[0].Fingerprint)
	})
}

// The machine is revoked while its new connection waits for the old one.
func TestRevokedWhileWaiting(t *testing.T) {
	inWorld(t, func(w *world) {
		m, first := w.online("vendor-a", "192.0.2.10")
		first.silent.Store(true)
		second := newLink("192.0.2.11")
		result := make(chan error)
		go func() { result <- w.attach(m, second) }()
		time.Sleep(3 * time.Second)
		must(w.store.Revoke(context.Background(), m.ID, 0, time.Now()))
		w.hub.DropMachine(m.ID, store.ReasonRevoked)
		wantErr(t, <-result, ErrNotAllowed)
		w.wantState(m, StateOffline)
		if !first.isClosed() || !second.isClosed() {
			t.Fatal("a connection of the revoked machine is still open")
		}
		if p := w.presence(m); len(p) != 1 || p[0].Reason != store.ReasonRevoked {
			t.Fatalf("presence: %+v", p)
		}
	})
}

func TestSession(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.online("vendor-a", "192.0.2.10")
		alice, _ := w.newPerson("alice")
		start := time.Now()
		s := w.login(alice, m, l)
		time.Sleep(time.Minute)
		if logins := w.hub.Status(m.ID).Logins; len(logins) != 1 || logins[0] != (Login{PersonID: alice.ID, Person: "alice", StartedAt: start}) {
			t.Fatalf("logins: %+v", logins)
		}

		// The person sends 5 bytes and nothing more; the machine then answers.
		go func() { io.WriteString(s.person, "hello"); s.person.CloseWrite() }()
		if got := must(io.ReadAll(s.sshd)); string(got) != "hello" {
			t.Fatalf("the sshd got %q", got)
		}
		if s.ended() {
			t.Fatal("the session ended when only one direction was finished")
		}
		answer := make([]byte, 100_000)
		go func() { s.sshd.Write(answer); s.sshd.CloseWrite() }()
		if got := must(io.ReadAll(s.person)); len(got) != len(answer) {
			t.Fatalf("the person got %d bytes", len(got))
		}
		check(t, <-s.done)

		if logins := w.hub.Status(m.ID).Logins; len(logins) != 0 {
			t.Fatalf("logins: %+v", logins)
		}
		got := w.sessions(m)
		if len(got) != 1 || got[0].BytesUp != 5 || got[0].BytesDown != int64(len(greeting)+100_000) || got[0].Reason != store.ReasonClosed || got[0].EndedAt.Sub(got[0].StartedAt) != time.Minute {
			t.Fatalf("sessions: %+v", got)
		}
		if got := w.events("login", "logout"); got != "login logout" {
			t.Fatalf("events: %s", got)
		}
	})
}

func notAccepted(t *testing.T) func() (io.ReadWriteCloser, error) {
	return func() (io.ReadWriteCloser, error) {
		t.Error("the person's channel was accepted, so the reason cannot be shown")
		return nil, io.EOF
	}
}

func TestOpenFails(t *testing.T) {
	inWorld(t, func(w *world) {
		ctx := context.Background()
		m, l := w.online("vendor-a", "192.0.2.10")
		alice, _ := w.newPerson("alice")
		time.Sleep(time.Minute)

		wantErr(t, w.hub.Open(ctx, alice, w.newMachine("vendor-b").ID, notAccepted(t)), ErrOffline)

		// Finding out that the sshd is gone updates the status right away.
		l.refuse.Store(true)
		wantErr(t, w.hub.Open(ctx, alice, m.ID, notAccepted(t)), ErrSSHD)
		w.wantState(m, StateUnresponsive)
		// And so does a login that works again.
		l.refuse.Store(false)
		s := w.login(alice, m, l)
		w.wantState(m, StateOnline)
		s.person.Close()

		l.silent.Store(true)
		start := time.Now()
		wantErr(t, w.hub.Open(ctx, alice, m.ID, notAccepted(t)), ErrNoAnswer)
		if waited := time.Since(start); waited != 10*time.Second {
			t.Fatalf("gave up after %s", waited)
		}
	})
}

// The sshd may take the connection and then say why it does not want it, or
// nothing at all. The person has to see that instead of a reset connection.
func TestSSHDThatDoesNotGreet(t *testing.T) {
	long := strings.Repeat("x", 5000)
	for _, c := range []struct {
		name, greets string
		hangsUp      bool
		refused      string
		after        time.Duration
	}{
		{"penalty", "Not allowed at this time\r\n", true, "Not allowed at this time", 0},
		{"without a line end", "Exceeded MaxStartups", true, "Exceeded MaxStartups", 0},
		{"several lines", "\r\nsorry\r\ncome back later\r\n", true, "sorry", 0},
		{"nothing", "", true, "", 0},
		{"only line ends", "\r\n\n", true, "", 0},
		{"nothing and stays", "", false, "", 10 * time.Second},
		{"a line and stays", "wait", false, "wait", 10 * time.Second},
		{"unprintable", "\x1b[31mn\u00f6 \tway\x00", true, "[31mn way", 0},
		{"endless", long, false, strings.Repeat("x", 100), 0},
		{"an SSH- that starts no line", "not SSH-2.0\r\n", true, "not SSH-2.0", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			inWorld(t, func(w *world) {
				m, l := w.online("vendor-a", "192.0.2.10")
				alice, _ := w.newPerson("alice")
				time.Sleep(time.Minute)
				l.greets.Store(&c.greets)
				l.hangsUp.Store(c.hangsUp)

				start := time.Now()
				err := w.hub.Open(context.Background(), alice, m.ID, notAccepted(t))
				var refused *RefusedError
				if errors.As(err, &refused) != (c.refused != "") || refused != nil && refused.Line != c.refused || refused == nil && !errors.Is(err, ErrSSHD) {
					t.Fatalf("got error %v, want the line %q", err, c.refused)
				}
				if waited := time.Since(start); waited != c.after {
					t.Fatalf("it took %s", waited)
				}

				time.Sleep(10 * time.Second)
				w.wantState(m, StateUnresponsive)
				if s := w.hub.Status(m.ID); s.Check.OK || s.Check.Refused != c.refused {
					t.Fatalf("check: %+v", s.Check)
				}
				e := must(w.store.Events(context.Background(), store.EventFilter{}))[0]
				if line, _ := e.Detail["refused"].(string); e.Kind != store.EventSSHDDown || line != c.refused {
					t.Fatalf("recorded %+v", e)
				}
			})
		})
	}
}

// A server may say something before its version. All of it belongs to the person.
func TestLinesBeforeTheVersionArePassedOn(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.online("vendor-a", "192.0.2.10")
		alice, _ := w.newPerson("alice")
		const says = "welcome\r\nSSH-2.0-other\r\nand more"
		l.greets.Store(new(says))
		near, person := newDuplex()
		go w.hub.Open(context.Background(), alice, m.ID, func() (io.ReadWriteCloser, error) { return near, nil })
		got := make([]byte, len(says))
		if _, err := io.ReadFull(person, got); err != nil || string(got) != says {
			t.Fatalf("the person got %q, %v", got, err)
		}
		person.Close()
		(<-l.sshd).Close()
		synctest.Wait()
		if s := w.sessions(m)[0]; s.BytesDown != int64(len(says)) {
			t.Fatalf("counted %d bytes", s.BytesDown)
		}
	})
}

func TestPersonLeavesBeforeTheSessionStarts(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.online("vendor-a", "192.0.2.10")
		alice, _ := w.newPerson("alice")
		gone := errors.New("gone")
		wantErr(t, w.hub.Open(context.Background(), alice, m.ID, func() (io.ReadWriteCloser, error) { return nil, gone }), gone)
		if _, err := (<-l.sshd).Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("the machine's side is still open: %v", err)
		}
		if s := w.sessions(m); len(s) != 1 || s[0].EndedAt == nil {
			t.Fatalf("sessions: %+v", s)
		}
	})
}

func TestDropMachine(t *testing.T) {
	inWorld(t, func(w *world) {
		a, la := w.online("vendor-a", "192.0.2.10")
		b, lb := w.online("vendor-b", "192.0.2.11")
		alice, laptop := w.newPerson("alice")
		sa, sb := w.login(alice, a, la), w.login(alice, b, lb)

		start := time.Now()
		w.hub.DropMachine(a.ID, store.ReasonRevoked)
		w.hub.DropMachine(a.ID, store.ReasonRevoked)
		w.hub.DropMachine(999, store.ReasonRevoked)
		if !sa.ended() || !la.isClosed() || time.Since(start) != 0 {
			t.Fatal("vendor-a is not disconnected at once")
		}
		if _, err := sa.person.Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("the person's side is still open: %v", err)
		}
		if sb.ended() || lb.isClosed() || laptop.isClosed() {
			t.Fatal("something else was disconnected")
		}
		if p, s := w.presence(a)[0], w.sessions(a)[0]; p.Reason != store.ReasonRevoked || s.Reason != store.ReasonRevoked {
			t.Fatalf("presence %+v, session %+v", p, s)
		}
	})
}

func TestDropSessions(t *testing.T) {
	inWorld(t, func(w *world) {
		a, la := w.online("vendor-a", "192.0.2.10")
		b, lb := w.online("vendor-b", "192.0.2.11")
		alice, _ := w.newPerson("alice")
		s1, s2, sb := w.login(alice, a, la), w.login(alice, a, la), w.login(alice, b, lb)
		if n := w.hub.DropSessions(a.ID); n != 2 {
			t.Fatalf("dropped %d sessions", n)
		}
		if !s1.ended() || !s2.ended() || sb.ended() || la.isClosed() {
			t.Fatal("the wrong things were disconnected")
		}
		if n := w.hub.DropSessions(a.ID); n != 0 {
			t.Fatalf("dropped %d sessions the second time", n)
		}
		for _, s := range w.sessions(a) {
			if s.Reason != store.ReasonKicked {
				t.Fatalf("session: %+v", s)
			}
		}
		w.login(alice, a, la)
	})
}

func TestDropPerson(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.online("vendor-a", "192.0.2.10")
		alice, laptop := w.newPerson("alice")
		same := must(w.store.PersonByName(context.Background(), "alice"))
		alice2, desktop := w.connect(same)
		bob, bobs := w.newPerson("bob")
		s1, s2, sb := w.login(alice, m, l), w.login(alice2, m, l), w.login(bob, m, l)

		w.hub.DropPerson(same.ID)
		if !s1.ended() || !s2.ended() || !laptop.isClosed() || !desktop.isClosed() {
			t.Fatal("alice is still connected")
		}
		if sb.ended() || bobs.isClosed() || l.isClosed() {
			t.Fatal("something else was disconnected")
		}
		if s := w.sessions(m)[0]; s.Reason != store.ReasonPersonRemoved {
			t.Fatalf("session: %+v", s)
		}
		wantErr(t, w.hub.Open(context.Background(), alice, m.ID, notAccepted(t)), ErrNotAllowed)
	})
}

// blockedChannel is a channel to somebody who has stopped reading: closing it
// has to send a message, and that waits.
type blockedChannel struct {
	duplex
	release chan struct{}
}

func (b blockedChannel) Close() error { <-b.release; return b.duplex.Close() }

func TestDroppingDoesNotWaitForAStuckPerson(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.online("vendor-a", "192.0.2.10")
		alice, _ := w.newPerson("alice")
		near, _ := newDuplex()
		stuck := blockedChannel{near, make(chan struct{})}
		go w.hub.Open(context.Background(), alice, m.ID, func() (io.ReadWriteCloser, error) { return stuck, nil })
		sshd := <-l.sshd
		synctest.Wait()
		start := time.Now()
		if n := w.hub.DropSessions(m.ID); n != 1 {
			t.Fatalf("dropped %d", n)
		}
		if _, err := sshd.Read(make([]byte, 1)); err != io.EOF || time.Since(start) != 0 {
			t.Fatalf("the machine's side: %v after %s", err, time.Since(start))
		}
		close(stuck.release)
	})
}

func TestStopRecordsTheEndOfEverything(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.online("vendor-a", "192.0.2.10")
		alice, laptop := w.newPerson("alice")
		s := w.login(alice, m, l)
		time.Sleep(time.Minute)
		w.hub.Stop()
		// Recorded by the time Stop returns, not some time later.
		p, r := w.presence(m)[0], w.sessions(m)[0]
		if p.Reason != store.ReasonServerStop || r.Reason != store.ReasonServerStop || !p.OfflineAt.Equal(time.Now()) || !r.EndedAt.Equal(time.Now()) {
			t.Fatalf("presence %+v, session %+v", p, r)
		}
		if !s.ended() || !l.isClosed() || !laptop.isClosed() {
			t.Fatal("something is still connected")
		}
		wantErr(t, w.attach(m, newLink("192.0.2.10")), ErrStopped)
	})
}
