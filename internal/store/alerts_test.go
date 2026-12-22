package store

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

func newMachineNamed(t *testing.T, s *Store, name string) Machine {
	t.Helper()
	m, _, err := s.Invite(t.Context(), Invitation{Name: name, LoginUser: "root", CodeHash: "code of " + name, CodeExpiresAt: t0.Add(time.Hour)}, 0, t0)
	check(t, err)
	return m
}

func TestAlertsAreKeptUntilNobodyIsWaiting(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	m := newMachineNamed(t, s, "vendor-a")
	at := func(minutes int) *time.Time { return new(t0.Add(time.Duration(minutes) * time.Minute)) }

	counting := &Alert{MachineID: m.ID, Kind: AlertOffline, StartedAt: t0, Detail: AlertDetail{Since: t0.Add(-time.Hour), NeverConnected: true}}
	sent := &Alert{MachineID: m.ID, Kind: AlertOffline, StartedAt: t0.Add(time.Second), SentAt: at(10), Detail: AlertDetail{Since: t0, SentTo: []string{"ntfy"}}}
	back := &Alert{MachineID: m.ID, Kind: AlertOffline, StartedAt: t0.Add(2 * time.Second), SentAt: at(10), EndedAt: at(20), Detail: AlertDetail{Since: t0, SentTo: []string{"ntfy", "webhook"}, EndSentTo: []string{"ntfy"}}}
	over := &Alert{MachineID: m.ID, Kind: AlertOffline, StartedAt: t0.Add(3 * time.Second), SentAt: at(10), EndedAt: at(20), EndSentAt: at(21), Detail: AlertDetail{Since: t0}}
	waiting := &Alert{MachineID: m.ID, Kind: AlertPending, StartedAt: t0.Add(4 * time.Second), Detail: AlertDetail{IP: "203.0.113.9", Hostname: "edge-node-02"}}
	told := &Alert{MachineID: m.ID, Kind: AlertPending, StartedAt: t0.Add(5 * time.Second), SentAt: at(1), EndedAt: at(1)}
	place := AlertPlace{EventID: 7, LookedAt: t0}
	check(t, s.SaveAlerts(ctx, place, []*Alert{counting, sent, back, over, waiting, told}, nil))

	if got := must(s.OpenAlerts(ctx)); !reflect.DeepEqual(got, []Alert{*counting, *sent, *back, *waiting}) {
		t.Errorf("%+v", got)
	}
	if got, found, err := s.AlertPlace(ctx); err != nil || !found || got != place {
		t.Errorf("%+v %t %v", got, found, err)
	}

	sent.EndedAt = at(30)
	place = AlertPlace{EventID: 9, LookedAt: t0.Add(time.Minute)}
	check(t, s.SaveAlerts(ctx, place, []*Alert{sent}, []int64{counting.ID, waiting.ID}))
	if got := must(s.OpenAlerts(ctx)); !reflect.DeepEqual(got, []Alert{*sent, *back}) {
		t.Errorf("%+v", got)
	}
	if got, _, _ := s.AlertPlace(ctx); got != place {
		t.Errorf("%+v", got)
	}
	if got := must(s.AlertsSince(ctx, m.ID, AlertPending, t0.Add(5*time.Second))); !reflect.DeepEqual(got, []Alert{*told}) {
		t.Errorf("%+v", got)
	}
	if got := must(s.AlertsSince(ctx, m.ID, AlertPending, t0.Add(6*time.Second))); len(got) != 0 {
		t.Errorf("%+v", got)
	}

	check(t, s.ForgetAlerts(ctx))
	if got := must(s.AlertsSince(ctx, m.ID, AlertPending, t0)); len(got) != 0 {
		t.Errorf("%+v", got)
	}
	if _, found, err := s.AlertPlace(ctx); found || err != nil {
		t.Errorf("%t %v", found, err)
	}
}

// Without the place, the same events would lead to the same alerts once more.
func TestAlertsAreSavedWithThePlaceOrNotAtAll(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	m := newMachineNamed(t, s, "vendor-a")
	good, bad := &Alert{MachineID: m.ID, Kind: AlertPending, StartedAt: t0}, &Alert{MachineID: 99, Kind: AlertPending, StartedAt: t0}
	if err := s.SaveAlerts(ctx, AlertPlace{EventID: 7, LookedAt: t0}, []*Alert{good, bad}, nil); err == nil {
		t.Fatal("there is no machine 99")
	}
	if _, found, _ := s.AlertPlace(ctx); found || good.ID != 0 || len(must(s.OpenAlerts(ctx))) != 0 {
		t.Errorf("something was saved: %+v", good)
	}
}

func TestEventsAfter(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	if last := must(s.LastEventID(ctx)); last != 0 {
		t.Errorf("%d", last)
	}
	a := newMachineNamed(t, s, "vendor-a")
	p, _, err := s.AddPerson(ctx, "alice", testKey(t, 1), "", AccessEdit{Role: RoleAdmin}, 0, t0)
	check(t, err)
	before := must(s.LastEventID(ctx))
	check(t, s.AddEvent(ctx, NewEvent{At: t0.Add(-48 * time.Hour), Kind: EventKeyReused, MachineID: a.ID}))
	check(t, s.AddEvent(ctx, NewEvent{At: t0.Add(2 * time.Second), Kind: EventLogin, PersonID: p.ID, MachineID: a.ID, Detail: map[string]any{"ip": "198.51.100.7"}}))
	check(t, s.AddEvent(ctx, NewEvent{At: t0.Add(time.Second), Kind: EventKeyReused, MachineID: a.ID}))
	check(t, s.AddEvent(ctx, NewEvent{At: t0.Add(time.Second), Kind: EventStarted}))

	kinds := []string{EventKeyReused, EventLogin}
	got := must(s.EventsAfter(ctx, before, kinds, t0.Add(-24*time.Hour)))
	if len(got) != 2 || got[0].Kind != EventLogin || got[0].MachineID != a.ID || got[0].Person != "alice" || got[0].Detail["ip"] != "198.51.100.7" || got[1].Kind != EventKeyReused {
		t.Errorf("%+v", got)
	}
	last := must(s.LastEventID(ctx))
	if got := must(s.EventsAfter(ctx, last, kinds, time.Time{})); len(got) != 0 {
		t.Errorf("%+v", got)
	}
	if got := must(s.EventsAfter(ctx, before, nil, time.Time{})); len(got) != 0 {
		t.Errorf("%+v", got)
	}
}

func TestLastAlive(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	if at := must(s.LastAlive(ctx)); !at.IsZero() {
		t.Errorf("%s", at)
	}
	check(t, s.MarkAlive(ctx, t0))
	if at := must(s.LastAlive(ctx)); !at.Equal(t0) {
		t.Errorf("%s", at)
	}
}

func TestAlertKindsAreAllThereIs(t *testing.T) {
	if want := []string{"offline", "pending", "host-key", "key-reused", "expiring", "login"}; !slices.Equal(AlertKinds, want) {
		t.Errorf("%v", AlertKinds)
	}
}
