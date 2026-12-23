package install

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The program that keeps a machine connected when it is installed in a home directory.
// These tests run the one that the script writes, with an ssh that connects to nothing.

type dialProgram struct {
	*testing.T
	dir, bin string
	env      []string
}

// standIns are for what macOS does not have. The lock belongs to the open file, not to
// the process that asks for it, so it outlives flock, like with the real one.
var standIns = map[string]string{
	"flock": `#!/usr/bin/env perl
use Fcntl ":flock";
shift; my $what = shift; my $file;
if ($what =~ /^\d+$/) { open($file, ">>&=", $what) or die } else { open($file, ">>", $what) or die }
flock($file, LOCK_EX | LOCK_NB) or exit 1;
exit(@ARGV ? system(@ARGV) >> 8 : 0);
`,
	"setsid": `#!/usr/bin/env perl
use POSIX;
POSIX::setsid(); exec @ARGV;
`,
}

// newDial makes the program with an ssh that does what the shell script says, after it
// has written down its process ID. The program pauses for a moment instead of 10 s.
func newDial(t *testing.T, ssh string) *dialProgram {
	t.Helper()
	id, _ := os.ReadFile("/etc/machine-id")
	return newDialFor(t, strings.TrimSpace(string(id)), ssh)
}

func newDialFor(t *testing.T, machine, ssh string) *dialProgram {
	t.Helper()
	root := t.TempDir()
	d := &dialProgram{T: t, dir: root + "/.config/hop", bin: root + "/bin"}
	for _, dir := range []string{d.dir, d.bin} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, script := range standIns {
		if _, err := exec.LookPath(name); err != nil {
			d.write(d.bin+"/"+name, script)
		}
	}
	d.write(d.bin+"/ssh", "#!/bin/sh\necho $$ >>'"+root+"/started'\n"+ssh+"\n")
	d.env = append(os.Environ(), "PATH="+d.bin+":"+os.Getenv("PATH"))
	text := dialText(t, map[string]string{"dir": d.dir, "machine": machine})
	if strings.Count(text, "sleep 10 ") != 1 {
		t.Fatalf("no pause of 10 s in\n%s", text)
	}
	d.write(d.dir+"/dial", strings.Replace(text, "sleep 10 ", "sleep 0.1 ", 1))
	t.Cleanup(func() {
		for _, pid := range append(d.sshs(), d.pid()) {
			if pid > 0 {
				syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	return d
}

func (d *dialProgram) write(file, script string) {
	d.Helper()
	if err := os.WriteFile(file, []byte(script), 0o700); err != nil {
		d.Fatal(err)
	}
}

// dialText is what the script writes to ~/.config/hop/dial.
func dialText(t *testing.T, settings map[string]string) string {
	t.Helper()
	script := `hop_host=hop.example.com sshd_target=127.0.0.1:22 machine=the-machine hostname=web-1 dir=/home/deploy/.config/hop` + "\n"
	for name, value := range settings {
		script += name + "='" + value + "'\n"
	}
	return runBash(script + "key=$dir/id_ed25519 known_hosts=$dir/known_hosts dial=$dir/dial\n" + function(t, "dial_text") + "dial_text")
}

func (d *dialProgram) command(args ...string) *exec.Cmd {
	c := exec.Command(d.dir+"/dial", args...)
	c.Env = d.env
	return c
}

func (d *dialProgram) run(args ...string) (string, int) {
	c := d.command(args...)
	out, _ := c.CombinedOutput()
	return string(out), c.ProcessState.ExitCode()
}

// foreground starts it and waits until it has started an ssh.
func (d *dialProgram) foreground() *exec.Cmd {
	d.Helper()
	before := len(d.sshs())
	c := d.command("--foreground")
	if err := c.Start(); err != nil {
		d.Fatal(err)
	}
	d.wait("an ssh", func() bool { return len(d.sshs()) > before })
	return c
}

// sshs are the process IDs of every ssh that it has started.
func (d *dialProgram) sshs() (pids []int) {
	content, _ := os.ReadFile(filepath.Dir(d.bin) + "/started")
	for line := range strings.Lines(string(content)) {
		pid, _ := strconv.Atoi(strings.TrimSpace(line))
		pids = append(pids, pid)
	}
	return pids
}

func (d *dialProgram) pid() int {
	content, _ := os.ReadFile(d.dir + "/pid")
	pid, _ := strconv.Atoi(strings.TrimSpace(string(content)))
	return pid
}

func (d *dialProgram) wait(what string, ok func() bool) {
	d.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			d.Fatalf("waited in vain for %s", what)
		}
	}
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

const stays = "exec sleep 1000"

func TestDialRunsTheTestedCommand(t *testing.T) {
	want := strings.Join(Dial{KeyFile: "/home/deploy/.config/hop/id_ed25519", KnownHosts: "/home/deploy/.config/hop/known_hosts",
		Host: "hop.example.com", Port: 17300, SSHD: "127.0.0.1:22"}.Command(), " ")
	if text := dialText(t, nil); !strings.Contains(text, "\n  "+want+" ") {
		t.Errorf("no line with %s in\n%s", want, text)
	}
}

func TestDialRunsOnce(t *testing.T) {
	t.Parallel()
	d := newDial(t, stays)
	const count = 5
	said := make(chan string)
	for range count {
		go func() {
			out, code := d.run()
			said <- fmt.Sprintf("%s%d", out, code)
		}()
	}
	for range count {
		if got := <-said; got != "已经在后台启动，正在连接 hop。\n0" && got != "已经在运行，没有再启动一个。\n0" {
			t.Errorf("it says %s", got)
		}
	}
	for _, args := range [][]string{nil, {"--foreground"}} {
		if out, code := d.run(args...); code != 0 || out != "已经在运行，没有再启动一个。\n" {
			t.Errorf("%v: exit code %d: %s", args, code, out)
		}
	}
	d.wait("an ssh", func() bool { return len(d.sshs()) > 0 }) // they see the lock before it has started one
	if started := d.sshs(); len(started) != 1 || !alive(started[0]) || !alive(d.pid()) {
		t.Errorf("ssh was started %d times: %v, and the program is %d", len(started), started, d.pid())
	}
	if out, code := d.run("--help"); code != 2 || !strings.Contains(out, "--foreground") {
		t.Errorf("--help: exit code %d: %s", code, out)
	}
}

// In the background it is on its own: no signal to those who started it reaches it.
func TestDialInTheBackgroundHasItsOwnSession(t *testing.T) {
	t.Parallel()
	d := newDial(t, stays)
	if out, code := d.run(); code != 0 {
		t.Fatalf("exit code %d: %s", code, out)
	}
	if group, err := syscall.Getpgid(d.pid()); err != nil || group != d.pid() {
		t.Errorf("process %d is in the group %d, %v", d.pid(), group, err)
	}
}

func TestDialEndsWithItsSSH(t *testing.T) {
	t.Parallel()
	for name, ssh := range map[string]string{"connected": stays, "between two connections": "exit 255"} {
		for _, signal := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP} {
			t.Run(fmt.Sprintf("%s, %s", name, signal), func(t *testing.T) {
				t.Parallel()
				d := newDial(t, ssh)
				c := d.foreground()
				c.Process.Signal(signal)
				if err := c.Wait(); err != nil {
					t.Error(err)
				}
				for _, pid := range d.sshs() {
					if alive(pid) {
						t.Errorf("ssh %d is still there", pid)
					}
				}
				if left := d.pid(); left != 0 {
					t.Errorf("it left its process ID, %d", left)
				}
				started := len(d.sshs())
				next := d.foreground() // so nothing holds the lock
				next.Process.Signal(syscall.SIGTERM)
				next.Wait()
				if started == len(d.sshs()) {
					t.Error("it does not start again")
				}
			})
		}
	}
}

// Even if it is killed and leaves an ssh behind, that does not keep the next one from starting.
func TestDialAfterBeingKilled(t *testing.T) {
	t.Parallel()
	d := newDial(t, stays)
	c := d.foreground()
	c.Process.Kill()
	c.Wait()
	if !alive(d.sshs()[0]) {
		t.Fatal("this test is about an ssh that stays")
	}
	if out, code := d.run(); code != 0 || !strings.Contains(out, "已经在后台启动") {
		t.Errorf("exit code %d: %s", code, out)
	}
}

// The log has the last connection only, and tells when it has ended.
func TestDialConnectsAgain(t *testing.T) {
	t.Parallel()
	d := newDial(t, `echo "attempt $(wc -l <"${0%/bin/ssh}/started" | tr -d ' ')" >&2; exit 255`)
	c := d.foreground()
	defer c.Wait()
	defer c.Process.Signal(syscall.SIGTERM)
	var log string
	d.wait("the third connection to end", func() bool {
		content, _ := os.ReadFile(d.dir + "/log")
		log = string(content)
		return thirdEnded.MatchString(log)
	})
	if strings.Count(log, "attempt") != 1 {
		t.Errorf("the log is\n%s", log)
	}
}

var thirdEnded = regexp.MustCompile(`attempt ([3-9]|\d\d)\n\d{4}-\d\d-\d\d \d\d:\d\d:\d\d 连接断开，10 秒后重新连接\n$`)

// A home directory can be on several machines at once.
func TestDialOnAnotherMachine(t *testing.T) {
	t.Parallel()
	d := newDialFor(t, "0123456789abcdef0123456789abcdef", stays)
	for _, args := range [][]string{nil, {"--foreground"}} {
		if out, code := d.run(args...); code != 78 || !strings.Contains(out, "另一台机器（web-1）") {
			t.Errorf("%v: exit code %d: %s", args, code, out)
		}
	}
	if started := d.sshs(); len(started) > 0 {
		t.Errorf("it started ssh: %v", started)
	}
}

func TestDialShellcheck(t *testing.T) {
	path, err := exec.LookPath("shellcheck")
	if err != nil {
		t.Skip("shellcheck is not installed")
	}
	c := exec.Command(path, "--shell=sh", "-")
	c.Stdin = bytes.NewReader([]byte(dialText(t, nil)))
	if out, err := c.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
