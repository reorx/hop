package ops

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/store"
)

// The server of these tests has daylight saving time, so that tests notice when
// a rule depends on days of 24 hours.
func TestMain(m *testing.M) {
	time.Local = must(time.LoadLocation("Europe/Berlin"))
	os.Exit(m.Run())
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got error %v, want %v", err, want)
	}
}

// asAdmin is what tests add people as when it is not about access.
var asAdmin = AccessEdit{Role: store.RoleAdmin}

func testKey(n byte) ssh.PublicKey {
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = n
	return must(ssh.NewPublicKey(ed25519.NewKeyFromSeed(seed).Public()))
}

func keyLine(n byte, comment string) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(testKey(n)))) + " " + comment
}

// fakeLive is a hub in which the test decides who is connected.
type fakeLive struct {
	t       *testing.T
	store   *store.Store
	mu      sync.Mutex // for what follows
	status  map[int64]hub.Status
	dropped []string // what was disconnected, in this order
	watched []string // which machines were asked to be watched, and where
	probed  []string // addresses with the keys that were expected there
	probe   error    // what comes of that
}

func (f *fakeLive) Status(id int64) hub.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.status[id]; ok {
		return s
	}
	return hub.Status{State: hub.StateOffline}
}

func (f *fakeLive) Check(_ context.Context, id int64) (hub.Status, error) {
	s := f.Status(id)
	if s.State != hub.StateOffline {
		s.Check = &hub.Check{OK: s.State == hub.StateOnline, HostKeyOK: true, At: time.Now()}
		f.set(id, s)
	}
	return s, nil
}

// DropMachine fails the test unless the database already refuses the machine:
// otherwise it could connect again at once.
func (f *fakeLive) DropMachine(id int64, reason string) {
	m := must(f.store.MachineByID(context.Background(), id))
	if m.CanConnect(time.Now()) {
		f.t.Errorf("%s was disconnected while it may still dial in", m.Name)
	}
	f.drop("machine %s: %s", m.Name, reason)
	f.set(id, hub.Status{State: hub.StateOffline})
}

func (f *fakeLive) DropSessions(id int64) int {
	s := f.Status(id)
	n := len(s.Logins)
	s.Logins = nil
	f.set(id, s)
	f.drop("sessions on %d", id)
	return n
}

func (f *fakeLive) DropPerson(id int64) {
	for _, p := range must(f.store.ListPeople(context.Background())) {
		if p.ID == id {
			f.t.Errorf("%s was disconnected before being removed", p.Name)
		}
	}
	f.drop("person %d", id)
}

// DropNotAllowed asks the real store, like the real hub.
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

func (f *fakeLive) KeysInUse() map[string]bool { return nil }

// Watch finds every machine at once.
func (f *fakeLive) Watch(id int64) {
	m := must(f.store.MachineByID(context.Background(), id))
	f.mu.Lock()
	f.watched = append(f.watched, m.Name+" at "+m.Address)
	f.mu.Unlock()
	if s := f.Status(id); s.State == hub.StateOffline {
		f.set(id, hub.Status{State: hub.StateOnline, Since: time.Now()})
	}
}

func (f *fakeLive) Probe(_ context.Context, address string, hostKeys []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.probed = append(f.probed, address+" "+strings.Join(hostKeys, ","))
	return f.probe
}

func (f *fakeLive) set(id int64, s hub.Status) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status[id] = s
}

func (f *fakeLive) drop(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dropped = append(f.dropped, fmt.Sprintf(format, args...))
}

// world is a hop with one person, alice, in a bubble of fake time.
type world struct {
	*testing.T
	ops   *Ops
	store *store.Store
	live  *fakeLive
	alice int64
	ctx   context.Context // ends when the test function returns, before the store closes
}

// run starts Ops.Run in the background.
func (w *world) run() { go w.ops.Run(w.ctx) }

func inWorld(t *testing.T, start time.Time, test func(w *world)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(start))
		s := must(store.Create(filepath.Join(t.TempDir(), "hop.db")))
		defer s.Close()
		ctx, cancel := context.WithCancel(t.Context())
		defer synctest.Wait()
		defer cancel()
		live := &fakeLive{t: t, store: s, status: map[int64]hub.Status{}}
		w := &world{T: t, ctx: ctx, store: s, live: live, ops: New(s, live, "https://hop.example.com/")}
		w.alice = must(w.ops.AddPerson(ctx, 0, "alice", []byte(keyLine(100, "alice@laptop")), asAdmin)).Person.ID
		test(w)
	})
}

var noon = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func (w *world) invite(name string, o InviteOptions) Invitation {
	w.Helper()
	in, err := w.ops.Invite(w.ctx, w.alice, name, o)
	check(w.T, err)
	return in
}

func (w *world) enroll(code string, key byte) (EnrollResult, error) {
	return w.ops.Enroll(w.ctx, EnrollRequest{
		Code: code, Key: testKey(key), RemoteIP: "192.0.2.10", Hostname: "node-1", OS: "Debian 12", Arch: "x86_64",
		HostKeys: []string{keyLine(200, "root@node-1")},
	})
}

