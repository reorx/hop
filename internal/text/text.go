// Package text puts states, times and events into words. The command line and the
// web pages share it, so that both say the same.
package text

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

const (
	clock      = "15:04"
	dateAndDay = time.DateOnly + " " + clock
)

// When is a moment as people say it, in the time zone of the server.
func When(t, now time.Time) string {
	t, now = t.In(time.Local), now.In(time.Local)
	date := t.Format(time.DateOnly)
	for days, name := range map[int]string{0: "今天", -1: "昨天", 1: "明天"} {
		// Noon, because where the clocks change at midnight some days have none.
		if date == time.Date(now.Year(), now.Month(), now.Day()+days, 12, 0, 0, 0, time.Local).Format(time.DateOnly) {
			return name + " " + t.Format(clock)
		}
	}
	return t.Format(dateAndDay)
}

// Span is a duration, rounded down.
func Span(d time.Duration) string {
	minutes := int(d / time.Minute)
	hours, days := minutes/60, minutes/60/24
	switch {
	case minutes < 1:
		return "不到 1 分钟"
	case hours < 1:
		return fmt.Sprintf("%d 分钟", minutes)
	case days < 1 && minutes%60 == 0:
		return fmt.Sprintf("%d 小时", hours)
	case days < 1:
		return fmt.Sprintf("%d 小时 %d 分", hours, minutes%60)
	case hours%24 == 0:
		return fmt.Sprintf("%d 天", days)
	}
	return fmt.Sprintf("%d 天 %d 小时", days, hours%24)
}

// SpanAfter puts a duration after a word. There is a space only before digits.
func SpanAfter(word string, d time.Duration) string {
	span := Span(d)
	if span[0] >= '0' && span[0] <= '9' {
		return word + " " + span
	}
	return word + span
}

// State is what a machine is doing, in a few words.
func State(m ops.Machine, now time.Time) string {
	switch m.State {
	case ops.StateInvited:
		if m.InviteExpired(now) {
			return "接入命令已过期"
		}
		return "等机器执行命令"
	case ops.StatePending:
		return "等你确认"
	case ops.StateConnecting:
		if m.Direct() {
			return "正在检查"
		}
		return "刚连上，正在检查"
	case ops.StateOnline:
		return "可以登录"
	case ops.StateUnresponsive:
		if m.TurnedAway() != "" {
			return "暂时拒绝登录"
		}
		return "登录服务没响应"
	case ops.StateOffline:
		if m.NeverConnected {
			return "已放行，等它连上来"
		}
		return "离线"
	case ops.StateRevoked:
		return "已吊销"
	}
	return string(m.State)
}

// Since goes with State: when that began.
func Since(m ops.Machine, now time.Time) string {
	suffix := "起"
	switch {
	case m.State == ops.StateInvited:
		suffix = "生成"
	case m.State == ops.StatePending:
		suffix = "登记"
	case m.State == ops.StateRevoked:
		suffix = "吊销"
	case m.NeverConnected:
		suffix = "放行"
	}
	return When(m.Since, now) + " " + suffix
}

// Event is a sentence about an event. It does not name the machine, which stands
// next to it.
func Event(e store.Event) string {
	who, name := e.Person, detail(e, "name")
	if who == "" { // only hop person add on the server has nobody behind it
		who = "在服务器上"
	} else {
		who += " "
	}
	switch e.Kind {
	case store.EventInvited:
		return who + "生成了接入命令"
	case store.EventEnrolled:
		if user := detail(e, "user"); user != "" && user != "root" { // it is not there if root has set up a system service
			return "机器用 " + user + " 执行了接入命令，等你确认"
		}
		return "机器执行了接入命令，等你确认"
	case store.EventCodeMismatch:
		return who + "填的核对码对不上，没有放行"
	case store.EventConfirmed:
		return who + "核对通过，允许接入"
	case store.EventRefused:
		return who + "拒绝了这次接入"
	case store.EventUpdated:
		return who + "修改了资料：" + Changes(updateIn(e.Detail))
	case store.EventAdded:
		return who + "加入了这台机器，由 hop 直接连接 " + ops.ShortAddress(detail(e, "address"))
	case store.EventRevoked:
		return who + "吊销了这台机器"
	case store.EventExpired:
		return "到期，自动吊销"
	case store.EventOnline:
		if direct(e) {
			return "hop 连上了它"
		}
		return "连上 hop，来自 " + detail(e, "ip")
	case store.EventOffline:
		return "断开" + offlineReasons[detail(e, "reason")]
	case store.EventSSHDDown:
		if detail(e, "refused") != "" {
			return "短时间内多次登录失败，机器暂时拒绝登录"
		}
		return "登录服务没响应"
	case store.EventSSHDUp:
		return "登录服务恢复"
	case store.EventHostKeyChanged:
		if direct(e) {
			return "主机密钥和加入时不同"
		}
		return "主机密钥和接入时不同"
	case store.EventKeyReused:
		return "另一处用同一把密钥连接，已拒绝"
	case store.EventLogin:
		return who + "开始登录"
	case store.EventLogout:
		why := ""
		if detail(e, "reason") == store.ReasonUngranted {
			why = "，因为不再允许登录"
		}
		started, err := time.Parse(time.RFC3339, detail(e, "started_at"))
		if err != nil {
			return who + "结束登录" + why
		}
		return who + SpanAfter("结束登录，用时", e.At.Sub(started)) + why
	case store.EventKicked:
		return fmt.Sprintf("%s断开了 %v 个登录", who, e.Detail["count"])
	case store.EventWebLogin:
		return who + "登录了网页"
	case store.EventPersonAdded:
		if role := detail(e, "role"); role != "" { // before there were roles, it is missing
			return who + "加入了" + Role(role) + " " + name
		}
		return who + "加入了 " + name
	case store.EventPersonKeyAdded:
		return who + "给 " + name + " 加了一把公钥"
	case store.EventPersonRemoved:
		return who + "移除了 " + name
	case store.EventRoleChanged:
		return who + "把 " + name + " 改成了" + Role(detail(e, "role"))
	case store.EventGranted:
		return who + "给 " + name + " 开放了" + granted(e)
	case store.EventUngranted:
		return who + "不再给 " + name + " 开放" + granted(e)
	case store.EventStarted:
		return "hop 开始运行，版本 " + detail(e, "version")
	case store.EventStopped:
		return "hop 停止运行"
	}
	return e.Kind
}

