package httpd

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// ---- Reading pages ----

type node struct{ *html.Node }

func parse(t *testing.T, w *httptest.ResponseRecorder) node {
	t.Helper()
	n, err := html.Parse(strings.NewReader(w.Body.String()))
	check(t, err)
	return node{n}
}

// all finds the elements for which has is true, in the order of the page.
func (n node) all(has func(node) bool) (found []node) {
	for d := range n.Descendants() {
		if d.Type == html.ElementNode && has(node{d}) {
			found = append(found, node{d})
		}
	}
	return found
}

func (n node) attr(name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

func (n node) part(name string) node {
	found := n.all(func(n node) bool { return n.attr("data-part") == name })
	if len(found) != 1 {
		panic(fmt.Sprintf("%d parts are called %s", len(found), name))
	}
	return found[0]
}

func class(name string) func(node) bool {
	return func(n node) bool { return slices.Contains(strings.Fields(n.attr("class")), name) }
}

// text is what people see, with single spaces.
func (n node) text() string {
	var b strings.Builder
	for d := range n.Descendants() {
		if d.Type == html.TextNode {
			b.WriteString(d.Data)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func (h *hop) page(b *browser, path string) node {
	h.Helper()
	w := b.get(path)
	if w.Code != http.StatusOK {
		h.Fatalf("GET %s: %d\n%.500s", path, w.Code, w.Body)
	}
	return parse(h.T, w)
}

func wantText(t *testing.T, what, got string, want ...string) {
	t.Helper()
	for _, s := range want {
		if absent, ok := strings.CutPrefix(s, "!"); ok {
			if strings.Contains(got, absent) {
				t.Errorf("%s: has %q, which does not belong there\n%s", what, absent, got)
			}
		} else if !strings.Contains(got, s) {
			t.Errorf("%s: %q is missing\n%s", what, s, got)
		}
	}
}

// ---- Machines ----

func working() *hub.Check { return &hub.Check{OK: true, HostKeyOK: true} }

func TestEveryStateHasItsPage(t *testing.T) {
	inHop(t, func(h *hop) {
		h.invite("late", ops.InviteOptions{})
		h.at("2026-10-02 10:00")
		h.invite("inv", settingsOf("east", "", "waits for monday"))
		h.pending("pend", ops.InviteOptions{})
		h.active("fresh", ops.InviteOptions{})
		ubuntu := settingsOf("", "2026-10-09", "")
		ubuntu.User = new("ubuntu")
		up, conn, mute, refusing, off, changed := h.active("up", ubuntu), h.active("conn", ops.InviteOptions{}), h.active("mute", ops.InviteOptions{}),
			h.active("refusing", ops.InviteOptions{}), h.active("off", ops.InviteOptions{}), h.active("changed", ops.InviteOptions{})
		h.connect(off, hub.StateOnline, working())
		h.at("2026-10-02 10:02")
		h.connect(up, hub.StateOnline, working(), hub.Login{PersonID: h.alice, Person: "alice", StartedAt: time.Now()}, hub.Login{PersonID: 9, Person: "bob", StartedAt: time.Now()})
		h.connect(conn, hub.StateConnecting, nil)
		h.connect(mute, hub.StateUnresponsive, &hub.Check{})
		h.record(store.EventSSHDDown, 0, mute, nil)
		h.connect(refusing, hub.StateUnresponsive, &hub.Check{Refused: "Not allowed at this time"})
		h.connect(changed, hub.StateOnline, &hub.Check{OK: true})
		h.disconnect(off, store.ReasonTimeout)
		h.active("gone", ops.InviteOptions{})
		h.pending("turned", ops.InviteOptions{})
		h.invite("void", ops.InviteOptions{})
		h.active("short", settingsOf("", "2026-10-02", ""))
		must(h.ops.Revoke(h.ctx, h.alice, "gone"))
		must(h.ops.Refuse(h.ctx, h.alice, "turned"))
		must(h.ops.Revoke(h.ctx, h.alice, "void"))
		h.at("2026-10-03 00:01")
		must(h.store.ExpireDue(h.ctx, time.Now()))
		b := h.loggedIn(h.alice)

		const edit, revoke, check, diagnose = "修改", "吊销这台机器", "立刻检查", "bash -s -- --check"
		for name, want := range map[string][]string{
			"inv":      {"等机器执行命令，今天 10:00 前有效", "命令只在生成时显示一次", "重新生成接入命令", "作废这条命令", edit, "east", "waits for monday", "!" + revoke, "!最近的记录"},
			"late":     {"接入命令已过期", "24 小时内没有机器执行这条命令", "作废这条命令", "!有效，", "!" + revoke},
			"pend":     {"等你确认，昨天 10:00 登记", "填对方发来的核对码", "不是要接入的机器", "edge-node-", "Debian 12，x86_64", "只能参考", "!" + edit, "!" + revoke},
			"fresh":    {"已放行，等它连上来，昨天 10:00", "!10:00 放行", "超过 1 分钟", diagnose, edit, revoke, "!" + check, "!最近 7 天", "!正在登录"},
			"conn":     {"刚连上，正在检查", "正在登录没有人", "最近 7 天", edit, revoke, "!ssh conn.hop", "!" + check, "!起"},
			"up":       {"可以登录，昨天 10:02 起", "ssh ubuntu@up.hop", check, "alice，昨天 10:02 起", "bob，昨天 10:02 起", "全部断开", "2026-10-09 结束时自动吊销", "没有断开过", "没有分组", edit, revoke, "!主机密钥"},
			"mute":     {"登录服务没响应，昨天 10:02 起", "sshd 没有回应", check, "没有人", "没有断开过；连着但登录不了 1 次", "连着，但登录不了", revoke, "!ssh mute.hop"},
			"refusing": {"暂时拒绝登录，昨天 10:02 起", "最长 10 分钟后自动恢复", check, revoke, "!sshd 没有回应"},
			"off":      {"离线，昨天 10:02 起", "恢复之后会自己连上", diagnose, "断开过 1 次，最长 13 小时 59 分", "断开，机器没有回应", revoke, "!" + check, "!正在登录"},
			"changed":  {"可以登录", "主机密钥和接入时不同", "说不清楚，就不要登录", "ssh changed.hop"},
			"gone":     {"已吊销，昨天 10:02", "alice 手动吊销。它的密钥已经永久作废", "用这个名字重新接入", "最近的记录", "!" + revoke, "!" + edit},
			"turned":   {"alice 拒绝了这次接入。它的密钥已经永久作废"},
			"void":     {"alice 作废了接入命令。没有机器执行过它的接入命令", "!密钥已经"},
			"short":    {"已吊销，今天 00:01", "到期，自动吊销。它的密钥已经永久作废"},
		} {
			side := h.page(b, "/m/"+name).part("side")
			wantText(t, name, side.text(), want...)
			if side.attr("data-machine") != name {
				t.Errorf("%s: the page says it is %q", name, side.attr("data-machine"))
			}
		}

		// Questions open where they are asked, and only where they make sense.
		for path, want := range map[string][]string{
			"/m/up?ask=revoke":       {"吊销 up？", "alice、bob 正在进行的登录也会断开", "这一步不能撤销", "ssh hop revoke up"},
			"/m/off?ask=revoke":      {"吊销 off？", "!正在进行的登录也会断开"},
			"/m/inv?ask=revoke":      {"作废 inv 的接入命令？", "以后可以用同一个名字重新接入"},
			"/m/up?ask=kick":         {"断开这 2 个登录？", "ssh hop kick up"},
			"/m/mute?ask=kick":       {"!没保存的内容会丢失"},
			"/m/pend?ask=refuse":     {"拒绝这台机器？", "它的密钥会永久作废"},
			"/m/up?ask=refuse":       {"!拒绝这台机器？"},
			"/m/gone?ask=revoke":     {"!吊销 gone？"},
			"/m/gone?edit=1":         {"!保存"},
			"/m/inv?edit=1":          {"修改资料", "保存", "!最近的记录", "!作废"},
			"/m/up?done=saved":       {"已保存"},
			"/m/up?done=kicked&n=2":  {"已断开 2 个登录"},
			"/m/up?done=%3Cb%3E&n=x": {"!<b>", "!个登录 可以"},
			"/m/UP.hop":              {"可以登录"},
		} {
			wantText(t, path, h.page(b, path).part("side").text(), want...)
		}
		for path, want := range map[string]string{"/m/nobody": "没有叫 nobody 的机器", "/m/..%2f": "没有这台机器", "/m/up?id=999": "没有叫 up 的机器"} {
			if w := b.get(path); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), want) {
				t.Errorf("%s: %d\n%.800s", path, w.Code, w.Body)
			}
		}
	})
}

func namesOf(rows []node) (out []string) {
	for _, n := range rows {
		b := n.all(func(n node) bool { return n.Data == "b" })
		out = append(out, b[0].text())
	}
	return out
}

func TestTheListOfMachines(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		wantText(t, "without machines", h.page(b, "/").text(), "还没有机器", "接入第一台机器", "!查找")
		wantText(t, "the first form", h.page(b, "/new").text(), "接入新机器", "!还没有机器")

		h.active("zed", settingsOf("", "", "last"))
		east := h.active("beta", settingsOf("east", "2026-10-15", "Front Door"))
		h.active("alpha", settingsOf("west", "2026-10-16", ""))
		h.active("old", settingsOf("west", "", "first"))
		must(h.ops.Revoke(h.ctx, h.alice, "old"))
		h.at("2026-10-01 12:00")
		h.active("old", settingsOf("west", "", "second"))
		must(h.ops.Revoke(h.ctx, h.alice, "old"))
		h.connect(east, hub.StateOnline, working(), hub.Login{Person: "bob"}, hub.Login{Person: "bob"})
		h.pending("new", ops.InviteOptions{})

		entries := func(path string) []node { return h.page(b, path).part("rows").all(class("row")) }
		groups := func(path string) (out []string) {
			for _, n := range h.page(b, path).part("rows").all(class("grp")) {
				out = append(out, n.text())
			}
			return out
		}
		for path, want := range map[string]string{
			"/": "new beta alpha zed", "/?show=up": "beta", "/?show=no": "new alpha zed", "/?show=dead": "old old", "/?show=nonsense": "new beta alpha zed",
			"/?q=FRONT": "beta", "/?q=WEST": "alpha", "/?q=edge-node-01": "zed", "/?q=et": "beta", "/?q=first": "", "/?q=first&show=dead": "old",
		} {
			if got := strings.Join(namesOf(entries(path)), " "); got != want {
				t.Errorf("%s lists %q, want %q", path, got, want)
			}
		}
		if got := groups("/"); !slices.Equal(got, []string{"等你确认", "east", "west", "没有分组"}) {
			t.Errorf("groups: %q", got)
		}
		wantText(t, "a search in vain", h.page(b, "/?q=%3Cnothing%3E").text(), "没有找到“<nothing>”")
		wantText(t, "beta", entries("/")[1].text(), "Front Door", "可以登录，今天 12:00 起", "bob 在登录，14 天后到期")
		wantText(t, "alpha", entries("/")[2].text(), "Debian 12，x86_64", "!到期")
		wantText(t, "the choices", h.page(b, "/?show=up").part("pick").text(), "在用 4", "能登录 1", "不能登录 3", "已吊销 2")

		// The filter stays on the way to a machine and back.
		if href := entries("/?q=a&show=no")[0].attr("href"); href != "/m/alpha?q=a&show=no" {
			t.Errorf("the entry leads to %s", href)
		}
		wantText(t, "alpha with a filter", h.page(b, "/m/alpha?q=a&show=no").part("rows").text(), "alpha", "!beta")

		// Of two machines with the same name, each has its own page.
		notes := []string{}
		for _, n := range entries("/?show=dead") {
			notes = append(notes, h.page(b, n.attr("href")).part("rows").all(func(n node) bool { return n.attr("aria-current") == "true" && class("row")(n) })[0].text())
			h.page(b, n.attr("href"))
		}
		if notes[0] == notes[1] {
			t.Errorf("both entries lead to the same machine: %q", notes)
		}
		wantText(t, "the name alone", h.page(b, "/m/old?show=dead").part("side").text(), "今天 12:00")

		// Wide screens show the first one, or the one that the page already shows.
		if got := h.page(b, "/").part("side").attr("data-machine"); got != "new" {
			t.Errorf("/ shows %q", got)
		}
		for shown, want := range map[string]string{"alpha": "alpha", "nobody": "new", "old": "new"} {
			r := httptest.NewRequest("GET", "/", nil)
			r.Header.Set("X-Hop-Poll", "1")
			r.Header.Set("X-Hop-Shown", shown)
			if got := parse(t, b.do(r)).part("side").attr("data-machine"); got != want {
				t.Errorf("a page that shows %s gets %q, want %q", shown, got, want)
			}
		}
		if !strings.Contains(b.get("/").Body.String(), `<div class="two">`) || !strings.Contains(b.get("/m/zed").Body.String(), `<div class="two open">`) {
			t.Error("narrow screens cannot tell the list from a machine")
		}
	})
}