func (w *world) pending(name string, key byte) EnrollResult {
	w.Helper()
	r, err := w.enroll(w.invite(name, InviteOptions{}).Code, key)
	check(w.T, err)
	return r
}

func (w *world) active(name string, key byte) Machine {
	w.Helper()
	m, err := w.ops.Confirm(w.ctx, w.alice, name, w.pending(name, key).CheckCode)
	check(w.T, err)
	return m.Machine
}

func (w *world) connect(id int64, state hub.State, logins ...hub.Login) {
	w.live.set(id, hub.Status{State: state, Since: time.Now(), RemoteIP: "192.0.2.99", Logins: logins})
}

func (w *world) machine(name string) Machine {
	w.Helper()
	m, err := w.ops.Machine(w.ctx, w.alice, name)
	check(w.T, err)
	return m
}

func (w *world) kinds() string {
	w.Helper()
	events := must(w.store.Events(w.ctx, store.EventFilter{}))
	kinds := make([]string, len(events))
	for i, e := range events {
		kinds[len(events)-1-i] = e.Kind
	}
	return strings.Join(kinds, " ")
}

func TestFromInvitationToConfirmation(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		in := w.invite("Vendor-B.hop", InviteOptions{Settings: Settings{Group: new("东区"), Until: new("2027-03-31"), Note: new("机房 3 楼")}, User: new("ubuntu")})
		if in.Command != "curl -fsSL https://hop.example.com/install.sh | bash -s -- "+in.Code {
			t.Errorf("command: %s", in.Command)
		}
		if in.Replaced || in.Machine.Name != "vendor-b" || in.Machine.State != StateInvited || !in.Machine.InviteExpiresAt.Equal(noon.Add(24*time.Hour)) {
			t.Errorf("invitation: %+v", in)
		}
		time.Sleep(time.Hour)
		r, err := w.enroll(strings.ToLower(in.Code), 1)
		check(t, err)
		want := EnrollResult{Name: "vendor-b", User: "ubuntu", CheckCode: names.CheckCode(testKey(1)), LoginKeys: []string{keyLine(100, "hop:alice")}}
		if !reflect.DeepEqual(r, want) {
			t.Errorf("enrolled: %+v\nwant %+v", r, want)
		}
		if m := w.machine("vendor-b"); m.State != StatePending || !m.Since.Equal(noon.Add(time.Hour)) || m.IP != "192.0.2.10" {
			t.Errorf("pending: %+v", m)
		}

		time.Sleep(time.Hour)
		m, err := w.ops.Confirm(w.ctx, w.alice, "vendor-b", " "+strings.ToLower(strings.ReplaceAll(r.CheckCode, "-", ""))+" ")
		check(t, err)
		if m.State != StateOffline || !m.NeverConnected || !m.Since.Equal(noon.Add(2*time.Hour)) {
			t.Errorf("confirmed: %+v", m)
		}
		if got := w.kinds(); got != "person_added invited enrolled confirmed" {
			t.Errorf("events: %s", got)
		}
	})
}

func TestWrongCheckCode(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		right := w.pending("vendor-b", 1).CheckCode
		wrong := names.CheckCode(testKey(2))
		_, err := w.ops.Confirm(w.ctx, w.alice, "vendor-b", wrong)
		wantErr(t, err, ErrCodeMismatch)
		if strings.Contains(err.Error(), right) {
			t.Error("the error gives away the right code")
		}
		if got := w.kinds(); got != "person_added invited enrolled code_mismatch" {
			t.Errorf("events: %s", got)
		}
		// A code of the wrong length is a slip of the hand, not another machine.
		for _, input := range []string{right[:18], right + "A", ""} {
			var bad *InputError
			_, err := w.ops.Confirm(w.ctx, w.alice, "vendor-b", input)
			if !errors.As(err, &bad) || bad.Field != FieldCode || strings.Contains(err.Error(), right) {
				t.Errorf("%q: %v", input, err)
			}
		}
		if m := w.machine("vendor-b"); m.State != StatePending {
			t.Errorf("the machine is %s", m.State)
		}
		if got := w.kinds(); got != "person_added invited enrolled code_mismatch" {
			t.Errorf("events: %s", got)
		}
	})
}

func TestInviteCodes(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		in := w.invite("a", InviteOptions{})
		for _, code := range []string{"", "nonsense", "2222-2222", in.Code + "A"} {
			_, err := w.enroll(code, 1)
			wantErr(t, err, ErrInvalidCode)
		}
		first, err := w.enroll(in.Code, 1)
		check(t, err)
		again, err := w.enroll(in.Code, 1)
		check(t, err)
		if !reflect.DeepEqual(first, again) {
			t.Errorf("the retry got %+v, the first attempt %+v", again, first)
		}
		_, err = w.enroll(in.Code, 2)
		wantErr(t, err, ErrInvalidCode)

		in = w.invite("b", InviteOptions{})
		time.Sleep(24 * time.Hour)
		if !w.machine("b").InviteExpired(time.Now()) {
			t.Error("the invitation does not show as expired")
		}
		_, err = w.enroll(in.Code, 3)
		wantErr(t, err, ErrInvalidCode)
	})
}

