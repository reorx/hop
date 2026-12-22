package notify

import (
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/store"
)

func TestOfflineForTenMinutes(t *testing.T) {
	overDays(t, func(w *world) {
		w.machine("vendor-a")
		w.at("2026-12-22 10:00")
		w.disconnect("vendor-a")
		w.pass(9*time.Minute + 55*time.Second)
		w.want("before the ten minutes are over")
		w.pass(40 * time.Second)
		m := w.want("after ten minutes", "offline vendor-a")
		if len(m) == 1 && (m[0].URL != "https://hop.example.com/m/vendor-a" || !strings.Contains(m[0].Text, "今天 10:00")) {
			t.Errorf("%+v", m[0])
		}
		w.pass(5 * time.Hour)
		w.want("while it stays away")

		w.connect("vendor-a")
		w.pass(50 * time.Second)
		w.want("before it has been back for a minute")
		w.pass(time.Minute)
		m = w.want("when it is back", "recovered vendor-a")
		if len(m) == 1 && !strings.Contains(m[0].Text, "5 小时 10 分") {
			t.Errorf("%+v", m[0])
		}
		w.pass(24 * time.Hour)
		w.want("afterwards")
	})
}

func TestBackInTime(t *testing.T) {
	inWorld(t, func(w *world) {
		w.machine("vendor-a")
		for range 5 {
			w.disconnect("vendor-a")
			w.pass(9 * time.Minute)
			w.connect("vendor-a")
			w.pass(2 * time.Minute)
		}
		w.pass(time.Hour)
		w.want("after five short outages")
		if left := w.saved(); len(left) != 0 {
			t.Errorf("%+v", left)
		}
	})
}

func TestMachinesWithTheirOwnWait(t *testing.T) {
	overDays(t, func(w *world) {
		for name, after := range map[string]time.Duration{"nightly": 12 * time.Hour, "hourly": time.Hour, "never": 0} {
			w.machine(name)
			w.update(name, store.MachineUpdate{AlertAfter: &after})
		}
		w.at("2026-12-22 22:00")
		for _, name := range []string{"nightly", "hourly", "never"} {
			w.disconnect(name)
		}
		w.at("2026-12-22 22:59")
		w.want("within an hour")
		w.at("2026-12-22 23:01")
		w.want("after an hour", "offline hourly")
		w.at("2026-12-23 07:00")
		w.connect("nightly")
		w.at("2026-12-23 09:00")
		w.want("after nine hours")

		w.at("2026-12-23 22:00")
		w.disconnect("nightly")
		w.at("2026-12-24 10:01")
		w.want("after twelve hours", "offline nightly")
		w.at("2026-12-24 22:00")
		w.want("the one that is never reported")
		w.connect("never")
		w.pass(time.Hour)
		w.want("when that is back")
	})
}

func TestSeveralAtOnce(t *testing.T) {
	inWorld(t, func(w *world) {
		names := w.fleet(5)
		all := strings.Join(names, " ")
		for _, name := range names {
			w.disconnect(name)
		}
		w.pass(11 * time.Minute)
		if m := w.want("all at the same moment", "offline "+all); len(m) == 1 && m[0].URL != "https://hop.example.com/" {
			t.Errorf("%+v", m[0])
		}
		for _, name := range names {
			w.connect(name)
		}
		w.pass(3 * time.Minute)
		w.want("back at the same moment", "recovered "+all)

		for _, name := range names {
			w.disconnect(name)
			w.pass(8 * time.Second)
		}
		w.pass(11 * time.Minute)
		w.want("within a few seconds", "offline "+all)
		for _, name := range names {
			w.connect(name)
			w.pass(8 * time.Second)
		}
		w.pass(3 * time.Minute)
		w.want("back within a few seconds", "recovered "+all)
	})
}

