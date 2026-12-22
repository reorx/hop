package httpd

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/cli"
	"github.com/reorx/hop/internal/hub"
	hopnames "github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// on sends the form of an action with the ID of the machine that has the name now.
func (b *browser) on(name, action string, fields ...string) *httptest.ResponseRecorder {
	b.h.Helper()
	id := strconv.FormatInt(b.h.machine(name).ID, 10)
	return b.post("/m/"+name+"/"+action, append(fields, "id", id)...)
}

// follow loads the page that an action leads to.
func (b *browser) follow(w *httptest.ResponseRecorder) node {
	b.h.Helper()
	if w.Code != http.StatusSeeOther {
		b.h.Fatalf("got %d, want another address\n%.1500s", w.Code, w.Body)
	}
	return b.h.page(b, w.Header().Get("Location"))
}

func (h *hop) command(line, stdin string) string {
	h.Helper()
	var out, errs bytes.Buffer
	code := cli.New(h.ops).Run(h.ctx, cli.Request{PersonID: h.alice, Person: "alice", Line: line, Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errs})
	if code != 0 {
		h.Fatalf("ssh hop %s: %d\n%s", line, code, &errs)
	}
	return out.String()
}

// The same things done with ssh hop and on the web pages leave the same records
// and the same machines and people.
func TestTheWebDoesWhatTheCommandLineDoes(t *testing.T) {
	type step struct {
		name string
		line string // of ssh hop; CODE is the check code
		web  func(h *hop, b *browser, check string) *httptest.ResponseRecorder
		then func(h *hop) string // returns a new check code
	}
	enroll := func(name string) func(h *hop) string {
		return func(h *hop) string {
			// The code is not kept anywhere, so take a new one.
			return h.enroll(must(h.ops.Invite(h.ctx, h.alice, name, ops.InviteOptions{})).Code)
		}
	}
	bobsKey, second := keyLine(101, "bob@work"), keyLine(102, "bob@home")
	steps := []step{
		{"invite", "invite vendor-a --group east --until 2026-12-31 --user ubuntu --note first floor", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.post("/new", "name", "Vendor-A.hop ", "group", "east", "until", "2026-12-31", "note", " first floor", "user", "ubuntu")
		}, nil},
		{"invite again", "invite vendor-a", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder { return b.on("vendor-a", "invite") }, enroll("vendor-a")},
		{"wrong check code", "", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.on("vendor-a", "confirm", "code", "AAAA-AAAA-AAAA-AAAA")
		}, nil},
		{"confirm", "confirm vendor-a CODE", func(h *hop, b *browser, check string) *httptest.ResponseRecorder {
			return b.on("vendor-a", "confirm", "code", strings.ToLower(strings.ReplaceAll(check, "-", " ")))
		}, func(h *hop) string {
			h.connect(h.machine("vendor-a"), hub.StateOnline, working(), hub.Login{Person: "bob"}, hub.Login{Person: "alice"})
			return ""
		}},
		{"set", "set vendor-a --group west --until never", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.on("vendor-a", "set", "group", "west", "was_group", "east", "until", "", "was_until", "2026-12-31", "note", "first floor", "was_note", "first floor")
		}, nil},
		{"set the same", "set vendor-a --group west", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.on("vendor-a", "set", "group", "west", "was_group", "west", "until", "", "was_until", "", "note", "first floor", "was_note", "first floor")
		}, nil},
		{"check", "check vendor-a", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder { return b.on("vendor-a", "check") }, nil},
		{"kick", "kick vendor-a", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder { return b.on("vendor-a", "kick") }, nil},
		{"kick nobody", "kick vendor-a", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder { return b.on("vendor-a", "kick") }, nil},
		{"revoke", "revoke vendor-a", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder { return b.on("vendor-a", "revoke") }, nil},
		{"invite once more", "invite vendor-a", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.post("/new", "name", "vendor-a")
		}, enroll("vendor-a")},
		{"refuse", "refuse vendor-a", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder { return b.on("vendor-a", "refuse") }, nil},
		{"add a person", "person add bob < " + bobsKey, func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.post("/people/add", "name", " bob", "key", bobsKey+"\n")
		}, nil},
		{"add a key", "person add bob < " + second, func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.post("/people/add", "key_for", "bob", "key", second)
		}, nil},
		{"add with grants", "person add carol --group 现场 --machine lab-1 < " + keyLine(103, "carol@home"), func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			f := b.form(h.page(b, "/people/new"), "/people/add").set("name", "carol").set("key", keyLine(103, "carol@home"))
			return f.tick("group", "现场").tick("machine", "lab-1").save()
		}, nil},
		{"grant", "grant carol --group 码头 --machine lab-2", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.access("carol").tick("group", "码头").tick("machine", "lab-2").save()
		}, nil},
		{"grant the same", "grant carol --group 码头", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder { return b.access("carol").save() }, nil},
		{"ungrant", "ungrant carol --group 现场 --machine lab-1", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.access("carol").untick("group", "现场").untick("machine", "lab-1").save()
		}, nil},
		{"make an administrator", "person set carol --admin", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.access("carol").choose("admin").save()
		}, nil},
		{"make a member", "person set carol --member --group 现场 --machine lab-2", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.access("carol").choose("member").tick("group", "现场").tick("machine", "lab-2").save()
		}, nil},
		{"add an administrator", "person add dave --admin < " + keyLine(104, ""), func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.form(h.page(b, "/people/new"), "/people/add").set("name", "dave").set("key", keyLine(104, "")).choose("admin").save()
		}, nil},
		{"add a machine", "add cloud-3 cloud-3.example.com:2222 --user ubuntu --group 现场 --until 2026-12-31 --note 云上的 < " + keyLine(199, ""), func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			f := b.form(h.page(b, "/new?how=direct"), "/add").set("name", "Cloud-3").set("address", " cloud-3.example.com:2222").set("host_key", keyLine(199, "")+"\n")
			return f.set("user", "ubuntu").set("group", "现场").set("until", "2026-12-31").set("note", "云上的").save()
		}, nil},
		{"another address", "set cloud-3 --address 192.0.2.31", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.settings("cloud-3").set("address", "192.0.2.31").save()
		}, nil},
		{"tell later", "set cloud-3 --alert-after 12h", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.settings("cloud-3").set("alert_after", "12h").save()
		}, nil},
		{"tell never", "set cloud-3 --alert-after never", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.settings("cloud-3").set("alert_after", "never").save()
		}, nil},
		{"tell as usual", "set cloud-3 --alert-after default --group 码头", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.settings("cloud-3").set("alert_after", "default").set("group", "码头").save()
		}, nil},
		{"send a test", "notify test", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder { return b.post("/notify/test") }, nil},
		{"revoke that one", "revoke cloud-3", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder { return b.on("cloud-3", "revoke") }, nil},
		{"remove a person", "person rm bob", func(h *hop, b *browser, _ string) *httptest.ResponseRecorder {
			return b.post("/people/remove", "name", "bob")
		}, nil},
	}
	type result struct {
		Events   []store.Event
		Machines []store.Machine
		People   []string
		Probed   []string
		Tests    int
	}
	inWords := func(r result) string { return string(must(json.MarshalIndent(r, "", " "))) }
	do := func(web bool) (results []result) {
		inHop(t, func(h *hop) {
			h.active("lab-1", ops.InviteOptions{})
			h.active("lab-2", settingsOf("北区", "", ""))
			h.active("lab-3", settingsOf("码头", "", ""))
			h.active("ctrl-0", settingsOf("现场", "", ""))
			alerts := &fakeAlerts{after: 10 * time.Minute}
			h.ops.UseAlerts(alerts)
			b := h.loggedIn(h.alice) // in both, so that the records are the same
			check, last := "", int64(0)
			for _, s := range steps {
				time.Sleep(time.Minute)
				line, stdin, _ := strings.Cut(strings.ReplaceAll(s.line, "CODE", check), " < ")
				switch {
				case web:
					if w := s.web(h, b, check); w.Code != http.StatusSeeOther && w.Code != http.StatusOK && s.line != "" {
						t.Fatalf("%s: %d\n%.3000s", s.name, w.Code, w.Body)
					}
				case s.line == "": // fails, which command does not allow
					if _, err := h.ops.Confirm(h.ctx, h.alice, "vendor-a", "AAAA-AAAA-AAAA-AAAA"); err == nil {
						t.Fatal("a wrong code was accepted")
					}
				default:
					h.command(line, stdin)
				}
				if s.then != nil {
					check = s.then(h)
				}
				var r result
				seen := last
				for _, e := range must(h.ops.Events(h.ctx, h.alice, store.EventFilter{})) {
					if e.ID > seen {
						r.Events, last = append(r.Events, e), max(last, e.ID)
					}
				}
				r.Machines = must(h.store.ListMachines(h.ctx, true))
				r.Probed, r.Tests = h.live.probed, alerts.tests
				for _, p := range must(h.ops.People(h.ctx, h.alice)) {
					r.People = append(r.People, fmt.Sprint(p.Name, p.Role, p.Groups, p.Machines))
					for _, k := range p.Keys {
						r.People = append(r.People, p.Name+" "+k.PublicKey+" "+k.Comment)
					}
				}
				results = append(results, r)
			}
		})
		return results
	}
	withSSH, onTheWeb := do(false), do(true)
	for i, s := range steps {
		if web, ssh := inWords(onTheWeb[i]), inWords(withSSH[i]); web != ssh {
			t.Errorf("%s: with ssh, then on the web\n%s", s.name, difference(ssh, web))
		}
	}
	if n := len(slices.DeleteFunc(slices.Clone(withSSH), func(r result) bool { return len(r.Events) == 0 })); n != len(steps)-5 { // set the same, check, kick nobody, grant the same and send a test
		t.Errorf("%d steps left records", n)
	}
}