// ---- The last seven days ----

type rect struct{ class, x, width, tip string }

func rects(strip node) (out []rect) {
	for _, n := range strip.all(func(n node) bool { return n.Data == "rect" }) {
		out = append(out, rect{n.attr("class"), n.attr("x"), n.attr("width"), n.attr("data-tip")})
	}
	return out
}

func TestTheStripsShowWhatWasRecorded(t *testing.T) {
	inHop(t, func(h *hop) {
		m := h.active("nightly", ops.InviteOptions{})
		away := h.active("away", ops.InviteOptions{})
		h.connect(m, hub.StateOnline, working())
		h.connect(away, hub.StateOnline, working())
		h.record(store.EventStarted, 0, ops.Machine{}, nil)
		for day := 2; day <= 11; day++ { // off from 22:30 to 7:12, every night
			h.at(fmt.Sprintf("2026-10-%02d 22:30", day))
			h.disconnect(m, store.ReasonTimeout)
			if day == 3 {
				h.disconnect(away, store.ReasonClosed)
			}
			h.at(fmt.Sprintf("2026-10-%02d 07:12", day+1))
			h.connect(m, hub.StateOnline, working())
		}
		h.at("2026-10-12 12:00")
		h.record(store.EventSSHDDown, 0, m, nil)
		h.live.set(m.ID, hub.Status{State: hub.StateUnresponsive, Since: time.Now(), Check: &hub.Check{At: time.Now()}})
		h.at("2026-10-12 18:00")

		side := h.page(h.loggedIn(h.alice), "/m/nightly").part("side")
		week := side.part("week")
		var days []string
		strips := week.all(class("strip"))
		for i, n := range week.all(class("week"))[0].all(func(n node) bool { return n.Data == "span" })[:7] {
			days = append(days, n.text())
			// The same time of day is at the same place on every day.
			got := rects(strips[i])
			if i == 6 {
				if want := (rect{"bad", "50%", "25%", ""}); got[len(got)-1] != want {
					t.Errorf("today: %+v, want %+v at the end", got, want)
				}
				continue
			}
			from, to, since, until := fmt.Sprintf("2026-10-%02d 22:30", 5+i), fmt.Sprintf("2026-10-%02d 07:12", 6+i), fmt.Sprintf("2026-10-%02d 22:30", 6+i), fmt.Sprintf("2026-10-%02d 07:12", 7+i)
			today := func(s string) string {
				return strings.NewReplacer("2026-10-12", "今天", "2026-10-11", "昨天").Replace(s)
			}
			night := "离线|" + today(from) + " 到 " + today(to) + "，8 小时 42 分"
			if i == 0 {
				night = "离线|更早 到 " + to
			}
			want := []rect{{"gone", "0%", "100%", ""}, {"on", "30%", "63.75%", "连着|" + today(to) + " 到 " + today(since) + "，15 小时 18 分"},
				{"gone", "0%", "30%", night}, {"gone", "93.75%", "6.25%", "离线|" + today(since) + " 到 " + today(until) + "，8 小时 42 分"}}
			if !slices.Equal(got, want) {
				t.Errorf("%s:\ngot  %+v\nwant %+v", n.text(), got, want)
			}
		}
		if want := []string{"6 日 周二", "7 日 周三", "8 日 周四", "9 日 周五", "10 日 周六", "11 日 周日", "今天"}; !slices.Equal(days, want) {
			t.Errorf("days: %q", days)
		}
		const summary = "断开过 7 次，最长 8 小时 42 分；连着但登录不了 1 次"
		wantText(t, "the summary", week.text(), summary, "今天 12:00 到 现在，连着，但登录不了 6 小时", "昨天 22:30 到 今天 07:12，离线 8 小时 42 分", "更早 到 2026-10-06 07:12，离线")
		if label := strips[0].attr("aria-label"); label != summary {
			t.Errorf("the strip is read out as %q", label)
		}

		// Each time in the list below the strips is one in the records.
		var recorded []string
		for _, n := range h.page(h.loggedIn(h.alice), "/log?machine=nightly&since=all").part("records").all(func(n node) bool { return n.Data == "li" }) {
			recorded = append(recorded, n.all(func(n node) bool { return n.Data == "time" })[0].text())
		}
		if n := len(recorded); n < 21 || recorded[0] != "12:00" || recorded[1] != "07:12" || recorded[2] != "22:30" {
			t.Errorf("records: %q", recorded)
		}

		wantText(t, "away", h.page(h.loggedIn(h.alice), "/m/away").part("week").text(), "断开过 1 次，最长超过 6 天 18 小时", "更早 到 现在，离线")
	})
}

