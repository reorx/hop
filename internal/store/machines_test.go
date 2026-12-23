package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func invite(name string) Invitation {
	return Invitation{Name: name, LoginUser: "root", CodeHash: "hash-" + name, CodeExpiresAt: t0.Add(24 * time.Hour)}
}

func enrollment(t *testing.T, name string, key byte) Enrollment {
	t.Helper()
	return Enrollment{
		CodeHash: "hash-" + name,
		Key:      testKey(t, key),
		HostKeys: []ssh.PublicKey{testKey(t, 200), testKey(t, 201)},
		Hostname: "node-1", OS: "Debian 12", Arch: "x86_64", IP: "192.0.2.10",
	}
}

func pendingMachine(t *testing.T, s *Store, name string, key byte) Machine {
	t.Helper()
	made(s.Invite(t.Context(), invite(name), 0, t0))
	return must(s.Enroll(t.Context(), enrollment(t, name, key), t0.Add(time.Minute)))
}

func activeMachine(t *testing.T, s *Store, name string, key byte) Machine {
	t.Helper()
	m := pendingMachine(t, s, name, key)
	check(t, noChange(s.Confirm(t.Context(), m.ID, 0, t0.Add(2*time.Minute))))
	return must(s.MachineByID(t.Context(), m.ID))
}

// eventKinds lists what was recorded, in the order of recording.
func eventKinds(t *testing.T, s *Store) string {
	t.Helper()
	kinds := must(collect(t.Context(), s.db, func(rows *sql.Rows) (kind string, err error) {
		err = rows.Scan(&kind)
		return kind, err
	}, "SELECT kind FROM events ORDER BY id"))
	return strings.Join(kinds, " ")
}

func TestMachineLifeCycle(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice := made(s.AddPerson(ctx, "alice", testKey(t, 9), "", anAdmin, 0, t0))
	until := t0.AddDate(0, 6, 0)
	in := invite("vendor-a")
	in.Group, in.Note, in.LoginUser, in.ExpiresAt = "east", "机房 3 楼", "ubuntu", &until

	m := made(s.Invite(ctx, in, alice.ID, t0))
	codeExpires := t0.Add(24 * time.Hour)
	want := Machine{
		ID: m.ID, Name: "vendor-a", Group: "east", Note: "机房 3 楼", Status: StatusInvited, Mode: ModeDial, LoginUser: "ubuntu",
		InviteExpiresAt: &codeExpires, ExpiresAt: &until, CreatedAt: t0,
	}
	if !reflect.DeepEqual(m, want) {
		t.Fatalf("invited: %+v\nwant %+v", m, want)
	}

	m = must(s.Enroll(ctx, enrollment(t, "vendor-a", 1), t0.Add(time.Minute)))
	enrolledAt := t0.Add(time.Minute)
	want.Status, want.EnrolledAt = StatusPending, &enrolledAt
	want.PublicKey, want.Fingerprint = keyText(testKey(t, 1)), ssh.FingerprintSHA256(testKey(t, 1))
	want.HostKeys = []string{keyText(testKey(t, 200)), keyText(testKey(t, 201))}
	want.Hostname, want.OS, want.Arch, want.EnrolledIP = "node-1", "Debian 12", "x86_64", "192.0.2.10"
	if !reflect.DeepEqual(m, want) {
		t.Fatalf("enrolled: %+v\nwant %+v", m, want)
	}
	if key := must(m.Key()); string(key.Marshal()) != string(testKey(t, 1).Marshal()) {
		t.Fatal("Key returned another key")
	}

	confirmedAt := t0.Add(2 * time.Minute)
	check(t, noChange(s.Confirm(ctx, m.ID, alice.ID, confirmedAt)))
	want.Status, want.ConfirmedAt = StatusActive, &confirmedAt
	if got := must(s.MachineByFingerprint(ctx, want.Fingerprint)); !reflect.DeepEqual(got, want) {
		t.Fatalf("confirmed: %+v\nwant %+v", got, want)
	}

	revokedAt := t0.Add(time.Hour)
	check(t, noChange(s.Revoke(ctx, m.ID, alice.ID, revokedAt)))
	want.Status, want.RevokedAt, want.RevokeReason = StatusRevoked, &revokedAt, RevokeManual
	if got := must(s.MachineByID(ctx, m.ID)); !reflect.DeepEqual(got, want) {
		t.Fatalf("revoked: %+v\nwant %+v", got, want)
	}

	if got := eventKinds(t, s); got != "person_added invited enrolled confirmed revoked" {
		t.Fatalf("events: %s", got)
	}
}

