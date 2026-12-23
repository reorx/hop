package notify

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

var update = flag.Bool("update", false, "write the golden files instead of comparing with them")

// sample is one of the messages that people can get, and when.
type sample struct {
	when string
	Message
	urgent bool
}

// samples has every kind of message, for one machine and for several.
func samples() []sample {
	at := func(s string) time.Time { return must(time.ParseInLocation("2006-01-02 15:04", s, time.Local)) }
	now := at("2026-12-22 15:00")
	n := New(Config{PublicURL: "https://hop.example.com", OfflineAfter: 10 * time.Minute}, nil, nil)
	var out []sample
	add := func(when, kind string, items ...item) {
		b := batch{kind: kind, items: items}
		out = append(out, sample{when, n.compose(b, now), b.urgent()})
	}
	machine := func(name string, state ops.State) ops.Machine {
		return ops.Machine{Machine: store.Machine{Name: name, Mode: store.ModeDial, Status: store.StatusActive}, State: state}
	}
	direct := func(name string, state ops.State) ops.Machine {
		m := machine(name, state)
		m.Mode = store.ModeDirect
		return m
	}
	never := func(name string) ops.Machine {
		m := machine(name, ops.StateOffline)
		m.NeverConnected = true
		return m
	}
	refusing := machine("ctrl-0", ops.StateUnresponsive)
	refusing.Check = &hub.Check{Refused: "Not allowed at this time"}
	expiring := func(name, last string) ops.Machine {
		m := machine(name, ops.StateOnline)
		m.ExpiresAt = new(at(last+" 00:00").AddDate(0, 0, 1))
		return m
	}
	of := func(m ops.Machine, started string, d store.AlertDetail) item {
		a := store.Alert{StartedAt: at(started), Detail: d}
		if d.Since.IsZero() {
			a.Detail.Since = a.StartedAt
		}
		return item{&alert{Alert: a}, m}
	}
	back := func(m ops.Machine, from, to string, never bool) item {
		i := of(m, from, store.AlertDetail{NeverConnected: never})
		i.alert.EndedAt = new(at(to))
		return i
	}
	none := store.AlertDetail{}
	fleet := func(n int) (names []string) {
		for i := range n {
			names = append(names, fmt.Sprintf("site-%02d", i+1))
		}
		return names
	}

	add("离线满 10 分钟", store.AlertOffline, of(machine("vendor-a", ops.StateOffline), "2026-12-22 14:50", none))
	byHand := machine("ctrl-1", ops.StateOffline)
	byHand.LoginUser, byHand.Startup = "deploy", store.StartupManual
	add("设不了开机自启的机器离线", store.AlertOffline, of(byHand, "2026-12-22 14:50", none))
	add("昨晚关机，设成 12 小时才通知的", store.AlertOffline, of(machine("vendor-a", ops.StateOffline), "2026-12-21 22:10", none))
	add("直连的机器离线", store.AlertOffline, of(direct("web-1", ops.StateOffline), "2026-12-22 14:50", none))
	add("登录服务没响应", store.AlertOffline, of(machine("ctrl-0", ops.StateUnresponsive), "2026-12-22 14:50", none))
	add("直连的机器登录服务没响应", store.AlertOffline, of(direct("web-1", ops.StateUnresponsive), "2026-12-22 14:50", none))
	add("机器暂时拒绝登录", store.AlertOffline, of(refusing, "2026-12-22 14:50", none))
	add("放行后一直没连上来", store.AlertOffline, of(never("vendor-b"), "2026-12-22 14:50", none))
	add("两台一起离线", store.AlertOffline, of(machine("ctrl-0", ops.StateOffline), "2026-12-22 14:50", none), of(machine("ctrl-1", ops.StateOffline), "2026-12-22 14:50", none))
	add("几台同时出不同的问题", store.AlertOffline, of(machine("ctrl-0", ops.StateUnresponsive), "2026-12-22 14:49", none),
		of(machine("relay-1", ops.StateOffline), "2026-12-22 14:50", none), of(never("vendor-b"), "2026-12-22 14:50", none), of(machine("vendor-c", ops.StateOffline), "2026-12-22 14:50", none))
	var many []item
	for _, name := range fleet(14) {
		many = append(many, of(machine(name, ops.StateOffline), "2026-12-22 14:50", none))
	}
	add("很多台同时离线", store.AlertOffline, many...)
	add("恢复了", kindRecovered, back(machine("vendor-a", ops.StateOnline), "2026-12-22 14:10", "2026-12-22 14:59", false))
	add("第一次连上来", kindRecovered, back(machine("vendor-b", ops.StateOnline), "2026-12-22 14:10", "2026-12-22 14:59", true))
	add("几台一起恢复", kindRecovered, back(machine("ctrl-0", ops.StateOnline), "2026-12-22 14:10", "2026-12-22 14:59", false),
		back(machine("ctrl-1", ops.StateOnline), "2026-12-22 14:11", "2026-12-22 14:59", false), back(machine("vendor-b", ops.StateOnline), "2026-12-21 22:10", "2026-12-22 14:59", true))
	many = nil
	for _, name := range fleet(14) {
		many = append(many, back(machine(name, ops.StateOnline), "2026-12-22 14:10", "2026-12-22 14:59", false))
	}
	add("很多台一起恢复", kindRecovered, many...)
	add("有新机器等你确认", store.AlertPending, of(machine("vendor-b", ops.StatePending), "2026-12-22 14:59", store.AlertDetail{IP: "203.0.113.9", Hostname: "edge-node-02"}))
	add("两台新机器等你确认", store.AlertPending, of(machine("vendor-b", ops.StatePending), "2026-12-22 14:59", store.AlertDetail{IP: "203.0.113.9", Hostname: "edge-node-02"}),
		of(machine("vendor-c", ops.StatePending), "2026-12-22 14:59", store.AlertDetail{IP: "203.0.113.10", Hostname: strings.Repeat("很长的主机名", 20) + "\n\u202e\x1b[2J"}))
	add("主机密钥变了", store.AlertHostKey, of(machine("vendor-a", ops.StateOnline), "2026-12-22 14:59", none))
	add("两台的主机密钥变了", store.AlertHostKey, of(machine("ctrl-0", ops.StateOnline), "2026-12-22 14:59", none), of(machine("vendor-a", ops.StateOnline), "2026-12-22 14:59", none))
	add("有人在别处使用机器的密钥", store.AlertKeyReused, of(machine("vendor-a", ops.StateOnline), "2026-12-22 14:59", store.AlertDetail{IP: "203.0.113.77"}))
	add("几台机器的密钥都在别处使用", store.AlertKeyReused, of(machine("ctrl-0", ops.StateOnline), "2026-12-22 14:59", store.AlertDetail{IP: "203.0.113.77"}),
		of(machine("ctrl-1", ops.StateOnline), "2026-12-22 14:59", store.AlertDetail{IP: "203.0.113.77"}), of(machine("vendor-a", ops.StateOnline), "2026-12-22 14:59", store.AlertDetail{IP: "203.0.113.78"}))
	add("3 天后到期", store.AlertExpiring, of(expiring("vendor-a", "2026-12-25"), "2026-12-22 09:00", none))
	add("hop 停过，补发时只剩一天", store.AlertExpiring, of(expiring("vendor-a", "2026-12-23"), "2026-12-20 09:00", none))
	add("两台快到期", store.AlertExpiring, of(expiring("vendor-a", "2026-12-25"), "2026-12-22 09:00", none), of(expiring("vendor-b", "2026-12-22"), "2026-12-19 09:00", none))
	add("有人登录（默认不发）", store.AlertLogin, of(machine("vendor-a", ops.StateOnline), "2026-12-22 14:59", store.AlertDetail{Person: "alice", IP: "198.51.100.7"}))
	add("几乎同时的几次登录（默认不发）", store.AlertLogin, of(machine("vendor-a", ops.StateOnline), "2026-12-22 14:59", store.AlertDetail{Person: "alice", IP: "198.51.100.7"}),
		of(machine("ctrl-0", ops.StateOnline), "2026-12-22 14:59", store.AlertDetail{Person: "bob", IP: "198.51.100.8"}))
	return append(out, sample{"执行 ssh hop notify test", n.testMessage(now), false})
}

