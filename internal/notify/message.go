package notify

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
	"github.com/reorx/hop/internal/text"
)

// Message is what people get, and as JSON what a webhook gets: fields may be added,
// never changed.
type Message struct {
	Kind     string    `json:"kind"` // of store.AlertKinds, or recovered or test
	Title    string    `json:"title"`
	Text     string    `json:"text"`
	Machines []string  `json:"machines"` // all of them, even if the text only names some
	URL      string    `json:"url"`
	At       time.Time `json:"at"` // when hop sent it. The text says when things happened
}

const (
	mostNames = 10
	mostHost  = 60 // characters of a host name, which can be anything
)

func (n *Notifier) testMessage(now time.Time) Message {
	return Message{Kind: kindTest, Title: "hop 的测试通知", Text: "收到这条，说明 hop 的通知能送到这里。机器出了问题时，也会这样告诉你。",
		Machines: []string{}, URL: n.PublicURL + "/", At: now.UTC().Truncate(time.Second)}
}

// compose writes the message about a batch.
func (n *Notifier) compose(b batch, now time.Time) Message {
	m := Message{Kind: b.kind, Machines: []string{}, URL: n.PublicURL + "/", At: now.UTC().Truncate(time.Second)}
	for _, i := range b.items {
		if !slices.Contains(m.Machines, i.machine.Name) {
			m.Machines = append(m.Machines, i.machine.Name)
		}
	}
	slices.Sort(m.Machines)
	if len(m.Machines) == 1 {
		m.URL += "m/" + m.Machines[0]
	}
	one, names := b.items[0], brief(m.Machines)
	if len(b.items) == 1 {
		m.Title, m.Text = single[b.kind](one, now)
		return m
	}
	switch b.kind {
	case store.AlertOffline:
		m.Title, m.Text = names+"登录不了", severalOffline(b.items, now)
	case kindRecovered:
		m.Title, m.Text = names+"恢复了", "又能登录了：\n"+lines(b.items, "台", func(i item) string {
			return i.machine.Name + "，" + text.SpanAfter(howLong(i), i.alert.EndedAt.Sub(i.alert.Detail.Since))
		})
	case store.AlertPending:
		m.Title, m.Text = names+"等你确认", "都执行了接入命令：\n"+lines(b.items, "台", func(i item) string {
			return i.machine.Name + origin(i)
		})+"\n请对方念出屏幕上的核对码，核对后放行。不是你要接入的就拒绝。"
	case store.AlertHostKey:
		m.Title, m.Text = "先不要登录 "+strings.TrimSpace(names)+"：主机密钥变了", "它们的主机密钥和登记时不同。对方重装过系统或换了机器，就会这样；也可能是有人冒充。\n先向对方问清楚。确实重装过的，吊销后再重新加进来。"
	case store.AlertKeyReused:
		m.Title, m.Text = "有人在别处使用 "+names+"的密钥", "有别的连接在用这些机器的密钥，已经拒绝：\n"+lines(b.items, "台", func(i item) string {
			return i.machine.Name + "，来自 " + i.alert.Detail.IP
		})+"\n可能是有人复制了机器的磁盘，或者密钥泄露了。先向对方问清楚，不能确定就吊销，再重新接入。"
	case store.AlertExpiring:
		m.Title, m.Text = names+"快到期了", "到期那天结束时自动吊销，不能撤销：\n"+lines(b.items, "台", func(i item) string {
			return i.machine.Name + "，" + inDays(i, now) + "，" + ops.LastDay(*i.machine.ExpiresAt)
		})+"\n还要用的，在那之前改到期日。"
	case store.AlertLogin:
		m.Title, m.Text = fmt.Sprintf("%d 次登录", len(b.items)), lines(b.items, "次", func(i item) string {
			return fmt.Sprintf("%s，%s 登录 %s，来自 %s", text.When(i.alert.StartedAt, now), i.alert.Detail.Person, i.machine.Name, i.alert.Detail.IP)
		})
	}
	return m
}

