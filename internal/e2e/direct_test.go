package e2e

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/user"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// These tests are about machines that hop connects to. login_test.go has them too.

// unreachable is an address to which no system connects, wherever its packets go.
const unreachable = "255.255.255.255"

func (m *machine) address() string { return fmt.Sprintf("127.0.0.1:%d", m.port) }

// notAdded is a machine with an sshd that hop does not know yet. It is known to
// people, as if they had logged in to it before.
func (h *hopServer) notAdded(name string, options ...string) *machine {
	h.Helper()
	m := h.newMachine(name)
	m.startSSHD(options...)
	h.knowHost(fmt.Sprintf("[127.0.0.1]:%d %s", m.port, m.hostKey.line()))
	return m
}

// direct is a machine that hop connects to.
func (h *hopServer) direct(name string) *machine {
	h.Helper()
	m := h.notAdded(name)
	added, err := h.Ops.AddDirect(context.Background(), 0, name, m.address(), []byte(m.hostKey.line()), ops.InviteOptions{User: new(userName())})
	check(h.T, err)
	m.Machine = added.Machine.Machine
	return m
}

func userName() string { return must(user.Current()).Username }

// adds makes m a machine of hop with ssh hop add, with the output of a command.
func (p *person) addsMachine(m *machine, keys string, options ...string) result {
	p.h.Helper()
	add := append([]string{"hop", "add", m.Name, m.address(), "--user", userName()}, options...)
	r := runProgram(p.h.T, "", append([]string{"sh", "-c", keys + ` | "$@"`, "sh"}, p.ssh(add...)...)...)
	if r.code == 0 {
		p.h.withStore(func(s *store.Store) { m.Machine = must(s.MachineByName(context.Background(), m.Name)) })
	}
	return r
}

// overSSH is the command that hop suggests, apart from where the host keys are.
func (p *person) overSSH(m *machine) string {
	return fmt.Sprintf("ssh -F '%s' -p %d 127.0.0.1 'cat %s.pub'", p.conf, m.port, m.hostKey.file)
}

// everything is what is in the database.
func (h *hopServer) everything() (all string) {
	h.withStore(func(s *store.Store) {
		ctx := context.Background()
		all = fmt.Sprintf("%+v\n%+v", must(s.ListMachines(ctx, true)), must(s.Events(ctx, store.EventFilter{})))
	})
	return all
}

func TestAddingAMachine(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice := h.person("alice")
	for name, keys := range map[string]func(m *machine) string{
		"over-ssh": alice.overSSH,
		"known": func(m *machine) string {
			return fmt.Sprintf("ssh-keygen -F '[127.0.0.1]:%d' -f '%s'", m.port, h.path("known_hosts"))
		},
		"hashed": func(m *machine) string {
			file := h.path("hashed_hosts")
			check(t, os.WriteFile(file, must(os.ReadFile(h.path("known_hosts"))), 0o600))
			runProgram(t, "", "ssh-keygen", "-H", "-f", file).want(t, 0, "")
			if strings.Contains(string(must(os.ReadFile(file))), "127.0.0.1") {
				t.Fatal("the names are not hashed, so this tests nothing")
			}
			return fmt.Sprintf("ssh-keygen -F '[127.0.0.1]:%d' -f '%s'", m.port, file)
		},
	} {
		m := h.notAdded(name)
		alice.addsMachine(m, keys(m), "--group", "云服务器").want(t, 0, "已加入 "+name+"。hop 连上了它，主机公钥一致。")
		alice.run("hop", "show", name).want(t, 0, "可以登录")

		// Only what known-hosts gives is known about the machine now.
		hosts := h.path("fetched-" + name)
		check(t, os.WriteFile(hosts, []byte(alice.run("hop", "known-hosts").stdout), 0o600))
		alice.run("-o", "UserKnownHostsFile="+hosts, "-o", "ProxyCommand="+strings.Join(alice.ssh("-W", "%h:%p", "hop"), " "), name+".hop", "echo it works").want(t, 0, "it works")
	}
}

