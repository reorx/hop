// Package notify tells people on their phones when a machine needs them, by ntfy, by
// a webhook or both.
//
// It looks at what machines are doing now, and at the events that have been recorded
// since the last time. What people are to be told goes into the database first, as a
// store.Alert, and what has arrived is noted there, too. So hop can stop at any
// moment without telling people something twice or not at all.
package notify

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// These are shorter if --offline-after is, because they would not make sense then.
const (
	lookEvery   = 30 * time.Second
	settleAfter = time.Minute     // a machine that is away again before that was never back
	gatherFor   = time.Minute     // to tell about several machines in one message
	returnTime  = 2 * time.Minute // for machines to connect again after hop has started
)

const (
	eventsEvery = 5 * time.Second
	onceA       = 24 * time.Hour // an event of one kind on one machine
	loginOnceA  = 10 * time.Minute
	tooOld      = 24 * time.Hour // for events of the time when hop was not running, and logins
	finishTime  = 2 * time.Second
	markEvery   = 5 * time.Minute // of the place, if there is nothing else to save
)

type Config struct {
	NtfyURL    string // of the topic
	NtfyToken  string
	WebhookURL string

	Kinds        []string // of store.AlertKinds
	OfflineAfter time.Duration
	PublicURL    string // of the web pages, without a slash at the end

	StartedAt time.Time // of this run of hop
	StoppedAt time.Time // when the last one ended, or zero
}

// On tells whether there is anywhere to send to.
func (c Config) On() bool { return c.NtfyURL != "" || c.WebhookURL != "" }

// Machines tells what the machines are doing now. *ops.Ops is one.
type Machines interface {
	Machines(ctx context.Context, by int64, withRevoked bool) ([]ops.Machine, error)
}

// Notifier is an ops.Alerts.
type Notifier struct {
	Config
	store    *store.Store
	source   Machines
	targets  []*target
	look     time.Duration
	poll     time.Duration // for events that people want to know of at once
	settle   time.Duration
	gather   time.Duration
	earliest time.Time // to say that a machine is offline

	// What follows belongs to Run. It is the same as in the database, except for
	// what could not be saved yet: if it was only there, a full disk would make hop
	// send the same messages again and again.
	place    store.AlertPlace
	marked   time.Time // when the place was saved
	alerts   []*alert
	dropped  []int64
	machines map[int64]ops.Machine // that are not revoked, as of the latest look
	online   map[int64]time.Time   // since when, of those that were online the last time
}

var _ ops.Alerts = (*Notifier)(nil)

// alert is one about which somebody may still have to be told something.
type alert struct {
	store.Alert
	changed bool // since it was saved
	over    bool // nobody is left to tell
}

func New(c Config, s *store.Store, m Machines) *Notifier {
	n := &Notifier{Config: c, store: s, source: m, online: map[int64]time.Time{},
		look: min(lookEvery, c.OfflineAfter/2), poll: min(eventsEvery, c.OfflineAfter/2), settle: min(settleAfter, c.OfflineAfter), gather: min(gatherFor, c.OfflineAfter),
		earliest: c.StartedAt.Add(min(returnTime, c.OfflineAfter))}
	if c.NtfyURL != "" {
		n.targets = append(n.targets, newNtfy(c.NtfyURL, c.NtfyToken))
	}
	if c.WebhookURL != "" {
		n.targets = append(n.targets, newWebhook(c.WebhookURL))
	}
	return n
}

// OfflineAfter is how long machines may be away that have no setting of their own,
// or 0 if people are not told about that at all.
func (n *Notifier) OfflineAfter() time.Duration {
	if !n.wants(store.AlertOffline) {
		return 0
	}
	return n.Config.OfflineAfter
}

// Run goes on until ctx ends. A failing database is logged and tried again.
func (n *Notifier) Run(ctx context.Context) error {
	ready := false
	for ctx.Err() == nil {
		var err error
		if !ready {
			err = n.begin(ctx)
			ready = err == nil
		}
		if ready {
			err = n.lookOnce(ctx)
		}
		if err != nil && ctx.Err() == nil {
			slog.Error("cannot look for what to notify people about, trying again soon", "err", err)
		}
		n.wait(ctx)
	}
	return nil
}