func TestInviteAgainReplacesTheCodeAndKeepsTheSettings(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		first := w.invite("a", InviteOptions{Settings: Settings{Group: new("东区"), Until: new("2027-03-31"), Note: new("3 楼")}, User: new("ubuntu")})
		time.Sleep(time.Hour)
		second := w.invite("a", InviteOptions{Settings: Settings{Group: new("西区")}})
		if !second.Replaced || second.Code == first.Code || !second.Machine.Since.Equal(noon.Add(time.Hour)) {
			t.Errorf("second invitation: %+v", second)
		}
		m := second.Machine
		if m.Group != "西区" || m.Note != "3 楼" || m.LoginUser != "ubuntu" || !m.ExpiresAt.Equal(*first.Machine.ExpiresAt) {
			t.Errorf("settings after the second invitation: %+v", m)
		}
		third := w.invite("a", InviteOptions{Settings: Settings{Group: new(""), Until: new("")}}).Machine
		if third.Group != "" || third.ExpiresAt != nil || third.Note != "3 楼" {
			t.Errorf("settings after the third invitation: %+v", third)
		}
		_, err := w.enroll(first.Code, 1)
		wantErr(t, err, ErrInvalidCode)
		_, err = w.enroll(second.Code, 1)
		wantErr(t, err, ErrInvalidCode)
	})
}

func TestEnrollRefusesBadReports(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		in := w.invite("a", InviteOptions{})
		request := EnrollRequest{Code: in.Code, Key: testKey(1), HostKeys: []string{keyLine(200, "")}}

		for name, hostKeys := range map[string][]string{"none": nil, "only DSA": {dsaKey}, "not a key": {"nonsense"}, "with options": {"restrict " + keyLine(200, "")}, "too many": strings.Split(strings.Repeat(keyLine(200, "")+"\n", 40)+"x", "\n")} {
			r := request
			r.HostKeys = hostKeys
			if _, err := w.ops.Enroll(w.ctx, r); !errors.Is(err, ErrHostKeys) {
				t.Errorf("host keys, %s: %v", name, err)
			}
		}

		r := request
		r.Key = testKey(100)
		_, err := w.ops.Enroll(w.ctx, r)
		var used *store.KeyInUseError
		if !errors.As(err, &used) || used.Person != "alice" {
			t.Errorf("the key of a person: %v", err)
		}

		// None of that used up the code. Control characters could rewrite the
		// terminal of whoever looks at the machine.
		r = request
		r.HostKeys = []string{dsaKey, keyLine(200, "root@node-1")}
		r.Hostname, r.OS, r.Arch = "node\x1b[2J-1\n", "Debian\t12\u202e", strings.Repeat("x", 500)
		_, err = w.ops.Enroll(w.ctx, r)
		check(t, err)
		if m := w.machine("a"); len(m.HostKeys) != 1 || m.Hostname != "node[2J-1" || m.OS != "Debian 12" || len(m.Arch) != 100 {
			t.Errorf("stored %q, %q, %q", m.Hostname, m.OS, m.Arch)
		}
	})
}

// What a machine says about its login user has to be complete and make sense,
// whatever the invitation says. Only then is it compared.
func TestEnrollWithoutRoot(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		in := w.invite("a", InviteOptions{})
		request := func(user, startup, insteadOf string) EnrollRequest {
			return EnrollRequest{Code: in.Code, Key: testKey(1), HostKeys: []string{keyLine(200, "")}, User: user, Startup: startup, InsteadOf: insteadOf}
		}
		before := w.machine("a")
		for _, r := range []EnrollRequest{
			request("deploy", "", "root"),
			request("", "service", ""),
			request("", "service", "root"),
			request("", "", "root"),
			request("deploy", "magic", "root"),
			request("deploy", "Service", "root"),
			request("deploy", "service", "deploy"),
			request("deploy", "service", "Root"),
			request("deploy@example.com", "service", "root"),
			request("-oProxyCommand=x", "service", "root"),
			request("de ploy", "service", "root"),
			request("deploy\nroot", "service", "root"),
			request("部署", "service", "root"),
			request(strings.Repeat("a", 33), "service", "root"),
		} {
			if _, err := w.ops.Enroll(w.ctx, r); !errors.Is(err, ErrOwnUser) {
				t.Errorf("%q, %q, %q: %v", r.User, r.Startup, r.InsteadOf, err)
			}
		}
		var other *store.OtherUserError
		if _, err := w.ops.Enroll(w.ctx, request("deploy", "cron", "")); !errors.As(err, &other) || *other != (store.OtherUserError{Name: "a", User: "root"}) {
			t.Errorf("another user: %v", err)
		}
		if now := w.machine("a"); !reflect.DeepEqual(now, before) || w.kinds() != "person_added invited" {
			t.Errorf("turned down, but now it is %+v, events %s", now, w.kinds())
		}

		r, err := w.ops.Enroll(w.ctx, request("deploy", "cron", "root"))
		check(t, err)
		if r.User != "deploy" || r.CheckCode == "" {
			t.Errorf("%+v", r)
		}
		if m := w.machine("a"); m.LoginUser != "deploy" || m.Startup != store.StartupCron || m.LoginCommand() != "ssh deploy@a.hop" {
			t.Errorf("%+v", m)
		}
	})
}

