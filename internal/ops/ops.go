// Package ops is what can be done to machines and people. The command line and,
// later, the web pages both go through it.
//
// Only the types and signatures are final. The methods are placeholders until
// step 3 of the plan implements them.
package ops

import (
	"context"
	"errors"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/store"
)

// ErrInvalidCode is any invite code that does not work, for whatever reason.
var ErrInvalidCode = store.ErrInvalidCode

// Live is what ops needs from the hub; see hub.Hub for what the methods promise.
type Live interface {
	Status(machineID int64) hub.Status
	Check(ctx context.Context, machineID int64) (hub.Status, error)
	DropMachine(machineID int64, reason string)
	DropSessions(machineID int64) int
	DropPerson(personID int64)
}

var _ Live = (*hub.Hub)(nil)

type Ops struct {
	store     *store.Store
	live      Live
	publicURL string
}

// New makes an Ops. publicURL is where machines fetch the install script, such
// as https://hop.example.com, and becomes part of the invite command.
func New(s *store.Store, live Live, publicURL string) *Ops {
	return &Ops{store: s, live: live, publicURL: publicURL}
}

// EnrollRequest is what a machine sends with its invite code. Everything but Key
// is unverified text from a machine that nobody has checked yet.
type EnrollRequest struct {
	Code     string
	Key      ssh.PublicKey // the handshake proved that the machine holds it
	RemoteIP string
	Hostname string
	OS       string
	Arch     string
	HostKeys []string // authorized_keys format
}

type EnrollResult struct {
	Name      string
	User      string
	CheckCode string
	LoginKeys []string // authorized_keys lines, with the comment hop:name
}

// Enroll registers a machine. It returns ErrInvalidCode if the code does not work.
func (o *Ops) Enroll(ctx context.Context, r EnrollRequest) (EnrollResult, error) {
	return EnrollResult{}, errors.New("enroll is not implemented yet")
}

// Run revokes machines when they expire and cleans up once a day, until ctx ends.
func (o *Ops) Run(ctx context.Context) error {
	<-ctx.Done()
	return nil
}
