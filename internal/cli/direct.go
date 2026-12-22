package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/text"
)

// add is for machines that hop connects to. invite is for the others.
func (c *CLI) add(ctx context.Context, in call) (result, error) {
	name, address := in.args[0], in.args[1]
	options := ops.InviteOptions{Settings: settings(in.parsed), User: in.value("user")}
	command, err := ops.AddCommandFor(name, address, options)
	if err != nil { // no need to wait for the keys
		return result{}, err
	}
	if in.has("group") || in.has("until") || in.has("note") {
		command += "\n其他选项照旧接在后面"
	}
	keys, err := readKey(ctx, in.Request, expected{
		name:  "主机公钥",
		most:  ops.MaxHostKeyText,
		tty:   "主机公钥要用管道传进来，不要用 ssh -t：\n  " + command,
		still: "正在等主机公钥。如果没有用管道传进来，按 Ctrl-C 停下，换成这条命令：\n  " + command + "\n",
	})
	if err != nil {
		return result{}, err
	}
	m, err := c.ops.AddDirect(ctx, in.PersonID, name, address, keys, options)
	var bad *ops.InputError
	if errors.As(err, &bad) && bad.Field == ops.FieldHostKey {
		return result{}, &hostKeyError{err, command}
	}
	if err != nil {
		return result{}, err
	}
	now := time.Now()
	t := "已加入 " + m.Name + "。" + text.Added(m.Machine, now) + "\n" + paragraph(adviceForDirect(m.Machine))
	t += fmt.Sprintf(`
登录命令：

  %s

先取回它的主机密钥，第一次登录就不会提示无法确认主机真实性：

  ssh hop known-hosts > ~/.ssh/known_hosts.hop

`, m.LoginCommand())
	return result{text: t + summary(m.Machine) + whoMayLogIn(m.Machine, m.Access.Now) + keysText(m.Access, needKeys(text.People(m.Access.Now)), nil)}, nil
}

// hostKeyError is something wrong with the host keys on stdin, with the command that
// gets the right ones.
type hostKeyError struct {
	error
	command string
}

func (e *hostKeyError) Unwrap() error { return e.error }

func adviceForDirect(m ops.Machine) string {
	again := ops.AddCommand(m.Name, m.LoginUser, m.Address)
	check := "\n  ssh hop check " + m.Name
	advice := text.AdviceForDirect(m)
	switch {
	case m.State == ops.StateRevoked:
		return "hop 不再连接它。要重新加入：\n  " + again
	case m.HostKeyChanged():
		return strings.TrimSuffix(advice, "。") + "：\n  ssh hop revoke " + m.Name + "\n  " + again
	case m.JustMissed():
		return advice
	case m.State == ops.StateUnresponsive && m.TurnedAway() == "":
		return advice + "\n修好后直接登录就行，或者立刻检查一次：" + check
	case m.State == ops.StateOffline:
		return advice + "\n有人登录，或者执行下面这条命令，hop 都会马上再连一次，连得上就当场恢复：" + check +
			"\n机器换了地址，就改过来：\n  ssh hop set " + m.Name + " --address 新地址"
	}
	return advice
}

func revokedDirect(was ops.EndedMachine) string {
	effect := "hop 不再连接它"
	if n := len(was.Logins); n > 0 {
		effect = fmt.Sprintf("%d 个正在进行的登录已断开，%s", n, effect)
	}
	return strings.Join([]string{
		"已吊销 " + was.Name + "：" + effect + "。",
		text.StillReachable,
		"不想让他们再登录，就在机器的 authorized_keys 里删掉注释以 hop: 开头的行。",
		"要重新加入：",
		"  " + ops.AddCommand(was.Name, was.LoginUser, was.Address),
	}, "\n") + "\n" + grantsGone(was)
}

// directHint is statusHint for a machine that hop connects to.
func directHint(e *ops.StatusError) string {
	switch {
	case e.Status == string(ops.StateRevoked):
		return "要重新加入：" + ops.AddCommand(e.Machine, e.User, e.Address)
	case e.Action == ops.ActionInvite, e.Action == ops.ActionAdd:
		return "请换一个名字。不再用那一台了，就先吊销它：ssh hop revoke " + e.Machine
	case e.Action == ops.ActionRefuse:
		return "不再用它了，就吊销：ssh hop revoke " + e.Machine
	}
	return ""
}
