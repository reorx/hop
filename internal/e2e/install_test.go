package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/store"
)

func contains(t *testing.T, what string, r result, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(r.stdout+r.stderr, want) {
			t.Errorf("%s: no %q in\n%s%s", what, want, r.stdout, r.stderr)
		}
	}
}

func TestVMFromInviteToUninstall(t *testing.T) {
	w := newVMWorld(t)
	w.mustRoot("mkdir -p -m 700 /root/.ssh; (umask 077; touch /root/.ssh/authorized_keys); cp -p /root/.ssh/authorized_keys /tmp/keys; echo '" + newKey(t, w.path("theirs")).line() + " their own key' >>/root/.ssh/authorized_keys")
	t.Cleanup(func() { w.mustRoot("cat /tmp/keys >/root/.ssh/authorized_keys; rm /tmp/keys") })
	before := w.snapshot()

	// a. The five steps.
	command := w.inviteCommand("vendor-b", "--until", time.Now().AddDate(0, 3, 0).Format(time.DateOnly))
	code := w.enroll(command)
	if m := w.machineNamed("vendor-b"); m.Status != store.StatusPending || m.OS == "" || m.Hostname == "" || m.Arch == "" || len(m.HostKeys) < 2 {
		t.Errorf("%+v", m)
	} else {
		t.Logf("%s, %s", m.OS, m.Arch)
	}
	if again := w.enroll(command); again != code {
		t.Errorf("the same command shows %s and then %s", code, again)
	}
	if r := w.alice.run("hop", "confirm", "vendor-b", code); r.code != 0 {
		t.Fatalf("%+v", r)
	}
	confirmed := time.Now()
	w.waitReachable("vendor-b")
	if took := time.Since(confirmed); took > 20*time.Second {
		t.Errorf("online %s after the confirmation", took)
	} else {
		t.Logf("online %s after the confirmation", took.Round(100*time.Millisecond))
	}
	if again := w.enroll(command); again != code {
		t.Errorf("once it is confirmed, the same command shows %s instead of %s", again, code)
	}
	for line := range strings.Lines(w.alice.run("hop", "known-hosts").stdout) {
		w.knowHost(strings.TrimSpace(line))
	}
	if r := w.alice.run("root@vendor-b.hop", "id -un"); r.stdout != "root\n" {
		t.Fatalf("%+v", r)
	}
	w.wantFilesToTravel("root@vendor-b.hop")
	if got := w.mustRoot("ps -o user= -p " + w.pid() + "; stat -c '%U:%G %a' /etc/hop/id_ed25519; systemctl is-enabled hop-dial"); got != "hop-dial\nroot:hop-dial 640\nenabled\n" {
		t.Errorf("%s", got)
	}

	// d. Repairing changes what is wrong and nothing else.
	pid := w.pid()
	r := w.root(w.script())
	if r.code != 0 || r.stdout != "没有需要修复的，什么都没改。\n" || w.pid() != pid {
		t.Errorf("nothing to repair: %+v", r)
	}
	w.mustRoot(`sed -i '/ hop:alice$/d' /root/.ssh/authorized_keys`)
	r = w.root(w.script())
	contains(t, "a lost key", r, "给用户 root 加上了登录公钥：alice")
	if r.code != 0 || w.pid() != pid {
		t.Errorf("a lost key: exit code %d", r.code)
	}
	bob := w.person("bob")
	contains(t, "a new person", w.root(w.script()), "给用户 root 加上了登录公钥：bob")
	if r := bob.run("root@vendor-b.hop", "true"); r.code != 0 {
		t.Errorf("%+v", r)
	}
	if r := w.alice.run("hop", "person", "rm", "bob"); r.code != 0 {
		t.Fatalf("%+v", r)
	}
	contains(t, "a removed person", w.root(w.script()), "从用户 root 的登录公钥里删掉了：bob")
	if got := w.mustRoot(`cat /root/.ssh/authorized_keys`); strings.Contains(got, "hop:bob") || !strings.Contains(got, "their own key") || !strings.Contains(got, "hop:alice") {
		t.Errorf("%s", got)
	}
	if w.pid() != pid {
		t.Error("the service was restarted for keys")
	}

	// The service is gone altogether, and so is the machine's connection.
	w.mustRoot("systemctl disable --now hop-dial; rm /etc/systemd/system/hop-dial.service /etc/hop/known_hosts; systemctl daemon-reload; userdel hop-dial; chown root:root /etc/hop/id_ed25519")
	r = w.root(w.script())
	contains(t, "a lost service", r, "写好了 /etc/systemd/system/hop-dial.service", "写好了 /etc/hop/known_hosts", "新建了用户 hop-dial", "启动了系统服务 hop-dial.service")
	w.waitReachable("vendor-b")

	// e. Through hop, with a change that needs a restart.
	pid = w.pid()
	w.mustRoot("echo '# changed' >>/etc/systemd/system/hop-dial.service")
	r = w.throughHop("vendor-b", w.script())
	contains(t, "through hop", r, "写好了 /etc/systemd/system/hop-dial.service", "2 秒后重启")
	if r.code != 0 {
		t.Errorf("through hop: %+v", r)
	}
	waitFor(t, "the restart", func() bool { return w.pid() != pid && w.pid() != "0" })
	w.waitReachable("vendor-b")
	if r := w.alice.run("root@vendor-b.hop", "true"); r.code != 0 {
		t.Errorf("after the restart: %+v", r)
	}

	// g. Nothing is left.
	r = w.root(w.script("--uninstall"))
	contains(t, "uninstall", r, "从 root 的登录公钥里删掉了 alice", "卸载完成", "ssh hop revoke vendor-b")
	if r.code != 0 {
		t.Errorf("uninstall: %+v", r)
	}
	w.wantSame("after uninstalling", before)
	if r := w.root(w.script("--uninstall")); r.code != 0 || !strings.Contains(r.stdout, "没有要删除的") {
		t.Errorf("uninstalling again: %+v", r)
	}
}