// Who the scripts belong to does not follow from the login user: root can install a
// system service for another one.
func TestScriptUser(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		enroll := func(name, invited string, key byte, user, startup string) Machine {
			in := w.invite(name, InviteOptions{User: &invited})
			_, err := w.ops.Enroll(w.ctx, EnrollRequest{Code: in.Code, Key: testKey(key), HostKeys: []string{keyLine(200, "")}, User: user, Startup: startup})
			check(t, err)
			return w.machine(name)
		}
		for _, c := range []struct {
			m    Machine
			want string
		}{
			{enroll("system", "root", 1, "", ""), "root"},
			{enroll("system-ubuntu", "ubuntu", 2, "", ""), "root"},
			{enroll("own", "ubuntu", 3, "ubuntu", "service"), "ubuntu"},
			{enroll("no-systemd", "root", 4, "root", "cron"), "root"},
		} {
			if got := c.m.ScriptUser(); got != c.want {
				t.Errorf("%s: %s, want %s", c.m.Name, got, c.want)
			}
		}
	})
}

func TestStartupAfterRepair(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.pending("system", 1)
		in := w.invite("own", InviteOptions{User: new("deploy")})
		_, err := w.ops.Enroll(w.ctx, EnrollRequest{Code: in.Code, Key: testKey(2), HostKeys: []string{keyLine(200, "")}, User: "deploy", Startup: "manual"})
		check(t, err)
		for _, c := range []struct {
			startup, want string
			err           error
		}{
			{"", "manual", nil}, {"cron", "cron", nil}, {"", "cron", nil}, {"service", "service", nil}, {"service", "service", nil},
			{"magic", "service", ErrStartup}, {"manual", "manual", nil},
		} {
			for key := byte(1); key <= 2; key++ {
				_, err := w.ops.LoginKeys(w.ctx, testKey(key), c.startup)
				if !errors.Is(err, c.err) {
					t.Errorf("%q from machine %d: %v", c.startup, key, err)
				}
			}
			if own, system := w.machine("own").Startup, w.machine("system").Startup; own != c.want || system != "" {
				t.Errorf("after %q: %q and %q", c.startup, own, system)
			}
		}
		_, err = w.ops.Revoke(w.ctx, w.alice, "own")
		check(t, err)
		_, err = w.ops.LoginKeys(w.ctx, testKey(2), "cron")
		wantErr(t, err, ErrInvalidCode)
		if m := w.machine("own"); m.Startup != "manual" {
			t.Errorf("a revoked machine changed: %+v", m)
		}
	})
}

func TestLoginKeysForRepair(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.pending("waiting", 1)
		active := w.active("active", 2)
		w.active("gone", 3)
		_, err := w.ops.Revoke(w.ctx, w.alice, "gone")
		check(t, err)
		must(w.ops.AddPerson(w.ctx, w.alice, "bob", []byte(keyLine(101, "")), asAdmin))

		for key, name := range map[byte]string{1: "waiting", 2: "active"} {
			got, err := w.ops.LoginKeys(w.ctx, testKey(key), "")
			check(t, err)
			want := EnrollResult{Name: name, User: "root", LoginKeys: []string{keyLine(100, "hop:alice"), keyLine(101, "hop:bob")}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s got %+v, want %+v", name, got, want)
			}
		}
		for name, key := range map[string]byte{"revoked": 3, "a person's": 100, "unknown": 50} {
			if _, err := w.ops.LoginKeys(w.ctx, testKey(key), ""); !errors.Is(err, ErrInvalidCode) {
				t.Errorf("key that is %s: %v", name, err)
			}
		}
		// The rule holds from the moment of expiry, whether or not Run got to it.
		_, _, err = w.ops.Update(w.ctx, w.alice, active.Name, Settings{Until: new("2026-12-22")})
		check(t, err)
		time.Sleep(24 * time.Hour)
		_, err = w.ops.LoginKeys(w.ctx, testKey(2), "")
		wantErr(t, err, ErrInvalidCode)
	})
}

