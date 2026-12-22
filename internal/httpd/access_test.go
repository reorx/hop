package httpd

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// team has administrators alice and bob, and the members carol, who has a group,
// dave, who has a machine by itself, and 王工, who has nothing.
type team struct{ bob, carol, dave, wang int64 }

// hidden are machines that carol may not log in to: with a login of somebody else,
// connected, waiting to be confirmed, waiting to enroll in her group, and revoked.
var hidden = []string{"lab-1", "dock-1", "dock-2", "ctrl-9", "old-nas"}

// secret is what carol must not find anywhere, besides the names in hidden.
var secret = []string{"alice", "bob", "dave", "王工", "码头", "放在 3 楼", "东门", "edge-node", "203.0.113", "Debian", "x86_64", "bash -s"}

func (h *hop) team() (t team) {
	h.Helper()
	t.bob = h.person("bob", 101, "bob@work")
	lab := h.active("lab-1", settingsOf("", "", "放在 3 楼"))
	c0 := h.active("ctrl-0", settingsOf("现场", "", "东门控制器"))
	c1 := h.active("ctrl-1", settingsOf("现场", "2026-10-09", "东门备用"))
	dock := h.active("dock-1", settingsOf("码头", "", ""))
	h.active("old-nas", settingsOf("现场", "", ""))
	must(h.ops.Revoke(h.ctx, h.alice, "old-nas"))
	h.pending("dock-2", settingsOf("码头", "", ""))
	h.invite("ctrl-9", settingsOf("现场", "", ""))
	member := func(name string, key byte, e ops.AccessEdit) int64 {
		return must(h.ops.AddPerson(h.ctx, h.alice, name, []byte(keyLine(key, name+"@home")), e)).Person.ID
	}
	t.carol = member("carol", 102, ops.AccessEdit{AddGroups: []string{"现场"}})
	t.dave = member("dave", 103, ops.AccessEdit{AddMachines: []string{"lab-1"}})
	t.wang = member("王工", 104, ops.AccessEdit{})
	login := func(id int64, name string) hub.Login {
		return hub.Login{PersonID: id, Person: name, StartedAt: time.Now()}
	}
	alice := login(h.alice, "alice")
	h.connect(lab, hub.StateOnline, working(), login(t.dave, "dave"), alice)
	h.connect(c0, hub.StateOnline, working(), alice, login(t.carol, "carol"))
	h.connect(c1, hub.StateOnline, working(), alice)
	h.connect(dock, hub.StateOnline, working(), alice)
	time.Sleep(time.Minute)
	h.disconnect(c1, store.ReasonTimeout)
	return t
}

// snapshot is everything in the database.
func (h *hop) snapshot() string {
	h.Helper()
	return fmt.Sprintf("%+v\n%+v\n%+v", must(h.store.ListPeople(h.ctx)), must(h.store.ListMachines(h.ctx, true)), must(h.store.Events(h.ctx, store.EventFilter{})))
}

// everything is a form with which each action would do something.
func (h *hop) everything(path, machine string) []string {
	id := int64(999)
	if m, err := h.ops.Machine(h.ctx, h.alice, machine); err == nil {
		id = m.ID
	}
	name := "newcomer"
	if path == "/people/access" || path == "/people/remove" {
		name = "dave"
	}
	return []string{"id", strconv.FormatInt(id, 10), "name", name, "key", keyLine(120, "x"), "group", "码头", "was_group", "现场", "note", "changed", "code", "x",
		"address", "192.0.2.31", "host_key", keyLine(121, ""), "alert_after", "never", "role", store.RoleAdmin, "was_role", store.RoleMember, "all", "1"}
}