// The keys on a machine are those of the people who may log in to it: when it
// enrolls, after a repair, and after running the commands that hop shows, word for
// word, on this computer.
func TestVMKeysFollowAccess(t *testing.T) {
	w := newVMWorld(t)
	owner := newKey(t, w.path("theirs")).line() + " their own key"
	w.mustRoot("mkdir -p -m 700 /root/.ssh; (umask 077; touch /root/.ssh/authorized_keys); cp -p /root/.ssh/authorized_keys /tmp/keys; echo '" + owner + "' >/root/.ssh/authorized_keys")
	t.Cleanup(func() { w.mustRoot("cat /tmp/keys >/root/.ssh/authorized_keys; rm /tmp/keys") })
	want := func(when string, people ...string) {
		t.Helper()
		lines := strings.Split(strings.TrimSpace(w.mustRoot("grep -v '^$' /root/.ssh/authorized_keys")), "\n")
		var got []string
		for _, line := range lines[1:] {
			got = append(got, line[strings.LastIndex(line, " hop:")+len(" hop:"):])
		}
		slices.Sort(got)
		if lines[0] != owner || !slices.Equal(got, people) {
			t.Errorf("%s: %q, want the key of the machine's owner and %q", when, lines, people)
		}
	}
	alice := w.alice
	hop := func(line string) string {
		t.Helper()
		return alice.run("hop", line).want(t, 0, "").stdout
	}

	// Before it enrolls, its group is there already.
	invite := w.inviteCommand("vendor-b", "--group", "site")
	hop("invite vendor-z --group other")
	carol, dave, erin := alice.adds("carol", "--group", "site"), alice.adds("dave"), alice.adds("erin", "--admin")
	code := w.enroll(invite)
	want("enrolled", "alice", "carol", "erin")
	hop("confirm vendor-b " + code)
	w.waitReachable("vendor-b")
	for line := range strings.Lines(alice.run("hop", "known-hosts").stdout) {
		w.knowHost(strings.TrimSpace(line))
	}
	const login = "root@vendor-b.hop"
	carol.run(login, "id -un").want(t, 0, "root")
	erin.run(login, "id -un").want(t, 0, "root")
	dave.run(login, "true").wantRefused(t, "dave", "vendor-b"+noAccess)

	pid := w.pid()
	hop("ungrant carol --group site")
	want("before the repair", "alice", "carol", "erin")
	r := w.root(w.script())
	contains(t, "repairing", r, "从用户 root 的登录公钥里删掉了：carol")
	want("repaired", "alice", "erin")
	if r := w.root(w.script()); r.code != 0 || r.stdout != "没有需要修复的，什么都没改。\n" || w.pid() != pid {
		t.Errorf("repairing again: %+v", r)
	}

	// What hop says to run is run by the shells of people, each twice.
	paste := func(line string, commands int) {
		t.Helper()
		out := hop(line)
		found := keyCommand.FindAllString(out, -1)
		if len(found) != commands {
			t.Fatalf("%s: %d commands, want %d\n%s", line, len(found), commands, out)
		}
		for i, command := range found {
			for _, shell := range []string{"bash", "zsh"} {
				said := runProgramFor(t, vmPatience, "", "env", "PATH="+w.sshFor(alice)+":"+os.Getenv("PATH"), shell, "-c", command)
				if done := said.stdout == login+" 已装好\n" || said.stdout == login+" 已删除\n"; !done || weakCrypto.ReplaceAllString(said.stderr, "") != "" {
					t.Errorf("%s: command %d in %s: %+v", line, i, shell, said)
				}
			}
		}
	}
	paste("grant dave --machine vendor-b", 1)
	want("granted a machine", "alice", "dave", "erin")
	dave.run(login, "id -un").want(t, 0, "root")

	// docs/people/keys.md tells how to let a key in through hop only.
	w.mustRoot(`sed -i 's/^\(ssh-ed25519 .* hop:dave\)$/from="127.0.0.1" \1/' /root/.ssh/authorized_keys; grep -q '^from="127.0.0.1" .* hop:dave$' /root/.ssh/authorized_keys`)
	dave.run(login, "id -un").want(t, 0, "root")
	paste("grant dave --machine vendor-b", 1)
	w.mustRoot(w.script())
	if got := strings.TrimSpace(w.mustRoot("grep -c ' hop:dave$' /root/.ssh/authorized_keys; grep -c '^from=' /root/.ssh/authorized_keys")); got != "1\n1" {
		t.Errorf("the restricted key: %q", got)
	}
	frank, heidi := w.stranger("frank"), w.stranger("heidi")
	add := func(p *person, options string) {
		t.Helper()
		// Like hop, but with the key that ssh would read from the file.
		out := alice.runWith(p.key.line(), "hop", "person add "+p.name+" "+options).want(t, 0, "已加入").stdout
		for _, command := range keyCommand.FindAllString(out, -1) {
			runProgramFor(t, vmPatience, "", "env", "PATH="+w.sshFor(alice)+":"+os.Getenv("PATH"), "sh", "-c", command).want(t, 0, "已装好")
		}
	}
	add(frank, "--group site")
	add(heidi, "--group other")
	want("added with a group", "alice", "dave", "erin", "frank")
	frank.run(login, "id -un").want(t, 0, "root")

	paste("set vendor-b --group other", 2)
	want("in another group", "alice", "dave", "erin", "heidi")
	heidi.run(login, "id -un").want(t, 0, "root")
	frank.run(login, "true").wantRefused(t, "frank", "vendor-b"+noAccess)
	paste("person set erin --member", 1)
	want("made a member", "alice", "dave", "heidi")
	paste("person set erin --admin", 1)
	want("made an administrator", "alice", "dave", "erin", "heidi")
	paste("ungrant dave --all", 1)
	want("taken away", "alice", "erin", "heidi")
	paste("person rm heidi", 1)
	want("removed", "alice", "erin")
	if r := w.root(w.script()); r.code != 0 || r.stdout != "没有需要修复的，什么都没改。\n" || w.pid() != pid {
		t.Errorf("there is something to repair after all this: %+v", r)
	}
}