// single writes the title and the text if there is only one thing to tell.
var single = map[string]func(i item, now time.Time) (title, body string){
	store.AlertOffline: offline,
	kindRecovered: func(i item, now time.Time) (string, string) {
		title := i.machine.Name + " 恢复了"
		if i.alert.Detail.NeverConnected {
			title = i.machine.Name + " 连上来了"
		}
		return title, text.When(*i.alert.EndedAt, now) + " 起可以登录，" + text.SpanAfter(howLong(i), i.alert.EndedAt.Sub(i.alert.Detail.Since)) + "。"
	},
	store.AlertPending: func(i item, now time.Time) (string, string) {
		name := i.machine.Name
		return name + " 等你确认", fmt.Sprintf("%s，一台机器执行了 %s 的接入命令%s。\n请对方念出屏幕上的核对码，核对后放行。不是你要接入的就拒绝。", text.When(i.alert.StartedAt, now), name, origin(i))
	},
	store.AlertHostKey: func(i item, now time.Time) (string, string) {
		return "先不要登录 " + i.machine.Name + "：主机密钥变了", text.When(i.alert.StartedAt, now) + " 发现它的主机密钥和登记时不同。对方重装过系统或换了机器，就会这样；也可能是有人冒充。\n先向对方问清楚。确实重装过，就吊销它，再重新加进来。"
	},
	store.AlertKeyReused: func(i item, now time.Time) (string, string) {
		return "有人在别处使用 " + i.machine.Name + " 的密钥", text.When(i.alert.StartedAt, now) + "，" + i.alert.Detail.IP + " 也用这台机器的密钥连接 hop，已经拒绝，原来的连接不受影响。可能是有人复制了机器的磁盘，或者密钥泄露了。\n先向对方问清楚。不能确定就吊销它，再重新接入。"
	},
	store.AlertExpiring: func(i item, now time.Time) (string, string) {
		return i.machine.Name + " " + inDays(i, now), ops.LastDay(*i.machine.ExpiresAt) + " 结束时自动吊销，正在进行的登录也会断开，不能撤销。\n还要用，就在那之前改到期日。"
	},
	store.AlertLogin: func(i item, now time.Time) (string, string) {
		who := i.alert.Detail.Person
		return who + " 登录了 " + i.machine.Name, fmt.Sprintf("%s 开始，来自 %s。\n不是 %s 本人，就马上移除 %s，登录会立刻断开。", text.When(i.alert.StartedAt, now), i.alert.Detail.IP, who, who)
	},
}

// offline is about one machine that nobody can log in to. What is wrong may have
// changed since it began, so that is told apart.
func offline(i item, now time.Time) (title, body string) {
	m, name := i.machine, i.machine.Name
	since := i.alert.Detail.Since
	const later = "恢复后会再通知你。"
	begin := text.WhenAfter("从", since, now) + " 起登录不了，" + text.SpanAfter("已经", now.Sub(since)) + "。"
	switch situation(i) {
	case neverConnected:
		return name + " 放行后一直没连上来", text.When(since, now) + " 放行，" + text.SpanAfter("过了", now.Sub(since)) + "还没连上来。多半是机器访问不了 hop。\n点开这条通知，把里面的检查命令发给对方执行，它会说明问题在哪里。"
	case silent:
		where, firewall := "机器和 hop 之间的连接正常", ""
		if m.Mode == store.ModeDirect { // a firewall that refuses looks the same as an sshd that is not running
			where, firewall = "hop 能访问到这台机器", "，防火墙有没有拒绝 hop"
		}
		return name + " 的登录服务没响应", begin + where + "，但它的 sshd 没有回应。\n请能接触到机器的人检查 sshd 是否在运行" + firewall + "。" + later
	case refusing:
		return name + " 暂时拒绝登录", begin + "机器的 sshd 拒绝所有经 hop 的登录，多半是有人或程序一直在用错误的密钥登录。\n停止之后，最长 10 分钟自动恢复。" + later
	}
	if m.Mode == store.ModeDirect {
		return name + " 离线", begin + "hop 连不上它，可能是关机、断网，或者防火墙不让 hop 访问。\n" + later
	}
	what := "机器开着却一直离线，点开看怎么检查。"
	if m.StartedByHand() {
		what = "它设不了开机自启，重启过的话要有人在机器上启动一次，点开看怎么做。"
	}
	return name + " 离线", begin + text.MayBeOff + "\n" + what + later
}