func TestBackForLessThanAMinute(t *testing.T) {
	inWorld(t, func(w *world) {
		w.machine("vendor-a")
		w.at("2026-12-22 10:00")
		w.disconnect("vendor-a")
		w.pass(6 * time.Minute)
		w.connect("vendor-a")
		w.pass(50 * time.Second)
		w.disconnect("vendor-a")
		w.at("2026-12-22 10:11")
		if m := w.want("ten minutes after the first time", "offline vendor-a"); len(m) == 1 && !strings.Contains(m[0].Text, "10:00") {
			t.Errorf("%+v", m[0])
		}
		for range 10 {
			w.connect("vendor-a")
			w.pass(50 * time.Second)
			w.disconnect("vendor-a")
			w.pass(20 * time.Second)
		}
		w.want("while it comes and goes")
		w.connect("vendor-a")
		w.pass(2 * time.Minute)
		w.want("when it is back for good", "recovered vendor-a")

		// A minute and a bit counts, even if it is away again when hop looks.
		w.disconnect("vendor-a")
		w.pass(9 * time.Minute)
		w.connect("vendor-a")
		w.pass(62 * time.Second)
		w.disconnect("vendor-a")
		w.pass(9 * time.Minute)
		w.want("the wait has begun again")
		w.pass(2 * time.Minute)
		w.want("ten minutes after the second time", "offline vendor-a")
	})
}

func TestNeverConnected(t *testing.T) {
	inWorld(t, func(w *world) {
		w.at("2026-12-22 10:00")
		w.confirmed("vendor-a")
		w.pass(9 * time.Minute)
		w.want("nine minutes after it was let in")
		w.pass(2 * time.Minute)
		if m := w.want("ten minutes after it was let in", "offline vendor-a"); len(m) == 1 && m[0].Title != "vendor-a 放行后一直没连上来" {
			t.Errorf("%+v", m[0])
		}
		w.connect("vendor-a")
		w.pass(2 * time.Minute)
		if m := w.want("when it connects", "recovered vendor-a"); len(m) == 1 && m[0].Title != "vendor-a 连上来了" {
			t.Errorf("%+v", m[0])
		}
	})
}

func TestSilentAndOfflineAreTheSameOutage(t *testing.T) {
	inWorld(t, func(w *world) {
		w.machine("ctrl-0")
		w.at("2026-12-22 10:00")
		w.silent("ctrl-0")
		w.pass(4 * time.Minute)
		w.disconnect("ctrl-0")
		w.pass(4 * time.Minute)
		w.silent("ctrl-0")
		w.pass(3 * time.Minute)
		if m := w.want("ten minutes after the first", "offline ctrl-0"); len(m) == 1 && (m[0].Title != "ctrl-0 的登录服务没响应" || !strings.Contains(m[0].Text, "10:00")) {
			t.Errorf("%+v", m[0])
		}
		w.disconnect("ctrl-0")
		w.pass(time.Hour)
		w.connecting("ctrl-0")
		w.pass(5 * time.Minute)
		w.want("while it changes and hop is not sure")
		w.connect("ctrl-0")
		w.pass(2 * time.Minute)
		w.want("when it works", "recovered ctrl-0")
	})
}

func TestRestart(t *testing.T) {
	overDays(t, func(w *world) {
		names := w.fleet(3)
		w.disconnect("m02")
		w.pass(11 * time.Minute)
		w.want("before", "offline m02")
		for range 4 {
			w.down(3*time.Second, 0)
			w.pass(time.Hour)
			w.down(3*time.Second, 25*time.Second)
			w.pass(2 * time.Minute)
		}
		w.want("after eight restarts")
		w.down(3*time.Second, 0, names[2])
		w.pass(9 * time.Minute)
		w.want("within ten minutes after the restart")
		w.pass(2 * time.Minute)
		w.want("the one that has not come back", "offline m03")
	})
}