func TestStatusChangesOnlyInOrder(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	invited := made(s.Invite(ctx, invite("a"), 0, t0))
	pending := pendingMachine(t, s, "b", 1)
	active := activeMachine(t, s, "c", 2)
	revoked := activeMachine(t, s, "d", 3)
	check(t, noChange(s.Revoke(ctx, revoked.ID, 0, t0)))
	before := eventKinds(t, s)

	wantErr(t, noChange(s.Confirm(ctx, invited.ID, 0, t0)), ErrWrongStatus)
	wantErr(t, noChange(s.Confirm(ctx, active.ID, 0, t0)), ErrWrongStatus)
	wantErr(t, noChange(s.Confirm(ctx, revoked.ID, 0, t0)), ErrWrongStatus)
	wantErr(t, noChange(s.Refuse(ctx, invited.ID, 0, t0)), ErrWrongStatus)
	wantErr(t, noChange(s.Refuse(ctx, active.ID, 0, t0)), ErrWrongStatus)
	wantErr(t, noChange(s.Revoke(ctx, revoked.ID, 0, t0)), ErrWrongStatus)
	wantErr(t, noChange(s.UpdateMachine(ctx, revoked.ID, MachineUpdate{Note: new("x")}, 0, t0)), ErrWrongStatus)
	wantErr(t, noChange(s.Confirm(ctx, 999, 0, t0)), ErrNotFound)
	wantErr(t, noChange(s.Revoke(ctx, 999, 0, t0)), ErrNotFound)
	if got := eventKinds(t, s); got != before {
		t.Fatalf("a refused change was recorded: %s", got)
	}

	check(t, noChange(s.Refuse(ctx, pending.ID, 0, t0)))
	if m := must(s.MachineByID(ctx, pending.ID)); m.Status != StatusRevoked || m.RevokeReason != RevokeRefused {
		t.Fatalf("refused machine: %s, %s", m.Status, m.RevokeReason)
	}
	check(t, noChange(s.Revoke(ctx, invited.ID, 0, t0)))
	if got := eventKinds(t, s); got != before+" refused revoked" {
		t.Fatalf("events: %s", got)
	}
}

func TestOnlyOneUnrevokedMachinePerName(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	first := pendingMachine(t, s, "vendor-a", 1)
	again := invite("vendor-a")
	again.CodeHash = "another"
	_, _, err := s.Invite(ctx, again, 0, t0)
	wantErr(t, err, ErrNameTaken)
	check(t, noChange(s.Confirm(ctx, first.ID, 0, t0)))
	_, _, err = s.Invite(ctx, again, 0, t0)
	wantErr(t, err, ErrNameTaken)

	// The schema refuses it too, whatever path a row takes into the table.
	_, err = s.db.Exec("INSERT INTO machines (name, status, login_user, created_at) VALUES ('vendor-a', 'invited', 'root', 'x')")
	if err == nil || !strings.Contains(err.Error(), "UNIQUE") {
		t.Fatalf("the schema allowed a second vendor-a: %v", err)
	}

	check(t, noChange(s.Revoke(ctx, first.ID, 0, t0)))
	second := made(s.Invite(ctx, again, 0, t0))
	if second.ID == first.ID {
		t.Fatal("the revoked row was reused")
	}
	if got := must(s.MachineByName(ctx, "vendor-a")); got.ID != second.ID {
		t.Fatalf("MachineByName found %d, not the current machine %d", got.ID, second.ID)
	}
	check(t, noChange(s.Revoke(ctx, second.ID, 0, t0)))
	if got := must(s.MachineByName(ctx, "vendor-a")); got.ID != second.ID {
		t.Fatalf("MachineByName found %d, not the latest revoked machine %d", got.ID, second.ID)
	}
	_, err = s.MachineByName(ctx, "vendor-x")
	wantErr(t, err, ErrNotFound)
}

func TestInvitingAgainReplacesTheCode(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	first := made(s.Invite(ctx, invite("vendor-a"), 0, t0))
	again := invite("vendor-a")
	again.CodeHash, again.CodeExpiresAt, again.Note = "new", t0.Add(30*time.Hour), "second try"
	second := made(s.Invite(ctx, again, 0, t0.Add(6*time.Hour)))
	if second.ID != first.ID || !second.CreatedAt.Equal(t0.Add(6*time.Hour)) || second.Note != "second try" {
		t.Fatalf("second invitation: %+v", second)
	}
	old := enrollment(t, "vendor-a", 1)
	_, err := s.Enroll(ctx, old, t0.Add(7*time.Hour))
	wantErr(t, err, ErrInvalidCode)
	old.CodeHash = "new"
	must(s.Enroll(ctx, old, t0.Add(7*time.Hour)))
}