func TestRevokeRefuseAndKick(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		a, b := w.active("a", 1), w.active("b", 2)
		login := hub.Login{PersonID: w.alice, Person: "alice", StartedAt: noon}
		w.connect(a.ID, hub.StateOnline, login, login)
		w.connect(b.ID, hub.StateOnline, login)

		if n, err := w.ops.Kick(w.ctx, w.alice, "a"); n != 2 || err != nil {
			t.Errorf("kick: %d, %v", n, err)
		}
		if n, err := w.ops.Kick(w.ctx, w.alice, "a"); n != 0 || err != nil {
			t.Errorf("kick with nobody there: %d, %v", n, err)
		}
		was, err := w.ops.Revoke(w.ctx, w.alice, "b")
		check(t, err)
		if was.State != StateOnline || len(was.Logins) != 1 {
			t.Errorf("Revoke returned %+v, want the machine as it was", was)
		}
		w.pending("c", 3)
		_, err = w.ops.Refuse(w.ctx, w.alice, "c")
		check(t, err)
		w.invite("d", InviteOptions{})
		_, err = w.ops.Revoke(w.ctx, w.alice, "d")
		check(t, err)

		if want := []string{fmt.Sprintf("sessions on %d", a.ID), fmt.Sprintf("sessions on %d", a.ID), "machine b: revoked"}; !reflect.DeepEqual(w.live.dropped[:3], want) {
			t.Errorf("dropped %q, want %q", w.live.dropped, want)
		}
		if got := w.kinds(); !strings.HasSuffix(got, "confirmed kicked revoked invited enrolled refused invited revoked") {
			t.Errorf("events: %s", got)
		}
		if m := w.machine("a"); m.State != StateOnline {
			t.Errorf("a is %s", m.State)
		}
		for name, reason := range map[string]string{"b": store.RevokeManual, "c": store.RevokeRefused, "d": store.RevokeManual} {
			if m := w.machine(name); m.State != StateRevoked || m.RevokeReason != reason || !m.Since.Equal(*m.RevokedAt) {
				t.Errorf("%s: %+v", name, m)
			}
		}
		// The key stays refused under any name.
		_, err = w.enroll(w.invite("e", InviteOptions{}).Code, 2)
		var used *store.KeyInUseError
		if !errors.As(err, &used) || used.Machine != "b" {
			t.Errorf("a revoked key enrolled again: %v", err)
		}
	})
}

func TestWrongStatus(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.invite(store.StatusInvited, InviteOptions{})
		w.pending(store.StatusPending, 1)
		w.active(store.StatusActive, 2)
		w.active(store.StatusRevoked, 3)
		_, err := w.ops.Revoke(w.ctx, w.alice, store.StatusRevoked)
		check(t, err)
		before := w.kinds()

		ctx := w.ctx
		actions := map[string]func(name string) error{
			ActionInvite:  func(n string) error { _, err := w.ops.Invite(ctx, w.alice, n, InviteOptions{}); return err },
			ActionConfirm: func(n string) error { _, err := w.ops.Confirm(ctx, w.alice, n, "AAAA-AAAA-AAAA-AAAA"); return err },
			ActionRefuse:  func(n string) error { _, err := w.ops.Refuse(ctx, w.alice, n); return err },
			ActionUpdate: func(n string) error {
				_, _, err := w.ops.Update(ctx, w.alice, n, Settings{Note: new("x")})
				return err
			},
			ActionKick:   func(n string) error { _, err := w.ops.Kick(ctx, w.alice, n); return err },
			ActionCheck:  func(n string) error { _, err := w.ops.Check(ctx, w.alice, n); return err },
			ActionRevoke: func(n string) error { _, err := w.ops.Revoke(ctx, w.alice, n); return err },
		}
		refused := map[string]string{
			ActionInvite:  "pending active",
			ActionConfirm: "invited active revoked",
			ActionRefuse:  "invited active revoked",
			ActionUpdate:  "revoked",
			ActionKick:    "invited pending revoked",
			ActionCheck:   "invited pending revoked",
			ActionRevoke:  "revoked",
		}
		for action, statuses := range refused {
			for status := range strings.FieldsSeq(statuses) {
				err := actions[action](status)
				var got *StatusError
				if !errors.As(err, &got) || *got != (StatusError{Action: action, Machine: status, Status: status}) {
					t.Errorf("%s a machine that is %s: %v", action, status, err)
				}
			}
			var bad *InputError
			if err := actions[action]("no_name"); !errors.As(err, &bad) || bad.Field != FieldName {
				t.Errorf("%s with a malformed name: %v", action, err)
			}
		}
		delete(actions, ActionInvite)
		for action, run := range actions {
			var missing *NotFoundError
			if err := run("nobody"); !errors.As(err, &missing) || missing.Machine != "nobody" || !errors.Is(err, store.ErrNotFound) {
				t.Errorf("%s an unknown machine: %v", action, err)
			}
		}
		if got := w.kinds(); got != before {
			t.Errorf("a refused action was recorded: %s", got)
		}
	})
}