func TestHopWasDownForTwentyMinutes(t *testing.T) {
	inWorld(t, func(w *world) {
		w.machine("steady")
		w.machine("vendor-a")
		w.at("2026-12-22 10:00")
		w.down(20*time.Minute, 0)
		w.pass(time.Hour)
		w.want("although nobody was connected for that long")

		w.at("2026-12-22 12:00")
		w.disconnect("vendor-a")
		w.pass(5 * time.Minute)
		w.down(20*time.Minute, 0)
		w.pass(4 * time.Minute)
		w.want("nine minutes that count")
		w.pass(2 * time.Minute)
		if m := w.want("eleven minutes that count", "offline vendor-a"); len(m) == 1 && !strings.Contains(m[0].Text, "今天 12:00") {
			t.Errorf("it should tell when that really was: %+v", m[0])
		}

		// It comes back while hop is away: people were told that it is offline.
		w.stop()
		check(t, w.store.MarkAlive(w.ctx, time.Now()))
		w.pass(20 * time.Minute)
		w.start()
		w.pass(5 * time.Second)
		w.connect("vendor-a")
		w.connect("steady")
		w.pass(3 * time.Minute)
		w.want("after hop is back", "recovered vendor-a")
	})
}

// It was about to be reported when hop stopped, and comes back with the others.
func TestNoAlarmBeforeMachinesHadTimeToComeBack(t *testing.T) {
	inWorld(t, func(w *world) {
		w.machine("vendor-a")
		w.phone.breaks(errors.New("broken"))
		w.disconnect("vendor-a")
		w.pass(30 * time.Minute)
		w.phone.breaks(nil)
		w.stop()
		check(t, w.store.MarkAlive(w.ctx, time.Now()))
		w.start()
		w.pass(40 * time.Second)
		w.connect("vendor-a")
		w.pass(time.Hour)
		w.want("nobody was told about it, and it is over")
	})
}

func TestNtfyIsDown(t *testing.T) {
	inWorld(t, func(w *world) {
		w.fleet(3)
		w.phone.breaks(errors.New("ntfy 服务器 10 秒内没有回应"))
		w.at("2026-12-22 12:30")
		for _, name := range []string{"m01", "m02"} {
			w.disconnect(name)
		}
		w.event(store.EventKeyReused, "m03", 0, map[string]any{"ip": "203.0.113.77"})
		w.invited("newcomer")
		w.invited("refused")
		w.at("2026-12-22 13:00")
		if now := w.n.Failing(); now.Since.Format("15:04") != "12:30" || now.Reason != "ntfy 服务器 10 秒内没有回应" || now.Partly {
			t.Errorf("%+v", now)
		}
		w.connect("m01")
		must(w.store.Refuse(w.ctx, w.machines["refused"].id, 0, time.Now()))
		w.pass(5 * time.Minute)
		w.phone.breaks(nil)
		w.pass(11 * time.Minute)
		w.want("only what still needs somebody", "key-reused m03", "offline m02", "pending newcomer")
		if reason := w.n.Failing().Reason; reason != "" {
			t.Errorf("still failing: %s", reason)
		}
		w.connect("m02")
		w.pass(3 * time.Minute)
		w.want("the one that people know of", "recovered m02")
	})
}

// People heard that it was offline, and must hear that it is back, however late.
func TestBackWhileNtfyIsDown(t *testing.T) {
	inWorld(t, func(w *world) {
		w.machine("vendor-a")
		w.disconnect("vendor-a")
		w.pass(11 * time.Minute)
		w.want("before", "offline vendor-a")
		w.phone.breaks(errors.New("broken"))
		w.connect("vendor-a")
		w.pass(time.Hour)
		w.disconnect("vendor-a")
		w.pass(time.Hour)
		w.phone.breaks(nil)
		w.pass(11 * time.Minute)
		w.want("in this order", "recovered vendor-a", "offline vendor-a")
	})
}

func TestTriesAgainLessAndLessOften(t *testing.T) {
	overDays(t, func(w *world) {
		w.machine("vendor-a")
		w.phone.breaks(errors.New("broken"))
		w.event(store.EventKeyReused, "vendor-a", 0, nil)
		w.pass(35 * time.Second)
		if reason := w.n.Failing().Reason; w.phone.tried() != 1 || reason != "" {
			t.Errorf("%d tries, and it already says %q", w.phone.tried(), reason)
		}
		w.pass(24 * time.Hour)
		if reason := w.n.Failing().Reason; w.phone.tried() < 24*5 || w.phone.tried() > 24*6+5 || reason == "" {
			t.Errorf("%d tries in a day, %q", w.phone.tried(), reason)
		}
		// A test that works shows that it is worth trying the rest.
		w.phone.breaks(nil)
		check(t, w.n.Test(w.ctx))
		w.pass(35 * time.Second)
		w.want("after the test", "test", "key-reused vendor-a")
	})
}

