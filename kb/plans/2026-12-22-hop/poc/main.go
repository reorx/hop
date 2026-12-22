// PoC: can a Go process act as the SSH server that patches people to machines by
// name, while both ends run nothing but stock OpenSSH? State is in memory only.
//
//	machine side: ssh -N -R 22:127.0.0.1:22 machine@hop
//	people side:  ssh -J hop user@vendor-a.hop
package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	roleMachine = "machine"
	roleEnroll  = "enroll"
	rolePerson  = "person"
)

type forward struct {
	Addr string
	Port uint32
}

type channelOpen struct {
	Host     string
	Port     uint32
	OrigHost string
	OrigPort uint32
}

type machine struct {
	name     string
	fp       string
	status   string // invited | pending | active | revoked
	code     string
	ports    map[uint32]bool
	hostKey  string
	conn     *ssh.ServerConn
	forwards map[uint32]string // port -> bind address exactly as the client sent it
	people   map[*pipePair]bool
}

type pipePair struct{ a, b ssh.Channel }

func (p *pipePair) close() { p.a.Close(); p.b.Close() }

type hub struct {
	mu       sync.Mutex
	machines map[string]*machine
	people   map[string]string // fingerprint -> person
	bulk     bool
}

func (h *hub) byFingerprint(fp string) *machine {
	for _, m := range h.machines {
		if m.fp == fp {
			return m
		}
	}
	return nil
}