func TestUpdate(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.invite("a", InviteOptions{Settings: Settings{Group: new("东区")}})
		m, changed, err := w.ops.Update(w.ctx, w.alice, "a", Settings{Group: new("东区"), Until: new("2027-03-31"), Note: new("x")})
		check(t, err)
		if changed.Group != nil || changed.Note == nil || changed.ExpiresAt == nil || m.Note != "x" || LastDay(*m.ExpiresAt) != "2027-03-31" {
			t.Errorf("changed %+v, now %+v", changed, m)
		}
		before := w.kinds()
		if _, changed, err = w.ops.Update(w.ctx, w.alice, "a", Settings{Group: new("东区"), Until: new("2027-03-31")}); err != nil || changed != (store.MachineUpdate{}) {
			t.Errorf("without a difference: %+v, %v", changed, err)
		}
		if w.kinds() != before {
			t.Error("an update without a difference was recorded")
		}
		m, _, err = w.ops.Update(w.ctx, w.alice, "a", Settings{Group: new(""), Until: new(""), Note: new("")})
		check(t, err)
		if m.Group != "" || m.ExpiresAt != nil || m.Note != "" {
			t.Errorf("after removing everything: %+v", m)
		}
		if _, changed, err = w.ops.Update(w.ctx, w.alice, "a", Settings{Until: new("")}); err != nil || changed != (store.MachineUpdate{}) {
			t.Errorf("removing an expiry that is not there: %+v, %v", changed, err)
		}
	})
}

func TestSettingsAreChecked(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		for _, c := range []struct {
			field string
			o     InviteOptions
		}{
			{FieldUser, InviteOptions{User: new("")}},
			{FieldUser, InviteOptions{User: new("root;reboot")}},
			{FieldUser, InviteOptions{User: new("-x")}},
			{FieldUser, InviteOptions{User: new("$(id)")}},
			{FieldUser, InviteOptions{User: new("a b")}},
			{FieldUser, InviteOptions{User: new("root\n")}},
			{FieldUser, InviteOptions{User: new("王工")}},
			{FieldUser, InviteOptions{User: new(strings.Repeat("a", 33))}},
			{FieldGroup, InviteOptions{Settings: Settings{Group: new("a b")}}},
			{FieldGroup, InviteOptions{Settings: Settings{Group: new("a\x1b")}}},
			{FieldGroup, InviteOptions{Settings: Settings{Group: new("-a")}}},
			{FieldGroup, InviteOptions{Settings: Settings{Group: new("\xff")}}},
			{FieldGroup, InviteOptions{Settings: Settings{Group: new(strings.Repeat("区", 32))}}},
			{FieldNote, InviteOptions{Settings: Settings{Note: new(strings.Repeat("字", 501))}}},
			{FieldNote, InviteOptions{Settings: Settings{Note: new("\xff")}}},
			{FieldUntil, InviteOptions{Settings: Settings{Until: new("tomorrow")}}},
			{FieldUntil, InviteOptions{Settings: Settings{Until: new("2027-02-30")}}},
			{FieldUntil, InviteOptions{Settings: Settings{Until: new("9999-12-31")}}},
			{FieldUntil, InviteOptions{Settings: Settings{Until: new("2026-12-21")}}},
		} {
			var bad *InputError
			if _, err := w.ops.Invite(w.ctx, w.alice, "a", c.o); !errors.As(err, &bad) || bad.Field != c.field {
				t.Errorf("%s of %+v: %v", c.field, c.o, err)
			}
		}
		if machines := must(w.ops.Machines(w.ctx, w.alice, true)); len(machines) != 0 {
			t.Errorf("invited anyway: %+v", machines)
		}
		for _, user := range []string{"root", "ubuntu", "_apt", "john.doe", "deploy-1", "Admin"} {
			w.invite("a", InviteOptions{User: &user})
		}
	})
}

func TestMachineStates(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		for i, name := range []string{"connecting", "never", "offline", "online", "unresponsive"} {
			w.active(name, byte(i+1))
		}
		offline := w.machine("offline")
		presence := must(w.store.StartPresence(w.ctx, offline.ID, "192.0.2.1", time.Now()))
		time.Sleep(time.Hour)
		check(t, w.store.EndPresence(w.ctx, presence, store.ReasonTimeout, time.Now()))
		time.Sleep(time.Hour)
		for _, state := range []hub.State{hub.StateConnecting, hub.StateOnline, hub.StateUnresponsive} {
			w.connect(w.machine(string(state)).ID, state)
		}

		machines := must(w.ops.Machines(w.ctx, w.alice, false))
		if len(machines) != 5 {
			t.Fatalf("%d machines", len(machines))
		}
		for _, m := range machines {
			want := struct {
				state State
				since time.Duration
				never bool
				ip    string
			}{State(m.Name), 2 * time.Hour, false, "192.0.2.99"}
			switch m.Name {
			case "never":
				want.state, want.since, want.never, want.ip = StateOffline, 0, true, "192.0.2.10"
			case "offline":
				want.since, want.ip = time.Hour, "192.0.2.10"
			}
			if m.State != want.state || !m.Since.Equal(noon.Add(want.since)) || m.NeverConnected != want.never || m.IP != want.ip {
				t.Errorf("%s: %s since %v, never connected: %v, from %s", m.Name, m.State, m.Since, m.NeverConnected, m.IP)
			}
		}

		// A long time offline is not the same as never connected.
		time.Sleep(3 * 366 * 24 * time.Hour)
		check(t, w.store.Cleanup(w.ctx, time.Now()))
		if m := w.machine("offline"); m.NeverConnected || !m.Since.Equal(noon.Add(time.Hour)) {
			t.Errorf("three years later: never connected: %v, since %v", m.NeverConnected, m.Since)
		}
	})
}