// Situations in which nobody can log in to a machine, the way that they are listed.
const (
	disconnected   = "离线"
	silent         = "登录服务没响应"
	refusing       = "暂时拒绝登录"
	neverConnected = "放行后一直没连上来"
)

func situation(i item) string {
	switch {
	case i.machine.State == ops.StateUnresponsive && i.machine.TurnedAway() != "":
		return refusing
	case i.machine.State == ops.StateUnresponsive:
		return silent
	case i.machine.NeverConnected:
		return neverConnected
	}
	return disconnected
}

func severalOffline(items []item, now time.Time) string {
	groups := map[string][]string{}
	first, last := items[0].alert.Detail.Since, items[0].alert.Detail.Since
	for _, i := range items {
		s := situation(i)
		groups[s] = append(groups[s], i.machine.Name)
		if since := i.alert.Detail.Since; since.Before(first) {
			first = since
		} else if since.After(last) {
			last = since
		}
	}
	var b strings.Builder
	room := mostNames
	for _, s := range []string{disconnected, silent, refusing, neverConnected} {
		names := groups[s]
		if len(names) == 0 {
			continue
		}
		shown := names[:min(len(names), room)]
		room -= len(shown)
		switch {
		case len(shown) == 0:
			fmt.Fprintf(&b, "%s：%d 台\n", s, len(names))
		case len(shown) < len(names):
			fmt.Fprintf(&b, "%s：%s 等 %d 台\n", s, strings.Join(shown, "、"), len(names))
		default:
			fmt.Fprintf(&b, "%s：%s\n", s, strings.Join(names, "、"))
		}
	}
	word := "从"
	if last.Sub(first) >= time.Minute {
		word = "最早的从"
	}
	b.WriteString(text.WhenAfter(word, first, now) + " 起，" + text.SpanAfter("已经", now.Sub(first)) + "。")
	if len(groups[disconnected]) > 1 {
		b.WriteString("几台同时离线，可能是同一个现场断电、断网，也可能是 hop 的服务器断网。")
	}
	b.WriteString("\n恢复后会再通知你。")
	return b.String()
}

func howLong(i item) string {
	if i.alert.Detail.NeverConnected {
		return "放行后过了"
	}
	return "断了"
}

// origin tells what is known about a machine that nobody has checked yet.
func origin(i item) string {
	out := ""
	if ip := i.alert.Detail.IP; ip != "" {
		out = "，来自 " + ip
	}
	if host := strings.TrimSpace(ops.OneLine(i.alert.Detail.Hostname)); host != "" {
		if short := ops.Shorten(host, mostHost); short != host {
			host = short + "…"
		}
		out += "，主机名 " + host
	}
	return out
}

func inDays(i item, now time.Time) string {
	last := lastDay(*i.machine.ExpiresAt)
	days := 0
	for now = now.In(time.Local); now.AddDate(0, 0, days).Format(time.DateOnly) < last.Format(time.DateOnly); days++ {
	}
	switch days {
	case 0:
		return "今天到期"
	case 1:
		return "明天到期"
	}
	return fmt.Sprintf("%d 天后到期", days)
}

// brief names one or two machines, or the first and how many there are, ready for
// the next words: there is a space only after a name.
func brief(names []string) string {
	if len(names) > 2 {
		return fmt.Sprintf("%s 等 %d 台机器", names[0], len(names))
	}
	return strings.Join(names, "、") + " "
}

// lines has one for each of the first items, and tells how many are left out.
func lines(items []item, unit string, line func(item) string) string {
	var out []string
	for _, i := range items[:min(len(items), mostNames)] {
		out = append(out, line(i))
	}
	if more := len(items) - mostNames; more > 0 {
		out = append(out, fmt.Sprintf("另外还有 %d %s", more, unit))
	}
	return strings.Join(out, "\n")
}
