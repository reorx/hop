package httpd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

func (b *browser) settings(name string) *filled {
	b.h.Helper()
	return b.form(b.h.page(b, "/m/"+name+"?edit=1"), "/m/"+name+"/set")
}

func (b *browser) newDirect() *filled {
	b.h.Helper()
	return b.form(b.h.page(b, "/new?how=direct"), "/add")
}

func TestAddingAMachineOnTheWeb(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		wantText(t, "without machines", h.page(b, "/").text(), "hop 能直接连到的机器，填地址就能加入，不用在机器上执行命令。")
		h.active("lab-1", settingsOf("现场", "", ""))
		must(h.ops.AddPerson(h.ctx, h.alice, "carol", []byte(keyLine(102, "")), ops.AccessEdit{AddGroups: []string{"现场"}}))

		usual, direct := h.page(b, "/new"), h.page(b, "/new?how=direct")
		wantText(t, "the usual form", usual.part("side").text(), "hop 能直接连到这台机器吗？", "不能，或者不确定", "机器要能访问外网，系统是带 systemd 的 Linux。", "生成接入命令", "!主机公钥", "!连接并加入")
		wantText(t, "the form for an address", direct.part("side").text(), "hop 能直接连到这台机器吗？", "域名或 IP。端口不是 22 时写在后面", "hop 用它确认连到的就是这台机器", "连接并加入",
			"ssh root@地址 'cat /etc/ssh/ssh_host_*_key.pub'", "!生成接入命令", "!systemd")
		for how, page := range map[string]node{"dial": usual, "direct": direct} {
			for _, n := range page.all(func(n node) bool { return n.attr("name") == "how" }) {
				if n.has("checked") != (n.attr("value") == how) {
					t.Errorf("%s: %s is chosen: %v", how, n.attr("value"), n.has("checked"))
				}
			}
		}

		form := b.newDirect().set("name", "Cloud-3").set("address", "cloud-3.example.com:2222").set("user", "ubuntu").set("group", "现场").set("host_key", keyLine(199, "root@cloud-3"))
		w := form.save()
		side := parse(t, w).part("side")
		if at := parse(t, w).all(func(n node) bool { return n.attr("id") == "app" })[0].attr("data-address"); w.Code != http.StatusOK || at != "/m/cloud-3" {
			t.Fatalf("%d at %s\n%s", w.Code, at, side.text())
		}
		wantText(t, "added", side.text(), "已加入 cloud-3", "hop 连上了它，主机公钥一致。现在能以 ubuntu 登录的：alice（管理员），carol（开放了分组 现场）。", "还要补装公钥。机器上有了 alice、carol 的公钥才能登录。",
			"ssh hop keys --machine cloud-3", "ubuntu@cloud-3.hop", "ssh ubuntu@cloud-3.hop", "可以登录", "刚刚检查过，每 5 分钟一次。", "地址cloud-3.example.com:2222，由 hop 直接连接", "加入时间2026-10-01",
			"!来源地址", "!主机名", "!系统", "!接入时间", "!现在登录不了", "!bash")
		wantText(t, "loading the page again", h.page(b, "/m/cloud-3").text(), "!已加入", "!补装公钥。")
		wantText(t, "the list", h.page(b, "/?q=EXAMPLE.com").part("rows").text(), "cloud-3", "!lab-1")

		// The next check does not work: that is part of the result.
		h.live.watching = hub.Status{State: hub.StateUnresponsive, Check: &hub.Check{}}
		wantText(t, "added, but it does not answer", parse(t, b.newDirect().set("name", "cloud-4").set("address", "192.0.2.4").set("host_key", keyLine(199, "")).save()).part("news").text(),
			"主机公钥一致，但现在登录不了：登录服务没响应。能登录它的：alice（管理员）。", "cloud-4 现在登录不了")
	})
}

