package ops

import (
	"bytes"
	"context"
	"crypto/rsa"
	"errors"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/store"
)

// People sorts by name.
func (o *Ops) People(ctx context.Context, by int64) ([]store.Person, error) {
	if err := o.store.RequireAdmin(ctx, by); err != nil {
		return nil, err
	}
	return o.store.ListPeople(ctx)
}

// KeysInUse has the fingerprints of the keys with which people are connected now.
func (o *Ops) KeysInUse() map[string]bool { return o.live.KeysInUse() }

// AddedPerson is the result of AddPerson.
type AddedPerson struct {
	Person store.Person
	Key    store.PersonKey
	New    bool // false if the person was there and got another key
	// Access is about all the machines that the person may log in to. Those that
	// have enrolled already got the keys of that time and need this one, too.
	Access AccessChange
}

// AddPerson adds a person who may log in to what e says, or one more key to the
// person of that name; then e has to be empty. text is the content of a .pub file.
func (o *Ops) AddPerson(ctx context.Context, by int64, name string, text []byte, e AccessEdit) (AddedPerson, error) {
	if err := o.store.RequireAdmin(ctx, by); err != nil {
		return AddedPerson{}, err
	}
	if err := names.CheckPerson(name); err != nil {
		return AddedPerson{}, &InputError{FieldName, err}
	}
	key, comment, err := parsePublicKey(text)
	if err != nil {
		return AddedPerson{}, &InputError{FieldKey, err}
	}
	if _, err := o.store.PersonByName(ctx, name); err == nil && (e.Role != "" || e.adds() || e.drops()) {
		return AddedPerson{}, &PersonExistsError{name}
	}
	_, edit, err := o.readEdit(ctx, by, "", e)
	if err != nil {
		return AddedPerson{}, err
	}
	p, changed, err := o.store.AddPerson(ctx, name, key, comment, edit.AccessEdit, by, time.Now())
	if errors.Is(err, store.ErrPersonExists) { // since a moment ago
		return AddedPerson{}, &PersonExistsError{name}
	}
	if err != nil {
		return AddedPerson{}, inWords(err)
	}
	added := AddedPerson{Person: p, New: len(p.Keys) == 1, Access: o.accessChange(changed)}
	fingerprint := ssh.FingerprintSHA256(key)
	for _, k := range p.Keys {
		if k.Fingerprint == fingerprint {
			added.Key = k
		}
	}
	return added, o.keyCommands(ctx, &added.Access, name, machineIDs(changed.After), nil, nil)
}

// PersonMistakes finds all that is wrong with the input for AddPerson, by field.
// AddPerson itself stops at the first.
func PersonMistakes(name string, text []byte) map[string]error {
	out := map[string]error{}
	if err := names.CheckPerson(name); err != nil {
		out[FieldName] = err
	}
	if _, _, err := parsePublicKey(text); err != nil {
		out[FieldKey] = err
	}
	return out
}

// RemovedPerson is the result of RemovePerson. Access.Remove is also about machines
// that the person could log in to in the past: nobody may have run it then.
type RemovedPerson struct {
	Name   string
	Access AccessChange
}

// RemovePerson ends everything the person is doing and refuses their keys. Nobody
// can remove themselves, so there is always an administrator left.
func (o *Ops) RemovePerson(ctx context.Context, by int64, name string) (RemovedPerson, error) {
	if err := o.store.RequireAdmin(ctx, by); err != nil {
		return RemovedPerson{}, err
	}
	p, err := o.person(ctx, name)
	if err != nil {
		return RemovedPerson{}, err
	}
	if p.ID == by {
		return RemovedPerson{}, ErrRemoveSelf
	}
	used, err := o.store.MachinesUsedBy(ctx, p.ID)
	if err != nil {
		return RemovedPerson{}, err
	}
	changed, err := o.store.RemovePerson(ctx, p.ID, by, time.Now())
	if errors.Is(err, store.ErrNotFound) { // since a moment ago
		return RemovedPerson{}, &NotFoundError{Person: name}
	}
	if err != nil {
		return RemovedPerson{}, err
	}
	removed := RemovedPerson{Name: p.Name, Access: o.accessChange(changed)}
	o.wouldDrop(&removed.Access, changed)
	o.webLinks.dropPerson(p.ID)
	o.live.DropPerson(p.ID)
	from := machineIDs(changed.Before)
	for _, m := range used {
		from = append(from, m.ID)
	}
	return removed, o.keyCommands(ctx, &removed.Access, "", nil, []string{p.Name}, from)
}