func TestInvitingOnTheWeb(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		w := b.post("/new?q=x&show=up", "name", "New-1", "group", "east", "until", "", "note", "", "user", "")
		side := parse(t, w).part("side")
		wantText(t, "the new machine", side.text(), "new-1", "等机器执行命令，明天 09:00 前有效", "在机器上用 root 执行", "命令只显示这一次", "east", "一直有效", "root")
		if got := parse(t, w).all(func(n node) bool { return n.attr("id") == "app" })[0].attr("data-address"); got != "/m/new-1" { // it would not be in the filtered list
			t.Errorf("the address becomes %q", got)
		}
		command := side.all(func(n node) bool { return n.Data == "code" })[0].text()
		code := command[strings.LastIndex(command, " ")+1:]
		if command != h.ops.ScriptCommand(code) || len(code) != 9 {
			t.Errorf("command: %q", command)
		}
		if letters := side.all(func(n node) bool { return strings.Contains(n.attr("data-copy"), "\n\n"+command+"\n\n") }); len(letters) != 1 {
			t.Errorf("%d buttons copy it with the instructions", len(letters))
		}
		if later := b.get("/m/new-1").Body.String(); strings.Contains(later, code) {
			t.Error("the code is still on the page when it is loaded again")
		}

		again := parse(t, b.on("new-1", "invite")).part("invited")
		next := again.all(func(n node) bool { return n.Data == "code" })[0].text()
		if next == command || !strings.HasPrefix(next, "curl ") {
			t.Errorf("the new command: %q", next)
		}
		if _, err := h.ops.Enroll(h.ctx, ops.EnrollRequest{Code: code, Key: testKey(1), Hostname: "x", HostKeys: []string{keyLine(200, "")}}); err == nil {
			t.Error("the old command still works")
		}

		// The page that shows the command becomes the one that asks for the check code.
		before := h.page(b, "/m/new-1").part("side").attr("data-state")
		check := h.enroll(next[strings.LastIndex(next, " ")+1:])
		after := h.page(b, "/m/new-1").part("side")
		if after.attr("data-state") == before {
			t.Error("the page does not notice that the machine has enrolled")
		}
		page := b.follow(b.on("new-1", "confirm", "code", check)).part("side")
		wantText(t, "after confirming", page.text(), "已放行，等它连上来")

		must(h.ops.Revoke(h.ctx, h.alice, "new-1"))
		user := settingsOf("east", "", "x")
		user.User = new("ubuntu")
		h.active("new-1", user)
		must(h.ops.Revoke(h.ctx, h.alice, "new-1"))
		form := h.page(b, "/new?name=new-1").part("side")
		values := map[string]string{}
		for _, n := range form.all(func(n node) bool { return n.Data == "input" && n.attr("type") != "radio" }) {
			values[n.attr("name")] = n.attr("value")
		}
		if want := map[string]string{"name": "new-1", "group": "east", "until": "", "note": "x", "user": "ubuntu"}; !reflect.DeepEqual(values, want) {
			t.Errorf("the form for the same name: %v", values)
		}
	})
}

