package ops

import (
	"context"
	"log/slog"
	"time"

	"github.com/reorx/hop/internal/store"
)

const (
	maxWait      = time.Minute // in case somebody sets the system clock
	retryWait    = 5 * time.Second
	cleanupEvery = 24 * time.Hour
)

// Run connects to the machines that hop connects to, revokes machines when they
// expire, makes sure that nobody is logged in who may not be, and cleans up once a
// day, until ctx ends. A failing database is logged and tried again: expiry must
// not stop.
func (o *Ops) Run(ctx context.Context) error {
	var cleaned time.Time
	watching := false
	for ctx.Err() == nil {
		wait, err := o.expire(ctx)
		if err == nil && !watching {
			err = o.watchAll(ctx)
			watching = err == nil
		}
		if err == nil && time.Since(cleaned) >= cleanupEvery {
			if err = o.store.Cleanup(ctx, time.Now()); err == nil {
				cleaned = time.Now()
			}
		}
		if err != nil && ctx.Err() == nil {
			slog.Error("expiry or cleanup failed, trying again soon", "err", err)
			wait = min(wait, retryWait)
		}
		select {
		case <-ctx.Done():
		case <-o.expiryChanged:
		case <-time.After(wait):
		}
	}
	return nil
}

// watchAll comes after what is due has expired, so that hop does not connect to it
// once more.
func (o *Ops) watchAll(ctx context.Context) error {
	machines, err := o.store.ListMachines(ctx, false)
	for _, m := range machines {
		if m.Mode == store.ModeDirect {
			o.live.Watch(m.ID)
		}
	}
	return err
}

// expire revokes what is due, on the same path as Revoke, and tells how long to
// wait until the next time.
func (o *Ops) expire(ctx context.Context) (time.Duration, error) {
	due, err := o.store.ExpireDue(ctx, time.Now())
	if err != nil {
		return retryWait, err
	}
	for _, m := range due {
		o.live.DropMachine(m.ID, store.ReasonRevoked)
	}
	// Whoever changes access does this right away. If the database failed at that
	// very moment, this makes up for it.
	if _, err := o.live.DropNotAllowed(); err != nil {
		return retryWait, err
	}
	next, err := o.store.NextExpiry(ctx)
	if err != nil {
		return retryWait, err
	}
	return waitFor(next, time.Now()), nil
}

// waitFor is at least a millisecond, the precision of stored times: waking up a
// little early must not turn into a busy loop.
func waitFor(next *time.Time, now time.Time) time.Duration {
	if next == nil {
		return maxWait
	}
	return min(max(next.Sub(now), time.Millisecond), maxWait)
}

// lookAgain makes Run find out about an expiry that has changed.
func (o *Ops) lookAgain() {
	select {
	case o.expiryChanged <- struct{}{}:
	default: // it has not taken the last hint yet
	}
}