func (s sample) String() string {
	priority := "默认"
	if s.urgent {
		priority = "高"
	}
	return fmt.Sprintf("== %s\n标题：%s\n%s\n点开：%s\n优先级：%s\nJSON：%s %q\n", s.when, s.Title, s.Text, s.URL, priority, s.Kind, s.Machines)
}

func TestGoldenMessages(t *testing.T) {
	var got strings.Builder
	kinds := map[string]bool{}
	for _, s := range samples() {
		fmt.Fprintln(&got, s)
		kinds[s.Kind] = true
		if len(s.Title) > 250 || len(s.Text) > 4096 { // ntfy cuts the first and turns the second into a file
			t.Errorf("%s: a title of %d and a text of %d bytes", s.when, len(s.Title), len(s.Text))
		}
	}
	for _, kind := range append([]string{kindRecovered, kindTest}, store.AlertKinds...) {
		if !kinds[kind] {
			t.Errorf("there is no sample of %s", kind)
		}
	}
	const path = "testdata/messages.txt"
	if *update {
		check(t, os.MkdirAll(filepath.Dir(path), 0o755))
		check(t, os.WriteFile(path, []byte(got.String()), 0o644))
		return
	}
	if want := string(must(os.ReadFile(path))); got.String() != want {
		t.Errorf("%s differs. If that is right, run the tests with -update.\ngot:\n%s\nwant:\n%s", path, got.String(), want)
	}
}