// What cannot be done is explained next to what was asked for, and changes nothing.
func TestWhatDoesNotWork(t *testing.T) {
	inHop(t, func(h *hop) {
		h.invite("inv", ops.InviteOptions{})
		checkCode := h.pending("pend", settingsOf("east", "", ""))
		act := h.active("act", settingsOf("east", "2026-10-31", "note"))
		h.connect(act, hub.StateOnline, working(), hub.Login{Person: "alice"})
		h.active("gone", ops.InviteOptions{})
		h.person("bob", 101, "bob@work")
		b := h.loggedIn(h.alice)
		must(h.ops.Revoke(h.ctx, h.alice, "gone"))
		private := "-----BEGIN OPENSSH PRIVATE KEY-----\nc2VjcmV0c2VjcmV0\n-----END OPENSSH PRIVATE KEY-----"
		machineKey := must(h.store.MachineByName(h.ctx, "act")).PublicKey

		before := must(h.ops.Events(h.ctx, h.alice, store.EventFilter{}))
		for _, c := range []struct {
			what   string
			answer *httptest.ResponseRecorder
			want   []string // on the page, ! means it is not there
			wrong  string   // the names of the fields that are marked
		}{
			{"nothing entered", b.post("/new"), []string{"请填一个名字"}, "name"},
			{"everything wrong", b.post("/new", "name", "a b", "group", "x y", "until", "2026-09-30", "note", strings.Repeat("x", 501), "user", "a b"),
				[]string{"机器名只能用字母、数字和连字符", "分组名里不能有空格", "到期日不能早于今天", "备注最长 500 个字符", "登录用户应是机器上的用户名"}, "name group until note user"},
			{"a name in use", b.post("/new", "name", "act", "until", "x"), []string{"已经有一台叫 act 的机器，换一个名字", "到期日要写成"}, "name until"},
			{"a name that has a command", b.post("/new", "name", "INV"), []string{"inv 已经有一条接入命令，要换一条就打开它重新生成"}, "name"},
			{"a name that waits", b.post("/new", "name", "pend"), []string{"pend 已经执行过接入命令，正在等你确认，换一个名字"}, "name"},
			{"no check code", b.on("pend", "confirm", "code", " "), []string{"请填对方发来的核对码"}, "code"},
			{"half a check code", b.on("pend", "confirm", "code", "ABCD-EFGH"), []string{"核对码是 16 位，收到的是 8 位"}, "code"},
			{"confirm what is in use", b.on("act", "confirm", "code", checkCode), []string{"act 已经放行，不用再确认。", "可以登录"}, ""},
			{"refuse what is in use", b.on("act", "refuse"), []string{"act 已经放行，不能再拒绝。"}, ""},
			{"a new command for what is in use", b.on("act", "invite"), []string{"已经有一台叫 act 的机器。"}, ""},
			{"a new command for what is gone", b.on("gone", "invite"), []string{"gone 已经吊销了。", "用这个名字重新接入"}, ""},
			{"revoke what is gone", b.on("gone", "revoke"), []string{"gone 已经吊销了。"}, ""},
			{"kick what waits", b.on("pend", "kick"), []string{"pend 还在等你确认，没有连上来。"}, ""},
			{"check what has not enrolled", b.on("inv", "check"), []string{"inv 还没有执行接入命令。"}, ""},
			{"a page of another machine", b.post("/m/act/revoke", "id", "999"), []string{"这个名字现在属于另一台机器，没有执行。", "可以登录", "!吊销 act？"}, ""},
			{"a form without a machine", b.post("/m/act/revoke"), []string{"没有执行"}, ""},
			{"wrong settings", b.on("act", "set", "group", "a b", "was_group", "east", "until", "2026-01-01", "was_until", "2026-10-31", "note", "new", "was_note", "note"),
				[]string{"分组名里不能有空格", "到期日不能早于今天", "修改资料"}, "group until"},
			{"a person without anything", b.post("/people/add"), []string{"请填名字", "请粘贴公钥", "加人"}, "name key"},
			{"a person with a bad name", b.post("/people/add", "name", "a b", "key", "ssh-ed25519 AAAA"), []string{"人名只能用字母", "这不是一把完整的公钥"}, "name key"},
			{"a person who is there", b.post("/people/add", "name", "bob", "key", keyLine(120, "")), []string{"已经有 bob 了。要加一把公钥，点名字旁边的“加公钥”"}, "name"},
			{"the key of a person", b.post("/people/add", "name", "carol", "key", keyLine(101, "")), []string{"这把公钥已经登记在 bob 名下"}, "key"},
			{"the key of a machine", b.post("/people/add", "key_for", "bob", "key", machineKey), []string{"已经登记为机器 act 的密钥", "给 bob 加一把公钥"}, "key"},
			{"a private key", b.post("/people/add", "name", "carol", "key", private), []string{"收到的是私钥，不是公钥", "!c2VjcmV0"}, "key"},
			{"a private key as a name", b.post("/people/add", "name", private, "key", private), []string{"!c2VjcmV0", "!PRIVATE"}, "name key"},
			{"a private key for a key", b.post("/people/add", "key_for", private, "key", keyLine(120, "")), []string{"没有这个人", "!c2VjcmV0"}, ""},
			{"a key for nobody", b.post("/people/add", "key_for", "carol", "key", keyLine(120, "")), []string{"没有叫 carol 的人"}, ""},
			{"remove myself", b.post("/people/remove", "name", "alice"), []string{"不能移除自己。"}, ""},
			{"remove nobody", b.post("/people/remove", "name", "carol"), []string{"没有叫 carol 的人"}, ""},
			{"an action that does not exist", b.on("act", "explode"), []string{"没有这个页面"}, ""},
		} {
			if c.answer.Code != http.StatusUnprocessableEntity && c.answer.Code != http.StatusNotFound {
				t.Errorf("%s: %d", c.what, c.answer.Code)
			}
			page := parse(t, c.answer)
			wantText(t, c.what, page.text(), c.want...)
			for _, s := range c.want {
				if absent, ok := strings.CutPrefix(s, "!"); ok && strings.Contains(c.answer.Body.String(), absent) {
					t.Errorf("%s: %q is in the page", c.what, absent)
				}
			}
			var wrong []string
			for _, n := range page.all(func(n node) bool { return n.attr("aria-invalid") == "true" }) {
				wrong = append(wrong, n.attr("name"))
			}
			if got := strings.Join(wrong, " "); got != c.wrong {
				t.Errorf("%s: marks %q, want %q", c.what, got, c.wrong)
			}
			if c.wrong != "" && len(page.all(func(n node) bool { return n.attr("role") == "alert" })) != len(wrong) {
				t.Errorf("%s: %d fields are marked, but not as many explained", c.what, len(wrong))
			}
		}
		if after := must(h.ops.Events(h.ctx, h.alice, store.EventFilter{})); !reflect.DeepEqual(after, before) {
			t.Errorf("something was recorded: %+v", after[:len(after)-len(before)])
		}

		// What was entered is still there.
		values := map[string]string{}
		for _, n := range parse(t, b.post("/new", "name", "a b", "group", "g", "until", "2026-12-24", "note", `say "hi"`, "user", "ubuntu")).all(func(n node) bool { return n.Data == "input" && n.attr("type") != "search" && n.attr("type") != "radio" }) {
			values[n.attr("name")] = n.attr("value")
		}
		if want := map[string]string{"name": "a b", "group": "g", "until": "2026-12-24", "note": `say "hi"`, "user": "ubuntu"}; !reflect.DeepEqual(values, want) {
			t.Errorf("the form comes back with %v", values)
		}
	})
}

