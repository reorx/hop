package sshd

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	mathrand "math/rand/v2"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/cli"
	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/store"
)

func TestWhoGetsIn(t *testing.T) {
	inWorld(t, func(w *world) {
		ctx, now := context.Background(), time.Now()
		add := func(name string) ssh.Signer {
			key := newSigner()
			made(w.store.AddPerson(ctx, name, key.PublicKey(), "", anAdmin, 0, now))
			return key
		}
		alice, removed := add("alice"), add("removed")
		must(w.store.RemovePerson(ctx, must(w.store.PersonByName(ctx, "removed")).ID, 0, now))

		_, active := w.newMachine("active")
		m, revoked := w.newMachine("revoked")
		must(w.store.Revoke(ctx, m.ID, 0, now))
		m, expired := w.newMachine("expired")
		must(w.store.UpdateMachine(ctx, m.ID, store.MachineUpdate{ExpiresAt: &now}, 0, now))
		pending := newSigner()
		made(w.store.Invite(ctx, store.Invitation{Name: "pending", LoginUser: "root", CodeHash: "p", CodeExpiresAt: now.Add(time.Hour)}, 0, now))
		must(w.store.Enroll(ctx, store.Enrollment{CodeHash: "p", Key: pending.PublicKey()}, now))

		cert := &ssh.Certificate{Key: alice.PublicKey(), CertType: ssh.UserCert, ValidPrincipals: []string{"whoever"}, ValidBefore: ssh.CertTimeInfinity}
		check(t, cert.SignCert(rand.Reader, alice))
		certificate := must(ssh.NewCertSigner(cert, alice))

		for _, c := range []struct {
			name, user string
			key        ssh.Signer
			want       bool
		}{
			{"person", "whoever", alice, true},
			{"person as root", "root", alice, true},
			{"removed person", "whoever", removed, false},
			{"stranger", "whoever", newSigner(), false},
			{"person with a certificate", "whoever", certificate, false},
			{"person as machine", "machine", alice, false},
			{"active machine", "machine", active, true},
			{"machine as person", "whoever", active, false},
			{"machine as root", "root", active, false},
			{"revoked machine", "machine", revoked, false},
			{"expired machine", "machine", expired, false},
			{"machine waiting for confirmation", "machine", pending, false},
			{"stranger as machine", "machine", newSigner(), false},
			{"stranger enrolling", "enroll", newSigner(), true},
			{"person enrolling", "enroll", alice, true}, // but see TestKeyOfAPersonCannotEnroll
			{"enrolling with a certificate", "enroll", certificate, false},
		} {
			client, _, err := w.dial("192.0.2.1", c.user, c.key)
			if (err == nil) != c.want {
				t.Errorf("%s: %v", c.name, err)
			}
			if err == nil {
				client.Close()
			}
		}
	})
}

// ssh offers all the keys it has, one after the other.
func TestManyKeysAreTried(t *testing.T) {
	inWorld(t, func(w *world) {
		key := newSigner()
		made(w.store.AddPerson(context.Background(), "alice", key.PublicKey(), "", anAdmin, 0, time.Now()))
		var keys []ssh.Signer
		for range 9 {
			keys = append(keys, newSigner())
		}
		_, _, err := w.dial("192.0.2.1", "whoever", append(keys, key)...)
		check(t, err)
	})
}

// cannotSign offers a public key without having the private one.
type cannotSign struct{ key ssh.PublicKey }

func (c cannotSign) PublicKey() ssh.PublicKey { return c.key }
func (c cannotSign) Sign(io.Reader, []byte) (*ssh.Signature, error) {
	return nil, errors.New("no private key")
}

func TestOfferingAKeyIsNotUsingIt(t *testing.T) {
	inWorld(t, func(w *world) {
		ctx, key := context.Background(), newSigner()
		made(w.store.AddPerson(ctx, "alice", key.PublicKey(), "", anAdmin, 0, time.Now()))
		lastUsed := func() *time.Time { return must(w.store.PersonByName(ctx, "alice")).Keys[0].LastUsedAt }

		if _, _, err := w.dial("192.0.2.1", "whoever", cannotSign{key.PublicKey()}); err == nil {
			t.Fatal("got in without the private key")
		}
		if at := lastUsed(); at != nil {
			t.Fatalf("offering the key counted as using it at %v", at)
		}
		time.Sleep(time.Hour)
		client, _, err := w.dial("192.0.2.1", "whoever", key)
		check(t, err)
		defer client.Close()
		synctest.Wait()
		if at := lastUsed(); at == nil || !at.Equal(time.Now()) {
			t.Fatalf("last used at %v", at)
		}
	})
}

