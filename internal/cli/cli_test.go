package cli

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// The example in the plan, except that machines are sorted by name.
func TestListLooksLikeThePlan(t *testing.T) {
	const example = `名字       状态             时间                登录中  到期
vendor-a   可以登录         今天 07:13 起       1       2027-03-31
vendor-b   等你确认         今天 14:51 登记     -       2027-01-31
ctrl-0     登录服务没响应   今天 12:30 起       0       -
ctrl-1     离线             昨天 13:41 起       -       -
`
	inScene(t, func(s *scene) {
		s.everyday()
		code, out, errOut := s.run("ls", "")
		got, want := strings.Split(out, "\n"), strings.Split(example, "\n")
		slices.Sort(got)
		slices.Sort(want)
		if code != ExitOK || errOut != "" || !slices.Equal(got, want) {
			t.Errorf("exit code %d, %q\ngot:\n%s\nwant:\n%s", code, errOut, out, example)
		}
	})
}

func TestGoldenList(t *testing.T) {
	inScene(t, func(s *scene) {
		s.say("ls")
		s.say("ls --json")
		s.golden("ls-empty")
		must(s.ops.Revoke(s.ctx, s.alice, s.active("trial-1", ops.InviteOptions{}).Name))
		s.say("ls")
		s.golden("ls-only-revoked")
	})
	inScene(t, func(s *scene) {
		s.everyday()
		s.say("ls")
		s.say("ls --all")
		s.golden("ls")
		s.say("")
		s.golden("bare")
		s.say("ls --all --json")
		s.golden("ls-json")

		s.at("2026-12-22 15:30")
		s.invite("vendor-c", ops.InviteOptions{User: new("ubuntu")})
		m := s.active("web-1", ops.InviteOptions{})
		s.active("web-2", ops.InviteOptions{})
		s.connect(m, hub.StateOnline, &hub.Check{OK: true, At: time.Now()})
		s.connect(s.active("web-3", ops.InviteOptions{}), hub.StateConnecting, nil)
		s.say("ls")
		s.golden("ls-less-common")
	})
}

func TestGoldenShow(t *testing.T) {
	inScene(t, func(s *scene) {
		s.everyday()
		for _, name := range []string{"vendor-a", "vendor-b", "ctrl-0", "ctrl-1", "old-nas"} {
			s.say("show " + name)
		}
		s.golden("show")
		s.say("show vendor-a --json")
		s.say("show ctrl-1 --json")
		s.golden("show-json")
		s.say("show nobody")
		s.say("show nobody --json")
		s.say("show")
		s.say("show 机器")
		s.golden("show-errors")
	})
	inScene(t, func(s *scene) {
		s.at("2026-12-21 14:00")
		s.invite("too-late", ops.InviteOptions{})
		s.at(present)
		s.invite("invited", ops.InviteOptions{User: new("ubuntu")})
		s.active("never", ops.InviteOptions{})
		s.connect(s.active("connecting", ops.InviteOptions{User: new("ubuntu")}), hub.StateConnecting, nil)
		s.connect(s.active("other-key", ops.InviteOptions{}), hub.StateOnline, &hub.Check{OK: true, At: time.Now()})
		turnedAway := s.active("turned-away", ops.InviteOptions{})
		s.connect(turnedAway, hub.StateUnresponsive, &hub.Check{Refused: "Not allowed at this time", At: time.Now()})
		s.record(store.EventSSHDDown, 0, turnedAway, map[string]any{"refused": "Not allowed at this time"})
		must(s.ops.Refuse(s.ctx, s.alice, func() string { s.pending("refused", ops.InviteOptions{}); return "refused" }()))
		for _, name := range []string{"invited", "too-late", "never", "connecting", "other-key", "turned-away", "refused"} {
			s.say("show " + name)
		}
		s.golden("show-less-common")
		s.say("show turned-away --json")
		s.say("show invited --json")
		s.golden("show-less-common-json")
	})
}

