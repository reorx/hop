package store

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"reflect"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func generateKey() (crypto.Signer, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	return key, err
}

func TestAddPersonAndKeys(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice := must(s.AddPerson(ctx, "alice", testKey(t, 1), "laptop", 0, t0))
	want := Person{ID: alice.ID, Name: "alice", CreatedAt: t0, Keys: []PersonKey{{
		PublicKey: keyText(testKey(t, 1)), Fingerprint: ssh.FingerprintSHA256(testKey(t, 1)), Comment: "laptop", CreatedAt: t0,
	}}}
	if !reflect.DeepEqual(alice, want) {
		t.Fatalf("got %+v, want %+v", alice, want)
	}

	later := t0.Add(time.Hour)
	alice = must(s.AddPerson(ctx, "alice", testKey(t, 2), "", alice.ID, later))
	want.Keys = append(want.Keys, PersonKey{
		PublicKey: keyText(testKey(t, 2)), Fingerprint: ssh.FingerprintSHA256(testKey(t, 2)), CreatedAt: later,
	})
	if !reflect.DeepEqual(alice, want) {
		t.Fatalf("got %+v, want %+v", alice, want)
	}
	bob := must(s.AddPerson(ctx, "bob", testKey(t, 3), "", alice.ID, later))

	if got := must(s.ListPeople(ctx)); !reflect.DeepEqual(got, []Person{alice, bob}) {
		t.Fatalf("ListPeople: %+v", got)
	}
	if got := must(s.PersonByName(ctx, "alice")); !reflect.DeepEqual(got, alice) {
		t.Fatalf("PersonByName: %+v", got)
	}
	for _, k := range alice.Keys {
		if got := must(s.PersonByFingerprint(ctx, k.Fingerprint)); !reflect.DeepEqual(got, alice) {
			t.Fatalf("PersonByFingerprint: %+v", got)
		}
	}
	_, err := s.PersonByName(ctx, "carol")
	wantErr(t, err, ErrNotFound)
	_, err = s.PersonByFingerprint(ctx, "SHA256:unknown")
	wantErr(t, err, ErrNotFound)

	events := must(s.Events(ctx, EventFilter{}))
	if got := eventKinds(t, s); got != "person_added person_key_added person_added" {
		t.Fatalf("events: %s", got)
	}
	if got, want := events[0].Detail, (map[string]any{"name": "bob", "fingerprint": bob.Keys[0].Fingerprint}); !reflect.DeepEqual(got, want) {
		t.Errorf("recorded %v, want %v", got, want)
	}
	if events[0].Person != "alice" || events[2].Person != "" {
		t.Errorf("recorded as done by %q and %q", events[0].Person, events[2].Person)
	}
}

func TestAKeyBelongsToOnePerson(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	must(s.AddPerson(ctx, "alice", testKey(t, 1), "", 0, t0))
	for _, name := range []string{"alice", "bob"} {
		_, err := s.AddPerson(ctx, name, testKey(t, 1), "", 0, t0)
		var used *KeyInUseError
		if !errors.As(err, &used) || used.Person != "alice" || used.Machine != "" {
			t.Fatalf("adding the key to %s: %v", name, err)
		}
	}
	if got := must(s.ListPeople(ctx)); len(got) != 1 || len(got[0].Keys) != 1 {
		t.Fatalf("people: %+v", got)
	}
}

func TestAKeyIsNeverBothMachineAndPerson(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	var used *KeyInUseError

	must(s.AddPerson(ctx, "alice", testKey(t, 1), "", 0, t0))
	must(s.Invite(ctx, invite("vendor-a"), 0, t0))
	_, err := s.Enroll(ctx, enrollment(t, "vendor-a", 1), t0)
	if !errors.As(err, &used) || used.Person != "alice" {
		t.Fatalf("enrolling a person's key: %v", err)
	}
	if m := must(s.MachineByName(ctx, "vendor-a")); m.Status != StatusInvited || m.Fingerprint != "" {
		t.Fatalf("the refused machine: %+v", m)
	}

	for i, name := range []string{"pending", "active", "revoked"} {
		key := byte(10 + i)
		m := pendingMachine(t, s, name, key)
		if name != "pending" {
			check(t, s.Confirm(ctx, m.ID, 0, t0))
		}
		if name == "revoked" {
			check(t, s.Revoke(ctx, m.ID, 0, t0))
		}
		_, err := s.AddPerson(ctx, "mallory", testKey(t, key), "", 0, t0)
		if !errors.As(err, &used) || used.Machine != name {
			t.Fatalf("adding the key of a machine that is %s: %v", name, err)
		}
	}
	_, err = s.PersonByName(ctx, "mallory")
	wantErr(t, err, ErrNotFound)
}

func TestRemovedPersonCanComeBack(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice := must(s.AddPerson(ctx, "alice", testKey(t, 1), "", 0, t0))
	alice = must(s.AddPerson(ctx, "alice", testKey(t, 2), "", 0, t0))
	bob := must(s.AddPerson(ctx, "bob", testKey(t, 3), "", 0, t0))

	check(t, s.RemovePerson(ctx, alice.ID, bob.ID, t0.Add(time.Hour)))
	for _, k := range alice.Keys {
		_, err := s.PersonByFingerprint(ctx, k.Fingerprint)
		wantErr(t, err, ErrNotFound)
	}
	_, err := s.PersonByName(ctx, "alice")
	wantErr(t, err, ErrNotFound)
	if got := must(s.ListPeople(ctx)); len(got) != 1 || got[0].Name != "bob" {
		t.Fatalf("people: %+v", got)
	}
	wantErr(t, s.RemovePerson(ctx, alice.ID, bob.ID, t0), ErrNotFound)
	// What she did stays on record under her name.
	if e := must(s.Events(ctx, EventFilter{Limit: 1}))[0]; e.Kind != EventPersonRemoved || e.Person != "bob" || e.Detail["name"] != "alice" {
		t.Fatalf("recorded %+v", e)
	}

	back := must(s.AddPerson(ctx, "alice", testKey(t, 1), "", bob.ID, t0.Add(2*time.Hour)))
	if back.ID != alice.ID || len(back.Keys) != 1 || !back.CreatedAt.Equal(t0.Add(2*time.Hour)) {
		t.Fatalf("came back as %+v", back)
	}
	if got := eventKinds(t, s); got != "person_added person_key_added person_added person_removed person_added" {
		t.Fatalf("events: %s", got)
	}
}

func TestTouchKey(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice := must(s.AddPerson(ctx, "alice", testKey(t, 1), "", 0, t0))
	alice = must(s.AddPerson(ctx, "alice", testKey(t, 2), "", 0, t0))
	used := t0.Add(time.Hour)
	check(t, s.TouchKey(ctx, alice.Keys[1].Fingerprint, used))
	alice.Keys[1].LastUsedAt = &used
	if got := must(s.PersonByName(ctx, "alice")); !reflect.DeepEqual(got, alice) {
		t.Fatalf("got %+v, want %+v", got, alice)
	}
	check(t, s.TouchKey(ctx, "SHA256:just-removed", used))
}