// Keys are the public keys of everybody, as lines for authorized_keys: type, key
// and the comment hop:name.
func (o *Ops) Keys(ctx context.Context, by int64) ([]string, error) {
	people, err := o.People(ctx, by)
	return keyLines(people), err
}

// KeysOf are those of one person.
func (o *Ops) KeysOf(ctx context.Context, by int64, person string) ([]string, error) {
	if err := o.store.RequireAdmin(ctx, by); err != nil {
		return nil, err
	}
	p, err := o.person(ctx, person)
	return keyLines([]store.Person{p}), err
}

// KeysFor are those of the people who may log in to a machine.
func (o *Ops) KeysFor(ctx context.Context, by int64, machine string) ([]string, error) {
	if err := o.store.RequireAdmin(ctx, by); err != nil {
		return nil, err
	}
	m, err := o.find(ctx, machine, ActionKeys, notRevoked...)
	if err != nil {
		return nil, err
	}
	return o.keysFor(ctx, m.ID)
}

func (o *Ops) keysFor(ctx context.Context, machineID int64) ([]string, error) {
	rows, err := o.store.AccessTo(ctx, machineID)
	if err != nil {
		return nil, err
	}
	people, err := o.store.ListPeople(ctx)
	return keyLines(slices.DeleteFunc(people, func(p store.Person) bool {
		return !slices.ContainsFunc(rows, func(a store.Access) bool { return a.PersonID == p.ID })
	})), err
}

func keyLines(people []store.Person) (lines []string) {
	for _, p := range people {
		for _, k := range p.Keys {
			lines = append(lines, k.PublicKey+" "+keyComment+p.Name)
		}
	}
	return lines
}

// keyComment begins the comment of the keys that hop had installed.
const keyComment = "hop:"

const (
	minRSABits    = 2048
	maxKeyComment = 100
)

// parsePublicKey reads the one line of a .pub file, which may stand among
// comments and blank lines.
func parsePublicKey(text []byte) (key ssh.PublicKey, comment string, err error) {
	if HasPrivateKey(text) {
		return nil, "", ErrPrivateKey
	}
	var lines [][]byte
	for line := range bytes.Lines(text) {
		if line = bytes.TrimSpace(line); len(line) > 0 && line[0] != '#' {
			lines = append(lines, line)
		}
	}
	switch len(lines) {
	case 0:
		return nil, "", ErrNoKey
	case 1:
	default:
		return nil, "", ErrSeveralKeys
	}
	key, comment, options, _, err := ssh.ParseAuthorizedKey(lines[0])
	switch {
	case isDSA(lines[0]):
		return nil, "", ErrWeakKey
	case err != nil:
		return nil, "", ErrNotAKey // the cause may repeat the input
	case len(options) > 0:
		return nil, "", ErrKeyOptions
	case tooWeak(key):
		return nil, "", ErrWeakKey
	}
	if _, ok := key.(*ssh.Certificate); ok {
		return nil, "", certificateError{}
	}
	return key, Shorten(strings.TrimSpace(OneLine(comment)), maxKeyComment), nil
}

// HasPrivateKey recognizes private keys in the formats of OpenSSH, OpenSSL and
// PuTTY.
func HasPrivateKey(text []byte) bool {
	return bytes.Contains(text, []byte("PRIVATE KEY-----")) || bytes.Contains(text, []byte("PuTTY-User-Key-File"))
}

// isDSA recognizes a type of key that the ssh package no longer reads.
func isDSA(line []byte) bool { return bytes.HasPrefix(line, []byte("ssh-dss ")) }

func tooWeak(key ssh.PublicKey) bool {
	c, ok := key.(ssh.CryptoPublicKey)
	if !ok {
		return false
	}
	r, ok := c.CryptoPublicKey().(*rsa.PublicKey)
	return ok && r.N.BitLen() < minRSABits
}
