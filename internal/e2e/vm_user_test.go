package e2e

import (
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/reorx/hop/internal/store"
)

// vmUser is somebody with an account on the virtual machine and no way to become
// root, who gets in with a real ssh login.
type vmUser struct {
	w    *vmWorld
	name string
	home string
	key  keyPair
}

// user makes the account, which the test's end removes, see wipe.
func (w *vmWorld) user(name string) *vmUser {
	w.Helper()
	u := &vmUser{w: w, name: name, home: "/home/" + name, key: newKey(w.T, w.path("user-"+name))}
	w.mustRoot(fmt.Sprintf(`
useradd --create-home --shell /bin/bash --password '*' %[1]s
install -d -m 700 -o %[1]s -g %[1]s %[2]s/.ssh
echo '%[3]s their own key' >%[2]s/.ssh/authorized_keys
chown %[1]s:%[1]s %[2]s/.ssh/authorized_keys; chmod 600 %[2]s/.ssh/authorized_keys
! command -v restorecon >/dev/null || restorecon -R %[2]s/.ssh`, name, u.home, u.key.line()))
	if r := u.run("! sudo -n true 2>/dev/null && id -un"); r.stdout != name+"\n" {
		w.Fatalf("%s cannot log in, or can use sudo: %+v", name, r)
	}
	w.forgive() // what the last test has done
	return u
}

// ssh is a login of its own, which ends with the command.
func (u *vmUser) ssh(args ...string) []string {
	host := len(u.w.login) - 1
	command := append(u.w.login[:host:host], "-o", "User="+u.name, "-o", "ControlMaster=no", "-o", "ControlPath=none",
		"-o", "IdentitiesOnly=yes", "-i", u.key.file)
	return append(append(command, args...), u.w.login[host])
}

// run runs a bash script as the user.
func (u *vmUser) run(script string) result {
	u.w.Helper()
	return runProgramFor(u.w.T, vmPatience, noProxy+script+"\n", append(u.ssh(), "bash", "-s")...)
}

func (u *vmUser) must(script string) string {
	u.w.Helper()
	r := u.run(script)
	if r.code != 0 {
		u.w.Fatalf("%s: %s\nexit code %d\n%s%s", u.name, script, r.code, r.stdout, r.stderr)
	}
	return r.stdout
}

// enroll runs an invite command and returns the check code and all that it shows.
func (u *vmUser) enroll(command string) (code, shows string) {
	u.w.Helper()
	r := u.run(command)
	found := checkCode.FindStringSubmatch(r.stdout)
	if r.code != 0 || found == nil || weakCrypto.ReplaceAllString(r.stderr, "") != "" {
		u.w.Fatalf("%s\nexit code %d\n%s%s", command, r.code, r.stdout, r.stderr)
	}
	return found[1], r.stdout
}

// connect invites the user, enrolls the machine, and returns what that shows once the
// machine is online.
func (u *vmUser) connect(name string) (shows string) {
	u.w.Helper()
	code, shows := u.enroll(u.w.inviteCommand(name, "--user", u.name))
	u.confirm(name, code)
	return shows
}

func (u *vmUser) confirm(name, code string) {
	u.w.Helper()
	u.w.alice.run("hop", "confirm", name, code).want(u.w.T, 0, "")
	u.w.waitReachable(name)
	for line := range strings.Lines(u.w.alice.run("hop", "known-hosts").stdout) {
		u.w.knowHost(strings.TrimSpace(line))
	}
}

// throughHop runs a bash script as the user, logged in the way people do it.
func (u *vmUser) throughHop(machine, script string) result {
	u.w.Helper()
	return runProgramFor(u.w.T, vmPatience, "", u.w.alice.ssh(u.name+"@"+machine+".hop", noProxy+script)...)
}

// wantLogin is that people can log in as the user, and who runs the connection.
func (u *vmUser) wantLogin(machine string) {
	u.w.Helper()
	if r := u.throughHop(machine, "id -un"); r.stdout != u.name+"\n" {
		u.w.Errorf("logging in to %s: %+v", machine, r)
	}
}

// pid is the program that keeps the connection, or empty.
func (u *vmUser) pid() string {
	u.w.Helper()
	return strings.TrimSpace(u.w.mustRoot("pgrep -f '^/bin/sh " + u.home + "/.config/hop/dial --foreground$' || true"))
}

// waitRestart waits until another program than pid keeps the connection, and for that
// if the machine has a name that hop has confirmed.
func (u *vmUser) waitRestart(machine, pid string) {
	u.w.Helper()
	for deadline := time.Now().Add(vmPatience); ; time.Sleep(200 * time.Millisecond) {
		if now := u.pid(); now != pid && now != "" && !strings.Contains(now, "\n") {
			break
		}
		if time.Now().After(deadline) {
			u.w.Fatalf("it is still %s", pid)
		}
	}
	if machine != "" {
		u.w.waitReachable(machine)
	}
}

// waitScripts waits until no script of the user runs any more.
func (u *vmUser) waitScripts() {
	u.w.Helper()
	for deadline := time.Now().Add(vmPatience); u.w.root("pgrep -u "+u.name+" -f 'bash -s'").code == 0; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			u.w.Fatal("it does not end")
		}
	}
}

// keys is the user's authorized_keys file.
func (u *vmUser) keys() string {
	u.w.Helper()
	return u.w.mustRoot("cat " + u.home + "/.ssh/authorized_keys")
}