func TestInviteCodeWorksOnce(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	made(s.Invite(ctx, invite("vendor-a"), 0, t0))

	wrong := enrollment(t, "vendor-x", 1)
	_, err := s.Enroll(ctx, wrong, t0)
	wantErr(t, err, ErrInvalidCode)
	_, err = s.Enroll(ctx, enrollment(t, "vendor-a", 1), t0.Add(24*time.Hour))
	wantErr(t, err, ErrInvalidCode)

	first := must(s.Enroll(ctx, enrollment(t, "vendor-a", 1), t0.Add(24*time.Hour-time.Second)))
	_, err = s.Enroll(ctx, enrollment(t, "vendor-a", 2), t0.Add(time.Hour))
	wantErr(t, err, ErrInvalidCode)

	// The same machine asking again, because it never got the first answer.
	for _, status := range []string{StatusPending, StatusActive} {
		again := must(s.Enroll(ctx, enrollment(t, "vendor-a", 1), t0.Add(48*time.Hour)))
		if again.ID != first.ID || again.Status != status || !again.EnrolledAt.Equal(*first.EnrolledAt) {
			t.Fatalf("retry while %s: %+v", status, again)
		}
		if status == StatusPending {
			check(t, noChange(s.Confirm(ctx, first.ID, 0, t0)))
		}
	}
	if got := eventKinds(t, s); got != "invited enrolled confirmed" {
		t.Fatalf("events: %s", got)
	}

	check(t, noChange(s.Revoke(ctx, first.ID, 0, t0)))
	_, err = s.Enroll(ctx, enrollment(t, "vendor-a", 1), t0)
	wantErr(t, err, ErrInvalidCode)
}

// ownUser is what a machine reports if user has installed hop in the home directory.
func ownUser(e Enrollment, user, startup, insteadOf string) Enrollment {
	e.User, e.Startup, e.InsteadOf = user, startup, insteadOf
	return e
}

// Who logs in is up to the invitation, unless that says root, which nobody may have
// chosen, and the person at the machine agrees to be the one instead.
func TestEnrollAsAnotherUser(t *testing.T) {
	const other = "other user"
	for _, c := range []struct {
		invited                  string
		user, startup, insteadOf string // reported
		want                     string // the login user, or other
		recorded                 map[string]any
	}{
		{"root", "", "", "", "root", nil},
		{"deploy", "", "", "", "deploy", nil},
		{"deploy", "deploy", StartupService, "", "deploy", map[string]any{"user": "deploy", "startup": "service"}},
		{"root", "root", StartupCron, "", "root", map[string]any{"user": "root", "startup": "cron"}},
		{"root", "deploy", StartupManual, "root", "deploy", map[string]any{"user": "deploy", "startup": "manual", "instead_of": "root"}},
		{"deploy", "deploy", StartupService, "root", "deploy", map[string]any{"user": "deploy", "startup": "service"}},
		{"root", "root", StartupService, "root", "root", map[string]any{"user": "root", "startup": "service"}},
		{"root", "deploy", StartupService, "", other, nil},
		{"ubuntu", "deploy", StartupService, "", other, nil},
		{"ubuntu", "deploy", StartupService, "root", other, nil},
		{"deploy", "root", StartupService, "", other, nil},
		{"deploy", "root", StartupService, "root", other, nil},
	} {
		s, ctx := newStore(t), t.Context()
		in := invite("vendor-a")
		in.LoginUser = c.invited
		invited := made(s.Invite(ctx, in, 0, t0))
		m, err := s.Enroll(ctx, ownUser(enrollment(t, "vendor-a", 1), c.user, c.startup, c.insteadOf), t0)
		if c.want == other {
			var wrong *OtherUserError
			if !errors.As(err, &wrong) || *wrong != (OtherUserError{Name: "vendor-a", User: c.invited}) {
				t.Errorf("%+v: %v", c, err)
			}
			if now := must(s.MachineByID(ctx, invited.ID)); !reflect.DeepEqual(now, invited) || eventKinds(t, s) != "invited" {
				t.Errorf("%+v changed %+v into %+v, events %s", c, invited, now, eventKinds(t, s))
			}
			// The code still works, for the right user.
			m = must(s.Enroll(ctx, ownUser(enrollment(t, "vendor-a", 1), c.invited, c.startup, ""), t0))
			if m.Status != StatusPending || m.LoginUser != c.invited || m.Startup != c.startup {
				t.Errorf("%+v, then as %s: %+v", c, c.invited, m)
			}
			continue
		}
		if err != nil || m.Status != StatusPending || m.LoginUser != c.want || m.Startup != c.startup {
			t.Errorf("%+v: %v, %+v", c, err, m)
		}
		want := map[string]any{"ip": "192.0.2.10", "hostname": "node-1", "os": "Debian 12", "arch": "x86_64"}
		maps.Copy(want, c.recorded)
		if got := must(s.Events(ctx, EventFilter{Kinds: []string{EventEnrolled}})); len(got) != 1 || !reflect.DeepEqual(got[0].Detail, want) {
			t.Errorf("%+v: recorded %+v, want %v", c, got, want)
		}
		// The answer was lost. Nothing is compared or changed the second time.
		again := must(s.Enroll(ctx, ownUser(enrollment(t, "vendor-a", 1), "somebody", StartupManual, ""), t0.Add(time.Hour)))
		if !reflect.DeepEqual(again, m) || eventKinds(t, s) != "invited enrolled" {
			t.Errorf("%+v, once more: %+v, events %s", c, again, eventKinds(t, s))
		}
	}
}

