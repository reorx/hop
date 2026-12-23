package text

import (
	"github.com/reorx/hop/internal/ops"
)

// What is said here is about setting up a machine that connects to hop: who does it,
// and how it starts. Whether it was root is up to ops.Machine.ScriptUser, never to the
// login user.

// Stressed is a sentence with a part that stands out where there is bold type.
type Stressed struct{ Before, Stress, After string }

func (s Stressed) String() string { return s.Before + s.Stress + s.After }

// AnybodyCan goes with an invite command for root.
const AnybodyCan = "对方没有 root 权限也能执行，屏幕上会问要不要改用自己的用户接入。"

// RunAs says where to run a command, and as whom.
func RunAs(user string) string { return "在机器上用 " + user + " 执行" }

// OnlyAs says who can log in to a machine that somebody has set up without root, or
// is nil.
func OnlyAs(m ops.Machine) *Stressed {
	if !m.WithoutRoot() {
		return nil
	}
	return &Stressed{"这台机器是用 " + m.LoginUser + " 接入的，放行后以 ", m.LoginUser, " 登录，不能以 root 登录。"}
}

// Autostart is about a machine that does not connect by itself after a restart, or "".
func Autostart(m ops.Machine) string {
	if !m.StartedByHand() || m.State == ops.StateRevoked {
		return ""
	}
	return "没有，重启后要有人在机器上启动一次"
}

// MayBeOff is why a machine may be offline.
const MayBeOff = "可能是关机、断网，或者机器访问不了 hop。"

// StillOffline goes before the command that tells why a machine is offline which is
// started by hand.
const StillOffline = "没有重启过，或者启动了还是离线，用下面的命令查原因"

// StartAgain goes before ops.StartCommand.
var StartAgain = Stressed{"这台机器设不了开机自启。它", "重启过", "的话，请能操作它的人启动一次，不用重新接入"}