func TestTwoTargets(t *testing.T) {
	inWorld(t, func(w *world) {
		hook := &inbox{}
		w.extra = map[string]*inbox{"webhook": hook}
		w.down(time.Second, 0)
		w.machine("vendor-a")
		hook.breaks(errors.New("连不上 webhook 的服务器"))
		w.disconnect("vendor-a")
		w.pass(30 * time.Minute)
		w.want("the one that works", "offline vendor-a")
		if now := w.n.Failing(); now.Reason != "连不上 webhook 的服务器（ntfy 正常）" || !now.Partly {
			t.Errorf("%+v", now)
		}
		w.down(time.Second, 0)
		w.pass(30 * time.Minute)
		w.want("not twice, even after a restart")
		hook.breaks(nil)
		w.pass(11 * time.Minute)
		if got := told(hook.take()); fmt.Sprint(got) != "[offline vendor-a]" {
			t.Errorf("the other one: %q", got)
		}
		hook.breaks(errors.New("broken"))
		w.connect("vendor-a")
		w.pass(3 * time.Minute)
		w.want("the one that works", "recovered vendor-a")
		hook.breaks(nil)
		w.pass(11 * time.Minute)
		if got := told(hook.take()); fmt.Sprint(got) != "[recovered vendor-a]" {
			t.Errorf("the other one: %q", got)
		}
	})
}

func endOf(date string) time.Time {
	return must(time.ParseInLocation(time.DateOnly, date, time.Local)).AddDate(0, 0, 1)
}

func TestExpiresSoon(t *testing.T) {
	overDays(t, func(w *world) {
		w.machine("vendor-a", endOf("2026-12-26"))
		w.machine("vendor-b", endOf("2026-12-28"))
		w.machine("forever")
		w.at("2026-12-23 08:59")
		w.want("a minute too early")
		w.at("2026-12-23 09:01")
		if m := w.want("three days before, in the morning", "expiring vendor-a"); len(m) == 1 && m[0].Title != "vendor-a 3 天后到期" {
			t.Errorf("%+v", m[0])
		}
		w.update("vendor-b", store.MachineUpdate{ExpiresAt: new(endOf("2026-12-24"))})
		w.machine("vendor-c", endOf("2026-12-24"))
		w.at("2026-12-24 12:00")
		w.want("whoever chose tomorrow knows")

		// It is off at nine o'clock.
		w.update("vendor-b", store.MachineUpdate{ExpiresAt: new(endOf("2026-12-28"))})
		w.update("vendor-a", store.MachineUpdate{ExpiresAt: new(time.Time{})})
		w.at("2026-12-24 20:00")
		w.down(24*time.Hour, 0)
		w.pass(time.Minute)
		if m := w.want("after hop was off at that moment", "expiring vendor-b"); len(m) == 1 && m[0].Title != "vendor-b 3 天后到期" {
			t.Errorf("%+v", m[0])
		}
		w.down(time.Second, 0)
		w.at("2026-12-26 09:01")
		w.want("once is enough")
	})
}

// A reminder that could not be sent is of no use after somebody has dealt with it.
func TestExpiryChangedBeforeTheReminderArrived(t *testing.T) {
	overDays(t, func(w *world) {
		w.machine("vendor-a", endOf("2026-12-26"))
		w.phone.breaks(errors.New("broken"))
		w.at("2026-12-23 12:00")
		w.update("vendor-a", store.MachineUpdate{ExpiresAt: new(endOf("2027-12-31"))})
		w.phone.breaks(nil)
		w.at("2026-12-23 15:00")
		w.want("it was extended")
	})
}