// wait is over early if something happened that people want to know at once.
func (n *Notifier) wait(ctx context.Context) {
	for next := time.Now().Add(n.look); ctx.Err() == nil && time.Now().Before(next); {
		select {
		case <-ctx.Done():
			return
		case <-time.After(n.poll):
		}
		if last, err := n.store.LastEventID(ctx); err == nil && last == n.place.EventID {
			continue
		}
		if events, err := n.newEvents(ctx); err != nil || len(events) > 0 {
			return
		}
	}
}

// begin picks up where the last run of hop stopped.
func (n *Notifier) begin(ctx context.Context) error {
	place, found, err := n.store.AlertPlace(ctx)
	if err != nil {
		return err
	}
	if !found { // what happened before alerts were on is of no interest
		if place.EventID, err = n.store.LastEventID(ctx); err != nil {
			return err
		}
		place.LookedAt = n.StartedAt
	}
	open, err := n.store.OpenAlerts(ctx)
	if err != nil {
		return err
	}
	n.place, n.alerts = place, nil
	for _, a := range open {
		next := &alert{Alert: a}
		n.alerts = append(n.alerts, next)
		switch {
		case !n.wants(a.Kind):
			n.forget(next)
		case a.Kind == store.AlertOffline && a.SentAt == nil && !n.StoppedAt.IsZero() && n.StartedAt.After(n.StoppedAt):
			// Nobody knows whether the machine was back in the meantime.
			next.StartedAt, next.changed = a.StartedAt.Add(n.StartedAt.Sub(n.StoppedAt)), true
		}
	}
	return n.save(ctx)
}

func (n *Notifier) wants(kind string) bool { return slices.Contains(n.Kinds, kind) }

// lookOnce finds out what there is to tell, saves it, and sends what is due.
func (n *Notifier) lookOnce(ctx context.Context) error {
	// The events first: what machines are doing now came after them.
	if err := n.readEvents(ctx); err != nil {
		return err
	}
	machines, err := n.source.Machines(ctx, 0, false)
	if err != nil {
		return err
	}
	now := time.Now()
	n.machines = make(map[int64]ops.Machine, len(machines))
	for _, m := range machines {
		n.machines[m.ID] = m
	}
	if n.wants(store.AlertExpiring) {
		n.findExpiring(machines, now)
	}
	if n.wants(store.AlertOffline) {
		n.findOffline(machines, now)
	}
	n.place.LookedAt = now
	n.dropSettled(now)
	if err := n.save(ctx); err != nil {
		return err
	}
	return n.send(ctx)
}

// save writes what has changed. The place alone can wait: after a crash hop looks
// again at a few minutes in which there was nothing to tell.
func (n *Notifier) save(ctx context.Context) error {
	var put []*store.Alert
	for _, a := range n.alerts {
		if a.changed {
			put = append(put, &a.Alert)
		}
	}
	if len(put) > 0 || len(n.dropped) > 0 || time.Since(n.marked) >= markEvery {
		if err := n.store.SaveAlerts(ctx, n.place, put, n.dropped); err != nil {
			return err
		}
		n.dropped, n.marked = nil, time.Now()
	}
	n.alerts = slices.DeleteFunc(n.alerts, func(a *alert) bool { a.changed = false; return a.over })
	return nil
}

func (n *Notifier) add(a store.Alert) { n.alerts = append(n.alerts, &alert{Alert: a, changed: true}) }

// forget is for what nobody has to know any more.
func (n *Notifier) forget(a *alert) {
	if a.ID != 0 {
		n.dropped = append(n.dropped, a.ID)
	}
	a.changed, a.over = false, true
}

// eventAlerts tells which events people are told about, and as what.
var eventAlerts = map[string]string{
	store.EventEnrolled:       store.AlertPending,
	store.EventHostKeyChanged: store.AlertHostKey,
	store.EventKeyReused:      store.AlertKeyReused,
	store.EventLogin:          store.AlertLogin,
}

func (n *Notifier) newEvents(ctx context.Context) ([]store.EventWithIDs, error) {
	var kinds []string
	for event, kind := range eventAlerts {
		if n.wants(kind) {
			kinds = append(kinds, event)
		}
	}
	return n.store.EventsAfter(ctx, n.place.EventID, kinds, time.Now().Add(-tooOld))
}