// keyCommand is a command in the output of hop that is meant to be run on one's
// own computer.
var keyCommand = regexp.MustCompile(`(?m)^  (pub=.*|for m in .*)\n(    .*\n)+  done$`)

// weakCrypto is what a new ssh says about machines with an old sshd, such as those
// of AlmaLinux 8 and 9.
var weakCrypto = regexp.MustCompile(`(?m)^\*\* .*(post-quantum|store now, decrypt later|may need to be upgraded).*\r?\n`)

// sshFor is a directory with an ssh that has the configuration of p, which people
// have in their home.
func (w *vmWorld) sshFor(p *person) string {
	w.Helper()
	dir := w.path("bin-" + p.name)
	check(w.T, os.MkdirAll(dir, 0o700))
	check(w.T, os.WriteFile(dir+"/ssh", fmt.Appendf(nil, "#!/bin/sh\nexec /usr/bin/ssh -F '%s' \"$@\"\n", p.conf), 0o700))
	return dir
}

func (w *vmWorld) wantFilesToTravel(to string) {
	w.Helper()
	content := make([]byte, 3<<20)
	rand.Read(content)
	check(w.T, os.WriteFile(w.path("sent"), content, 0o600))
	for _, args := range [][]string{{w.path("sent"), to + ":/tmp/hop-e2e"}, {to + ":/tmp/hop-e2e", w.path("received")}} {
		if r := runProgramFor(w.T, vmPatience, "", append([]string{"scp", "-q", "-F", w.alice.conf}, args...)...); r.code != 0 {
			w.Fatalf("scp %v: %+v", args, r)
		}
	}
	if !bytes.Equal(must(os.ReadFile(w.path("received"))), content) {
		w.Error("scp changed the file")
	}
	w.mustRoot("rm /tmp/hop-e2e")
}