func TestCheck(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		m := w.active("a", 1)
		w.connect(m.ID, hub.StateUnresponsive)
		got, err := w.ops.Check(w.ctx, w.alice, "a")
		check(t, err)
		if got.State != StateUnresponsive || got.Check == nil || got.Check.OK || !got.Check.At.Equal(time.Now()) {
			t.Errorf("%+v", got)
		}
	})
}

func TestPeople(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		ctx := w.ctx
		w.active("old", 1)
		w.pending("waiting", 2)
		w.invite("invited", InviteOptions{})
		time.Sleep(time.Hour)
		added, err := w.ops.AddPerson(ctx, w.alice, "bob", []byte("# mine\n\n"+keyLine(101, "bob@work\x1b[2J 上班用")+"\r\n"), asAdmin)
		check(t, err)
		if !added.New || added.Person.Name != "bob" || added.Key.Comment != "bob@work[2J 上班用" || added.Key.Fingerprint != ssh.FingerprintSHA256(testKey(101)) {
			t.Errorf("added %+v", added)
		}
		if got := targetsOf(added.Access.Install); got != "root@old.hop root@waiting.hop" || !strings.Contains(added.Access.Install, "ssh hop keys bob)") {
			t.Errorf("machines without the key: %s in %s", got, added.Access.Install)
		}
		time.Sleep(time.Hour)
		w.active("new", 3)
		second, err := w.ops.AddPerson(ctx, w.alice, "bob", []byte(keyLine(102, "")), AccessEdit{})
		check(t, err)
		if second.New || len(second.Person.Keys) != 2 || second.Key.Fingerprint != ssh.FingerprintSHA256(testKey(102)) || targetsOf(second.Access.Install) != "root@new.hop root@old.hop root@waiting.hop" {
			t.Errorf("second key: %+v", second)
		}
		if got, want := must(w.ops.Keys(ctx, w.alice)), []string{keyLine(100, "hop:alice"), keyLine(101, "hop:bob"), keyLine(102, "hop:bob")}; !reflect.DeepEqual(got, want) {
			t.Errorf("keys: %q", got)
		}

		var used *store.KeyInUseError
		if _, err := w.ops.AddPerson(ctx, w.alice, "carol", []byte(keyLine(1, "")), asAdmin); !errors.As(err, &used) || used.Machine != "old" {
			t.Errorf("the key of a machine: %v", err)
		}
		if _, err := w.ops.AddPerson(ctx, w.alice, "carol", []byte(keyLine(101, "")), asAdmin); !errors.As(err, &used) || used.Person != "bob" {
			t.Errorf("the key of somebody else: %v", err)
		}

		_, err = w.ops.RemovePerson(ctx, w.alice, "alice")
		wantErr(t, err, ErrRemoveSelf)
		var missing *NotFoundError
		if _, err := w.ops.RemovePerson(ctx, w.alice, "carol"); !errors.As(err, &missing) || missing.Person != "carol" {
			t.Errorf("removing nobody: %v", err)
		}
		w.connect(w.machine("old").ID, hub.StateOnline, hub.Login{PersonID: added.Person.ID, Person: "bob"}, hub.Login{PersonID: w.alice, Person: "alice"})
		removed, err := w.ops.RemovePerson(ctx, w.alice, "bob")
		check(t, err)
		if len(removed.Access.Dropped) != 1 || targetsOf(removed.Access.Remove) != "root@new.hop root@old.hop root@waiting.hop" || !reflect.DeepEqual(w.live.dropped, []string{fmt.Sprintf("person %d", added.Person.ID)}) {
			t.Errorf("removed %+v, dropped %q", removed, w.live.dropped)
		}
		if people := must(w.ops.People(ctx, w.alice)); len(people) != 1 || people[0].Name != "alice" {
			t.Errorf("people: %+v", people)
		}
	})
}

// targetsOf is what a command for one's own computer logs in to.
func targetsOf(command string) string {
	_, rest, _ := strings.Cut(command, "for m in ")
	list, _, _ := strings.Cut(rest, ";")
	return list
}

