package httpd

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// filled is a form in a browser.
type filled struct {
	b      *browser
	action string
	fields []*field
}

type field struct {
	name, value string
	box, on     bool // of a checkbox or a radio button
}

func (n node) has(attr string) bool {
	return slices.ContainsFunc(n.Attr, func(a html.Attribute) bool { return a.Key == attr })
}

// form reads the form with that action from a page.
func (b *browser) form(page node, action string) *filled {
	b.h.Helper()
	forms := page.all(func(n node) bool { return n.Data == "form" && n.attr("action") == action })
	if len(forms) != 1 {
		b.h.Fatalf("%d forms go to %s\n%s", len(forms), action, page.text())
	}
	f := &filled{b: b, action: action}
	for _, n := range forms[0].all(func(n node) bool { return n.attr("name") != "" }) {
		one := &field{name: n.attr("name"), value: n.attr("value"), on: true}
		switch {
		case n.Data == "textarea":
			one.value = n.text()
		case n.Data == "select":
			for _, o := range n.all(func(o node) bool { return o.Data == "option" && o.has("selected") }) {
				one.value = o.attr("value")
			}
		case n.attr("type") == "checkbox" || n.attr("type") == "radio":
			one.box, one.on = true, n.has("checked")
		}
		f.fields = append(f.fields, one)
	}
	return f
}

// box finds a checkbox or a radio button. The value of a machine has its group after it.
func (f *filled) box(name, value string) *field {
	f.b.h.Helper()
	for _, one := range f.fields {
		if one.box && one.name == name && (one.value == value || name == "machine" && strings.HasPrefix(one.value, value+" ")) {
			return one
		}
	}
	f.b.h.Fatalf("there is no %s %s", name, value)
	return nil
}

func (f *filled) tick(name string, values ...string) *filled {
	f.b.h.Helper()
	for _, v := range values {
		f.box(name, v).on = true
	}
	return f
}

func (f *filled) untick(name string, values ...string) *filled {
	f.b.h.Helper()
	for _, v := range values {
		f.box(name, v).on = false
	}
	return f
}

func (f *filled) choose(role string) *filled {
	f.b.h.Helper()
	f.untick("role", "admin", "member")
	return f.tick("role", role)
}

func (f *filled) set(name, value string) *filled {
	f.b.h.Helper()
	i := slices.IndexFunc(f.fields, func(one *field) bool { return one.name == name && !one.box })
	if i < 0 {
		f.b.h.Fatalf("there is no field %s", name)
	}
	f.fields[i].value = value
	return f
}

// sent is what the browser sends. The script disables the machines below a group
// that is ticked, and browsers leave out what is disabled.
func (f *filled) sent() (out []string) {
	groups := map[string]bool{}
	for _, one := range f.fields {
		if one.box && one.name == "group" && one.on {
			groups[one.value] = true
		}
	}
	for _, one := range f.fields {
		_, group, _ := strings.Cut(one.value, " ")
		if !one.on || one.box && one.name == "machine" && groups[group] {
			continue
		}
		out = append(out, one.name, one.value)
	}
	return out
}

func (f *filled) save() *httptest.ResponseRecorder { return f.b.post(f.action, f.sent()...) }

// preview is what the page says would happen, by name.
func (f *filled) preview() map[string]node {
	f.b.h.Helper()
	before := f.b.h.snapshot()
	w := f.b.post(f.action, append(f.sent(), "preview", "1")...)
	if w.Code != http.StatusOK {
		f.b.h.Fatalf("a preview of %s: %d\n%s", f.action, w.Code, w.Body)
	}
	if f.b.h.snapshot() != before {
		f.b.h.Errorf("a preview of %s has changed something", f.action)
	}
	return parse(f.b.h.T, w).effects()
}

func (n node) effects() map[string]node {
	out := map[string]node{}
	for _, e := range n.all(func(n node) bool { return n.attr("data-effect") != "" }) {
		out[e.attr("data-effect")] = e
	}
	return out
}