func TestWhatAMachineCannotDo(t *testing.T) {
	inWorld(t, func(w *world) {
		w.command = func(context.Context, cli.Request) int { t.Error("a machine ran a command"); return 0 }
		other := w.online("vendor-b")
		_, key := w.newMachine("vendor-a")
		client, _, err := w.dial("192.0.2.10", "machine", key)
		check(t, err)

		for _, port := range []uint32{0, 21, 80, 2222, 8787} {
			if requestForward(client, "localhost", port) {
				t.Errorf("port %d was opened", port)
			}
		}
		if _, err := client.NewSession(); err == nil {
			t.Error("a machine opened a session")
		}
		if _, err := open(client, "vendor-b", 22); err == nil {
			t.Error("a machine reached another machine")
		}
		// All that changes nothing for the one thing it may do.
		if !requestForward(client, "localhost", 22) {
			t.Error("port 22 was refused")
		}
		if requestForward(client, "localhost", 22) {
			t.Error("port 22 was opened twice")
		}
		if s := w.hub.Status(other.ID); s.State == hub.StateOffline {
			t.Error("the other machine was disturbed")
		}
	})
}

func TestConnectionWithoutAForwardIsClosed(t *testing.T) {
	inWorld(t, func(w *world) {
		m, key := w.newMachine("vendor-a")
		client, _, err := w.dial("192.0.2.10", "machine", key)
		check(t, err)
		start := time.Now()
		client.Wait()
		if took := time.Since(start); took != 20*time.Second {
			t.Fatalf("closed after %s", took)
		}
		if s := w.hub.Status(m.ID); s.State != hub.StateOffline || len(must(w.store.Presence(context.Background(), m.ID))) != 0 {
			t.Fatal("it counted as online")
		}
	})
}

func TestSecondMachineConnectionIsTurnedAway(t *testing.T) {
	inWorld(t, func(w *world) {
		m := w.online("vendor-a")
		first := m.client
		if err := w.redial(m); err == nil {
			t.Fatal("the second connection was accepted")
		}
		m.client = first
		time.Sleep(time.Minute)
		if s := w.hub.Status(m.ID); s.State == hub.StateOffline {
			t.Fatal("the first connection is gone")
		}
	})
}

func TestMachineGoesOfflineWhenItsConnectionCloses(t *testing.T) {
	inWorld(t, func(w *world) {
		m := w.online("vendor-a")
		time.Sleep(time.Minute)
		m.client.Close()
		synctest.Wait()
		if s := w.hub.Status(m.ID); s.State != hub.StateOffline {
			t.Fatalf("%+v", s)
		}
		if p := must(w.store.Presence(context.Background(), m.ID))[0]; p.Reason != store.ReasonClosed || p.RemoteIP != "192.0.2.10" {
			t.Fatalf("%+v", p)
		}
		check(t, w.redial(m))
	})
}

// ssh asks for another address with -R 0.0.0.0:22:… or with GatewayPorts.
func TestAddressOfTheForwardIsRepeatedExactly(t *testing.T) {
	inWorld(t, func(w *world) {
		client, _ := w.newPerson("alice")
		for i, address := range []string{"", "0.0.0.0", "::", "127.0.0.1"} {
			m, key := w.newMachine(fmt.Sprintf("vendor-%d", i))
			check(t, w.redial(&dialedMachine{Machine: m, key: key, listen: address, sshd: echo}))
			ch, err := open(client, m.Name, 22)
			if err != nil {
				t.Errorf("%q: %v", address, err)
				continue
			}
			ch.Close()
		}
	})
}

func TestReachingAMachine(t *testing.T) {
	inWorld(t, func(w *world) {
		m := w.online("vendor-a")
		client, _ := w.newPerson("alice")
		for _, host := range []string{"vendor-a", "vendor-a.hop", "Vendor-A.HOP"} {
			ch, err := open(client, host, 22)
			check(t, err)
			io.WriteString(ch, "hello")
			ch.CloseWrite()
			if got := must(io.ReadAll(ch)); string(got) != greeting+"hello" {
				t.Fatalf("%s: got %q", host, got)
			}
			ch.Close()
		}
		synctest.Wait()
		sessions := must(w.store.Sessions(context.Background(), m.ID))
		if len(sessions) != 3 || sessions[0].BytesUp != 5 || sessions[0].BytesDown != int64(len(greeting)+5) || sessions[0].Reason != store.ReasonClosed {
			t.Fatalf("sessions: %+v", sessions)
		}
	})
}

