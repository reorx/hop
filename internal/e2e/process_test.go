package e2e

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/store"
)

// After a crash nothing may look as if it went on.
func TestCrash(t *testing.T) {
	t.Parallel()
	h := newHopProcess(t)
	alice, m := h.person("alice"), h.machine("vendor-a")
	l := alice.login("vendor-a")

	h.process.kill()
	l.wantEndWithin(patience)
	m.dialer.wantExitWithin(t, patience) // systemd would start it again
	if m.lastPresence().OfflineAt != nil || m.sessions()[0].EndedAt != nil {
		t.Fatal("hop had time to clean up, so this tests nothing")
	}

	h.startProcess()
	before, session := m.lastPresence(), m.sessions()[0]
	if before.OfflineAt == nil || before.Reason != store.ReasonServerStop || before.OfflineAt.Before(before.OnlineAt) || before.OfflineAt.After(time.Now()) {
		t.Errorf("%+v", before)
	}
	if session.EndedAt == nil || session.Reason != store.ReasonServerStop {
		t.Errorf("%+v", session)
	}
	alice.run("vendor-a.hop", "true").wantRefused(t, "before it connects again", "vendor-a is offline since")

	m.dial()
	m.waitOnline()
	alice.login("vendor-a").wantAlive()
	if e := h.events(); e[store.EventStarted] != 2 || e[store.EventStopped] != 0 {
		t.Errorf("%v", e)
	}
}

func TestStoppingRecordsTheEnd(t *testing.T) {
	t.Parallel()
	h := newHopProcess(t)
	alice, m := h.person("alice"), h.machine("vendor-a")
	l := alice.login("vendor-a")

	h.process.Process.Signal(syscall.SIGTERM)
	h.process.wantExitWithin(t, 5*time.Second)
	if code := h.process.ProcessState.ExitCode(); code != 0 {
		t.Errorf("exit code %d", code)
	}
	l.wantEndWithin(patience)
	m.dialer.wantExitWithin(t, patience)
	if p := m.lastPresence(); p.OfflineAt == nil || p.Reason != store.ReasonServerStop {
		t.Errorf("%+v", p)
	}
	if s := m.sessions()[0]; s.EndedAt == nil || s.Reason != store.ReasonServerStop || s.BytesDown == 0 {
		t.Errorf("%+v", s)
	}
	if e := h.events(); e[store.EventStarted] != 1 || e[store.EventStopped] != 1 {
		t.Errorf("%v", e)
	}
}

// One hundred machines online, ten people logged in at the same time.
func TestMemoryWithAHundredMachines(t *testing.T) {
	t.Parallel()
	const machines, logins, limitMB = 100, 10, 100
	h := newHopProcess(t)
	empty := h.memory()
	real := h.machine("real") // its sshd serves all of them
	names := make([]string, machines)
	keys := make([]keyPair, machines)
	for i := range names {
		m := h.newMachine(fmt.Sprintf("load-%03d", i))
		names[i], keys[i] = m.Name, m.key
		m.hostKey = real.hostKey
		h.knowHost(m.Name + ".hop " + m.hostKey.line())
		m.invite()
		m.enroll()
		m.confirm()
	}
	var checked atomic.Int32
	next := make(chan keyPair)
	var dialers sync.WaitGroup
	for range 8 { // hop lets no more than 10 at a time from one address prove who they are
		dialers.Go(func() {
			for key := range next {
				h.simulateMachine(key, real.port, &checked)
			}
		})
	}
	for _, key := range keys {
		next <- key
	}
	close(next)
	dialers.Wait()
	waitFor(t, "hop to look at every sshd", func() bool { return checked.Load() >= machines })
	online := h.memory()

	alice := h.person("alice")
	var people sync.WaitGroup
	for i := range logins {
		people.Go(func() {
			if r := alice.run(names[i*9]+".hop", "head -c 20000000 /dev/zero"); len(r.stdout) != 20_000_000 || r.code != 0 {
				t.Errorf("%s: %d bytes, exit code %d, %s", names[i*9], len(r.stdout), r.code, r.stderr)
			}
		})
	}
	people.Wait()
	busy := h.memory()
	h.withStore(func(s *store.Store) {
		if left := must(s.LastOffline(t.Context())); len(left) != 0 {
			t.Errorf("%d machines have gone offline", len(left))
		}
	})
	t.Logf("%s: hop takes %.0f MB when nothing is connected, %.0f MB with %d machines, %.0f MB after %d people copied 20 MB each at the same time; at most %.0f MB",
		runtime.GOOS, empty.now, online.now, machines+1, busy.now, logins, busy.peak)
	if busy.peak > limitMB {
		t.Errorf("hop should not need more than %d MB", limitMB)
	}
}