// The login that uninstalls ends in the middle of it.
func TestVMUninstallThroughHop(t *testing.T) {
	w := newVMWorld(t)
	w.mustRoot("mv /root/.ssh /root/ssh-before")
	t.Cleanup(func() { w.mustRoot("rm -rf /root/.ssh; mv /root/ssh-before /root/.ssh") })
	before := w.snapshot()
	w.connect("vendor-b")
	contains(t, "uninstall", w.throughHop("vendor-b", w.script("--uninstall")), "这次登录现在会断开", "ssh hop revoke vendor-b")
	for deadline := time.Now().Add(vmPatience); w.root("getent passwd hop-dial || getent group hop-dial || test -e /etc/systemd/system/hop-dial.service || systemctl list-units --all --plain --no-legend | grep hop-dial-uninstall").code == 0; {
		if time.Now().After(deadline) {
			t.Fatal("it does not finish")
		}
	}
	w.wantSame("after uninstalling", before)
}

// g. Also when somebody has already deleted a part of it by hand.
func TestVMUninstallWhatIsDamaged(t *testing.T) {
	w := newVMWorld(t)
	w.mustRoot("mkdir -p -m 700 /root/.ssh; (umask 077; touch /root/.ssh/authorized_keys)")
	before := w.snapshot()
	for name, damage := range map[string]string{
		"no service file":       "rm /etc/systemd/system/hop-dial.service",
		"no service":            "systemctl disable --now hop-dial; rm /etc/systemd/system/hop-dial.service; systemctl daemon-reload",
		"no directory":          "rm -r /etc/hop",
		"no directory, no user": "systemctl stop hop-dial; rm -r /etc/hop; userdel hop-dial",
		"broken sshd_config":    "echo Nonsense >>/etc/ssh/sshd_config",
	} {
		w.connect(strings.NewReplacer(" ", "-", ",", "", "_", "-").Replace(name))
		w.mustRoot(damage)
		r := w.root(w.script("--uninstall"))
		w.mustRoot("sed -i '/^Nonsense$/d' /etc/ssh/sshd_config")
		contains(t, name, r, "从 root 的登录公钥里删掉了 alice", "卸载完成")
		if r.code != 0 {
			t.Errorf("%s: %+v", name, r)
		}
		w.wantSame(name, before)
	}
}

// c. hop has registered the machine, but the machine does not get to know.
func TestVMLostAnswer(t *testing.T) {
	w := newVMWorld(t)
	command := w.inviteCommand("vendor-b")
	w.relay.set(false, 2*time.Second)
	done := make(chan result, 1)
	go func() { done <- w.root(command) }()
	for deadline := time.Now().Add(vmPatience); w.countEvents(store.EventEnrolled) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("hop has not registered it")
		}
	}
	w.relay.cut()
	r := <-done
	contains(t, "the first time", r, "没有收到 hop 的答复", "请重新执行同一条命令，不会算第二次使用")
	if r.code == 0 || checkCode.MatchString(r.stdout) {
		t.Fatalf("%+v", r)
	}
	w.relay.set(false, 0)
	code := w.enroll(command)
	if want := names.CheckCode(must(w.machineNamed("vendor-b").Key())); code != want {
		t.Errorf("it shows %s, hop has %s", code, want)
	}
	if n := w.countEvents(store.EventEnrolled); n != 1 {
		t.Errorf("registered %d times", n)
	}
	if left := w.mustRoot("find /etc/hop -name 'pending-*'"); left != "" {
		t.Errorf("left: %s", left)
	}
}