func (h *hub) authorize(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
	fp := ssh.FingerprintSHA256(key)
	ext := func(role, id string) *ssh.Permissions {
		return &ssh.Permissions{Extensions: map[string]string{"role": role, "id": id, "fp": fp}}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	switch c.User() {
	case roleEnroll:
		return ext(roleEnroll, ""), nil
	case roleMachine:
		m := h.byFingerprint(fp)
		if m == nil && h.bulk {
			m = &machine{name: "bulk-" + fp[7:15], fp: fp, status: "active", ports: map[uint32]bool{22: true}}
			h.machines[m.name] = m
		}
		if m != nil && m.status == "active" {
			return ext(roleMachine, m.name), nil
		}
	default:
		if name, ok := h.people[fp]; ok {
			return ext(rolePerson, name), nil
		}
	}
	return nil, errors.New("unknown key")
}

func (h *hub) serve(nc net.Conn, cfg *ssh.ServerConfig) {
	conn, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	if err != nil {
		log.Printf("reject %s: %v", nc.RemoteAddr(), err)
		return
	}
	defer conn.Close()
	id, role := conn.Permissions.Extensions["id"], conn.Permissions.Extensions["role"]
	if role == roleMachine {
		if err := h.attach(id, conn); err != nil {
			log.Printf("machine %s: %v", id, err)
			return
		}
		defer h.detach(id, conn)
		go keepalive(conn)
	}
	go h.globalRequests(conn, role, id, reqs)
	for nch := range chans {
		switch {
		case role == rolePerson && nch.ChannelType() == "direct-tcpip":
			go h.patch(id, nch)
		case role != roleMachine && nch.ChannelType() == "session":
			go h.session(conn, role, nch)
		default:
			log.Printf("deny %s %s: channel %s", role, id, nch.ChannelType())
			nch.Reject(ssh.Prohibited, "not allowed")
		}
	}
}

func answers(conn *ssh.ServerConn, wait time.Duration) bool {
	done := make(chan error, 1)
	go func() { _, _, err := conn.SendRequest("keepalive@openssh.com", true, nil); done <- err }()
	select {
	case err := <-done:
		return err == nil
	case <-time.After(wait):
		return false
	}
}

func keepalive(conn *ssh.ServerConn) {
	for range time.Tick(15 * time.Second) {
		if !answers(conn, 15*time.Second) {
			conn.Close()
			return
		}
	}
}

// attach swaps in a new connection for a machine, but only if the old one is dead.
func (h *hub) attach(name string, conn *ssh.ServerConn) error {
	h.mu.Lock()
	old := h.machines[name].conn
	h.mu.Unlock()
	if old != nil {
		if answers(old, 5*time.Second) {
			return errors.New("same key already connected and alive; refusing the second one")
		}
		old.Close()
		log.Printf("machine %s: old connection was dead, replaced", name)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.machines[name]
	m.conn, m.forwards, m.people = conn, map[uint32]string{}, map[*pipePair]bool{}
	log.Printf("machine %s: online from %s", name, conn.RemoteAddr())
	return nil
}

func (h *hub) detach(name string, conn *ssh.ServerConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m := h.machines[name]; m != nil && m.conn == conn {
		m.conn = nil
		log.Printf("machine %s: offline", name)
	}
}

func (h *hub) globalRequests(conn *ssh.ServerConn, role, id string, reqs <-chan *ssh.Request) {
	for req := range reqs {
		ok := false
		if req.Type == "tcpip-forward" && role == roleMachine {
			var f forward
			if ssh.Unmarshal(req.Payload, &f) == nil {
				h.mu.Lock()
				m := h.machines[id]
				if ok = m.ports[f.Port]; ok {
					m.forwards[f.Port] = f.Addr
				}
				h.mu.Unlock()
				log.Printf("machine %s: publish %q:%d allowed=%v", id, f.Addr, f.Port, ok)
			}
		}
		if req.WantReply {
			req.Reply(ok, nil)
		}
	}
}

// open reaches a published port of a machine through its own connection.
func (h *hub) open(name string, port uint32, origin channelOpen) (ssh.Channel, *machine, error) {
	h.mu.Lock()
	m := h.machines[strings.TrimSuffix(name, ".hop")]
	if m == nil || m.conn == nil {
		h.mu.Unlock()
		return nil, nil, fmt.Errorf("%s is not online", name)
	}
	addr, ok := m.forwards[port]
	conn := m.conn
	h.mu.Unlock()
	if !ok {
		return nil, nil, fmt.Errorf("%s does not publish port %d", name, port)
	}
	ch, reqs, err := conn.OpenChannel("forwarded-tcpip", ssh.Marshal(channelOpen{addr, port, origin.OrigHost, origin.OrigPort}))
	if err != nil {
		return nil, nil, err
	}
	go ssh.DiscardRequests(reqs)
	return ch, m, nil
}

func (h *hub) patch(person string, nch ssh.NewChannel) {
	var want channelOpen
	if err := ssh.Unmarshal(nch.ExtraData(), &want); err != nil {
		nch.Reject(ssh.ConnectionFailed, "bad request")
		return
	}
	far, m, err := h.open(want.Host, want.Port, want)
	if err != nil {
		log.Printf("person %s -> %s:%d refused: %v", person, want.Host, want.Port, err)
		nch.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	near, reqs, err := nch.Accept()
	if err != nil {
		far.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	pair := &pipePair{near, far}
	h.mu.Lock()
	m.people[pair] = true
	h.mu.Unlock()
	start := time.Now()
	log.Printf("person %s -> %s:%d open", person, m.name, want.Port)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { io.Copy(far, near); far.CloseWrite(); wg.Done() }()
	go func() { io.Copy(near, far); near.CloseWrite(); wg.Done() }()
	wg.Wait()
	pair.close()
	h.mu.Lock()
	delete(m.people, pair)
	h.mu.Unlock()
	log.Printf("person %s -> %s:%d closed after %s", person, m.name, want.Port, time.Since(start).Round(time.Millisecond))
}

func (h *hub) session(conn *ssh.ServerConn, role string, nch ssh.NewChannel) {
	ch, reqs, err := nch.Accept()
	if err != nil {
		return
	}
	defer ch.Close()
	for req := range reqs {
		if req.Type != "exec" {
			req.Reply(req.Type == "env", nil)
			if req.Type == "shell" {
				return
			}
			continue
		}
		var cmd struct{ Line string }
		ssh.Unmarshal(req.Payload, &cmd)
		req.Reply(true, nil)
		out, code := "", uint32(0)
		if role == roleEnroll {
			out, code = h.enroll(conn, strings.Fields(cmd.Line))
		} else {
			out, code = h.command(strings.Fields(cmd.Line))
		}
		io.WriteString(ch, out)
		ch.SendRequest("exit-status", false, ssh.Marshal(struct{ C uint32 }{code}))
		return
	}
}

func (h *hub) enroll(conn *ssh.ServerConn, args []string) (string, uint32) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range h.machines {
		if len(args) > 0 && m.status == "invited" && m.code == args[0] {
			m.fp, m.status, m.code = conn.Permissions.Extensions["fp"], "pending", ""
			log.Printf("enroll %s from %s fp %s", m.name, conn.RemoteAddr(), m.fp)
			return fmt.Sprintf("registered as %s, waiting for approval\nfingerprint %s\n", m.name, m.fp), 0
		}
	}
	return "code is invalid or already used\n", 1
}

func (h *hub) command(args []string) (string, uint32) {
	if len(args) == 0 {
		return "commands: ls invite confirm revoke check\n", 1
	}
	if args[0] == "ls" {
		return h.list(), 0
	}
	if len(args) < 2 {
		return "need a machine name\n", 1
	}
	name := args[1]
	if args[0] == "check" {
		return h.check(name)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.machines[name]
	switch args[0] {
	case "invite":
		b := make([]byte, 6)
		rand.Read(b)
		code := hex.EncodeToString(b)
		h.machines[name] = &machine{name: name, status: "invited", code: code, ports: map[uint32]bool{22: true}}
		return code + "\n", 0
	case "confirm":
		if m == nil || m.status != "pending" {
			return "nothing to confirm\n", 1
		}
		m.status = "active"
	case "revoke":
		if m == nil {
			return "no such machine\n", 1
		}
		m.status = "revoked"
		if m.conn != nil {
			for p := range m.people {
				p.close()
			}
			m.conn.Close()
		}
	}
	return "ok\n", 0
}

func (h *hub) list() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var rows []string
	for _, m := range h.machines {
		rows = append(rows, fmt.Sprintf("%-10s %-8s online=%-5v sessions=%d", m.name, m.status, m.conn != nil, len(m.people)))
	}
	sort.Strings(rows)
	return strings.Join(rows, "\n") + "\n"
}

type chanConn struct{ ssh.Channel }

func (chanConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (chanConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (chanConn) SetDeadline(time.Time) error      { return nil }
func (chanConn) SetReadDeadline(time.Time) error  { return nil }
func (chanConn) SetWriteDeadline(time.Time) error { return nil }

// check speaks SSH to the machine's own sshd just far enough to see its host key.
func (h *hub) check(name string) (string, uint32) {
	ch, _, err := h.open(name, 22, channelOpen{OrigHost: "127.0.0.1"})
	var refused *ssh.OpenChannelError
	if errors.As(err, &refused) {
		return "tunnel up, nothing listening on 22: " + refused.Message + "\n", 1
	}
	if err != nil {
		return "tunnel down: " + err.Error() + "\n", 1
	}
	defer ch.Close()
	seen := ""
	timer := time.AfterFunc(5*time.Second, func() { ch.Close() })
	defer timer.Stop()
	_, _, _, err = ssh.NewClientConn(chanConn{ch}, name, &ssh.ClientConfig{
		User: "hop-check",
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			seen = k.Type() + " " + ssh.FingerprintSHA256(k)
			return errors.New("seen enough")
		},
	})
	if seen == "" {
		return fmt.Sprintf("tunnel up, sshd silent: %v\n", err), 1
	}
	return "tunnel up, sshd answers, host key " + seen + "\n", 0
}

func must[T any](v T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return v
}

func main() {
	listen := flag.String("listen", "127.0.0.1:27300", "")
	hostKey := flag.String("hostkey", "", "")
	peopleFile := flag.String("people", "", "authorized_keys of people")
	bulk := flag.Bool("bulk", false, "accept any machine key (load test)")
	load := flag.Int("load", 0, "act as N machines instead of serving")
	flag.Parse()
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	if *load > 0 {
		runLoad(*listen, *load)
		return
	}
	h := &hub{machines: map[string]*machine{}, people: map[string]string{}, bulk: *bulk}
	rest := must(os.ReadFile(*peopleFile))
	for len(rest) > 0 {
		key, comment, _, r, err := ssh.ParseAuthorizedKey(rest)
		if err != nil {
			break
		}
		h.people[ssh.FingerprintSHA256(key)] = comment
		rest = r
	}
	cfg := &ssh.ServerConfig{PublicKeyCallback: h.authorize, MaxAuthTries: 3}
	cfg.AddHostKey(must(ssh.ParsePrivateKey(must(os.ReadFile(*hostKey)))))
	ln := must(net.Listen("tcp", *listen))
	log.Printf("listening on %s", *listen)
	for {
		go h.serve(must(ln.Accept()), cfg)
	}
}
