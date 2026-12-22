package hub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/reorx/hop/internal/store"
)

// machine is what the hub remembers about a machine between its connections.
type machine struct {
	id        int64
	attaching chan struct{} // holds one value while a new connection is being decided on
	conn      *connection   // nil when offline
	watch     *watch        // nil unless hop connects to it
	reusedAt  time.Time     // when the last key_reused was recorded
}

// connection is a machine that is connected, or that hop can connect to. It ends
// when machine.conn is no longer this one.
type connection struct {
	machine    *machine
	link       Link
	hostKeys   []string
	presenceID int64
	ctx        context.Context // ends with the connection
	cancel     context.CancelFunc

	state   State
	since   time.Time
	check   *Check
	lastKey string // fingerprint of the host key seen last
	logins  map[*login]struct{}

	// Those of a machine that hop connects to are in its watch.
	checking chan struct{} // holds one value during a check
	checkNow chan struct{} // asks for a check before the next one is due
}

// Attach makes link the connection of a machine. If the machine is connected
// already, the old connection gets a moment to answer: if it does, the new one
// is turned away with ErrAlreadyConnected, or else it takes over. ctx is that of
// the new connection.
//
// Afterwards the caller calls detach when link is closed.
func (h *Hub) Attach(ctx context.Context, machineID int64, link Link) (detach func(), err error) {
	m := h.machine(machineID)
	select {
	case m.attaching <- struct{}{}:
		defer func() { <-m.attaching }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := h.makeRoom(ctx, m, link); err != nil {
		return nil, err
	}
	c, err := h.register(ctx, m, link)
	if err != nil {
		return nil, err
	}
	go h.keepMachineAlive(c)
	go h.watchSSHD(c)
	return func() { h.end(c, store.ReasonClosed) }, nil
}

func (h *Hub) machine(id int64) *machine {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.machines[id]
	if m == nil {
		m = &machine{id: id, attaching: make(chan struct{}, 1)}
		h.machines[id] = m
	}
	return m
}

func (h *Hub) connection(machineID int64) *connection {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m := h.machines[machineID]; m != nil {
		return m.conn
	}
	return nil
}

// makeRoom ends the current connection of m unless it is alive.
func (h *Hub) makeRoom(ctx context.Context, m *machine, link Link) error {
	old := h.connection(m.id)
	if old == nil {
		return nil
	}
	err := ping(ctx, old.link, takeoverTimeout)
	switch {
	case ctx.Err() != nil: // the new one is gone, which says nothing about the old one
		return ctx.Err()
	case err == nil:
		h.reportReuse(m, link)
		return ErrAlreadyConnected
	case errors.Is(err, context.DeadlineExceeded):
		h.end(old, store.ReasonReplaced)
	default:
		h.end(old, store.ReasonClosed)
	}
	return nil
}

// reportReuse records that a key is used in two places, but not every time: the
// one that is turned away keeps trying.
func (h *Hub) reportReuse(m *machine, link Link) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	if !m.reusedAt.IsZero() && now.Sub(m.reusedAt) < reuseEventEvery {
		return
	}
	m.reusedAt = now
	h.addEvent(store.NewEvent{At: now, Kind: store.EventKeyReused, MachineID: m.id, Detail: map[string]any{"ip": link.RemoteIP()}})
}

func (h *Hub) register(ctx context.Context, m *machine, link Link) (*connection, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.startConnection(ctx, m, link)
}

// startConnection is called with the lock held.
func (h *Hub) startConnection(ctx context.Context, m *machine, link Link) (*connection, error) {
	if h.stopped {
		return nil, ErrStopped
	}
	row, err := h.store.MachineByID(ctx, m.id)
	if err != nil {
		return nil, fmt.Errorf("look up machine %d: %w", m.id, err)
	}
	now := time.Now()
	if !row.CanConnect(now) {
		return nil, ErrNotAllowed
	}
	presenceID, err := h.store.StartPresence(ctx, m.id, link.RemoteIP(), now)
	if err != nil {
		return nil, fmt.Errorf("record machine %d as online: %w", m.id, err)
	}
	connCtx, cancel := context.WithCancel(context.Background())
	m.conn = &connection{
		machine: m, link: link, hostKeys: row.HostKeys, presenceID: presenceID, ctx: connCtx, cancel: cancel,
		state: StateConnecting, since: now,
		checking: make(chan struct{}, 1), checkNow: make(chan struct{}, 1), logins: map[*login]struct{}{},
	}
	return m.conn, nil
}

func (h *Hub) keepMachineAlive(c *connection) {
	if err := keepAlive(c.ctx, c.link); err != nil {
		h.end(c, lossReason(err))
	}
}

// lossReason tells a connection that fell silent from one that was closed, by
// the error of its last ping.
func lossReason(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return store.ReasonTimeout
	}
	return store.ReasonClosed
}

// end is for connections that broke off by themselves.
func (h *Hub) end(c *connection, reason string) {
	h.drop(func() []io.Closer { return h.endConnection(c, reason, store.ReasonMachineOffline) })
}

// endConnection records that c and the sessions on it have ended and returns
// what is left to close. Only the first call for a connection does anything.
// The lock is held.
func (h *Hub) endConnection(c *connection, reason, sessionReason string) []io.Closer {
	if c.machine.conn != c {
		return nil
	}
	closing := h.endLogins(c.logins, sessionReason)
	c.machine.conn = nil
	c.cancel()
	record(h.store.EndPresence(context.Background(), c.presenceID, reason, time.Now()))
	return append(closing, c.link)
}
