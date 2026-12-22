package text

import (
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

func TestTextsAboutDirectMachines(t *testing.T) {
	now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.Local)
	machine := func(state ops.State, c hub.Check) ops.Machine {
		c.At = now.Add(-time.Minute)
		return ops.Machine{Machine: store.Machine{Name: "web-1", Mode: store.ModeDirect, Address: "192.0.2.31:22"}, State: state, Check: &c}
	}
	ok := hub.Check{OK: true, HostKeyOK: true}
	missed := hub.Check{OK: true, HostKeyOK: true, Unreachable: true}
	for name, c := range map[string]struct {
		m                      ops.Machine
		checked, added, advice string
	}{
		"online":      {machine(ops.StateOnline, ok), "今天 14:59，每 5 分钟一次", "hop 连上了它，主机公钥一致。", ""},
		"missed":      {machine(ops.StateOnline, missed), "今天 14:59，30 秒后再试一次", "主机公钥一致，但之后再连就没能连上。", "30 秒后再试一次"},
		"first":       {machine(ops.StateConnecting, hub.Check{Unreachable: true}), "今天 14:59，30 秒后再试一次", "主机公钥一致，但之后再连就没能连上。", "30 秒后再试一次"},
		"no sshd":     {machine(ops.StateUnresponsive, hub.Check{}), "今天 14:59，每 1 分钟一次", "主机公钥一致，但现在登录不了：登录服务没响应。", "检查 sshd 是否在运行"},
		"turned away": {machine(ops.StateUnresponsive, hub.Check{Refused: "Not allowed at this time"}), "今天 14:59，每 1 分钟一次", "主机公钥一致，但现在登录不了：暂时拒绝登录。", "不用处理"},
		"checking":    {machine(ops.StateConnecting, hub.Check{}), "今天 14:59，每 1 分钟一次", "主机公钥一致，但现在登录不了：正在检查。", ""},
		"offline":     {machine(ops.StateOffline, hub.Check{Unreachable: true}), "今天 14:59，每 1 分钟一次", "主机公钥一致，但现在登录不了：离线。", "hop 连不上 192.0.2.31。"},
		"other key":   {machine(ops.StateOnline, hub.Check{OK: true}), "今天 14:59，每 5 分钟一次", "hop 连上了它，主机公钥一致。", "主机密钥和加入时不同"},
	} {
		if got := Checked(c.m, now); got != c.checked {
			t.Errorf("%s: %s", name, got)
		}
		if got := Added(c.m, now); got != c.added {
			t.Errorf("%s: %s", name, got)
		}
		if got := AdviceForDirect(c.m); !strings.Contains(got, c.advice) || (got == "") != (c.advice == "") || strings.Contains(got, "ssh hop") {
			t.Errorf("%s: %s", name, got)
		}
	}
	if got := Address(machine(ops.StateOnline, ok)); got != "192.0.2.31，由 hop 直接连接" {
		t.Error(got)
	}
}

func TestGrantsGone(t *testing.T) {
	granted := func(mode string, people ...string) ops.EndedMachine {
		return ops.EndedMachine{Machine: ops.Machine{Machine: store.Machine{Mode: mode}}, Granted: people}
	}
	for _, c := range []struct {
		m    ops.EndedMachine
		want string
	}{
		{granted(store.ModeDirect), ""},
		{granted(store.ModeDirect, "bob", "carol"), "单独开放给 bob、carol 的授权也去掉了，用同一个名字重新加入后要再开放。"},
		{granted("dial_in", "bob"), "单独开放给 bob 的授权也去掉了，用同一个名字重新接入后要再开放。"},
	} {
		if got := GrantsGone(c.m); got != c.want {
			t.Errorf("got %s, want %s", got, c.want)
		}
	}
}