func (n *Notifier) readEvents(ctx context.Context) error {
	last, err := n.store.LastEventID(ctx)
	if err != nil {
		return err
	}
	events, err := n.newEvents(ctx)
	if err != nil {
		return err
	}
	for _, e := range events {
		detail := func(key string) string { s, _ := e.Detail[key].(string); return s }
		a := store.Alert{MachineID: e.MachineID, Kind: eventAlerts[e.Kind], StartedAt: e.At,
			Detail: store.AlertDetail{Person: e.Person, IP: detail("ip"), Hostname: detail("hostname")}}
		known, err := n.toldAlready(ctx, a)
		if err != nil {
			return err
		}
		if !known {
			n.add(a)
		}
		n.place.EventID = e.ID
	}
	n.place.EventID = max(n.place.EventID, last)
	return nil
}

// toldAlready is about events that happen again and again.
func (n *Notifier) toldAlready(ctx context.Context, a store.Alert) (bool, error) {
	wait := onceA
	switch a.Kind {
	case store.AlertPending: // each time it is another machine
		return false, nil
	case store.AlertLogin:
		wait = loginOnceA
	}
	since := a.StartedAt.Add(-wait)
	same := func(b store.Alert) bool {
		return b.MachineID == a.MachineID && b.Kind == a.Kind && b.Detail.Person == a.Detail.Person && b.StartedAt.After(since)
	}
	if slices.ContainsFunc(n.alerts, func(b *alert) bool { return same(b.Alert) }) {
		return true, nil
	}
	earlier, err := n.store.AlertsSince(ctx, a.MachineID, a.Kind, since)
	return slices.ContainsFunc(earlier, same), err
}

const (
	remindDays = 3
	remindHour = 9
)

// remindAt is the morning some days before the last day of a machine.
func remindAt(expiresAt time.Time) time.Time {
	last := lastDay(expiresAt)
	return time.Date(last.Year(), last.Month(), last.Day()-remindDays, remindHour, 0, 0, 0, time.Local)
}

// lastDay is some time on it.
func lastDay(expiresAt time.Time) time.Time { return expiresAt.Add(-time.Nanosecond).In(time.Local) }

// findExpiring finds the reminders between the latest look and this one. So people
// who choose a day that is close do not get one, and those that were due while hop
// was not running are made up for.
func (n *Notifier) findExpiring(machines []ops.Machine, now time.Time) {
	for _, m := range machines {
		if !m.Active() || m.ExpiresAt == nil || !now.Before(*m.ExpiresAt) {
			continue
		}
		if at := remindAt(*m.ExpiresAt); at.After(n.place.LookedAt) && !at.After(now) {
			n.add(store.Alert{MachineID: m.ID, Kind: store.AlertExpiring, StartedAt: at, Detail: store.AlertDetail{ExpiresAt: *m.ExpiresAt}})
		}
	}
}

// away tells whether nobody can log in to a machine. While hop is still finding out,
// a machine is neither away nor back.
func away(m ops.Machine) bool {
	return m.State == ops.StateOffline || m.State == ops.StateUnresponsive
}

// findOffline starts counting when a machine goes away, and ends the alert when it
// has been back for long enough.
func (n *Notifier) findOffline(machines []ops.Machine, now time.Time) {
	current := map[int64]*alert{}
	for _, a := range n.alerts {
		if a.Kind == store.AlertOffline && a.EndedAt == nil && !a.over {
			current[a.MachineID] = a
		}
	}
	online := make(map[int64]time.Time, len(machines))
	for _, m := range machines {
		if !m.Active() {
			continue
		}
		a := current[m.ID]
		if since, ok := n.online[m.ID]; ok && a != nil && m.State != ops.StateOnline && m.Since.Sub(since) >= n.settle {
			n.end(a, since) // it was back, and this is another time
			a = nil
		}
		switch {
		case away(m):
			if a == nil {
				started := m.Since
				if started.Before(n.StartedAt) {
					started = n.StartedAt
				}
				n.add(store.Alert{MachineID: m.ID, Kind: store.AlertOffline, StartedAt: started, Detail: store.AlertDetail{Since: m.Since, NeverConnected: m.NeverConnected}})
			}
		case m.State == ops.StateOnline:
			online[m.ID] = m.Since
			if a != nil && now.Sub(m.Since) >= n.settle {
				n.end(a, m.Since)
			}
		}
	}
	n.online = online
}

