package cli

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

func TestGoldenAdd(t *testing.T) {
	inScene(t, func(s *scene) {
		s.team()
		s.sayWith("add web-1 web-1.example.com", "< 主机公钥", keyLine(150, "root@web-1"))
		s.sayWith("add web-2 192.0.2.31:2222 --user ubuntu --group 现场 --until 2027-03-31 --note 机房 3 楼", "< known_hosts 里的一行",
			"# Host [192.0.2.31]:2222 found: line 3\n[192.0.2.31]:2222 "+keyLine(151, ""))
		s.live.found = hub.Status{State: hub.StateUnresponsive, Check: &hub.Check{HostKeyOK: true}}
		s.sayWith("add web-3 web-3.example.com", "< 主机公钥", keyLine(152, ""))
		s.live.found = hub.Status{State: hub.StateConnecting, Check: &hub.Check{Unreachable: true}}
		s.sayWith("add web-4 web-4.example.com", "< 主机公钥", keyLine(153, ""))
		s.golden("add")
	})
	inScene(t, func(s *scene) {
		s.team()
		s.invite("vendor-c", ops.InviteOptions{})
		s.direct("web-1", "web-1.example.com", ops.InviteOptions{})
		before := s.snapshot()
		key := keyLine(150, "")
		s.sayWith("add web-2 web-2.example.com", "< /dev/null", "")
		s.sayWith("add web-2 web-2.example.com:2222 --user ubuntu", "< ssh_host_ed25519_key", privateKey())
		s.sayWith("add web-2 web-2.example.com --group 现场 --note 机房 3 楼", "< /dev/null", "")
		s.sayWith("add web-2 web-2.example.com", "< known_hosts", "@revoked web-2.example.com "+key)
		s.sayWith("add web-2 web-2.example.com", "< known_hosts", "@cert-authority *.example.com "+key)
		s.sayWith("add web-2 web-2.example.com", "< README.md", "# hop\n\n一个 Go 程序\n")
		for _, p := range []struct {
			err   error
			about string
		}{
			{hub.ErrHostKey, "主机公钥对不上"},
			{hub.ErrNoHostKey, "没有共同的算法"},
			{hub.ErrNotListening, "端口拒绝连接"},
			{&hub.RefusedError{Line: "HTTP/1.1 400 Bad Request"}, "端口上不是 SSH"},
			{hub.ErrSSHD, "端口上的程序不说话"},
			{fmt.Errorf("%w: %w", hub.ErrUnreachable, &net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded}), "地址没有回应"},
			{fmt.Errorf("%w: %w", hub.ErrUnreachable, &net.DNSError{Name: "web-2.example.com", IsNotFound: true}), "没有这个域名"},
			{hub.ErrUnreachable, "没有路由"},
		} {
			s.live.probe = p.err
			s.sayWith("add web-2 web-2.example.com", "< 主机公钥 # "+p.about, key)
		}
		s.live.probe = nil
		for _, line := range []string{
			"add web-1 web-2.example.com", "add vendor-c web-2.example.com", "add dock-2 web-2.example.com", "add lab-1 web-2.example.com", "add web_2 web-2.example.com",
			"add web-2 root@web-2.example.com", "add web-2 web-2.example.com:ssh", "add web-2 2001:db8::31", "add web-2 https://web-2.example.com", "add web-2 web-2.example.com --user root;id",
		} {
			s.sayWith(line, "< 主机公钥", key)
		}
		s.say("add web-2 web-2.example.com " + strings.TrimSpace(key))
		s.say("add web-2")
		s.say("add")
		s.golden("add-errors")
		if s.snapshot() != before {
			t.Error("a machine that was not added has changed the database")
		}
	})
}

