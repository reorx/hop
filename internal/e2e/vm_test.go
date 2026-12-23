package e2e

import (
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reorx/hop/internal/store"
)

// The tests in install_test.go run the install script on a real Linux, as root, and
// those in install_user_test.go as somebody else, see vm_user_test.go.
// scripts/install-linux.sh makes a virtual machine for that and names it in
// HOP_E2E_VM: the command that logs in to it, such as "ssh -F file name". The user
// there may use sudo without a password. hop itself runs on this computer.
//
// They change the machine, so they must not run at the same time.

// hostOfVM is what the virtual machine calls this computer.
const hostOfVM = "host.lima.internal"

type vmWorld struct {
	*hopServer
	login []string
	relay *relay
	alice *person
}

func newVMWorld(t *testing.T) *vmWorld {
	t.Helper()
	login := os.Getenv("HOP_E2E_VM")
	if login == "" {
		t.Skip("HOP_E2E_VM is not set, see scripts/install-linux.sh")
	}
	h := prepareHopProcess(t)
	r := newRelay(t, h.address())
	h.addr = fmt.Sprintf("%s:%d", hostOfVM, r.port)
	h.publicURL = fmt.Sprintf("http://%s:%d", hostOfVM, h.http)
	h.startProcess()
	w := &vmWorld{hopServer: h, login: strings.Fields(login), relay: r, alice: h.person("alice")}
	w.mustRoot(wipe)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("the service:\n%s", w.root("systemctl status hop-dial; journalctl -u hop-dial -n 30 -o cat; ls -la /etc/hop; cat /etc/hop/state").stdout)
			t.Logf("in home directories:\n%s", w.root("cd /home; tail -n 50 */.config/hop/state */.config/hop/log; ls -la */.ssh */.config/hop; ps -ef | grep -E 'hop|machine@'").stdout)
		}
		w.mustRoot(wipe)
	})
	return w
}

// wipe does not trust the script that is being tested.
const wipe = `
[ ! -e /tmp/sshd_config ] || { cat /tmp/sshd_config >/etc/ssh/sshd_config; rm /tmp/sshd_config; }
systemctl reset-failed ssh.socket ssh sshd 2>/dev/null
systemctl start ssh.socket 2>/dev/null; systemctl start ssh 2>/dev/null || systemctl start sshd
systemctl disable --now hop-dial 2>/dev/null
rm -rf /etc/hop /etc/systemd/system/hop-dial.service
systemctl daemon-reload; systemctl reset-failed hop-dial 2>/dev/null
! getent passwd hop-dial >/dev/null || userdel hop-dial
for f in /root/.ssh/authorized_keys /home/*/.ssh/authorized_keys; do [ ! -e "$f" ] || sed -i '/ hop:[^ ]*$/d' "$f"; done
pkill -KILL -f '^/bin/sh /root/.config/hop/dial'; pkill -KILL -f ' -i /root/.config/hop/id_ed25519 '
rm -rf /root/.config/hop
! crontab -l 2>/dev/null | grep -q /.config/hop/dial || crontab -r
[ ! -e /etc/polkit-1/rules.d/00-hop-test.rules ] || { rm /etc/polkit-1/rules.d/00-hop-test.rules; systemctl restart polkit; }
if [ -e /tmp/cron.deny ]; then cat /tmp/cron.deny >/etc/cron.deny; rm /tmp/cron.deny; elif [ -e /tmp/no-cron.deny ]; then rm -f /etc/cron.deny /tmp/no-cron.deny; fi
[ ! -e /etc/systemd/logind.conf.d/hop-test.conf ] || { rm /etc/systemd/logind.conf.d/hop-test.conf; rmdir /etc/systemd/logind.conf.d 2>/dev/null; systemctl restart systemd-logind; }
` + removeUsers

