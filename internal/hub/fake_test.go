package hub

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/store"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// anAdmin is what tests add people as when it is not about access.
var anAdmin = store.AccessEdit{Role: store.RoleAdmin}

// made is must for what also tells how the change affected who may log in where.
func made[T any](v T, _ store.AccessChange, err error) T { return must(v, err) }

func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got error %v, want %v", err, want)
	}
}

// duplex is one end of a connection that can be closed in one direction.
type duplex struct {
	*io.PipeReader
	w *io.PipeWriter
}

func (d duplex) Write(b []byte) (int, error) { return d.w.Write(b) }
func (d duplex) CloseWrite() error           { return d.w.Close() }
func (d duplex) Close() error                { return errors.Join(d.PipeReader.Close(), d.w.Close()) }

func newDuplex() (a, b duplex) {
	ar, bw := io.Pipe()
	br, aw := io.Pipe()
	return duplex{ar, aw}, duplex{br, bw}
}

// fakeLink is a machine's or a person's connection with everything that can go
// wrong with it.
type fakeLink struct {
	ip      string
	silent  atomic.Bool            // the network is gone: nothing comes back
	refuse  atomic.Bool            // the machine cannot connect to its sshd
	greets  atomic.Pointer[string] // what the sshd sends first; nil is a normal greeting
	hangsUp atomic.Bool            // and then closes the connection
	hostKey atomic.Pointer[string] // the fingerprint it shows; nil is the registered one
	checks  atomic.Int64
	sshd    chan duplex // the machine's end of every login
	closed  chan struct{}
	close   sync.Once
	closeAt time.Time
}

func newLink(ip string) *fakeLink {
	return &fakeLink{ip: ip, sshd: make(chan duplex, 100), closed: make(chan struct{})}
}

func (l *fakeLink) RemoteIP() string { return l.ip }

func (l *fakeLink) Close() error {
	l.close.Do(func() { l.closeAt = time.Now(); close(l.closed) })
	return nil
}

func (l *fakeLink) isClosed() bool {
	select {
	case <-l.closed:
		return true
	default:
		return false
	}
}

func (l *fakeLink) Ping(ctx context.Context) error {
	if l.isClosed() {
		return io.EOF
	}
	if !l.silent.Load() {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-l.closed:
		return io.EOF
	}
}

func (l *fakeLink) Open(ctx context.Context, origin string) (io.ReadWriteCloser, error) {
	if err := l.Ping(ctx); err != nil {
		return nil, err
	}
	if origin != personIP {
		l.checks.Add(1)
	}
	if l.refuse.Load() {
		return nil, ErrSSHD
	}
	ours, theirs := newDuplex()
	go func() {
		io.WriteString(theirs, l.greeting())
		if l.hangsUp.Load() {
			theirs.Close()
		}
	}()
	if origin == personIP {
		l.sshd <- theirs
	}
	return checkedChannel{ours, l}, nil
}

const (
	personIP = "198.51.100.7"
	greeting = "SSH-2.0-fake\r\n"
)

func (l *fakeLink) greeting() string {
	if g := l.greets.Load(); g != nil {
		return *g
	}
	return greeting
}

// checkedChannel lets fakeHostKey know which machine it is looking at.
type checkedChannel struct {
	duplex
	link *fakeLink
}

const registeredKey = "SHA256:registered"

func fakeHostKey(ctx context.Context, conn io.ReadWriteCloser, registered []string) (HostKey, error) {
	c := conn.(*greeted).channel.(checkedChannel)
	if line := must(bufio.NewReader(conn).ReadString('\n')); line != greeting {
		return HostKey{}, errors.New("the greeting is missing: " + line)
	}
	if err := c.link.Ping(ctx); err != nil {
		return HostKey{}, err
	}
	if k := c.link.hostKey.Load(); k != nil {
		return HostKey{Fingerprint: *k}, nil
	}
	return HostKey{Fingerprint: registeredKey, Registered: true}, nil
}

// world is a hub on a real store and a fake clock.
type world struct {
	*testing.T
	hub   *Hub
	store *store.Store
	net   *network
	keys  byte
}

func newWorld(t *testing.T, s *store.Store) *world {
	w := &world{T: t, hub: New(s, fakeHostKey), store: s, net: &network{hosts: map[string]*fakeLink{}}}
	w.hub.dial = w.net.dial
	return w
}