func accessPage(person string) string { return "/people/access?name=" + url.QueryEscape(person) }

func (b *browser) access(person string) *filled {
	b.h.Helper()
	return b.form(b.h.page(b, accessPage(person)), "/people/access")
}

func (h *hop) personNamed(name string) store.Person {
	h.Helper()
	return must(h.store.PersonByName(h.ctx, name))
}

func (h *hop) wantAccess(what, person, role, groups, machines string) {
	h.Helper()
	p := h.personNamed(person)
	if p.Role != role || strings.Join(p.Groups, " ") != groups || strings.Join(p.Machines, " ") != machines {
		h.Errorf("%s: %s is %s with groups %q and machines %q, want %s, %q and %q", what, person, p.Role, p.Groups, p.Machines, role, groups, machines)
	}
}

func TestTheFormForAccess(t *testing.T) {
	inHop(t, func(h *hop) {
		h.team()
		b := h.loggedIn(h.alice)
		must2(h.ops.Update(h.ctx, h.alice, "lab-1", ops.Settings{Group: new("实验室")}))
		h.active("loose", ops.InviteOptions{})
		must(h.ops.EditAccess(h.ctx, h.alice, "dave", ops.AccessEdit{AddGroups: []string{"码头"}}))

		page := h.page(b, accessPage("dave"))
		wantText(t, "the page", page.text(), "dave 的权限", "是哪一种人", "只能登录下面勾选的机器，也只看得到这些", "只给完全信任的人", "能登录哪些机器",
			"整个分组，包括以后加入的机器", "没有分组的机器", "ctrl-9 还没接入", "保存后，dave 能以 root 登录 3 台机器：dock-1、dock-2、lab-1。", "!比现在", "!命令行里是", "!old-nas", "!还没有机器")
		form := b.access("dave")
		for box, want := range map[[2]string]bool{
			{"role", "member"}: true, {"role", "admin"}: false, {"group", "码头"}: true, {"group", "现场"}: false, {"group", "实验室"}: false,
			{"machine", "lab-1"}: true, {"machine", "ctrl-0"}: false, {"machine", "loose"}: false,
		} {
			if form.box(box[0], box[1]).on != want {
				t.Errorf("%v is ticked: %v", box, !want)
			}
		}
		// What can be installed on the machines is for all that dave may log in to, and
		// only for those that have enrolled.
		wantText(t, "keys", page.text(), "dave 登录不了其中某一台？", "root@dock-1.hop root@dock-2.hop root@lab-1.hop; do", "dock-2 现在登录不了，等能登录了再执行一次。", "!ctrl-9.hop")

		// Everything above changes with each tick.
		sum := form.tick("group", "现场").untick("machine", "lab-1").preview()
		wantText(t, "more and less", sum["sum"].text(), "保存后，dave 能以 root 登录 4 台机器：ctrl-0、ctrl-1、dock-1、dock-2。ctrl-9 接入后也能登录，公钥会自动装上。",
			"比现在多了 ctrl-0、ctrl-1。", "比现在少了 lab-1，在 lab-1 上正在进行的登录会立刻断开。",
			"命令行里是 ssh hop grant dave --group 现场再执行 ssh hop ungrant dave --machine lab-1")
		wantText(t, "the button", sum["save"].text(), "收回并保存")
		wantText(t, "the button without a loss", form.tick("machine", "lab-1").preview()["save"].text(), "保存", "!收回")
		admin := form.choose("admin").preview()
		wantText(t, "an administrator", admin["sum"].text(), "保存后，dave 能登录所有机器，也能管理 hop。", "ssh hop person set dave --admin", "!比现在", "!--group")
		bob := b.access("bob").choose("member").tick("group", "现场").tick("machine", "dock-1").preview()
		wantText(t, "a member", bob["sum"].text(), "保存后，bob 能以 root 登录 3 台机器：ctrl-0、ctrl-1、dock-1。", "比现在少了 dock-2、lab-1、loose。",
			"打开着的网页里，管理类的页面和按钮会马上消失。", "ssh hop person set bob --member --group 现场 --machine dock-1", "!正在进行的登录")
		wantText(t, "nothing at all", b.access("carol").untick("group", "现场").preview()["sum"].text(), "保存后，carol 什么都登录不了。", "在 ctrl-0 上正在进行的登录会立刻断开")

		for path, want := range map[string]string{accessPage("nobody"): "没有叫 nobody 的人", accessPage("alice"): "不能把自己改成成员。", "/people/access": "没有这个人"} {
			if w := b.get(path); w.Code < 400 || !strings.Contains(w.Body.String(), want) {
				t.Errorf("%s: %d\n%s", path, w.Code, parse(t, w).text())
			}
		}
	})
}