// What is wrong is written below the field that has it, and what was typed is still there.
func TestMachinesThatCannotBeAdded(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		h.active("act", ops.InviteOptions{})
		h.invite("inv", ops.InviteOptions{})
		h.pending("pend", ops.InviteOptions{})
		h.direct("near", "192.0.2.9", ops.InviteOptions{})
		h.live.probed = nil
		const private = "-----BEGIN OPENSSH PRIVATE KEY-----\nc2VjcmV0c2VjcmV0\n-----END OPENSSH PRIVATE KEY-----"
		good := func(more ...string) []string {
			return append([]string{"name", "cloud-3", "address", "192.0.2.31", "user", "ubuntu", "note", "west wing", "group", "", "until", "", "host_key", keyLine(199, "")}, more...)
		}
		with := func(field, value string) []string {
			f := good()
			for i := 0; i < len(f); i += 2 {
				if f[i] == field {
					f[i+1] = value
				}
			}
			return f
		}
		before := h.snapshot()
		for _, c := range []struct {
			what   string
			fields []string
			probe  error
			want   []string
			wrong  string
		}{
			{"nothing", nil, nil, []string{"请填一个名字", "请填 hop 要连接的地址", "请粘贴主机公钥。没有它，hop 不能确认连到的是不是这台机器"}, "name address host_key"},
			{"a strange address", with("address", "https://192.0.2.31"), nil, []string{"地址写成 cloud-3.example.com 或 192.0.2.31。"}, "address"},
			{"a user in the address", with("address", "root@192.0.2.31"), nil, []string{"地址里不能有 @"}, "address"},
			{"not a key", with("host_key", "hello"), nil, []string{"第 1 行不是主机公钥"}, "host_key"},
			{"a private key", with("host_key", private), nil, []string{"收到的是私钥，不是公钥。hop 没有保存它。这里要的是主机公钥", "!c2VjcmV0"}, "host_key"},
			{"a private key as a note", with("note", private), nil, []string{"!c2VjcmV0", "收到的是私钥"}, "note"},
			{"a machine of that name", with("name", "act"), nil, []string{"已经有一台叫 act 的机器，换一个名字"}, "name"},
			{"an invitation of that name", with("name", "inv"), nil, []string{"inv 已经有一条接入命令，还没有机器执行。要用这个名字，就先打开它作废那条命令"}, "name"},
			{"one of that name that waits", with("name", "pend"), nil, []string{"pend 已经执行过接入命令，正在等你确认，换一个名字"}, "name"},
			{"another machine there", good(), hub.ErrHostKey, []string{"192.0.2.31 的主机公钥和你给的不一样，没有加入。"}, "host_key"},
			{"nobody there", good(), hub.ErrUnreachable, []string{"hop 连不上 192.0.2.31，没有加入。检查地址和端口，再看机器的防火墙有没有放行 hop。"}, "address"},
			{"no sshd there", good(), hub.ErrNotListening, []string{"192.0.2.31 拒绝了 hop 的连接，没有加入。"}, "address"},
		} {
			h.live.probing = c.probe
			w := b.post("/add", c.fields...)
			page := parse(t, w)
			wantText(t, c.what, page.part("side").text(), append(c.want, "连接并加入")...)
			for _, s := range c.want {
				if absent, ok := strings.CutPrefix(s, "!"); ok && strings.Contains(w.Body.String(), absent) {
					t.Errorf("%s: %q is in the page", c.what, absent)
				}
			}
			var wrong []string
			for _, n := range page.all(func(n node) bool { return n.attr("aria-invalid") == "true" }) {
				wrong = append(wrong, n.attr("name"))
			}
			if got := strings.Join(wrong, " "); got != c.wrong || w.Code != http.StatusUnprocessableEntity {
				t.Errorf("%s: %d, marks %q, want %q", c.what, w.Code, got, c.wrong)
			}
			if form := b.form(page, "/add"); len(c.fields) > 0 && c.wrong != "note" && !strings.Contains(strings.Join(form.sent(), "\n"), "west wing") {
				t.Errorf("%s: the form comes back with %q", c.what, form.sent())
			}
		}
		if h.snapshot() != before {
			t.Error("something was saved")
		}
		if n := len(h.live.probed); n != 3 { // those that were refused there
			t.Errorf("tried %d addresses: %q", n, h.live.probed)
		}
	})
}

