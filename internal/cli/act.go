package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
	"github.com/reorx/hop/internal/text"
)

// settings reads the flags that invite and set share.
func settings(p parsed) ops.Settings {
	return ops.Settings{Group: unless(p.value("group"), none), Until: unless(p.value("until"), "never"), Note: p.value("note"),
		Address: p.value("address"), AlertAfter: p.value("alert-after")}
}

// unless turns the word that stands for nothing into nothing.
func unless(value *string, nothing string) *string {
	if value != nil && *value == nothing {
		return new("")
	}
	return value
}

func (c *CLI) invite(ctx context.Context, in call) (result, error) {
	invitation, err := c.ops.Invite(ctx, in.PersonID, in.args[0], ops.InviteOptions{Settings: settings(in.parsed), User: in.value("user")})
	if err != nil {
		return result{}, err
	}
	m := invitation.Machine
	begin, anybody := "请对方"+text.RunAs(m.LoginUser)+"这条命令，不需要 root 权限。", ""
	if m.LoginUser == "root" {
		begin, anybody = "请对方"+text.RunAs(m.LoginUser)+"这条命令，", text.AnybodyCan+"\n\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, `%s24 小时内有效，只能用一次：

  %s

%s执行完，机器屏幕上会显示核对码。请对方把它发给你，然后执行：

  ssh hop confirm %s 核对码

`, begin, invitation.Command, anybody, m.Name)
	if invitation.Replaced {
		fmt.Fprintf(&b, "之前给 %s 的接入命令已经作废。没写的选项沿用上次的。\n", m.Name)
	}
	b.WriteString(summary(m) + whoMayLogIn(m, invitation.Access.Now))
	return result{text: b.String()}, nil
}

// summary repeats the settings of an invitation, so that a slip shows at once.
func summary(m ops.Machine) string {
	rows := [][]string{{"名字", m.Name}, {"登录用户", m.LoginUser}, {"到期", "一直有效"}}
	if m.ExpiresAt != nil {
		rows[2][1] = ops.LastDay(*m.ExpiresAt) + " 结束时自动吊销"
	}
	if m.Group != "" {
		rows = append(rows, []string{"分组", m.Group})
	}
	if strings.TrimSpace(m.Note) != "" {
		rows = append(rows, []string{"备注", ops.OneLine(m.Note)})
	}
	return text.Table(rows, nil)
}

// whoMayLogIn is a line about everybody who may log in to a machine.
func whoMayLogIn(m ops.Machine, now []ops.PersonMachine) string {
	begin := "现在能登录 " + m.Name + " 的人："
	if m.State == ops.StateInvited {
		begin = "接入后能登录的人："
	}
	return begin + strings.Join(text.WhoMayLogIn(now), "，") + "。\n"
}

func (c *CLI) confirm(ctx context.Context, in call) (result, error) {
	name := in.args[0]
	m, err := c.ops.Confirm(ctx, in.PersonID, name, strings.Join(in.args[1:], " "))
	if errors.Is(err, ops.ErrCodeMismatch) {
		if m, findErr := c.ops.Machine(ctx, in.PersonID, name); findErr == nil {
			name = m.Name
		}
		return result{}, &mismatchError{name, err}
	}
	if err != nil {
		return result{}, err
	}
	return result{text: fmt.Sprintf(`核对通过，已放行 %s。约 10 秒后它会自动连上，之后就能登录：

  %s

先取回它的主机密钥，第一次登录就不会提示无法确认主机真实性：

  ssh hop known-hosts > ~/.ssh/known_hosts.hop

能登录 %s 的人：%s。
`, m.Name, m.LoginCommand(), m.Name, strings.Join(text.WhoMayLogIn(m.Access.Now), "，"))}, nil
}

func (c *CLI) refuse(ctx context.Context, in call) (result, error) {
	m, err := c.ops.Refuse(ctx, in.PersonID, in.args[0])
	if err != nil {
		return result{}, err
	}
	return result{text: fmt.Sprintf("已拒绝 %s，这台机器的密钥永久作废。\n要接入正确的机器，重新生成一条接入命令：ssh hop invite %s\n", m.Name, m.Name) + grantsGone(m)}, nil
}

// grantsGone is a line about what else ended with a machine, or "".
func grantsGone(m ops.EndedMachine) string {
	if t := text.GrantsGone(m); t != "" {
		return t + "\n"
	}
	return ""
}

func (c *CLI) set(ctx context.Context, in call) (result, error) {
	if len(in.flags) == 0 {
		return result{}, misuse("没有写要改什么")
	}
	m, changed, err := c.ops.Update(ctx, in.PersonID, in.args[0], settings(in.parsed))
	if err != nil {
		return result{}, err
	}
	if changed == (store.MachineUpdate{}) {
		return result{text: "没有改动，" + m.Name + " 原来就是这样。\n"}, nil
	}
	t := "已修改 " + m.Name + "：" + text.Changes(changed) + "。\n"
	if changed.Address != nil {
		t += "hop 已经连上新的地址，主机公钥和加入时一样。正在进行的登录不受影响。\n"
	}
	if changed.AlertAfter != nil && *changed.AlertAfter >= 0 && c.ops.OfflineAfter() == 0 {
		t += "hop 现在没有开启离线的通知，开启之后这个设置才有用。\n"
	}
	if changed.Group != nil {
		t += whoMayLogIn(m.Machine, m.Access.Now) + lossText(m.Access) + keysText(m.Access, needKeys(text.People(m.Access.Gained)), text.People(m.Access.Lost))
	}
	return result{text: t}, nil
}

func (c *CLI) kick(ctx context.Context, in call) (result, error) {
	n, err := c.ops.Kick(ctx, in.PersonID, in.args[0])
	if err != nil {
		return result{}, err
	}
	m, err := c.ops.Machine(ctx, in.PersonID, in.args[0])
	if err != nil {
		return result{}, err
	}
	if n == 0 {
		return result{text: "现在没有人登录 " + m.Name + "，没有断开任何登录。\n"}, nil
	}
	still := "机器仍然连着，可以重新登录。"
	if m.Direct() {
		still = "机器没有受影响，可以重新登录。"
	}
	return result{text: fmt.Sprintf("已断开 %s 上的 %d 个登录。%s\n", m.Name, n, still)}, nil
}

func (c *CLI) revoke(ctx context.Context, in call) (result, error) {
	was, err := c.ops.Revoke(ctx, in.PersonID, in.args[0])
	if err != nil {
		return result{}, err
	}
	if was.State == ops.StateInvited {
		return result{text: fmt.Sprintf("已作废 %s 的接入命令。\n", was.Name) + grantsGone(was)}, nil
	}
	if was.Direct() {
		return result{text: revokedDirect(was)}, nil
	}
	effect := "它的密钥永久作废"
	switch {
	case len(was.Logins) > 0:
		effect = fmt.Sprintf("机器和 %d 个正在进行的登录都已断开，%s", len(was.Logins), effect)
	case was.Active() && was.State != ops.StateOffline:
		effect = "机器已断开，" + effect
	}
	return result{text: fmt.Sprintf("已吊销 %s：%s。\n要重新接入，生成一条新的接入命令：ssh hop invite %s\n", was.Name, effect, was.Name) + grantsGone(was)}, nil
}

func (c *CLI) check(ctx context.Context, in call) (result, error) {
	m, err := c.ops.Check(ctx, in.PersonID, in.args[0])
	if err != nil {
		return result{}, err
	}
	now := time.Now()
	var t string
	switch {
	case m.JustMissed():
		t = m.Name + " 现在登录不了。\n"
	case m.State == ops.StateOffline && m.Direct():
		t = m.Name + " 现在登录不了：" + text.State(m, now) + "，" + text.Since(m, now) + "。\n"
	case m.State == ops.StateOnline:
		t = m.Name + " 可以登录，登录服务正常。\n"
	case m.State == ops.StateOffline:
		t = m.Name + " 没有连上来，没法检查：" + text.State(m, now) + "，" + text.Since(m, now) + "。\n"
	default:
		t = m.Name + " " + text.State(m, now) + "。\n"
	}
	if in.member {
		return result{text: t + paragraph(text.AdviceForMembers(m))}, nil
	}
	return result{text: t + paragraph(c.advice(m, now))}, nil
}