// removeUsers is for those that vmWorld.user has made.
const removeUsers = `
for name in deploy maria; do
  id=$(id -u $name 2>/dev/null) || continue
  crontab -r -u $name 2>/dev/null
  rm -f /var/lib/systemd/linger/$name
  loginctl terminate-user $name 2>/dev/null
  systemctl stop user@$id.service 2>/dev/null
  for i in $(seq 1 50); do pkill -KILL -u $name || break; sleep 0.1; done
  userdel -r $name 2>/dev/null
done
true`

// noProxy undoes that Lima gives the virtual machine the proxy of this computer.
const noProxy = "unset http_proxy https_proxy HTTP_PROXY HTTPS_PROXY all_proxy ALL_PROXY\n"

const vmPatience = 3 * time.Minute // the emulated one is slow

// root runs a bash script in the virtual machine.
func (w *vmWorld) root(script string) result {
	w.Helper()
	return runProgramFor(w.T, vmPatience, noProxy+"cd /\n"+script+"\n", append(w.login[:len(w.login):len(w.login)], "sudo", "bash", "-s")...)
}

func (w *vmWorld) mustRoot(script string) string {
	w.Helper()
	r := w.root(script)
	if r.code != 0 {
		w.Fatalf("%s\nexit code %d\n%s%s", script, r.code, r.stdout, r.stderr)
	}
	return r.stdout
}

// script is how to use the install script with an argument, or none.
func (w *vmWorld) script(args ...string) string {
	c := "curl -fsSL " + w.publicURL + "/install.sh | bash"
	if len(args) > 0 {
		c += " -s -- " + strings.Join(args, " ")
	}
	return c
}

// inviteCommand is what hop tells people to run on the machine, word for word.
func (w *vmWorld) inviteCommand(args ...string) string {
	w.Helper()
	command := w.script(w.alice.inviteCode(args...))
	if r := w.alice.run(append([]string{"hop", "invite"}, args...)...); !strings.Contains(r.stdout, w.publicURL+"/install.sh | bash -s -- ") {
		w.Fatalf("%+v", r)
	} else {
		command = strings.TrimSpace(regexp.MustCompile(`(?m)^ +curl .*$`).FindString(r.stdout))
	}
	return command
}

var checkCode = regexp.MustCompile(`(?m)^核对码：(\S+)$`)

// enroll runs an invite command and returns the check code that it shows.
func (w *vmWorld) enroll(command string) string {
	w.Helper()
	r := w.root(command)
	code := checkCode.FindStringSubmatch(r.stdout)
	if r.code != 0 || code == nil || !strings.HasSuffix(r.stdout, "把核对码发给给你命令的人。确认后会自动连上，不用再操作。\n") {
		w.Fatalf("%s\nexit code %d\n%s%s", command, r.code, r.stdout, r.stderr)
	}
	return code[1]
}

// connect takes a machine through all five steps and returns how long it took to
// come online after being confirmed.
func (w *vmWorld) connect(name string, options ...string) time.Duration {
	w.Helper()
	code := w.enroll(w.inviteCommand(append([]string{name}, options...)...))
	if r := w.alice.run("hop", "confirm", name, code); r.code != 0 {
		w.Fatalf("confirm: %+v", r)
	}
	began := time.Now()
	w.waitReachable(name)
	took := time.Since(began)
	// As the message of confirm says.
	for line := range strings.Lines(w.alice.run("hop", "known-hosts").stdout) {
		w.knowHost(strings.TrimSpace(line))
	}
	return took
}

func (w *vmWorld) waitReachable(name string) {
	w.Helper()
	for deadline := time.Now().Add(vmPatience); !strings.Contains(w.alice.run("hop", "show", name).stdout, "可以登录，"); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			w.Fatalf("%s does not come online\n%s", name, w.alice.run("hop", "show", name).stdout)
		}
	}
}

// waitOffline is for a machine that has just been cut off.
func (w *vmWorld) waitOffline(name string) {
	w.Helper()
	for deadline := time.Now().Add(vmPatience); !strings.Contains(w.alice.run("hop", "show", name).stdout, "离线，"); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			w.Fatalf("%s does not go offline", name)
		}
	}
}

