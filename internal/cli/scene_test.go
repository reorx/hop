package cli

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

var update = flag.Bool("update", false, "write the golden files instead of comparing with them")

func TestMain(m *testing.M) {
	time.Local = must(time.LoadLocation("Asia/Shanghai"))
	os.Exit(m.Run())
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func testKey(n byte) ssh.PublicKey {
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = n
	return must(ssh.NewPublicKey(ed25519.NewKeyFromSeed(seed).Public()))
}

func keyLine(n byte, comment string) string {
	return strings.TrimSpace(strings.TrimSpace(string(ssh.MarshalAuthorizedKey(testKey(n))))+" "+comment) + "\n"
}

// fakeLive is a hub in which the test decides who is connected.
type fakeLive struct {
	store  *store.Store
	mu     sync.Mutex
	status map[int64]hub.Status
	found  hub.Status // by the first check of a machine that hop connects to
	probe  error
}

func (f *fakeLive) Status(id int64) hub.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.status[id]; ok {
		return s
	}
	return hub.Status{State: hub.StateOffline}
}

func (f *fakeLive) set(id int64, s hub.Status) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status[id] = s
}

func (f *fakeLive) Check(_ context.Context, id int64) (hub.Status, error) {
	s := f.Status(id)
	if s.Check != nil {
		c := *s.Check
		c.At = time.Now()
		s.Check = &c
		f.set(id, s)
	}
	return s, nil
}

func (f *fakeLive) DropMachine(id int64, _ string) { f.set(id, hub.Status{State: hub.StateOffline}) }

func (f *fakeLive) DropSessions(id int64) int {
	s := f.Status(id)
	n := len(s.Logins)
	s.Logins = nil
	f.set(id, s)
	return n
}

func (f *fakeLive) DropPerson(int64) {}

func (f *fakeLive) Watch(id int64) {
	s := f.found
	s.Since = time.Now()
	if s.Check != nil {
		c := *s.Check
		c.At = time.Now()
		s.Check = &c
	}
	f.set(id, s)
}

func (f *fakeLive) Probe(context.Context, string, []string) error { return f.probe }

func (f *fakeLive) KeysInUse() map[string]bool { return nil }

// DropNotAllowed looks at the logins that the test has set.
func (f *fakeLive) DropNotAllowed() (dropped []hub.Dropped, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, s := range f.status {
		s.Logins = slices.DeleteFunc(slices.Clone(s.Logins), func(l hub.Login) bool {
			may := must(f.store.MayLogin(context.Background(), l.PersonID, id))
			if !may {
				dropped = append(dropped, hub.Dropped{PersonID: l.PersonID, MachineID: id})
			}
			return !may
		})
		f.status[id] = s
	}
	return dropped, nil
}

func healthy() hub.Status {
	return hub.Status{State: hub.StateOnline, Check: &hub.Check{OK: true, HostKeyOK: true}}
}

// asAdmin adds somebody like the people of the first two phases.
var asAdmin = ops.AccessEdit{Role: store.RoleAdmin}

// scene is a hop in a bubble of fake time, in which alice gives commands.
type scene struct {
	t     *testing.T
	ctx   context.Context
	cli   *CLI
	ops   *ops.Ops
	store *store.Store
	live  *fakeLive
	alice int64
	next  byte // for keys of machines

	transcript strings.Builder
}

// present is when the commands of the golden files are given.
const present = "2026-12-22 15:00"

func inScene(t *testing.T, test func(s *scene)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		db := must(store.Create(filepath.Join(t.TempDir(), "hop.db")))
		defer db.Close()
		s := &scene{t: t, ctx: t.Context(), store: db, live: &fakeLive{store: db, status: map[int64]hub.Status{}, found: healthy()}}
		s.ops = ops.New(db, s.live, "https://hop.example.com")
		s.cli = New(s.ops)
		s.at("2026-10-01 09:00")
		s.alice = s.person("alice", 100, "alice@laptop")
		test(s)
	})
}

// at lets time pass until a moment, given as in present.
func (s *scene) at(moment string) time.Time {
	s.t.Helper()
	t := must(time.ParseInLocation("2006-01-02 15:04", moment, time.Local))
	if t.Before(time.Now()) {
		s.t.Fatalf("%s is over", moment)
	}
	time.Sleep(time.Until(t))
	return t
}

func (s *scene) person(name string, key byte, comment string) int64 {
	s.t.Helper()
	return must(s.ops.AddPerson(s.ctx, s.alice, name, []byte(keyLine(key, comment)), asAdmin)).Person.ID
}

func (s *scene) invite(name string, o ops.InviteOptions) string {
	s.t.Helper()
	return must(s.ops.Invite(s.ctx, s.alice, name, o)).Code
}

