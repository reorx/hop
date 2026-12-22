package ops

import (
	"context"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/reorx/hop/internal/store"
)

func TestEndOfDay(t *testing.T) {
	for _, c := range []struct{ zone, date, want string }{
		{"Asia/Shanghai", "2027-03-31", "2027-03-31T16:00:00Z"},
		{"Asia/Shanghai", "2026-12-31", "2026-12-31T16:00:00Z"},
		{"Asia/Shanghai", "2028-2-29", "2028-02-29T16:00:00Z"},
		{"UTC", "2026-12-31", "2027-01-01T00:00:00Z"},
		// The day before the clocks change, the day itself (23 or 25 hours), the day after.
		{"Europe/Berlin", "2027-03-27", "2027-03-27T23:00:00Z"},
		{"Europe/Berlin", "2027-03-28", "2027-03-28T22:00:00Z"},
		{"Europe/Berlin", "2027-10-30", "2027-10-30T22:00:00Z"},
		{"Europe/Berlin", "2027-10-31", "2027-10-31T23:00:00Z"},
		// The clocks change at midnight: the next day begins at 01:00.
		{"Africa/Cairo", "2027-04-29", "2027-04-29T22:00:00Z"},
		// Midnight comes twice, the first one ends the day.
		{"America/Havana", "2027-11-06", "2027-11-07T04:00:00Z"},
		{"Asia/Amman", "2021-10-28", "2021-10-28T21:00:00Z"},
	} {
		loc := must(time.LoadLocation(c.zone))
		got, err := endOfDay(c.date, time.Date(2021, 1, 1, 0, 0, 0, 0, loc))
		if err != nil || got.UTC().Format(time.RFC3339) != c.want {
			t.Errorf("%s in %s ends at %v, %v; want %s", c.date, c.zone, got.UTC(), err, c.want)
		}
	}
}

// Whatever the zone and the day: the end is the first moment of another day, and
// LastDay turns it back into the date.
func TestEndOfDayIsTheFirstMomentOfTheNextDay(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	zones := []string{"UTC", "Asia/Shanghai", "Europe/Berlin", "America/New_York", "Africa/Cairo", "America/Havana", "Asia/Beirut", "Atlantic/Azores", "Australia/Lord_Howe", "America/Asuncion", "Asia/Kathmandu"}
	locations := make([]*time.Location, len(zones))
	for i, zone := range zones {
		locations[i] = must(time.LoadLocation(zone))
	}
	defer func(loc *time.Location) { time.Local = loc }(time.Local)
	for range 20000 {
		i := random.IntN(len(zones))
		zone := zones[i]
		time.Local = locations[i]
		day := time.Date(2024, 1, 1+random.IntN(365*12), 12, 0, 0, 0, time.Local)
		date := day.Format(time.DateOnly)
		end, err := endOfDay(date, day)
		if err != nil {
			t.Fatalf("%s in %s: %v", date, zone, err)
		}
		if before := end.Add(-time.Second).Format(time.DateOnly); before != date {
			t.Fatalf("%s in %s: a second before the end it is %s", date, zone, before)
		}
		if next := day.AddDate(0, 0, 1).Format(time.DateOnly); end.Format(time.DateOnly) != next {
			t.Fatalf("%s in %s: at the end it is %s", date, zone, end)
		}
		if got := LastDay(end.UTC()); got != date {
			t.Fatalf("%s in %s came back as %s", date, zone, got)
		}
	}
}

func TestTodayIsTheEarliestLastDay(t *testing.T) {
	now := time.Date(2026, 12, 22, 23, 59, 59, 0, time.Local)
	if _, err := endOfDay("2026-12-22", now); err != nil {
		t.Errorf("today: %v", err)
	}
	if _, err := endOfDay("2026-12-22", now.Add(time.Second)); err == nil {
		t.Error("yesterday was accepted")
	}
}

// timedLive notes when a machine is disconnected.
type timedLive struct {
	*fakeLive
	at []string
}

func (l *timedLive) DropMachine(id int64, reason string) {
	l.fakeLive.DropMachine(id, reason)
	l.at = append(l.at, fmt.Sprintf("%s %s", must(l.store.MachineByID(context.Background(), id)).Name, time.Now().Format("2006-01-02 15:04:05")))
}

