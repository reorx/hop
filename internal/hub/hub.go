// Package hub knows which machines are connected and patches people through to
// them. It does not know SSH: connections come in as Links.
//
// Only the types are final. Hub is a placeholder with nobody connected, until
// step 2 of the plan implements it.
package hub

import (
	"context"
	"io"
	"time"
)

// Link is a connection through which a machine can be reached.
type Link interface {
	// Ping returns nil once the other end has answered.
	Ping(ctx context.Context) error
	// Open connects to the machine's sshd. origin is the address of who asks.
	Open(ctx context.Context, origin string) (io.ReadWriteCloser, error)
	RemoteIP() string
	Close() error
}

type State string

const (
	StateOffline      State = "offline"
	StateConnecting   State = "connecting" // connected, the first check has not finished
	StateOnline       State = "online"
	StateUnresponsive State = "unresponsive" // connected, but its sshd does not answer
)

// Check is the result of the latest check of a machine's sshd.
type Check struct {
	OK        bool // it answered
	HostKeyOK bool // with a host key it had when it enrolled
	At        time.Time
}

// Login is a person's session that is going on.
type Login struct {
	PersonID  int64
	Person    string
	StartedAt time.Time
}

type Status struct {
	State    State
	Since    time.Time // zero when offline: the hub does not remember, see store.LastOffline
	RemoteIP string
	Check    *Check // nil until the first one has finished
	Logins   []Login
}

type Hub struct{}

// Status of a machine the hub has never heard of is offline.
func (h *Hub) Status(machineID int64) Status { return Status{State: StateOffline} }

// Check checks the machine's sshd now and returns the status after it. That the
// sshd does not answer, or that the machine is offline, is a result, not an error.
func (h *Hub) Check(ctx context.Context, machineID int64) (Status, error) {
	return h.Status(machineID), nil
}

// DropMachine disconnects a machine and everybody logged in to it. reason is a
// store.Reason…, written to the presence and to the sessions. Like the other
// Drop methods it comes after the change in the database, and outside of any
// transaction.
func (h *Hub) DropMachine(machineID int64, reason string) {}

// DropSessions ends the sessions on a machine, which stays connected, and
// returns how many there were.
func (h *Hub) DropSessions(machineID int64) int { return 0 }

// DropPerson ends all sessions of a person, and their connections to hop.
func (h *Hub) DropPerson(personID int64) {}
