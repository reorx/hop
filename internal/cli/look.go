package cli

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
	"github.com/reorx/hop/internal/text"
)

// overview is ls with the help below it.
func (c *CLI) overview(ctx context.Context, in call) (result, error) {
	out, err := c.list(ctx, in)
	out.text += "\n" + helpText(in.member)
	return out, err
}

func (c *CLI) list(ctx context.Context, in call) (result, error) {
	machines, err := c.ops.Machines(ctx, in.PersonID, true)
	if err != nil {
		return result{}, err
	}
	shown := machines
	if !in.has("all") {
		shown = slices.DeleteFunc(slices.Clone(machines), func(m ops.Machine) bool { return m.State == ops.StateRevoked })
	}
	list := []jsonMachine{}
	for _, m := range shown {
		list = append(list, machineToJSON(m))
	}
	out := result{json: map[string]any{"machines": list}, text: machineTable(shown, time.Now(), in.member)}
	switch {
	case len(shown) == 0 && in.member:
		title, about := text.NothingGranted(in.Person)
		out.text = title + "。\n" + about + "开放之后，执行 ssh hop ls 就能看到。\n"
	case len(shown) == 0:
		out.text = noMachines(len(machines))
	}
	if !in.member {
		failing, err := c.alertsFailing(ctx, in)
		if err != nil {
			return result{}, err
		}
		out.text += failing
	}
	return out, nil
}

func noMachines(revoked int) string {
	begin := "还没有机器。接入第一台："
	if revoked > 0 {
		begin = fmt.Sprintf("没有机器。已吊销的有 %d 台，查看它们：ssh hop ls --all\n\n接入一台：", revoked)
	}
	return begin + `
1. 给它起个名字，以后用来登录，例如 vendor-a。执行 ssh hop invite vendor-a，得到一条接入命令。
2. 请能操作那台机器的人执行，再把屏幕上的核对码发给你。
3. 执行 ssh hop confirm vendor-a 核对码。约 10 秒后就能登录：ssh vendor-a.hop

hop 能直接访问到的机器更简单，不用在机器上执行命令。查看用法：ssh hop help add
`
}

const none = "-"

// tableWidths keep the columns in place while the states change.
var tableWidths = []int{9, 15, 18}

func machineTable(machines []ops.Machine, now time.Time, member bool) string {
	rows := [][]string{{"名字", "状态", "时间", "登录中", "到期"}}
	if member {
		rows[0][3] = "你的登录" // they are not told about others
	}
	otherUsers := slices.ContainsFunc(machines, func(m ops.Machine) bool { return m.LoginUser != "root" })
	if otherUsers {
		rows[0] = append(rows[0], "登录用户")
	}
	var changedKeys []ops.Machine
	for _, m := range machines {
		logins, until := none, none
		if m.Active() && m.State != ops.StateOffline {
			logins = strconv.Itoa(len(m.Logins))
		}
		if m.ExpiresAt != nil && m.State != ops.StateRevoked {
			until = ops.LastDay(*m.ExpiresAt)
		}
		row := []string{m.Name, text.State(m, now), text.Since(m, now), logins, until}
		if otherUsers {
			row = append(row, m.LoginUser)
		}
		rows = append(rows, row)
		if m.HostKeyChanged() {
			changedKeys = append(changedKeys, m)
		}
	}
	out := text.Table(rows, tableWidths)
	for _, m := range changedKeys {
		since := "接入时"
		if m.Direct() {
			since = "加入时"
		}
		out += fmt.Sprintf("\n注意：%s 的主机密钥和%s不同，先不要登录。查看说明：ssh hop show %s\n", m.Name, since, m.Name)
	}
	return out
}

const recentEvents = 10

func (c *CLI) show(ctx context.Context, in call) (result, error) {
	m, err := c.ops.Machine(ctx, in.PersonID, in.args[0])
	if err != nil {
		return result{}, err
	}
	now := time.Now()
	if in.member {
		t := m.Name + "\n\n" + text.Table(c.details(m, nil, now, true), nil) + paragraph(text.AdviceForMembers(m))
		return result{text: t, json: jsonShow{Machine: machineToJSON(m)}}, nil
	}
	access, err := c.ops.WhoMayLogin(ctx, in.PersonID, m.ID)
	if err != nil {
		return result{}, err
	}
	events, err := c.ops.Events(ctx, in.PersonID, store.EventFilter{MachineID: m.ID, Limit: recentEvents})
	if err != nil {
		return result{}, err
	}
	slices.Reverse(events)
	t := m.Name + "\n\n" + text.Table(c.details(m, access, now, false), nil) + paragraph(c.advice(m, now))
	if len(events) > 0 {
		t += "\n最近的记录\n" + eventTable(events, now, false)
	}
	return result{text: t, json: jsonShow{machineToJSON(m), accessToJSON(access), eventsToJSON(events)}}, nil
}