// b. Whatever is in the way, the machine stays as it was and it says what is wrong.
func TestVMFailuresLeaveNothing(t *testing.T) {
	w := newVMWorld(t)
	ctx := context.Background()
	invitation := func(name, user string, expires time.Time) string {
		code := names.NewInviteCode()
		w.withStore(func(s *store.Store) {
			made(s.Invite(ctx, store.Invitation{Name: name, LoginUser: user, CodeHash: must(names.HashInviteCode(code)), CodeExpiresAt: expires}, 0, time.Now()))
		})
		return code
	}
	tomorrow := time.Now().Add(24 * time.Hour)
	good, expired, used := invitation("good", "root", tomorrow), invitation("expired", "root", time.Now()), invitation("used", "root", tomorrow)
	w.withStore(func(s *store.Store) {
		must(s.Enroll(ctx, store.Enrollment{CodeHash: must(names.HashInviteCode(used)), Key: newKey(t, w.path("other")).PublicKey(), HostKeys: []ssh.PublicKey{newKey(t, w.path("otherhost")).PublicKey()}}, time.Now()))
	})
	const invalid = "接入码无效、已过期或已用过，请向对方要一条新命令"
	restart := "systemctl start ssh.socket 2>/dev/null; systemctl start ssh 2>/dev/null || systemctl start sshd"
	hide := func(program string) (string, string) {
		return fmt.Sprintf("p=$(command -v %s); mv $p $p.away", program), fmt.Sprintf("p=$(command -v %s.away); mv $p ${p%%.away}", program)
	}
	type trial struct {
		name, prepare, restore string
		command                string
		says                   []string
	}
	trials := []trial{
		{name: "expired", command: w.script(expired), says: []string{invalid}},
		{name: "used", command: w.script(used), says: []string{invalid}},
		{name: "never given out", command: w.script(names.NewInviteCode()), says: []string{invalid}},
		{name: "not a code", command: w.script("7F3K-92Q"), says: []string{"接入码是 8 个字母和数字"}},
		{name: "not root", command: "runuser -u nobody -- bash -c '" + w.script(good) + "'", says: []string{"要用 root 执行", "sudo bash"}},
		{name: "no systemd", command: "unshare -m bash -c 'mount -t tmpfs none /run/systemd; " + w.script(good) + "'", says: []string{"没有使用 systemd"}},
		{name: "no such user", command: w.script(invitation("nouser", "somebody", tomorrow)), says: []string{"没有 somebody 这个用户", "ssh hop refuse nouser", "ssh hop invite nouser --user"}},
		{name: "user without a shell", command: w.script(invitation("noshell", "nobody", tomorrow)), says: []string{"用户 nobody 不能登录"}},
	}
	for program, says := range map[string]string{"ssh": "没有 ssh 和 ssh-keygen 命令", "ssh-keygen": "没有 ssh 和 ssh-keygen 命令", "sshd": "没有 sshd"} {
		prepare, restore := hide(program)
		trials = append(trials, trial{name: "no " + program, prepare: prepare, restore: restore, command: w.script(good), says: []string{says, "install -y openssh"}})
	}
	trials = append(trials, trial{name: "sshd is not running", prepare: "systemctl stop ssh.socket 2>/dev/null; systemctl stop ssh 2>/dev/null || systemctl stop sshd",
		restore: restart, command: w.script(good), says: []string{"sshd 没有响应（127.0.0.1 的 22 端口：连接被拒绝）", "systemctl restart ssh"}})
	try := func(c trial) {
		t.Helper()
		w.mustRoot(c.prepare)
		before := w.snapshot()
		r := w.root(c.command)
		if r.code == 0 || r.code == 127 {
			t.Errorf("%s: exit code %d", c.name, r.code)
		}
		contains(t, c.name, r, append(c.says, "没有改动")...)
		w.wantSame(c.name, before)
		w.mustRoot(c.restore)
		t.Logf("%s:\n%s%s", c.name, r.stdout, r.stderr)
	}
	for _, c := range trials {
		try(c)
	}

	w.relay.refuse()
	try(trial{name: "hop refuses", command: w.script(good), says: []string{"连不上 " + hostOfVM, "连接被拒绝", "防火墙"}})
	w.relay.listen()
	w.relay.set(true, 0)
	try(trial{name: "hop is silent", command: w.script(good), says: []string{"连不上 " + hostOfVM, "没有回应", "防火墙"}})
	w.relay.set(false, 0)

	for _, c := range []struct{ name, options, says string }{
		{"no public keys", "PubkeyAuthentication no", "sshd 不允许用公钥登录"},
		{"no root", "PermitRootLogin no", "sshd 禁止 root 登录（PermitRootLogin no）"},
		{"root is not on the list", "AllowUsers somebody", "不允许用户 root 登录"},
	} {
		restore := w.sshdOptions(c.options)
		try(trial{name: c.name, command: w.script(invitation(strings.ReplaceAll(c.name, " ", "-"), "root", tomorrow)), says: []string{c.says}})
		restore()
	}
	// After all that, the good code still works.
	w.enroll(w.script(good))
}