func (n *Notifier) end(a *alert, at time.Time) {
	if a.SentAt == nil {
		n.forget(a)
		return
	}
	a.EndedAt, a.changed = &at, true
}

// dropSettled ends the alerts that need nobody any more, sent or not.
func (n *Notifier) dropSettled(now time.Time) {
	for _, a := range n.alerts {
		m, there := n.machines[a.MachineID]
		switch {
		case a.over:
		case !there: // revoked
			n.settled(a, now)
		case a.Kind == store.AlertOffline:
			n.closeIfAllKnow(a, now)
		case a.Kind == store.AlertPending && m.State != ops.StatePending,
			a.Kind == store.AlertHostKey && m.Check != nil && m.Check.OK && m.Check.HostKeyOK,
			a.Kind == store.AlertExpiring && (m.ExpiresAt == nil || !m.ExpiresAt.Equal(a.Detail.ExpiresAt) || !now.Before(*m.ExpiresAt)),
			a.Kind == store.AlertLogin && now.Sub(a.StartedAt) > tooOld:
			n.settled(a, now)
		default:
			n.closeIfAllKnow(a, now)
		}
	}
}

// settled is for an alert that nobody has to hear about any more. If it has arrived
// somewhere it stays in the database, because of toldAlready.
func (n *Notifier) settled(a *alert, now time.Time) {
	if a.SentAt == nil || a.Kind == store.AlertOffline {
		n.forget(a)
		return
	}
	a.EndedAt, a.changed, a.over = &now, true, true
}

// closeIfAllKnow ends an alert if it has arrived everywhere.
func (n *Notifier) closeIfAllKnow(a *alert, now time.Time) {
	for _, t := range n.targets {
		if a.Kind != store.AlertOffline && !slices.Contains(a.Detail.SentTo, t.name) || owesEnd(a, t) {
			return
		}
	}
	switch {
	case a.Kind != store.AlertOffline:
		a.EndedAt, a.changed, a.over = &now, true, true
	case a.EndedAt == nil:
	case len(a.Detail.EndSentTo) == 0: // it had only arrived where nothing is sent to any more
		n.forget(a)
	default:
		a.EndSentAt, a.changed, a.over = &now, true, true
	}
}

// owesEnd tells whether a target got to know that a machine is offline, and not yet
// that it is back.
func owesEnd(a *alert, t *target) bool {
	return a.EndedAt != nil && slices.Contains(a.Detail.SentTo, t.name) && !slices.Contains(a.Detail.EndSentTo, t.name)
}

// send tries to get everything that is due to each target. What does not arrive
// stays, and is due the next time if it still matters then.
func (n *Notifier) send(ctx context.Context) error {
	for _, t := range n.targets {
		if time.Now().Before(t.nextTry()) {
			continue
		}
		for _, batch := range n.due(t, time.Now()) {
			if ctx.Err() != nil {
				return nil
			}
			now := time.Now()
			err := n.finish(ctx, t, n.compose(batch, now), batch.urgent())
			if err != nil {
				slog.Warn("a notification did not arrive, trying again later", "kind", batch.kind, "to", t.name, "err", err)
				if noAnswer(err) { // and the others would take as long to find out
					break
				}
				continue
			}
			n.delivered(t, batch, time.Now())
			// Even if hop is stopping: it must not send this again.
			if err := n.save(context.WithoutCancel(ctx)); err != nil {
				return err
			}
		}
	}
	return nil
}

// finish gives a message that is on its way a moment to arrive if hop is stopped.
func (n *Notifier) finish(ctx context.Context, t *target, m Message, urgent bool) error {
	sending, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(finishTime, cancel) })()
	return t.deliver(sending, m, urgent)
}

func (n *Notifier) delivered(t *target, b batch, now time.Time) {
	for _, i := range b.items {
		a := i.alert
		if b.kind == kindRecovered {
			a.Detail.EndSentTo = append(a.Detail.EndSentTo, t.name)
		} else {
			a.Detail.SentTo = append(a.Detail.SentTo, t.name)
			if a.SentAt == nil {
				a.SentAt = &now
			}
		}
		a.changed = true
		n.closeIfAllKnow(a, now)
	}
}