func TestPagesOfDirectMachines(t *testing.T) {
	inHop(t, func(h *hop) {
		ubuntu := settingsOf("现场", "", "")
		ubuntu.User = new("ubuntu")
		m := h.direct("cloud-3", "cloud-3.example.com:2222", ubuntu)
		must(h.ops.AddPerson(h.ctx, h.alice, "carol", []byte(keyLine(102, "")), ops.AccessEdit{AddGroups: []string{"现场"}, AddMachines: []string{"cloud-3"}}))
		admin, member := h.loggedIn(h.alice), h.loggedIn(h.idOf("carol"))
		at := func(ago time.Duration, c hub.Check) *hub.Check { c.At = time.Now().Add(-ago); return &c }
		const again = "有人登录或者点“立刻检查”，hop 都会马上再连一次，连得上就当场恢复。"
		for _, c := range []struct {
			status          hub.Status
			alice, carol    []string
			checked, result string // on the button and after pressing it
		}{
			{hub.Status{State: hub.StateConnecting}, []string{"正在检查", "!刚连上", "!立刻检查"}, []string{"正在检查", "!刚连上"}, "", ""},
			{hub.Status{State: hub.StateOnline, Check: at(3*time.Minute, hub.Check{OK: true, HostKeyOK: true})}, []string{"可以登录", "ssh ubuntu@cloud-3.hop"}, []string{"ssh ubuntu@cloud-3.hop", "!地址"},
				"3 分钟前检查过，每 5 分钟一次。", "检查过了，登录服务正常"},
			{hub.Status{State: hub.StateOnline, Check: at(0, hub.Check{OK: true})}, []string{"主机密钥和加入时不同", "再用同一个名字重新加入；说不清楚，就不要登录", "!重新接入"}, []string{"先不要登录"}, "刚刚检查过，每 5 分钟一次。", ""},
			{hub.Status{State: hub.StateUnresponsive, Check: at(time.Minute, hub.Check{})}, []string{"登录服务没响应", "hop 能访问到这台机器，但机器上的 sshd 没有回应", again}, []string{"hop 能访问到这台机器，但它的登录服务没有回应。", "!sshd"},
				"1 分钟前检查过，每 1 分钟一次。", "检查过了，登录服务仍然没响应"},
			{hub.Status{State: hub.StateUnresponsive, Check: at(0, hub.Check{Refused: "Not allowed at this time"})}, []string{"暂时拒绝登录", "最长 10 分钟后自动恢复"}, []string{"最长 10 分钟后自动恢复"}, "刚刚检查过", "检查过了，仍然暂时拒绝登录"},
			{hub.Status{State: hub.StateUnresponsive, Check: at(0, hub.Check{Unreachable: true})}, []string{"hop 刚才没能连上它，30 秒后再试一次", "!sshd 没有回应"}, []string{"hop 刚才没能连上它"}, "刚刚检查过，30 秒后再试一次。", "又连了一次，没有连上，30 秒后再试"},
			{hub.Status{State: hub.StateOffline, Check: at(2*time.Minute, hub.Check{Unreachable: true})}, []string{"离线", "hop 连不上 cloud-3.example.com:2222。可能是机器关机、断网，或者防火墙不让 hop 访问这个端口。", again, "!bash", "!重新接入"},
				[]string{"hop 连不上它，可能是关机或断网。", "!cloud-3.example.com"}, "2 分钟前检查过，每 1 分钟一次。", "又连了一次，还是连不上"},
		} {
			c.status.Since = time.Now()
			h.live.set(m.ID, c.status)
			what := string(c.status.State)
			side := h.page(admin, "/m/cloud-3").part("side")
			wantText(t, what, side.text(), append(c.alice, c.checked, "加入时间2026-10-01", "!来源地址", "!接入时间")...)
			wantText(t, what+" for a member", h.page(member, "/m/cloud-3").part("side").text(), append(c.carol, "!example.com", "!alice")...)
			if c.result != "" {
				if (len(side.all(func(n node) bool { return n.attr("action") == "/m/cloud-3/check" })) == 1) != (c.checked != "") {
					t.Errorf("%s: there is no button to check it", what)
				}
				wantText(t, what+", checked", admin.follow(admin.on("cloud-3", "check")).part("news").text(), c.result)
			}
		}

		wantText(t, "revoking", h.page(admin, "/m/cloud-3?ask=revoke").part("revoke").text(), "吊销 cloud-3？", "之后 hop 不再连接它。", "得重新加入", "单独开放给 carol 的授权也会去掉，用同一个名字重新加入后要再开放。",
			"吊销只管经过 hop 的登录。机器上还留着大家的公钥，能直接访问到它的人仍然可以登录。", "!重新接入", "!连上来")
		page := admin.follow(admin.on("cloud-3", "revoke")).part("side")
		wantText(t, "revoked", page.text(), "alice 手动吊销。hop 不再连接它。", "用这个名字重新加入", "!密钥已经永久作废", "!重新接入")
		back := page.all(func(n node) bool { return n.Data == "a" && strings.Contains(n.text(), "重新加入") })[0].attr("href")
		again2 := admin.form(h.page(admin, back), "/add")
		sent := strings.Join(again2.sent(), " ")
		if !strings.Contains(sent, "name cloud-3 ") || !strings.Contains(sent, "address cloud-3.example.com:2222 ") || !strings.Contains(sent, "user ubuntu ") || !strings.Contains(sent, "group 现场 ") {
			t.Errorf("the form for the same name at %s: %s", back, sent)
		}
	})
}

