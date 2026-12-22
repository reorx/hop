package cli

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// fakeAlerts sends nothing; the test decides how it is going.
type fakeAlerts struct {
	err    error
	since  time.Time
	reason string
	tests  int
}

func (f *fakeAlerts) Test(context.Context) error { f.tests++; return f.err }
func (f *fakeAlerts) Failing() ops.AlertTrouble {
	return ops.AlertTrouble{Since: f.since, Reason: f.reason}
}
func (f *fakeAlerts) OfflineAfter() time.Duration { return 10 * time.Minute }

func TestGoldenNotify(t *testing.T) {
	inScene(t, func(s *scene) {
		s.everyday()
		s.say("notify test") // nothing is configured

		alerts := &fakeAlerts{}
		s.ops.UseAlerts(alerts)
		s.say("notify test")
		alerts.err = errors.New("ntfy 服务器 10 秒内没有回应")
		s.say("notify test")
		if alerts.tests != 2 {
			t.Errorf("%d tests were sent, want 2", alerts.tests)
		}
		s.say("notify")
		s.say("notify me")

		alerts.since, alerts.reason = s.at("2026-12-22 15:10").Add(-150*time.Minute), "ntfy 服务器 10 秒内没有回应"
		s.say("ls")
		s.at("2026-12-25 09:00")
		s.say("ls")
		s.golden("notify")
	})
}

func TestMembersAreNotToldAboutAlerts(t *testing.T) {
	inScene(t, func(s *scene) {
		s.team()
		alerts := &fakeAlerts{since: time.Now(), reason: "ntfy 服务器 10 秒内没有回应"}
		s.ops.UseAlerts(alerts)
		carol := must(s.store.PersonByName(s.ctx, "carol"))
		if carol.Role != store.RoleMember {
			t.Fatal("carol should be a member")
		}
		for _, line := range []string{"", "ls", "ls --json", "notify test", "notify"} {
			if _, out, errOut := s.runAs(carol.ID, "carol", line, ""); strings.Contains(out+errOut, "ntfy") || strings.Contains(out+errOut, "发不出去") {
				t.Errorf("%q: %s%s", line, out, errOut)
			}
		}
		if alerts.tests != 0 {
			t.Error("a member has sent a test")
		}
	})
}