// Machines that were not set up as a system service by root, and next to them one
// that was, for the same login user.
func TestGoldenWithoutRoot(t *testing.T) {
	inScene(t, func(s *scene) {
		s.at("2026-12-20 10:00")
		none, deploy := ops.InviteOptions{}, ops.InviteOptions{User: new("deploy")}
		for name, m := range map[string]ops.Machine{
			"by-service": s.activeOf("by-service", none, "deploy", store.StartupService),
			"by-cron":    s.activeOf("by-cron", deploy, "deploy", store.StartupCron),
			"by-hand":    s.activeOf("by-hand", settingsOf("现场", "", ""), "deploy", store.StartupManual),
			"no-systemd": s.activeOf("no-systemd", none, "root", store.StartupManual),
			"by-root":    s.active("by-root", deploy),
		} {
			if m.Name != name {
				t.Fatalf("%s is %+v", name, m)
			}
			s.connect(m, hub.StateOnline, &hub.Check{OK: true, HostKeyOK: true, At: time.Now()})
		}
		s.say("show by-hand")
		s.at("2026-12-22 14:40")
		for _, name := range []string{"by-service", "by-cron", "by-hand", "no-systemd", "by-root"} {
			s.disconnect(must(s.ops.Machine(s.ctx, s.alice, name)), store.ReasonTimeout)
		}
		s.at("2026-12-22 14:51")
		s.pendingOf("waiting", none, "deploy", store.StartupService)
		s.pendingOf("waiting-root", none, "root", store.StartupCron)
		s.pending("waiting-system", deploy)
		s.activeOf("never", none, "deploy", store.StartupCron)
		s.activeOf("gone", none, "deploy", store.StartupManual)
		must(s.ops.Revoke(s.ctx, s.alice, "gone"))
		s.at(present)
		for _, name := range []string{"by-service", "by-cron", "by-hand", "no-systemd", "by-root", "waiting", "waiting-root", "waiting-system", "never", "gone"} {
			s.say("show " + name)
		}
		s.say("log --since 1h")
		s.golden("without-root")
		s.say("show by-hand --json")
		s.say("show waiting --json")
		s.golden("without-root-json")
		must(s.ops.AddPerson(s.ctx, s.alice, "carol", []byte(keyLine(102, "")), ops.AccessEdit{AddGroups: []string{"现场"}}))
		s.sayAs("carol", "show by-hand")
		s.sayAs("carol", "show by-hand --json")
		s.golden("without-root-member")
	})
}

func TestGoldenInviteToConfirm(t *testing.T) {
	inScene(t, func(s *scene) {
		s.at(present)
		s.say("invite vendor-b --group 供应商 --until 2027-03-31 --note 机房 3 楼，先联系 bob")
		s.say("invite vendor-b --user ubuntu --until never")
		s.say("invite vendor-c")
		s.golden("invite")

		check := s.pending("vendor-b", ops.InviteOptions{})
		s.say("invite vendor-b")
		s.say("confirm vendor-b K7QF-2MXA-9DTE-T4VN")
		s.say("confirm vendor-b K7QF-2MXA")
		s.say("confirm vendor-b")
		s.say("confirm vendor-c K7QF-2MXA-9DTE-T4VN")
		if strings.Contains(s.transcript.String(), check) || strings.Contains(s.transcript.String(), strings.ReplaceAll(check, "-", "")) {
			t.Error("the right check code was shown")
		}
		s.golden("confirm-errors")

		s.say("confirm vendor-b " + strings.ToLower(strings.ReplaceAll(check, "-", " ")))
		s.golden("confirm")
		s.say("confirm vendor-b " + check)
		s.say("invite vendor-b")
		s.say("refuse vendor-b")
		s.say("refuse vendor-c")
		s.pending("vendor-d", ops.InviteOptions{})
		s.say("refuse vendor-d")
		s.say("refuse vendor-d")
		s.golden("refuse")
	})
}

