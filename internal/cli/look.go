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
	out.text += "\n" + helpText()
	return out, err
}

func (c *CLI) list(ctx context.Context, in call) (result, error) {
	machines, err := c.ops.Machines(ctx, true)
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
	out := result{json: map[string]any{"machines": list}, text: machineTable(shown, time.Now())}
	if len(shown) == 0 {
		out.text = noMachines(len(machines))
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
2. 请能操作那台机器的人用 root 执行它，再把屏幕上的核对码发给你。
3. 执行 ssh hop confirm vendor-a 核对码。约 10 秒后就能登录：ssh vendor-a.hop
`
}

const none = "-"

// tableWidths keep the columns in place while the states change.
var tableWidths = []int{9, 15, 18}

func machineTable(machines []ops.Machine, now time.Time) string {
	rows := [][]string{{"名字", "状态", "时间", "登录中", "到期"}}
	otherUsers := slices.ContainsFunc(machines, func(m ops.Machine) bool { return m.LoginUser != "root" })
	if otherUsers {
		rows[0] = append(rows[0], "登录用户")
	}
	var changedKeys []string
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
			changedKeys = append(changedKeys, m.Name)
		}
	}
	out := text.Table(rows, tableWidths)
	for _, name := range changedKeys {
		out += fmt.Sprintf("\n注意：%s 的主机密钥和接入时不同，先不要登录。查看说明：ssh hop show %s\n", name, name)
	}
	return out
}

const recentEvents = 10

func (c *CLI) show(ctx context.Context, in call) (result, error) {
	m, err := c.ops.Machine(ctx, in.args[0])
	if err != nil {
		return result{}, err
	}
	events, err := c.ops.Events(ctx, store.EventFilter{MachineID: m.ID, Limit: recentEvents})
	if err != nil {
		return result{}, err
	}
	slices.Reverse(events)
	now := time.Now()
	t := m.Name + "\n\n" + text.Table(details(m, now), nil)
	if advice := c.advice(m, now); advice != "" {
		t += "\n" + advice + "\n"
	}
	if len(events) > 0 {
		t += "\n最近的记录\n" + eventTable(events, now, false)
	}
	return result{text: t, json: jsonShow{machineToJSON(m), eventsToJSON(events)}}, nil
}

func details(m ops.Machine, now time.Time) [][]string {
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
		add("登录命令", loginCommand(m))
	}
	for i, l := range m.Logins {
		name := "正在登录"
		if i > 0 {
			name = " " // the same line goes on
		}
		rows = append(rows, []string{name, l.Person + "，" + text.When(l.StartedAt, now) + " 起"})
	}
	if m.Check != nil {
		add("上次检查", text.When(m.Check.At, now))
	}
	add("分组", m.Group)
	if m.ExpiresAt != nil && m.State != ops.StateRevoked {
		add("到期", ops.LastDay(*m.ExpiresAt)+" 结束时自动吊销")
	}
	add("备注", m.Note)
	add("登录用户", m.LoginUser)
	add("系统", strings.Trim(m.OS+"，"+m.Arch, "，"))
	add("主机名", m.Hostname)
	add("来源地址", m.IP)
	if m.EnrolledAt != nil {
		add("接入时间", text.When(*m.EnrolledAt, now))
	}
	return rows
}

var revokeReasons = map[string]string{
	store.RevokeManual:  "",
	store.RevokeRefused: "，核对时被拒绝",
	store.RevokeExpired: "，因为到期",
}

func loginCommand(m ops.Machine) string {
	if m.LoginUser == "root" { // the user in the ssh config that people are told to use
		return "ssh " + m.Name + ".hop"
	}
	return "ssh " + m.Target()
}

// advice tells what the state means and what helps, or is "" if all is well.
func (c *CLI) advice(m ops.Machine, now time.Time) string {
	if m.HostKeyChanged() {
		return fmt.Sprintf(`主机密钥和接入时不同，先不要登录。对方重装过系统或换了机器，就会这样；也可能是有人冒充。
先向对方问清楚。确实重装过，就吊销它，再用同一个名字重新接入：
  ssh hop revoke %s
  ssh hop invite %s`, m.Name, m.Name)
	}
	diagnose := "  " + c.ops.ScriptCommand("--check")
	switch m.State {
	case ops.StateInvited:
		if m.InviteExpired(now) {
			return "24 小时内没有机器执行接入命令。重新生成一条：\n  ssh hop invite " + m.Name
		}
		return "接入命令在" + text.When(*m.InviteExpiresAt, now) + " 前有效。命令找不到了就重新生成，旧的会作废：\n  ssh hop invite " + m.Name
	case ops.StatePending:
		return fmt.Sprintf(`请对方把机器屏幕上的核对码发给你，然后执行：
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
			return "通常 10 秒内会连上。超过 1 分钟还没连上，请对方在机器上执行这条命令，它会说明问题在哪里：\n" + diagnose
		}
		return "可能是关机、断网，或者机器访问不了 hop。恢复之后会自己连上，不用重新接入。\n机器开着却一直离线，请对方在机器上执行这条命令，它会说明问题在哪里：\n" + diagnose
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
		m, err := c.ops.Machine(ctx, in.args[0])
		if err != nil {
			return result{}, err
		}
		filter.Machine, about = m.Name, " "+m.Name
	}
	events, err := c.ops.Events(ctx, filter)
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

func (c *CLI) knownHosts(ctx context.Context, _ call) (result, error) {
	lines, err := c.ops.KnownHosts(ctx)
	if err != nil {
		return result{}, err
	}
	if len(lines) == 0 {
		return result{note: "还没有放行的机器，所以没有主机密钥。\n"}, nil
	}
	return result{text: strings.Join(lines, "\n") + "\n"}, nil
}