// simulateMachine connects like ssh -R does, without a process for each machine.
func (h *hopServer) simulateMachine(key ssh.Signer, sshdPort int, checked *atomic.Int32) {
	c, err := net.Dial("tcp", h.address())
	if err != nil {
		h.Error(err)
		return
	}
	h.Cleanup(func() { c.Close() })
	conn, chans, reqs, err := ssh.NewClientConn(c, h.address(), &ssh.ClientConfig{
		User: "machine", Auth: []ssh.AuthMethod{ssh.PublicKeys(key)}, HostKeyCallback: ssh.FixedHostKey(h.hostKey.PublicKey()),
	})
	if err != nil {
		h.Error(err)
		return
	}
	go ssh.DiscardRequests(reqs)
	go func() {
		for c := range chans {
			go serveChannel(c, sshdPort, checked)
		}
	}()
	forward := ssh.Marshal(struct {
		Address string
		Port    uint32
	}{"localhost", 22})
	if ok, _, err := conn.SendRequest("tcpip-forward", true, forward); err != nil || !ok {
		h.Errorf("the forward was refused: %v", err)
	}
}

func serveChannel(c ssh.NewChannel, sshdPort int, checked *atomic.Int32) {
	sshd, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(sshdPort))
	if err != nil {
		c.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	defer sshd.Close()
	channel, reqs, err := c.Accept()
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	go func() { io.Copy(sshd, channel); sshd.(*net.TCPConn).CloseWrite() }()
	io.Copy(channel, sshd)
	channel.Close()
	checked.Add(1)
}

type megabytes struct{ now, peak float64 }

// memory is what the process of hop takes. Only Linux knows the peak; elsewhere
// it is what it takes now.
func (h *hopServer) memory() (m megabytes) {
	h.Helper()
	pid := strconv.Itoa(h.process.Process.Pid)
	m.now = must(strconv.ParseFloat(strings.TrimSpace(string(must(exec.Command("ps", "-o", "rss=", "-p", pid).Output()))), 64)) / 1024
	m.peak = m.now
	if status, err := os.ReadFile("/proc/" + pid + "/status"); err == nil {
		m.peak = must(strconv.ParseFloat(string(regexp.MustCompile(`VmHWM:\s+(\d+) kB`).FindSubmatch(status)[1]), 64)) / 1024
	}
	return m
}

// Someone opens connections and says nothing, until all places for connections
// that have not proved who they are are taken. One address only gets a tenth of
// them, and only Linux lets a program call from more than one local address.
func TestMachinesGetInDuringAFlood(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("needs more local addresses than 127.0.0.1; internal/sshd tests it with made-up ones")
	}
	h := newHop(t)
	alice, m := h.person("alice"), h.offlineMachine("vendor-a")
	var silent []net.Conn
	for i := range 100 {
		from := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 1, byte(1+i/10))}}
		c := must(from.Dial("tcp", h.address()))
		defer c.Close()
		must(c.Read(make([]byte, 1))) // hop says something, so it has a place
		silent = append(silent, c)
	}
	m.dial()
	m.waitOnline()
	alice.login("vendor-a").wantAlive()

	open := 0
	for _, c := range silent {
		c.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
		if _, err := io.Copy(io.Discard, c); err != nil { // the time is up, so it is not closed
			open++
		}
	}
	if open != 99 {
		t.Errorf("%d silent connections are left; only the oldest should have made room", open)
	}
}