// f. One thing is wrong at a time.
func TestVMCheck(t *testing.T) {
	w := newVMWorld(t)
	look := func(what string, code int, says ...string) {
		t.Helper()
		before := w.snapshot()
		r := w.root(w.script("--check"))
		contains(t, what, r, says...)
		if r.code != code {
			t.Errorf("%s: exit code %d, want %d", what, r.code, code)
		}
		w.wantSame(what, before)
		t.Logf("%s:\n%s%s", what, r.stdout, r.stderr)
	}
	look("not enrolled", 1, "这台机器还没有接入 hop", "条件都满足")
	code := w.enroll(w.inviteCommand("vendor-b"))
	look("not confirmed", 1, "[正常] hop 认得这台机器", "对方还没有确认这台机器")
	if r := w.alice.run("hop", "confirm", "vendor-b", code); r.code != 0 {
		t.Fatalf("%+v", r)
	}
	w.waitReachable("vendor-b")
	look("all is well", 0, "结论：一切正常，对方可以登录：ssh vendor-b.hop")

	w.mustRoot(`sed -i '/ hop:alice$/d' /root/.ssh/authorized_keys`)
	look("lost key", 1, "登录公钥里缺了这些人的：alice", "结论：有 1 处异常")
	w.mustRoot(w.script())

	w.mustRoot("systemctl stop hop-dial")
	look("stopped", 1, "[异常] 系统服务 hop-dial.service 没有在运行", "结论：有 1 处异常")
	w.mustRoot(w.script())

	w.mustRoot("systemctl stop ssh.socket 2>/dev/null; systemctl stop ssh 2>/dev/null || systemctl stop sshd")
	look("no sshd", 1, "[异常] sshd 没有响应", "结论：有 1 处异常")
	w.mustRoot("systemctl start ssh.socket 2>/dev/null; systemctl start ssh 2>/dev/null || systemctl start sshd")

	w.relay.refuse()
	look("hop refuses", 1, "[异常] 连不上 "+hostOfVM, "但能访问 "+w.publicURL)
	w.relay.listen()
	w.waitReachable("vendor-b")

	if r := w.alice.run("hop", "revoke", "vendor-b"); r.code != 0 {
		t.Fatalf("%+v", r)
	}
	look("revoked", 1, "[异常] hop 不接受这台机器的密钥，它可能已经被吊销")
	if r := w.root(w.script()); r.code == 0 || !strings.Contains(r.stderr, "没有改动任何东西") {
		t.Errorf("repairing a revoked machine: %+v", r)
	}
}

