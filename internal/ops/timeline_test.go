package ops

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/store"
)

// past is a history written straight into the store. Times are minutes since
// the start of the test, which is noon.
type past struct {
	*world
	start time.Time
}

func (p past) at(minute float64) time.Time {
	return p.start.Add(time.Duration(minute * float64(time.Minute)))
}

func (p past) connected(id int64, from, to float64, reason string) {
	p.Helper()
	row := must(p.store.StartPresence(p.ctx, id, "192.0.2.10", p.at(from)))
	if reason != "" {
		check(p.T, p.store.EndPresence(p.ctx, row, reason, p.at(to)))
	}
}

func (p past) event(kind string, id int64, minute float64) {
	p.Helper()
	check(p.T, p.store.AddEvent(p.ctx, store.NewEvent{At: p.at(minute), Kind: kind, MachineID: id}))
}

// drawn writes segments as "online 0-60, offline 60-90".
func (p past) drawn(segments []Segment) string {
	var out []string
	for _, s := range segments {
		out = append(out, fmt.Sprintf("%s %v-%v", s.State, s.From.Sub(p.start).Minutes(), s.To.Sub(p.start).Minutes()))
	}
	return strings.Join(out, ", ")
}

const hour, day = 60, 24 * 60

func TestTimeline(t *testing.T) {
	const closed, stop = store.ReasonClosed, store.ReasonServerStop
	// Every machine is confirmed at minute 0. The window ends at the last minute
	// given, which is now.
	for _, c := range []struct {
		name     string
		past     func(p past, a, b int64)
		from, to float64
		a, b     string
	}{
		{"never connected", func(p past, a, b int64) {}, -60, 120, "unknown -60-0, offline 0-120", "unknown -60-0, offline 0-120"},
		{"across midnight, still connected", func(p past, a, b int64) {
			p.connected(a, 1, 11*hour, closed)
			p.connected(a, 13*hour, 0, "")
			p.connected(b, 1, 0, "")
		}, 2 * hour, day, "online 120-660, offline 660-780, online 780-1440", "online 120-1440"},
		{"no answer since before the window", func(p past, a, b int64) {
			p.connected(a, 1, 0, "")
			p.event(store.EventSSHDDown, a, 2)
			p.connected(b, 1, 0, "")
			p.event(store.EventSSHDDown, b, 2)
			p.event(store.EventSSHDUp, b, 3*hour)
			p.event(store.EventSSHDDown, b, 3*hour)
			p.event(store.EventSSHDUp, b, 4*hour)
		}, 2 * hour, 5 * hour, "unresponsive 120-300", "unresponsive 120-240, online 240-300"},
		{"no answer until it disconnects", func(p past, a, b int64) {
			p.connected(a, 1, 60, closed)
			p.event(store.EventSSHDDown, a, 30)
			p.connected(a, 90, 0, "")
			p.connected(b, 1, 60, closed)
			p.event(store.EventSSHDDown, b, 30)
			p.connected(b, 90, 0, "") // the first check after connecting leaves another one
			p.event(store.EventSSHDDown, b, 91)
		}, 10, 120, "online 10-30, unresponsive 30-60, offline 60-90, online 90-120", "online 10-30, unresponsive 30-60, offline 60-90, online 90-91, unresponsive 91-120"},
		{"hop stops for a minute", func(p past, a, b int64) {
			p.connected(a, 1, 60, stop)
			p.connected(b, 1, 50, closed)
			p.event(store.EventStopped, 0, 60)
			p.event(store.EventStarted, 0, 61)
			p.connected(a, 61.5, 0, "")
			p.connected(b, 61.5, 0, "")
		}, 10, 120, "online 10-120", "online 10-50, offline 50-60, unknown 60-61, online 61-120"},
		{"hop stops for an hour", func(p past, a, b int64) {
			p.connected(a, 1, 60, stop)
			p.connected(b, 1, 50, closed)
			p.event(store.EventStopped, 0, 60)
			p.event(store.EventStarted, 0, 120)
			p.connected(a, 121, 0, "")
			p.connected(b, 121, 0, "")
		}, 10, 180, "online 10-60, unknown 60-120, online 120-180", "online 10-50, offline 50-60, unknown 60-120, online 120-180"},
		{"hop stops for an hour, and nobody is back at once", func(p past, a, b int64) {
			p.connected(a, 1, 60, stop)
			p.connected(b, 1, 50, closed)
			p.event(store.EventStopped, 0, 60)
			p.event(store.EventStarted, 0, 120)
			p.connected(a, 125, 0, "")
			p.connected(b, 125, 0, "")
		}, 10, 180, "online 10-60, unknown 60-120, offline 120-125, online 125-180", "online 10-50, offline 50-125, online 125-180"},
		{"hop stops for an hour, and nobody is back yet", func(p past, a, b int64) {
			p.connected(a, 1, 60, stop)
			p.connected(b, 1, 50, closed)
			p.event(store.EventStopped, 0, 60)
			p.event(store.EventStarted, 0, 120)
		}, 10, 180, "online 10-60, unknown 60-120, offline 120-180", "online 10-50, offline 50-180"},
		{"hop crashes", func(p past, a, b int64) { // the last sign of life tells when
			p.connected(a, 1, 60, stop)
			p.connected(b, 1, 50, closed)
			p.event(store.EventStarted, 0, 120)
			p.connected(a, 121, 0, "")
			p.connected(b, 121, 0, "")
		}, 10, 180, "online 10-60, unknown 60-120, online 120-180", "online 10-50, offline 50-60, unknown 60-120, online 120-180"},
		{"hop crashes while nobody is connected", func(p past, a, b int64) {
			p.connected(a, 1, 50, closed)
			p.event(store.EventStarted, 0, 120)
			p.connected(a, 121, 0, "")
		}, 10, 180, "online 10-50, offline 50-121, online 121-180", "offline 10-180"},
		{"hop restarts twice in a row", func(p past, a, b int64) {
			p.connected(a, 1, 60, stop)
			p.connected(b, 1, 50, closed)
			p.event(store.EventStopped, 0, 60)
			p.event(store.EventStarted, 0, 63)
			p.event(store.EventStopped, 0, 64)
			p.event(store.EventStarted, 0, 67)
			p.connected(a, 68, 0, "")
			p.connected(b, 68, 0, "")
		}, 10, 180, "online 10-60, unknown 60-67, online 67-180", "online 10-50, offline 50-60, unknown 60-67, online 67-180"},
		{"hop was down at the beginning of the window", func(p past, a, b int64) {
			p.connected(a, 1, 60, stop)
			p.event(store.EventStopped, 0, 60)
			p.event(store.EventStarted, 0, 120)
			p.connected(a, 121, 0, "")
			p.connected(b, 121, 0, "")
		}, 90, 180, "unknown 90-120, online 120-180", "unknown 90-120, online 120-180"},
	} {
		t.Run(c.name, func(t *testing.T) {
			inWorld(t, noon, func(w *world) {
				p := past{w, time.Now()}
				p.event(store.EventStarted, 0, -day)
				a, b := w.active("a", 1).ID, w.active("b", 2).ID
				c.past(p, a, b)
				time.Sleep(time.Until(p.at(c.to)))
				got := must(w.ops.Timeline(w.ctx, w.alice, []int64{a, b}, p.at(c.from), time.Now()))
				if got := p.drawn(got[a]); got != c.a {
					t.Errorf("a:    %s\nwant: %s", got, c.a)
				}
				if got := p.drawn(got[b]); got != c.b {
					t.Errorf("b:    %s\nwant: %s", got, c.b)
				}
			})
		})
	}
}