func (s *scene) pending(name string, o ops.InviteOptions) (check string) {
	s.t.Helper()
	s.next++
	return must(s.ops.Enroll(s.ctx, ops.EnrollRequest{
		Code: s.invite(name, o), Key: testKey(s.next), RemoteIP: fmt.Sprintf("203.0.113.%d", s.next), Hostname: fmt.Sprintf("edge-node-%02d", s.next),
		OS: "Debian 12", Arch: "x86_64", HostKeys: []string{keyLine(200+s.next, "")},
	})).CheckCode
}

// pendingOf is a machine that user has set up without root, or without systemd.
func (s *scene) pendingOf(name string, o ops.InviteOptions, user, startup string) (check string) {
	s.t.Helper()
	s.next++
	return must(s.ops.Enroll(s.ctx, ops.EnrollRequest{
		Code: s.invite(name, o), Key: testKey(s.next), RemoteIP: fmt.Sprintf("203.0.113.%d", s.next), Hostname: fmt.Sprintf("edge-node-%02d", s.next),
		OS: "Debian 12", Arch: "x86_64", HostKeys: []string{keyLine(200+s.next, "")}, User: user, Startup: startup, InsteadOf: "root",
	})).CheckCode
}

func (s *scene) activeOf(name string, o ops.InviteOptions, user, startup string) ops.Machine {
	s.t.Helper()
	return must(s.ops.Confirm(s.ctx, s.alice, name, s.pendingOf(name, o, user, startup))).Machine
}

func (s *scene) active(name string, o ops.InviteOptions) ops.Machine {
	s.t.Helper()
	return must(s.ops.Confirm(s.ctx, s.alice, name, s.pending(name, o))).Machine
}

// direct adds a machine that hop connects to.
func (s *scene) direct(name, address string, o ops.InviteOptions) ops.Machine {
	s.t.Helper()
	s.next++
	m := must(s.ops.AddDirect(s.ctx, s.alice, name, address, []byte(keyLine(200+s.next, "")), o)).Machine
	must(s.store.StartPresence(s.ctx, m.ID, "", time.Now()))
	return m
}

func (s *scene) connect(m ops.Machine, state hub.State, c *hub.Check, logins ...hub.Login) {
	s.t.Helper()
	must(s.store.StartPresence(s.ctx, m.ID, m.IP, time.Now()))
	s.live.set(m.ID, hub.Status{State: state, Since: time.Now(), RemoteIP: m.IP, Check: c, Logins: logins})
}

func (s *scene) disconnect(m ops.Machine, reason string) {
	s.t.Helper()
	rows := must(s.store.Presence(s.ctx, m.ID))
	if err := s.store.EndPresence(s.ctx, rows[len(rows)-1].ID, reason, time.Now()); err != nil {
		s.t.Fatal(err)
	}
	s.live.set(m.ID, hub.Status{State: hub.StateOffline})
}

func (s *scene) record(kind string, person int64, m ops.Machine, detail map[string]any) {
	s.t.Helper()
	if err := s.store.AddEvent(s.ctx, store.NewEvent{At: time.Now(), Kind: kind, PersonID: person, MachineID: m.ID, Detail: detail}); err != nil {
		s.t.Fatal(err)
	}
}

func settingsOf(group, until, note string) ops.InviteOptions {
	return ops.InviteOptions{Settings: ops.Settings{Group: &group, Until: &until, Note: &note}}
}

// everyday has a machine in each of the common states. vendor-a, vendor-b, ctrl-0
// and ctrl-1 look like in the example of the plan.
func (s *scene) everyday() {
	s.t.Helper()
	ok := &hub.Check{OK: true, HostKeyOK: true}
	s.at("2026-11-02 10:00")
	bob := s.person("bob", 101, "bob@work")
	s.at("2026-11-08 10:00")
	a := s.active("vendor-a", settingsOf("供应商", "2027-03-31", "机房每晚断电，早上恢复"))
	c0 := s.active("ctrl-0", settingsOf("现场", "", ""))
	c1 := s.active("ctrl-1", settingsOf("现场", "", "西门控制器"))
	old := s.active("old-nas", ops.InviteOptions{})
	s.connect(a, hub.StateOnline, ok)
	s.connect(c0, hub.StateOnline, ok)
	s.connect(c1, hub.StateOnline, ok)

	s.at("2026-12-19 10:30")
	must(s.ops.Revoke(s.ctx, s.alice, old.Name))
	s.at("2026-12-21 13:41")
	s.disconnect(c1, store.ReasonTimeout)
	s.at("2026-12-21 22:10")
	s.disconnect(a, store.ReasonClosed)
	s.at("2026-12-22 07:13")
	s.connect(a, hub.StateOnline, ok)
	s.at("2026-12-22 12:30")
	s.record(store.EventSSHDDown, 0, c0, nil)
	s.live.set(c0.ID, hub.Status{State: hub.StateUnresponsive, Since: time.Now(), RemoteIP: c0.IP, Check: &hub.Check{At: time.Now()}})
	s.at("2026-12-22 13:20")
	session := must(s.store.StartSession(s.ctx, bob, a.ID, "198.51.100.8", time.Now()))
	s.at("2026-12-22 14:32")
	if err := s.store.EndSession(s.ctx, session, store.SessionEnd{At: time.Now(), Reason: store.ReasonClosed, BytesUp: 5120, BytesDown: 73728}); err != nil {
		s.t.Fatal(err)
	}
	s.at("2026-12-22 14:35")
	must(s.store.StartSession(s.ctx, s.alice, a.ID, "198.51.100.7", time.Now()))
	if err := s.store.TouchKey(s.ctx, ssh.FingerprintSHA256(testKey(100)), time.Now()); err != nil {
		s.t.Fatal(err)
	}
	login := hub.Login{PersonID: s.alice, Person: "alice", StartedAt: time.Now()}
	s.at("2026-12-22 14:51")
	s.pending("vendor-b", settingsOf("", "2027-01-31", ""))
	status := s.live.Status(a.ID)
	status.Logins, status.Check = []hub.Login{login}, &hub.Check{OK: true, HostKeyOK: true, At: time.Now()}
	s.live.set(a.ID, status)
	s.at(present)
}

