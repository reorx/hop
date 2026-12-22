package notify

import (
	"cmp"
	"slices"
	"time"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// Kinds of messages that are not kinds of alerts.
const (
	kindRecovered = "recovered" // the end of store.AlertOffline
	kindTest      = "test"
)

// sendOrder has what is urgent first, and the end of an outage before the next one.
var sendOrder = []string{store.AlertHostKey, store.AlertKeyReused, kindRecovered, store.AlertOffline, store.AlertPending, store.AlertExpiring, store.AlertLogin}

// batch is what goes into one message.
type batch struct {
	kind  string
	items []item
}

type item struct {
	alert   *alert
	machine ops.Machine
}

func (b batch) urgent() bool { return b.kind == store.AlertHostKey || b.kind == store.AlertKeyReused }

// due is what a target should get now.
func (n *Notifier) due(t *target, now time.Time) (out []batch) {
	for _, kind := range sendOrder {
		b := batch{kind: kind}
		for _, a := range n.dueOf(kind, t, now) {
			b.items = append(b.items, item{a, n.machines[a.MachineID]})
		}
		if len(b.items) == 0 {
			continue
		}
		slices.SortStableFunc(b.items, func(x, y item) int {
			if kind == store.AlertLogin {
				return x.alert.StartedAt.Compare(y.alert.StartedAt)
			}
			return cmp.Compare(x.machine.Name, y.machine.Name)
		})
		out = append(out, b)
	}
	return out
}

func (n *Notifier) dueOf(kind string, t *target, now time.Time) []*alert {
	switch kind {
	case kindRecovered:
		return n.together(now, func(a *alert) (at time.Time, ok bool) {
			switch {
			case a.Kind != store.AlertOffline || !slices.Contains(a.Detail.SentTo, t.name):
				return at, false
			case a.EndedAt != nil:
				return a.EndedAt.Add(n.settle), owesEnd(a, t)
			}
			// It is about to be back for good, which the next look will find out.
			m := n.machines[a.MachineID]
			at = m.Since.Add(n.settle)
			if !at.After(now) {
				at = now.Add(time.Nanosecond)
			}
			return at, m.State == ops.StateOnline
		})
	case store.AlertOffline:
		return n.together(now, func(a *alert) (at time.Time, ok bool) {
			if a.Kind != kind || a.EndedAt != nil || slices.Contains(a.Detail.SentTo, t.name) || !away(n.machines[a.MachineID]) || n.waitsForEnd(a, t) {
				return at, false
			}
			wait := n.Config.OfflineAfter
			if own := n.machines[a.MachineID].AlertAfter; own != nil {
				wait = *own
			}
			at = a.StartedAt.Add(wait)
			if at.Before(n.earliest) {
				at = n.earliest
			}
			return at, wait > 0
		})
	}
	var out []*alert
	for _, a := range n.alerts {
		if a.Kind == kind && !a.over && !slices.Contains(a.Detail.SentTo, t.name) {
			out = append(out, a)
		}
	}
	return out
}

// together picks the alerts whose time has come. If others follow within a moment
// after the first of them, it waits for these and picks none: when a whole site loses
// its connection, people should get one message.
func (n *Notifier) together(now time.Time, dueAt func(*alert) (time.Time, bool)) (ready []*alert) {
	var first time.Time
	var later []time.Time
	for _, a := range n.alerts {
		at, ok := dueAt(a)
		switch {
		case a.over || !ok:
		case at.After(now):
			later = append(later, at)
		default:
			ready = append(ready, a)
			if first.IsZero() || at.Before(first) {
				first = at
			}
		}
	}
	if slices.ContainsFunc(later, func(at time.Time) bool { return !at.After(first.Add(n.gather)) }) {
		return nil
	}
	return ready
}

// waitsForEnd tells whether a target still has to hear that the machine was back
// before it went away this time.
func (n *Notifier) waitsForEnd(a *alert, t *target) bool {
	return slices.ContainsFunc(n.alerts, func(b *alert) bool {
		return b.MachineID == a.MachineID && b.Kind == store.AlertOffline && !b.over && owesEnd(b, t)
	})
}
