package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/store"
)

// The install script as somebody who is not root, and as root where there is no
// systemd: everything goes into the home directory.

func TestVMUserFromInviteToUninstall(t *testing.T) {
	w := newVMWorld(t)
	deploy := w.user("deploy")
	before := w.snapshot()

	command := w.inviteCommand("vendor-b", "--user", "deploy")
	code, shows := deploy.enroll(command)
	t.Logf("%s", shows)
	contains(t, "enrolling", result{stdout: shows}, "做了这些：\n- 把连接程序和这台机器的密钥放在了 /home/deploy/.config/hop\n- 给用户 deploy 加上了登录公钥：alice\n- 启动了连接",
		"\n\n已经登记，这台机器在 hop 里叫 vendor-b，登录用户是 deploy。\n")
	if again, _ := deploy.enroll(command); again != code {
		t.Errorf("the same command shows %s and then %s", code, again)
	}
	began := time.Now()
	deploy.confirm("vendor-b", code)
	deploy.wantLogin("vendor-b")
	if took := time.Since(began); took > 30*time.Second {
		t.Errorf("a login %s after the confirmation", took)
	} else {
		t.Logf("a login %s after the confirmation", took.Round(100*time.Millisecond))
	}
	pid := deploy.pid()
	if again, _ := deploy.enroll(command); again != code || deploy.pid() != pid {
		t.Errorf("once it is confirmed, the same command shows %s instead of %s, and the program is %s instead of %s", again, code, deploy.pid(), pid)
	}
	w.wantFilesToTravel("deploy@vendor-b.hop")
	if left := w.mustRoot("loginctl list-sessions --no-legend | grep -w deploy || true; ls -d /tmp/hop.* 2>/dev/null || true"); left != "" {
		t.Errorf("everybody has logged out, but there is\n%s", left)
	}
	if got := w.mustRoot(`cd /home/deploy; stat -c '%n %U %a' .config/hop .config/hop/* .ssh/authorized_keys | grep -v ' deploy 600$'`); got != ".config/hop deploy 700\n.config/hop/dial deploy 700\n" {
		t.Errorf("%s", got)
	}

	// Repairing changes what is wrong and nothing else.
	nothing := func(when string) {
		t.Helper()
		pid := deploy.pid()
		if r := deploy.run(w.script()); r.code != 0 || r.stdout != "没有需要修复的，什么都没改。\n" || deploy.pid() != pid {
			t.Errorf("%s, nothing to repair: %+v", when, r)
		}
	}
	nothing("enrolled")
	deploy.must(`sed -i '/ hop:alice$/d' ~/.ssh/authorized_keys`)
	w.person("bob")
	contains(t, "a lost key and a new person", deploy.run(w.script()), "给用户 deploy 加上了登录公钥：alice、bob")
	w.alice.run("hop", "person", "rm", "bob").want(t, 0, "")
	contains(t, "a removed person", deploy.run(w.script()), "从用户 deploy 的登录公钥里删掉了：bob")
	if got := deploy.keys(); strings.Contains(got, "hop:bob") || !strings.HasPrefix(got, deploy.key.line()+" their own key\n") || !strings.Contains(got, "hop:alice") {
		t.Errorf("%s", got)
	}
	if deploy.pid() != pid {
		t.Error("the program was restarted for keys")
	}

	// The program is gone, and so is the machine's connection.
	deploy.must("systemctl --user stop hop-dial 2>/dev/null; pkill -f 'hop/dial --foreground'; rm ~/.config/hop/dial ~/.config/hop/known_hosts; sleep 1")
	contains(t, "a lost program", deploy.run(w.script()), "写好了 /home/deploy/.config/hop/dial", "写好了 /home/deploy/.config/hop/known_hosts", "启动了连接")
	w.waitReachable("vendor-b")
	nothing("repaired")
	w.restartHop() // it answers a machine ten times a minute
	w.waitOffline("vendor-b")
	w.waitReachable("vendor-b")

	// Through hop, with a change that needs a restart.
	pid = deploy.pid()
	deploy.must("echo '# changed' >>~/.config/hop/dial")
	r := deploy.throughHop("vendor-b", w.script())
	contains(t, "through hop", r, "写好了 /home/deploy/.config/hop/dial", "连接会在 2 秒后重启")
	if r.code != 0 {
		t.Errorf("through hop: %+v", r)
	}
	deploy.waitRestart("vendor-b", pid)
	deploy.wantLogin("vendor-b")
	nothing("restarted")

	// Nothing is left.
	r = deploy.run(w.script("--uninstall"))
	t.Logf("%s%s", r.stdout, r.stderr)
	contains(t, "uninstall", r, "从 deploy 的登录公钥里删掉了 alice", "删掉了 /home/deploy/.config/hop", "卸载完成", "ssh hop revoke vendor-b")
	if r.code != 0 {
		t.Errorf("uninstall: %+v", r)
	}
	w.wantSame("after uninstalling", before)
	if r := deploy.run(w.script("--uninstall")); r.code != 0 || !strings.Contains(r.stdout, "没有要删除的") {
		t.Errorf("uninstalling again: %+v", r)
	}
}

