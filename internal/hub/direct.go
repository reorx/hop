package hub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/reorx/hop/internal/store"
)

// A machine that hop connects to has no connection that stays. Every check
// leaves a trace in the machine's log, so there are few of them.
const (
	checkDirectEvery = 5 * time.Minute  // checkSilentEvery while nobody can log in
	unreachableAfter = 30 * time.Second // an attempt that fails is followed by another one after this, and only then is it offline
	maxTurns         = 20
)

// dialer connects to host:port.
type dialer func(ctx context.Context, address string) (io.ReadWriteCloser, error)

var tcp = net.Dialer{KeepAliveConfig: net.KeepAliveConfig{Enable: true, Idle: 15 * time.Second, Interval: 15 * time.Second, Count: 4}}

func dialTCP(ctx context.Context, address string) (io.ReadWriteCloser, error) {
	c, err := tcp.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// directLink is a Link to a machine that hop connects to: every login and every
// check is a connection of its own.
type directLink struct {
	dial    dialer
	address atomic.Pointer[string]
}

func (h *Hub) newDirectLink(address string) *directLink {
	l := &directLink{dial: h.dial}
	l.address.Store(&address)
	return l
}

func (l *directLink) Open(ctx context.Context, _ string) (io.ReadWriteCloser, error) {
	c, err := l.dial(ctx, *l.address.Load())
	switch {
	case err == nil:
		return c, nil
	case errors.Is(ctx.Err(), context.Canceled):
		return nil, ctx.Err()
	case errors.Is(err, syscall.ECONNREFUSED): // so the machine is there
		return nil, ErrNotListening
	}
	return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
}

// There is nothing that could answer, come from anywhere or be closed.

func (l *directLink) Ping(context.Context) error { return nil }
func (l *directLink) RemoteIP() string           { return "" }
func (l *directLink) Close() error               { return nil }

// watch keeps checking a machine that hop connects to. It ends when machine.watch
// is no longer this one. What is not a constant is guarded by Hub.mu.
type watch struct {
	machine   *machine
	link      *directLink
	hostKeys  []string
	startedAt time.Time
	ctx       context.Context // ends with the watch
	cancel    context.CancelFunc

	checkNow chan struct{} // asks for a check before the next one is due
	running  bool          // a check is going on
	finished chan struct{} // closed at the end of that check, or else of the next one

	check    *Check    // the latest one
	known    bool      // whether the machine is there; until then it is StateConnecting
	failedAt time.Time // when it could not be reached for the first time since it could, or zero
}

// Watch starts to check a machine that hop connects to, at the address in the
// database, right away and from then on. Call it again after changing the address:
// whoever is logged in stays. For any other machine it does nothing.
func (h *Hub) Watch(machineID int64) {
	m := h.machine(machineID)
	h.mu.Lock()
	defer h.mu.Unlock()
	row, err := h.store.MachineByID(context.Background(), machineID)
	if err != nil {
		slog.Error("cannot look up a machine to connect to", "machine", machineID, "error", err)
		return
	}
	before := m.watch
	m.stopWatching()
	now := time.Now()
	if h.stopped || row.Mode != store.ModeDirect || !row.CanConnect(now) {
		return
	}
	w := &watch{machine: m, hostKeys: row.HostKeys, startedAt: now, checkNow: make(chan struct{}, 1), finished: make(chan struct{})}
	w.ctx, w.cancel = context.WithCancel(context.Background())
	if before != nil { // the connection has the same link, if there is one
		w.link = before.link
		w.link.address.Store(&row.Address)
	} else {
		w.link = h.newDirectLink(row.Address)
	}
	m.watch = w
	go h.keepChecking(w)
}

// stopWatching is called with the lock held.
func (m *machine) stopWatching() {
	if m.watch != nil {
		m.watch.cancel()
		m.watch = nil
	}
}

// status is what is known while there is no connection.
func (w *watch) status() Status {
	if !w.known {
		return Status{State: StateConnecting, Since: w.startedAt, Check: w.check}
	}
	return Status{State: StateOffline, Check: w.check}
}

// ask is called with the lock held.
func (w *watch) ask() {
	if w.running {
		return
	}
	select {
	case w.checkNow <- struct{}{}:
	default: // already asked
	}
}

// checkDirect has a machine that hop connects to checked now and waits for the
// result, together with everybody else who does. It returns false if it is not
// such a machine.
func (h *Hub) checkDirect(ctx context.Context, machineID int64) bool {
	for {
		h.mu.Lock()
		m := h.machines[machineID]
		if m == nil || m.watch == nil {
			h.mu.Unlock()
			return false
		}
		w := m.watch
		finished := w.finished
		w.ask()
		h.mu.Unlock()
		select {
		case <-finished:
			return true
		case <-ctx.Done():
			return true
		case <-w.ctx.Done(): // it has another address now, or is gone
		}
	}
}

func (h *Hub) keepChecking(w *watch) {
	next := time.NewTimer(0)
	defer next.Stop()
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-w.checkNow:
			next.Reset(h.checkOnce(w))
		case <-next.C:
			next.Reset(h.checkInTurn(w))
		}
	}
}

