package text

import (
	"testing"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// Who has run the script is up to Startup. The login user alone does not tell:
// root can set a machine up for another one.
func TestWhoHasSetItUp(t *testing.T) {
	const byDeploy = "这台机器是用 deploy 接入的，放行后以 deploy 登录，不能以 root 登录。"
	const byHand = "没有，重启后要有人在机器上启动一次"
	for _, c := range []struct {
		user, startup      string
		onlyAs, startsByIt string
		run                string
	}{
		{"root", "", "", "", "在机器上用 root 执行"},
		{"deploy", "", "", "", "在机器上用 root 执行"},
		{"deploy", store.StartupService, byDeploy, "", "在机器上用 deploy 执行"},
		{"deploy", store.StartupCron, byDeploy, "", "在机器上用 deploy 执行"},
		{"deploy", store.StartupManual, byDeploy, byHand, "在机器上用 deploy 执行"},
		{"root", store.StartupCron, "", "", "在机器上用 root 执行"},
		{"root", store.StartupManual, "", byHand, "在机器上用 root 执行"},
	} {
		m := ops.Machine{Machine: store.Machine{Status: store.StatusPending, LoginUser: c.user, Startup: c.startup}, State: ops.StatePending}
		onlyAs := ""
		if s := OnlyAs(m); s != nil {
			onlyAs = s.String()
		}
		if got := Autostart(m); onlyAs != c.onlyAs || got != c.startsByIt || RunAs(m.ScriptUser()) != c.run {
			t.Errorf("%s, %q: %q, %q, %q", c.user, c.startup, onlyAs, got, RunAs(m.ScriptUser()))
		}
		m.Status, m.State = store.StatusRevoked, ops.StateRevoked
		if got := Autostart(m); got != "" {
			t.Errorf("a revoked machine: %q", got)
		}
	}
}