func TestShortBreaksCanBeSeen(t *testing.T) {
	now := time.Date(2026, 10, 12, 18, 0, 0, 0, time.Local)
	w := lastWeek(now)
	at := func(hours float64) time.Time { return w.from.Add(time.Duration(hours * float64(time.Hour))) }
	end := now.Sub(w.from).Hours()
	segments := []ops.Segment{
		{From: w.from, To: at(10), State: ops.StateUnknown}, {From: at(10), To: at(10.01), State: ops.StateOffline}, {From: at(10.01), To: at(50), State: ops.StateOnline},
		{From: at(50), To: at(50.01), State: ops.StateOffline}, {From: at(50.01), To: at(51), State: ops.StateOnline}, {From: at(51), To: at(51.01), State: ops.StateOffline},
		{From: at(51.01), To: at(60), State: ops.StateOnline}, {From: at(60), To: at(61), State: ops.StateUnknown}, {From: at(61), To: at(end - 0.01), State: ops.StateOnline},
		{From: at(end - 0.01), To: now, State: ops.StateUnresponsive},
	}
	story := w.tell(segments)
	if story.Text != "断开过 2 次，最长不到 1 分钟；连着但登录不了 1 次" { // not counting the time until it first connected
		t.Errorf("in words: %s", story.Text)
	}
	doc := must(html.Parse(strings.NewReader(string(w.whole(segments, story.Text)))))
	got := rects(node{doc})
	want := []rect{
		{"gone", "6.17%", "30.86%", ""}, {"gone", "37.65%", "62.35%", ""}, // what is known
		{"on", "6.18%", "30.86%", ""}, {"on", "37.65%", "62.35%", ""}, // with what is covered next
		{"gone", "30.86%", "1.32%", ""},                             // two breaks an hour apart, 0.7% each at least
		{"gone", "99.3%", "0.7%", ""}, {"bad", "99.3%", "0.7%", ""}, // does not stick out
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestDaysWhenTheClocksChange(t *testing.T) {
	berlin := must(time.LoadLocation("Europe/Berlin"))
	before := time.Local
	time.Local = berlin
	defer func() { time.Local = before }()
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, berlin) // the 25th has 25 hours
	w := lastWeek(now)
	noon := func(day int) time.Time { return time.Date(2026, 10, day, 12, 0, 0, 0, berlin) }
	segments := []ops.Segment{{From: w.from, To: noon(25), State: ops.StateOnline}, {From: noon(25), To: noon(26), State: ops.StateOffline}, {From: noon(26), To: now, State: ops.StateOnline}}
	rows := w.rows(segments, w.from, "")
	if len(rows) != 7 || rows[4].Day != "25 日 周日" {
		t.Fatalf("rows: %+v", rows)
	}
	last := func(i int) rect {
		r := rects(node{must(html.Parse(strings.NewReader(string(rows[i].Strip))))})
		return r[len(r)-1]
	}
	if got := last(4); got.x != "52%" || got.width != "48%" { // 13 of 25 hours
		t.Errorf("the long day: %+v", got)
	}
	if got := last(5); got.x != "0%" || got.width != "50%" {
		t.Errorf("the day after: %+v", got)
	}
}

// ---- People and records ----

func TestPeoplePage(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		code := func(n node, i int) string { return n.all(func(n node) bool { return n.Data == "code" })[i].text() }
		words := func(s string) string { return strings.Join(strings.Fields(s), " ") }
		answer := func(what string, w *httptest.ResponseRecorder) node {
			t.Helper()
			page := parse(t, w)
			if w.Code != http.StatusOK || page.all(func(n node) bool { return n.attr("id") == "app" })[0].attr("data-address") != "/people" {
				t.Fatalf("%s: %d\n%.500s", what, w.Code, w.Body)
			}
			return page
		}
		first := answer("the first one", b.post("/people/add", "name", "carol", "key", keyLine(103, "carol@home")))
		wantText(t, "a new person", first.part("news").text(), "已加入成员 carol", "carol 现在什么都登录不了。", "ssh hop grant carol --group 分组", "ssh hop grant carol --machine 机器",
			"把 https://hop.example.com 发给对方", "!补装", "!现在登录不了，会显示没有成功")
		wantText(t, "the new person", first.all(class("person"))[1].text(), "carol成员，2026-10-01 加入")

		up := h.active("up", settingsOf("现场", "", ""))
		h.connect(up, hub.StateOnline, working())
		h.active("down", settingsOf("现场", "", ""))
		h.pending("waiting", ops.InviteOptions{})
		h.invite("invited", settingsOf("现场", "", ""))
		h.person("bob", 101, "bob@work")
		h.person("bob", 102, "")
		h.live.keys = map[string]bool{must(h.ops.People(h.ctx, h.alice))[1].Keys[0].Fingerprint: true}
		check(t, h.store.TouchKey(h.ctx, must(h.ops.People(h.ctx, h.alice))[0].Keys[0].Fingerprint, time.Now()))

		page := h.page(b, "/people")
		people := page.all(class("person"))
		wantText(t, "alice", people[0].text(), "alice管理员，这是你", "alice@laptop", "今天 09:00 用过", "加公钥", "!移除")
		wantText(t, "bob", people[1].text(), "bob管理员，2026-10-01 加入", "bob@workED25519，SHA256:", "正在使用", "没有注释的公钥", "还没用过", "移除")
		full := must(h.ops.People(h.ctx, h.alice))[1].Keys[0].Fingerprint // SHA256: and 43 characters
		if code := people[1].all(func(n node) bool { return n.Data == "code" })[0]; code.attr("title") != full || code.text() != full[:11]+"…"+full[46:] {
			t.Errorf("fingerprint %s, short for %s, want %s", code.text(), code.attr("title"), full)
		}
		wantText(t, "the page", page.text(), "成员只能登录开放给自己的机器，也只看得到这些", "!每个人都能登录", "!已加入", "!已移除", "!补装")

		must(h.ops.EditAccess(h.ctx, h.alice, "carol", ops.AccessEdit{AddGroups: []string{"现场"}}))
		group := []ops.Machine{h.machine("down"), h.machine("up")}
		key := answer("another key", b.post("/people/add", "key_for", "carol", "key", keyLine(104, "carol@work"))).part("news")
		wantText(t, "another key", key.text(), "已给 carol 加上这把公钥", "机器上有了这把公钥，carol 才能用它登录。", "down 现在登录不了", "!已加入", "!https", "!grant")
		if got := code(key, 0); got != words(ops.InstallKeysCommand("carol", group)) {
			t.Errorf("command: %s", got)
		}
		wantText(t, "loading the page again", h.page(b, "/people").text(), "!已给 carol")

		wantText(t, "asking", h.page(b, "/people?remove=carol").text(), "移除 carol？", "ssh hop person rm carol")
		h.live.set(up.ID, hub.Status{State: hub.StateOnline, Since: time.Now(), Check: working(), Logins: []hub.Login{{PersonID: h.idOf("carol"), Person: "carol"}}})
		removed := answer("removing", b.post("/people/remove", "name", "carol")).part("news")
		wantText(t, "removing", removed.text(), "已移除 carol", "carol 不能再通过 hop 登录任何机器。1 个正在进行的登录已经断开。", "carol 的公钥还留在机器上", "down 现在登录不了")
		if got := code(removed, 0); got != words(ops.RemoveKeysCommand([]string{"carol"}, group)) {
			t.Errorf("command: %s", got)
		}
		for _, path := range []string{"/people?removed=bob", "/people?added=bob", "/people?remove=alice", "/people?remove=nobody"} {
			wantText(t, path, h.page(b, path).text(), "!已移除", "!已加入", "!已给", "!之后不能再使用 hop")
		}
		wantText(t, "the form for a new person", h.page(b, "/people/new").text(), "加人", "请对方在自己的电脑上执行")
		wantText(t, "a key for me", h.page(b, "/people/new?key_for=alice").text(), "给 alice 加一把公钥", "请在要用的电脑上执行", "!名字")
		if w := b.get("/people/new?key_for=nobody"); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "没有叫 nobody 的人") {
			t.Errorf("a key for nobody: %d", w.Code)
		}
	})
}