// With another command the machine gets another name, and nothing of the old one stays.
func TestVMUserEnrollsAgain(t *testing.T) {
	w := newVMWorld(t)
	deploy := w.user("deploy")
	before := w.snapshot()
	deploy.connect("vendor-b")
	pid := deploy.pid()
	w.alice.run("hop", "revoke", "vendor-b").want(t, 0, "")
	r := deploy.run(w.script())
	contains(t, "repairing a revoked machine", r, "hop 不接受这台机器的密钥", "ssh hop invite")

	code, shows := deploy.enroll(w.inviteCommand("vendor-c", "--user", "deploy"))
	t.Logf("%s", shows)
	contains(t, "enrolling again", result{stdout: shows}, "这台机器在 hop 里叫 vendor-c", "它原来叫 vendor-b，那条记录不再有用", "连接会在 2 秒后重启")
	deploy.waitRestart("", pid)
	deploy.confirm("vendor-c", code)
	deploy.wantStartup("vendor-c", startupWords[store.StartupService], store.StartupService)
	deploy.wantLogin("vendor-c")
	contains(t, "checking", deploy.run(w.script("--check")), "它在 hop 里叫 vendor-c", "结论：一切正常")
	if got := deploy.keys(); strings.Count(got, "\n") != 2 {
		t.Errorf("%s", got)
	}
	deploy.must(w.script("--uninstall"))
	w.wantSame("after uninstalling", before)
}

// The login that uninstalls ends in the middle of it.
func TestVMUserUninstallThroughHop(t *testing.T) {
	w := newVMWorld(t)
	w.needCron()
	for _, service := range []bool{true, false} {
		w.allow(service, true)
		deploy := w.user("deploy")
		w.mustRoot("rm -r /home/deploy/.ssh")
		before := w.snapshot()
		code := checkCode.FindStringSubmatch(w.mustRoot("su - deploy -c \"" + noProxy + w.inviteCommand("vendor-b", "--user", "deploy") + "\""))
		deploy.confirm("vendor-b", code[1])
		contains(t, "uninstall", deploy.throughHop("vendor-b", w.script("--uninstall")), "这次登录现在会断开", "ssh hop revoke vendor-b")
		for deadline := time.Now().Add(vmPatience); w.root("pgrep -u deploy -f 'hop/dial|machine@|sleep'").code == 0; time.Sleep(200 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("it does not finish")
			}
		}
		w.wantSame(fmt.Sprintf("after uninstalling, service %v", service), before)
		w.alice.run("hop", "revoke", "vendor-b").want(t, 0, "")
		w.mustRoot(removeUsers)
	}
}

// Also when somebody has already deleted a part of it by hand.
func TestVMUserUninstallWhatIsDamaged(t *testing.T) {
	w := newVMWorld(t)
	w.needCron()
	deploy := w.user("deploy")
	w.allow(true, true)
	before := w.snapshot()
	for _, c := range []struct {
		name    string
		service bool
		damage  string
		says    string
	}{
		{"no-directory", true, "rm -r ~/.config/hop", "loginctl disable-linger deploy"},
		{"no-directory-cron", false, "rm -r ~/.config/hop", "从 deploy 的 crontab 里删掉了启动连接的两行"},
		{"no-service-file", true, "rm ~/.config/systemd/user/hop-dial.service; systemctl --user daemon-reload", ""},
		{"no-program", false, "rm ~/.config/hop/dial; pkill -KILL -f 'hop/dial --foreground'", ""},
	} {
		w.allow(c.service, !c.service)
		deploy.connect(c.name)
		deploy.must(c.damage)
		r := deploy.run(w.script("--uninstall"))
		contains(t, c.name, r, "从 deploy 的登录公钥里删掉了 alice", "卸载完成", c.says)
		if r.code != 0 {
			t.Errorf("%s: %+v", c.name, r)
		}
		if c.name == "no-directory" { // what it was before is written down there
			deploy.must("loginctl --no-ask-password disable-linger deploy")
		}
		if strings.HasPrefix(c.name, "no-directory") {
			deploy.must("cd ~/.config; rmdir systemd/user/default.target.wants systemd/user systemd 2>/dev/null; rmdir ~/.config")
		}
		w.allow(true, true)
		w.wantSame(c.name, before)
	}
}