// Every address and every action there is: a member can use it because it is on
// this list, or is refused, and then nothing happens.
func TestMembersCanUseOnlyThesePages(t *testing.T) {
	allowed := []string{"GET /{$}", "GET /m/{name}", "POST /m/{name}/check", "POST /logout", "/"}
	inHop(t, func(h *hop) {
		carol := h.team().carol
		var seen []string
		for pattern := range h.site.pages() {
			actions := []string{""}
			if strings.Contains(pattern, "{action}") {
				actions = nil
				for name := range h.site.actions() {
					actions = append(actions, name)
				}
			}
			for _, action := range actions {
				what := strings.ReplaceAll(pattern, "{action}", action)
				method, path, ok := strings.Cut(what, " ")
				if !ok {
					method, path = "GET", what+"nothing/here"
				}
				answers := map[string]bool{}
				for _, machine := range []string{"ctrl-0", "lab-1", "dock-2", "nowhere"} {
					b := h.loggedIn(carol)
					before := h.snapshot()
					address := strings.NewReplacer("{$}", "", "{name}", machine).Replace(path)
					var w *httptest.ResponseRecorder
					if method == "POST" {
						w = b.post(address, h.everything(path, machine)...)
					} else {
						w = b.do(httptest.NewRequest(method, address, nil))
					}
					if h.snapshot() != before {
						t.Errorf("%s on %s changed something", what, machine)
					}
					if slices.Contains(allowed, what) {
						if w.Code == http.StatusForbidden || machine == "ctrl-0" && w.Code >= 400 && pattern != "/" {
							t.Errorf("%s on %s: %d", what, machine, w.Code)
						}
						continue
					}
					if w.Code != http.StatusForbidden {
						t.Errorf("%s on %s: %d\n%.500s", what, machine, w.Code, w.Body)
					}
					answers[w.Body.String()] = true
					want := []string{"这个页面只有管理员能打开", "你是成员，能登录开放给你的机器。", "看我能登录的机器"}
					if method == "POST" {
						want = []string{"没有执行，这个操作只有管理员能用", "你是成员，能登录开放给你的机器。", "看我能登录的机器"}
					}
					wantText(t, what, parse(t, w).text(), want...)
				}
				if slices.Contains(allowed, what) {
					seen = append(seen, what)
				} else if len(answers) != 1 {
					t.Errorf("%s: the answer depends on the machine", what)
				}
			}
		}
		if len(seen) != len(allowed) {
			t.Errorf("there are only %q", seen)
		}
		if len(must(h.ops.Machine(h.ctx, h.alice, "ctrl-0")).Logins) != 2 {
			t.Error("logins were ended")
		}
		// Other methods are no way around it.
		b := h.loggedIn(carol)
		for _, method := range []string{"HEAD", "PUT", "DELETE", "OPTIONS", "PATCH"} {
			for _, path := range []string{"/people", "/log", "/new", "/people/add", "/people/access", "/add", "/notify/test"} {
				if w := b.do(httptest.NewRequest(method, path, nil)); w.Code < 400 {
					t.Errorf("%s %s: %d", method, path, w.Code)
				}
			}
		}
	})
}

// Somebody adds a page or an action and does not say who it is for.
func TestNewPagesAreForAdministrators(t *testing.T) {
	inHop(t, func(h *hop) {
		people := h.team()
		ran := 0
		done := func(w http.ResponseWriter, r *http.Request, _ ops.WebSession) { ran++ }
		added := h.site.inside(map[string]page{"GET /new-page": {answer: done}, "POST /new-page": {answer: done}})
		as := func(who ops.WebSession, method string) int {
			w := httptest.NewRecorder()
			added.ServeHTTP(w, httptest.NewRequest(method, "/new-page", nil).WithContext(context.WithValue(h.ctx, whoKey{}, who)))
			return w.Code
		}
		member, admin := ops.WebSession{PersonID: people.carol, Person: "carol", Member: true}, ops.WebSession{PersonID: h.alice, Person: "alice"}
		for _, method := range []string{"GET", "POST"} {
			if code := as(member, method); code != http.StatusForbidden || ran != 0 {
				t.Errorf("%s as a member: %d, ran %d times", method, code, ran)
			}
			if code := as(admin, method); code != http.StatusOK || ran != 1 {
				t.Errorf("%s as an administrator: %d, ran %d times", method, code, ran)
			}
			ran = 0
		}
		unmarked := action{do: func(http.ResponseWriter, *http.Request, ops.WebSession, ops.Machine) error { ran++; return nil }}
		for _, who := range []ops.WebSession{member, admin} {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/m/ctrl-0/new", strings.NewReader("id="+strconv.FormatInt(h.machine("ctrl-0").ID, 10)))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.SetPathValue("name", "ctrl-0")
			h.site.perform(w, r, who, "new", unmarked)
			if who.Member != (w.Code == http.StatusForbidden) || who.Member != (ran == 0) {
				t.Errorf("the action as %s: %d, ran %d times", who.Person, w.Code, ran)
			}
		}
	})
}

