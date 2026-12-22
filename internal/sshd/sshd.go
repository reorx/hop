// Package sshd is hop's SSH server. It lets machines and people in by their
// public keys and hands what they ask for to the hub and the command line.
//
// It is the part that faces the internet, so everything here starts from input
// that may be hostile: a connection has a short time to prove who it is, there
// is room for only so many that have not, and afterwards each side can do the
// few things it is meant to and nothing else.
package sshd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/cli"
	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/store"
)

const (
	handshakeTimeout = 20 * time.Second
	forwardTimeout   = 20 * time.Second // for a machine to say what it is here for
	maxAuthTries     = 10               // ssh offers every key it has
)

// Reserved user names. Any other is a person, whom only the key identifies.
const (
	userMachine = "machine"
	userEnroll  = "enroll"
)

type Config struct {
	HostKey ssh.Signer
	Store   *store.Store
	Hub     *hub.Hub
	// RunCommand runs ssh hop <command> and returns its exit code; it is cli.CLI.Run.
	RunCommand func(ctx context.Context, r cli.Request) int
	Enroller   Enroller
}

type Server struct {
	Config
	ssh       *ssh.ServerConfig
	gate      gate
	enrolling rateLimit

	mu       sync.Mutex
	conns    map[net.Conn]struct{}
	handlers sync.WaitGroup
}

func New(c Config) *Server {
	s := &Server{Config: c, conns: map[net.Conn]struct{}{}}
	s.ssh = &ssh.ServerConfig{ServerVersion: "SSH-2.0-hop", MaxAuthTries: maxAuthTries, PublicKeyCallback: s.identify}
	s.ssh.AddHostKey(c.HostKey)
	return s
}

// Serve accepts connections until ctx ends, which also ends the commands that
// are running. It does not disconnect anybody: first hub.Stop records what is
// going on, then Close cuts the rest.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	for {
		conn, err := ln.Accept()
		if ctx.Err() != nil {
			if err == nil {
				conn.Close()
			}
			return nil
		}
		if errors.Is(err, net.ErrClosed) {
			return err
		}
		if err != nil { // such as too many open files, which passes
			slog.Error("cannot accept a connection", "error", err)
			time.Sleep(time.Second)
			continue
		}
		leave, ok := s.gate.enter(conn)
		if !ok {
			conn.Close()
			continue
		}
		s.track(conn) // before Serve can return, so that Close misses none
		s.handlers.Go(func() {
			defer s.untrack(conn)
			s.handle(ctx, conn, leave)
		})
	}
}

func (s *Server) track(c net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conns[c] = struct{}{}
}

func (s *Server) untrack(c net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.conns, c)
}

// Close cuts all connections and waits for their handlers.
func (s *Server) Close() {
	s.mu.Lock()
	for c := range s.conns {
		go c.Close()
	}
	s.mu.Unlock()
	s.handlers.Wait()
}

// handle calls leave as soon as it is known who conn belongs to. That is never
// the case for an enrolling machine, whose key can be any.
func (s *Server) handle(ctx context.Context, conn net.Conn, leave func()) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(handshakeTimeout))
	defer leave()
	sc, chans, reqs, err := ssh.NewServerConn(conn, s.ssh)
	if err != nil {
		slog.Info("connection refused", "ip", remoteIP(conn.RemoteAddr()), "error", err)
		return
	}
	defer sc.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { sc.Wait(); cancel() }()
	if roleOf(sc.Permissions) == roleEnroll {
		conn.SetDeadline(time.Now().Add(enrollTimeout))
		s.serveEnroll(ctx, sc, chans, reqs, enrollKey(sc.Permissions))
		return
	}
	leave()
	conn.SetDeadline(time.Time{})
	who := identityOf(sc.Permissions)
	if who.role == roleMachine {
		s.serveMachine(ctx, sc, chans, reqs, who)
	} else {
		s.servePerson(ctx, sc, chans, reqs, who)
	}
}

type role string

const (
	roleMachine role = "machine"
	rolePerson  role = "person"
	roleEnroll  role = "enroll" // see enrollPermissions
)

func roleOf(p *ssh.Permissions) role { return role(p.Extensions["hop-role"]) }

// identity is who a connection belongs to. It travels in the permissions that
// the SSH library returns for the key that was proved, not merely offered.
type identity struct {
	role        role
	id          int64
	fingerprint string
}

func (i identity) permissions() *ssh.Permissions {
	return &ssh.Permissions{Extensions: map[string]string{
		"hop-role": string(i.role), "hop-id": strconv.FormatInt(i.id, 10), "hop-fingerprint": i.fingerprint,
	}}
}

func identityOf(p *ssh.Permissions) identity {
	id, err := strconv.ParseInt(p.Extensions["hop-id"], 10, 64)
	if err != nil {
		panic("sshd: permissions without an identity") // written by permissions above
	}
	return identity{role: roleOf(p), id: id, fingerprint: p.Extensions["hop-fingerprint"]}
}

// identify looks a key up. It must not change anything: it is also called for
// keys that the client does not hold.
func (s *Server) identify(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
	ctx, fingerprint := context.Background(), ssh.FingerprintSHA256(key)
	switch c.User() {
	case userEnroll:
		if _, ok := key.(*ssh.Certificate); ok {
			return nil, errors.New("a certificate cannot enroll")
		}
		return enrollPermissions(key), nil
	case userMachine:
		m, err := s.Store.MachineByFingerprint(ctx, fingerprint)
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("no machine has the key %s", fingerprint)
		}
		if err != nil {
			return nil, s.lookupFailed(err)
		}
		if !m.CanConnect(time.Now()) {
			return nil, fmt.Errorf("machine %s may not connect: %s", m.Name, m.Status)
		}
		return identity{roleMachine, m.ID, fingerprint}.permissions(), nil
	}
	p, err := s.Store.PersonByFingerprint(ctx, fingerprint)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("no person has the key %s", fingerprint)
	}
	if err != nil {
		return nil, s.lookupFailed(err)
	}
	return identity{rolePerson, p.ID, fingerprint}.permissions(), nil
}

func (s *Server) lookupFailed(err error) error {
	slog.Error("cannot look up a key", "error", err)
	return err
}

func remoteIP(a net.Addr) string {
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return a.String()
	}
	return host
}

// peer is a connection as the hub sees it.
type peer struct{ conn *ssh.ServerConn }

func (p peer) RemoteIP() string { return remoteIP(p.conn.RemoteAddr()) }
func (p peer) Close() error     { return p.conn.Close() }

// Ping asks for something that nobody knows, which OpenSSH answers with a no.
func (p peer) Ping(ctx context.Context) error {
	done := make(chan error, 1)
	go func() {
		_, _, err := p.conn.SendRequest("keepalive@openssh.com", true, nil)
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func refuseRequests(reqs <-chan *ssh.Request) {
	for r := range reqs {
		refuse(r)
	}
}

func refuse(r *ssh.Request) {
	if r.WantReply {
		r.Reply(false, nil)
	}
}
