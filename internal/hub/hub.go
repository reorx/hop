// Package hub knows which machines and people are connected, patches people
// through to machines, and disconnects them. It does not know SSH: connections
// come in as Links and Peers. Machines that hop connects to do not come in; the
// hub makes sure by itself that they are there, see Watch.
//
// It records when machines are connected and who logs in. Before it lets
// anything in it looks at the database again, under the same lock under which
// the Drop methods look for what to disconnect. So whoever changes the database
// first and calls Drop second leaves no gap, however the two sides race.
package hub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/reorx/hop/internal/store"
)

const (
	pingEvery        = 15 * time.Second
	pingTimeout      = 15 * time.Second
	takeoverTimeout  = 5 * time.Second // for an old connection to show that it is alive
	openTimeout      = 10 * time.Second
	firstCheckAfter  = 2 * time.Second
	checkEvery       = 10 * time.Minute
	checkSilentEvery = time.Minute // while the sshd does not answer
	checkTimeout     = 10 * time.Second
	reuseEventEvery  = time.Hour
)

var (
	ErrStopped          = errors.New("hop is shutting down")
	ErrNotAllowed       = errors.New("no longer allowed to connect")
	ErrNoAccess         = errors.New("not allowed to log in to this machine")
	ErrAlreadyConnected = errors.New("this machine is already connected and its connection is alive")
	ErrOffline          = errors.New("the machine is offline")
	ErrNoAnswer         = errors.New("the machine did not answer in time")
	ErrSSHD             = errors.New("the machine's sshd does not respond")

	// Only of machines that hop connects to.
	ErrUnreachable  = errors.New("hop cannot reach the machine")
	ErrNotListening = fmt.Errorf("%w: nothing listens on the port", ErrSSHD)
	ErrHostKey      = errors.New("the machine has none of these host keys")
	ErrNoHostKey    = errors.New("the machine's sshd does not show a host key that hop can compare")
)

// RefusedError means that a machine's sshd is running and turned the connection
// away, for example because of too many failed logins.
type RefusedError struct {
	Line string // what it said, printable ASCII
}

func (e *RefusedError) Error() string { return "the machine's sshd refused the connection: " + e.Line }

// Peer is somebody's connection to hop.
type Peer interface {
	// Ping returns nil once the other end has answered.
	Ping(ctx context.Context) error
	RemoteIP() string
	// Close may be called more than once.
	Close() error
}

// Link is a connection through which a machine can be reached.
type Link interface {
	Peer
	// Open connects to the machine's sshd. origin is the address of who asks.
	// The error is ErrSSHD if the machine tried and could not. If the connection
	// has a CloseWrite method, the end of input is passed on through it.
	Open(ctx context.Context, origin string) (io.ReadWriteCloser, error)
}

// HostKey is what an sshd identifies itself with.
type HostKey struct {
	Fingerprint string
	Registered  bool // the machine had it when it enrolled
}

// HostKeyReader shakes hands with an sshd until it has shown its host key. The
// registered keys are in "type base64" form.
type HostKeyReader func(ctx context.Context, conn io.ReadWriteCloser, registered []string) (HostKey, error)

type State string

const (
	StateOffline      State = "offline"
	StateConnecting   State = "connecting" // the first check has not finished: after connecting, or of a machine that hop connects to
	StateOnline       State = "online"
	StateUnresponsive State = "unresponsive" // connected, but its sshd does not let anyone in
)

// Check is the result of the latest check of a machine's sshd.
type Check struct {
	OK          bool
	HostKeyOK   bool   // it has a host key from when it enrolled; only means something if OK
	Refused     string // if not OK: it is running and said this instead, see RefusedError
	Unreachable bool   // if not OK: hop could not connect to the machine. It is offline once that has failed twice
	At          time.Time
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
	RemoteIP string    // empty if hop connects to it
	Check    *Check    // nil until the first one has finished, and when offline unless hop connects to it
	Logins   []Login   // oldest first
}

type Hub struct {
	store       *store.Store
	readHostKey HostKeyReader
	dial        dialer
	turns       chan struct{} // holds one value for every check of a direct machine that nobody waits for

	// mu guards everything below, including what hangs off the maps. It is held
	// while a change is written to the database, so that the records are in the
	// order in which things happened, but never while waiting for the network.
	mu       sync.Mutex
	machines map[int64]*machine
	people   map[*PersonConn]struct{}
	stopped  bool
}

func New(s *store.Store, readHostKey HostKeyReader) *Hub {
	return &Hub{store: s, readHostKey: readHostKey, dial: dialTCP, turns: make(chan struct{}, maxTurns),
		machines: map[int64]*machine{}, people: map[*PersonConn]struct{}{}}
}

