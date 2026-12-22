package e2e

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/reorx/hop/internal/names"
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