// checkInTurn is for the checks that hop does by itself, so that it does not
// connect to everything at once when it starts. If somebody begins to wait for
// this one, it does not stay in line.
func (h *Hub) checkInTurn(w *watch) (next time.Duration) {
	select {
	case h.turns <- struct{}{}:
		defer func() { <-h.turns }()
	case <-w.checkNow:
	case <-w.ctx.Done():
		return 0
	}
	return h.checkOnce(w)
}

// checkOnce returns when to do it again.
func (h *Hub) checkOnce(w *watch) (next time.Duration) {
	h.mu.Lock()
	w.running = true
	select { // whoever has asked in the meantime gets this one
	case <-w.checkNow:
	default:
	}
	h.mu.Unlock()

	key, err := h.lookAtSSHD(w.ctx, w.link, w.hostKeys)
	h.drop(func() (closing []io.Closer) {
		if w.machine.watch != w {
			return nil
		}
		next, closing = h.recordDirect(w, key, err)
		w.running = false
		close(w.finished)
		w.finished = make(chan struct{})
		return closing
	})
	return next
}

// recordDirect connects or disconnects the machine, as far as the rest of the hub
// is concerned.
func (h *Hub) recordDirect(w *watch, key HostKey, err error) (next time.Duration, closing []io.Closer) {
	m, now := w.machine, time.Now()
	if errors.Is(err, ErrUnreachable) {
		w.check = &Check{Unreachable: true, At: now}
		if m.conn != nil {
			m.conn.check = w.check
		}
		if w.failedAt.IsZero() {
			w.failedAt = now
		}
		if again := w.failedAt.Add(unreachableAfter).Sub(now); again > 0 {
			return again, nil
		}
		w.known = true
		if m.conn != nil {
			closing = h.endConnection(m.conn, store.ReasonUnreachable, store.ReasonMachineOffline)
		}
		return earlier(checkSilentEvery), closing
	}
	if m.conn == nil {
		if _, failed := h.startConnection(w.ctx, m, w.link); failed != nil {
			if !errors.Is(failed, ErrNotAllowed) { // or else it is about to be dropped
				slog.Error("cannot connect a machine", "machine", m.id, "error", failed)
			}
			return checkSilentEvery, nil
		}
	}
	h.recordCheck(m.conn, key, err)
	w.check, w.known, w.failedAt = m.conn.check, true, time.Time{}
	if m.conn.state == StateUnresponsive {
		return earlier(checkSilentEvery), nil
	}
	return earlier(checkDirectEvery), nil
}

// earlier spreads out the checks of machines that were first checked together.
func earlier(d time.Duration) time.Duration { return d - rand.N(d/10) }

// Probe connects to a machine that hop does not know yet, or not at this address.
// The error is ErrUnreachable, with the reason; ErrNotListening or another ErrSSHD;
// a *RefusedError, which may as well be something that is not an sshd; ErrHostKey;
// or ErrNoHostKey. Without any hostKeys, no machine is the right one.
func (h *Hub) Probe(ctx context.Context, address string, hostKeys []string) error {
	key, err := h.lookAtSSHD(ctx, h.newDirectLink(address), hostKeys)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, ErrUnreachable) || err != nil && isRefusal(err):
		return err
	case err != nil: // it has begun to speak SSH, and then stopped
		return fmt.Errorf("%w: %w", ErrSSHD, err)
	case key.Fingerprint == "":
		return ErrNoHostKey
	case !key.Registered || len(hostKeys) == 0: // a HostKeyReader has nothing to complain about then
		return ErrHostKey
	}
	return nil
}