// Every combination of what root allows, and that a repair notices when it changes.
func TestVMUserStartups(t *testing.T) {
	w := newVMWorld(t)
	w.needCron()
	deploy := w.user("deploy")
	for i, c := range []struct {
		service, cron bool
		want          string
	}{
		{true, true, store.StartupService},
		{true, false, store.StartupService},
		{false, true, store.StartupCron},
		{false, false, store.StartupManual},
	} {
		w.allow(c.service, c.cron)
		if c.cron {
			w.mustRoot("printf '# mine\\n0 5 * * * true\\n' | runuser -u deploy -- crontab -")
		}
		before := w.snapshot()
		name := fmt.Sprintf("vendor-%d", i)
		shows := deploy.connect(name)
		t.Logf("service %v, cron %v:\n%s", c.service, c.cron, shows)
		deploy.wantStartup(name, shows, c.want)
		deploy.wantLogin(name)
		contains(t, "checking", deploy.run(w.script("--check")), "[正常] 连接程序在运行", "结论：")
		deploy.must(w.script("--uninstall"))
		w.wantSame(name, before)
		w.mustRoot("crontab -r -u deploy 2>/dev/null || true")
	}

	w.restartHop()
	before := w.snapshot()
	deploy.wantStartup("later", deploy.connect("later"), store.StartupManual)
	for _, c := range []struct {
		service, cron bool
		want, says    string
	}{
		{false, true, store.StartupCron, "设好了开机自启（deploy 的定时任务）"},
		{true, true, store.StartupService, "设好了开机自启（deploy 自己的服务 hop-dial）"},
	} {
		w.allow(c.service, c.cron)
		pid := deploy.pid()
		r := deploy.throughHop("later", w.script())
		contains(t, "repairing", r, c.says)
		if c.want == store.StartupService {
			deploy.waitRestart("later", pid)
		}
		deploy.wantStartup("later", startupWords[c.want], c.want)
		if r := deploy.run(w.script()); r.stdout != "没有需要修复的，什么都没改。\n" {
			t.Errorf("repairing again: %+v", r)
		}
		contains(t, "checking", deploy.run(w.script("--check")), "[正常] 机器重启后会自己连上", "结论：一切正常")
		deploy.wantLogin("later")
	}
	deploy.must(w.script("--uninstall"))
	w.allow(false, false)
	w.wantSame("after all that", before)

	// Whoever comes with su has no login of their own, and the variables of somebody else.
	w.restartHop()
	w.allow(true, false)
	before = w.snapshot()
	for i, as := range []string{"su deploy -c", "sudo -u deploy bash -c"} {
		name := fmt.Sprintf("su-%d", i)
		r := w.root("export HOME=/root XDG_RUNTIME_DIR=/run/user/0; " + as + " \"" + noProxy + w.inviteCommand(name, "--user", "deploy") + "\"")
		code := checkCode.FindStringSubmatch(r.stdout)
		if code == nil {
			t.Fatalf("%s: %+v", as, r)
		}
		deploy.confirm(name, code[1])
		deploy.wantStartup(name, r.stdout, store.StartupService)
		deploy.must(w.script("--uninstall"))
		w.wantSame(as, before)
	}
}

var startupWords = map[string]string{store.StartupCron: "（deploy 的定时任务）", store.StartupService: "（deploy 自己的服务 hop-dial）"}

// Some machines end everything that people have started when they log out.
func TestVMUserLogoutEndsPrograms(t *testing.T) {
	w := newVMWorld(t)
	w.needCron()
	deploy := w.user("deploy")
	w.mustRoot("mkdir -p /etc/systemd/logind.conf.d; printf '[Login]\\nKillUserProcesses=yes\\n' >/etc/systemd/logind.conf.d/hop-test.conf; systemctl restart systemd-logind")
	const warning = "deploy 退出登录时，这台机器会结束 deploy 的所有程序"
	w.allow(false, false)
	_, shows := deploy.enroll(w.inviteCommand("by-hand", "--user", "deploy"))
	contains(t, "by hand", result{stdout: shows}, warning, "只有 deploy 登录着的时候才能连上", "  ~/.config/hop/dial\n")
	deploy.must(w.script("--uninstall"))
	w.allow(false, true)
	_, shows = deploy.enroll(w.inviteCommand("cron", "--user", "deploy"))
	contains(t, "cron", result{stdout: shows}, warning, "5 分钟内定时任务会重新启动它")
	deploy.must(w.script("--uninstall"))
	w.allow(true, true)
	if shows := deploy.connect("service"); strings.Contains(shows, warning) {
		t.Errorf("a service does not end: %s", shows)
	}
	deploy.wantLogin("service")
}

// The invitation is for root, and deploy runs it.
func TestVMUserIsAsked(t *testing.T) {
	w := newVMWorld(t)
	deploy := w.user("deploy")
	command := w.inviteCommand("vendor-b")
	before := w.snapshot()
	const question = `这条命令是让对方以 root 登录这台机器的，但现在执行它的是 deploy。

  1  用 deploy 接入：对方以后以 deploy 登录，不需要 root 权限
  2  先不接入：有 root 权限的话，把命令里的 bash 换成 sudo bash 再执行

输入 1 或 2：`
	const declined = "没有接入，也没有改动这台机器。同一条命令还能用。"
	unchanged := func(name string) {
		t.Helper()
		w.wantSame(name, before)
		if m := w.machineNamed("vendor-b"); m.Status != store.StatusInvited || m.LoginUser != "root" {
			t.Errorf("%s: hop has %+v", name, m)
		}
	}
	for _, c := range []struct {
		name  string
		types []string
		says  string
	}{
		{"two", []string{"2\n"}, declined},
		{"nothing", []string{"\n", "\n", "\n"}, declined},
		{"something else", []string{"3\n", "yes\n", "12\n"}, declined},
		{"end of input", []string{"\x04"}, declined},
		{"Ctrl-C", []string{"\x03"}, "已经停下，没有改动这台机器。同一条命令还能用。"},
	} {
		at := deploy.terminal(command)
		at.expect(question, 1)
		for i, keys := range c.types {
			at.expect("输入 1 或 2：", i+1)
			at.types(keys)
		}
		r := at.end()
		contains(t, c.name, r, c.says)
		if r.code == 0 {
			t.Errorf("%s: exit code 0", c.name)
		}
		t.Logf("%s, exit code %d:\n%s", c.name, r.code, r.stdout)
		unchanged(c.name)
		w.forgive() // nobody types this fast
	}
	w.restartHop() // it answers a machine ten times a minute
	at := deploy.terminal(command)
	at.expect(question, 1)
	at.hangUp()
	deploy.waitScripts()
	unchanged("the connection breaks")

	r := deploy.run(command)
	contains(t, "no terminal", r, "这里没有终端", "没有改动这台机器", "把登录用户填成 deploy", "sudo bash")
	if r.code == 0 {
		t.Errorf("no terminal: exit code 0")
	}
	t.Logf("no terminal:\n%s", r.stderr)
	unchanged("no terminal")

	at = deploy.terminal(command)
	at.expect(question, 1)
	at.types("什么\n")
	at.expect("输入 1 或 2：", 2)
	at.types("1\n")
	r = at.end()
	code := checkCode.FindStringSubmatch(r.stdout)
	if r.code != 0 || code == nil {
		t.Fatalf("one: %+v", r)
	}
	contains(t, "one", r, "登录用户是 deploy")
	contains(t, "hop show", w.alice.run("hop", "show", "vendor-b"), "放行后以 deploy 登录，不能以 root 登录")
	deploy.confirm("vendor-b", code[1])
	deploy.wantLogin("vendor-b")
}