// Nothing that hop answers may contain the right check code: whoever could read
// it there would not ask the person at the machine.
func TestTheCheckCodeIsNeverShown(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		right := h.pending("pend", ops.InviteOptions{})
		plain := strings.ReplaceAll(right, "-", "")
		wrong := hopnames.CheckCode(testKey(99))
		if wrong == right {
			t.Fatal("both codes are the same")
		}
		for what, w := range map[string]*httptest.ResponseRecorder{
			"the list": b.get("/"), "the machine": b.get("/m/pend"), "asking to refuse": b.get("/m/pend?ask=refuse"), "a poll": b.poll("/m/pend"),
			"a wrong code": b.on("pend", "confirm", "code", wrong), "almost": b.on("pend", "confirm", "code", right[:len(right)-1]), "nothing": b.on("pend", "confirm"),
			"the records": b.get("/log"), "a new machine of that name": b.post("/new", "name", "pend"),
		} {
			sent := strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(w.Body.String()))
			for name, values := range w.Header() {
				sent += name + strings.ToUpper(strings.Join(values, ""))
			}
			typed := what == "almost" // comes back in the field, one letter short
			if strings.Contains(sent, plain) || !typed && strings.Contains(sent, plain[:8]) {
				t.Errorf("%s: the right code is in the answer", what)
			}
		}
		page := parse(t, b.on("pend", "confirm", "code", wrong)).part("pending")
		wantText(t, "a wrong code", page.text(), "核对码对不上，没有放行。请对方重新看一遍屏幕；还是对不上，说明这不是要接入的机器，应该拒绝。")
		if got := page.all(class("code"))[0].attr("value"); got != wrong {
			t.Errorf("the field has %q", got)
		}
		if m := h.machine("pend"); m.State != ops.StatePending {
			t.Errorf("the machine is %s", m.State)
		}
	})
}