func TestGoldenSetDirect(t *testing.T) {
	inScene(t, func(s *scene) {
		s.team()
		s.direct("web-1", "web-1.example.com", ops.InviteOptions{})
		s.say("set web-1 --address 192.0.2.31:2222")
		s.say("set web-1 --address 192.0.2.31:2222")
		s.say("set web-1 --address 192.0.2.32 --group 现场 --alert-after 12h")
		s.say("set web-1 --alert-after never")
		s.say("show web-1")
		s.say("set lab-1 --alert-after 2d")
		s.say("set lab-1 --alert-after default")
		s.say("set lab-1 --alert-after default")
		s.golden("set-direct")

		before := s.snapshot()
		s.live.probe = hub.ErrHostKey
		s.say("set web-1 --address 192.0.2.33")
		s.live.probe = hub.ErrNotListening
		s.say("set web-1 --address 192.0.2.33 --note 换了机房")
		s.live.probe = nil
		s.say("set web-1 --address root@192.0.2.33")
		s.say("set web-1 --address")
		s.say("set lab-1 --address 192.0.2.33")
		s.say("set web-1 --alert-after 10s")
		s.say("set web-1 --alert-after 90d")
		s.say("set web-1 --alert-after 明天")
		s.golden("set-direct-errors")
		if s.snapshot() != before {
			t.Error("a mistake has changed the database")
		}
	})
}

// untouched is a stdin that nobody may read.
type untouched struct{ t *testing.T }

func (u untouched) Read([]byte) (int, error) { u.t.Error("stdin was read"); return 0, io.EOF }

// Unlike add, moving a machine takes no host keys: it is compared with those from
// when it was added. So whatever is piped into it, out of habit, does not matter.
func TestMovingTakesNoHostKeys(t *testing.T) {
	inScene(t, func(s *scene) {
		added := s.direct("web-1", "web-1.example.com", ops.InviteOptions{})
		set := func(address string) (int, string) {
			var out, errOut bytes.Buffer
			code := s.cli.Run(s.ctx, Request{PersonID: s.alice, Line: "set web-1 --address " + address, Stdin: untouched{t}, Stdout: &out, Stderr: &errOut})
			return code, out.String() + errOut.String()
		}
		if code, says := set("192.0.2.31"); code != ExitOK || !strings.Contains(says, "主机公钥和加入时一样") {
			t.Errorf("exit code %d, %s", code, says)
		}
		s.live.probe = hub.ErrHostKey
		if code, says := set("192.0.2.32"); code != ExitFailed || !strings.Contains(says, "和这台机器加入时的不一样，地址没有改") {
			t.Errorf("exit code %d, %s", code, says)
		}
		if m := must(s.ops.Machine(s.ctx, s.alice, "web-1")); m.Address != "192.0.2.31:22" || !slices.Equal(m.HostKeys, added.HostKeys) {
			t.Errorf("%+v", m)
		}
	})
}

// states has a machine that hop connects to in each state there is. Their names
// say which.
func (s *scene) states() (names []string) {
	s.t.Helper()
	s.at("2026-12-21 10:00")
	s.direct("expired", "expired.example.com", settingsOf("现场", "2026-12-21", ""))
	s.at("2026-12-22 00:00")
	if due := must(s.store.ExpireDue(s.ctx, time.Now())); len(due) != 1 {
		s.t.Fatalf("expired: %+v", due)
	}
	s.at("2026-12-22 13:00")
	for _, c := range []struct {
		name   string
		status hub.Status
		event  string
		detail map[string]any
	}{
		{"online", healthy(), "", nil},
		{"checking", hub.Status{State: hub.StateConnecting}, "", nil},
		{"missed", hub.Status{State: hub.StateOnline, Check: &hub.Check{OK: true, HostKeyOK: true, Unreachable: true}}, "", nil},
		{"no-sshd", hub.Status{State: hub.StateUnresponsive, Check: &hub.Check{}}, store.EventSSHDDown, nil},
		{"turned-away", hub.Status{State: hub.StateUnresponsive, Check: &hub.Check{Refused: "Not allowed at this time"}}, store.EventSSHDDown, map[string]any{"refused": "Not allowed at this time"}},
		{"other-key", hub.Status{State: hub.StateOnline, Check: &hub.Check{OK: true}}, store.EventHostKeyChanged, map[string]any{"fingerprint": "SHA256:x", "address": "x"}},
		{"offline", hub.Status{State: hub.StateOffline, Check: &hub.Check{Unreachable: true}}, "", nil},
		{"revoked", hub.Status{State: hub.StateOffline}, "", nil},
	} {
		names = append(names, c.name)
		m := s.direct(c.name, c.name+".example.com", ops.InviteOptions{Settings: ops.Settings{Group: new("现场")}})
		if c.event != "" {
			s.record(c.event, 0, m, c.detail)
		}
		if c.name == "offline" {
			s.disconnect(m, store.ReasonUnreachable)
		}
		if c.name == "revoked" {
			must(s.ops.Revoke(s.ctx, s.alice, c.name))
		}
		c.status.Since = time.Now()
		if c.status.Check != nil {
			c.status.Check.At = time.Now()
		}
		s.live.set(m.ID, c.status)
	}
	s.at("2026-12-22 13:03")
	return append(names, "expired")
}

