package hub

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/reorx/hop/internal/store"
)

// PersonConn is a person's connection to hop. One person can have several.
type PersonConn struct {
	ID          int64
	Name        string
	fingerprint string

	hub    *Hub
	peer   Peer
	ctx    context.Context // ends with the connection
	cancel context.CancelFunc
	logins map[*login]struct{}
}

// AttachPerson registers the connection of a person who proved to hold the key
// with the given fingerprint. The caller calls Detach when peer is closed.
func (h *Hub) AttachPerson(ctx context.Context, personID int64, fingerprint string, peer Peer) (*PersonConn, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped {
		return nil, ErrStopped
	}
	row, err := h.store.PersonByFingerprint(ctx, fingerprint)
	if errors.Is(err, store.ErrNotFound) || err == nil && row.ID != personID {
		return nil, ErrNotAllowed
	}
	if err != nil {
		return nil, fmt.Errorf("look up person %d: %w", personID, err)
	}
	connCtx, cancel := context.WithCancel(context.Background())
	p := &PersonConn{ID: row.ID, Name: row.Name, fingerprint: fingerprint, hub: h, peer: peer, ctx: connCtx, cancel: cancel, logins: map[*login]struct{}{}}
	h.people[p] = struct{}{}
	go func() {
		if keepAlive(p.ctx, p.peer) != nil {
			p.Detach()
		}
	}()
	return p, nil
}

// KeysInUse has the fingerprints of the keys with which people are connected.
func (h *Hub) KeysInUse() map[string]bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	keys := map[string]bool{}
	for p := range h.people {
		keys[p.fingerprint] = true
	}
	return keys
}

// Detach ends the connection and the sessions that go through it.
func (p *PersonConn) Detach() {
	p.hub.drop(func() []io.Closer { return p.hub.endPerson(p, store.ReasonClosed) })
}

// endPerson works like endConnection.
func (h *Hub) endPerson(p *PersonConn, sessionReason string) []io.Closer {
	if _, ok := h.people[p]; !ok {
		return nil
	}
	closing := h.endLogins(p.logins, sessionReason)
	delete(h.people, p)
	p.cancel()
	return append(closing, p.peer)
}