// set leaves alone what was changed by somebody else while the form was open.
func TestSetOnlyChangesWhatWasEdited(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		h.active("m", settingsOf("east", "2026-12-31", "two\nlines"))
		form := []string{}
		for _, n := range h.page(b, "/m/m?edit=1").part("side").all(func(n node) bool { return n.Data == "input" && n.attr("name") != "id" }) {
			value := n.attr("value")
			if n.attr("name") == "note" {
				value = strings.ReplaceAll(value, "\n", "") // as browsers do
			}
			form = append(form, n.attr("name"), value)
		}
		page := b.follow(b.on("m", "set", form...))
		wantText(t, "nothing edited", page.text(), "没有改动")
		must2(h.ops.Update(h.ctx, h.alice, "m", ops.Settings{Until: new("2027-01-31"), Group: new("west")}))
		form[slices.Index(form, "note")+1] = "one line"
		wantText(t, "the note edited", b.follow(b.on("m", "set", form...)).text(), "已保存")
		if m := h.machine("m"); m.Group != "west" || m.Note != "one line" || ops.LastDay(*m.ExpiresAt) != "2027-01-31" {
			t.Errorf("now %s, %s, %v", m.Group, m.Note, m.ExpiresAt)
		}
		if e := must(h.ops.Events(h.ctx, h.alice, store.EventFilter{Limit: 1}))[0]; !reflect.DeepEqual(e.Detail, map[string]any{"note": "one line"}) {
			t.Errorf("recorded: %v", e.Detail)
		}
	})
}