func TestGoldenDirect(t *testing.T) {
	inScene(t, func(s *scene) {
		names := s.states()
		s.say("ls --all")
		for _, name := range names {
			s.say("show " + name)
		}
		s.golden("direct-show")
		for _, name := range names {
			s.say("check " + name)
		}
		s.golden("direct-check")
		s.say("show online --json")
		s.say("show missed --json")
		s.golden("direct-json")
		s.say("log")
		s.golden("direct-log")

		s.person("bob", 101, "")
		s.live.set(must(s.ops.Machine(s.ctx, s.alice, "online")).ID, hub.Status{State: hub.StateOnline, Logins: []hub.Login{{Person: "alice"}, {Person: "bob"}}})
		s.say("kick online")
		s.live.set(must(s.ops.Machine(s.ctx, s.alice, "online")).ID, hub.Status{State: hub.StateOnline, Logins: []hub.Login{{Person: "alice"}, {Person: "bob"}}})
		must(s.ops.AddPerson(s.ctx, s.alice, "carol", []byte(keyLine(102, "")), ops.AccessEdit{AddMachines: []string{"offline"}}))
		s.say("revoke online")
		s.say("revoke offline")
		s.say("revoke offline")
		s.say("confirm no-sshd AAAA-AAAA-AAAA-AAAA")
		s.say("refuse no-sshd")
		s.say("invite no-sshd")
		s.golden("direct-revoke")
	})
	inScene(t, func(s *scene) {
		names := s.states()
		must(s.ops.AddPerson(s.ctx, s.alice, "carol", []byte(keyLine(102, "")), ops.AccessEdit{AddGroups: []string{"现场"}}))
		s.sayAs("carol", "ls")
		for _, name := range names {
			s.sayAs("carol", "show "+name)
		}
		s.sayAs("carol", "check offline")
		s.sayAs("carol", "show offline --json")
		s.golden("direct-member")
	})
}

