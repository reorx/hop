package text

import (
	"time"

	"github.com/reorx/hop/internal/ops"
)

// What is said here is only about machines that hop connects to.

const justMissed = "hop 刚才没能连上它，30 秒后再试一次，还是连不上就显示离线。"

// Address says where such a machine is.
func Address(m ops.Machine) string { return ops.ShortAddress(m.Address) + "，由 hop 直接连接" }

// Checked is the time of the latest check, and how often there is one.
func Checked(m ops.Machine, now time.Time) string {
	return When(m.Check.At, now) + "，" + NextCheck(m)
}

// NextCheck is how often such a machine is checked, or when it is checked again.
func NextCheck(m ops.Machine) string {
	switch {
	case m.JustMissed():
		return "30 秒后再试一次"
	case m.State == ops.StateOnline:
		return "每 5 分钟一次"
	}
	return "每 1 分钟一次"
}

// Added is what adding a machine has come to.
func Added(m ops.Machine, now time.Time) string {
	switch {
	case m.JustMissed():
		return "主机公钥一致，但之后再连就没能连上。"
	case m.State != ops.StateOnline:
		return "主机公钥一致，但现在登录不了：" + State(m, now) + "。"
	}
	return "hop 连上了它，主机公钥一致。"
}

// AdviceForDirect tells administrators what the state of such a machine means, or
// is "" if all is well. Which command or button helps is up to the caller.
func AdviceForDirect(m ops.Machine) string {
	switch {
	case m.HostKeyChanged():
		return "主机密钥和加入时不同，先不要登录。机器重装过系统或换过，就会这样；也可能是有人冒充。\n先问清楚。确实重装过，就吊销它，再用同一个名字重新加入。"
	case m.JustMissed():
		return justMissed
	case m.State == ops.StateUnresponsive && m.TurnedAway() != "":
		return "有人短时间内多次登录失败，这台机器的 sshd 暂时拒绝所有经 hop 的登录，最长 10 分钟后自动恢复，不用处理。"
	case m.State == ops.StateUnresponsive:
		return "hop 能访问到这台机器，但机器上的 sshd 没有回应，所以登录不了。请能接触到机器的人检查 sshd 是否在运行，防火墙有没有拒绝 hop。"
	case m.State == ops.StateOffline:
		return "hop 连不上 " + ops.ShortAddress(m.Address) + "。可能是机器关机、断网，或者防火墙不让 hop 访问这个端口。"
	}
	return ""
}

// StillReachable is what revoking such a machine does not change.
const StillReachable = "吊销只管经过 hop 的登录。机器上还留着大家的公钥，能直接访问到它的人仍然可以登录。"