// Whatever is in the way, the machine stays as it was and it says what is wrong.
func TestVMUserFailuresLeaveNothing(t *testing.T) {
	w := newVMWorld(t)
	deploy := w.user("deploy")
	w.user("maria")
	ctx := context.Background()
	tomorrow := time.Now().Add(24 * time.Hour)
	invitation := func(name, user string, expires time.Time) string {
		code := names.NewInviteCode()
		w.withStore(func(s *store.Store) {
			made(s.Invite(ctx, store.Invitation{Name: name, LoginUser: user, CodeHash: must(names.HashInviteCode(code)), CodeExpiresAt: expires}, 0, time.Now()))
		})
		return w.script(code)
	}
	good := invitation("good", "deploy", tomorrow)
	used := names.NewInviteCode()
	w.withStore(func(s *store.Store) {
		made(s.Invite(ctx, store.Invitation{Name: "used", LoginUser: "deploy", CodeHash: must(names.HashInviteCode(used)), CodeExpiresAt: tomorrow}, 0, time.Now()))
		must(s.Enroll(ctx, store.Enrollment{CodeHash: must(names.HashInviteCode(used)), Key: newKey(t, w.path("other")).PublicKey(), HostKeys: []ssh.PublicKey{newKey(t, w.path("otherhost")).PublicKey()}}, time.Now()))
	})
	// Only then does the script know which setting it is.
	readable := w.root("runuser -u deploy -- test -r /etc/ssh/sshd_config").code == 0
	setting := func(readable_, unreadable string) string {
		if readable {
			return readable_
		}
		return unreadable
	}
	const invalid = "接入码无效、已过期或已用过，请向对方要一条新命令"
	const refused = "sshd 不让 deploy 用公钥登录。是哪条设置不允许，要请机器的管理员查看，hop 绕不过去。sshd 的原话：deploy@127.0.0.1: Permission denied"
	stopSSHD := "systemctl stop ssh.socket 2>/dev/null; systemctl stop ssh 2>/dev/null || systemctl stop sshd"
	startSSHD := "systemctl start ssh.socket 2>/dev/null; systemctl start ssh 2>/dev/null || systemctl start sshd"
	const hopLine = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8g hop:alice"
	for i, c := range []struct {
		name, prepare, restore string
		sshd                   string // a setting
		command                string
		says                   []string
	}{
		{name: "expired", command: invitation("expired", "deploy", time.Now()), says: []string{invalid}},
		{name: "used", command: w.script(used), says: []string{invalid}},
		{name: "not a code", command: w.script("7F3K-92Q"), says: []string{"接入码是 8 个字母和数字"}},
		{name: "for somebody else", command: invitation("maria", "maria", tomorrow), says: []string{"要用 maria 执行，但现在执行它的是 deploy", "请用 maria 执行同一条命令"}},
		{name: "for somebody who does not exist", command: invitation("nobody-there", "somebody", tomorrow), says: []string{"没有 somebody 这个用户", "请对方换一个登录用户"}},
		{name: "sshd is not running", prepare: stopSSHD, restore: startSSHD, says: []string{"找不到这台机器的登录服务 sshd", "请机器的管理员装好并启动它"}},
		{name: "no public keys", sshd: "PubkeyAuthentication no", says: []string{setting("sshd 不允许用公钥登录（PubkeyAuthentication no）。这要请机器的管理员改 sshd 的设置，hop 绕不过去", refused)}},
		{name: "not on the list", sshd: "AllowUsers root", says: []string{setting("sshd 的配置不允许用户 deploy 登录（AllowUsers", refused)}},
		{name: "keys are elsewhere", sshd: "AuthorizedKeysFile /etc/ssh/keys-of-%u", says: []string{setting("sshd 从 /etc/ssh/keys-of-deploy 读取 deploy 的登录公钥，deploy 改不了它", refused)}},
		{name: "home cannot be written", prepare: "chown root /home/deploy", restore: "chown deploy /home/deploy", says: []string{"deploy 写不了 /home/deploy，它属于用户 root"}},
		{name: "keys cannot be written", prepare: "chown root /home/deploy/.ssh/authorized_keys", restore: "chown deploy /home/deploy/.ssh/authorized_keys", says: []string{"deploy 写不了 /home/deploy/.ssh/authorized_keys，它属于用户 root"}},
		{name: "keys are ignored", prepare: "chmod 777 /home/deploy/.ssh", restore: "chmod 700 /home/deploy/.ssh", says: []string{"/home/deploy/.ssh 允许别的用户写入，sshd 会忽略 deploy 的公钥。修正：chmod go-w /home/deploy/.ssh"}},
		{name: "root has enrolled it for deploy", prepare: "mkdir /etc/hop; echo 'user deploy' >/etc/hop/state; echo '" + hopLine + "' >>/home/deploy/.ssh/authorized_keys", restore: "rm -r /etc/hop; sed -i '/ hop:alice$/d' /home/deploy/.ssh/authorized_keys",
			says: []string{"root 已经把这台机器接入了 hop，而且就是以 deploy 登录的", "先用 root 卸载"}},
		{name: "another machine has the same home", prepare: "sudo -u deploy bash -c 'umask 077; mkdir -p ~/.config/hop; printf \"name web-1\\nuser deploy\\nmachine 0123\\nhostname web-1\\n\" >~/.config/hop/state'", restore: "rm -r /home/deploy/.config",
			says: []string{"另一台机器（web-1）", "只能接入其中一台"}},
		{name: "a name that hop does not take", prepare: "sed -i 's/^deploy:/deploy@example.com:/' /etc/passwd", restore: "sed -i 's/^deploy@example.com:/deploy:/' /etc/passwd", says: []string{"hop 不支持 deploy@example.com 这样的用户名"}},
		{name: "a home that hop does not take", prepare: "mkdir '/home/deploy/我的 文件'; sed -i 's#:/home/deploy:#:/home/deploy/我的 文件:#' /etc/passwd", restore: "sed -i 's#:/home/deploy/我的 文件:#:/home/deploy:#' /etc/passwd; rmdir '/home/deploy/我的 文件'",
			says: []string{"hop 不支持 /home/deploy/我的 文件 这样的家目录"}},
	} {
		if i%7 == 6 {
			w.restartHop()
		}
		restoreSSHD := func() {}
		if c.sshd != "" {
			restoreSSHD = w.sshdOptions(c.sshd)
		}
		w.mustRoot(c.prepare)
		if c.command == "" {
			c.command = good
		}
		before := w.snapshot()
		r := w.root("cd /; setpriv --reuid=$(stat -c %u /home/deploy/.bashrc) --regid=$(stat -c %g /home/deploy/.bashrc) --clear-groups bash -s <<'END'\n" + noProxy + c.command + "\nEND")
		t.Logf("%s:\n%s%s", c.name, r.stdout, r.stderr)
		if r.code == 0 || r.code == 127 {
			t.Errorf("%s: exit code %d", c.name, r.code)
		}
		contains(t, c.name, r, append(c.says, "没有改动")...)
		w.wantSame(c.name, before)
		w.mustRoot(c.restore)
		restoreSSHD()
		w.forgive()
	}
	if w.hasPenalties() {
		before := w.snapshot()
		w.mustRoot(`for _ in {1..30}; do timeout 5 bash -c 'exec 3<>/dev/tcp/127.0.0.1/22; read -r _ <&3'; done; true`)
		r := deploy.run(good)
		contains(t, "too many connections", r, "sshd 暂时拒绝所有登录", "过几分钟会自己恢复", "没有改动")
		t.Logf("too many connections:\n%s", r.stderr)
		w.wantSame("too many connections", before)
		w.forgive()
	}
	w.relay.refuse()
	before := w.snapshot()
	contains(t, "hop refuses", deploy.run(good), "连不上 "+hostOfVM, "没有改动")
	w.wantSame("hop refuses", before)
	w.relay.listen()

	// After all that, the good code still works. And then root cannot have deploy too.
	w.restartHop()
	deploy.enroll(good)
	before = w.snapshot()
	r := w.root(invitation("root-too", "deploy", tomorrow))
	contains(t, "root, too", r, "deploy 已经自己把这台机器接入了 hop", "没有改动这台机器", "ssh hop refuse root-too")
	if r.code == 0 {
		t.Errorf("root, too: %+v", r)
	}
	w.wantSame("root, too", before)
}