// Nothing is left of a machine that cannot be added or moved, and the reason says
// what is wrong.
func TestMachinesThatCannotBeAdded(t *testing.T) {
	t.Parallel()
	h := newHopProcess(t) // whose log is a file
	alice, there := h.person("alice"), h.notAdded("web-1")
	alice.addsMachine(there, alice.overSSH(there)).want(t, 0, "已加入 web-1")
	m, other := h.notAdded("web-2"), h.notAdded("other")
	web := httptest.NewServer(http.NotFoundHandler()) // says nothing before it is asked
	defer web.Close()
	mail := must(net.Listen("tcp", "127.0.0.1:0"))
	defer mail.Close()
	go func() {
		for {
			c, err := mail.Accept()
			if err != nil {
				return
			}
			io.WriteString(c, "220 mail.example.com ESMTP\r\n")
			c.Close()
		}
	}()
	cat := func(file string) string { return "cat '" + file + "'" }
	key := cat(m.hostKey.file + ".pub")
	at := func(name, address string) *machine {
		host, port, _ := net.SplitHostPort(address)
		if host != "127.0.0.1" {
			t.Fatal(address)
		}
		moved := &machine{h: h, hostKey: m.hostKey}
		moved.Name = name
		fmt.Sscan(port, &moved.port)
		return moved
	}
	newer := h.notAdded("newer", "KexAlgorithms sntrup761x25519-sha512@openssh.com") // which hop does not speak
	closed := fmt.Sprintf("127.0.0.1:%d", freePort(t))

	before := h.everything()
	for name, c := range map[string]struct {
		m          *machine
		keys, says string
	}{
		"no keys":             {m, "true", "没有收到主机公钥"},
		"a login that fails":  {m, "ssh -F /dev/null -p 1 127.0.0.1 true 2>/dev/null", "没有收到主机公钥"},
		"a private key":       {m, cat(m.hostKey.file), "收到的是私钥"},
		"a revoked key":       {m, "(printf '@revoked web-2 '; " + key + ")", "@revoked"},
		"a certificate":       {m, "(printf '@cert-authority * '; " + key + ")", "@cert-authority"},
		"another host key":    {m, cat(other.hostKey.file + ".pub"), "主机公钥和你给的不一样"},
		"no common algorithm": {newer, cat(newer.hostKey.file + ".pub"), "没有共同支持的算法"},
		"nothing listens":     {at("web-2", closed), key, "拒绝了 hop 的连接"},
		"a mail server":       {at("web-2", mail.Addr().String()), key, "没有按 SSH 回应，没有加入。它说的是：“220 mail.example.com ESMTP”"},
		"a web server":        {at("web-2", web.Listener.Addr().String()), key, "没有等到 SSH 的回应，没有加入。检查端口是不是写错了"},
		"the name is taken":   {at("web-1", m.address()), key, "已经有一台叫 web-1 的机器"},
	} {
		alice.addsMachine(c.m, c.keys).want(t, 1, c.says)
		if t.Failed() {
			t.Fatal(name)
		}
	}
	alice.runWith(m.hostKey.line(), "hop", "add", "web-2", unreachable).want(t, 1, "hop 连不上 "+unreachable)

	for address, says := range map[string]string{
		other.address(): "主机公钥和这台机器加入时的不一样，地址没有改", newer.address(): "没有共同支持的算法，没法比对主机公钥，地址没有改", closed: "拒绝了 hop 的连接，地址没有改",
		mail.Addr().String(): "没有按 SSH 回应，地址没有改", unreachable: "hop 连不上 " + unreachable + "，地址没有改",
	} {
		alice.run("hop", "set", "web-1", "--address", address, "--note", "x").want(t, 1, says)
	}
	// What counts is the host key from when it was added, whatever comes in here.
	wrong := string(must(os.ReadFile(other.hostKey.file)))
	for _, keys := range []string{"", wrong, other.hostKey.line(), "@revoked * " + other.hostKey.line(), "@cert-authority * " + other.hostKey.line()} {
		alice.runWith(keys, "hop", "set", "web-1", "--address", other.address()).want(t, 1, "主机公钥和这台机器加入时的不一样，地址没有改")
	}

	if after := h.everything(); after != before {
		t.Errorf("the database has changed from\n%s\nto\n%s", before, after)
	}
	for _, private := range []string{string(must(os.ReadFile(m.hostKey.file))), wrong} {
		if secret := strings.Split(private, "\n")[2]; h.process.logContains(secret) || strings.Contains(before, secret) {
			t.Error("a part of a private key is in the log or the database")
		}
	}
	alice.login("web-1").wantAlive()
}

