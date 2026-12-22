package e2e

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/store"
)

func (r result) wantRefused(t *testing.T, what, says string) {
	t.Helper()
	if r.code == 0 || r.stdout != "" || !r.explains(says) {
		t.Errorf("%s: want %q, got %+v", what, says, r)
	}
}

// explains tells whether ssh showed the text. Its lines end with \r\n.
func (r result) explains(text string) bool {
	return strings.Contains(strings.ReplaceAll(r.stderr, "\r\n", "\n"), text)
}

// Whatever the reason is, it has to reach the person through the real ssh.
func TestReasonsThatSSHShows(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice := h.person("alice")

	h.newMachine("invited").invite()
	pending := h.newMachine("pending")
	pending.invite()
	pending.enroll()
	revoked := h.offlineMachine("revoked")
	check(t, h.Store.Revoke(context.Background(), revoked.ID, 0, time.Now()))
	never := h.offlineMachine("never")
	silent := h.machine("silent")
	silent.sshd.kill()
	gone := h.machine("gone")
	gone.dialer.kill()
	waitFor(t, "gone to go offline", func() bool { return gone.lastPresence().OfflineAt != nil })
	h.machine("vendor-a")

	const minute = "2006-01-02 15:04"
	for host, says := range map[string]string{
		"vendor-x": "vendor-x is not a known machine",
		"invited":  "invited has not been enrolled yet",
		"pending":  "pending is waiting for confirmation",
		"revoked":  "revoked has been revoked",
		"never":    "never is offline since " + must(h.Store.MachineByID(context.Background(), never.ID)).ConfirmedAt.Local().Format(minute),
		"gone":     "gone is offline since " + gone.lastPresence().OfflineAt.Local().Format(minute),
		"silent":   "silent is connected but its sshd is not responding",
	} {
		alice.run(host+".hop", "true").wantRefused(t, host, says+"\n")
	}
	const only22 = "only port 22 is available, use ssh -L for other ports"
	alice.run("-p", "80", "vendor-a.hop", "true").wantRefused(t, "another port", only22)
	alice.run("-W", "example.com:22", "hop").wantRefused(t, "a host elsewhere", "example.com is not a known machine")
}

// It takes hop up to 30 seconds to find out that a machine has lost its network.
func TestMachineThatDoesNotAnswer(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, m := h.person("alice"), h.machine("vendor-a")
	m.freeze()
	alice.run("vendor-a.hop", "true").wantRefused(t, "no answer", "vendor-a did not answer in time\n")
}

func TestUnknownKeyIsRefused(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	h.machine("vendor-a")
	mallory := h.stranger("mallory") // vendor-a would let this key in
	mallory.run("hop", "ls").wantRefused(t, "command", "Permission denied")
	mallory.run("vendor-a.hop", "true").wantRefused(t, "login", "Permission denied")
	mallory.run("machine@hop", "ls").wantRefused(t, "as a machine", "Permission denied")

	alice := h.person("alice")
	alice.run("machine@hop", "ls").wantRefused(t, "a person as a machine", "Permission denied")
	alice.run("-N", "-o", "ExitOnForwardFailure=yes", "-R", "22:127.0.0.1:1", "hop").wantRefused(t, "a person offering a port", "remote port forwarding failed for listen port 22")
}

// vendor-b is a confirmed machine that is not connected, so what refuses it is
// what it tries to do.
func TestWhatAMachineKeyCannotDo(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	h.machine("vendor-a")
	b := h.offlineMachine("vendor-b")
	thief := h.userOf("thief", b.key)

	thief.run("machine@hop", "ls").wantRefused(t, "a command", "machines cannot open connections through hop")
	thief.run("hop", "ls").wantRefused(t, "a command as a person", "Permission denied")
	thief.run("-W", "vendor-a:22", "machine@hop").wantRefused(t, "another machine", "machines cannot open connections through hop")
	thief.run("vendor-a.hop", "true").wantRefused(t, "another machine as a person", "Permission denied")
	thief.run("-N", "-o", "ExitOnForwardFailure=yes", "-R", "8787:127.0.0.1:1", "machine@hop").wantRefused(t, "another port", "remote port forwarding failed for listen port 8787")
	thief.run("-N", "-o", "ExitOnForwardFailure=yes", "-R", "0:127.0.0.1:1", "machine@hop").wantRefused(t, "any port", "remote port forwarding failed for listen port 0")

	local := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	printLogOnFailure(t, h.path("thief.log"))
	forward := start(t, h.path("thief.log"), thief.ssh("-N", "-R", "22:127.0.0.1:1", "-L", local+":vendor-a:22", "machine@hop")...)
	var c net.Conn
	waitFor(t, "ssh -L to listen", func() (ok bool) {
		var err error
		c, err = net.DialTimeout("tcp", local, time.Second)
		return err == nil
	})
	if got, _ := io.ReadAll(c); len(got) != 0 {
		t.Errorf("a machine has reached another one, which said %q", got)
	}
	forward.kill()
	waitFor(t, "the forward to end", func() bool { return b.lastPresence().OfflineAt != nil })

	b.dial()
	b.waitOnline()
	if r := h.person("alice").run("vendor-b.hop", "echo in"); r.stdout != "in\n" {
		t.Errorf("the key itself should work: %+v", r)
	}
}

func TestOnlyConfirmedMachinesCanConnect(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, m := h.person("alice"), h.newMachine("vendor-a")
	m.startSSHD()
	refused := func(when string) {
		t.Helper()
		m.dial()
		m.dialer.wantExitWithin(t, patience)
		if !m.dialer.logContains("Permission denied") {
			t.Errorf("%s: the machine should not get in", when)
		}
	}
	refused("not known at all")
	m.invite()
	m.enroll()
	refused("waiting for confirmation")
	m.confirm()
	m.dial()
	m.waitOnline()
	if r := alice.run("vendor-a.hop", "echo in"); r.stdout != "in\n" {
		t.Errorf("%+v", r)
	}
}

func TestSecondConnectionWithTheSameKey(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, m := h.person("alice"), h.machine("vendor-a")
	l, first := alice.login("vendor-a"), m.dialer
	m.dial()
	m.dialer.wantExitWithin(t, patience)
	if !m.dialer.logContains("remote port forwarding failed for listen port 22") {
		t.Error("the second connection should not get the port")
	}
	l.wantAlive()
	if r := alice.run("vendor-a.hop", "echo in"); r.stdout != "in\n" || first.hasExited() {
		t.Errorf("the first connection should go on: %+v", r)
	}
	if n := h.events()[store.EventKeyReused]; n != 1 {
		t.Errorf("%d events about the reused key, want 1", n)
	}
}

// ssh itself notices that a machine is not the one it was. hop only reports it.
func TestChangedHostKey(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, m := h.person("alice"), h.offlineMachine("vendor-a")
	m.sshd.kill()
	m.hostKey = newKey(t, h.path("another"))
	m.startSSHD()
	m.dial()
	m.waitOnline()
	alice.run("vendor-a.hop", "true").wantRefused(t, "another host key", "HOST IDENTIFICATION HAS CHANGED")
	if s, err := h.Hub.Check(context.Background(), m.ID); err != nil || s.Check == nil || !s.Check.OK || s.Check.HostKeyOK {
		t.Errorf("%+v, %v", s, err)
	}
}