// The key that the script tries to log in with is in authorized_keys only for as long
// as that takes, and nothing else in there changes.
func TestVMUserTrialKeyNeverStays(t *testing.T) {
	w := newVMWorld(t)
	deploy := w.user("deploy")
	own := deploy.key.line() + " their own key"
	fails := w.script(names.NewInviteCode()) // only after the login has been tried
	const file = "/home/deploy/.ssh/authorized_keys"
	look := func() string {
		t.Helper()
		return w.mustRoot("cd /home/deploy; stat -c '%n %i %a %U %s' .ssh .ssh/* 2>/dev/null; cat .ssh/authorized_keys 2>/dev/null | base64; readlink .ssh/authorized_keys; find /tmp -maxdepth 1 -name 'hop.*'")
	}
	for i, c := range []struct{ name, prepare string }{
		{"as it is", ""},
		{"no line end", "printf %s '" + own + "' >" + file},
		{"odd lines", "printf '# mine\\r\\n\\n  \\t\\n" + own + "\\r\\nfrom=\"127.0.0.1\",no-pty ssh-ed25519 AAAA x hop-trial-of-somebody\\n\\n\\n' >" + file},
		{"a link", "mv " + file + " /home/deploy/keys; ln -s ../keys " + file},
		{"empty", "rm " + file + " /home/deploy/keys; : >" + file + "; chown deploy:deploy " + file + "; chmod 600 " + file},
		{"no file", "rm " + file},
		{"no directory", "rm -r /home/deploy/.ssh"},
	} {
		if i == 5 {
			w.restartHop()
		}
		w.mustRoot(c.prepare)
		before := look()
		r := w.root("su - deploy <<'END'\n" + noProxy + fails + "\nEND")
		contains(t, c.name, r, "接入码无效")
		if after := look(); after != before {
			t.Errorf("%s: before\n%s\nafter\n%s", c.name, before, after)
		}
		w.forgive()
	}

	// In the middle of trying. The shell takes its time then.
	w.mustRoot(`
install -d -m 700 -o deploy -g deploy /home/deploy/.ssh
echo '` + own + `' >` + file + `; chown deploy:deploy ` + file + `; chmod 600 ` + file + `
! command -v restorecon >/dev/null || restorecon -R /home/deploy/.ssh
printf '#!/bin/bash\ncase "$*" in *hop-trial*) sleep 6 ;; esac\nexec /bin/bash "$@"\n' >/usr/local/bin/slow-shell; chmod 755 /usr/local/bin/slow-shell
usermod -s /usr/local/bin/slow-shell deploy`)
	t.Cleanup(func() { w.mustRoot("rm -f /usr/local/bin/slow-shell") })
	w.restartHop()
	good := w.inviteCommand("vendor-b", "--user", "deploy")
	before := w.snapshot()
	middle := func() *terminal {
		t.Helper()
		at := deploy.terminal(good)
		for deadline := time.Now().Add(vmPatience); !strings.HasSuffix(deploy.keys(), " hop-trial\n"); time.Sleep(100 * time.Millisecond) {
			if at.ended() || time.Now().After(deadline) {
				t.Fatalf("it never tried to log in\n%s", at.shows())
			}
		}
		return at
	}
	at := middle()
	at.types("\x03")
	r := at.end()
	contains(t, "Ctrl-C", r, "已经停下，没有改动这台机器。同一条命令还能用。")
	w.wantSame("Ctrl-C", before)

	middle().hangUp()
	deploy.waitScripts()
	w.wantSame("the login breaks", before)

	at = middle()
	w.relay.refuse()
	r = at.end()
	contains(t, "hop goes away", r, "连不上 "+hostOfVM, "没有改动任何东西")
	w.wantSame("hop goes away", before)
	w.relay.listen()

	at = middle()
	w.mustRoot("pkill -KILL -u deploy -f 'bash -s' && { pkill -KILL -u deploy -x ssh || true; }")
	at.end()
	if !strings.HasSuffix(deploy.keys(), " hop-trial\n") {
		t.Error("this is about a script that cannot clean up")
	}
	deploy.enroll(good)
	if got := deploy.keys(); got != own+"\n"+w.alice.key.line()+" hop:alice\n" {
		t.Errorf("the next one leaves\n%s", got)
	}
}