// Two machines use the same code in the same moment, through connections of their
// own, like two processes.
func TestOneCodeForTwoMachinesAtOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hop.db")
	a := must(Create(path))
	defer a.Close()
	b := must(Open(path))
	defer b.Close()
	for round := range 20 {
		name := fmt.Sprintf("vendor-%d", round)
		made(a.Invite(t.Context(), invite(name), 0, t0))
		errs := make(chan error)
		for i, s := range []*Store{a, b} {
			e := ownUser(enrollment(t, name, byte(2*round+i)), "deploy", StartupService, "root")
			go func() { _, err := s.Enroll(context.Background(), e, t0); errs <- err }()
		}
		one, two := <-errs, <-errs
		if one != nil {
			one, two = two, one
		}
		if one != nil || !errors.Is(two, ErrInvalidCode) {
			t.Fatalf("round %d: %v and %v", round, one, two)
		}
	}
	if got := len(must(a.Events(t.Context(), EventFilter{Kinds: []string{EventEnrolled}}))); got != 20 {
		t.Errorf("%d machines enrolled, want 20", got)
	}
}

func TestSetStartup(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	made(s.Invite(ctx, invite("own"), 0, t0))
	own := must(s.Enroll(ctx, ownUser(enrollment(t, "own", 1), "deploy", StartupManual, "root"), t0))
	system := pendingMachine(t, s, "system", 2)
	before := eventKinds(t, s)
	for _, startup := range []string{StartupCron, StartupCron, StartupService} {
		check(t, s.SetStartup(ctx, own.ID, startup))
		check(t, s.SetStartup(ctx, system.ID, startup))
		own.Startup = startup
		if got := must(s.MachineByID(ctx, own.ID)); !reflect.DeepEqual(got, own) {
			t.Errorf("got %+v, want %+v", got, own)
		}
		// Root has set up a system service there, whatever it says later.
		if got := must(s.MachineByID(ctx, system.ID)); !reflect.DeepEqual(got, system) {
			t.Errorf("got %+v, want %+v", got, system)
		}
	}
	if err := s.SetStartup(ctx, own.ID, "magic"); err == nil {
		t.Error("the schema allowed a way to start that there is not")
	}
	if got := eventKinds(t, s); got != before {
		t.Errorf("events: %s", got)
	}
}

func TestEnrollAfterTheMachineExpired(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	in := invite("vendor-a")
	in.ExpiresAt = new(t0.Add(time.Hour))
	made(s.Invite(ctx, in, 0, t0))
	_, err := s.Enroll(ctx, enrollment(t, "vendor-a", 1), t0.Add(time.Hour))
	wantErr(t, err, ErrInvalidCode)
}