// The page after saving says who can do what now, and what is left to do.
func TestSavingAccess(t *testing.T) {
	inHop(t, func(h *hop) {
		h.team()
		b := h.loggedIn(h.alice)
		save := func(f *filled) node {
			t.Helper()
			w := f.save()
			page := parse(t, w)
			if at := page.all(func(n node) bool { return n.attr("id") == "app" })[0].attr("data-address"); w.Code != http.StatusOK || at != "/people" {
				t.Fatalf("%d at %s\n%s", w.Code, at, page.text())
			}
			return page.part("news")
		}
		// dave is logged in to lab-1, and so is alice.
		news := save(b.access("dave").tick("group", "现场").untick("machine", "lab-1"))
		wantText(t, "another group instead of a machine", news.text(), "已保存 dave 的权限", "dave 现在能以 root 登录 2 台机器：ctrl-0、ctrl-1。ctrl-9 接入后也能登录，公钥会自动装上。",
			"dave 不能再登录 lab-1。1 个正在进行的登录已经断开。", "还要补装公钥。机器上有了 dave 的公钥才能登录。", "ssh hop keys dave", "root@ctrl-0.hop root@ctrl-1.hop",
			"以后接入到 现场 的机器会自动装上，不用再执行。", "还要删除公钥。dave 的公钥还留在 lab-1 上", "/ hop:dave", "ctrl-1 现在登录不了，等能登录了，把上面两条命令再执行一次。")
		h.wantAccess("after that", "dave", store.RoleMember, "现场", "")
		if l := h.machine("lab-1").Logins; len(l) != 1 || l[0].Person != "alice" {
			t.Errorf("logged in to lab-1: %+v", l)
		}
		wantText(t, "loading the page again", h.page(b, "/people").text(), "!已保存")

		wantText(t, "nothing", save(b.access("dave")).text(), "dave 的权限没有改动", "dave 现在能以 root 登录 2 台机器", "!补装", "!命令")
		wantText(t, "an administrator", save(b.access("dave").choose("admin")).text(), "已保存 dave 的权限", "dave 现在能登录所有机器，也能管理 hop。", "以后接入的机器会自动装上，不用再执行。", "!删除公钥")
		h.wantAccess("after that", "dave", store.RoleAdmin, "", "")
		wantText(t, "a member again", save(b.access("dave").choose("member").tick("machine", "lab-1")).text(), "dave 现在能以 root 登录 lab-1。", "dave 不能再登录 ctrl-0、ctrl-1、dock-1、dock-2。", "dave 的公钥还留在 ctrl-0、ctrl-1、dock-1、dock-2 上")
		h.wantAccess("after that", "dave", store.RoleMember, "", "lab-1")
		wantText(t, "not enrolled yet", save(b.access("dave").untick("machine", "lab-1").tick("machine", "ctrl-9")).text(), "dave 现在还没有能登录的机器。ctrl-9 接入后就能登录，公钥会自动装上。", "!补装")

		// A new person gets the same choices.
		add := b.form(h.page(b, "/people/new"), "/people/add")
		wantText(t, "for a new person", h.page(b, "/people/new").text(), "加人", "加入后，名字 什么都登录不了。", "ssh hop person add 名字 < 公钥文件")
		add.set("name", "eve").set("key", keyLine(120, "eve@home")).tick("group", "码头").tick("machine", "lab-1")
		wantText(t, "before adding", add.preview()["sum"].text(), "加入后，eve 能以 root 登录 3 台机器：dock-1、dock-2、lab-1。", "ssh hop person add eve --group 码头 --machine lab-1 < 公钥文件", "!比现在")
		wantText(t, "with a bad name", b.form(h.page(b, "/people/new"), "/people/add").set("name", "a b").choose("admin").preview()["sum"].text(), "加入后，名字 能登录所有机器", "ssh hop person add 名字 --admin < 公钥文件")
		wantText(t, "a new person", save(add).text(), "已加入成员 eve", "eve 现在能以 root 登录 3 台机器：dock-1、dock-2、lab-1。", "把 https://hop.example.com 发给 eve，页面上有第一次使用的配置方法。",
			"ssh hop keys eve", "以后接入到 码头 的机器会自动装上，不用再执行。")
		h.wantAccess("after that", "eve", store.RoleMember, "码头", "lab-1")
		wantText(t, "a new administrator", save(b.form(h.page(b, "/people/new"), "/people/add").set("name", "frank").set("key", keyLine(121, "")).choose("admin")).text(), "已加入管理员 frank", "以后接入的机器会自动装上")

		// Nothing that was chosen is lost when something else is wrong.
		w := b.form(h.page(b, "/people/new"), "/people/add").set("name", "eve").set("key", keyLine(122, "")).tick("group", "现场").tick("machine", "ctrl-0", "lab-1").save()
		again := b.form(parse(t, w), "/people/add")
		if w.Code != http.StatusUnprocessableEntity || !again.box("group", "现场").on || !again.box("machine", "lab-1").on || again.box("group", "码头").on {
			t.Errorf("the form comes back with %q", again.sent())
		}
	})
}