// hop has registered the machine, but the machine does not get to know.
func TestVMUserLostAnswer(t *testing.T) {
	w := newVMWorld(t)
	deploy := w.user("deploy")
	before := w.snapshot()
	keys := deploy.keys()
	command := w.inviteCommand("vendor-b", "--user", "deploy")
	w.relay.set(false, 2*time.Second)
	done := make(chan result, 1)
	go func() { done <- deploy.run(command) }()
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
	if deploy.keys() != keys || w.root("ls /var/lib/systemd/linger/deploy || crontab -l -u deploy").code == 0 || deploy.pid() != "" {
		t.Errorf("it has set up something: %s", w.snapshot())
	}
	w.relay.set(false, 0)
	code, _ := deploy.enroll(command)
	if want := names.CheckCode(must(w.machineNamed("vendor-b").Key())); code != want {
		t.Errorf("it shows %s, hop has %s", code, want)
	}
	if n := w.countEvents(store.EventEnrolled); n != 1 {
		t.Errorf("registered %d times", n)
	}
	if left := w.mustRoot("find /home/deploy/.config/hop -name 'pending-*'"); left != "" {
		t.Errorf("left: %s", left)
	}
	deploy.must(w.script("--uninstall"))
	w.wantSame("after uninstalling", before)
}

