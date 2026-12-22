package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/reorx/hop/internal/store"
)

// phone takes notifications, as ntfy at /topic and as a webhook at /hook.
type phone struct {
	*httptest.Server
	mu     sync.Mutex
	broken bool
	ntfy   []notification
	hook   []notification
}

type notification struct {
	Kind, Title, Text, URL string
	Machines               []string
	token, priority        string // only of ntfy
}

func newPhone(t *testing.T) *phone {
	p := &phone{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.broken {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var n notification
		if r.URL.Path == "/hook" {
			if err := json.Unmarshal(body, &n); err != nil {
				t.Errorf("%v: %s", err, body)
			}
			p.hook = append(p.hook, n)
			return
		}
		title, _ := new(mime.WordDecoder).DecodeHeader(r.Header.Get("X-Title"))
		p.ntfy = append(p.ntfy, notification{Title: title, Text: string(body), URL: r.Header.Get("X-Click"), token: r.Header.Get("Authorization"), priority: r.Header.Get("X-Priority")})
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *phone) breaks(broken bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.broken = broken
}

// about are the kinds of the messages about a machine, in order.
func (p *phone) about(machine string) (kinds []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, n := range p.hook {
		if slices.Contains(n.Machines, machine) && n.Kind != store.AlertPending {
			kinds = append(kinds, n.Kind)
		}
	}
	return kinds
}

const waitBeforeTelling = 4 * time.Second // machines have to connect again within this time

func newHopWithPhone(t *testing.T) (*hopServer, *phone) {
	t.Helper()
	p := newPhone(t)
	h := prepareHopProcess(t)
	h.addr, h.publicURL = h.address(), fmt.Sprintf("http://127.0.0.1:%d", h.http)
	h.flags = []string{"--ntfy-url", p.URL + "/topic", "--ntfy-token", "tk_secret", "--webhook-url", p.URL + "/hook", "--offline-after", waitBeforeTelling.String()}
	h.startProcess()
	return h, p
}

func wantKinds(t *testing.T, when string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: got %q, want %q", when, got, want)
	}
}

// The real program, stopped and killed while machines are away. That people are not
// told twice shows in the messages about the next machine: it goes through the whole
// wait after the restart.
func TestNotifications(t *testing.T) {
	t.Parallel()
	h, p := newHopWithPhone(t)
	alice, a, b, c := h.person("alice"), h.machine("vendor-a"), h.machine("vendor-b"), h.machine("vendor-c")
	told := func(m *machine, kind string) func() bool {
		return func() bool { return slices.Contains(p.about(m.Name), kind) }
	}

	a.dialer.kill()
	waitFor(t, "a message about vendor-a", told(a, store.AlertOffline))
	wantKinds(t, "machines that are there", append(p.about(b.Name), p.about(c.Name)...))

	h.process.Process.Signal(syscall.SIGTERM)
	h.process.wantExitWithin(t, 5*time.Second)
	c.dialer.wantExitWithin(t, patience)
	h.startProcess()
	c.dial()
	waitFor(t, "a message about vendor-b", told(b, store.AlertOffline))
	// Killed right after sending and before writing that down, hop sends it again.
	waitFor(t, "hop to have written down that it told about vendor-b", func() (written bool) {
		h.withStore(func(s *store.Store) {
			written = slices.ContainsFunc(must(s.OpenAlerts(t.Context())), func(a store.Alert) bool {
				return a.MachineID == b.ID && a.Kind == store.AlertOffline && len(a.Detail.SentTo) == 2
			})
		})
		return written
	})

	h.process.kill()
	c.dialer.wantExitWithin(t, patience)
	h.startProcess()
	waitFor(t, "a message about vendor-c", told(c, store.AlertOffline))
	for _, m := range []*machine{a, b, c} {
		wantKinds(t, m.Name+" after two restarts", p.about(m.Name), store.AlertOffline)
		m.dial()
	}
	for _, m := range []*machine{a, b, c} {
		waitFor(t, m.Name+" to be reported as back", told(m, "recovered"))
		wantKinds(t, m.Name+" when it is back", p.about(m.Name), store.AlertOffline, "recovered")
	}

	if r := alice.run("hop", "notify", "test"); r.code != 0 || !strings.HasPrefix(r.stdout, "测试通知已经发出") {
		t.Errorf("%+v", r)
	}
	p.breaks(true)
	for range 2 {
		if r := alice.run("hop", "notify", "test"); r.code != 1 || !strings.HasPrefix(r.stderr, "测试通知没有送到：ntfy 服务器自己出错了（HTTP 500），webhook 的服务器自己出错了（HTTP 500）\n") {
			t.Errorf("%+v", r)
		}
	}
	if r := alice.run("hop", "ls"); !strings.Contains(r.stdout, " 起一直发不出去：ntfy 服务器自己出错了（HTTP 500）") {
		t.Errorf("%s", r.stdout)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.ntfy) != len(p.hook) {
		t.Errorf("%d messages for ntfy, %d for the webhook", len(p.ntfy), len(p.hook))
	}
	for i, n := range p.ntfy {
		w := p.hook[i]
		if n.Title != w.Title || n.Text != w.Text || n.URL != w.URL || n.token != "Bearer tk_secret" || n.priority != "default" {
			t.Errorf("ntfy got %+v\nthe webhook got %+v", n, w)
		}
	}
	if first := p.ntfy[0]; first.Title != "vendor-a 离线" || first.URL != h.publicURL+"/m/vendor-a" {
		t.Errorf("%+v", first)
	}
	for _, secret := range []string{"tk_secret", "/topic", "/hook", p.Listener.Addr().String()} {
		if h.process.logContains(secret) {
			t.Errorf("%s is in the log", secret)
		}
	}
}

func TestNotificationsAreOff(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, m := h.person("alice"), h.machine("vendor-a")
	if r := alice.run("hop", "notify", "test"); r.code != 1 || !strings.Contains(r.stderr, "--ntfy-url") {
		t.Errorf("%+v", r)
	}
	m.dialer.kill()
	waitFor(t, "the machine to be offline", func() bool { return m.lastPresence().OfflineAt != nil })
	if r := alice.run("hop", "ls"); strings.Contains(r.stdout, "通知") {
		t.Errorf("%s", r.stdout)
	}
	h.withStore(func(s *store.Store) {
		if open := must(s.OpenAlerts(t.Context())); len(open) != 0 {
			t.Errorf("%+v", open)
		}
	})
}