func TestChangingTheAddress(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		h.direct("cloud-3", "192.0.2.31", ops.InviteOptions{})
		h.active("lab-1", ops.InviteOptions{})
		wantText(t, "a machine that connects to hop", h.page(b, "/m/lab-1?edit=1").text(), "修改资料", "!地址")
		wantText(t, "the form", h.page(b, "/m/cloud-3?edit=1").text(), "地址hop 会先连一次，主机公钥和加入时一样才保存。重装过系统的机器公钥会变，要吊销后重新加入")

		h.live.probed = nil
		wantText(t, "nothing", b.follow(b.settings("cloud-3").save()).text(), "没有改动")
		wantText(t, "only the note", b.follow(b.settings("cloud-3").set("note", "x").save()).text(), "已保存")
		if len(h.live.probed) > 0 {
			t.Errorf("tried %q", h.live.probed)
		}
		for want, probe := range map[string]error{
			"192.0.2.32 的主机公钥和这台机器加入时的不一样，地址没有改。": hub.ErrHostKey, "hop 连不上 192.0.2.32，地址没有改。": hub.ErrUnreachable,
		} {
			h.live.probing = probe
			w := b.settings("cloud-3").set("address", "192.0.2.32").set("note", "y").save()
			field := parse(t, w).all(func(n node) bool { return n.attr("aria-invalid") == "true" })
			if wantText(t, want, parse(t, w).part("side").text(), want, "修改资料"); w.Code != http.StatusUnprocessableEntity || len(field) != 1 || field[0].attr("name") != "address" || field[0].attr("value") != "192.0.2.32" {
				t.Errorf("%d, %d fields are marked", w.Code, len(field))
			}
		}
		if m := h.machine("cloud-3"); m.Address != "192.0.2.31:22" || m.Note != "x" {
			t.Errorf("now at %s, %s", m.Address, m.Note)
		}
		h.live.probing = nil
		wantText(t, "another address", b.follow(b.settings("cloud-3").set("address", "Cloud-3.example.com:2222").save()).text(), "已保存", "cloud-3.example.com:2222，由 hop 直接连接")
	})
}

