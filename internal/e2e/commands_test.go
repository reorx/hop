package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// These tests give commands with ssh hop. What the commands say in every case is
// in the golden files of internal/cli.

const atOnce = time.Second // the limit for disconnecting

func (r result) want(t *testing.T, code int, says string) result {
	t.Helper()
	if r.code != code || !strings.Contains(r.stdout+r.stderr, says) {
		t.Errorf("exit code %d, want %d and %q\nstdout: %s\nstderr: %s", r.code, code, says, r.stdout, r.stderr)
	}
	return r
}

var inviteCode = regexp.MustCompile(`bash -s -- (\S+)`)

// wantRefused checks that hop turns the machine's ssh away.
func (m *machine) wantRefused() {
	m.h.Helper()
	m.dial()
	waitFor(m.h.T, "hop to turn "+m.Name+" away", m.dialer.hasExited)
	if s := m.status(); s.State != hub.StateOffline {
		m.h.Errorf("%s is %s", m.Name, s.State)
	}
}

func TestFromInviteToLogin(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice := h.person("alice")
	alice.run("hop").want(t, 0, "还没有机器")

	m := h.newMachine("vendor-b")
	m.startSSHD()
	enroll := func(code string) (ops.EnrollResult, error) { // the ssh side of this is tested with enroll itself
		return h.Ops.Enroll(context.Background(), ops.EnrollRequest{Code: code, Key: m.key.PublicKey(), RemoteIP: "192.0.2.1", HostKeys: []string{m.hostKey.line()}})
	}
	invite := func() string {
		r := alice.run("hop", "invite", "vendor-b", "--until", "2999-12-31", "--note", "机房 3 楼 --json").want(t, 0, "24 小时内有效")
		return inviteCode.FindStringSubmatch(r.stdout)[1]
	}
	first, second := invite(), invite()
	if _, err := enroll(first); !errors.Is(err, ops.ErrInvalidCode) {
		t.Errorf("the replaced code: %v", err)
	}
	enrolled, err := enroll(second)
	check(t, err)
	m.Machine = must(h.Store.MachineByName(context.Background(), "vendor-b"))
	if m.Note != "机房 3 楼 --json" {
		t.Errorf("the note arrived as %q", m.Note)
	}
	m.wantRefused()

	alice.run("hop", "confirm", "vendor-b", "AAAA-AAAA-AAAA-AAAA").want(t, 1, "对不上")
	m.wantRefused()
	spoken := strings.ToLower(strings.ReplaceAll(enrolled.CheckCode, "-", ""))
	alice.run("hop", "confirm", "Vendor-B.hop", spoken).want(t, 0, "已放行 vendor-b")
	m.dial()
	m.waitOnline()

	// Only what known-hosts gives is known about the machine now.
	hosts := h.path("fetched_hosts")
	check(t, os.WriteFile(hosts, []byte(alice.run("hop", "known-hosts").stdout), 0o600))
	alice.run("-o", "UserKnownHostsFile="+h.path("known_hosts.none")+" "+hosts, "-o", "ProxyCommand="+strings.Join(alice.ssh("-W", "%h:%p", "hop"), " "),
		"vendor-b.hop", "echo it works").want(t, 0, "it works")
}

func TestRefusedMachineStaysOut(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, other := h.person("alice"), h.machine("vendor-a")
	m := h.newMachine("vendor-b")
	r := alice.run("hop", "invite", "vendor-b").want(t, 0, "")
	enrolled, err := h.Ops.Enroll(context.Background(), ops.EnrollRequest{Code: inviteCode.FindStringSubmatch(r.stdout)[1], Key: m.key.PublicKey(), HostKeys: []string{m.hostKey.line()}})
	check(t, err)
	m.Machine = must(h.Store.MachineByName(context.Background(), "vendor-b"))
	alice.run("hop", "refuse", "vendor-b").want(t, 0, "已拒绝 vendor-b")
	alice.run("hop", "confirm", "vendor-b", enrolled.CheckCode).want(t, 1, "已经吊销")
	m.wantRefused()
	if s := other.status(); s.State == hub.StateOffline {
		t.Error("vendor-a was disconnected")
	}
}

func TestKickEndsOnlyTheLogins(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, bob := h.person("alice"), h.person("bob")
	a, b := h.machine("vendor-a"), h.machine("vendor-b")
	kicked := []*login{alice.login(a.Name), bob.login(a.Name)}
	other := bob.login(b.Name)
	since := a.status().Since

	alice.run("hop", "kick", "vendor-a").want(t, 0, "2 个登录")
	for _, l := range kicked {
		l.wantEndWithin(atOnce)
	}
	other.wantAlive()
	if s := a.status(); s.State == hub.StateOffline || !s.Since.Equal(since) {
		t.Errorf("vendor-a did not stay connected: %+v", s)
	}
	bob.login(a.Name).wantAlive()
}