func TestVMUnusualMachines(t *testing.T) {
	w := newVMWorld(t)
	user := strings.TrimSpace(w.mustRoot(`echo $SUDO_USER`))
	address := strings.TrimSpace(w.mustRoot(`ip -4 -o route get 192.168.5.2 | sed 's/.* src \([^ ]*\) .*/\1/'`))
	for _, c := range []struct {
		name, options, login string
		target               string
	}{
		{"port", "Port 2222", "root", "127.0.0.1:2222"},
		{"address", "ListenAddress " + address, "root", address + ":22"},
		{"noroot", "PermitRootLogin no", user, "127.0.0.1:22"},
	} {
		before := w.snapshot()
		restore := w.sshdOptions(c.options)
		w.connect(c.name, "--user", c.login)
		if r := w.alice.run(c.login+"@"+c.name+".hop", "id -un"); r.stdout != c.login+"\n" {
			t.Errorf("%s: %+v", c.name, r)
		}
		if got := w.mustRoot("cat /etc/systemd/system/hop-dial.service"); !strings.Contains(got, " -R 22:"+c.target+" ") {
			t.Errorf("%s: no %s in\n%s", c.name, c.target, got)
		}
		r := w.root(w.script("--check"))
		contains(t, c.name, r, "结论：一切正常")
		if r := w.root(w.script("--uninstall")); r.code != 0 {
			t.Errorf("%s: %+v", c.name, r)
		}
		restore()
		w.wantSame(c.name, before)
	}
}

func TestVMOtherKeysStayAsTheyAre(t *testing.T) {
	// In two parts, because hop answers a machine ten times a minute.
	t.Run("one", func(t *testing.T) { testOtherKeys(t, 0) })
	t.Run("two", func(t *testing.T) { testOtherKeys(t, 1) })
}

func testOtherKeys(t *testing.T, part int) {
	w := newVMWorld(t)
	w.connect("vendor-b")
	w.mustRoot("cp -p /root/.ssh/authorized_keys /tmp/keys")
	defer w.mustRoot("cat /tmp/keys >/root/.ssh/authorized_keys; rm /tmp/keys")
	alice := w.alice.key.line() + " hop:alice"
	other := func(name string) string { return newKey(t, w.path("key-"+name)).line() }
	a, b := other("a"), other("b")
	for i, c := range []struct{ name, before, after string }{
		{"empty", "", alice + "\n"},
		{"no line end", a + " a", a + " a\n" + alice + "\n"},
		{"comments and blank lines", "# keys\n\n" + a + " a\n  # end\n", "# keys\n\n" + a + " a\n  # end\n" + alice + "\n"},
		{"there with another comment", w.alice.key.line() + " alice@laptop\n", w.alice.key.line() + " alice@laptop\n"},
		{"restricted by the administrator", `from="127.0.0.1",no-pty ` + alice + "\n", `from="127.0.0.1",no-pty ` + alice + "\n"},
		{"disabled by the administrator", "#" + alice + "\n", "#" + alice + "\n" + alice + "\n"},
		{"somebody who is gone", b + " hop:bob\n" + a + " a\n", a + " a\n" + alice + "\n"},
		{"somebody with options who is gone", a + " a\nno-pty " + b + " hop:bob\n" + alice + "\n", a + " a\n" + alice + "\n"},
		{"the key of alice under an old name", w.alice.key.line() + " hop:alicia\n", alice + "\n"},
		{"an old key of alice", b + " hop:alice\n", alice + "\n"},
		{"looks similar", b + " myhop:bob\n" + a + " hop: bob\n", b + " myhop:bob\n" + a + " hop: bob\n" + alice + "\n"},
	} {
		if i%2 != part {
			continue
		}
		w.mustRoot("cat >/root/.ssh/authorized_keys <<'END'\n" + c.before + "\nEND\ntruncate -s -1 /root/.ssh/authorized_keys")
		r := w.root(w.script())
		if got := w.mustRoot("cat /root/.ssh/authorized_keys; stat -c '%a %U' /root/.ssh/authorized_keys"); r.code != 0 || got != c.after+"600 root\n" {
			t.Errorf("%s: exit code %d\n%s\nwant\n%s\n%s", c.name, r.code, got, c.after, r.stderr)
		}
	}
	// A link stays one.
	w.mustRoot("cp /root/.ssh/authorized_keys /root/keys-elsewhere; echo '" + b + " hop:bob' >>/root/keys-elsewhere; ln -sf /root/keys-elsewhere /root/.ssh/authorized_keys")
	w.mustRoot(w.script())
	if got := w.mustRoot("readlink /root/.ssh/authorized_keys; grep -c ' hop:bob' /root/keys-elsewhere || true"); got != "/root/keys-elsewhere\n0\n" {
		t.Errorf("%s", got)
	}
	w.mustRoot("rm /root/.ssh/authorized_keys /root/keys-elsewhere; (umask 077; touch /root/.ssh/authorized_keys)")
}

