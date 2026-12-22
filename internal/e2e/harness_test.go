// Package e2e tests hop with the ssh, sshd, scp and rsync of the system.
//
// A test starts with newHop and adds people and machines:
//
//	h := newHop(t)
//	alice, vendor := h.person("alice"), h.machine("vendor-a")
//	web := h.direct("web-1")            // a machine that hop connects to
//	alice.run("vendor-a.hop", "uname")  // ssh vendor-a.hop uname
//	alice.run("hop", "ls")              // ssh hop ls
//	l := alice.login("vendor-a")        // a session that stays open
//	h.Ops, h.Store, h.Hub               // the parts of the hop under test
//
// Each test has its own directory and ports, so tests call t.Parallel. Nothing
// reads or writes ~/.ssh. When a test fails, the logs of all its processes follow.
//
// newHopProcess runs the real program as a process of its own instead, which a
// test can kill. Ops, Store and Hub are out of reach then; withStore works in both.
package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/install"
	"github.com/reorx/hop/internal/serve"
	"github.com/reorx/hop/internal/store"
)

const (
	patience  = 20 * time.Second // for anything that should not take long
	publicURL = "https://hop.example.com"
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

// waitFor polls until ok, and fails the test if that takes too long.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(patience); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited %s in vain for %s", patience, what)
		}
	}
}

// keyPair is a key in a file, as ssh-keygen makes it.
type keyPair struct {
	ssh.Signer
	file string
}

func newKey(t *testing.T, file string) keyPair {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	block := must(ssh.MarshalPrivateKey(private, filepath.Base(file)))
	check(t, os.WriteFile(file, pem.EncodeToMemory(block), 0o600))
	signer := must(ssh.NewSignerFromKey(private))
	check(t, os.WriteFile(file+".pub", ssh.MarshalAuthorizedKey(signer.PublicKey()), 0o600))
	return keyPair{signer, file}
}

func (k keyPair) line() string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k.PublicKey())))
}

func appendLine(t *testing.T, file, line string) {
	t.Helper()
	f := must(os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600))
	defer f.Close()
	must(io.WriteString(f, line+"\n"))
}

// process is a program running in the background with its output in a file.
type process struct {
	*exec.Cmd
	log    string
	exited chan struct{}
}

// start runs a program until the test ends, and then prints its log if the test failed.
func start(t *testing.T, log string, command ...string) *process {
	t.Helper()
	out := must(os.OpenFile(log, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600))
	defer out.Close()
	p := &process{Cmd: exec.Command(command[0], command[1:]...), log: log, exited: make(chan struct{})}
	p.Stdout, p.Stderr = out, out
	check(t, p.Start())
	go func() { p.Wait(); close(p.exited) }()
	t.Cleanup(p.kill)
	return p
}

// printLogOnFailure is separate from start because a program may be restarted.
func printLogOnFailure(t *testing.T, log string) {
	t.Cleanup(func() {
		if content, err := os.ReadFile(log); err == nil && t.Failed() {
			t.Logf("%s:\n%s", filepath.Base(log), content)
		}
	})
}

func (p *process) kill() { p.Process.Kill(); <-p.exited }

// wantExitWithin is about programs that hop makes end.
func (p *process) wantExitWithin(t *testing.T, limit time.Duration) {
	t.Helper()
	select {
	case <-p.exited:
	case <-time.After(limit):
		t.Fatalf("%v has not ended within %s", p.Args, limit)
	}
}

func (p *process) hasExited() bool {
	select {
	case <-p.exited:
		return true
	default:
		return false
	}
}

func (p *process) logContains(text string) bool {
	content, _ := os.ReadFile(p.log)
	return bytes.Contains(content, []byte(text))
}

// hopServer is a hop with its people and machines.
type hopServer struct {
	*testing.T
	*serve.Server // Store, Hub and Ops; nil after newHopProcess
	dir           string
	port          int
	hostKey       keyPair

	// Only after newHopProcess.
	process   *process
	addr      string // what machines are told to connect to
	publicURL string
	http      int
	flags     []string // more of them for hop serve

	mu sync.Mutex // for known_hosts
}