func TestReasonsForNotReachingAMachine(t *testing.T) {
	inWorld(t, func(w *world) {
		ctx, now := context.Background(), time.Now()
		client, _ := w.newPerson("alice")

		made(w.store.Invite(ctx, store.Invitation{Name: "invited", LoginUser: "root", CodeHash: "i", CodeExpiresAt: now.Add(time.Hour)}, 0, now))
		made(w.store.Invite(ctx, store.Invitation{Name: "pending", LoginUser: "root", CodeHash: "p", CodeExpiresAt: now.Add(time.Hour)}, 0, now))
		must(w.store.Enroll(ctx, store.Enrollment{CodeHash: "p", Key: newSigner().PublicKey()}, now))
		revoked, _ := w.newMachine("revoked")
		must(w.store.Revoke(ctx, revoked.ID, 0, now))
		expired, _ := w.newMachine("expired")
		must(w.store.UpdateMachine(ctx, expired.ID, store.MachineUpdate{ExpiresAt: &now}, 0, now))
		w.newMachine("never")
		confirmed := now.Local().Format("2006-01-02 15:04")
		gone := w.online("gone")
		time.Sleep(90 * time.Minute)
		gone.client.Close()
		goneAt := time.Now().Local().Format("2006-01-02 15:04")
		silent := w.online("silent")
		silent.setSSHD(nil)
		busy := w.online("busy")
		busy.setSSHD(func(c net.Conn) { io.WriteString(c, "Not allowed at this time\r\n"); c.Close() })
		time.Sleep(time.Hour)
		w.online("working")

		for _, c := range []struct {
			host string
			port uint32
			want string
		}{
			{"vendor-x.hop", 22, "vendor-x is not a known machine"},
			{"192.0.2.99", 22, "192.0.2.99 is not a known machine"},
			{"张三", 22, "that is not a known machine"},
			{"", 22, "that is not a known machine"},
			{"invited", 22, "invited has not been enrolled yet"},
			{"pending", 22, "pending is waiting for confirmation"},
			{"revoked", 22, "revoked has been revoked"},
			{"expired", 22, "expired has been revoked"},
			{"never", 22, "never is offline since " + confirmed},
			{"gone", 22, "gone is offline since " + goneAt},
			{"silent", 22, "silent is connected but its sshd is not responding"},
			{"busy", 22, "busy's sshd refused the connection: Not allowed at this time"},
			{"working", 80, "only port 22 is available, use ssh -L for other ports"},
			{"working", 0, "only port 22 is available, use ssh -L for other ports"},
		} {
			_, err := open(client, c.host, c.port)
			if got := reason(t, err); got != c.want {
				t.Errorf("%s:%d: %q, want %q", c.host, c.port, got, c.want)
			}
		}

		// A machine that has just lost its network is not known to be offline yet.
		lost := w.online("lost")
		time.Sleep(time.Minute)
		lost.conn.out.freeze()
		if _, err := open(client, "lost", 22); reason(t, err) != "lost did not answer in time" {
			t.Errorf("lost: %q", reason(t, err))
		}
	})
}

func TestReasonsAreASCII(t *testing.T) {
	r := mathrand.New(mathrand.NewPCG(20261222, 1))
	inWorld(t, func(w *world) {
		busy := w.online("busy")
		client, _ := w.newPerson("alice")
		random := func(n int) string {
			b := make([]byte, r.IntN(n))
			for i := range b {
				b[i] = byte(r.IntN(256))
			}
			return string(b)
		}
		for range 300 {
			host, says := random(80), random(200)
			busy.setSSHD(func(c net.Conn) { io.WriteString(c, says); c.Close() })
			for _, to := range []string{host, "busy"} {
				_, err := open(client, to, 22)
				if err == nil {
					t.Fatalf("%q was reached, its sshd says %q", to, says)
				}
				got := reason(t, err)
				if got == "" || len(got) > 200 {
					t.Fatalf("%q: %q", to, got)
				}
				for _, c := range got {
					if c < ' ' || c > '~' {
						t.Fatalf("%q, its sshd says %q: %q", to, says, got)
					}
				}
			}
			time.Sleep(time.Hour) // the checks this causes are not the subject
		}
	})
}

// run executes a command like ssh hop <line> does.
func run(t *testing.T, client *ssh.Client, line, stdin string, tty bool) (stdout, stderr string, code int) {
	t.Helper()
	s := must(client.NewSession())
	defer s.Close()
	var out, errOut strings.Builder
	s.Stdout, s.Stderr, s.Stdin = &out, &errOut, strings.NewReader(stdin)
	s.Setenv("LANG", "C") // refused or ignored, but never fatal
	if tty {
		check(t, s.RequestPty("xterm", 24, 80, ssh.TerminalModes{}))
	}
	var err error
	if line == "" {
		check(t, s.Shell())
		err = s.Wait()
	} else {
		err = s.Run(line)
	}
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		return out.String(), errOut.String(), exit.ExitStatus()
	}
	check(t, err)
	return out.String(), errOut.String(), 0
}