func (w *vmWorld) pid() string {
	w.Helper()
	return strings.TrimSpace(w.mustRoot("systemctl show -p MainPID --value hop-dial"))
}

// snapshot lists all files with their owners, modes and sizes, what is in those
// that matter, the users and the services. It leaves out what changes by itself
// and the backups that useradd makes of /etc/passwd and the like.
func (w *vmWorld) snapshot() string {
	w.Helper()
	return w.mustRoot(`
{
  find / -xdev \( -path /proc -o -path /sys -o -path /dev -o -path /run -o -path /tmp -o -path /var/tmp -o -path /var/log \
    -o -path /var/cache -o -path /var/lib -o -path /etc/.pwd.lock -o -path /var/spool/anacron -o -path /var/spool/cron \
    -o -path /root/.cache -o -path '*/.config/hop/log' \) -prune -o -type d -printf '%M %u:%g - %p\n' -o -printf '%M %u:%g %s %p %l\n'
  find /var/lib -maxdepth 1 -printf '%M %u:%g %p\n'
  find /var/lib/systemd/linger -type f 2>/dev/null
  find /var/spool/cron -printf '%M %u:%g %p\n' 2>/dev/null
  find /etc /root /home /var/spool -xdev \( -path /var/spool/anacron -o -path /var/spool/cron -o -path /root/.cache -o -path '*/.config/hop/log' \) -prune -o -type f -exec sha256sum {} +
} | grep -vE ' /etc/(passwd|shadow|group|gshadow|subuid|subgid)-( |$)' | sort -k 4
getent passwd; getent group
for name in root deploy maria; do crontab -l -u $name 2>/dev/null | sed "s/^/crontab of $name: /"; done # the file has the time in it
ps -eo user,args | grep -E '^[^ ]+ +/bin/sh .*\.config/hop/dial --foreground$' | sort -u
ls -d /tmp/hop.* /run/hop.* 2>/dev/null
systemctl list-unit-files --no-legend --no-pager | awk '{print $1, $2}' | grep -v '^session-' | sort
systemctl list-units --all --no-legend --no-pager --plain | grep hop-
find /etc/systemd /run/systemd/system /run/systemd/transient -name '*hop*'
true`)
}

func (w *vmWorld) wantSame(what, before string) {
	w.Helper()
	after := w.snapshot()
	if before == after {
		return
	}
	was, is := map[string]bool{}, map[string]bool{}
	for line := range strings.Lines(before) {
		was[line] = true
	}
	for line := range strings.Lines(after) {
		is[line] = true
		if !was[line] {
			w.Errorf("%s: new: %s", what, line)
		}
	}
	for line := range was {
		if !is[line] {
			w.Errorf("%s: gone: %s", what, line)
		}
	}
}

// sshdOptions puts options into the machine's sshd until the test ends, before
// everything else in its configuration, where they win.
func (w *vmWorld) sshdOptions(options string) (restore func()) {
	w.Helper()
	const restart = `
systemctl reset-failed ssh.socket ssh sshd 2>/dev/null # or it refuses to start often
if [ -e /usr/lib/systemd/system/ssh.socket ] && systemctl is-active --quiet ssh.socket; then systemctl daemon-reload; systemctl restart ssh.socket; fi
systemctl restart ssh 2>/dev/null || systemctl restart sshd`
	w.mustRoot(fmt.Sprintf(`
[ -e /tmp/sshd_config ] || cp -p /etc/ssh/sshd_config /tmp/sshd_config
{ echo '%s'; cat /tmp/sshd_config; } >/etc/ssh/sshd_config
! command -v semanage >/dev/null || semanage port -a -t ssh_port_t -p tcp 2222 2>/dev/null
! command -v setenforce >/dev/null || command -v semanage >/dev/null || setsebool nis_enabled 1`, options) + restart)
	restore = sync.OnceFunc(func() {
		w.mustRoot("cat /tmp/sshd_config >/etc/ssh/sshd_config; rm /tmp/sshd_config" + restart)
	})
	w.Cleanup(restore)
	return restore
}

