package sshd

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/cli"
	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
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

func newSigner() ssh.Signer {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	return must(ssh.NewSignerFromKey(key))
}

// world is a complete server on connections in memory and a fake clock.
type world struct {
	*testing.T
	server   *Server
	listener *memListener
	hub      *hub.Hub
	store    *store.Store
	hostKey  ssh.Signer
	log      *lockedBuffer
	command  func(ctx context.Context, r cli.Request) int
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func inWorld(t *testing.T, test func(w *world)) {
	path := filepath.Join(t.TempDir(), "hop.db")
	before := slog.Default()
	defer slog.SetDefault(before)
	synctest.Test(t, func(t *testing.T) {
		w := &world{T: t, listener: newMemListener(), hostKey: newSigner(), log: &lockedBuffer{}}
		slog.SetDefault(slog.New(slog.NewTextHandler(w.log, &slog.HandlerOptions{Level: slog.LevelDebug})))
		w.store = must(store.Create(path))
		w.hub = hub.New(w.store, ReadHostKey)
		w.server = New(Config{HostKey: w.hostKey, Store: w.store, Hub: w.hub, RunCommand: func(ctx context.Context, r cli.Request) int {
			return w.command(ctx, r)
		}, Enroller: ops.New(w.store, w.hub, "https://hop.example.com")})
		ctx, cancel := context.WithCancel(context.Background())
		served := make(chan error, 1)
		go func() { served <- w.server.Serve(ctx, w.listener) }()
		defer func() {
			cancel()
			if err := <-served; err != nil {
				t.Errorf("Serve: %v", err)
			}
			w.hub.Stop()
			w.server.Close()
			synctest.Wait()
			w.store.Close()
		}()
		test(w)
	})
}

// dial connects as user with the given keys.
func (w *world) dial(ip, user string, keys ...ssh.Signer) (*ssh.Client, *memConn, error) {
	conn := w.listener.connect(ip)
	c, chans, reqs, err := ssh.NewClientConn(conn, "hop", &ssh.ClientConfig{
		User: user, Auth: []ssh.AuthMethod{ssh.PublicKeys(keys...)}, HostKeyCallback: ssh.FixedHostKey(w.hostKey.PublicKey()),
	})
	if err != nil {
		conn.Close()
		return nil, conn, err
	}
	return ssh.NewClient(c, chans, reqs), conn, nil
}

func (w *world) newMachine(name string) (store.Machine, ssh.Signer) {
	w.Helper()
	ctx, now, key := context.Background(), time.Now(), newSigner()
	made(w.store.Invite(ctx, store.Invitation{Name: name, LoginUser: "root", CodeHash: name, CodeExpiresAt: now.Add(time.Hour)}, 0, now))
	m := must(w.store.Enroll(ctx, store.Enrollment{CodeHash: name, Key: key.PublicKey(), HostKeys: []ssh.PublicKey{newSigner().PublicKey()}}, now))
	must(w.store.Confirm(ctx, m.ID, 0, now))
	return must(w.store.MachineByID(ctx, m.ID)), key
}

func (w *world) newPerson(name string) (*ssh.Client, *memConn) {
	w.Helper()
	key := newSigner()
	made(w.store.AddPerson(context.Background(), name, key.PublicKey(), "", anAdmin, 0, time.Now()))
	c, conn, err := w.dial("198.51.100.7", "whoever", key)
	check(w.T, err)
	return c, conn
}

type forward struct {
	Addr string
	Port uint32
}

func requestForward(c *ssh.Client, addr string, port uint32) bool {
	ok, _, err := c.SendRequest("tcpip-forward", true, ssh.Marshal(forward{addr, port}))
	return ok && err == nil
}

// dialedMachine is a machine's own ssh, which hands connections to its sshd.
type dialedMachine struct {
	store.Machine
	key    ssh.Signer
	client *ssh.Client
	conn   *memConn
	listen string // the address it asks hop to listen on

	mu   sync.Mutex
	sshd func(net.Conn) // nil if nothing listens
}

func (d *dialedMachine) setSSHD(sshd func(net.Conn)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sshd = sshd
}

func (d *dialedMachine) getSSHD() func(net.Conn) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sshd
}

const greeting = "SSH-2.0-fake\r\n"

// echo is an sshd that greets and then sends back what it gets.
func echo(c net.Conn) {
	io.WriteString(c, greeting)
	io.Copy(c, c)
	c.Close()
}

// online connects a machine whose sshd is echo.
func (w *world) online(name string) *dialedMachine {
	w.Helper()
	m, key := w.newMachine(name)
	d := &dialedMachine{Machine: m, key: key, listen: "localhost", sshd: echo}
	check(w.T, w.redial(d))
	return d
}

func (w *world) redial(d *dialedMachine) error {
	client, conn, err := w.dial("192.0.2.10", "machine", d.key)
	if err != nil {
		return err
	}
	listen := d.listen
	opened := client.HandleChannelOpen("forwarded-tcpip")
	go func() {
		for nch := range opened {
			var to struct {
				Addr string
				Port uint32
				From string
				Src  uint32
			}
			// OpenSSH refuses unless it gets back exactly what it asked for.
			if ssh.Unmarshal(nch.ExtraData(), &to) != nil || to.Addr != listen || to.Port != 22 {
				nch.Reject(ssh.Prohibited, "not requested")
				continue
			}
			sshd := d.getSSHD()
			if sshd == nil {
				nch.Reject(ssh.ConnectionFailed, "Connection refused")
				continue
			}
			ch, reqs, err := nch.Accept()
			if err != nil {
				continue
			}
			go ssh.DiscardRequests(reqs)
			ours, theirs := newMemConn("127.0.0.1")
			go sshd(theirs)
			go func() { io.Copy(ours, ch); ours.out.close() }()
			go func() { io.Copy(ch, ours); ch.Close() }()
		}
	}()
	if !requestForward(client, listen, 22) {
		client.Close()
		return errors.New("the forward was refused")
	}
	d.client, d.conn = client, conn
	return nil
}

type direct struct {
	Addr string
	Port uint32
	From string
	Src  uint32
}

// open asks hop for a connection, like ssh -W and ssh -L do.
func open(c *ssh.Client, host string, port uint32) (ssh.Channel, error) {
	ch, reqs, err := c.OpenChannel("direct-tcpip", ssh.Marshal(direct{host, port, "127.0.0.1", 40000}))
	if err == nil {
		go ssh.DiscardRequests(reqs)
	}
	return ch, err
}

// reason is why a channel was refused.
func reason(t *testing.T, err error) string {
	t.Helper()
	var refused *ssh.OpenChannelError
	if !errors.As(err, &refused) {
		t.Fatalf("got %v, want a refused channel", err)
	}
	return refused.Message
}