// Somebody else may have changed the same person since the form was opened. Only
// what was changed in it is saved.
func TestAccessThatChangedInTheMeantime(t *testing.T) {
	inHop(t, func(h *hop) {
		h.team()
		b := h.loggedIn(h.alice)
		edit := func(person string, e ops.AccessEdit) {
			t.Helper()
			must(h.ops.EditAccess(h.ctx, h.alice, person, e))
		}
		wants := func(what string, w *httptest.ResponseRecorder, want ...string) {
			t.Helper()
			wantText(t, fmt.Sprintf("%s (%d)", what, w.Code), parse(t, w).text(), want...)
		}

		open := b.access("carol").tick("group", "码头")
		edit("carol", ops.AccessEdit{AddMachines: []string{"lab-1"}, DropGroups: []string{"现场"}})
		wants("something else was changed", open.save(), "已保存 carol 的权限")
		h.wantAccess("something else was changed", "carol", store.RoleMember, "码头", "lab-1")

		open = b.access("carol").untick("group", "码头").tick("group", "现场")
		edit("carol", ops.AccessEdit{AddGroups: []string{"现场"}, DropGroups: []string{"码头"}})
		wants("the same was done", open.save(), "carol 的权限没有改动")
		h.wantAccess("the same was done", "carol", store.RoleMember, "现场", "lab-1")

		open = b.access("carol").untick("machine", "lab-1")
		edit("carol", ops.AccessEdit{Role: store.RoleAdmin})
		wantText(t, "a preview", open.preview()["sum"].text(), "carol 刚刚被改成了管理员")
		w := open.save()
		wants("made an administrator", w, "carol 刚刚被改成了管理员，没有保存。下面是现在的情况。", "carol 的权限")
		if fresh := b.form(parse(t, w), "/people/access"); w.Code != http.StatusUnprocessableEntity || !fresh.box("role", "admin").on {
			t.Errorf("%d, the form has %q", w.Code, fresh.sent())
		}
		h.wantAccess("made an administrator", "carol", store.RoleAdmin, "", "")

		open = b.access("carol").choose("member").tick("group", "码头")
		edit("carol", ops.AccessEdit{Role: store.RoleMember, AddGroups: []string{"现场"}})
		wants("made a member", open.save(), "已保存 carol 的权限")
		h.wantAccess("made a member", "carol", store.RoleMember, "现场 码头", "")

		open = b.access("carol").choose("admin")
		edit("carol", ops.AccessEdit{Role: store.RoleAdmin})
		wants("already an administrator", open.save(), "carol 的权限没有改动", "carol 现在能登录所有机器")

		// Another machine has the name now. It is not what was ticked.
		edit("dave", ops.AccessEdit{AddMachines: []string{"dock-1"}})
		open = b.access("dave").tick("machine", "ctrl-0")
		must(h.ops.Revoke(h.ctx, h.alice, "lab-1"))
		must(h.ops.Revoke(h.ctx, h.alice, "dock-1"))
		h.active("lab-1", ops.InviteOptions{})
		wants("another machine of that name", open.save(), "已保存 dave 的权限")
		h.wantAccess("another machine of that name", "dave", store.RoleMember, "", "ctrl-0")

		open = b.access("dave").tick("group", "码头").tick("machine", "ctrl-1")
		must(h.ops.Revoke(h.ctx, h.alice, "ctrl-1"))
		must(h.ops.Refuse(h.ctx, h.alice, "dock-2"))
		w = open.save()
		wants("a group without machines", w, "没有叫 码头 的分组", "dave 的权限")
		if h.wantAccess("a group without machines", "dave", store.RoleMember, "", "ctrl-0"); w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%d", w.Code)
		}
		wants("a machine that is gone", b.form(parse(t, w), "/people/access").untick("group", "码头").save(), "dave 的权限没有改动")
		open = b.access("dave").tick("machine", "ctrl-9")
		must(h.ops.Revoke(h.ctx, h.alice, "ctrl-9"))
		wants("a machine that is gone", open.save(), "ctrl-9 已经吊销了。")

		open = b.access("dave").choose("admin")
		must(h.ops.RemovePerson(h.ctx, h.alice, "dave"))
		wants("removed", open.save(), "没有叫 dave 的人，可能刚刚被移除了。")
	})
}