func TestEvents(t *testing.T) {
	inWorld(t, func(w *world) {
		w.machine("vendor-a")
		w.pass(time.Minute)
		w.want("enrolled and let in before hop looked")
		w.invited("vendor-b")
		w.pass(6 * time.Second)
		m := w.want("at once", "pending vendor-b")
		if len(m) == 1 && (!strings.Contains(m[0].Text, "203.0.113.9") || !strings.Contains(m[0].Text, "edge-node-02")) {
			t.Errorf("%+v", m[0])
		}

		badKey := func() {
			w.event(store.EventHostKeyChanged, "vendor-a", 0, map[string]any{"fingerprint": "SHA256:x"})
			w.hub.set(w.machines["vendor-a"].id, hub.Status{State: hub.StateOnline, Since: time.Now(), Check: &hub.Check{OK: true, At: time.Now()}})
		}
		for range 5 { // every time that it connects
			badKey()
			w.event(store.EventKeyReused, "vendor-a", 0, map[string]any{"ip": "203.0.113.77"})
			w.pass(4 * time.Hour)
		}
		w.want("once a day", "host-key vendor-a", "key-reused vendor-a")
		w.pass(5 * time.Hour)
		badKey()
		w.event(store.EventKeyReused, "vendor-a", 0, map[string]any{"ip": "203.0.113.77"})
		w.pass(6 * time.Second)
		w.want("the next day", "host-key vendor-a", "key-reused vendor-a")

		// The same name, but another machine.
		must(w.store.Refuse(w.ctx, w.machines["vendor-b"].id, 0, time.Now()))
		w.invited("vendor-b")
		w.pass(6 * time.Second)
		w.want("each time that something enrolls", "pending vendor-b")
	})
}

func TestLogins(t *testing.T) {
	inWorld(t, func(w *world) {
		person := func(name string, key int) int64 {
			p, _, err := w.store.AddPerson(w.ctx, name, testKey(key), "", store.AccessEdit{Role: store.RoleAdmin}, 0, time.Now())
			check(t, err)
			return p.ID
		}
		alice, bob := person("alice", 2001), person("bob", 2002)
		w.machine("vendor-a")
		w.machine("vendor-b")
		w.pass(time.Minute)
		w.want("before anybody logs in")
		login := func(p int64, name string) {
			must(w.store.StartSession(w.ctx, p, w.machines[name].id, "198.51.100.7", time.Now()))
		}
		login(alice, "vendor-a")
		w.pass(6 * time.Second)
		if m := w.want("the first", "login vendor-a"); len(m) == 1 && m[0].Title != "alice 登录了 vendor-a" {
			t.Errorf("%+v", m[0])
		}
		login(alice, "vendor-a")
		login(alice, "vendor-b")
		login(bob, "vendor-a")
		w.pass(6 * time.Second)
		w.want("not the same person on the same machine", "login vendor-a vendor-b")
		w.pass(10 * time.Minute)
		login(alice, "vendor-a")
		w.pass(6 * time.Second)
		w.want("ten minutes later", "login vendor-a")
	})
}

func TestRevokedMachinesAreSilent(t *testing.T) {
	overDays(t, func(w *world) {
		names := w.fleet(4)
		w.machine("m05", endOf("2026-12-26"))
		w.disconnect(names[0])
		w.pass(11 * time.Minute)
		w.want("before", "offline m01")
		w.disconnect(names[1])
		w.pass(5 * time.Minute)
		w.phone.breaks(errors.New("broken"))
		w.event(store.EventKeyReused, names[2], 0, nil)
		w.pass(5 * time.Second)
		for _, name := range append(names, "m05") {
			w.revoke(name)
		}
		w.phone.breaks(nil)
		w.at("2026-12-23 09:30")
		w.want("after all of them were revoked")
		if open := must(w.store.OpenAlerts(w.ctx)); len(open) != 0 {
			t.Errorf("%+v", open)
		}
	})
}