func prepareHop(t *testing.T) *hopServer {
	t.Helper()
	h := &hopServer{T: t, dir: t.TempDir()}
	check(t, os.Mkdir(h.path("data"), 0o700))
	h.hostKey = newKey(t, h.path("data/host_ed25519"))
	return h
}

func newHop(t *testing.T) *hopServer {
	t.Helper()
	h := prepareHop(t)
	check(t, must(store.Create(h.path("data/hop.db"))).Close())
	h.startInProcess()
	return h
}

func (h *hopServer) startInProcess() {
	h.Helper()
	server, err := serve.Open(serve.Config{Database: h.path("data/hop.db"), HostKey: h.hostKey.file,
		Address: install.Address{Host: "hop.example.com", Port: 17300}, PublicURL: publicURL},
		serve.Listeners{SSH: must(net.Listen("tcp", "127.0.0.1:0")), HTTP: must(net.Listen("tcp", "127.0.0.1:0"))})
	check(h.T, err)
	h.Server = server
	h.setPort(server.Addr().(*net.TCPAddr).Port)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx) }()
	h.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			h.Errorf("hop: %v", err)
		}
	})
}

// newHopProcess runs hop init and hop serve.
func newHopProcess(t *testing.T) *hopServer {
	t.Helper()
	h := prepareHopProcess(t)
	h.addr, h.publicURL = h.address(), fmt.Sprintf("http://127.0.0.1:%d", h.http)
	h.startProcess()
	return h
}

func prepareHopProcess(t *testing.T) *hopServer {
	t.Helper()
	h := &hopServer{T: t, dir: t.TempDir()}
	if out, err := exec.Command(hopBinary(t), "init", "--data-dir", h.path("data")).CombinedOutput(); err != nil {
		t.Fatalf("hop init: %v\n%s", err, out)
	}
	h.hostKey = keyPair{must(ssh.ParsePrivateKey(must(os.ReadFile(h.path("data/host_ed25519"))))), h.path("data/host_ed25519")}
	h.setPort(freePort(t))
	h.http = freePort(t)
	printLogOnFailure(t, h.path("hop.log"))
	return h
}

func (h *hopServer) startProcess() {
	h.Helper()
	h.process = start(h.T, h.path("hop.log"), append([]string{hopBinary(h.T), "serve",
		"--data-dir", h.path("data"), "--listen", h.address(), "--http", fmt.Sprintf("127.0.0.1:%d", h.http),
		"--addr", h.addr, "--public-url", h.publicURL}, h.flags...)...)
	// It listens before it is ready, but says nothing until then.
	waitFor(h.T, "hop to serve", func() bool {
		if h.process.hasExited() {
			h.Fatal("hop serve has exited")
		}
		c, err := net.Dial("tcp", h.address())
		if err != nil {
			return false
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(patience))
		_, err = c.Read(make([]byte, 1))
		return err == nil
	})
}

// withStore opens the database next to the process of hop, if that has one of its own.
func (h *hopServer) withStore(use func(s *store.Store)) {
	h.Helper()
	if h.Server != nil {
		use(h.Store)
		return
	}
	s, err := store.Open(h.path("data/hop.db"))
	check(h.T, err)
	defer s.Close()
	use(s)
}

var buildHop = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "hop-e2e-")
	if err != nil {
		return "", err
	}
	builtIn = dir
	file := filepath.Join(dir, "hop")
	out, err := exec.Command("go", "build", "-o", file, "github.com/reorx/hop/cmd/hop").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("build hop: %w\n%s", err, out)
	}
	return file, nil
})

var builtIn string

func TestMain(m *testing.M) {
	code := m.Run()
	if builtIn != "" {
		os.RemoveAll(builtIn)
	}
	os.Exit(code)
}

// hopBinary is the program that HOP_E2E_BINARY names, for machines without Go,
// or else one built from the source.
func hopBinary(t *testing.T) string {
	t.Helper()
	if file := os.Getenv("HOP_E2E_BINARY"); file != "" {
		return file
	}
	file, err := buildHop()
	check(t, err)
	return file
}

