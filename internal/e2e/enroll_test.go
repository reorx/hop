package e2e

import (
	"fmt"
	"io"
	"net/http"
	"os/user"
	"strings"
	"testing"

	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/store"
)

// enrollWith is what the install script does, with the same ssh.
func (h *hopServer) enrollWith(key keyPair, command, report string) result {
	h.Helper()
	return runProgram(h.T, report, "ssh", "-F", "/dev/null", "-T", "-i", key.file, "-p", fmt.Sprint(h.port),
		"-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "LogLevel=ERROR",
		"-o", "UserKnownHostsFile="+h.path("known_hosts"), "-o", "GlobalKnownHostsFile=/dev/null", "enroll@127.0.0.1", command)
}

func (m *machine) report() string {
	return "hostname edge-node-01\nos Debian 12\narch x86_64\nhost-key " + m.hostKey.line() + "\n"
}

// inviteCode makes an invitation like a person would, and returns its code.
func (p *person) inviteCode(args ...string) string {
	p.h.Helper()
	r := p.run(append([]string{"hop", "invite"}, args...)...)
	_, code, ok := strings.Cut(r.stdout, "/install.sh | bash -s -- ")
	if r.code != 0 || !ok {
		p.h.Fatalf("invite %v: %+v", args, r)
	}
	code, _, _ = strings.Cut(code, "\n")
	return code
}

func TestEnrollOverSSH(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, m := h.person("alice"), h.newMachine("vendor-b")
	code := alice.inviteCode("vendor-b", "--user", "ubuntu")

	r := h.enrollWith(m.key, code, m.report())
	want := fmt.Sprintf("name vendor-b\nuser ubuntu\ncheck %s\nkey %s hop:alice\n", names.CheckCode(m.key.PublicKey()), alice.key.line())
	if r.code != 0 || r.stdout != want {
		t.Fatalf("%+v", r)
	}
	if r := h.enrollWith(newKey(t, h.path("other")), code, m.report()); r.code != 3 || r.stdout != "" {
		t.Errorf("another key with the same code: %+v", r)
	}
	if r := h.enrollWith(m.key, "keys", ""); r.code != 0 || r.stdout != fmt.Sprintf("name vendor-b\nuser ubuntu\nkey %s hop:alice\n", alice.key.line()) {
		t.Errorf("keys: %+v", r)
	}
	if r := alice.run("hop", "confirm", "vendor-b", names.CheckCode(m.key.PublicKey())); r.code != 0 {
		t.Fatalf("confirm: %+v", r)
	}
	m.startSSHD()
	m.dial()
	waitFor(t, "vendor-b to come online", func() bool { return strings.Contains(alice.run("hop", "ls").stdout, "可以登录") })
}

// The invitation is for root, but the one at the machine has no root permissions. The
// script asks and then enrolls again.
func TestEnrollAsAnotherUserOverSSH(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, m := h.person("alice"), h.newMachine("vendor-b")
	code := alice.inviteCode("vendor-b")
	me := must(user.Current()).Username // that sshd lets in
	report := m.report() + "user " + me + "\nstartup manual\n"

	if r := h.enrollWith(m.key, code, report); r.code != 6 || r.stdout != "name vendor-b\nuser root\n" {
		t.Fatalf("without having agreed: %+v", r)
	}
	if got := h.events(); got[store.EventEnrolled] != 0 {
		t.Errorf("recorded %v", got)
	}
	r := h.enrollWith(m.key, code, report+"instead-of root\n")
	want := fmt.Sprintf("name vendor-b\nuser %s\ncheck %s\nkey %s hop:alice\n", me, names.CheckCode(m.key.PublicKey()), alice.key.line())
	if r.code != 0 || r.stdout != want {
		t.Fatalf("after having agreed: %+v", r)
	}
	enrolled := must(h.Store.Events(t.Context(), store.EventFilter{Kinds: []string{store.EventEnrolled}}))
	if len(enrolled) != 1 || enrolled[0].Detail["user"] != me || enrolled[0].Detail["startup"] != "manual" || enrolled[0].Detail["instead_of"] != "root" {
		t.Errorf("recorded %+v", enrolled)
	}
	if r := h.enrollWith(m.key, "keys", "startup cron\n"); r.code != 0 {
		t.Errorf("keys: %+v", r)
	}
	if now := must(h.Store.MachineByName(t.Context(), "vendor-b")); now.LoginUser != me || now.Startup != store.StartupCron {
		t.Errorf("%+v", now)
	}

	if r := alice.run("hop", "confirm", "vendor-b", names.CheckCode(m.key.PublicKey())); r.code != 0 {
		t.Fatalf("confirm: %+v", r)
	}
	m.startSSHD()
	m.dial()
	waitFor(t, "vendor-b to come online", func() bool { return strings.Contains(alice.run("hop", "ls").stdout, "可以登录") })
	if r := alice.run(me+"@vendor-b.hop", "echo", "hello"); r.code != 0 || r.stdout != "hello\n" {
		t.Errorf("logging in: %+v", r)
	}
}

func TestScriptIsServed(t *testing.T) {
	t.Parallel()
	h := newHopProcess(t)
	r, err := http.Get(h.publicURL + "/install.sh")
	check(t, err)
	defer r.Body.Close()
	script := string(must(io.ReadAll(r.Body)))
	for _, want := range []string{"hop_host='127.0.0.1'\n", fmt.Sprintf("hop_port=%d\n", h.port), h.hostKey.line()} {
		if !strings.Contains(script, want) {
			t.Errorf("the script has no %q", want)
		}
	}
}
