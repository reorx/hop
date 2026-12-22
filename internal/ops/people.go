package ops

import (
	"bytes"
	"context"
	"crypto/rsa"
	"errors"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/store"
)

// People sorts by name.
func (o *Ops) People(ctx context.Context) ([]store.Person, error) {
	return o.store.ListPeople(ctx)
}

// KeysInUse has the fingerprints of the keys with which people are connected now.
func (o *Ops) KeysInUse() map[string]bool { return o.live.KeysInUse() }

// AddedPerson is the result of AddPerson.
type AddedPerson struct {
	Person store.Person
	Key    store.PersonKey
	New    bool // false if the person was there and got another key
	// Without are the machines that have enrolled already. They got the keys of
	// that time, and hop cannot install another one by itself.
	Without []Machine
}

// AddPerson adds a person, or one more key to the person of that name. text is
// the content of a .pub file.
func (o *Ops) AddPerson(ctx context.Context, by int64, name string, text []byte) (AddedPerson, error) {
	if err := names.CheckPerson(name); err != nil {
		return AddedPerson{}, &InputError{FieldName, err}
	}
	key, comment, err := parsePublicKey(text)
	if err != nil {
		return AddedPerson{}, &InputError{FieldKey, err}
	}
	p, err := o.store.AddPerson(ctx, name, key, comment, by, time.Now())
	if err != nil {
		return AddedPerson{}, inWords(err)
	}
	added := AddedPerson{Person: p, New: len(p.Keys) == 1}
	fingerprint := ssh.FingerprintSHA256(key)
	for _, k := range p.Keys {
		if k.Fingerprint == fingerprint {
			added.Key = k
		}
	}
	added.Without, err = o.Enrolled(ctx)
	return added, err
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

// RemovedPerson is the result of RemovePerson.
type RemovedPerson struct {
	Name   string
	Logins int // how many were going on
	// Machines are those that may still have the person's keys installed.
	Machines []Machine
}

// RemovePerson ends everything the person is doing and refuses their keys. Nobody
// can remove themselves, so there is always somebody left.
func (o *Ops) RemovePerson(ctx context.Context, by int64, name string) (RemovedPerson, error) {
	p, err := o.store.PersonByName(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return RemovedPerson{}, &NotFoundError{Person: name}
	}
	if err != nil {
		return RemovedPerson{}, err
	}
	if p.ID == by {
		return RemovedPerson{}, ErrRemoveSelf
	}
	removed := RemovedPerson{Name: p.Name}
	removed.Machines, err = o.Enrolled(ctx)
	if err != nil {
		return RemovedPerson{}, err
	}
	for _, m := range removed.Machines {
		for _, l := range m.Logins {
			if l.PersonID == p.ID {
				removed.Logins++
			}
		}
	}
	if err := o.store.RemovePerson(ctx, p.ID, by, time.Now()); err != nil {
		return RemovedPerson{}, err
	}
	o.webLinks.dropPerson(p.ID)
	o.live.DropPerson(p.ID)
	return removed, nil
}

// Enrolled are the machines that are not revoked and got login keys when
// they enrolled.
func (o *Ops) Enrolled(ctx context.Context) ([]Machine, error) {
	all, err := o.store.ListMachines(ctx, false)
	if err != nil {
		return nil, err
	}
	var rows []store.Machine
	for _, m := range all {
		if m.EnrolledAt != nil {
			rows = append(rows, m)
		}
	}
	return o.view(ctx, rows)
}

// Keys are the public keys of everybody, as lines for authorized_keys: type, key
// and the comment hop:name.
func (o *Ops) Keys(ctx context.Context) ([]string, error) {
	people, err := o.store.ListPeople(ctx)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, p := range people {
		for _, k := range p.Keys {
			lines = append(lines, k.PublicKey+" "+keyComment+p.Name)
		}
	}
	return lines, nil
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