func TestGoldenManage(t *testing.T) {
	inScene(t, func(s *scene) {
		s.everyday()
		s.say("set vendor-a --group 东区 --until 2027-06-30 --note 换了联系人：bob")
		s.say("set vendor-a --group 东区")
		s.say("set vendor-a --group - --until never --note")
		s.say("set vendor-a")
		s.say("set vendor-a --until 2026-12-21")
		s.say("set vendor-a --until 明年")
		s.say("set old-nas --group 东区")
		s.golden("set")

		s.say("check vendor-a")
		s.say("check ctrl-0")
		s.say("check ctrl-1")
		s.say("check vendor-b")
		s.golden("check")

		s.say("kick vendor-a")
		s.say("kick vendor-a")
		s.say("kick vendor-b")
		s.golden("kick")

		a := must(s.ops.Machine(s.ctx, s.alice, "vendor-a"))
		s.connect(a, hub.StateOnline, nil, hub.Login{Person: "alice"}, hub.Login{Person: "bob"})
		s.invite("vendor-c", ops.InviteOptions{})
		for _, name := range []string{"vendor-a", "vendor-b", "vendor-c", "ctrl-0", "ctrl-1", "ctrl-1", "nobody"} {
			s.say("revoke " + name)
		}
		s.golden("revoke")
	})
}

func TestGoldenLog(t *testing.T) {
	inScene(t, func(s *scene) {
		s.say("log vendor-a")
		s.say("log --since yesterday")
		s.everyday()
		s.say("log")
		s.say("log vendor-a --since 1d")
		s.say("log --since 2026-11-08")
		s.golden("log")
		s.say("log vendor-a --since 12h --json")
		s.golden("log-json")
		s.at("2027-03-01 10:00")
		s.say("log")
		s.say("log ctrl-1")
		s.say("log --since 3h")
		s.say("log --json")
		s.golden("log-empty")
	})
}

func TestGoldenPeopleAndKeys(t *testing.T) {
	inScene(t, func(s *scene) {
		s.say("known-hosts")
		s.golden("known-hosts-empty")
		s.sayWith("person add carol", "< carol.pub", keyLine(102, "carol@home"))
		s.golden("person-add-first")
	})
	inScene(t, func(s *scene) {
		s.everyday()
		s.say("person ls")
		s.golden("person-ls")
		s.say("person ls --json")
		s.golden("person-ls-json")
		s.sayWith("person add 王工", "< key.pub", keyLine(103, ""))
		s.sayWith("person add bob", "< bob2.pub", keyLine(104, "bob@home"))
		s.golden("person-add")

		s.sayWith("person add bob", "< bob2.pub", keyLine(104, "bob@home"))
		s.sayWith("person add carol", "< id_ed25519", privateKey())
		s.sayWith("person add carol", "< machine.pub", keyLine(1, ""))
		s.sayWith("person add carol", "< README.md", "# hop\n\n一个 Go 程序\n")
		s.sayWith("person add carol", "< /dev/null", "")
		s.sayWith("person add carol li", "< carol.pub", keyLine(105, ""))
		s.sayWith("person add -", "< carol.pub", keyLine(105, ""))
		s.sayWith("person add carol/li", "< carol.pub", keyLine(105, ""))
		s.say("person add carol " + strings.TrimSpace(keyLine(105, "")))
		s.say("person add")
		s.say("person")
		s.golden("person-add-errors")

		s.say("keys")
		s.golden("keys")
		s.say("known-hosts")
		s.golden("known-hosts")

		a := must(s.ops.Machine(s.ctx, s.alice, "vendor-a"))
		bob := s.person("bob.li", 106, "")
		s.connect(a, hub.StateOnline, nil, hub.Login{PersonID: bob, Person: "bob.li"})
		s.say("person rm bob.li")
		s.say("person rm alice")
		s.say("person rm nobody")
		s.golden("person-rm")
	})
}

func TestGoldenHelp(t *testing.T) {
	inScene(t, func(s *scene) {
		s.say("help")
		s.say("version")
		for _, section := range sections {
			for _, c := range section.commands {
				s.say("help " + c.name)
			}
		}
		s.golden("help")
		s.say("lst")
		s.say("ls --al")
		s.say("ls —json")
		s.say("ls vendor-a")
		s.say("invite")
		s.say("invite vendor_a")
		s.say("invite vendor-a --group 华东 机房")
		s.say("invite vendor-a 机房 3 楼")
		s.say("invite vendor-a --until")
		s.say("invite vendor-a --user root;id")
		s.say("invite vendor-a --json")
		s.say("ls --al --json")
		s.golden("usage-errors")
	})
}