func (u *vmUser) state() string {
	u.w.Helper()
	return u.w.mustRoot("cat " + u.home + "/.config/hop/state")
}

// terminal is a login with a terminal, at which somebody types.
type terminal struct {
	w      *vmWorld
	stdin  io.WriteCloser
	exited chan struct{}
	cmd    *exec.Cmd

	mu     sync.Mutex
	output bytes.Buffer
}

func (t *terminal) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.output.Write(p)
}

func (t *terminal) shows() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.ReplaceAll(t.output.String(), "\r\n", "\n")
}

func (u *vmUser) terminal(command string) *terminal {
	u.w.Helper()
	line := u.ssh("-tt")
	c := exec.Command(line[0], append(line[1:], "bash -c '"+noProxy+command+"'")...)
	t := &terminal{w: u.w, stdin: must(c.StdinPipe()), exited: make(chan struct{}), cmd: c}
	c.Stdout, c.Stderr = t, t
	check(u.w.T, c.Start())
	go func() { c.Wait(); close(t.exited) }()
	u.w.Cleanup(t.hangUp)
	return t
}

// hangUp is the connection breaking.
func (t *terminal) hangUp() { t.cmd.Process.Kill(); <-t.exited }

// expect waits until the text has been shown so many times.
func (t *terminal) expect(text string, times int) {
	t.w.Helper()
	for deadline := time.Now().Add(vmPatience); strings.Count(t.shows(), text) < times; time.Sleep(20 * time.Millisecond) {
		if t.ended() || time.Now().After(deadline) {
			t.w.Fatalf("not shown %d times: %s\n%s", times, text, t.shows())
		}
	}
}

func (t *terminal) ended() bool {
	select {
	case <-t.exited:
		return true
	default:
		return false
	}
}

func (t *terminal) types(text string) { io.WriteString(t.stdin, text) }

// end waits for the command to end.
func (t *terminal) end() result {
	t.w.Helper()
	select {
	case <-t.exited:
	case <-time.After(vmPatience):
		t.w.Fatalf("it does not end\n%s", t.shows())
	}
	return result{stdout: t.shows(), code: t.cmd.ProcessState.ExitCode()}
}

// The ways to start with the machine, as root allows them.

// allow changes what users may do, until the test ends: let their services run without
// a login, and have a crontab.
func (w *vmWorld) allow(service, cron bool) {
	w.Helper()
	w.mustRoot(`
rule=/etc/polkit-1/rules.d/00-hop-test.rules
mkdir -p "${rule%/*}"
echo 'polkit.addRule(function(action, subject) { if (action.id == "org.freedesktop.login1.set-self-linger") return polkit.Result.` + yesNo(service, "YES", "NO") + `; });' >$rule
chmod 644 $rule
systemctl restart polkit
[ -e /tmp/cron.deny ] || cp /etc/cron.deny /tmp/cron.deny 2>/dev/null || touch /tmp/no-cron.deny
` + yesNo(cron, ": >/etc/cron.deny", "echo ALL >/etc/cron.deny; getent passwd | cut -d: -f1 | grep -v root >>/etc/cron.deny") + `
chmod 644 /etc/cron.deny`)
}

func yesNo(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

// needCron installs cron on Debian, whose images for the cloud have none.
func (w *vmWorld) needCron() {
	w.Helper()
	w.mustRoot(`command -v crontab >/dev/null || { apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends cron; } >/tmp/apt.log 2>&1 || { cat /tmp/apt.log; exit 1; }`)
}

// wantStartup is that the screen, the notes on the machine, hop and the machine itself
// all say the same.
func (u *vmUser) wantStartup(machine, shows, want string) {
	u.w.Helper()
	for startup, text := range map[string]string{
		store.StartupService: "（" + u.name + " 自己的服务 hop-dial）",
		store.StartupCron:    "（" + u.name + " 的定时任务）",
		store.StartupManual:  "注意：这台机器设不了开机自启。机器重启后，要用 " + u.name + " 登录上来执行一次：\n\n  ~/.config/hop/dial\n",
	} {
		if strings.Contains(shows, text) != (startup == want) {
			u.w.Errorf("%s: it should start by %s, but it says\n%s", machine, want, shows)
		}
	}
	if m := u.w.machineNamed(machine); m.Startup != want || m.LoginUser != u.name {
		u.w.Errorf("%s: hop has %q and %s, want %s", machine, m.Startup, m.LoginUser, want)
	}
	if state := u.state(); !strings.Contains(state, "\nstartup "+want+"\n") {
		u.w.Errorf("%s: want %s, the notes are\n%s", machine, want, state)
	}
	got := strings.Fields(u.w.mustRoot(fmt.Sprintf(`
[ ! -e /var/lib/systemd/linger/%[1]s ] || [ ! -e %[2]s/.config/systemd/user/default.target.wants/hop-dial.service ] || echo service
[ "$(crontab -l -u %[1]s 2>/dev/null | grep -c '%[2]s/.config/hop/dial --foreground')" != 2 ] || echo cron`, u.name, u.home)))
	if want == store.StartupManual && len(got) > 0 || want != store.StartupManual && (len(got) != 1 || got[0] != want) {
		u.w.Errorf("%s: want %s, the machine has %q", machine, want, got)
	}
}