// Nothing is ever sent for what happened while alerts were off.
func TestOffAndOnAgain(t *testing.T) {
	inWorld(t, func(w *world) {
		w.fleet(3)
		w.disconnect("m01")
		w.disconnect("m02")
		w.pass(11 * time.Minute)
		w.want("before", "offline m01 m02")

		w.stop() // this is what hop serve does without --ntfy-url
		check(t, w.store.ForgetAlerts(w.ctx))
		w.invited("newcomer")
		w.event(store.EventKeyReused, "m03", 0, nil)
		w.pass(3 * time.Hour)
		w.connect("m01")
		if left := w.saved(); len(left) != 0 {
			t.Errorf("%+v", left)
		}
		w.start()
		w.pass(9 * time.Minute)
		w.want("what is over, and events of that time")
		w.pass(2 * time.Minute)
		w.want("what is wrong now, counted from the start", "offline m02")
	})
}

func TestOnlyTheKindsThatPeopleWant(t *testing.T) {
	overDays(t, func(w *world) {
		w.config.Kinds = []string{store.AlertPending}
		w.down(time.Second, 0)
		w.machine("vendor-a", endOf("2026-12-26"))
		w.disconnect("vendor-a")
		w.event(store.EventKeyReused, "vendor-a", 0, nil)
		w.at("2026-12-23 12:00")
		w.want("the kinds that are off")
		w.invited("vendor-b")
		w.pass(6 * time.Second)
		w.want("the one that is on", "pending vendor-b")
	})
}

// Alerts have to be deleted some day, and this goes by when they ended.
func TestEveryAlertEnds(t *testing.T) {
	overDays(t, func(w *world) {
		w.machine("vendor-a", endOf("2026-12-26"))
		w.event(store.EventKeyReused, "vendor-a", 0, nil)
		w.disconnect("vendor-a")
		w.invited("vendor-b")
		w.pass(time.Hour)
		w.connect("vendor-a")
		w.at("2026-12-23 10:00")
		if got := told(w.phone.take()); len(got) != 5 {
			t.Errorf("%q", got)
		}
		all := w.saved()
		for _, a := range all {
			if a.SentAt == nil || a.EndedAt == nil {
				t.Errorf("%+v", a)
			}
		}
		if len(all) != 4 || len(must(w.store.OpenAlerts(w.ctx))) != 0 {
			t.Errorf("%+v", all)
		}
	})
}

var seeds = flag.Uint64("seeds", 6, "how many random sequences each property test tries")

// The tests do not run in parallel: SQLite takes one lock for all its memory, so
// they would only wait for each other.
func forSeeds(t *testing.T, n uint64, test func(t *testing.T, seed uint64)) {
	for seed := range n {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			test(t, seed)
		})
	}
}

// outage is a time during which nobody could log in.
type outage struct{ from, to time.Time }

// Machines come and go at random. People hear of an outage exactly if it lasted
// long enough, once, and then that it is over.
func TestAlertsAlternate(t *testing.T) {
	forSeeds(t, *seeds, func(t *testing.T, seed uint64) {
		overDays(t, func(w *world) {
			random := rand.New(rand.NewPCG(seed, 7))
			names := w.fleet(4)
			w.pass(time.Minute)
			begin := time.Now()
			outages := map[string][]outage{}
			var got []Message
			next := map[string]time.Time{}
			for range 300 {
				name := names[random.IntN(len(names))]
				if time.Now().Before(next[name]) {
					w.pass(time.Until(next[name]))
				}
				all := outages[name]
				if w.machines[name].presence != 0 {
					w.disconnect(name)
					// Back for less than a minute was not back.
					if n := len(all); n > 0 && time.Since(all[n-1].to) < time.Minute {
						all[n-1].to = time.Time{}
					} else {
						outages[name] = append(all, outage{from: time.Now()})
					}
				} else {
					w.connect(name)
					all[len(all)-1].to = time.Now()
				}
				lasts := []time.Duration{40 * time.Second, 5 * time.Minute, 20 * time.Minute, time.Hour}[random.IntN(4)]
				next[name] = time.Now().Add(time.Second + time.Duration(random.Int64N(int64(lasts))))
				w.pass(time.Duration(random.Int64N(int64(2 * time.Minute))))
				got = append(got, w.phone.take()...)
			}
			for _, name := range names {
				if w.machines[name].presence == 0 {
					w.connect(name)
					outages[name][len(outages[name])-1].to = time.Now()
				}
			}
			w.pass(10 * time.Minute)
			got = append(got, w.phone.take()...)

			for _, name := range names {
				w.wantAlternating(name, got, outages[name])
			}
			if t.Failed() {
				t.Fatalf("seed %d, from %s", seed, begin)
			}
		})
	})
}