func (h *hop) idOf(person string) int64 { return must(h.store.PersonByName(h.ctx, person)).ID }

// The command that installs keys is at the machine, for those who may log in to it.
func TestKeysOfAMachine(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		up := h.active("up", ops.InviteOptions{})
		h.connect(up, hub.StateOnline, working())
		h.active("down", ops.InviteOptions{})
		h.pending("waiting", ops.InviteOptions{})
		for name, unreachable := range map[string]string{"up": "!现在登录不了", "down": "down 现在登录不了"} {
			install := h.page(b, "/m/"+name).part("install")
			wantText(t, name, install.text(), "有人登录不了这台机器？", unreachable)
			want := strings.Join(strings.Fields(ops.InstallKeysCommand("--machine "+name, []ops.Machine{h.machine(name)})), " ")
			if got := install.all(func(n node) bool { return n.Data == "code" })[0].text(); got != want {
				t.Errorf("command: %s", got)
			}
		}
		wantText(t, "waiting", h.page(b, "/m/waiting").text(), "!有人登录不了这台机器？")
	})
}

// Another group can change who may log in. What is left to do is only shown now.
func TestMovingAMachineOnTheWeb(t *testing.T) {
	inHop(t, func(h *hop) {
		people := h.team()
		b := h.loggedIn(h.alice)
		must(h.ops.EditAccess(h.ctx, h.alice, "dave", ops.AccessEdit{AddGroups: []string{"码头"}}))
		m := h.machine("ctrl-0")
		h.live.dropped = []hub.Dropped{{PersonID: people.carol, MachineID: m.ID}}
		w := b.on("ctrl-0", "set", "group", "码头", "was_group", "现场")
		if w.Code != http.StatusOK {
			t.Fatalf("%d\n%.900s", w.Code, w.Body)
		}
		news := parse(t, w).part("news")
		wantText(t, "another group", news.text(), "已保存", "dave 现在也能登录这台机器。", "carol 不能再登录这台机器。1 个正在进行的登录已经断开。",
			"机器上有了 dave 的公钥才能登录。", "ssh hop keys --machine ctrl-0", "carol 的公钥还留在机器上", "/ hop:carol", "!现在登录不了")
		wantText(t, "afterwards", h.page(b, "/m/ctrl-0").part("side").text(), "分组码头", "!已保存", "!还要删除公钥")
		wantText(t, "nobody is affected", b.follow(b.on("lab-1", "set", "group", "新的")).part("news").text(), "已保存", "!登录")
	})
}