// How a machine starts only matters if nothing starts it.
func TestOnlyMachinesStartedByHandReadDifferently(t *testing.T) {
	now := time.Now()
	n := New(Config{PublicURL: "https://hop.example.com"}, nil, nil)
	for _, state := range []struct {
		ops.State
		never, same bool
	}{{ops.StateOffline, false, false}, {ops.StateOffline, true, true}, {ops.StateUnresponsive, false, true}} {
		text := func(startup string) string {
			m := ops.Machine{Machine: store.Machine{Name: "a", Mode: store.ModeDial, Startup: startup}, State: state.State, NeverConnected: state.never}
			return n.compose(batch{store.AlertOffline, []item{{&alert{Alert: store.Alert{StartedAt: now, Detail: store.AlertDetail{Since: now}}}, m}}}, now).Text
		}
		usual := text("")
		if text(store.StartupService) != usual || text(store.StartupCron) != usual || (text(store.StartupManual) == usual) != state.same {
			t.Errorf("%+v: %q, %q, %q, %q", state, usual, text(store.StartupService), text(store.StartupCron), text(store.StartupManual))
		}
	}
}

// TestRealNtfy sends every sample to the ntfy topic in HOP_TEST_NTFY and reads them
// back. HOP_TEST_NTFY_TOKEN is for a topic that needs one. Only use a server that
// exists for this: the messages stay there.
func TestRealNtfy(t *testing.T) {
	topic, token := os.Getenv("HOP_TEST_NTFY"), os.Getenv("HOP_TEST_NTFY_TOKEN")
	if topic == "" {
		t.Skip("HOP_TEST_NTFY is not set")
	}
	to := newNtfy(topic, token)
	all := samples()
	for _, s := range all {
		check(t, to.send(t.Context(), s.Message, s.urgent))
	}
	r := must(http.NewRequestWithContext(t.Context(), "GET", topic+"/json?poll=1&since=all", nil))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(r)
	check(t, err)
	defer response.Body.Close()
	type arrived struct {
		Event, Title, Message, Click string
		Priority                     int
		Attachment                   any
	}
	var got []arrived
	for d := json.NewDecoder(response.Body); d.More(); {
		var a arrived
		check(t, d.Decode(&a))
		if a.Event == "message" {
			got = append(got, a)
		}
	}
	if len(got) < len(all) {
		t.Fatalf("%d of %d have arrived", len(got), len(all))
	}
	for i, a := range got[len(got)-len(all):] {
		s, priority := all[i], 3 // the default
		if s.urgent {
			priority = 4
		}
		if a.Title != s.Title || a.Message != s.Text || a.Click != s.URL || a.Priority != priority || a.Attachment != nil {
			t.Errorf("%s arrived as %+v", s, a)
		}
	}
	if !t.Failed() {
		t.Logf("%d messages arrived as they were sent", len(all))
	}
}