// One thing is wrong at a time.
func TestVMUserCheck(t *testing.T) {
	w := newVMWorld(t)
	w.allow(true, true)
	deploy := w.user("deploy")
	look := func(what string, code int, says ...string) {
		t.Helper()
		before := w.snapshot()
		r := w.root("su - deploy <<'END'\n" + noProxy + w.script("--check") + "\nEND")
		contains(t, what, r, says...)
		if r.code != code {
			t.Errorf("%s: exit code %d, want %d", what, r.code, code)
		}
		w.wantSame(what, before)
		t.Logf("%s:\n%s%s", what, r.stdout, r.stderr)
	}
	look("not enrolled", 1, "这台机器还没有接入 hop", "条件都满足", "能不能用公钥以 deploy 登录")
	code, _ := deploy.enroll(w.inviteCommand("vendor-b", "--user", "deploy"))
	look("not confirmed", 1, "[正常] hop 认得这台机器", "对方还没有确认这台机器", "结论：有 1 处异常")
	deploy.confirm("vendor-b", code)
	look("all is well", 0, "[正常] 机器重启后会自己连上（deploy 自己的服务 hop-dial）", "结论：一切正常，对方可以登录：ssh deploy@vendor-b.hop")
	for _, option := range []string{"--check", "--uninstall", ""} {
		r := w.root(w.script(strings.Fields(option)...))
		contains(t, "root, "+option, r, "这台机器是用 deploy 接入 hop 的，要用这个用户执行同一条命令")
		if r.code == 0 {
			t.Errorf("root, %s: %+v", option, r)
		}
	}

	deploy.must(`sed -i '/ hop:alice$/d' ~/.ssh/authorized_keys`)
	look("lost key", 1, "登录公钥里缺了这些人的：alice", "结论：有 1 处异常")
	deploy.must(w.script())

	w.mustRoot("chmod g+w,o+w /home/deploy/.ssh")
	look("keys are ignored", 1, "[异常] 登录不了：/home/deploy/.ssh 允许别的用户写入", "结论：有 1 处异常")
	w.mustRoot("chmod 700 /home/deploy/.ssh")
	w.restartHop()

	deploy.must("systemctl --user stop hop-dial")
	look("stopped", 1, "[异常] 连接程序没有在运行", "结论：有 1 处异常")
	deploy.must(w.script())
	deploy.must("systemctl --user disable hop-dial")
	look("not at the start", 1, "[异常] 机器重启后不会自己连上", "结论：有 1 处异常")
	contains(t, "repairing that", deploy.run(w.script()), "设好了开机自启")
	pid := deploy.pid()
	deploy.must("rm ~/.config/hop/dial")
	look("no program", 1, "[异常] 连接程序 /home/deploy/.config/hop/dial 不见了")
	deploy.must(w.script())
	deploy.waitRestart("vendor-b", pid)
	w.restartHop()
	w.forgive()

	w.mustRoot("systemctl stop ssh.socket 2>/dev/null; systemctl stop ssh 2>/dev/null || systemctl stop sshd")
	look("no sshd", 1, "[正常] hop 认得这台机器\n[异常] sshd 没有响应（127.0.0.1 的 22 端口：连接被拒绝）\n       先请机器的管理员启动它")
	w.mustRoot("systemctl start ssh.socket 2>/dev/null; systemctl start ssh 2>/dev/null || systemctl start sshd")
	w.relay.refuse()
	look("hop refuses", 1, "[异常] 连不上 "+hostOfVM, "但能访问 "+w.publicURL, "[异常] 连接程序在运行，但是连不上 hop")
	w.relay.listen()
	w.waitReachable("vendor-b")

	w.alice.run("hop", "revoke", "vendor-b").want(t, 0, "")
	look("revoked", 1, "[异常] hop 不接受这台机器的密钥，它可能已经被吊销")
	before := w.snapshot()
	if r := deploy.run(w.script()); r.code == 0 || !strings.Contains(r.stderr, "没有改动任何东西") {
		t.Errorf("repairing a revoked machine: %+v", r)
	}
	w.wantSame("repairing a revoked machine", before)
	deploy.must(w.script("--uninstall"))

	w.connect("of-root")
	contains(t, "root's", deploy.run(w.script("--check")), "这台机器是用 root 接入 hop 的，要用 root 执行")
}

// The script finds the sshd, and knows that a key can be half of what it asks for.
func TestVMUserUnusualMachines(t *testing.T) {
	w := newVMWorld(t)
	deploy := w.user("deploy")
	address := strings.TrimSpace(w.mustRoot(`ip -4 -o route get 192.168.5.2 | sed 's/.* src \([^ ]*\) .*/\1/'`))
	for _, c := range []struct{ name, options, target string }{
		{"port", "Port 2222", "127.0.0.1:2222"},
		{"address", "ListenAddress " + address, address + ":22"},
	} {
		before := w.snapshot()
		restore := w.sshdOptions(c.options)
		r := w.root("su - deploy <<'END'\n" + noProxy + w.inviteCommand(c.name, "--user", "deploy") + "\nEND")
		code := checkCode.FindStringSubmatch(r.stdout)
		if code == nil {
			t.Fatalf("%s: %+v", c.name, r)
		}
		deploy.confirm(c.name, code[1])
		deploy.wantLogin(c.name)
		if got := w.mustRoot("cat /home/deploy/.config/hop/dial"); !strings.Contains(got, " -R 22:"+c.target+" ") {
			t.Errorf("%s: no %s in\n%s", c.name, c.target, got)
		}
		contains(t, c.name, deploy.throughHop(c.name, w.script("--check")), "结论：一切正常")
		w.mustRoot("su - deploy -c \"" + noProxy + w.script("--uninstall") + "\"")
		restore()
		w.wantSame(c.name, before)
	}

	restore := w.sshdOptions("AuthenticationMethods publickey,password\nPasswordAuthentication yes")
	before := w.snapshot()
	r := w.root("su - deploy <<'END'\n" + noProxy + w.inviteCommand("password", "--user", "deploy") + "\nEND")
	contains(t, "a password, too", r, "核对码：", "注意：这台机器的登录服务用了公钥之后还要输密码或验证码，对方经 hop 登录时也要输。")
	if r.code != 0 {
		t.Errorf("a password, too: %+v", r)
	}
	t.Logf("a password, too:\n%s", r.stdout)
	w.mustRoot("su - deploy -c \"" + noProxy + w.script("--uninstall") + "\"")
	w.wantSame("a password, too", before)
	restore()
}