func TestRecords(t *testing.T) {
	inHop(t, func(h *hop) {
		m := h.active("m", ops.InviteOptions{})
		other := h.active("other", ops.InviteOptions{})
		h.at("2026-10-05 08:00")
		for range 450 {
			h.record(store.EventKeyReused, 0, m, nil)
		}
		h.at("2026-10-20 23:59")
		h.record(store.EventLogin, h.alice, other, nil)
		h.at("2026-10-21 09:00")
		b := h.loggedIn(h.alice)
		lines := func(path string) (texts []string, days string, older string) {
			page := h.page(b, path).part("records")
			for _, n := range page.all(func(n node) bool { return n.Data == "li" }) {
				texts = append(texts, n.text())
			}
			for _, n := range page.all(class("day")) {
				days += n.text() + " "
			}
			for _, n := range page.all(class("btn")) {
				older = n.attr("href")
			}
			return texts, days, older
		}
		texts, days, older := lines("/log")
		if want := []string{"09:00alice 登录了网页", "23:59otheralice 开始登录"}; !slices.Equal(texts, want) || days != "今天 昨天 " || older == "" {
			t.Errorf("a week: %q on %s, then %s", texts, days, older)
		}
		if texts, _, _ := lines("/log?since=1"); len(texts) != 1 {
			t.Errorf("today: %q", texts)
		}
		// Going on to older ones leads through everything, each once.
		total := len(must(h.ops.Events(h.ctx, h.alice, store.EventFilter{})))
		seen, pages := len(texts), 1
		for older != "" {
			u := must(url.Parse(older))
			if u.Query().Get("since") != "all" {
				t.Fatalf("the older ones are at %s", older)
			}
			texts, _, older = lines(older)
			if len(texts) > recordsPerPage {
				t.Fatalf("%d on one page", len(texts))
			}
			seen += len(texts)
			pages++
		}
		if seen != total || pages != 4 {
			t.Errorf("saw %d of %d records on %d pages", seen, total, pages)
		}
		if texts, _, older := lines("/log?machine=m&since=all&kind=link"); len(texts) != recordsPerPage || !strings.Contains(older, "machine=m") || !strings.Contains(older, "kind=link") {
			t.Errorf("of one machine and kind: %d, then %s", len(texts), older)
		}
		if texts, _, older := lines("/log?machine=m&since=all&kind=enroll"); len(texts) != 3 || older != "" || texts[0] != "09:00malice 核对通过，允许接入" {
			t.Errorf("enrolling: %q, then %s", texts, older)
		}
		for _, path := range []string{"/log?since=1&kind=people", "/log?machine=nobody"} {
			wantText(t, path, h.page(b, path).text(), "这个范围里没有记录。")
		}
		for _, path := range []string{"/log?before=x", "/log?before=1-x", "/log?since=x&kind=y"} {
			if texts, _, _ := lines(path); len(texts) != 2 {
				t.Errorf("%s: %q", path, texts)
			}
		}
		if got := h.page(b, "/log?machine=other&kind=link&since=30").all(func(n node) bool {
			return n.Data == "option" && slices.ContainsFunc(n.Attr, func(a html.Attribute) bool { return a.Key == "selected" })
		}); len(got) != 3 ||
			got[0].text() != "最近 30 天" || got[1].text() != "other" || got[2].text() != "上下线" {
			t.Errorf("chosen: %d", len(got))
		}
	})
}