func TestCheckingNow(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		m := h.active("m", ops.InviteOptions{})
		for _, c := range []struct {
			state hub.State
			check *hub.Check
			want  string
		}{
			{hub.StateOnline, working(), "检查过了，登录服务正常"},
			{hub.StateUnresponsive, &hub.Check{}, "检查过了，登录服务仍然没响应"},
			{hub.StateUnresponsive, &hub.Check{Refused: "Not allowed at this time"}, "检查过了，仍然暂时拒绝登录"},
			{hub.StateOffline, nil, "没有检查成，机器现在没有连上 hop"},
		} {
			h.live.set(m.ID, hub.Status{State: c.state, Since: time.Now(), Check: c.check})
			wantText(t, c.want, b.follow(b.on("m", "check")).part("news").text(), c.want)
		}
	})
}

// With a database that cannot be written, every action says that it did not work.
func TestInternalErrors(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		h.invite("inv", ops.InviteOptions{})
		right := h.pending("pend", ops.InviteOptions{})
		m := h.active("act", ops.InviteOptions{})
		h.connect(m, hub.StateOnline, working(), hub.Login{Person: "alice"})
		h.person("bob", 101, "")
		db := must(sql.Open("sqlite", h.path))
		defer db.Close()
		must(db.Exec("CREATE TRIGGER full BEFORE INSERT ON events BEGIN SELECT RAISE(ABORT, 'disk is full'); END"))

		for what, w := range map[string]*httptest.ResponseRecorder{
			"invite": b.post("/new", "name", "x"), "invite again": b.on("inv", "invite"), "confirm": b.on("pend", "confirm", "code", right), "refuse": b.on("pend", "refuse"),
			"revoke": b.on("act", "revoke"), "set": b.on("act", "set", "group", "g"), "add": b.post("/people/add", "name", "carol", "key", keyLine(102, "")),
			"remove": b.post("/people/remove", "name", "bob"),
		} {
			errors := parse(t, w).all(class("err"))
			if w.Code != http.StatusInternalServerError || len(errors) != 1 || errors[0].text() != broken {
				t.Errorf("%s: %d, %d messages\n%.3000s", what, w.Code, len(errors), w.Body)
			}
			if strings.Contains(w.Body.String(), "disk is full") {
				t.Errorf("%s: the cause is on the page", what)
			}
		}
		if inv, pend, act := h.machine("inv"), h.machine("pend"), h.machine("act"); inv.State != ops.StateInvited || pend.State != ops.StatePending || act.State != ops.StateOnline || act.Group != "" {
			t.Errorf("something changed: %+v %+v %+v", inv, pend, act)
		}
		// The logins are gone all the same, and the page says so.
		w := b.on("act", "kick")
		wantText(t, "kick", parse(t, w).part("logins").text(), "登录已经断开，但是 hop 内部出错了，这件事没有记下来。", "!什么都没有改变")
	})
}

// An action goes on when the browser does not wait for the answer.
func TestActionsOutliveTheRequest(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		m := h.active("m", ops.InviteOptions{})
		h.connect(m, hub.StateOnline, working())
		answered := h.handler
		h.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, leave := context.WithCancel(r.Context())
			h.live.checking = leave
			answered.ServeHTTP(w, r.WithContext(ctx))
			if ctx.Err() == nil {
				t.Error("the browser is still there")
			}
		})
		if w := b.on("m", "check"); w.Code != http.StatusSeeOther {
			t.Errorf("got %d", w.Code)
		}
	})
}