// hasPenalties is whether the machine's sshd turns away everybody from an address with
// too many connections that did not log in. OpenSSH has that since 9.8.
func (w *vmWorld) hasPenalties() bool {
	w.Helper()
	return w.root("sshd -T | grep -q '^persourcepenalties .*noauth'").code == 0
}

// forgive makes sshd forget those connections.
func (w *vmWorld) forgive() {
	w.Helper()
	if w.hasPenalties() {
		w.mustRoot("systemctl reset-failed sshd ssh 2>/dev/null; systemctl restart sshd 2>/dev/null || systemctl restart ssh")
	}
}

// restartHop makes hop forget how often a machine has asked: it answers ten times a minute.
func (w *vmWorld) restartHop() {
	w.Helper()
	w.process.kill()
	w.startProcess()
}

// forgetLogin ends the connection that all logins as root share. After a reboot it
// does not notice by itself that it is dead.
func (w *vmWorld) forgetLogin() {
	w.Helper()
	exit := append(w.login[:len(w.login)-1:len(w.login)-1], "-O", "exit", w.login[len(w.login)-1])
	runProgram(w.T, "", exit...)
}

// relay stands between the machine and hop, so that a test can break the
// connection in ways that a firewall or a bad line would.
type relay struct {
	t    *testing.T
	to   string
	port int

	mu     sync.Mutex
	ln     net.Listener
	conns  map[net.Conn]bool
	silent bool          // take connections and say nothing
	delay  time.Duration // for what hop says
}

func newRelay(t *testing.T, to string) *relay {
	t.Helper()
	r := &relay{t: t, to: to, conns: map[net.Conn]bool{}}
	r.listen()
	t.Cleanup(r.refuse)
	return r
}

func (r *relay) listen() {
	r.t.Helper()
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", r.port))
	check(r.t, err)
	r.port = ln.Addr().(*net.TCPAddr).Port
	r.mu.Lock()
	r.ln = ln
	r.mu.Unlock()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go r.serve(c)
		}
	}()
}

func (r *relay) serve(c net.Conn) {
	defer r.forget(c)
	r.mu.Lock()
	r.conns[c] = true
	silent := r.silent
	r.mu.Unlock()
	if silent {
		io.Copy(io.Discard, c)
		return
	}
	hop, err := net.Dial("tcp", r.to)
	if err != nil {
		return
	}
	defer hop.Close()
	go func() { io.Copy(hop, c); hop.(*net.TCPConn).CloseWrite() }()
	buffer := make([]byte, 32<<10)
	for {
		n, err := hop.Read(buffer)
		if n > 0 {
			r.mu.Lock()
			delay := r.delay
			r.mu.Unlock()
			time.Sleep(delay)
			if _, err := c.Write(buffer[:n]); err != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (r *relay) forget(c net.Conn) {
	c.Close()
	r.mu.Lock()
	delete(r.conns, c)
	r.mu.Unlock()
}

func (r *relay) set(silent bool, delay time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.silent, r.delay = silent, delay
}

// cut ends all connections.
func (r *relay) cut() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for c := range r.conns {
		c.Close()
	}
}

// refuse also takes no new ones, until listen.
func (r *relay) refuse() {
	r.mu.Lock()
	r.ln.Close()
	r.mu.Unlock()
	r.cut()
}

// throughHop runs a command as root, logged in the way people do it.
func (w *vmWorld) throughHop(name, command string) result {
	w.Helper()
	return runProgramFor(w.T, vmPatience, "", w.alice.ssh("root@"+name+".hop", noProxy+command)...)
}

func (w *vmWorld) countEvents(kind string) int { return w.events()[kind] }

func (w *vmWorld) machineNamed(name string) (m store.Machine) {
	w.withStore(func(s *store.Store) { m = must(s.MachineByName(w.Context(), name)) })
	return m
}
