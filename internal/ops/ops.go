// Package ops is what can be done to machines and people. The command line and
// the web pages both go through it.
//
// Names of machines are taken as people type them, in any case and with or
// without .hop. by is the ID of the person who asks, 0 for the server itself, who
// may do and see everything. Members see the machines that they may log in to, and
// about these only what concerns them. Everything else is ErrNotAllowed for them,
// and a machine that is not for them looks like one that does not exist. Mistakes and refusals come back as the errors in errors.go.
package ops

import (
	"context"
	"strings"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/store"
)

// Live is what ops needs from the hub; see hub.Hub for what the methods promise.
type Live interface {
	Status(machineID int64) hub.Status
	Check(ctx context.Context, machineID int64) (hub.Status, error)
	DropMachine(machineID int64, reason string)
	DropSessions(machineID int64) int
	DropNotAllowed() ([]hub.Dropped, error)
	DropPerson(personID int64)
	KeysInUse() map[string]bool
	Watch(machineID int64)
	Probe(ctx context.Context, address string, hostKeys []string) error
}

var _ Live = (*hub.Hub)(nil)

type Ops struct {
	store         *store.Store
	live          Live
	publicURL     string
	expiryChanged chan struct{} // tells Run to look again; holds one token
	webLinks      webLinks
	alerts        Alerts // nil if they are off
}

// New makes an Ops. publicURL is where the web pages and the install script are,
// such as https://hop.example.com. It becomes part of the invite command and of
// the links that log in to the web pages.
func New(s *store.Store, live Live, publicURL string) *Ops {
	return &Ops{store: s, live: live, publicURL: strings.TrimRight(publicURL, "/"), expiryChanged: make(chan struct{}, 1)}
}

// Events returns the newest first.
func (o *Ops) Events(ctx context.Context, by int64, f store.EventFilter) ([]store.Event, error) {
	if err := o.store.RequireAdmin(ctx, by); err != nil {
		return nil, err
	}
	return o.store.Events(ctx, f)
}
