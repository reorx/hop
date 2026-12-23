package httpd

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// enrollAs is a machine that user has set up without root, or without systemd.
func (h *hop) enrollAs(code, user, startup string) (check string) {
	h.Helper()
	h.next++
	return must(h.ops.Enroll(h.ctx, ops.EnrollRequest{Code: code, Key: testKey(h.next), RemoteIP: "203.0.113.9", Hostname: "edge-node-01",
		OS: "Debian 12", Arch: "x86_64", HostKeys: []string{keyLine(200+h.next, "")}, User: user, Startup: startup, InsteadOf: "root"})).CheckCode
}

func (h *hop) activeOf(name string, o ops.InviteOptions, user, startup string) ops.Machine {
	h.Helper()
	return must(h.ops.Confirm(h.ctx, h.alice, name, h.enrollAs(h.invite(name, o), user, startup))).Machine
}

const (
	asDeploy   = "在机器上用 deploy 执行"
	asRoot     = "在机器上用 root 执行"
	onlyDeploy = "这台机器是用 deploy 接入的，放行后以 deploy 登录，不能以 root 登录。"
	byHand     = "开机自启没有，重启后要有人在机器上启动一次"
	startIt    = "~/.config/hop/dial"
	checkIt    = "bash -s -- --check"
)

// commands are those to copy, each with what is said above it.
func (n node) commands() (out []string) {
	for _, c := range n.all(class("run")) {
		where := c.all(func(n node) bool { return n.Data == "b" })[0].text()
		out = append(out, where+": "+c.all(func(n node) bool { return n.Data == "code" })[0].text())
	}
	return out
}

func TestTheInviteCommandSaysWhoRunsIt(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		const anybody = "对方没有 root 权限也能执行，屏幕上会问要不要改用自己的用户接入。"
		wantText(t, "how to begin", h.page(b, "/").text(), "请能操作那台机器的人执行，再把屏幕上的核对码发给你。")
		wantText(t, "the form", h.page(b, "/new").text(), "一般是 root。对方没有 root 权限，或者机器禁止 root 登录时，填对方平时登录用的用户")
		wantText(t, "the form for an address", h.page(b, "/new?how=direct").text(), "一般是 root。机器禁止 root 登录时，填一个能登录的用户", "!没有 root 权限")

		for name, c := range map[string]struct {
			user   string
			page   []string
			letter func(command string) string
		}{
			"for-root": {"", []string{asRoot, "!不需要 root 权限", anybody}, func(command string) string {
				return "请在要接入的机器上，用 root 执行下面这条命令：\n\n" + command + "\n\n执行完，屏幕上会显示一个 16 位的核对码，请把它发给我。\n这条命令 24 小时内有效，只能用一次。\n没有 root 权限的话，用你自己的用户执行也行，按屏幕上的提示选。"
			}},
			"for-deploy": {"deploy", []string{asDeploy + "，不需要 root 权限", "!用 root 执行", "!" + anybody}, func(command string) string {
				return "请用 deploy 登录要接入的机器，执行下面这条命令，不需要 root 权限：\n\n" + command + "\n\n执行完，屏幕上会显示一个 16 位的核对码，请把它发给我。\n这条命令 24 小时内有效，只能用一次。"
			}},
		} {
			first := parse(t, b.post("/new", "name", name, "user", c.user)).part("invited")
			again := parse(t, b.on(name, "invite")).part("invited")
			for when, part := range map[string]node{"new": first, "again": again} {
				wantText(t, name+", "+when, part.text(), append(c.page, "24 小时内有效，只能用一次。命令只显示这一次，离开这个页面后要重新生成。")...)
				command := part.all(func(n node) bool { return n.Data == "code" })[0].text()
				letters := part.all(func(n node) bool { return strings.Contains(n.attr("data-copy"), "\n") })
				if len(letters) != 1 {
					t.Fatalf("%s, %s: %d letters", name, when, len(letters))
				}
				if got := letters[0].attr("data-copy"); got != c.letter(command) {
					t.Errorf("%s, %s: the letter is\n%s", name, when, got)
				}
			}
		}
	})
}