func TestWhenToTellThatAMachineIsAway(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		h.active("m", ops.InviteOptions{})
		choices := func() (all []string, chosen string) {
			for _, n := range h.page(b, "/m/m?edit=1").all(func(n node) bool { return n.attr("name") == "alert_after" }) {
				for _, o := range n.all(func(o node) bool { return o.Data == "option" }) {
					all = append(all, o.text())
					if o.has("selected") {
						chosen = o.text()
					}
				}
			}
			return all, chosen
		}
		want := func(what, options, chosen, about string) {
			t.Helper()
			all, now := choices()
			if got := strings.Join(all, " "); got != options || now != chosen {
				t.Errorf("%s: %s, chosen %s", what, got, now)
			}
			wantText(t, what, h.page(b, "/m/m").part("about").text(), "通知"+about)
		}
		set := func(value string) { must2(h.ops.Update(h.ctx, h.alice, "m", ops.Settings{AlertAfter: &value})) }
		want("without alerts", "", "", "hop 没有开启通知")
		alerts := &fakeAlerts{}
		h.ops.UseAlerts(alerts)
		want("without those about machines that are away", "", "", "hop 没有开启离线的通知")
		alerts.after = 10 * time.Minute
		want("as usual", "10 分钟（默认） 1 小时 12 小时 1 天 不通知", "10 分钟（默认）", "断开 10 分钟后通知")
		set("90m")
		want("set with the command", "10 分钟（默认） 1 小时 12 小时 1 天 1 小时 30 分 不通知", "1 小时 30 分", "断开 1 小时 30 分后通知")
		set("2d")
		want("days", "10 分钟（默认） 1 小时 12 小时 1 天 2 天 不通知", "2 天", "断开 2 天后通知")
		wantText(t, "saving it as it is", b.follow(b.settings("m").save()).text(), "没有改动")
		set("24h")
		want("a day", "10 分钟（默认） 1 小时 12 小时 1 天 不通知", "1 天", "断开 1 天后通知")
		set("never")
		want("never", "10 分钟（默认） 1 小时 12 小时 1 天 不通知", "不通知", "断开后不通知")
		alerts.after = time.Hour
		set("default")
		want("another default", "1 小时（默认） 12 小时 1 天 不通知", "1 小时（默认）", "断开 1 小时后通知")
		if w := b.settings("m").set("alert_after", "soon").save(); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "断开多久才通知，要写成") {
			t.Errorf("made up: %d", w.Code)
		}
	})
}

// ---- Alerts ----

func bellOf(t *testing.T, w *httptest.ResponseRecorder) node {
	t.Helper()
	return parse(t, w).part("bell")
}

func TestAlertsThatDoNotArrive(t *testing.T) {
	inHop(t, func(h *hop) {
		h.active("m", ops.InviteOptions{})
		b := h.loggedIn(h.alice)
		wantText(t, "without alerts", h.page(b, "/").text(), "没有开启通知，机器断开时不会告诉你。由部署 hop 的人在启动参数里设置。", "!发一条测试通知")
		if w := b.post("/notify/test"); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "hop 没有开启通知") {
			t.Errorf("a test without alerts: %d", w.Code)
		}
		alerts := &fakeAlerts{after: 10 * time.Minute}
		h.ops.UseAlerts(alerts)
		page := h.page(b, "/")
		wantText(t, "with alerts", page.text(), "发一条测试通知", "!没有开启通知", "!起一直发不出去")
		fine := page.part("bell").attr("data-state")

		sent := bellOf(t, b.post("/notify/test"))
		wantText(t, "a test", sent.text(), "测试通知已经发出，看看手机收到没有。", "知道了")
		if alerts.tests != 1 || sent.attr("data-state") != fine {
			t.Errorf("%d tests; the next poll takes the answer away: %q, %q", alerts.tests, sent.attr("data-state"), fine)
		}
		wantText(t, "the next page", h.page(b, "/").part("bell").text(), "!测试通知")

		// One that fails is not a trouble yet, but whoever asked gets to know.
		alerts.err = &hub.RefusedError{Line: "x"}
		wantText(t, "a test that fails", bellOf(t, b.post("/notify/test")).text(), "测试通知没有送到。原因：", "知道了", "!起一直发不出去")

		h.at("2026-10-01 12:40")
		alerts.trouble = ops.AlertTrouble{Since: time.Now(), Reason: "ntfy 服务器 10 秒内没有回应"}
		for _, path := range []string{"/", "/m/m", "/m/m?edit=1", "/new", "/people", "/people/new", "/log"} {
			bell := h.page(b, path).part("bell")
			wantText(t, path, bell.text(), "通知从今天 12:40 起一直发不出去。原因：ntfy 服务器 10 秒内没有回应。修好之前，机器出了问题你收不到通知。", "发一条测试通知", "!知道了")
			if bell.attr("data-state") == fine {
				t.Errorf("%s: an open page does not notice", path)
			}
		}
		again := bellOf(t, b.post("/notify/test"))
		wantText(t, "another try", again.text(), "刚才又试了一次，还是不行：")
		if again.attr("data-state") != h.page(b, "/").part("bell").attr("data-state") {
			t.Error("the next poll takes the answer away")
		}
		alerts.trouble.Reason, alerts.trouble.Partly = "webhook 服务器返回 502（ntfy 正常）", true
		wantText(t, "one of two", h.page(b, "/").part("bell").text(), "通知从今天 12:40 起有一处一直发不出去。原因：webhook 服务器返回 502（ntfy 正常）。修好之前，机器出了问题，只有正常的那一个会收到通知。", "!你收不到通知")
	})
}