func TestRunRevokesWhenTheDayEnds(t *testing.T) {
	// Not on a full minute: Run also looks once a minute, and must not be on time
	// only because of that.
	inWorld(t, time.Date(2027, 3, 26, 9, 0, 17, 0, time.Local), func(w *world) {
		live := &timedLive{fakeLive: w.live}
		w.ops.live = live
		until := func(name, date string) {
			t.Helper()
			if _, _, err := w.ops.Update(w.ctx, w.alice, name, Settings{Until: &date}); err != nil {
				t.Fatal(err)
			}
		}
		for i, name := range []string{"a", "b", "c", "d", "forever"} {
			w.active(name, byte(i+1))
		}
		until("a", "2027-03-27")
		until("b", "2027-03-28") // the clocks change on this day
		until("c", "2027-03-28")
		until("d", "2027-12-31")
		w.run()

		// One more is set to expire after Run has begun to wait.
		time.Sleep(time.Until(time.Date(2027, 3, 26, 23, 59, 30, 0, time.Local)))
		synctest.Wait()
		until("d", "2027-03-26")
		time.Sleep(3 * 24 * time.Hour)
		synctest.Wait()

		// Nothing comes late, and what is not due stays.
		want := []string{"d 2027-03-27 00:00:00", "a 2027-03-28 00:00:00", "b 2027-03-29 00:00:00", "c 2027-03-29 00:00:00"}
		if !reflect.DeepEqual(live.at, want) {
			t.Errorf("disconnected %q\nwant %q", live.at, want)
		}
		if got := w.kinds(); !strings.HasSuffix(got, "expired expired expired expired") {
			t.Errorf("events: %s", got)
		}
		if m := w.machine("forever"); m.State == StateRevoked {
			t.Error("a machine without an expiry was revoked")
		}
	})
}

func TestRunCatchesUpAfterDowntime(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.active("a", 1)
		if _, _, err := w.ops.Update(w.ctx, w.alice, "a", Settings{Until: new("2026-12-22")}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(48 * time.Hour)
		w.run()
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if m := w.machine("a"); m.State != StateRevoked || m.RevokeReason != store.RevokeExpired {
			t.Errorf("a is %s, %s", m.State, m.RevokeReason)
		}
	})
}

// A step of the system clock must not delay an expiry for long. The fake clock
// cannot step, so this checks what limits the delay: how long Run waits at most.
func TestRunNeverWaitsLong(t *testing.T) {
	now := noon
	for _, c := range []struct {
		next *time.Time
		want time.Duration
	}{
		{nil, time.Minute},
		{new(now.Add(time.Hour)), time.Minute},
		{new(now.Add(time.Second)), time.Second},
		{new(now.Add(-time.Hour)), time.Millisecond},
	} {
		if got := waitFor(c.next, now); got != c.want {
			t.Errorf("next expiry %v: waits %v, want %v", c.next, got, c.want)
		}
	}
}

func TestRunCleansUpDaily(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		add := func(at time.Time) {
			check(t, w.store.AddEvent(w.ctx, store.NewEvent{At: at, Kind: store.EventStarted}))
		}
		add(noon.AddDate(-1, 0, -1))
		add(noon.AddDate(-1, 0, 0).Add(time.Hour))
		count := func() int { return strings.Count(w.kinds(), store.EventStarted) }
		w.run()
		time.Sleep(time.Minute)
		synctest.Wait()
		if n := count(); n != 1 {
			t.Errorf("after the start, %d events are left, want 1", n)
		}
		time.Sleep(23 * time.Hour)
		synctest.Wait()
		if n := count(); n != 1 {
			t.Errorf("cleaned up again after less than a day")
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if n := count(); n != 0 {
			t.Errorf("a day later, %d events are left, want 0", n)
		}
	})
}

func TestRunEndsWithItsContext(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		ctx, cancel := context.WithCancel(w.ctx)
		done := make(chan error, 1)
		go func() { done <- w.ops.Run(ctx) }()
		time.Sleep(time.Hour)
		cancel()
		synctest.Wait()
		select {
		case err := <-done:
			check(t, err)
		default:
			t.Error("Run goes on")
		}
	})
}