// Of the logins to two machines that hop connects to and one that dials in, only
// those to web-1 end.
func TestEndingLoginsToADirectMachine(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		end     func(h *hopServer, alice *person, web *machine) (at time.Time)
		reason  string
		remains string // who is still logged in to web-1
		says    string // to bob, who tries again
	}{
		"kick": {func(h *hopServer, alice *person, web *machine) time.Time {
			alice.run("hop", "kick", "web-1").want(h.T, 0, "2 个登录")
			return time.Now()
		}, store.ReasonKicked, "", ""},
		"revoke": {func(h *hopServer, alice *person, web *machine) time.Time {
			alice.run("hop", "revoke", "web-1").want(h.T, 0, "已吊销 web-1")
			return time.Now()
		}, store.ReasonRevoked, "", "web-1" + noAccess},
		"expiry": {func(h *hopServer, alice *person, web *machine) time.Time {
			at := time.Now().Add(2 * time.Second)
			must(h.Store.UpdateMachine(context.Background(), web.ID, store.MachineUpdate{ExpiresAt: &at}, 0, time.Now()))
			alice.does("set web-2 --until 2999-12-31") // makes hop look again at what expires next
			time.Sleep(time.Until(at))
			return at
		}, store.ReasonRevoked, "", "web-1" + noAccess},
		"ungrant": {func(h *hopServer, alice *person, web *machine) time.Time {
			alice.does("ungrant bob --machine web-1")
			return time.Now()
		}, store.ReasonUngranted, "alice", "web-1" + noAccess},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHop(t)
			alice, web, web2, vendor := h.person("alice"), h.direct("web-1"), h.direct("web-2"), h.machine("vendor-a")
			bob := alice.adds("bob", "--machine", "web-1", "--machine", "web-2", "--machine", "vendor-a")
			people := map[string]*person{"alice": alice, "bob": bob}
			ends, others := map[string]*login{}, []*login{}
			for who, p := range people {
				ends[who] = p.login("web-1")
				others = append(others, p.login("web-2"), p.login("vendor-a"))
			}
			at := c.end(h, alice, web)
			for who, l := range ends {
				if who == c.remains {
					l.wantAlive()
				} else {
					l.wantEndWithin(time.Until(at.Add(atOnce)))
				}
			}
			for _, l := range others {
				l.wantAlive()
			}
			for _, m := range []*machine{web2, vendor} {
				if p := m.lastPresence(); p.OfflineAt != nil {
					t.Errorf("%s has gone: %+v", m.Name, p)
				}
			}
			for _, s := range web.sessions() {
				if ended := s.PersonID != people["alice"].id || c.remains == ""; ended != (s.EndedAt != nil) || ended && s.Reason != c.reason {
					t.Errorf("%+v", s)
				}
			}
			if c.says != "" {
				bob.run("web-1.hop", "true").wantRefused(t, "again", c.says)
			} else {
				bob.login("web-1").wantAlive()
			}
			if gone := c.reason == store.ReasonRevoked; gone != (web.lastPresence().OfflineAt != nil) || gone && web.lastPresence().Reason != store.ReasonRevoked {
				t.Errorf("%+v", web.lastPresence())
			}
		})
	}
}

// Nobody has to wait for the next check once the machine is well again.
func TestSSHDOfADirectMachineStops(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, m := h.person("alice"), h.direct("web-1")
	stop := func() {
		t.Helper()
		m.sshd.kill()
		alice.run("web-1.hop", "true").wantRefused(t, "login", "web-1 can be reached but its sshd is not responding\n")
		waitFor(t, "hop to notice", func() bool { return m.status().State == hub.StateUnresponsive })
		alice.run("hop", "ls").want(t, 0, "登录服务没响应")
	}
	stop()
	alice.run("hop", "check", "web-1").want(t, 0, "web-1 登录服务没响应")
	m.startSSHD()
	alice.run("hop", "check", "web-1").want(t, 0, "web-1 可以登录")

	stop()
	m.startSSHD()
	alice.run("web-1.hop", "echo in").want(t, 0, "in\n")
	waitFor(t, "hop to notice", func() bool { return m.status().State == hub.StateOnline })
	if e := h.events(); e[store.EventSSHDDown] != 2 || e[store.EventSSHDUp] != 2 || e[store.EventOnline] != 1 || e[store.EventOffline] != 0 {
		t.Errorf("%v", e)
	}
}

func TestMovingAMachine(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, m := h.person("alice"), h.direct("web-1")
	l := alice.login("web-1")
	moved := &machine{Machine: m.Machine, h: h, hostKey: m.hostKey}
	moved.Name = "moved"
	moved.startSSHD()
	alice.run("hop", "set", "web-1", "--address", moved.address()).want(t, 0, "主机公钥和加入时一样")
	l.wantAlive()
	m.sshd.kill() // which leaves the login alone
	alice.login("web-1").wantAlive()
	alice.run("hop", "check", "web-1").want(t, 0, "可以登录")
	l.wantAlive()
}

func TestDirectMachineShowsAnotherHostKey(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, m := h.person("alice"), h.direct("web-1")
	m.sshd.kill()
	m.hostKey = newKey(t, h.path("another"))
	m.startSSHD()
	alice.run("web-1.hop", "true").wantRefused(t, "another host key", "HOST IDENTIFICATION HAS CHANGED")
	alice.run("hop", "check", "web-1").want(t, 0, "主机密钥和加入时不同，先不要登录")
	if e := h.events(); e[store.EventHostKeyChanged] != 1 {
		t.Errorf("%v", e)
	}
}