func TestRevokedKeyNeverComesBack(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	for i, end := range []func(id int64) error{
		func(id int64) error { return noChange(s.Revoke(ctx, id, 0, t0)) },
		func(id int64) error { return noChange(s.Refuse(ctx, id, 0, t0)) },
	} {
		key := byte(i + 1)
		m := pendingMachine(t, s, "old", key)
		check(t, end(m.ID))
		made(s.Invite(ctx, invite("new"), 0, t0))
		_, err := s.Enroll(ctx, enrollment(t, "new", key), t0)
		var used *KeyInUseError
		if !errors.As(err, &used) || used.Machine != "old" || used.Person != "" {
			t.Fatalf("enrolling a revoked key: %v", err)
		}
		if m := must(s.MachineByName(ctx, "new")); m.Status != StatusInvited {
			t.Fatalf("the invitation was used up: %s", m.Status)
		}
		check(t, noChange(s.Revoke(ctx, must(s.MachineByName(ctx, "new")).ID, 0, t0)))
		// The next round uses the same names, so free the codes.
		_, err = s.db.Exec("UPDATE machines SET invite_hash = NULL")
		check(t, err)
	}
}

func TestEnrollRefusesTheKeyOfAnotherMachine(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	activeMachine(t, s, "vendor-a", 1)
	made(s.Invite(ctx, invite("vendor-b"), 0, t0))
	_, err := s.Enroll(ctx, enrollment(t, "vendor-b", 1), t0)
	var used *KeyInUseError
	if !errors.As(err, &used) || used.Machine != "vendor-a" {
		t.Fatalf("got %v", err)
	}
}

// A certificate has its own fingerprint, so accepting one would let a revoked
// key back in under another identity.
func TestCertificatesAreRefused(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	signer := must(ssh.NewSignerFromKey(must(generateKey())))
	cert := &ssh.Certificate{Key: testKey(t, 1), CertType: ssh.UserCert, ValidPrincipals: []string{"machine"}, ValidBefore: ssh.CertTimeInfinity}
	check(t, cert.SignCert(rand.Reader, signer))

	made(s.Invite(ctx, invite("vendor-a"), 0, t0))
	e := enrollment(t, "vendor-a", 1)
	e.Key = cert
	_, err := s.Enroll(ctx, e, t0)
	wantErr(t, err, ErrCertificate)
	_, _, err = s.AddPerson(ctx, "alice", cert, "", anAdmin, 0, t0)
	wantErr(t, err, ErrCertificate)
}

func TestUpdateMachine(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	m := activeMachine(t, s, "vendor-a", 1)
	until := t0.AddDate(1, 0, 0)

	check(t, noChange(s.UpdateMachine(ctx, m.ID, MachineUpdate{Group: new("west"), ExpiresAt: &until}, 0, t0.Add(time.Hour))))
	m.Group, m.ExpiresAt = "west", &until
	if got := must(s.MachineByID(ctx, m.ID)); !reflect.DeepEqual(got, m) {
		t.Fatalf("got %+v, want %+v", got, m)
	}
	check(t, noChange(s.UpdateMachine(ctx, m.ID, MachineUpdate{Note: new("moved"), ExpiresAt: &time.Time{}}, 0, t0.Add(2*time.Hour))))
	m.Note, m.ExpiresAt = "moved", nil
	if got := must(s.MachineByID(ctx, m.ID)); !reflect.DeepEqual(got, m) {
		t.Fatalf("got %+v, want %+v", got, m)
	}

	events := must(s.Events(ctx, EventFilter{Limit: 2}))
	if got, want := events[1].Detail, (map[string]any{"group": "west", "expires_at": "2027-03-01T08:30:00Z"}); !reflect.DeepEqual(got, want) {
		t.Errorf("first update recorded %v, want %v", got, want)
	}
	if got, want := events[0].Detail, (map[string]any{"note": "moved", "expires_at": nil}); !reflect.DeepEqual(got, want) {
		t.Errorf("second update recorded %v, want %v", got, want)
	}
}