func TestHelpIsTheSameHoweverAsked(t *testing.T) {
	inScene(t, func(s *scene) {
		for _, section := range sections {
			for _, c := range section.commands {
				_, want, _ := s.run("help "+c.name, "")
				for _, line := range []string{c.name + " --help", c.name + " -h x y", "--help " + c.name} {
					if code, got, _ := s.run(line, ""); code != ExitOK || got != want {
						t.Errorf("%s: exit code %d\n%s", line, code, got)
					}
				}
				for _, f := range c.flags {
					if !strings.Contains(want, "--"+f) {
						t.Errorf("the help of %s lacks --%s", c.name, f)
					}
				}
			}
		}
		for name := range flagKinds {
			if name != "help" && flagHelp[name] == "" {
				t.Errorf("--%s has no help", name)
			}
		}
	})
}

func TestExitCodes(t *testing.T) {
	inScene(t, func(s *scene) {
		s.everyday()
		for line, want := range map[string]int{
			"": ExitOK, "ls": ExitOK, "check ctrl-0": ExitOK, "kick ctrl-0": ExitOK,
			"show nobody": ExitFailed, "confirm vendor-b AAAA-AAAA-AAAA-AAAA": ExitFailed, "person rm alice": ExitFailed, "invite vendor-a": ExitFailed,
			"nonsense": ExitUsage, "show": ExitUsage, "ls --nonsense": ExitUsage, "log --since x": ExitUsage, "set vendor-a": ExitUsage,
		} {
			if code, out, errOut := s.run(line, ""); code != want || (code == ExitOK) != (errOut == "") || (code == ExitOK) != (out != "") {
				t.Errorf("%q: exit code %d, want %d; stdout %q, stderr %q", line, code, want, out, errOut)
			}
		}
	})
}

// The database going away is the one error whose cause people cannot see; it has
// to be in the log.
func TestInternalErrors(t *testing.T) {
	log := captureLog(t)
	inScene(t, func(s *scene) {
		s.store.Close()
		code, out, errOut := s.run("ls --json", "")
		var got struct {
			Error struct{ Code, Message string }
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil || code != ExitFailed || got.Error.Code != "internal" || !strings.Contains(errOut, got.Error.Message) {
			t.Errorf("exit code %d, stdout %q, stderr %q, %v", code, out, errOut, err)
		}
		if strings.Contains(out+errOut, "database") || !strings.Contains(log.String(), "database is closed") {
			t.Errorf("shown: %q, logged: %q", out+errOut, log)
		}
	})
}

func captureLog(t *testing.T) *bytes.Buffer {
	var log bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	return &log
}

func privateKey() string {
	return string(pem.EncodeToMemory(must(ssh.MarshalPrivateKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize)), "carol@home"))))
}

// Whichever way a private key gets here, nothing of it comes out again.
func TestPrivateKeysAreNotRepeated(t *testing.T) {
	log := captureLog(t)
	inScene(t, func(s *scene) {
		key := privateKey()
		words := slices.DeleteFunc(strings.Fields(key), func(w string) bool { return len(w) < 20 })
		oneLine := strings.Join(strings.Fields(key), " ")
		for _, c := range []struct{ line, stdin string }{
			{"person add bob", key},
			{"person add bob " + key, ""},
			{"person add bob " + oneLine, ""},
			{"person add " + oneLine, ""},
			{oneLine, ""},
			{"set a --note " + oneLine, ""},
			{"ls --json " + oneLine, ""},
			{"person rm " + oneLine, ""},
		} {
			code, out, errOut := s.run(c.line, c.stdin)
			if code == ExitOK {
				t.Errorf("%.30q was accepted", c.line)
			}
			for _, w := range words {
				if strings.Contains(out+errOut+log.String(), w) {
					t.Errorf("%.30q repeats a part of the key:\n%s%s%s", c.line, out, errOut, log)
				}
			}
			if !strings.Contains(errOut, "私钥") {
				t.Errorf("%.30q does not say what is wrong: %s", c.line, errOut)
			}
		}
		if people := must(s.ops.People(s.ctx, s.alice)); len(people) != 1 {
			t.Errorf("people: %+v", people)
		}
	})
}