// Without systemd, root gets it like anybody else.
func TestVMRootWithoutSystemd(t *testing.T) {
	w := newVMWorld(t)
	w.mustRoot("mkdir -p -m 700 /root/.ssh; (umask 077; touch /root/.ssh/authorized_keys)")
	root := &vmUser{w: w, name: "root", home: "/root"}
	hidden := func(script string) result {
		return w.root("unshare -m bash -s <<'END'\nmount -t tmpfs none /run/systemd\n" + noProxy + script + "\nEND")
	}
	before := w.snapshot()
	r := hidden(w.inviteCommand("vendor-b"))
	t.Logf("%s%s", r.stdout, r.stderr)
	code := checkCode.FindStringSubmatch(r.stdout)
	if r.code != 0 || code == nil {
		t.Fatalf("%+v", r)
	}
	contains(t, "enrolling", r, "把连接程序和这台机器的密钥放在了 /root/.config/hop", "登录用户是 root")
	want := store.StartupManual
	if w.root("command -v crontab && { systemctl is-active cron || systemctl is-active crond; }").code == 0 {
		want = store.StartupCron
	}
	root.wantStartup("vendor-b", r.stdout, want)
	root.confirm("vendor-b", code[1])
	root.wantLogin("vendor-b")
	if r := hidden(w.script()); r.code != 0 || r.stdout != "没有需要修复的，什么都没改。\n" {
		t.Errorf("nothing to repair: %+v", r)
	}
	contains(t, "checking", hidden(w.script("--check")), "结论：一切正常，对方可以登录：ssh vendor-b.hop")
	r = hidden(w.script("--uninstall"))
	contains(t, "uninstall", r, "卸载完成")
	if r.code != 0 {
		t.Errorf("uninstall: %+v", r)
	}
	w.wantSame("after uninstalling", before)
}

// The next three take their time, each in a virtual machine of its own.

// rebootAlone restarts the machine, and nobody logs in to it before it is back in hop.
func (u *vmUser) rebootAlone(machine string) {
	u.w.Helper()
	const id = "cat /proc/sys/kernel/random/boot_id"
	before := u.throughHop(machine, id)
	u.w.root("systemctl reboot")
	began := time.Now()
	for {
		now := u.throughHop(machine, id+"; loginctl list-sessions --no-legend | grep -vwc "+u.name+" || true")
		if boot, others, _ := strings.Cut(now.stdout, "\n"); now.code == 0 && boot+"\n" != before.stdout {
			if others != "0\n" {
				u.w.Errorf("somebody else is logged in: %s", others)
			}
			break
		}
		if time.Since(began) > 2*time.Minute {
			u.w.Fatalf("it is not back after two minutes: %+v", now)
		}
		time.Sleep(500 * time.Millisecond)
	}
	u.w.Logf("back %s after the reboot began, and nobody had logged in", time.Since(began).Round(time.Second))
	u.w.forgetLogin()
}

func TestSlowVMUserRebootService(t *testing.T) {
	w := newVMWorld(t)
	deploy := w.user("deploy")
	w.allow(true, true)
	deploy.wantStartup("vendor-b", deploy.connect("vendor-b"), store.StartupService)
	deploy.rebootAlone("vendor-b")
	contains(t, "checking", deploy.run(w.script("--check")), "结论：一切正常")
}

func TestSlowVMUserRebootCron(t *testing.T) {
	w := newVMWorld(t)
	w.needCron()
	deploy := w.user("deploy")
	w.allow(false, true)
	deploy.wantStartup("vendor-b", deploy.connect("vendor-b"), store.StartupCron)
	deploy.rebootAlone("vendor-b")
	contains(t, "checking", deploy.run(w.script("--check")), "结论：一切正常")

	// When the program ends, cron starts it again.
	pid := deploy.pid()
	deploy.must("kill " + pid)
	killed := time.Now()
	for ; deploy.pid() == ""; time.Sleep(time.Second) {
		if time.Since(killed) > 6*time.Minute {
			t.Fatal("cron does not start it again")
		}
	}
	t.Logf("cron has started it again after %s", time.Since(killed).Round(time.Second))
	w.waitReachable("vendor-b")
}

func TestSlowVMUserRebootByHand(t *testing.T) {
	w := newVMWorld(t)
	deploy := w.user("deploy")
	w.allow(false, false)
	deploy.wantStartup("vendor-b", deploy.connect("vendor-b"), store.StartupManual)
	w.reboot()
	time.Sleep(20 * time.Second)
	if show := w.alice.run("hop", "show", "vendor-b"); !strings.Contains(show.stdout, "离线") || !strings.Contains(show.stdout, "~/.config/hop/dial") {
		t.Errorf("%s", show.stdout)
	}
	// What the screen, hop and the notification say to do.
	if r := deploy.run("~/.config/hop/dial"); r.code != 0 || r.stdout != "已经在后台启动，正在连接 hop。\n" {
		t.Errorf("%+v", r)
	}
	w.waitReachable("vendor-b")
	if r := deploy.run("~/.config/hop/dial"); r.code != 0 || r.stdout != "已经在运行，没有再启动一个。\n" {
		t.Errorf("%+v", r)
	}
	deploy.wantLogin("vendor-b")
}