// A machine that is there and one that is not get the same answer, except for the
// name, and nothing that a member gets to see has the name of a machine that they
// may not log in to.
func TestMembersDoNotLearnAboutOtherMachines(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.team().carol)
		ids := map[string]string{"nowhere": "999"}
		for _, name := range hidden {
			ids[name] = strconv.FormatInt(h.machine(name).ID, 10)
		}
		same := func(what string, ask func(name string) *httptest.ResponseRecorder) {
			t.Helper()
			answer := func(name string) string {
				w := ask(name)
				return strings.NewReplacer(name, "NAME", strings.ToUpper(name), "NAME").Replace(fmt.Sprintf("%d %v\n%s", w.Code, w.Header(), w.Body))
			}
			want := answer("nowhere")
			for _, name := range hidden {
				if got := answer(name); got != want {
					t.Errorf("%s: %s\n%s\nwant\n%s", what, name, got, want)
				}
			}
		}
		get := func(format string) func(string) *httptest.ResponseRecorder {
			return func(name string) *httptest.ResponseRecorder { return b.get(fmt.Sprintf(format, name)) }
		}
		for _, format := range []string{"/m/%s", "/m/%s.hop", "/m/%s?ask=revoke", "/m/%s?edit=1", "/m/%s?done=checked", "/?q=%s", "/?q=%s&show=dead"} {
			same(format, get(format))
		}
		same("the ID of that machine", func(name string) *httptest.ResponseRecorder { return b.get("/m/" + name + "?id=" + ids[name]) })
		same("another ID", func(name string) *httptest.ResponseRecorder { return b.get("/m/ctrl-0?id=" + ids[name]) })
		same("check", func(name string) *httptest.ResponseRecorder { return b.post("/m/"+name+"/check", "id", ids[name]) })
		same("a page that shows it", func(name string) *httptest.ResponseRecorder {
			r := httptest.NewRequest("GET", "/", nil)
			r.Header.Set("X-Hop-Shown", name)
			return b.do(r)
		})
		wantText(t, "a machine", parse(t, b.get("/m/lab-1")).text(), "没有叫 lab-1 的机器，或者没有开放给你。需要登录它的话，请管理员开放。", "ctrl-0", "ctrl-1")

		for _, path := range []string{"/", "/?show=up", "/?show=no", "/?show=dead", "/?q=%E4%B8%9C%E9%97%A8", "/?q=edge-node", "/m/ctrl-0", "/m/ctrl-1", "/m/ctrl-0?ask=revoke", "/m/ctrl-0?ask=kick",
			"/m/ctrl-0?edit=1", "/m/ctrl-0?q=x", "/new", "/new?how=direct", "/people", "/people/new", "/people/access?name=carol", "/people/access?name=dave", "/log", "/log?machine=ctrl-0", "/nothing"} {
			for how, w := range map[string]*httptest.ResponseRecorder{"get": b.get(path), "poll": b.poll(path)} {
				body, typed := w.Body.String(), must(url.QueryUnescape(path))
				for _, word := range append(secret, hidden...) {
					if strings.Contains(body, word) && !strings.Contains(typed, word) {
						t.Errorf("%s %s shows %s\n%s", how, path, word, parse(t, w).text())
					}
				}
				if strings.Contains(body, "ctrl-9") {
					t.Errorf("%s shows a machine that has not been let in", path)
				}
			}
		}
	})
}

func TestPagesOfMembers(t *testing.T) {
	inHop(t, func(h *hop) {
		people := h.team()
		h.ops.UseAlerts(&fakeAlerts{trouble: ops.AlertTrouble{Since: time.Now(), Reason: "ntfy 服务器 10 秒内没有回应"}})
		b := h.loggedIn(people.carol)
		page := h.page(b, "/")
		if got := namesOf(page.part("rows").all(class("row"))); !slices.Equal(got, []string{"ctrl-0", "ctrl-1"}) {
			t.Errorf("the list: %q", got)
		}
		wantText(t, "the list", page.text(), "机器", "carol", "退出登录", "现场", "你在登录", "8 天后到期", "在用 2", "能登录 1", "不能登录 1",
			"!人员", "!记录", "!接入新机器", "!已吊销", "!没有备注", "!通知", "!ntfy")

		online := h.page(b, "/m/ctrl-0")
		wantText(t, "online", online.part("side").text(), "可以登录", "ssh ctrl-0.hop", "立刻检查", "你正在登录", "今天 09:00 起", "分组现场", "登录用户root", "到期一直有效",
			"!修改", "!吊销", "!断开", "!最近", "!主机名", "!来源地址", "!接入时间", "!备注", "!谁能登录", "!通知")
		for _, n := range online.part("side").all(func(n node) bool { return n.Data == "form" }) {
			if action := n.attr("action"); action != "/m/ctrl-0/check" {
				t.Errorf("there is a form for %s", action)
			}
		}
		wantText(t, "offline", h.page(b, "/m/ctrl-1").part("side").text(), "离线，今天 09:01 起", "可能是关机或断网，恢复后会自动连上。一直没恢复，就告诉管理员。", "2026-10-09 结束时停用",
			"!bash", "!ssh ctrl-1.hop", "!你正在登录")
		m := h.machine("ctrl-0")
		for want, status := range map[string]hub.Status{
			"先不要登录这台机器的主机密钥和登记时不同，可能重装过系统，也可能是有人冒充。请管理员确认之后再登录。": {State: hub.StateOnline, Check: &hub.Check{OK: true}},
			"机器连着，但它的登录服务没有回应。一直没恢复，就告诉管理员。":                     {State: hub.StateUnresponsive, Check: &hub.Check{}},
			"短时间内有人多次登录失败，机器暂时拒绝所有经 hop 的登录，最长 10 分钟后自动恢复。":      {State: hub.StateUnresponsive, Check: &hub.Check{Refused: "Not allowed at this time"}},
			"刚连上，正在检查": {State: hub.StateConnecting},
		} {
			status.Since = time.Now()
			h.live.set(m.ID, status)
			wantText(t, want, h.page(b, "/m/ctrl-0").part("side").text(), want, "!吊销", "!sshd", "!公钥")
		}
		h.live.set(m.ID, hub.Status{State: hub.StateOnline, Since: time.Now(), Check: working()})
		wantText(t, "checking", b.follow(b.on("ctrl-0", "check")).part("news").text(), "检查过了，登录服务正常")

		wantText(t, "with nothing", h.page(h.loggedIn(people.wang), "/").text(), "还没有开放给你的机器", "你已经加入 hop，名字是 王工。请管理员给你开放要用的机器，开放之后会自动出现在这里。",
			"!接入", "!查找", "!人员", "!记录")
	})
}