func TestForgottenPublicKey(t *testing.T) {
	inScene(t, func(s *scene) {
		start := func(stdin silent) (stderr *sharedBuffer, done chan int) {
			stderr, done = &sharedBuffer{}, make(chan int, 1)
			go func() {
				done <- s.cli.Run(s.ctx, Request{PersonID: s.alice, Person: "alice", Line: "person add bob", Stdin: stdin, Stdout: &bytes.Buffer{}, Stderr: stderr})
			}()
			return stderr, done
		}

		stdin := silent{make(chan struct{})}
		stderr, done := start(stdin)
		time.Sleep(2*time.Second - time.Millisecond)
		synctest.Wait()
		if stderr.String() != "" {
			t.Errorf("too early: %s", stderr)
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if !strings.Contains(stderr.String(), "ssh hop person add 名字 < 公钥文件.pub") {
			t.Errorf("after 2 seconds: %q", stderr)
		}
		time.Sleep(58*time.Second - time.Millisecond)
		synctest.Wait()
		if len(done) > 0 {
			t.Error("gave up too early")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if len(done) == 0 || <-done != ExitUsage {
			t.Error("still waiting after a minute")
		}
		close(stdin.closed)

		// Somebody who types gets all the time they need.
		typed := &slowly{pieces: strings.SplitAfter(keyLine(101, "bob@work"), " ")}
		var out bytes.Buffer
		if code := s.cli.Run(s.ctx, Request{PersonID: s.alice, Person: "alice", Line: "person add bob", Stdin: typed, Stdout: &out, Stderr: &bytes.Buffer{}}); code != ExitOK {
			t.Errorf("exit code %d for a key that came slowly", code)
		}
	})
	inScene(t, func(s *scene) {
		ctx, cancel := context.WithCancel(s.ctx)
		stdin := silent{make(chan struct{})}
		defer close(stdin.closed)
		done := make(chan int, 1)
		go func() {
			done <- s.cli.Run(ctx, Request{Line: "person add bob", Stdin: stdin, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}})
		}()
		cancel()
		synctest.Wait()
		if len(done) == 0 {
			t.Error("goes on after the person has disconnected")
		}
	})
	inScene(t, func(s *scene) {
		var stderr bytes.Buffer
		if code := s.cli.Run(s.ctx, Request{Line: "person add bob", TTY: true, Stdin: silent{}, Stdout: &bytes.Buffer{}, Stderr: &stderr}); code != ExitUsage || !strings.Contains(stderr.String(), "ssh -t") {
			t.Errorf("with a terminal: exit code %d, %s", code, &stderr)
		}
	})
}

// sharedBuffer can be read while a command still writes to it.
type sharedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *sharedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *sharedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// slowly gives one piece every 50 seconds.
type slowly struct{ pieces []string }

func (r *slowly) Read(b []byte) (int, error) {
	if len(r.pieces) == 0 {
		return 0, io.EOF
	}
	time.Sleep(50 * time.Second)
	n := copy(b, r.pieces[0])
	if r.pieces[0] = r.pieces[0][n:]; r.pieces[0] == "" {
		r.pieces = r.pieces[1:]
	}
	return n, nil
}

// Any bytes at all give one of the three exit codes and output that is safe to
// show in a terminal.
func TestAnyLine(t *testing.T) {
	captureLog(t)
	random := rand.New(rand.NewPCG(7, 8))
	inScene(t, func(s *scene) {
		s.everyday()
		seen := map[int]int{}
		for i := range 4000 {
			line := randomLine(random)
			if i%2 == 0 { // get past the name of the command more often
				start := []string{"ls ", "show ", "log ", "set ", "confirm ", "check ", "kick ", "refuse ", "revoke ", "invite ", "add ", "person rm ", "person add ", "person set ", "grant ", "ungrant ", "keys "}
				name := []string{"vendor-a", "vendor-b", "ctrl-0", "nobody", "bob", "alice"}
				line = start[random.IntN(len(start))] + name[random.IntN(len(name))] + " " + line[:len(line)*random.IntN(2)]
			}
			code, out, errOut := s.run(line, randomLine(random))
			seen[code]++
			if code != ExitOK && code != ExitFailed && code != ExitUsage {
				t.Fatalf("%d, %q: exit code %d", i, line, code)
			}
			if code != ExitOK && errOut == "" {
				t.Fatalf("%d, %q: exit code %d without a reason", i, line, code)
			}
			if strings.Contains(errOut, "内部出错") {
				t.Fatalf("%d, %q: %s", i, line, errOut)
			}
			for _, text := range []string{out, errOut} {
				if !utf8.ValidString(text) || strings.ContainsFunc(text, func(c rune) bool { return c != '\n' && !unicode.IsPrint(c) }) {
					t.Fatalf("%d, %q: unsafe output %q", i, line, text)
				}
			}
			if p, _ := parse(line); p.has("json") && !p.has("help") && !json.Valid([]byte(out)) {
				t.Fatalf("%d, %q: not JSON: %q", i, line, out)
			}
		}
		if seen[ExitOK] < 100 || seen[ExitFailed] < 100 || seen[ExitUsage] < 100 {
			t.Errorf("the lines are too much alike: %v", seen)
		}
	})
}

func TestMessagesAreSafeToShow(t *testing.T) {
	inScene(t, func(s *scene) {
		for _, word := range []string{"\x1b[2Jx", "\xff\xfe", "x\u202ey", strings.Repeat("字", 5000)} {
			for _, line := range []string{word, "ls " + word, "ls --" + word, "show " + word, "person " + word, "person rm " + word, "help " + word} {
				code, out, errOut := s.run(line, "")
				if code == ExitOK || out != "" || !utf8.ValidString(errOut) || strings.ContainsFunc(errOut, func(c rune) bool { return c != '\n' && !unicode.IsPrint(c) }) {
					t.Errorf("%.40q: exit code %d, %q, %q", line, code, out, errOut)
				}
			}
		}
	})
}

// The order of flags and arguments makes no difference to the result.
func TestOrderDoesNotChangeTheResult(t *testing.T) {
	inScene(t, func(s *scene) {
		s.at(present)
		var first ops.Machine
		for i, line := range []string{
			"invite a --group 东区 --until 2027-03-31 --user ubuntu --note 3 楼",
			"invite --user=ubuntu a --until 2027-03-31 --group 东区 --note 3 楼",
			"invite --until 2027-03-31 --group=东区 --user ubuntu a --note=3 楼",
		} {
			if code, _, errOut := s.run(line, ""); code != ExitOK {
				t.Fatalf("%s: %s", line, errOut)
			}
			m := must(s.ops.Machine(s.ctx, s.alice, "a"))
			m.ID = 0
			if i == 0 {
				first = m
			} else if !reflect.DeepEqual(m, first) {
				t.Errorf("%s: %+v, want %+v", line, m, first)
			}
			must(s.ops.Revoke(s.ctx, s.alice, "a"))
		}
	})
}

// What known-hosts prints is read by ssh, which must find every key under the
// name that people log in with.
func TestKnownHostsCanBeRead(t *testing.T) {
	random := rand.New(rand.NewPCG(9, 10))
	inScene(t, func(s *scene) {
		want := map[string]string{}
		for range 60 {
			name := randomName(random)
			if _, taken := want[name+".hop"]; taken {
				continue
			}
			s.active(name, ops.InviteOptions{})
			want[name+".hop"] = string(testKey(200 + s.next).Marshal())
		}
		_, out, _ := s.run("known-hosts", "")
		got, rest := map[string]string{}, []byte(out)
		for len(rest) > 0 {
			marker, hosts, key, comment, r, err := ssh.ParseKnownHosts(rest)
			if err != nil || marker != "" || comment != "" || len(hosts) != 1 {
				t.Fatalf("marker %q, hosts %q, comment %q, %v", marker, hosts, comment, err)
			}
			got[hosts[0]], rest = string(key.Marshal()), r
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("read back %d machines, want %d", len(got), len(want))
		}
	})
}

func randomName(random *rand.Rand) string {
	const first = "abcdefghijklmnopqrstuvwxyz0123456789"
	name := []byte{first[random.IntN(len(first))]}
	for range random.IntN(31) {
		name = append(name, (first + "-")[random.IntN(len(first)+1)])
	}
	return string(name)
}