func (h *hopServer) path(name string) string { return filepath.Join(h.dir, name) }
func (h *hopServer) address() string         { return "127.0.0.1:" + strconv.Itoa(h.port) }

func (h *hopServer) setPort(port int) {
	h.port = port
	h.knowHost(fmt.Sprintf("[127.0.0.1]:%d %s", port, h.hostKey.line()))
}

func (h *hopServer) knowHost(line string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	appendLine(h.T, h.path("known_hosts"), line)
}

func freePort(t *testing.T) int {
	t.Helper()
	l := must(net.Listen("tcp", "127.0.0.1:0"))
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// person is somebody with a key and the ssh configuration from the README.
type person struct {
	h    *hopServer
	id   int64
	name string
	key  keyPair
	conf string
}

// person adds an administrator to hop. Machines let them in, whenever those are made.
func (h *hopServer) person(name string) *person {
	h.Helper()
	p := h.stranger(name)
	h.withStore(func(s *store.Store) {
		p.id = made(s.AddPerson(context.Background(), name, p.key.PublicKey(), name, anAdmin, 0, time.Now())).ID
	})
	return p
}

// stranger has everything a person has, except that hop does not know them.
func (h *hopServer) stranger(name string) *person {
	h.Helper()
	p := h.userOf(name, newKey(h.T, h.path("person-"+name)))
	appendLine(h.T, h.path("authorized_keys"), p.key.line())
	return p
}

// userOf uses the key like a person would, whoever it belongs to.
func (h *hopServer) userOf(name string, key keyPair) *person {
	h.Helper()
	p := &person{h: h, name: name, key: key, conf: h.path("person-" + name + ".conf")}
	check(h.T, os.WriteFile(p.conf, fmt.Appendf(nil, `
Host hop
  HostName 127.0.0.1
  Port %d
Host *.hop
  ProxyJump hop
  User %s
Host *
  IdentityFile %s
  IdentitiesOnly yes
  IdentityAgent none
  BatchMode yes
  ConnectTimeout 15
  StrictHostKeyChecking yes
  UserKnownHostsFile %s
  GlobalKnownHostsFile /dev/null
`, h.port, must(user.Current()).Username, p.key.file, h.path("known_hosts")), 0o600))
	return p
}

type result struct {
	stdout, stderr string
	code           int
	took           time.Duration
}

// run is ssh with the person's configuration.
func (p *person) run(args ...string) result {
	p.h.Helper()
	return p.runWith("", args...)
}

func (p *person) runWith(stdin string, args ...string) result {
	p.h.Helper()
	return runProgram(p.h.T, stdin, p.ssh(args...)...)
}

func (p *person) ssh(args ...string) []string {
	return append([]string{"ssh", "-F", p.conf}, args...)
}

// runProgram runs a program to its end. Not to end in time fails the test.
func runProgram(t *testing.T, stdin string, command ...string) result {
	t.Helper()
	return runProgramFor(t, patience, stdin, command...)
}

func runProgramFor(t *testing.T, limit time.Duration, stdin string, command ...string) result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	c := exec.CommandContext(ctx, command[0], command[1:]...)
	var out, errOut bytes.Buffer
	c.Stdin, c.Stdout, c.Stderr = strings.NewReader(stdin), &out, &errOut
	c.WaitDelay = time.Second // for a child that still holds the output open
	began := time.Now()
	err := c.Run()
	r := result{out.String(), errOut.String(), c.ProcessState.ExitCode(), time.Since(began)}
	var exit *exec.ExitError
	if ctx.Err() != nil || err != nil && !errors.As(err, &exit) {
		t.Fatalf("%v: %v after %s\n%s%s", command, err, r.took, r.stdout, r.stderr)
	}
	return r
}

// login is a session that stays open, with a program that echoes lines.
type login struct {
	t      *testing.T
	to     string
	stdin  io.WriteCloser
	lines  chan string
	exited chan struct{}
}