// The settings of one kind of machine do not get in the way of the other's.
func TestUpdateAddressAndAlerts(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	m := activeMachine(t, s, "web-1", 1)
	if m.Mode != ModeDial || m.Address != "" || m.AlertAfter != nil {
		t.Fatalf("a new machine: %+v", m)
	}
	for i, c := range []struct {
		update MachineUpdate
		detail map[string]any
		change func()
	}{
		{MachineUpdate{Address: new("web-1.example.com:22")}, map[string]any{"address": "web-1.example.com:22"}, func() { m.Address = "web-1.example.com:22" }},
		{MachineUpdate{AlertAfter: new(12 * time.Hour)}, map[string]any{"alert_after": 43200.0}, func() { m.AlertAfter = new(12 * time.Hour) }},
		{MachineUpdate{AlertAfter: new(time.Duration(0)), Note: new("quiet")}, map[string]any{"alert_after": 0.0, "note": "quiet"}, func() { m.AlertAfter, m.Note = new(time.Duration(0)), "quiet" }},
		{MachineUpdate{AlertAfter: new(-time.Second)}, map[string]any{"alert_after": nil}, func() { m.AlertAfter = nil }},
	} {
		check(t, noChange(s.UpdateMachine(ctx, m.ID, c.update, 0, t0.Add(time.Duration(i+1)*time.Hour))))
		c.change()
		if got := must(s.MachineByID(ctx, m.ID)); !reflect.DeepEqual(got, m) {
			t.Errorf("got %+v, want %+v", got, m)
		}
		if e := must(s.Events(ctx, EventFilter{Limit: 1}))[0]; e.Kind != EventUpdated || !reflect.DeepEqual(e.Detail, c.detail) {
			t.Errorf("recorded %+v, want %v", e, c.detail)
		}
	}
}

func TestExpireDue(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	if next := must(s.NextExpiry(ctx)); next != nil {
		t.Fatalf("next expiry of nothing: %v", next)
	}
	expiring := func(name string, after time.Duration) Machine {
		in := invite(name)
		in.ExpiresAt = new(t0.Add(after))
		return made(s.Invite(ctx, in, 0, t0))
	}
	soon := expiring("soon", time.Hour)
	late := expiring("late", 2*time.Hour)
	gone := expiring("gone", time.Minute)
	check(t, noChange(s.Revoke(ctx, gone.ID, 0, t0)))
	forever := activeMachine(t, s, "forever", 1)

	if next := must(s.NextExpiry(ctx)); !next.Equal(t0.Add(time.Hour)) {
		t.Fatalf("next expiry: %v", next)
	}
	if got := must(s.ExpireDue(ctx, t0.Add(time.Hour-time.Millisecond))); len(got) != 0 {
		t.Fatalf("expired early: %+v", got)
	}
	got := must(s.ExpireDue(ctx, t0.Add(time.Hour)))
	if len(got) != 1 || got[0].ID != soon.ID || got[0].Status != StatusRevoked || got[0].RevokeReason != RevokeExpired {
		t.Fatalf("expired: %+v", got)
	}
	if got := must(s.ExpireDue(ctx, t0.Add(time.Hour))); len(got) != 0 {
		t.Fatalf("expired twice: %+v", got)
	}
	if next := must(s.NextExpiry(ctx)); !next.Equal(t0.Add(2 * time.Hour)) {
		t.Fatalf("next expiry: %v", next)
	}
	for id, want := range map[int64]string{late.ID: StatusInvited, forever.ID: StatusActive} {
		if m := must(s.MachineByID(ctx, id)); m.Status != want {
			t.Errorf("%s is %s", m.Name, m.Status)
		}
	}
	if got := eventKinds(t, s); !strings.HasSuffix(got, " expired") {
		t.Fatalf("events: %s", got)
	}
}

func TestCanConnect(t *testing.T) {
	until := t0.Add(time.Hour)
	for _, c := range []struct {
		status  string
		expires *time.Time
		at      time.Time
		want    bool
	}{
		{StatusActive, nil, t0, true},
		{StatusActive, &until, t0, true},
		{StatusActive, &until, until, false},
		{StatusActive, &until, until.Add(time.Hour), false},
		{StatusInvited, nil, t0, false},
		{StatusPending, nil, t0, false},
		{StatusRevoked, nil, t0, false},
	} {
		if got := (Machine{Status: c.status, ExpiresAt: c.expires}).CanConnect(c.at); got != c.want {
			t.Errorf("%s, expires %v, at %v: %v", c.status, c.expires, c.at, got)
		}
	}
}

func TestListMachines(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	for i, name := range []string{"vendor-b", "ctrl-0", "vendor-a"} {
		activeMachine(t, s, name, byte(i+1))
	}
	check(t, noChange(s.Revoke(ctx, must(s.MachineByName(ctx, "ctrl-0")).ID, 0, t0)))
	names := func(all bool) string {
		var out []string
		for _, m := range must(s.ListMachines(ctx, all)) {
			out = append(out, m.Name)
		}
		return strings.Join(out, " ")
	}
	if got := names(false); got != "vendor-a vendor-b" {
		t.Errorf("without revoked: %s", got)
	}
	if got := names(true); got != "ctrl-0 vendor-a vendor-b" {
		t.Errorf("with revoked: %s", got)
	}
}