// paragraph is t below what comes before it, or "" if it is empty.
func paragraph(t string) string {
	if t == "" {
		return ""
	}
	return "\n" + t + "\n"
}

func (c *CLI) details(m ops.Machine, access []ops.PersonMachine, now time.Time, member bool) [][]string {
	var rows [][]string
	add := func(name, value string) {
		if value = ops.OneLine(value); strings.TrimSpace(value) != "" {
			rows = append(rows, []string{name, value})
		}
	}
	if m.State == ops.StateRevoked {
		add("状态", text.State(m, now)+"，"+text.When(m.Since, now)+revokeReasons[m.RevokeReason])
	} else {
		add("状态", text.State(m, now)+"，"+text.Since(m, now))
	}
	if m.State == ops.StateOnline && !m.HostKeyChanged() {
		add("登录命令", m.LoginCommand())
	}
	list := func(name string, lines []string) {
		for _, line := range lines {
			rows = append(rows, []string{name, line})
			name = " " // the same one goes on
		}
	}
	var logins []string
	for _, l := range m.Logins {
		logins = append(logins, l.Person+"，"+text.When(l.StartedAt, now)+" 起")
	}
	list("正在登录", logins)
	switch {
	case m.Check != nil && m.Direct():
		add("上次检查", text.Checked(m, now))
	case m.Check != nil:
		add("上次检查", text.When(m.Check.At, now))
	}
	add("分组", m.Group)
	list("谁能登录", text.WhoMayLogIn(access))
	if m.ExpiresAt != nil && m.State != ops.StateRevoked {
		add("到期", ops.LastDay(*m.ExpiresAt)+" 结束时自动吊销")
	}
	if m.AlertAfter != nil && c.ops.OfflineAfter() > 0 {
		add("通知", text.AlertAfter(*m.AlertAfter))
	} else if m.AlertAfter != nil {
		add("通知", text.AlertAfter(*m.AlertAfter)+"，但 hop 现在没有开启离线的通知")
	}
	add("备注", m.Note)
	if m.Address != "" { // members are not told
		add("地址", text.Address(m))
	}
	add("登录用户", m.LoginUser)
	add("系统", strings.Trim(m.OS+"，"+m.Arch, "，"))
	add("主机名", m.Hostname)
	add("来源地址", m.IP)
	if !member {
		add("开机自启", text.Autostart(m))
	}
	switch {
	case m.EnrolledAt != nil && m.Direct():
		add("加入时间", text.When(*m.EnrolledAt, now))
	case m.EnrolledAt != nil:
		add("接入时间", text.When(*m.EnrolledAt, now))
	}
	return rows
}

var revokeReasons = map[string]string{
	store.RevokeManual:  "",
	store.RevokeRefused: "，核对时被拒绝",
	store.RevokeExpired: "，因为到期",
}