// The keys that machines have for hop, and their own host keys, open nothing.
func TestMachineKeysAndDirectMachines(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	web, vendor := h.direct("web-1"), h.offlineMachine("vendor-a")
	appendLine(t, h.path("authorized_keys"), vendor.key.line()) // web-1 itself would let them in
	appendLine(t, h.path("authorized_keys"), web.hostKey.line())

	thief := h.userOf("vendor", vendor.key)
	thief.run("-W", "web-1:22", "machine@hop").wantRefused(t, "as a machine", "machines cannot open connections through hop")
	thief.run("web-1.hop", "true").wantRefused(t, "as a person", "Permission denied")
	thief.run("hop", "ls").wantRefused(t, "a command", "Permission denied")
	thief.run("machine@hop", "add x "+web.address()).wantRefused(t, "a command as a machine", "machines cannot open connections through hop")

	host := h.userOf("host", web.hostKey)
	host.run("machine@hop", "ls").wantRefused(t, "a host key as a machine", "Permission denied")
	host.run("-N", "-o", "ExitOnForwardFailure=yes", "-R", "22:127.0.0.1:1", "machine@hop").wantRefused(t, "a host key that offers a port", "Permission denied")
	host.run("web-1.hop", "true").wantRefused(t, "a host key as a person", "Permission denied")
	if n := len(web.sessions()); n != 0 {
		t.Errorf("%d logins", n)
	}
}

// Members only get to the machines that are open to them, and cannot add any.
func TestMembersAndDirectMachines(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, m := h.person("alice"), h.direct("web-1")
	h.direct("web-2")
	bob := alice.adds("bob", "--machine", "web-2")
	bob.login("web-2").wantAlive()
	before := h.everything()
	bob.run("web-1.hop", "true").wantRefused(t, "a login", "web-1"+noAccess)
	bob.runWith(m.hostKey.line(), "hop", "add", "web-3", m.address()).want(t, 1, "add 只有管理员能用")
	bob.run("hop", "set", "web-2", "--address", m.address()).want(t, 1, "set 只有管理员能用")
	if r := bob.run("hop", "show web-2 --json"); r.code != 0 || strings.Contains(r.stdout, "127.0.0.1") {
		t.Errorf("a member gets to see the address: %+v", r)
	}
	if h.everything() != before {
		t.Error("something has changed")
	}
}

// Whether hop is stopped or killed, a machine that it can connect to afterwards
// was there all the time, and one that it could not and cannot connect to has not
// come and gone.
func TestRestartWithDirectMachines(t *testing.T) {
	t.Parallel()
	h := newHopProcess(t)
	alice := h.person("alice")
	web, away := h.notAdded("web-1"), h.notAdded("away-1")
	for _, m := range []*machine{web, away} {
		alice.addsMachine(m, alice.overSSH(m)).want(t, 0, "已加入 "+m.Name)
	}
	began, ctx := time.Now(), context.Background()
	h.process.Process.Signal(syscall.SIGTERM)
	h.process.wantExitWithin(t, patience)
	h.withStore(func(s *store.Store) {
		nowhere := unreachable + ":22"
		must(s.UpdateMachine(ctx, away.ID, store.MachineUpdate{Address: &nowhere}, 0, time.Now()))
	})
	h.startProcess()
	awayBefore := away.lastPresence()
	for _, signal := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL, syscall.SIGTERM} {
		h.process.Process.Signal(signal)
		h.process.wantExitWithin(t, patience)
		h.startProcess()
		web.waitOnline()
		alice.run("web-1.hop", "echo in").want(t, 0, "in\n")
		alice.run("hop", "check", "away-1").want(t, 0, "away-1 现在登录不了")
		alice.run("away-1.hop", "true").wantRefused(t, "login", "")
	}
	h.withStore(func(s *store.Store) {
		if all := must(s.Presence(ctx, away.ID)); len(all) != 1 || !reflect.DeepEqual(all[0], awayBefore) {
			t.Errorf("away-1: %+v", all)
		}
		segments := must(ops.New(s, nil, publicURL).Timeline(ctx, 0, []int64{web.ID, away.ID}, began, time.Now()))
		if line := segments[web.ID]; len(line) != 1 || line[0].State != ops.StateOnline {
			t.Errorf("web-1: %+v", line)
		}
		if slices.ContainsFunc(segments[away.ID][1:], func(s ops.Segment) bool { return s.State == ops.StateOnline }) {
			t.Errorf("away-1: %+v", segments[away.ID])
		}
		var kinds []string
		for _, e := range must(s.Events(ctx, store.EventFilter{Machine: "away-1"})) {
			kinds = append(kinds, e.Kind)
		}
		if got := strings.Join(kinds, " "); got != "updated offline online added" { // the newest first
			t.Errorf("away-1: %s", got)
		}
	})
}