// madeUp is a random history. It also knows when hop was running.
type madeUp struct {
	start, end time.Time
	outages    []store.Outage // as far as records tell, not merged
	runs       []run
	machines   []store.History
}

type run struct {
	from, to time.Time
	crash    bool
}

func pick[T any](r *rand.Rand, of ...T) T { return of[r.IntN(len(of))] }

func about(r *rand.Rand, d time.Duration) time.Duration {
	return time.Duration(float64(d) * (0.5 + r.Float64())).Truncate(time.Millisecond)
}

func makeUp(r *rand.Rand, start time.Time) madeUp {
	const minute, second = time.Minute, time.Second
	h := madeUp{start: start}
	end := start.Add(pick(r, 6*time.Hour, 24*time.Hour, 72*time.Hour))
	for t := start; t.Before(end); {
		to := t.Add(about(r, pick(r, 20*second, 70*second, 40*minute, 5*time.Hour, 30*time.Hour)))
		h.runs = append(h.runs, run{t, to, r.IntN(3) == 0})
		t = to.Add(about(r, pick(r, 5*second, 10*second, minute, 170*second, 20*minute, time.Hour, 8*time.Hour)))
	}
	// Whoever looks does so while hop is running.
	last := &h.runs[len(h.runs)-1]
	h.end = last.from.Add(about(r, pick(r, minute, time.Hour)))
	last.to = h.end
	for range 3 {
		h.machines = append(h.machines, h.machine(r))
	}
	for i, one := range h.runs[:len(h.runs)-1] {
		o := store.Outage{From: one.to, To: h.runs[i+1].from}
		if one.crash {
			o.From = time.Time{}
			for _, m := range h.machines {
				for _, c := range m.Connections {
					if c.HopDown && !c.To.Before(one.from) && c.To.Before(o.To) && c.To.After(o.From) {
						o.From = *c.To
					}
				}
			}
			if o.From.IsZero() {
				continue
			}
		}
		h.outages = append(h.outages, o)
	}
	return h
}