func (p *person) login(machine string) *login {
	p.h.Helper()
	c := exec.Command("ssh", p.ssh(machine+".hop", "echo ready; exec cat")[1:]...)
	l := &login{t: p.h.T, to: machine, lines: make(chan string, 10), exited: make(chan struct{})}
	l.stdin = must(c.StdinPipe())
	stdout := must(c.StdoutPipe())
	var errOut bytes.Buffer
	c.Stderr = &errOut
	check(p.h.T, c.Start())
	go func() {
		buffer := make([]byte, 1024)
		for {
			n, err := stdout.Read(buffer)
			if err != nil {
				break
			}
			l.lines <- string(buffer[:n])
		}
		c.Wait()
		close(l.exited)
	}()
	p.h.Cleanup(func() { l.stdin.Close(); c.Process.Kill(); <-l.exited })
	if got := l.read(); got != "ready\n" {
		p.h.Fatalf("logging in to %s: got %q\n%s", machine, got, errOut.String())
	}
	return l
}

func (l *login) read() string {
	select {
	case got := <-l.lines:
		return got
	case <-l.exited:
		return "(the session has ended)"
	case <-time.After(patience):
		return "(nothing)"
	}
}

// wantAlive sends a line there and back.
func (l *login) wantAlive() {
	l.t.Helper()
	io.WriteString(l.stdin, "still there?\n")
	if got := l.read(); got != "still there?\n" {
		l.t.Errorf("the session on %s should be alive, got %q", l.to, got)
	}
}

// wantEndWithin is about sessions that somebody else ends.
func (l *login) wantEndWithin(limit time.Duration) {
	l.t.Helper()
	select {
	case <-l.exited:
	case <-time.After(limit):
		l.t.Errorf("the session on %s has not ended within %s", l.to, limit)
	}
}

// machine is a machine with its own sshd and, unless hop connects to it, the ssh
// that connects it to hop.
type machine struct {
	store.Machine
	h       *hopServer
	key     keyPair
	hostKey keyPair
	port    int
	sshd    *process
	dialer  *process
}

// machine enrolls a machine, confirms it and waits until it is online.
func (h *hopServer) machine(name string) *machine {
	h.Helper()
	m := h.offlineMachine(name)
	m.dial()
	m.waitOnline()
	return m
}

// offlineMachine is a confirmed machine with an sshd that has not connected yet.
func (h *hopServer) offlineMachine(name string) *machine {
	h.Helper()
	m := h.newMachine(name)
	m.invite()
	m.enroll()
	m.confirm()
	m.startSSHD()
	return m
}

// newMachine only has its keys.
func (h *hopServer) newMachine(name string) *machine {
	h.Helper()
	m := &machine{h: h, key: newKey(h.T, h.path("machine-"+name)), hostKey: newKey(h.T, h.path("sshd-"+name))}
	m.Name = name
	h.knowHost(name + ".hop " + m.hostKey.line())
	printLogOnFailure(h.T, h.path("sshd-"+name+".log"))
	printLogOnFailure(h.T, h.path("dial-"+name+".log"))
	return m
}

func (m *machine) invite() {
	m.h.Helper()
	m.h.withStore(func(s *store.Store) {
		m.Machine = made(s.Invite(context.Background(), store.Invitation{Name: m.Name, LoginUser: must(user.Current()).Username,
			CodeHash: "code of " + m.Name, CodeExpiresAt: time.Now().Add(time.Hour)}, 0, time.Now()))
	})
}

func (m *machine) enroll() {
	m.h.Helper()
	m.h.withStore(func(s *store.Store) {
		m.Machine = must(s.Enroll(context.Background(), store.Enrollment{CodeHash: "code of " + m.Name,
			Key: m.key.PublicKey(), HostKeys: []ssh.PublicKey{m.hostKey.PublicKey()}}, time.Now()))
	})
}

func (m *machine) confirm() {
	m.h.Helper()
	m.h.withStore(func(s *store.Store) { must(s.Confirm(context.Background(), m.ID, 0, time.Now())) })
}