// Every kind of event must be found under one of the choices.
func TestEveryKindOfEventCanBeChosen(t *testing.T) {
	source := regexp.MustCompile(`(?m)^\s+Event\w+\s+= "(\w+)"`)
	var known []string
	for _, k := range kindsOfEvents {
		known = append(known, k.kinds...)
	}
	found := source.FindAllStringSubmatch(string(must(os.ReadFile("../store/events.go"))), -1)
	if len(found) < 20 {
		t.Fatalf("found only %d kinds of events", len(found))
	}
	for _, m := range found {
		if n := len(slices.DeleteFunc(slices.Clone(known), func(k string) bool { return k != m[1] })); n != 1 {
			t.Errorf("%s is in %d of the choices", m[1], n)
		}
	}
}

// ---- Special characters ----

// shape is the page without what people wrote: the elements and the names of
// their attributes, and the values that a browser acts on.
func shape(n node) string {
	var b strings.Builder
	for d := range n.Descendants() {
		if d.Type != html.ElementNode {
			continue
		}
		b.WriteString("\n" + d.Data)
		for _, a := range d.Attr {
			b.WriteString(" " + a.Key)
			switch a.Key {
			case "class", "type", "name", "method", "data-part":
				b.WriteString("=" + a.Val)
			}
		}
	}
	return b.String()
}