// What a page says depends on who has set the machine up. The login user does not
// tell: root can do it for somebody else.
func TestMachinesThatWereNotSetUpByRoot(t *testing.T) {
	inHop(t, func(h *hop) {
		none, deploy := ops.InviteOptions{}, ops.InviteOptions{User: new("deploy")}
		b := h.loggedIn(h.alice)
		for _, m := range []ops.Machine{
			h.activeOf("by-service", none, "deploy", store.StartupService),
			h.activeOf("by-cron", deploy, "deploy", store.StartupCron),
			h.activeOf("by-hand", none, "deploy", store.StartupManual),
			h.activeOf("no-systemd", none, "root", store.StartupManual),
			h.active("by-root", deploy),
		} {
			h.connect(m, hub.StateOnline, working())
		}
		wantText(t, "online", h.page(b, "/m/by-hand").part("side").text(), byHand, "登录用户deploy", "ssh deploy@by-hand.hop", "!"+startIt, "!"+checkIt)
		h.at("2026-10-01 10:00")
		for _, name := range []string{"by-service", "by-cron", "by-hand", "no-systemd", "by-root"} {
			h.disconnect(h.machine(name), store.ReasonTimeout)
		}
		h.enrollAs(h.invite("waiting", none), "deploy", store.StartupService)
		h.enrollAs(h.invite("waiting-root", none), "root", store.StartupCron)
		h.pending("waiting-system", deploy)
		h.activeOf("never", none, "deploy", store.StartupManual)
		h.activeOf("gone", none, "deploy", store.StartupManual)
		must(h.ops.Revoke(h.ctx, h.alice, "gone"))

		const back, slow = "恢复之后会自己连上，不用重新接入。机器开着却一直离线，用下面的命令查原因：", "超过 1 分钟还没连上，用下面的命令查原因："
		const restarted = "可能是关机、断网，或者机器访问不了 hop。这台机器设不了开机自启。它重启过的话，请能操作它的人启动一次，不用重新接入："
		const stillOffline = "没有重启过，或者启动了还是离线，用下面的命令查原因："
		check := h.ops.ScriptCommand("--check")
		for name, c := range map[string]struct {
			commands []string
			want     []string
		}{
			"by-service":     {[]string{asDeploy + ": " + check}, []string{back, "!开机自启", "登录用户deploy"}},
			"by-cron":        {[]string{asDeploy + ": " + check}, []string{back, "!开机自启"}},
			"by-hand":        {[]string{asDeploy + ": " + startIt, asDeploy + ": " + check}, []string{restarted, stillOffline, byHand, "!恢复之后会自己连上"}},
			"no-systemd":     {[]string{asRoot + ": " + startIt, asRoot + ": " + check}, []string{restarted, stillOffline, byHand, "!恢复之后会自己连上"}},
			"by-root":        {[]string{asRoot + ": " + check}, []string{back, "!开机自启", "登录用户deploy"}},
			"never":          {[]string{asDeploy + ": " + check}, []string{slow, byHand}},
			"waiting":        {nil, []string{onlyDeploy, "填对方发来的核对码"}},
			"waiting-root":   {nil, []string{"!这台机器是用", "填对方发来的核对码"}},
			"waiting-system": {nil, []string{"!这台机器是用", "填对方发来的核对码"}},
			"gone":           {nil, []string{"!开机自启", "!" + startIt, "机器用 deploy 执行了接入命令，等你确认"}},
		} {
			side := h.page(b, "/m/"+name).part("side")
			wantText(t, name, side.text(), append(c.want, "!不需要 root 权限")...)
			var got []string
			for _, part := range side.all(func(n node) bool { return n.attr("data-part") == "help" }) {
				got = append(got, part.commands()...)
			}
			if !slices.Equal(got, c.commands) {
				t.Errorf("%s: commands %q, want %q", name, got, c.commands)
			}
		}
		bold := func(name, part string) (out []string) {
			for _, n := range h.page(b, "/m/"+name).part(part).all(func(n node) bool { return n.Data == "b" }) {
				out = append(out, n.text())
			}
			return out
		}
		if got := bold("waiting", "pending"); !slices.Contains(got, "deploy") {
			t.Errorf("stressed on the page of a waiting machine: %q", got)
		}
		if got := bold("by-hand", "help"); !slices.Contains(got, "重启过") {
			t.Errorf("stressed on the page of an offline machine: %q", got)
		}
		wantText(t, "the records", h.page(b, "/log?machine=waiting").text(), "机器用 deploy 执行了接入命令，等你确认")
		wantText(t, "the records", h.page(b, "/log?machine=waiting-system").text(), "机器执行了接入命令，等你确认")
	})
}