func TestRevokeDisconnectsOneMachine(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, bob := h.person("alice"), h.person("bob")
	a, b := h.machine("vendor-a"), h.machine("vendor-b")
	ended, other := bob.login(a.Name), bob.login(b.Name)

	alice.run("hop", "revoke", "vendor-a").want(t, 0, "已吊销 vendor-a")
	ended.wantEndWithin(atOnce)
	select {
	case <-a.dialer.exited:
	case <-time.After(atOnce):
		t.Error("the machine is still connected")
	}
	other.wantAlive()
	a.wantRefused()
	alice.run("vendor-a.hop", "true").want(t, 255, "vendor-a")
	alice.run("hop", "ls", "--all").want(t, 0, "已吊销")
}

func TestExpiryDisconnectsOneMachine(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice := h.person("alice")
	a, b := h.machine("vendor-a"), h.machine("vendor-b")
	ended, other := alice.login(a.Name), alice.login(b.Name)

	// The command only knows days. A change to another machine makes hop look
	// again at what expires next.
	at := time.Now().Add(3 * time.Second)
	must(h.Store.UpdateMachine(context.Background(), a.ID, store.MachineUpdate{ExpiresAt: &at}, 0, time.Now()))
	alice.run("hop", "set", "vendor-b", "--until", "2999-12-31").want(t, 0, "2999-12-31")
	ended.wantAlive()
	ended.wantEndWithin(time.Until(at) + atOnce)
	if early := time.Until(at); early > 0 {
		t.Errorf("disconnected %s early", early)
	}
	select {
	case <-a.dialer.exited:
	case <-time.After(time.Until(at) + atOnce):
		t.Error("the machine is still connected")
	}
	other.wantAlive()
	a.wantRefused()
	alice.run("hop", "log", "vendor-a").want(t, 0, "到期，自动吊销")
}

func TestPeopleComeAndGo(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, bob := h.person("alice"), h.stranger("bob")
	m := h.machine("vendor-a")
	bob.run("hop", "ls").want(t, 255, "Permission denied")

	private := string(must(os.ReadFile(bob.key.file)))
	r := alice.runWith(private, "hop", "person", "add", "bob").want(t, 1, "私钥")
	if secret := strings.Split(private, "\n")[2]; strings.Contains(r.stdout+r.stderr, secret) {
		t.Error("a part of the private key came back")
	}
	bob.run("hop", "ls").want(t, 255, "Permission denied")

	alice.runWith(bob.key.line(), "hop", "person", "add", "bob").want(t, 0, "已加入成员 bob")
	bob.run("hop", "ls").want(t, 0, "还没有开放给你的机器")
	bob.run("vendor-a.hop", "true").wantRefused(t, "without access", "vendor-a"+noAccess)
	alice.run("hop", "grant", "bob", "--machine", "vendor-a").want(t, 0, "已给 bob 开放 vendor-a")
	bob.run("hop", "ls").want(t, 0, "vendor-a")
	bobs, alices := bob.login(m.Name), alice.login(m.Name)
	alice.run("hop", "person", "rm", "bob").want(t, 0, "断开了 1 个正在进行的登录")
	bobs.wantEndWithin(atOnce)
	alices.wantAlive()
	bob.run("hop", "ls").want(t, 255, "Permission denied")
	alice.run("hop", "person", "rm", "alice").want(t, 1, "不能移除自己")
	alice.run("hop", "ls").want(t, 0, "vendor-a")
}

func TestOutputInATerminal(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice := h.person("alice")
	h.machine("vendor-a")
	for _, command := range [][]string{{"-tt", "hop"}, {"-tt", "hop", "ls"}, {"-tt", "hop", "show", "nobody"}, {"-tt", "hop", "ls", "--json"}} {
		r := alice.run(command...)
		out := r.stdout + r.stderr // ssh adds a line of its own to stderr, which ends the same way
		if n := strings.Count(out, "\n"); n < 2 || strings.Count(out, "\r\n") != n || strings.Contains(out, "\r\r") {
			t.Errorf("%v: line breaks are wrong in %q", command, out)
		}
	}
	for _, command := range [][]string{{"hop", "ls"}, {"-T", "hop"}} {
		if out := alice.run(command...).stdout; strings.Contains(out, "\r") {
			t.Errorf("%v: carriage returns without a terminal: %q", command, out)
		}
	}
}

func TestJSONForOtherPrograms(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice := h.person("alice")
	h.machine("vendor-a")
	for _, command := range []string{"ls", "show vendor-a", "log", "person ls", "show nobody", "ls --nonsense"} {
		if r := alice.run("hop", command, "--json"); !json.Valid([]byte(r.stdout)) {
			t.Errorf("%s: %q", command, r.stdout)
		}
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	jq := func(command, filter string) string {
		t.Helper()
		script := `"$@" | jq -r '` + filter + `'`
		return runProgram(t, "", append([]string{"sh", "-c", script, "sh"}, alice.ssh("hop", command)...)...).want(t, 0, "").stdout
	}
	if got := jq("ls --json", ".machines[] | .name, .mode"); got != "vendor-a\ndial\n" {
		t.Errorf("jq read %q", got)
	}
	if got := jq("show vendor-a --json", "(now - (.machine.since | fromdate)) < 60"); got != "true\n" {
		t.Errorf("jq read the time as %q", got)
	}
}
