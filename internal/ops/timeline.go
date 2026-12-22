package ops

import (
	"context"
	"time"

	"github.com/reorx/hop/internal/store"
)

// StateUnknown is only in timelines: the machine had not been let in yet, or hop
// was not running.
const StateUnknown State = "unknown"

// Segment is a time during which a machine was online, unresponsive, offline or
// in an unknown state.
type Segment struct {
	From, To time.Time
	State    State
}

const (
	// backSoon is how long machines may take to connect again after hop has
	// stopped or started. Until then, that they are gone is hop's own doing.
	backSoon = 2 * time.Minute
	// Outages that follow each other closely count as one, which may have begun
	// before the time that is asked for.
	lookBack = 24 * time.Hour
)

// Timeline tells what each machine did from one time to another, which is now or
// earlier. The segments of a machine follow each other without gaps, and two in
// a row are never in the same state.
func (o *Ops) Timeline(ctx context.Context, by int64, machineIDs []int64, from, to time.Time) (map[int64][]Segment, error) {
	if err := o.store.RequireAdmin(ctx, by); err != nil {
		return nil, err
	}
	histories, err := o.store.Histories(ctx, machineIDs, from)
	if err != nil {
		return nil, err
	}
	since := from
	for _, h := range histories {
		if len(h.Connections) > 0 && h.Connections[0].From.Before(since) {
			since = h.Connections[0].From
		}
	}
	outages, err := o.store.Outages(ctx, since.Add(-lookBack))
	if err != nil {
		return nil, err
	}
	out := make(map[int64][]Segment, len(histories))
	for id, h := range histories {
		out[id] = timeline(*h, outages, from, to)
	}
	return out, nil
}

// drawing is a timeline in the making: each state lasts until the next one.
type drawing struct {
	from, to time.Time
	segments []Segment
}

// then says what the machine did from t on. t never goes back.
func (d *drawing) then(t time.Time, state State) {
	if t.Before(d.from) {
		t = d.from
	}
	n := len(d.segments)
	if n > 0 {
		d.segments[n-1].To = t
		if !d.segments[n-1].To.After(d.segments[n-1].From) {
			d.segments = d.segments[:n-1]
			n--
		}
	}
	if n > 0 && d.segments[n-1].State == state {
		return
	}
	d.segments = append(d.segments, Segment{From: t, State: state})
}

func (d *drawing) finish() []Segment {
	out := d.segments[:0]
	for i, s := range d.segments {
		if i == len(d.segments)-1 || s.To.After(d.to) {
			s.To = d.to
		}
		if s.To.After(s.From) {
			out = append(out, s)
		}
	}
	return out
}

// timeline follows a machine from one connection to the next.
func timeline(h store.History, outages []store.Outage, from, to time.Time) []Segment {
	d := &drawing{from: from, to: to}
	d.then(from, StateUnknown)
	if h.ConfirmedAt == nil {
		return d.finish()
	}
	outages = joined(outages)
	next := func(i int) *time.Time {
		if i < len(h.Connections) {
			return &h.Connections[i].From
		}
		return nil
	}
	if len(h.Connections) == 0 || h.Connections[0].From.After(*h.ConfirmedAt) {
		d.gap(*h.ConfirmedAt, next(0), false, outages)
	}
	for i, c := range h.Connections {
		d.connected(c, next(i+1), h.Checks)
		if c.To != nil {
			d.gap(*c.To, next(i+1), c.HopDown, outages)
		}
	}
	return d.finish()
}

// connected draws a connection, up to the next one if that replaced it.
func (d *drawing) connected(c store.Connection, next *time.Time, checks []store.SSHDChange) {
	d.then(c.From, StateOnline)
	for _, check := range checks {
		if check.At.Before(c.From) {
			continue
		}
		if c.To != nil && !check.At.Before(*c.To) || next != nil && !check.At.Before(*next) {
			break
		}
		state := StateOnline
		if check.Down {
			state = StateUnresponsive
		}
		d.then(check.At, state)
	}
}

// gap draws the time between two connections. back is nil if the machine has
// not come back, and byHop tells whether it was hop that ended the first one.
//
// While hop was not running, nobody knows what the machine did. If it was there
// as soon as hop was running again, it had probably been waiting, so none of the
// gap was its fault.
func (d *drawing) gap(gone time.Time, back *time.Time, byHop bool, outages []store.Outage) {
	if back != nil && !back.After(gone) {
		return
	}
	soon := func(after time.Time) bool { return back != nil && back.Sub(after) <= backSoon }
	if byHop && soon(gone) {
		d.then(gone, StateOnline)
		return
	}
	first := byHop
	if !byHop {
		d.then(gone, StateOffline)
	}
	for _, o := range outages {
		if !o.To.After(gone) {
			continue
		}
		if back != nil && !o.From.Before(*back) {
			break
		}
		begin := o.From
		if first || begin.Before(gone) { // the connections end a moment before hop has stopped
			begin = gone
		}
		if soon(o.To) || first {
			d.then(begin, StateUnknown)
		}
		switch {
		case back != nil && !o.To.Before(*back): // in one of the short runs in between
		case soon(o.To):
			d.then(o.To, StateOnline)
		default:
			d.then(o.To, StateOffline)
		}
		first = false
	}
	if first { // hop does not remember starting again
		d.then(gone, StateOffline)
	}
}

// joined makes one outage of those between which hop was not running for long
// enough that the machines could come back.
func joined(outages []store.Outage) []store.Outage {
	var out []store.Outage
	for _, o := range outages {
		if n := len(out); n > 0 && o.From.Sub(out[n-1].To) < backSoon {
			out[n-1].To = o.To
		} else {
			out = append(out, o)
		}
	}
	return out
}