func TestMembersSeeThatItMayHaveRestarted(t *testing.T) {
	inHop(t, func(h *hop) {
		group := settingsOf("现场", "", "")
		for name, startup := range map[string]string{"by-hand": store.StartupManual, "by-cron": store.StartupCron} {
			h.connect(h.activeOf(name, group, "deploy", startup), hub.StateOnline, working())
		}
		carol := must(h.ops.AddPerson(h.ctx, h.alice, "carol", []byte(keyLine(102, "")), ops.AccessEdit{AddGroups: []string{"现场"}})).Person.ID
		b := h.loggedIn(carol)
		wantText(t, "online", h.page(b, "/m/by-hand").text(), "ssh deploy@by-hand.hop", "!开机自启", "!重启过", "!"+startIt)
		h.at("2026-10-01 10:00")
		h.disconnect(h.machine("by-hand"), store.ReasonTimeout)
		h.disconnect(h.machine("by-cron"), store.ReasonTimeout)
		wantText(t, "by hand", h.page(b, "/m/by-hand").text(), "可能是关机、断网，或者重启过。一直没恢复，就告诉管理员。", "!自动连上", "!开机自启", "!"+startIt, "!"+checkIt, "!执行")
		wantText(t, "by cron", h.page(b, "/m/by-cron").text(), "可能是关机或断网，恢复后会自动连上。一直没恢复，就告诉管理员。", "!重启过", "!"+checkIt, "!执行")
	})
}

// A page that is open follows when the machine enrolls as somebody else than the
// invitation says, and when it starts in another way after a repair.
func TestOpenPagesFollowTheLoginUser(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		code := h.invite("new-1", ops.InviteOptions{})
		wantText(t, "invited", h.page(b, "/m/new-1").part("about").text(), "登录用户root")
		before := h.page(b, "/m/new-1").part("side").attr("data-state")
		check := h.enrollAs(code, "deploy", store.StartupManual)
		pending := h.page(b, "/m/new-1").part("side")
		if pending.attr("data-state") == before {
			t.Error("the page does not notice that the machine has enrolled")
		}
		wantText(t, "pending", pending.part("pending").text(), onlyDeploy)
		b.follow(b.on("new-1", "confirm", "code", check))
		wantText(t, "active", h.page(b, "/m/new-1").part("about").text(), "登录用户deploy", byHand)

		w := b.poll("/m/new-1")
		b.header.Set("If-None-Match", w.Header().Get("ETag"))
		if again := b.poll("/m/new-1"); again.Code != 304 {
			t.Errorf("nothing has changed: %d", again.Code)
		}
		must(h.ops.LoginKeys(h.ctx, testKey(h.next), store.StartupCron))
		time.Sleep(time.Second)
		w = b.poll("/m/new-1")
		if w.Code != 200 {
			t.Fatalf("after the repair: %d", w.Code)
		}
		wantText(t, "after the repair", parse(t, w).part("about").text(), "!开机自启")
	})
}