func TestCommands(t *testing.T) {
	inWorld(t, func(w *world) {
		client, _ := w.newPerson("alice")
		alice := must(w.store.PersonByName(context.Background(), "alice"))
		var got cli.Request
		var stdin string
		w.command = func(ctx context.Context, r cli.Request) int {
			got, stdin = r, string(must(io.ReadAll(r.Stdin)))
			io.WriteString(r.Stdout, "one\ntwo\n")
			io.WriteString(r.Stdout, "three")
			io.WriteString(r.Stderr, "oh\nno\n")
			return 2
		}

		stdout, stderr, code := run(t, client, "set vendor-a --note 'a  b' 中文", "input", false)
		if stdout != "one\ntwo\nthree" || stderr != "oh\nno\n" || code != 2 {
			t.Errorf("got %q, %q, %d", stdout, stderr, code)
		}
		if got.PersonID != alice.ID || got.Person != "alice" || got.Line != "set vendor-a --note 'a  b' 中文" || got.TTY || stdin != "input" {
			t.Errorf("the command got %+v and %q", got, stdin)
		}

		stdout, stderr, _ = run(t, client, "", "", true)
		if stdout != "one\r\ntwo\r\nthree" || stderr != "oh\r\nno\r\n" {
			t.Errorf("on a terminal: %q, %q", stdout, stderr)
		}
		if got.Line != "" || !got.TTY {
			t.Errorf("on a terminal the command got %+v", got)
		}
	})
}

func TestCommandEndsWithItsSession(t *testing.T) {
	inWorld(t, func(w *world) {
		client, _ := w.newPerson("alice")
		ended := make(chan struct{}, 2)
		w.command = func(ctx context.Context, r cli.Request) int {
			<-ctx.Done()
			ended <- struct{}{}
			return 0
		}
		s := must(client.NewSession())
		check(t, s.Start("check vendor-a"))
		synctest.Wait()
		if len(ended) != 0 {
			t.Fatal("the command ended by itself")
		}
		s.Close()
		<-ended
		check(t, must(client.NewSession()).Start("check vendor-a"))
		synctest.Wait()
		client.Close()
		<-ended
	})
}

func TestPanickingCommandDoesNotStopHop(t *testing.T) {
	inWorld(t, func(w *world) {
		client, _ := w.newPerson("alice")
		w.command = func(context.Context, cli.Request) int { panic("a bug") }
		if _, stderr, code := run(t, client, "ls", "", false); code != 1 || stderr == "" {
			t.Fatalf("exit code %d, %q", code, stderr)
		}
		if !strings.Contains(w.log.String(), "a bug") {
			t.Fatal("the panic is not in the log")
		}
		w.command = func(context.Context, cli.Request) int { return 0 }
		if _, _, code := run(t, client, "ls", "", false); code != 0 {
			t.Fatalf("exit code %d afterwards", code)
		}
	})
}

// Somebody may paste a private key into a command by mistake.
func TestCommandsAreNotLogged(t *testing.T) {
	inWorld(t, func(w *world) {
		client, _ := w.newPerson("alice")
		w.command = func(context.Context, cli.Request) int { return 1 }
		run(t, client, "person add alice SECRET", "SECRET", false)
		w.command = func(context.Context, cli.Request) int { panic("a bug") }
		run(t, client, "person add alice SECRET", "SECRET", false)
		if log := w.log.String(); strings.Contains(log, "SECRET") {
			t.Fatalf("the command is in the log:\n%s", log)
		}
	})
}

func TestOtherRequestsOfPeopleAreRefused(t *testing.T) {
	inWorld(t, func(w *world) {
		client, _ := w.newPerson("alice")
		if requestForward(client, "localhost", 22) {
			t.Error("a person opened a port on hop")
		}
		if _, _, err := client.OpenChannel("x11", nil); reason(t, err) == "" {
			t.Error("no reason")
		}
		s := must(client.NewSession())
		if err := s.RequestSubsystem("sftp"); err == nil {
			t.Error("hop offers sftp")
		}
	})
}