// Status of a machine the hub has never heard of is offline.
func (h *Hub) Status(machineID int64) Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.machines[machineID]
	if m == nil || m.conn == nil && m.watch == nil {
		return Status{State: StateOffline}
	}
	c := m.conn
	if c == nil {
		return m.watch.status()
	}
	s := Status{State: c.state, Since: c.since, RemoteIP: c.link.RemoteIP(), Check: c.check}
	for l := range c.logins {
		s.Logins = append(s.Logins, Login{PersonID: l.person.ID, Person: l.person.Name, StartedAt: l.startedAt})
	}
	slices.SortFunc(s.Logins, func(a, b Login) int { return a.StartedAt.Compare(b.StartedAt) })
	return s
}

// DropMachine disconnects a machine and everybody logged in to it, and does not
// connect to it any more. reason is a store.Reason…, written to the presence and
// to the sessions.
//
// Like the other Drop methods it comes after the change in the database and
// outside of any transaction, and returns without waiting for the other side.
func (h *Hub) DropMachine(machineID int64, reason string) {
	h.drop(func() []io.Closer {
		m := h.machines[machineID]
		if m == nil {
			return nil
		}
		m.stopWatching()
		if m.conn == nil {
			return nil
		}
		return h.endConnection(m.conn, reason, reason)
	})
}

// DropSessions ends the sessions on a machine, which stays connected, and
// returns how many there were.
func (h *Hub) DropSessions(machineID int64) (n int) {
	h.drop(func() (closing []io.Closer) {
		m := h.machines[machineID]
		if m == nil || m.conn == nil {
			return nil
		}
		n = len(m.conn.logins)
		return h.endLogins(m.conn.logins, store.ReasonKicked)
	})
	return n
}

// Dropped is a session that has been ended.
type Dropped struct{ PersonID, MachineID int64 }

// DropNotAllowed ends the sessions of people on machines that they may not log in
// to any more, and returns these. Sessions of which that cannot be found out go on,
// and the error says why.
func (h *Hub) DropNotAllowed() (dropped []Dropped, err error) {
	h.drop(func() (closing []io.Closer) {
		may := map[Dropped]bool{} // a person can have several sessions on a machine
		for p := range h.people {
			for l := range p.logins {
				d := Dropped{p.ID, l.conn.machine.id}
				if _, known := may[d]; !known {
					ok, lookUp := h.store.MayLogin(context.Background(), d.PersonID, d.MachineID)
					err = errors.Join(err, lookUp)
					may[d] = ok || lookUp != nil
				}
				if !may[d] {
					closing = append(closing, h.endLogin(l, store.ReasonUngranted)...)
					dropped = append(dropped, d)
				}
			}
		}
		return closing
	})
	return dropped, err
}

// DropPerson ends all sessions of a person, and their connections to hop.
func (h *Hub) DropPerson(personID int64) {
	h.drop(func() (closing []io.Closer) {
		for p := range h.people {
			if p.ID == personID {
				closing = append(closing, h.endPerson(p, store.ReasonPersonRemoved)...)
			}
		}
		return closing
	})
}

// Stop records the end of everything that is connected, then disconnects it and
// lets nobody in any more.
func (h *Hub) Stop() {
	h.drop(func() (closing []io.Closer) {
		h.stopped = true
		for _, m := range h.machines {
			m.stopWatching()
			if m.conn != nil {
				closing = append(closing, h.endConnection(m.conn, store.ReasonServerStop, store.ReasonServerStop)...)
			}
		}
		for p := range h.people {
			closing = append(closing, h.endPerson(p, store.ReasonServerStop)...)
		}
		return closing
	})
}

// drop calls end with the lock held and closes what it returns without it.
// Closing means sending a message, which can wait for somebody who has stopped
// reading, so nobody waits for that.
func (h *Hub) drop(end func() []io.Closer) {
	h.mu.Lock()
	closing := end()
	h.mu.Unlock()
	for _, c := range closing {
		go c.Close()
	}
}

// keepAlive returns the error once the other end has stopped answering, or nil
// if ctx ends first.
func keepAlive(ctx context.Context, p Peer) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pingEvery):
		}
		if err := ping(ctx, p, pingTimeout); err != nil && ctx.Err() == nil {
			return err
		}
	}
}

func ping(ctx context.Context, p Peer, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return p.Ping(ctx)
}

// record logs a failed write to the history. The connection it is about has
// already changed, so there is nothing to undo.
func record(err error) {
	if err != nil {
		slog.Error("cannot write to the history", "error", err)
	}
}

func (h *Hub) addEvent(e store.NewEvent) {
	record(h.store.AddEvent(context.Background(), e))
}