// A machine can be granted by itself and be in a group that is granted, too. The
// browser does not send what the script has disabled, which must not take it away.
func TestSingleGrantsBelowAGroupStay(t *testing.T) {
	inHop(t, func(h *hop) {
		h.team()
		b := h.loggedIn(h.alice)
		must2(h.ops.Update(h.ctx, h.alice, "lab-1", ops.Settings{Group: new("实验室")}))
		h.active("lab-2", settingsOf("实验室", "", ""))
		b.access("dave").tick("group", "实验室").save()
		h.wantAccess("the group as well", "dave", store.RoleMember, "实验室", "lab-1")

		// Without the script, the boxes are sent like all others.
		open := b.access("dave")
		if open.box("machine", "lab-1").on != true || open.box("machine", "lab-2").on != false {
			t.Error("the boxes do not say what is granted by itself")
		}
		fields := []string{}
		for _, one := range open.fields {
			if one.on {
				fields = append(fields, one.name, one.value)
			}
		}
		b.post("/people/access", append(fields, "machine", "lab-2 实验室")...)
		h.wantAccess("without the script", "dave", store.RoleMember, "实验室", "lab-1")

		open = b.access("dave").tick("group", "现场")
		must2(h.ops.Update(h.ctx, h.alice, "lab-1", ops.Settings{Group: new("别处")}))
		open.save()
		h.wantAccess("moved in the meantime", "dave", store.RoleMember, "实验室 现场", "lab-1")
		sum := b.access("dave").untick("group", "实验室", "现场").preview()["sum"]
		wantText(t, "what is left", sum.text(), "保存后，dave 能以 root 登录 lab-1。")

		// A group that has lost its machines can still be taken away, and be ticked
		// again before that is saved.
		must2(h.ops.Update(h.ctx, h.alice, "lab-2", ops.Settings{Group: new("")}))
		wantText(t, "a group without machines", h.page(b, accessPage("dave")).text(), "实验室 整个分组")
		b.access("dave").untick("group", "实验室").save()
		h.wantAccess("a group without machines", "dave", store.RoleMember, "现场", "lab-1")
	})
}