// The next three take their time, each in a virtual machine of its own.

func TestSlowVMOutage(t *testing.T) {
	w := newVMWorld(t)
	w.connect("vendor-b")
	pid := w.pid()
	rule := func(action string) string {
		return fmt.Sprintf("iptables -%[1]s OUTPUT -p tcp --dport %[2]d -j DROP && iptables -%[1]s INPUT -p tcp --sport %[2]d -j DROP", action, w.relay.port)
	}
	w.mustRoot("command -v iptables >/dev/null || dnf install -y iptables-nft >/dev/null; " + rule("I"))
	began := time.Now()
	w.waitOffline("vendor-b")
	t.Logf("offline after %s", time.Since(began).Round(time.Second))
	time.Sleep(5*time.Minute - time.Since(began))
	w.mustRoot(rule("D"))
	back := time.Now()
	w.waitReachable("vendor-b")
	t.Logf("back %s after the network, process %s, before %s", time.Since(back).Round(time.Second), w.pid(), pid)
	if r := w.alice.run("root@vendor-b.hop", "true"); r.code != 0 {
		t.Errorf("%+v", r)
	}
}

func (w *vmWorld) reboot() {
	w.Helper()
	id := w.mustRoot("cat /proc/sys/kernel/random/boot_id")
	w.root("systemctl reboot")
	for deadline := time.Now().Add(vmPatience); ; time.Sleep(time.Second) {
		exit := append(w.login[:len(w.login)-1:len(w.login)-1], "-O", "exit", w.login[len(w.login)-1])
		runProgram(w.T, "", exit...) // the shared connection does not notice that it is dead
		r := runProgramFor(w.T, time.Minute, "", append(w.login[:len(w.login):len(w.login)], "cat", "/proc/sys/kernel/random/boot_id")...)
		if r.code == 0 && r.stdout != id {
			return
		}
		if time.Now().After(deadline) {
			w.Fatalf("it does not come back: %+v", r)
		}
	}
}

func TestSlowVMReboot(t *testing.T) {
	w := newVMWorld(t)
	w.connect("vendor-b")
	w.reboot()
	up := time.Now()
	w.waitReachable("vendor-b")
	t.Logf("online %s after it could be reached again", time.Since(up).Round(time.Second))
	const id = "cat /proc/sys/kernel/random/boot_id"
	if r := w.alice.run("root@vendor-b.hop", id); r.stdout != w.mustRoot(id) {
		t.Errorf("%+v", r)
	}
}

// The machine starts without any network, which comes a minute and a half later.
func TestSlowVMBootWithoutNetwork(t *testing.T) {
	w := newVMWorld(t)
	w.connect("vendor-b")
	const without = 90
	w.mustRoot(fmt.Sprintf(`
for s in systemd-networkd NetworkManager networking; do systemctl is-active --quiet $s && service=$s; done
[ -n "$service" ]
systemctl disable $service.service $service.socket 2>/dev/null
systemctl mask --quiet $service.service
cat >/etc/systemd/system/late-network.service <<END
[Service]
Type=oneshot
ExecStart=/bin/sh -c 'ip -br address >/root/network-at-boot; sleep %d; systemctl unmask $service.service; systemctl enable --now $service.service; systemctl disable late-network'
[Install]
WantedBy=multi-user.target
END
systemctl enable late-network`, without))
	w.reboot()
	w.waitReachable("vendor-b")
	log := w.mustRoot("cat /root/network-at-boot; echo; cut -d' ' -f1 /proc/uptime; journalctl -b -u hop-dial -o short-monotonic --no-pager | head -40; rm /root/network-at-boot /etc/systemd/system/late-network.service")
	t.Logf("%s", log)
	if addresses, _, _ := strings.Cut(log, "\n\n"); strings.Contains(addresses, "192.168.5.") {
		t.Errorf("the network was there from the start:\n%s", addresses)
	}
	if r := w.alice.run("root@vendor-b.hop", "true"); r.code != 0 {
		t.Errorf("%+v", r)
	}
}