func TestRemovedPersonIsDisconnected(t *testing.T) {
	inWorld(t, func(w *world) {
		m := w.online("vendor-a")
		alice, _ := w.newPerson("alice")
		bob, _ := w.newPerson("bob")
		a, b := must(open(alice, "vendor-a", 22)), must(open(bob, "vendor-a", 22))
		ctx := context.Background()
		id := must(w.store.PersonByName(ctx, "alice")).ID
		must(w.store.RemovePerson(ctx, id, 0, time.Now()))
		start := time.Now()
		w.hub.DropPerson(id)
		io.ReadAll(a)
		alice.Wait()
		if time.Since(start) != 0 {
			t.Fatalf("it took %s", time.Since(start))
		}
		io.WriteString(b, "x")
		if got := must(io.ReadAll(io.LimitReader(b, int64(len(greeting)+1)))); string(got) != greeting+"x" {
			t.Fatalf("bob got %q", got)
		}
		if s := w.hub.Status(m.ID); len(s.Logins) != 1 {
			t.Fatalf("%+v", s)
		}
	})
}

func TestSilentConnectionIsClosedAfterTwentySeconds(t *testing.T) {
	inWorld(t, func(w *world) {
		for name, says := range map[string]string{"nothing": "", "only a version": "SSH-2.0-slow\r\n"} {
			conn := w.listener.connect("192.0.2.66")
			io.WriteString(conn, says)
			start := time.Now()
			io.Copy(io.Discard, conn)
			if took := time.Since(start); took != 20*time.Second {
				t.Errorf("%s: closed after %s", name, took)
			}
		}
		// Whoever got in stays.
		client, _ := w.newPerson("alice")
		w.command = func(context.Context, cli.Request) int { return 0 }
		time.Sleep(time.Hour)
		run(t, client, "ls", "", false)
	})
}

func TestTooManySilentConnections(t *testing.T) {
	inWorld(t, func(w *world) {
		from := func(source int) string { return fmt.Sprintf("203.0.113.%d", source) }
		closed := func(c *memConn) bool { synctest.Wait(); return c.isClosed() }

		// One address gets ten places.
		var first []*memConn
		for range 10 {
			first = append(first, w.listener.connect(from(1)))
			time.Sleep(time.Millisecond)
		}
		if c := w.listener.connect(from(1)); !closed(c) || closed(first[0]) {
			t.Fatal("the eleventh connection from one address")
		}

		// Ten addresses take all hundred, and then the oldest has to go.
		for source := 2; source <= 10; source++ {
			for range 10 {
				w.listener.connect(from(source))
				time.Sleep(time.Millisecond)
			}
		}
		if closed(first[0]) {
			t.Fatal("a connection was closed although there was room")
		}
		if c := w.listener.connect(from(11)); closed(c) || !closed(first[0]) || closed(first[1]) {
			t.Fatal("the hundred and first connection did not take the place of the oldest")
		}

		// Machines and people get in all the same, again and again.
		for i := range 20 {
			m := w.online(fmt.Sprintf("vendor-%d", i))
			client, _ := w.newPerson(fmt.Sprintf("person-%d", i))
			must(open(client, m.Name, 22)).Close()
		}
	})
}

func TestSourcesAreNetworksInIPv6(t *testing.T) {
	inWorld(t, func(w *world) {
		for i := range 10 {
			w.listener.connect(fmt.Sprintf("2001:db8::%x", i+1))
		}
		same, other := w.listener.connect("2001:db8::ffff"), w.listener.connect("2001:db8:0:1::1")
		synctest.Wait()
		if !same.isClosed() || other.isClosed() {
			t.Fatalf("same network closed: %v, other network closed: %v", same.isClosed(), other.isClosed())
		}
	})
}

func TestPlaceIsFreeAfterTheHandshake(t *testing.T) {
	inWorld(t, func(w *world) {
		key := newSigner()
		made(w.store.AddPerson(context.Background(), "alice", key.PublicKey(), "", anAdmin, 0, time.Now()))
		for i := range 30 {
			signer := key
			if i%3 == 0 {
				signer = newSigner()
			}
			if _, _, err := w.dial("192.0.2.1", "whoever", signer); (err == nil) == (i%3 == 0) {
				t.Fatalf("connection %d: %v", i, err)
			}
		}
	})
}

// A connection that has only just come in must not keep hop from stopping.
func TestCloseMissesNoConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for range 100 {
			server, listener := New(Config{HostKey: newSigner()}), newMemListener()
			ctx, cancel := context.WithCancel(context.Background())
			served := make(chan error)
			go func() { served <- server.Serve(ctx, listener) }()
			for i := range 30 {
				listener.connect(fmt.Sprintf("192.0.2.%d", i))
			}
			cancel()
			check(t, <-served)
			start := time.Now()
			server.Close()
			if took := time.Since(start); took != 0 {
				t.Fatalf("Close waited %s", took)
			}
		}
	})
}