// run gives a command and returns what came back.
func (s *scene) run(line, stdin string) (code int, stdout, stderr string) {
	s.t.Helper()
	return s.runAs(s.alice, "alice", line, stdin)
}

func (s *scene) runAs(id int64, name, line, stdin string) (code int, stdout, stderr string) {
	s.t.Helper()
	var out, errOut bytes.Buffer
	code = s.cli.Run(s.ctx, Request{PersonID: id, Person: name, Line: line, Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errOut})
	return code, out.String(), errOut.String()
}

// say adds a command and everything it said to the transcript.
func (s *scene) say(line string) { s.t.Helper(); s.sayWith(line, "", "") }

// sayWith is say with a file for stdin. shown is how that looks in a shell.
func (s *scene) sayWith(line, shown, stdin string) {
	s.t.Helper()
	s.write(line, shown)(s.run(line, stdin))
}

// sayAs is say for somebody else than alice.
func (s *scene) sayAs(name, line string) {
	s.t.Helper()
	s.write(line, " # "+name)(s.runAs(must(s.store.PersonByName(s.ctx, name)).ID, name, line, ""))
}

func (s *scene) write(line, shown string) func(code int, out, errOut string) {
	return func(code int, out, errOut string) { s.t.Helper(); s.writeDown(line, shown, code, out, errOut) }
}

func (s *scene) writeDown(line, shown string, code int, out, errOut string) {
	s.t.Helper()
	if s.transcript.Len() > 0 {
		s.transcript.WriteString("\n")
	}
	fmt.Fprintf(&s.transcript, "$ %s\n%s", strings.TrimSpace("ssh hop "+line+" "+shown), out)
	if errOut != "" {
		fmt.Fprintf(&s.transcript, "[stderr]\n%s", errOut)
	}
	if code != ExitOK {
		fmt.Fprintf(&s.transcript, "[exit %d]\n", code)
	}
	if strings.Contains(line, "--json") && !json.Valid([]byte(out)) {
		s.t.Errorf("%s: stdout is not JSON:\n%s", line, out)
	}
	if out != "" && !strings.HasSuffix(out, "\n") {
		s.t.Errorf("%s: the output does not end with a line break", line)
	}
}

var (
	randomCode  = regexp.MustCompile(`bash -s -- [A-Z2-9]{4}-[A-Z2-9]{4}`)
	randomLogin = regexp.MustCompile(`/login#[A-Za-z0-9_-]{43}`)
)

// golden compares the transcript with testdata/<name>.txt.
func (s *scene) golden(name string) {
	s.t.Helper()
	got := randomCode.ReplaceAllString(s.transcript.String(), "bash -s -- 7F3K-92QD")
	got = randomLogin.ReplaceAllString(got, "/login#cVd4Jm2sTqYp7LkXw9RbNf0ZhGe5UaCi8OoE1yMtKxQ")
	s.transcript.Reset()
	path := filepath.Join("testdata", name+".txt")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			s.t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		s.t.Fatal(err)
	}
	if got != string(want) {
		s.t.Errorf("%s differs from what the commands say now. If that is right, run the tests with -update.\ngot:\n%s\nwant:\n%s", path, got, want)
	}
}

// silent is a stdin on which nothing arrives until it is closed.
type silent struct{ closed chan struct{} }

func (s silent) Read([]byte) (int, error) { <-s.closed; return 0, io.EOF }