// A browser stays logged in for days. What somebody may do is looked up for every
// request, also for those that an open page makes by itself.
func TestRolesAreLookedUpForEveryRequest(t *testing.T) {
	inHop(t, func(h *hop) {
		people := h.team()
		b := h.loggedIn(people.bob)
		w := b.poll("/people")
		if w.Code != http.StatusOK {
			t.Fatalf("%d", w.Code)
		}
		b.header.Set("If-None-Match", w.Header().Get("ETag"))
		must(h.ops.EditAccess(h.ctx, h.alice, "bob", ops.AccessEdit{Role: store.RoleMember}))
		if w := b.poll("/people"); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "这个页面只有管理员能打开") || strings.Contains(w.Body.String(), "carol") {
			t.Errorf("the open page: %d\n%s", w.Code, w.Body)
		}
		before := h.snapshot()
		if w := b.post("/m/ctrl-0/revoke", h.everything("", "ctrl-0")...); w.Code != http.StatusForbidden || h.snapshot() != before {
			t.Errorf("revoking: %d", w.Code)
		}
		if w := b.poll("/m/ctrl-0"); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "没有叫 ctrl-0 的机器，或者没有开放给你") {
			t.Errorf("a machine: %d", w.Code)
		}
		wantText(t, "the machines", h.page(b, "/").text(), "还没有开放给你的机器")
		must(h.ops.EditAccess(h.ctx, h.alice, "bob", ops.AccessEdit{Role: store.RoleAdmin}))
		wantText(t, "as an administrator again", h.page(b, "/people").text(), "carol")
	})
}

// Somebody who stops being an administrator after hop has looked, but before it
// has done something, does not get it done.
func TestRoleChangesDuringARequest(t *testing.T) {
	inHop(t, func(h *hop) {
		people := h.team()
		must(h.ops.EditAccess(h.ctx, h.alice, "bob", ops.AccessEdit{Role: store.RoleMember, AddGroups: []string{"现场"}}))
		who := ops.WebSession{PersonID: people.bob, Person: "bob"} // from when bob was an administrator
		for pattern, p := range h.site.pages() {
			if p.member && !strings.Contains(pattern, "{action}") {
				continue
			}
			names := []string{""}
			if strings.Contains(pattern, "{action}") {
				names = []string{"invite", "confirm", "refuse", "set", "kick", "revoke"}
			}
			for _, name := range names {
				method, path, _ := strings.Cut(strings.NewReplacer("{name}", "ctrl-0", "{action}", name).Replace(pattern), " ")
				form := url.Values{}
				for i, fields := 0, h.everything(path, "ctrl-0"); i < len(fields); i += 2 {
					form.Set(fields[i], fields[i+1])
				}
				r := httptest.NewRequest(method, path, strings.NewReader(form.Encode())).WithContext(context.WithValue(h.ctx, whoKey{}, who))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				r.SetPathValue("name", "ctrl-0")
				r.SetPathValue("action", name)
				w := httptest.NewRecorder()
				before := h.snapshot()
				p.answer(w, r, who)
				if h.snapshot() != before {
					t.Errorf("%s %s has changed something", method, path)
				}
				body := w.Body.String()
				if method == "GET" && strings.HasSuffix(path, "/new") { // nothing but a form, which cannot be sent
					if strings.Contains(body, "码头") || strings.Contains(body, "lab-1") {
						t.Errorf("%s %s shows what is not for members", method, path)
					}
					continue
				}
				if w.Code != http.StatusForbidden || strings.Contains(body, "内部出错") {
					t.Errorf("%s %s: %d\n%.1500s", method, path, w.Code, parse(t, w).text())
				}
			}
		}
	})
}
