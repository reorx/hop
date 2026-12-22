package hub

import (
	"context"
	"errors"
	"time"

	"github.com/reorx/hop/internal/store"
)

// Check checks the machine's sshd now and returns the status after it. That the
// sshd does not answer, or that the machine is offline, is a result, not an
// error; the only error is that of ctx.
func (h *Hub) Check(ctx context.Context, machineID int64) (Status, error) {
	if !h.checkDirect(ctx, machineID) {
		if c := h.connection(machineID); c != nil {
			h.checkSSHD(ctx, c)
		}
	}
	return h.Status(machineID), ctx.Err()
}

// askForCheck wants a check of c before the next one is due. The lock is held.
func (h *Hub) askForCheck(c *connection) {
	if w := c.machine.watch; w != nil {
		w.ask()
		return
	}
	select {
	case c.checkNow <- struct{}{}:
	default: // already asked
	}
}

// watchSSHD checks regularly, until the connection ends.
func (h *Hub) watchSSHD(c *connection) {
	timer := time.NewTimer(firstCheckAfter)
	defer timer.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-timer.C:
		case <-c.checkNow:
		}
		h.checkSSHD(c.ctx, c)
		if h.Status(c.machine.id).State == StateUnresponsive {
			timer.Reset(checkSilentEvery)
		} else {
			timer.Reset(checkEvery)
		}
	}
}

// checkSSHD does nothing if ctx or the connection ends before there is a result.
func (h *Hub) checkSSHD(ctx context.Context, c *connection) {
	select {
	case c.checking <- struct{}{}:
		defer func() { <-c.checking }()
	case <-ctx.Done():
		return
	case <-c.ctx.Done():
		return
	}
	key, err := h.lookAtSSHD(ctx, c.link, c.hostKeys)
	if ctx.Err() != nil {
		return
	}
	// A machine that is cut off cannot reach its sshd for hop either. Do not
	// blame the sshd before the machine itself has answered.
	if err != nil {
		if lost := ping(ctx, c.link, takeoverTimeout); ctx.Err() != nil {
			return
		} else if lost != nil {
			h.end(c, lossReason(lost))
			return
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.recordCheck(c, key, err)
}

func (h *Hub) lookAtSSHD(ctx context.Context, link Link, hostKeys []string) (HostKey, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	sshd, err := openSSHD(ctx, link, checkTimeout, "127.0.0.1")
	if err != nil {
		return HostKey{}, err
	}
	defer func() { go sshd.Close() }()
	return h.readHostKey(ctx, sshd, hostKeys)
}

// recordCheck is called with the lock held.
func (h *Hub) recordCheck(c *connection, key HostKey, err error) {
	if c.machine.conn != c {
		return
	}
	now, before := time.Now(), c.state
	c.check = &Check{OK: err == nil, HostKeyOK: err == nil && key.Registered, At: now}
	if err != nil {
		var detail map[string]any
		if refused := (*RefusedError)(nil); errors.As(err, &refused) {
			c.check.Refused = refused.Line
			detail = map[string]any{"refused": refused.Line}
		}
		c.state = StateUnresponsive
		if before != StateUnresponsive {
			h.addEvent(store.NewEvent{At: now, Kind: store.EventSSHDDown, MachineID: c.machine.id, Detail: detail})
		}
	} else {
		c.state = StateOnline
		if before == StateUnresponsive {
			h.addEvent(store.NewEvent{At: now, Kind: store.EventSSHDUp, MachineID: c.machine.id})
		}
		if !key.Registered && key.Fingerprint != c.lastKey {
			detail := map[string]any{"fingerprint": key.Fingerprint}
			if w := c.machine.watch; w != nil {
				detail["address"] = *w.link.address.Load()
			}
			h.addEvent(store.NewEvent{At: now, Kind: store.EventHostKeyChanged, MachineID: c.machine.id, Detail: detail})
		}
		c.lastKey = key.Fingerprint
	}
	// The first check only finds out what has been the case since connecting.
	if before != StateConnecting && c.state != before {
		c.since = now
	}
}