func inWorld(t *testing.T, test func(w *world)) {
	path := filepath.Join(t.TempDir(), "hop.db")
	synctest.Test(t, func(t *testing.T) {
		s := must(store.Create(path))
		w := newWorld(t, s)
		defer func() {
			w.hub.Stop()
			synctest.Wait()
			s.Close()
		}()
		test(w)
	})
}

func (w *world) newKey() ssh.PublicKey {
	w.keys++
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = w.keys
	return must(ssh.NewPublicKey(ed25519.NewKeyFromSeed(seed).Public()))
}

func (w *world) newMachine(name string) store.Machine {
	w.Helper()
	ctx, now := context.Background(), time.Now()
	made(w.store.Invite(ctx, store.Invitation{Name: name, LoginUser: "root", CodeHash: name, CodeExpiresAt: now.Add(time.Hour)}, 0, now))
	m := must(w.store.Enroll(ctx, store.Enrollment{CodeHash: name, Key: w.newKey(), HostKeys: []ssh.PublicKey{w.newKey()}}, now))
	must(w.store.Confirm(ctx, m.ID, 0, now))
	return must(w.store.MachineByID(ctx, m.ID))
}

// attach does what the SSH server does: it reports when the link is closed.
func (w *world) attach(m store.Machine, l *fakeLink) error {
	detach, err := w.hub.Attach(context.Background(), m.ID, l)
	if err != nil {
		l.Close()
		return err
	}
	go func() { <-l.closed; detach() }()
	return nil
}

func (w *world) online(name, ip string) (store.Machine, *fakeLink) {
	w.Helper()
	m, l := w.newMachine(name), newLink(ip)
	check(w.T, w.attach(m, l))
	return m, l
}

func (w *world) newPerson(name string) (*PersonConn, *fakeLink) {
	w.Helper()
	return w.connect(made(w.store.AddPerson(context.Background(), name, w.newKey(), "", anAdmin, 0, time.Now())))
}

func (w *world) connect(p store.Person) (*PersonConn, *fakeLink) {
	w.Helper()
	l := newLink(personIP)
	c := must(w.hub.AttachPerson(context.Background(), p.ID, p.Keys[0].Fingerprint, l))
	go func() { <-l.closed; c.Detach() }()
	return c, l
}

// session is a login seen from both ends.
type session struct {
	person duplex // what the person's ssh reads and writes
	sshd   duplex // what the machine's sshd reads and writes
	done   chan error
}

// login opens a session and waits until it is established.
func (w *world) login(p *PersonConn, m store.Machine, l *fakeLink) *session {
	w.Helper()
	s := &session{done: make(chan error, 1)}
	near, person := newDuplex()
	s.person = person
	go func() {
		s.done <- w.hub.Open(context.Background(), p, m.ID, func() (io.ReadWriteCloser, error) { return near, nil })
	}()
	s.sshd = <-l.sshd
	if got := make([]byte, len(greeting)); must(io.ReadFull(person, got)) != len(got) || string(got) != greeting {
		w.Fatalf("the person was greeted with %q", got)
	}
	synctest.Wait()
	return s
}

func (s *session) ended() bool {
	synctest.Wait()
	return len(s.done) == 1
}

// events lists what was recorded after the setup, oldest first.
func (w *world) events(kinds ...string) string {
	w.Helper()
	var out []string
	for _, e := range must(w.store.Events(context.Background(), store.EventFilter{})) {
		if len(kinds) == 0 && !slices.Contains([]string{"invited", "enrolled", "confirmed", "person_added"}, e.Kind) || slices.Contains(kinds, e.Kind) {
			out = append(out, e.Kind)
		}
	}
	slices.Reverse(out)
	return strings.Join(out, " ")
}

func (w *world) presence(m store.Machine) []store.Presence {
	return must(w.store.Presence(context.Background(), m.ID))
}

func (w *world) sessions(m store.Machine) []store.Session {
	return must(w.store.Sessions(context.Background(), m.ID))
}

func (w *world) wantState(m store.Machine, want State) {
	w.Helper()
	synctest.Wait()
	if got := w.hub.Status(m.ID).State; got != want {
		w.Fatalf("%s is %s, want %s", m.Name, got, want)
	}
}
