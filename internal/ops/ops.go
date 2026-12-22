// Package ops is what can be done to machines and people. The command line and
// the web pages both go through it.
//
// Names of machines are taken as people type them, in any case and with or
// without .hop. by is the ID of the person who asks, 0 for the server itself.
// Mistakes and refusals come back as the errors in errors.go.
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
	DropPerson(personID int64)
	KeysInUse() map[string]bool
}

var _ Live = (*hub.Hub)(nil)

type Ops struct {
	store         *store.Store
	live          Live
	publicURL     string
	expiryChanged chan struct{} // tells Run to look again; holds one token
	webLinks      webLinks
}

// New makes an Ops. publicURL is where the web pages and the install script are,
// such as https://hop.example.com. It becomes part of the invite command and of
// the links that log in to the web pages.
func New(s *store.Store, live Live, publicURL string) *Ops {
	return &Ops{store: s, live: live, publicURL: strings.TrimRight(publicURL, "/"), expiryChanged: make(chan struct{}, 1)}
}

// Events returns the newest first.
func (o *Ops) Events(ctx context.Context, f store.EventFilter) ([]store.Event, error) {
	return o.store.Events(ctx, f)
}