// Whatever two administrators do to a person at the same time, each of the things
// that were changed in the form ends as the form has it, and all others as they
// were left. A preview says what saving then does.
func TestOnlyWhatWasTickedIsSaved(t *testing.T) {
	inHop(t, func(h *hop) {
		random := rand.New(rand.NewPCG(7, 16))
		groups := []string{"a", "b", "c", ""}
		var machines []string
		for i, g := range groups {
			for n := range 2 {
				name := fmt.Sprintf("m%d%d", i, n)
				machines = append(machines, name)
				if n == 0 {
					h.active(name, settingsOf(g, "", ""))
				} else {
					h.invite(name, settingsOf(g, "", ""))
				}
			}
		}
		h.person("bob", 101, "")
		must(h.ops.EditAccess(h.ctx, h.alice, "bob", ops.AccessEdit{Role: store.RoleMember}))
		b := h.loggedIn(h.alice)
		some := func(all []string) []string {
			return slices.DeleteFunc(slices.Clone(all), func(s string) bool { return s == "" || random.IntN(3) > 0 })
		}
		changed := 0
		for range 120 {
			open := b.access("bob")
			was := h.personNamed("bob")
			ticked := func(name string) (out []string) {
				for _, one := range open.fields {
					if one.box && one.name == name && one.on {
						out = append(out, strings.Fields(one.value)[0])
					}
				}
				return out
			}
			for name, all := range map[string][]string{"group": groups, "machine": machines} {
				for _, v := range some(all) {
					if one := open.box(name, v); random.IntN(2) == 0 {
						one.on = !one.on
					}
				}
			}
			wantGroups, wantMachines := ticked("group"), ticked("machine")

			// Somebody else does something at the same time.
			if random.IntN(2) == 0 {
				var e ops.AccessEdit
				for _, g := range some(groups) {
					if slices.Contains(was.Groups, g) {
						e.DropGroups = append(e.DropGroups, g)
					} else {
						e.AddGroups = append(e.AddGroups, g)
					}
				}
				for _, m := range some(machines) {
					if slices.Contains(was.Machines, m) {
						e.DropMachines = append(e.DropMachines, m)
					} else {
						e.AddMachines = append(e.AddMachines, m)
					}
				}
				must(h.ops.EditAccess(h.ctx, h.alice, "bob", e))
			}
			now := h.personNamed("bob")
			merge := func(all, before, inForm, now []string, skip func(string) bool) string {
				var out []string
				for _, v := range all {
					has := slices.Contains(now, v)
					if ticked := slices.Contains(inForm, v); !skip(v) && ticked != slices.Contains(before, v) {
						has = ticked
					}
					if has && v != "" {
						out = append(out, v)
					}
				}
				return strings.Join(out, " ")
			}
			allGroups := merge(groups, was.Groups, wantGroups, now.Groups, func(string) bool { return false })
			allMachines := merge(machines, was.Machines, wantMachines, now.Machines, func(m string) bool {
				i, _ := strconv.Atoi(m[1:2])
				return slices.Contains(wantGroups, groups[i])
			})
			effects := open.preview()
			w := open.save()
			h.wantAccess("saving", "bob", store.RoleMember, allGroups, allMachines)
			said := strings.Replace(parse(t, w).part("news").all(func(n node) bool { return n.Data == "p" })[0].text(), "bob 现在", "保存后，bob ", 1)
			if got := effects["sum"].text(); !strings.HasPrefix(got, said) {
				t.Errorf("the preview was\n%s\nand the result\n%s", got, said)
			}
			after := h.personNamed("bob")
			if !slices.Equal(after.Groups, now.Groups) || !slices.Equal(after.Machines, now.Machines) {
				changed++
			}
			if t.Failed() {
				return
			}
		}
		if changed < 60 {
			t.Errorf("only %d of the forms changed something", changed)
		}
	})
}

