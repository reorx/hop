package e2e

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// eitherWay runs a test with vendor-a connecting to hop, and with hop connecting to it.
func eitherWay(t *testing.T, test func(t *testing.T, h *hopServer)) {
	t.Parallel()
	for way, add := range map[string]func(*hopServer, string) *machine{"dials in": (*hopServer).machine, "direct": (*hopServer).direct} {
		t.Run(way, func(t *testing.T) {
			t.Parallel()
			h := newHop(t)
			add(h, "vendor-a")
			test(t, h)
		})
	}
}

func TestLoginByName(t *testing.T) {
	eitherWay(t, func(t *testing.T, h *hopServer) {
		alice := h.person("alice")
		h.machine("vendor-b")
		if r := alice.runWith("input", "vendor-a.hop", "cat; echo on stderr >&2; exit 7"); r.stdout != "input" || !strings.Contains(r.stderr, "on stderr") || r.code != 7 {
			t.Errorf("%+v", r)
		}
		// Which machine it is shows in its host key, which ssh has compared.
		if r := alice.run("vendor-b.hop", "echo b"); r.stdout != "b\n" || r.code != 0 {
			t.Errorf("%+v", r)
		}
	})
}

func TestCopyingFiles(t *testing.T) { eitherWay(t, copyFiles) }

func copyFiles(t *testing.T, h *hopServer) {
	alice := h.person("alice")
	content := make([]byte, 5_000_000)
	rand.Read(content)
	check(t, os.WriteFile(h.path("original"), content, 0o600))
	want := func(copied string) {
		t.Helper()
		if !bytes.Equal(must(os.ReadFile(h.path(copied))), content) {
			t.Errorf("%s differs", copied)
		}
	}
	program := func(command ...string) {
		t.Helper()
		if r := runProgram(t, "", command...); r.code != 0 {
			t.Fatalf("%v: %+v", command, r)
		}
	}
	program("scp", "-q", "-F", alice.conf, h.path("original"), "vendor-a.hop:"+h.path("up"))
	want("up")
	program("scp", "-q", "-F", alice.conf, "vendor-a.hop:"+h.path("up"), h.path("down"))
	want("down")
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Fatal("this test needs rsync")
	}
	program("rsync", "-a", "-e", "ssh -F "+alice.conf, h.path("original"), "vendor-a.hop:"+h.path("synced"))
	want("synced")
}

func TestForwardingAPort(t *testing.T) { eitherWay(t, forwardPort) }

func forwardPort(t *testing.T, h *hopServer) {
	alice := h.person("alice")
	web := must(net.Listen("tcp", "127.0.0.1:0"))
	defer web.Close()
	go func() {
		for {
			c, err := web.Accept()
			if err != nil {
				return
			}
			io.WriteString(c, "page on the machine")
			c.Close()
		}
	}()
	local := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	printLogOnFailure(t, h.path("forward.log"))
	start(t, h.path("forward.log"), alice.ssh("-N", "-o", "ExitOnForwardFailure=yes", "-L", local+":"+web.Addr().String(), "vendor-a.hop")...)
	var c net.Conn
	waitFor(t, "ssh -L to listen", func() (ok bool) {
		var err error
		c, err = net.DialTimeout("tcp", local, time.Second)
		return err == nil
	})
	if got := must(io.ReadAll(c)); string(got) != "page on the machine" {
		t.Errorf("got %q", got)
	}
}