// startSSHD starts the machine's sshd, on the port it had before if any.
func (m *machine) startSSHD(options ...string) {
	m.h.Helper()
	const sshd = "/usr/sbin/sshd"
	if sshdVersion() >= 908 && !slices.ContainsFunc(options, func(o string) bool { return strings.HasPrefix(o, "PerSourcePenalties") }) {
		// Every login comes from 127.0.0.1, so a few failures would lock out the rest of the test.
		options = append(options, "PerSourcePenalties no")
	}
	conf := m.h.path("sshd-" + m.Name + ".conf")
	for range 5 {
		if m.port == 0 {
			m.port = freePort(m.h.T)
		}
		check(m.h.T, os.WriteFile(conf, fmt.Appendf(nil, `
Port %d
ListenAddress 127.0.0.1
HostKey %s
PidFile none
AuthorizedKeysFile %s
StrictModes no
UsePAM no
PermitUserRC no
PasswordAuthentication no
MaxStartups 100
Subsystem sftp internal-sftp
%s
`, m.port, m.hostKey.file, m.h.path("authorized_keys"), strings.Join(options, "\n")), 0o600))
		log := m.h.path("sshd-" + m.Name + ".log")
		os.Remove(log)
		m.sshd = start(m.h.T, log, sshd, "-D", "-e", "-f", conf)
		waitFor(m.h.T, "sshd to start", func() bool { return m.sshd.logContains("Server listening") || m.sshd.hasExited() })
		if !m.sshd.hasExited() {
			return
		}
		m.port = 0 // somebody took it in the meantime
	}
	m.h.Fatal("sshd does not start")
}

// sshdVersion is 908 for OpenSSH 9.8.
var sshdVersion = sync.OnceValue(func() int {
	out, _ := exec.Command("/usr/sbin/sshd", "-V").CombinedOutput() // old ones print it as part of an error
	v := regexp.MustCompile(`OpenSSH_(\d+)\.(\d+)`).FindSubmatch(out)
	if v == nil {
		return 0
	}
	return must(strconv.Atoi(string(v[1])))*100 + must(strconv.Atoi(string(v[2])))
})

// dial connects the machine to hop, with the command that is installed on real ones.
func (m *machine) dial() {
	m.h.Helper()
	m.dialer = start(m.h.T, m.h.path("dial-"+m.Name+".log"), install.Dial{
		KeyFile: m.key.file, KnownHosts: m.h.path("known_hosts"), Host: "127.0.0.1", Port: m.h.port,
		SSHD: "127.0.0.1:" + strconv.Itoa(m.port),
	}.Command()...)
}

func (m *machine) waitOnline() {
	m.h.Helper()
	waitFor(m.h.T, m.Name+" to come online", func() bool { return m.lastPresence().ID != 0 && m.lastPresence().OfflineAt == nil })
}

// lastPresence is the zero Presence if the machine never was online.
func (m *machine) lastPresence() (last store.Presence) {
	m.h.withStore(func(s *store.Store) {
		if all := must(s.Presence(context.Background(), m.ID)); len(all) > 0 {
			last = all[len(all)-1]
		}
	})
	return last
}

// sessions lists the logins to the machine, oldest first.
func (m *machine) sessions() (all []store.Session) {
	m.h.withStore(func(s *store.Store) { all = must(s.Sessions(context.Background(), m.ID)) })
	return all
}

// events counts what happened, by kind.
func (h *hopServer) events() map[string]int {
	count := map[string]int{}
	h.withStore(func(s *store.Store) {
		for _, e := range must(s.Events(context.Background(), store.EventFilter{})) {
			count[e.Kind]++
		}
	})
	return count
}

func (m *machine) status() hub.Status { return m.h.Hub.Status(m.ID) }

// freeze stops the machine's ssh without closing anything, like a network that
// has gone away: hop gets no answer and no end either.
func (m *machine) freeze() { m.dialer.Process.Signal(syscall.SIGSTOP) }
func (m *machine) thaw()   { m.dialer.Process.Signal(syscall.SIGCONT) }