// machine breaks off now and then, and connects again soon after it can.
func (h madeUp) machine(r *rand.Rand) store.History {
	confirmed := h.start.Add(-time.Hour)
	if r.IntN(3) == 0 {
		confirmed = h.start.Add(about(r, h.end.Sub(h.start)/3))
	}
	m := store.History{ConfirmedAt: &confirmed}
	for t := confirmed; t.Before(h.end); {
		until := t.Add(about(r, pick(r, 10*time.Minute, 3*time.Hour, 40*time.Hour)))
		for _, one := range h.runs {
			from := later(one.from, t).Add(about(r, pick(r, 3*time.Second, 25*time.Second, 90*time.Second)))
			if !from.Before(one.to) || !from.Before(until) {
				continue
			}
			c := store.Connection{From: from}
			switch {
			case until.Before(one.to):
				c.To = &until
			case one.to.Equal(h.end):
			default:
				to := one.to
				if one.crash { // only the marks of every 30 seconds tell when
					to = later(from, one.from.Add(one.to.Sub(one.from).Truncate(30*time.Second)))
				}
				c.To, c.HopDown = &to, true
			}
			m.Connections = append(m.Connections, c)
			end := h.end
			if c.To != nil {
				end = *c.To
			}
			for at, down := from.Add(time.Second), r.IntN(3) == 0; at.Before(end); at, down = at.Add(about(r, 2*time.Hour)), !down {
				if down || len(m.Checks) > 0 {
					m.Checks = append(m.Checks, store.SSHDChange{At: at, Down: down})
				}
			}
		}
		t = until.Add(about(r, pick(r, 20*time.Second, 400*time.Second, time.Hour, 9*time.Hour)))
	}
	return m
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// stateAt answers for one moment what timeline answers for all of them. It is
// written after the rules in the plan and knows nothing of cutting.
func stateAt(t time.Time, m store.History, outages []store.Outage, end time.Time) State {
	const soon = 2 * time.Minute
	if m.ConfirmedAt == nil || t.Before(*m.ConfirmedAt) {
		return StateUnknown
	}
	var before, after *store.Connection
	for i, c := range m.Connections {
		if c.From.After(t) {
			after = &m.Connections[i]
			break
		}
		before = &m.Connections[i]
	}
	if before != nil && (before.To == nil || t.Before(*before.To)) {
		state := StateOnline
		for _, c := range m.Checks {
			if !c.At.Before(before.From) && !c.At.After(t) {
				state = StateOnline
				if c.Down {
					state = StateUnresponsive
				}
			}
		}
		return state
	}
	// Not connected. Since when, was that hop's doing, and when was it over?
	gone, byHop := *m.ConfirmedAt, false
	if before != nil {
		gone, byHop = *before.To, before.HopDown
	}
	backWithin := func(of time.Time) bool { return after != nil && after.From.Sub(of) <= soon }
	if byHop && backWithin(gone) {
		return StateOnline
	}
	// Runs of less than two minutes do not count, so an outage goes on until hop
	// has been running for that long.
	first := true
	for i := 0; i < len(outages); i++ {
		from, to := outages[i].From, outages[i].To
		for i+1 < len(outages) && outages[i+1].From.Sub(to) < soon {
			i++
			to = outages[i].To
		}
		if !to.After(gone) {
			continue
		}
		if !t.Before(from) && t.Before(to) && (backWithin(to) || byHop && first) {
			return StateUnknown
		}
		if !t.Before(to) && backWithin(to) {
			return StateOnline
		}
		if first && byHop && t.Before(from) {
			return StateUnknown // the connections end a moment before hop has stopped
		}
		first = false
	}
	return StateOffline
}

func TestTimelineOfAnyHistory(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	states := map[State]int{}
	bridged := 0
	for i := range 1500 {
		h := makeUp(r, noon)
		from := h.start.Add(-30 * time.Minute)
		if i%2 == 0 {
			from = h.start.Add(about(r, h.end.Sub(h.start)/2))
		}
		for _, m := range h.machines {
			got := timeline(m, h.outages, from, h.end)
			at, connected, online := from, time.Duration(0), time.Duration(0)
			for j, s := range got {
				if !s.From.Equal(at) || !s.To.After(s.From) || j > 0 && got[j-1].State == s.State {
					t.Fatalf("history %d: segment %d of %+v", i, j, got)
				}
				at = s.To
				states[s.State]++
				if s.State == StateOnline || s.State == StateUnresponsive {
					online += s.To.Sub(s.From)
				}
			}
			if !at.Equal(h.end) {
				t.Fatalf("history %d ends at %v, want %v", i, at, h.end)
			}

			// Ask for every moment between two things that happen, and add up what
			// counts as connected around the stops of hop.
			moments := []time.Time{from, h.end}
			if m.ConfirmedAt != nil {
				moments = append(moments, *m.ConfirmedAt)
			}
			for _, o := range h.outages {
				moments = append(moments, o.From, o.To)
			}
			for _, c := range m.Checks {
				moments = append(moments, c.At)
			}
			for _, c := range m.Connections {
				moments = append(moments, c.From)
				end := h.end
				if c.To != nil {
					end = *c.To
					moments = append(moments, end)
				}
				if d := end.Sub(later(c.From, from)); d > 0 {
					connected += d
				}
			}
			slices.SortFunc(moments, time.Time.Compare)
			around := time.Duration(0)
			for j, a := range moments[:len(moments)-1] {
				b := moments[j+1]
				if a.Before(from) || !b.After(a) {
					continue
				}
				middle := a.Add(b.Sub(a) / 2)
				want := stateAt(middle, m, h.outages, h.end)
				k := slices.IndexFunc(got, func(s Segment) bool { return s.To.After(middle) })
				if got[k].State != want {
					t.Fatalf("history %d at %v: %s, want %s\nmachine: %+v\noutages: %+v\ngot: %+v", i, middle, got[k].State, want, m, h.outages, got)
				}
				in := slices.ContainsFunc(m.Connections, func(c store.Connection) bool {
					return c.From.Before(middle) && (c.To == nil || c.To.After(middle))
				})
				if want == StateOnline && !in {
					around += b.Sub(a)
				}
			}
			if online != connected+around {
				t.Fatalf("history %d: online for %v, want %v and %v around stops of hop", i, online, connected, around)
			}
			if around > 0 {
				bridged++
			}
		}
	}
	for _, s := range []State{StateOnline, StateUnresponsive, StateOffline, StateUnknown} {
		if states[s] < 1000 {
			t.Errorf("only %d segments are %s", states[s], s)
		}
	}
	if bridged < 300 {
		t.Errorf("only %d timelines have a stop of hop that does not count", bridged)
	}
}

// What the store selects for a window must be enough to draw it.
func TestTimelineReadsEnough(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for i := range 12 {
		inWorld(t, noon, func(w *world) {
			var ids []int64
			for n := range 3 {
				ids = append(ids, w.active(fmt.Sprintf("m%d", n), byte(n+1)).ID)
			}
			h := makeUp(r, time.Now().Add(time.Hour))
			w.write(h, ids)
			time.Sleep(time.Until(h.end))
			whole := must(w.ops.Timeline(w.ctx, w.alice, ids, h.start, h.end))
			for n, id := range ids { // as if everything was at hand
				m := h.machines[n]
				m.ConfirmedAt = &noon
				if want := timeline(m, h.outages, h.start, h.end); !same(whole[id], want) {
					t.Fatalf("history %d, machine %d:\ngot  %+v\nwant %+v", i, n, whole[id], want)
				}
			}
			for range 10 {
				from := h.start.Add(time.Duration(r.Int64N(int64(h.end.Sub(h.start)))))
				part := must(w.ops.Timeline(w.ctx, w.alice, ids, from, h.end))
				for n, id := range ids {
					if want := cutBefore(whole[id], from); !same(part[id], want) {
						t.Fatalf("history %d, machine %d from %v:\ngot  %+v\nwant %+v", i, n, from, part[id], want)
					}
				}
			}
		})
	}
}

func same(a, b []Segment) bool {
	return slices.EqualFunc(a, b, func(a, b Segment) bool {
		return a.State == b.State && a.From.Equal(b.From) && a.To.Equal(b.To)
	})
}

func cutBefore(segments []Segment, from time.Time) []Segment {
	out := slices.Clone(segments)
	out = slices.DeleteFunc(out, func(s Segment) bool { return !s.To.After(from) })
	out[0].From = later(out[0].From, from)
	return out
}

func (w *world) write(h madeUp, ids []int64) {
	w.Helper()
	event := func(kind string, id int64, at time.Time) {
		check(w.T, w.store.AddEvent(w.ctx, store.NewEvent{At: at, Kind: kind, MachineID: id}))
	}
	for i, one := range h.runs {
		event(store.EventStarted, 0, one.from)
		if i < len(h.runs)-1 && !one.crash {
			event(store.EventStopped, 0, one.to)
		}
	}
	for n, m := range h.machines {
		for _, c := range m.Connections {
			row := must(w.store.StartPresence(w.ctx, ids[n], "", c.From))
			reason := store.ReasonTimeout
			if c.HopDown {
				reason = store.ReasonServerStop
			}
			if c.To != nil {
				check(w.T, w.store.EndPresence(w.ctx, row, reason, *c.To))
			}
		}
		for _, c := range m.Checks {
			kind := store.EventSSHDUp
			if c.Down {
				kind = store.EventSSHDDown
			}
			event(kind, ids[n], c.At)
		}
	}
}

func TestTimelineOfNobody(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.invite("new", InviteOptions{})
		id := w.machine("new").ID
		time.Sleep(time.Hour)
		got := must(w.ops.Timeline(w.ctx, w.alice, []int64{id, 999}, noon, time.Now()))
		if want := []Segment{{noon, noon.Add(time.Hour), StateUnknown}}; len(got) != 1 || !same(got[id], want) {
			t.Errorf("got %v, want %v", got, want)
		}
		if got := must(w.ops.Timeline(w.ctx, w.alice, nil, noon, time.Now())); len(got) != 0 {
			t.Errorf("of no machine: %v", got)
		}
	})
}