// The commands on the page can be pasted into a shell, whatever a group is called.
func TestCommandsForAccessAreQuoted(t *testing.T) {
	inHop(t, func(h *hop) {
		h.active("m", settingsOf("it's;$(x)&", "", ""))
		b := h.loggedIn(h.alice)
		h.person("bob", 101, "")
		must(h.ops.EditAccess(h.ctx, h.alice, "bob", ops.AccessEdit{Role: store.RoleMember}))
		sum := b.access("bob").tick("group", "it's;$(x)&").preview()["sum"]
		wantText(t, "the command", sum.text(), `ssh hop grant bob --group 'it'\''s;$(x)&'`)
	})
}

func TestPeopleAndWhatTheyMayLogInTo(t *testing.T) {
	inHop(t, func(h *hop) {
		h.team()
		b := h.loggedIn(h.alice)
		h.invite("later", settingsOf("新楼", "", ""))
		must(h.ops.EditAccess(h.ctx, h.alice, "dave", ops.AccessEdit{AddGroups: []string{"新楼", "现场"}, AddMachines: []string{"ctrl-9"}}))
		must2(h.ops.Update(h.ctx, h.alice, "ctrl-9", ops.Settings{Group: new("")}))
		block := func(i int) string { return h.page(b, "/people").all(class("person"))[i].text() }
		wantText(t, "alice", block(0), "alice", "管理员", "这是你", "所有机器", "加公钥", "!改权限", "!移除")
		wantText(t, "carol", block(2), "成员", "分组 现场ctrl-0、ctrl-1", "改权限", "移除", "!ctrl-9", "!单独开放")
		wantText(t, "dave", block(3), "分组 新楼later，还没接入", "分组 现场ctrl-0、ctrl-1", "lab-1单独开放", "ctrl-9单独开放，还没接入")
		wantText(t, "王工", block(4), "还没有开放任何机器")
		must(h.ops.Revoke(h.ctx, h.alice, "later"))
		wantText(t, "a group without machines", block(3), "分组 新楼现在没有机器")
	})
}

// Who may log in to a machine, and why, is on its page.
func TestWhoMayLogInToAMachine(t *testing.T) {
	inHop(t, func(h *hop) {
		h.team()
		b := h.loggedIn(h.alice)
		must(h.ops.EditAccess(h.ctx, h.alice, "dave", ops.AccessEdit{AddMachines: []string{"ctrl-9", "dock-2", "ctrl-0"}}))
		for name, want := range map[string][]string{
			"ctrl-0": {"谁能登录", "alice、bob管理员", "carol开放了分组 现场", "dave单独开放", "要增减，到人员里改这个人的权限。", "名单里有人却登录不了？", "ssh hop keys --machine ctrl-0", "!王工"},
			"dock-2": {"放行后谁能登录", "alice、bob管理员", "dave单独开放", "!名单里有人", "!carol"},
			"ctrl-9": {"接入后谁能登录", "carol开放了分组 现场", "dave单独开放", "!名单里有人"},
		} {
			who := h.page(b, "/m/"+name).part("who")
			wantText(t, name, who.text(), want...)
			links := map[string]string{}
			for _, a := range who.all(func(n node) bool { return n.Data == "a" }) {
				links[a.text()] = a.attr("href")
			}
			if links["dave"] != "/people/access?name=dave" || links["alice"] != "" || links["人员"] != "/people" {
				t.Errorf("%s: links to %v", name, links)
			}
		}
		wantText(t, "revoked", h.page(b, "/m/old-nas").part("side").text(), "!谁能登录")

		// What was granted by itself ends with the machine.
		for path, want := range map[string]string{
			"/m/ctrl-0?ask=revoke": "单独开放给 dave 的授权也会去掉，用同一个名字重新接入后要再开放。", "/m/dock-2?ask=refuse": "单独开放给 dave 的授权也会去掉",
			"/m/ctrl-9?ask=revoke": "单独开放给 dave 的授权也会去掉", "/m/ctrl-1?ask=revoke": "!单独开放给",
		} {
			wantText(t, path, h.page(b, path).all(func(n node) bool { return n.has("data-asking") })[0].text(), want)
		}
	})
}