// offlineReasons leaves out the ones that need no words: the event before says
// why, or nobody knows more than that the connection ended.
var offlineReasons = map[string]string{
	store.ReasonTimeout:     "，机器没有回应",
	store.ReasonUnreachable: "，hop 连不上它",
	store.ReasonReplaced:    "，机器重新连了一次",
	store.ReasonServerStop:  "，hop 停止运行",
}

// granted is what a grant is about. A machine is not named, like everywhere here.
func granted(e store.Event) string {
	if group := detail(e, "group"); group != "" {
		return "分组 " + group
	}
	return "这台机器"
}

// direct tells whether hop connects to the machine. Only the events that are worded
// in another way then have the address.
func direct(e store.Event) bool { return detail(e, "address") != "" }

func detail(e store.Event, key string) string {
	s, _ := e.Detail[key].(string)
	return s
}

// updateIn reads the detail of an "updated" event.
func updateIn(detail map[string]any) (u store.MachineUpdate) {
	if s, ok := detail["group"].(string); ok {
		u.Group = &s
	}
	if s, ok := detail["note"].(string); ok {
		u.Note = &s
	}
	if v, ok := detail["expires_at"]; ok {
		s, _ := v.(string) // null if it was removed
		at, _ := time.Parse(time.RFC3339, s)
		u.ExpiresAt = &at
	}
	if s, ok := detail["address"].(string); ok {
		u.Address = &s
	}
	if v, ok := detail["alert_after"]; ok {
		after := time.Duration(-1) // null for the default
		if seconds, ok := v.(float64); ok {
			after = time.Duration(seconds) * time.Second
		}
		u.AlertAfter = &after
	}
	return u
}

// Changes lists what an update changes.
func Changes(u store.MachineUpdate) string {
	var changes []string
	quoted := func(field string, value *string) {
		switch {
		case value == nil:
		case strings.TrimSpace(*value) == "":
			changes = append(changes, "去掉了"+field)
		default:
			changes = append(changes, field+"改为“"+ops.OneLine(*value)+"”")
		}
	}
	quoted("分组", u.Group)
	if at := u.ExpiresAt; at != nil {
		if at.IsZero() {
			changes = append(changes, "到期改为一直有效")
		} else {
			changes = append(changes, "到期改为 "+ops.LastDay(*at))
		}
	}
	if u.Address != nil {
		changes = append(changes, "地址改为 "+ops.ShortAddress(*u.Address))
	}
	if after := u.AlertAfter; after != nil {
		if *after < 0 {
			changes = append(changes, "断开多久才通知改回默认")
		} else {
			changes = append(changes, "改为"+AlertAfter(*after))
		}
	}
	quoted("备注", u.Note)
	return strings.Join(changes, "，")
}

// AlertAfter is when people are told that a machine is away, by its own setting.
func AlertAfter(d time.Duration) string {
	if d == 0 {
		return "断开后不通知"
	}
	return SpanAfter("断开", d) + "后通知"
}

// Table aligns columns by how wide they are in a terminal, where a Chinese
// character takes two places. minimum is the width that a column has at least.
func Table(rows [][]string, minimum []int) string {
	var widths []int
	for _, row := range rows {
		for i, cell := range row {
			if i == len(widths) {
				widths = append(widths, 0)
				if i < len(minimum) {
					widths[i] = minimum[i]
				}
			}
			widths[i] = max(widths[i], Width(cell))
		}
	}
	var b strings.Builder
	for _, row := range rows {
		var line strings.Builder
		for i, cell := range row {
			line.WriteString(cell + strings.Repeat(" ", widths[i]-Width(cell)+2))
		}
		b.WriteString(strings.TrimRight(line.String(), " ") + "\n")
	}
	return b.String()
}

// Width is how many places s takes in a terminal.
func Width(s string) (n int) {
	for _, c := range s {
		switch {
		case unicode.In(c, unicode.Mn, unicode.Me, unicode.Cf):
		case wide(c):
			n += 2
		default:
			n++
		}
	}
	return n
}

func wide(c rune) bool {
	switch {
	case c < 0x1100, 0xFF61 <= c && c <= 0xFFDC: // the second are halfwidth forms
		return false
	case 0x3000 <= c && c <= 0x303E, 0xFF01 <= c && c <= 0xFFE6, 0x1F300 <= c && c <= 0x1FAFF:
		return true
	}
	return unicode.In(c, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Bopomofo, unicode.Yi)
}