func (w *world) wantAlternating(name string, got []Message, outages []outage) {
	w.t.Helper()
	// hop looks every 30 seconds, waits up to a minute for others to tell about in
	// the same message, and not while the machine is back for a moment.
	const late = 2*time.Minute + 31*time.Second
	var about []Message
	for _, m := range got {
		if strings.Contains(strings.Join(m.Machines, " "), name) && m.Kind != "pending" {
			about = append(about, m)
		}
	}
	for i, m := range about {
		if want := []string{"offline", "recovered"}[i%2]; m.Kind != want {
			w.t.Fatalf("%s: message %d is %s, want %s", name, i, m.Kind, want)
		}
	}
	for _, o := range outages {
		lasted := o.to.Sub(o.from)
		toldOf := len(about) > 0 && about[0].At.Before(o.to)
		if lasted < 10*time.Minute && toldOf {
			w.t.Fatalf("%s was away for only %s from %s, and people were told", name, lasted, o.from)
		}
		if lasted < 10*time.Minute+late && !toldOf { // or it was just about to
			continue
		}
		if len(about) < 2 {
			w.t.Fatalf("%s was away for %s from %s, and nobody was told", name, lasted, o.from)
		}
		if told := about[0].At.Sub(o.from); told < 10*time.Minute || told > 10*time.Minute+late {
			w.t.Fatalf("%s: people were told %s after %s", name, told, o.from)
		}
		if back := about[1].At.Sub(o.to); back < time.Minute || back > late {
			w.t.Fatalf("%s: people were told %s after it was back at %s", name, back, o.to)
		}
		about = about[2:]
	}
	if len(about) != 0 {
		w.t.Fatalf("%s: %d messages about nothing", name, len(about))
	}
}

// The same, and hop is stopped or killed, or cannot send, at random. What people
// hear about a machine still alternates, and ends with what is true.
func TestAlertsAlternateWhateverHappensToHop(t *testing.T) {
	forSeeds(t, *seeds, func(t *testing.T, seed uint64) {
		overDays(t, func(w *world) {
			random := rand.New(rand.NewPCG(seed, 8))
			names := w.fleet(4)
			w.pass(time.Minute)
			var got []Message
			for range 200 {
				name := names[random.IntN(len(names))]
				switch what := random.IntN(20); {
				case what == 0:
					w.down(time.Duration(random.Int64N(int64(40*time.Minute))), 0)
				case what == 1:
					w.down(time.Duration(random.Int64N(int64(time.Minute))), time.Duration(random.Int64N(int64(30*time.Second))))
				case what < 4:
					w.phone.breaks(errors.New("broken"))
				case what < 8:
					w.phone.breaks(nil)
				case w.machines[name].presence == 0:
					w.connect(name)
				case what < 12:
					w.silent(name)
				default:
					w.disconnect(name)
				}
				w.pass(time.Duration(random.Int64N(int64(8 * time.Minute))))
				got = append(got, w.phone.take()...)
			}
			w.phone.breaks(nil)
			w.pass(time.Hour)
			got = append(got, w.phone.take()...)
			last := map[string]string{}
			for _, m := range got {
				if m.Kind != "offline" && m.Kind != "recovered" {
					continue
				}
				for _, name := range m.Machines {
					if before := last[name]; before == m.Kind || before == "" && m.Kind == "recovered" {
						t.Fatalf("seed %d: %s is %s after %q", seed, name, m.Kind, before)
					}
					last[name] = m.Kind
				}
			}
			for _, name := range names {
				up := w.hub.Status(w.machines[name].id).State == hub.StateOnline
				if up != (last[name] != "offline") {
					t.Errorf("seed %d: %s is connected: %t, and the last that people heard was %q", seed, name, up, last[name])
				}
			}
		})
	})
}