// Another group can change who may log in, which the form says before it is saved.
func TestWhatAnotherGroupWouldChange(t *testing.T) {
	inHop(t, func(h *hop) {
		h.team()
		b := h.loggedIn(h.alice)
		must(h.ops.EditAccess(h.ctx, h.alice, "dave", ops.AccessEdit{AddGroups: []string{"码头"}}))
		settings := func(name string) *filled { return b.form(h.page(b, "/m/"+name+"?edit=1"), "/m/"+name+"/set") }
		open := settings("ctrl-0")
		wantText(t, "carol is logged in", open.set("group", "码头").preview()["group"].text(), "保存后，dave 也能登录这台机器。保存后，carol 不能再登录这台机器，正在进行的登录会立刻断开。")
		wantText(t, "nobody is logged in", settings("ctrl-1").set("group", "").preview()["group"].text(), "保存后，carol 不能再登录这台机器。", "!立刻断开")
		wantText(t, "nobody is affected", settings("lab-1").set("group", "新的").preview()["group"].text(), "换分组不影响谁能登录。")
		for _, group := range []string{"现场", "a b"} { // the same, and one that cannot be
			if got := open.set("group", group).preview()["group"].text(); got != "" {
				t.Errorf("%s: %q", group, got)
			}
		}
		for how, action := range map[string]string{"/new": "/new", "/new?how=direct": "/add"} {
			page := h.page(b, how)
			wantText(t, how, page.effects()["group"].text(), "接入后能登录的：alice、bob（管理员）。")
			wantText(t, how, b.form(page, action).set("group", "现场").preview()["group"].text(), "接入后能登录的：alice、bob（管理员），carol（开放了分组 现场）。")
		}
	})
}

// Every form can be sent to ask what it would do. Nothing happens then, also where
// there is no answer to that.
func TestPreviewsChangeNothing(t *testing.T) {
	inHop(t, func(h *hop) {
		h.team()
		b := h.loggedIn(h.alice)
		h.live.probing = hub.ErrHostKey // must not be tried either
		answered := 0
		for pattern := range h.site.pages() {
			path, ok := strings.CutPrefix(pattern, "POST ")
			if !ok {
				continue
			}
			paths := []string{path}
			if strings.Contains(path, "{action}") {
				paths = nil
				for name := range h.site.actions() {
					paths = append(paths, strings.ReplaceAll(path, "{action}", name))
				}
			}
			for _, path := range paths {
				for _, machine := range []string{"ctrl-0", "dock-2", "ctrl-9"} {
					before := h.snapshot()
					w := b.post(strings.ReplaceAll(path, "{name}", machine), append(h.everything(path, machine), "preview", "1")...)
					if h.snapshot() != before || len(h.live.probed) > 0 {
						t.Errorf("%s on %s did something", path, machine)
					}
					if len(h.machine("ctrl-0").Logins) != 2 {
						t.Fatalf("%s on %s has ended logins", path, machine)
					}
					page := parse(t, w)
					switch n := len(page.effects()); {
					case w.Code == http.StatusOK && n > 0:
						answered++
					case w.Code != http.StatusBadRequest || n > 0:
						t.Errorf("%s on %s: %d with %d effects\n%s", path, machine, w.Code, n, w.Body)
					}
					if len(page.all(func(n node) bool { return n.attr("id") == "app" })) > 0 {
						t.Errorf("%s on %s answers with a whole page", path, machine)
					}
				}
			}
		}
		if answered != 5*3 { // new, add, people/add, people/access and set
			t.Errorf("%d answers", answered)
		}
		if w := b.get("/"); w.Code != http.StatusOK {
			t.Errorf("logged out: %d", w.Code)
		}
	})
}