// advice tells what the state means and what helps, or is "" if all is well.
func (c *CLI) advice(m ops.Machine, now time.Time) string {
	if m.Direct() {
		return adviceForDirect(m)
	}
	if m.HostKeyChanged() {
		return fmt.Sprintf(`主机密钥和接入时不同，先不要登录。对方重装过系统或换了机器，就会这样；也可能是有人冒充。
先向对方问清楚。确实重装过，就吊销它，再用同一个名字重新接入：
  ssh hop revoke %s
  ssh hop invite %s`, m.Name, m.Name)
	}
	run, diagnose := "请对方在机器上执行这条命令", "  "+c.ops.ScriptCommand("--check")
	if m.WithoutRoot() {
		run = "请对方" + text.RunAs(m.ScriptUser()) + "这条命令"
	}
	switch m.State {
	case ops.StateInvited:
		if m.InviteExpired(now) {
			return "24 小时内没有机器执行接入命令。重新生成一条：\n  ssh hop invite " + m.Name
		}
		return "接入命令在" + text.When(*m.InviteExpiresAt, now) + " 前有效。命令找不到了就重新生成，旧的会作废：\n  ssh hop invite " + m.Name
	case ops.StatePending:
		only := ""
		if s := text.OnlyAs(m); s != nil {
			only = s.String() + "\n"
		}
		return only + fmt.Sprintf(`请对方把机器屏幕上的核对码发给你，然后执行：
  ssh hop confirm %s 核对码
不是要接入的机器就拒绝它：
  ssh hop refuse %s
系统和主机名是机器自己报的，只能参考，以核对码为准。`, m.Name, m.Name)
	case ops.StateUnresponsive:
		if m.TurnedAway() != "" {
			return "有人短时间内多次登录失败，这台机器的 sshd 暂时拒绝所有经 hop 的登录，最长 10 分钟后自动恢复，不用处理。"
		}
		return "机器和 hop 之间的连接正常，但机器上的 sshd 没有回应，所以登录不了。请能接触到机器的人检查 sshd 是否在运行。\n修好后立刻检查一次：\n  ssh hop check " + m.Name
	case ops.StateOffline:
		if m.NeverConnected {
			return "通常 10 秒内会连上。超过 1 分钟还没连上，" + run + "，它会说明问题在哪里：\n" + diagnose
		}
		if m.StartedByHand() {
			as := "。" + text.RunAs(m.ScriptUser()) + "：\n"
			return text.MayBeOff + "\n" + text.StartAgain.String() + as + "  " + ops.StartCommand + "\n" + text.StillOffline + as + diagnose
		}
		return text.MayBeOff + "恢复之后会自己连上，不用重新接入。\n机器开着却一直离线，" + run + "，它会说明问题在哪里：\n" + diagnose
	case ops.StateRevoked:
		return "它的密钥已经永久作废。要重新接入：\n  ssh hop invite " + m.Name
	}
	return ""
}

func (c *CLI) log(ctx context.Context, in call) (result, error) {
	now := time.Now()
	since, limit := in.value("since"), "7d"
	if since != nil {
		limit = *since
	}
	from, err := parseSince(limit, now)
	if err != nil {
		return result{}, err
	}
	filter, about := store.EventFilter{Since: from}, ""
	if len(in.args) > 0 {
		m, err := c.ops.Machine(ctx, in.PersonID, in.args[0])
		if err != nil {
			return result{}, err
		}
		filter.Machine, about = m.Name, " "+m.Name
	}
	events, err := c.ops.Events(ctx, in.PersonID, filter)
	if err != nil {
		return result{}, err
	}
	slices.Reverse(events) // the newest last, where the eye is after a long output
	out := result{text: eventTable(events, now, true), json: map[string]any{"events": eventsToJSON(events)}}
	if len(events) == 0 {
		out.text = text.When(from, now) + " 之后没有"
		if about != "" {
			out.text += about + " 的"
		}
		out.text += "记录。\n"
		if since == nil {
			out.text += "看更早的：ssh hop log" + about + " --since 30d\n"
		}
	}
	return out, nil
}

func eventTable(events []store.Event, now time.Time, withMachine bool) string {
	var rows [][]string
	for _, e := range events {
		row := []string{text.When(e.At, now)}
		if withMachine {
			machine := e.Machine
			if machine == "" {
				machine = none
			}
			row = append(row, machine)
		}
		rows = append(rows, append(row, text.Event(e)))
	}
	return text.Table(rows, nil)
}

var ago = regexp.MustCompile(`^([0-9]{1,5})([mhdw])$`)

// parseSince reads "7d" or a date.
func parseSince(s string, now time.Time) (time.Time, error) {
	if day, err := time.ParseInLocation("2006-1-2", s, time.Local); err == nil {
		return day, nil
	}
	match := ago.FindStringSubmatch(s)
	if match == nil {
		return time.Time{}, misuse("--since 后面要写%s", flagValues["since"])
	}
	n, _ := strconv.Atoi(match[1])
	unit := map[string]time.Duration{"m": time.Minute, "h": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour}[match[2]]
	return now.Add(-time.Duration(n) * unit), nil
}

func (c *CLI) knownHosts(ctx context.Context, in call) (result, error) {
	lines, err := c.ops.KnownHosts(ctx, in.PersonID)
	if err != nil {
		return result{}, err
	}
	if len(lines) == 0 && in.member {
		title, about := text.NothingGranted(in.Person)
		return result{note: title + "，所以没有主机密钥。\n" + about + "\n"}, nil
	}
	if len(lines) == 0 {
		return result{note: "还没有放行的机器，所以没有主机密钥。\n"}, nil
	}
	return result{text: strings.Join(lines, "\n") + "\n"}, nil
}