func TestSpecialCharactersAreOnlyText(t *testing.T) {
	const hostile = `"'><script>alert(1)</script></svg></title></textarea><img src=x onerror=alert(1)>{{.}}&lt;` + "`" + `javascript:`
	pages := func(group, note, comment, reported string) map[string]node {
		out := map[string]node{}
		inHop(t, func(h *hop) {
			code := h.invite("m", settingsOf(group, "", note))
			res := must(h.ops.Enroll(h.ctx, ops.EnrollRequest{Code: code, Key: testKey(1), RemoteIP: "192.0.2.1", Hostname: reported, OS: reported, Arch: reported, HostKeys: []string{keyLine(200, "")}}))
			b := h.loggedIn(h.alice)
			out["pending"] = h.page(b, "/")
			m := must(h.ops.Confirm(h.ctx, h.alice, "m", res.CheckCode)).Machine
			h.connect(m, hub.StateOnline, working(), hub.Login{Person: "alice"})
			h.person("bob", 101, comment)
			must2(h.ops.Update(h.ctx, h.alice, "m", ops.Settings{Note: new(note + " ")}))
			for _, path := range []string{"/", "/m/m?ask=revoke", "/m/m?edit=1", "/new?name=m", "/people?remove=bob", "/log", "/?q=" + url.QueryEscape(note),
				"/m/m?q=" + url.QueryEscape(note), "/log?machine=" + url.QueryEscape(note), "/m/" + url.PathEscape(note[:3]) + "x"} {
				key, _, _ := strings.Cut(path, url.QueryEscape(note[:3]))
				w := b.get(path)
				out[key] = parse(t, w)
				if strings.Contains(w.Body.String(), "ZgotmplZ") {
					t.Errorf("%s: a template puts text where it cannot go", key)
				}
			}
			must(h.ops.Revoke(h.ctx, h.alice, "m"))
			out["revoked"] = h.page(b, "/m/m")
			out["again"] = h.page(b, "/new?name=m")
		})
		return out
	}
	harmless, got := pages("group", "words", "words", "words"), pages(`<b>"'&`, hostile, hostile, hostile)
	if len(got) < 10 {
		t.Fatalf("only %d pages", len(got))
	}
	for path, want := range harmless {
		if g, w := shape(got[path]), shape(want); g != w {
			t.Errorf("%s has other elements:\n%s", path, difference(g, w))
		}
	}
	wantText(t, "the note", got["/"].part("rows").text(), strings.Join(strings.Fields(hostile), " "))
	wantText(t, "the comment", got["/people?remove=bob"].text(), hostile[:40])
}