// Whatever people ask about a machine that hop connects to, the answer does not
// send them to do something on the machine that only the others need.
func TestDirectMachinesHaveNothingToEnroll(t *testing.T) {
	inScene(t, func(s *scene) {
		names := s.states()
		carol := must(s.ops.AddPerson(s.ctx, s.alice, "carol", []byte(keyLine(102, "")), ops.AccessEdit{AddGroups: []string{"现场"}})).Person.ID
		answers := 0
		ask := func(id int64, line, stdin string) {
			t.Helper()
			code, out, errOut := s.runAs(id, "", line, stdin)
			answers++
			if code == ExitUsage {
				t.Errorf("%s: %s", line, errOut)
			}
			for _, word := range []string{"接入", "核对码", "invite", "confirm", "install.sh", "curl"} {
				if strings.Contains(out+errOut, word) {
					t.Errorf("%s says %s:\n%s%s", line, word, out, errOut)
				}
			}
		}
		for _, id := range []int64{s.alice, carol} {
			ask(id, "ls", "")
			ask(id, "known-hosts", "")
			for _, name := range names {
				for _, line := range []string{"show ", "show --json ", "check "} {
					if id == s.alice || name != "revoked" && name != "expired" {
						ask(id, line+name, "")
					}
				}
			}
		}
		ask(s.alice, "ls --all", "")
		ask(s.alice, "log", "")
		for _, name := range names {
			for _, line := range []string{
				"log " + name, "set " + name + " --note x", "set " + name + " --group 东区", "set " + name + " --address 192.0.2.99", "grant carol --machine " + name,
				"person set carol --member --machine " + name, "keys --machine " + name, "kick " + name, "refuse " + name, "add " + name + " 192.0.2.98", "ungrant carol --machine " + name,
				"grant carol --machine " + name, "revoke " + name, "revoke " + name, "show " + name, "log " + name,
			} {
				ask(s.alice, line, keyLine(160, ""))
			}
		}
		if answers < 180 {
			t.Errorf("only %d answers", answers)
		}
	})
}

// Nothing of a private host key comes out again, and the machine is not added.
func TestPrivateHostKeysAreNotRepeated(t *testing.T) {
	log := captureLog(t)
	inScene(t, func(s *scene) {
		key := privateKey()
		words := slices.DeleteFunc(strings.Fields(key), func(w string) bool { return len(w) < 20 })
		for _, c := range []struct{ line, stdin string }{
			{"add web-1 web-1.example.com", key},
			{"add web-1 web-1.example.com", keyLine(1, "") + key},
			{"add web-1 web-1.example.com " + strings.Join(strings.Fields(key), " "), ""},
			{"set web-1 --address " + strings.Join(strings.Fields(key), " "), ""},
			{"set web-1 --address 192.0.2.31 --note " + strings.Join(strings.Fields(key), " "), ""},
		} {
			code, out, errOut := s.run(c.line, c.stdin)
			if code == ExitOK || !strings.Contains(errOut, "私钥") {
				t.Errorf("exit code %d, %s", code, errOut)
			}
			for _, w := range words {
				if strings.Contains(out+errOut+log.String()+s.snapshot(), w) {
					t.Errorf("%.30q repeats a part of the key:\n%s%s%s", c.line, out, errOut, log)
				}
			}
		}
		if machines := must(s.ops.Machines(s.ctx, s.alice, true)); len(machines) != 0 {
			t.Errorf("machines: %+v", machines)
		}
	})
}

// Somebody who gives the command without what goes in front of the pipe is told
// what that is.
func TestForgottenHostKey(t *testing.T) {
	inScene(t, func(s *scene) {
		stdin, stderr, done := silent{make(chan struct{})}, &sharedBuffer{}, make(chan int, 1)
		defer close(stdin.closed)
		run := func(tty bool) int {
			return s.cli.Run(s.ctx, Request{PersonID: s.alice, Line: "add web-1 192.0.2.31:2222 --user ubuntu", TTY: tty, Stdin: stdin, Stdout: &bytes.Buffer{}, Stderr: stderr})
		}
		const want = "ssh -p 2222 ubuntu@192.0.2.31 'cat /etc/ssh/ssh_host_*_key.pub' | ssh hop add web-1 192.0.2.31:2222 --user ubuntu"
		go func() { done <- run(false) }()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("after 2 seconds: %s", stderr)
		}
		time.Sleep(58 * time.Second)
		synctest.Wait()
		if len(done) == 0 || <-done != ExitUsage || !strings.Contains(stderr.String(), "没有收到主机公钥") {
			t.Errorf("after a minute: %s", stderr)
		}
		*stderr = sharedBuffer{}
		if code := run(true); code != ExitUsage || !strings.Contains(stderr.String(), want) {
			t.Errorf("with a terminal: exit code %d, %s", code, stderr)
		}
	})
}