// Mistakes finds what Invite would refuse, but all of it at once.
func TestMistakesOfAnInvitation(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		wrong := map[string]string{FieldName: "a b", FieldGroup: "a b", FieldUntil: "2026-12-21", FieldNote: strings.Repeat("x", 501), FieldUser: "a b"}
		invitation := func(use func(field string) bool) (string, InviteOptions) {
			value := func(field, right string) *string {
				if use(field) {
					return new(wrong[field])
				}
				return &right
			}
			return *value(FieldName, "vendor-a"), InviteOptions{User: value(FieldUser, "root"),
				Settings: Settings{Group: value(FieldGroup, "east"), Until: value(FieldUntil, "2026-12-22"), Note: value(FieldNote, "")}}
		}
		for field := range wrong {
			name, o := invitation(func(f string) bool { return f == field })
			_, err := w.ops.Invite(w.ctx, w.alice, name, o)
			var bad *InputError
			if all := o.Mistakes(name); !errors.As(err, &bad) || bad.Field != field || len(all) != 1 || all[field].Error() != err.Error() {
				t.Errorf("%s: %v, all: %v", field, err, all)
			}
		}
		if name, o := invitation(func(string) bool { return true }); len(o.Mistakes(name)) != len(wrong) {
			t.Errorf("everything is wrong: %v", o.Mistakes(name))
		}
		if name, o := invitation(func(string) bool { return false }); len(o.Mistakes(name)) != 0 {
			t.Errorf("nothing is wrong: %v", o.Mistakes(name))
		}
	})
}

func TestAddPersonChecksItsInput(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		for name, c := range map[string]struct {
			person, key string
			want        error
		}{
			"name with a line break": {"bob\nssh-ed25519", keyLine(1, ""), names.ErrPersonName},
			"nothing":                {"bob", "", ErrNoKey},
			"only comments":          {"bob", "# hello\n\n", ErrNoKey},
			"not a key":              {"bob", "hello", ErrNotAKey},
			"cut off":                {"bob", keyLine(1, "")[:40], ErrNotAKey},
			"two keys":               {"bob", keyLine(1, "") + "\n" + keyLine(2, ""), ErrSeveralKeys},
			"with options":           {"bob", `command="id" ` + keyLine(1, ""), ErrKeyOptions},
			"DSA":                    {"bob", dsaKey, ErrWeakKey},
			"short RSA":              {"bob", shortRSAKey, ErrWeakKey},
			"certificate":            {"bob", certificate(), store.ErrCertificate},
		} {
			_, err := w.ops.AddPerson(w.ctx, w.alice, c.person, []byte(c.key), asAdmin)
			var bad *InputError
			if !errors.Is(err, c.want) || !errors.As(err, &bad) {
				t.Errorf("%s: %v", name, err)
				continue
			}
			if all := PersonMistakes(c.person, []byte(c.key)); len(all) != 1 || !errors.Is(all[bad.Field], c.want) {
				t.Errorf("%s: all mistakes: %v", name, all)
			}
		}
		if all := PersonMistakes("a b", nil); len(all) != 2 {
			t.Errorf("two mistakes: %v", all)
		}
		if all := PersonMistakes("bob", []byte(keyLine(1, ""))); len(all) != 0 {
			t.Errorf("no mistake: %v", all)
		}
		if people := must(w.ops.People(w.ctx, w.alice)); len(people) != 1 {
			t.Errorf("people: %+v", people)
		}
	})
}

func TestPrivateKeysLeaveNoTrace(t *testing.T) {
	_, private, err := ed25519.GenerateKey(nil)
	check(t, err)
	block := must(ssh.MarshalPrivateKey(private, "alice"))
	body := string(encodePEM(block))
	secret := strings.Split(body, "\n")[2]
	inWorld(t, noon, func(w *world) {
		for name, text := range map[string]string{
			"OpenSSH":               body,
			"after the public key":  keyLine(1, "") + "\n" + body,
			"with Windows newlines": strings.ReplaceAll(body, "\n", "\r\n"),
			"on one line":           strings.ReplaceAll(body, "\n", " "),
			"PuTTY":                 "PuTTY-User-Key-File-3: ssh-ed25519\nPrivate-Lines: 1\n" + secret,
		} {
			_, err := w.ops.AddPerson(w.ctx, w.alice, "bob", []byte(text), asAdmin)
			wantErr(t, err, ErrPrivateKey)
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s: the error repeats the key", name)
			}
		}
		if got := w.kinds(); got != "person_added" {
			t.Errorf("events: %s", got)
		}
	})
}

func TestKnownHosts(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.active("b", 1)
		w.pending("waiting", 2)
		w.active("a", 3)
		w.active("gone", 4)
		_, err := w.ops.Revoke(w.ctx, w.alice, "gone")
		check(t, err)
		host := strings.TrimSpace(keyLine(200, ""))
		if got, want := must(w.ops.KnownHosts(w.ctx, w.alice)), []string{"a.hop " + host, "b.hop " + host}; !reflect.DeepEqual(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}