func must2[A, B any](_ A, _ B, err error) {
	if err != nil {
		panic(err)
	}
}

func difference(a, b string) string {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range min(len(x), len(y)) {
		if x[i] != y[i] {
			return fmt.Sprintf("element %d is <%s>, want <%s>", i, x[i], y[i])
		}
	}
	return fmt.Sprintf("%d elements, want %d", len(x), len(y))
}

// ---- Keeping an open page up to date ----

func TestPollsAreOnlyAnsweredWhenSomethingHasChanged(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		h.invite("m", ops.InviteOptions{})
		first := b.poll("/m/m")
		tag := first.Header().Get("ETag")
		if first.Code != http.StatusOK || tag == "" {
			t.Fatalf("%d, tag %q", first.Code, tag)
		}
		if got := b.get("/m/m").Header().Get("ETag"); got != "" {
			t.Errorf("a page that is opened has the tag %s", got)
		}
		for _, known := range []string{tag, "W/" + tag} { // proxies that compress make it weak
			b.header.Set("If-None-Match", known)
			if w := b.poll("/m/m"); w.Code != http.StatusNotModified || w.Body.Len() > 0 {
				t.Errorf("%s: %d, %d bytes", known, w.Code, w.Body.Len())
			}
		}
		for what, change := range map[string]func(){
			"another machine": func() { h.invite("n", ops.InviteOptions{}) }, "the machine": func() { h.enroll(h.invite("m", ops.InviteOptions{})) },
		} {
			change()
			w := b.poll("/m/m")
			if w.Code != http.StatusOK || w.Header().Get("ETag") == tag {
				t.Errorf("%s has changed: %d", what, w.Code)
			}
			b.header.Set("If-None-Match", w.Header().Get("ETag"))
		}
	})
}

// ---- Speed ----

// 100 machines that go on and off 20 times a day, for three months.
func TestManyMachinesAreQuick(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hop.db")
	empty := must(store.Create(path))
	alice := made(empty.AddPerson(t.Context(), "alice", testKey(100), "", anAdmin, 0, time.Now())).ID
	check(t, empty.Close())
	db := must(sql.Open("sqlite", path))
	begin := time.Now().Add(-90 * 24 * time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")
	for _, statement := range []string{
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 100)
INSERT INTO machines (id, name, group_name, status, login_user, created_at, enrolled_at, confirmed_at)
SELECT i, 'machine-' || i, 'group-' || (i % 7), 'active', 'root', ?1, ?1, ?1 FROM n`,
		`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i < 90 * 20 - 1)
INSERT INTO presence (machine_id, online_at, offline_at, reason)
SELECT m.id, strftime('%Y-%m-%dT%H:%M:%fZ', ?1, (i * 72 + m.id) || ' minutes'), strftime('%Y-%m-%dT%H:%M:%fZ', ?1, (i * 72 + m.id + 65) || ' minutes'), 'timeout' FROM n, machines m`,
		`INSERT INTO events (at, kind, machine_id, detail) SELECT online_at, 'online', machine_id, '{"ip":"192.0.2.1"}' FROM presence WHERE ?1 <> '' ORDER BY online_at`,
		`INSERT INTO events (at, kind, machine_id) SELECT strftime('%Y-%m-%dT%H:%M:%fZ', online_at, '1 seconds'), 'sshd_down', machine_id FROM presence WHERE id % 5 = 0 AND ?1 <> ''`,
	} {
		_, err := db.Exec(statement, begin)
		check(t, err)
	}
	check(t, db.Close())
	st := must(store.Open(path))
	defer st.Close()
	live := &fakeLive{status: map[int64]hub.Status{}}
	h := &hop{T: t, ctx: t.Context(), store: st, live: live, ops: ops.New(st, live, "https://hop.example.com")}
	h.handler = must(newSite(siteConfig(h.ops, st))).handler()
	b := h.loggedIn(alice)
	for _, path := range []string{"/", "/m/machine-50", "/people", "/log", "/log?machine=machine-3&since=all&kind=people"} {
		fastest := time.Hour
		size := 0
		for range 3 {
			begin := time.Now()
			w := b.get(path)
			fastest = min(fastest, time.Since(begin))
			size = w.Body.Len()
			if w.Code != http.StatusOK {
				t.Fatalf("%s: %d", path, w.Code)
			}
		}
		t.Logf("%s takes %v, %d KB", path, fastest.Round(time.Millisecond), size>>10)
		if fastest > 200*time.Millisecond {
			t.Errorf("%s takes %v", path, fastest)
		}
	}
}