// ---- What an open page notices ----

// The script puts another page in place of the whole one when somebody else is
// looking at it, or when they may not see it any more.
func TestOpenPagesNoticeWhatTheirViewerMayDo(t *testing.T) {
	inHop(t, func(h *hop) {
		people := h.team()
		app := func(w *httptest.ResponseRecorder) (viewer, refused string) {
			n := parse(t, w).all(func(n node) bool { return n.attr("id") == "app" })[0]
			return n.attr("data-viewer"), n.attr("data-refused")
		}
		bob, carol := h.loggedIn(people.bob), h.loggedIn(people.carol)
		admin, open := app(bob.poll("/people"))
		if other, _ := app(h.loggedIn(h.alice).poll("/people")); admin == other || admin == "" || open != "" {
			t.Errorf("bob is %q, alice %q; refused %q", admin, other, open)
		}
		must(h.ops.EditAccess(h.ctx, h.alice, "bob", ops.AccessEdit{Role: store.RoleMember}))
		for _, path := range []string{"/", "/people", "/people/access?name=carol", "/log", "/m/lab-1"} {
			w := bob.poll(path)
			viewer, refused := app(w)
			if viewer == admin || (refused != "") != (path != "/") {
				t.Errorf("%s: %d, the viewer is %q, refused %q", path, w.Code, viewer, refused)
			}
			if part := len(parse(t, w).all(func(n node) bool { return n.attr("data-part") == "bell" })); part != 0 {
				t.Errorf("%s: there are alerts for a member", path)
			}
		}

		// While carol has other machines, the list stays and only what is beside it goes.
		state := func(w *httptest.ResponseRecorder) string { return parse(t, w).part("side").attr("data-state") }
		before := state(carol.poll("/m/ctrl-0"))
		must(h.ops.EditAccess(h.ctx, h.alice, "carol", ops.AccessEdit{AddMachines: []string{"ctrl-1"}, DropGroups: []string{"现场"}}))
		w := carol.poll("/m/ctrl-0")
		if state(w) == before || w.Code != http.StatusNotFound {
			t.Errorf("%d", w.Code)
		}
		wantText(t, "taken away", parse(t, w).text(), "没有叫 ctrl-0 的机器，或者没有开放给你。需要登录它的话，请管理员开放。", "ctrl-1")
		must(h.ops.EditAccess(h.ctx, h.alice, "carol", ops.AccessEdit{DropMachines: []string{"ctrl-1"}}))
		if _, refused := app(carol.poll("/m/ctrl-0")); refused == "" {
			t.Error("the last one was taken away, and the open page does not notice")
		}
		// What was refused when it was sent stays on the screen until somebody goes on.
		_, asked := app(bob.poll("/people"))
		if _, sent := app(bob.post("/people/remove", "name", "carol")); sent == asked || sent == "" {
			t.Errorf("sent: %q, opened: %q", sent, asked)
		}
	})
}
