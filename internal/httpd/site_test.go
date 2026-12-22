package httpd

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/install"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

func TestMain(m *testing.M) {
	time.Local = must(time.LoadLocation("Asia/Shanghai"))
	os.Exit(m.Run())
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// anAdmin is what tests add people as when it is not about access.
var anAdmin = store.AccessEdit{Role: store.RoleAdmin}

// asAdmin is the same for ops.
var asAdmin = ops.AccessEdit{Role: store.RoleAdmin}

// made is must for what also tells how the change affected who may log in where.
func made[T any](v T, _ store.AccessChange, err error) T { return must(v, err) }

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testKey(n byte) ssh.PublicKey {
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = n
	return must(ssh.NewPublicKey(ed25519.NewKeyFromSeed(seed).Public()))
}

func keyLine(n byte, comment string) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(testKey(n)))) + " " + comment
}

// fakeLive is a hub in which the test decides who is connected.
type fakeLive struct {
	mu       sync.Mutex
	status   map[int64]hub.Status
	keys     map[string]bool
	checking func() // is called while a check is going on
	may      func(person, machine int64) bool
	probed   []string   // addresses
	probing  error      // is what trying an address comes to
	watching hub.Status // of a machine that hop has begun to connect to, or zero if it works
}

func (f *fakeLive) KeysInUse() map[string]bool { return f.keys }

func (f *fakeLive) Status(id int64) hub.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.status[id]; ok {
		return s
	}
	return hub.Status{State: hub.StateOffline}
}

func (f *fakeLive) set(id int64, s hub.Status) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status[id] = s
}

func (f *fakeLive) Check(ctx context.Context, id int64) (hub.Status, error) {
	if f.checking != nil {
		f.checking()
	}
	if err := ctx.Err(); err != nil {
		return hub.Status{}, err
	}
	s := f.Status(id)
	if s.Check != nil {
		c := *s.Check
		c.At = time.Now()
		s.Check = &c
		f.set(id, s)
	}
	return s, nil
}

func (f *fakeLive) DropMachine(id int64, _ string) { f.set(id, hub.Status{State: hub.StateOffline}) }

func (f *fakeLive) DropSessions(id int64) int {
	s := f.Status(id)
	n := len(s.Logins)
	s.Logins = nil
	f.set(id, s)
	return n
}

func (f *fakeLive) DropPerson(int64) {}

// Watch finds a machine that works, unless the test wants another one.
func (f *fakeLive) Watch(id int64) {
	s := f.watching
	if s.State == "" {
		s = hub.Status{State: hub.StateOnline, Check: &hub.Check{OK: true, HostKeyOK: true}}
	}
	s.Since = time.Now()
	f.set(id, s)
}

func (f *fakeLive) Probe(_ context.Context, address string, _ []string) error {
	f.probed = append(f.probed, address)
	return f.probing
}

// DropNotAllowed leaves logins alone that a test has not given a person.
func (f *fakeLive) DropNotAllowed() (dropped []hub.Dropped, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, s := range f.status {
		var kept []hub.Login
		for _, l := range s.Logins {
			if l.PersonID == 0 || f.may(l.PersonID, id) {
				kept = append(kept, l)
			} else {
				dropped = append(dropped, hub.Dropped{PersonID: l.PersonID, MachineID: id})
			}
		}
		s.Logins = kept
		f.status[id] = s
	}
	return dropped, nil
}

// fakeAlerts is a notifier for which the test decides how it is going.
type fakeAlerts struct {
	trouble ops.AlertTrouble
	after   time.Duration
	err     error // of a test
	tests   int
}

func (f *fakeAlerts) Test(context.Context) error  { f.tests++; return f.err }
func (f *fakeAlerts) Failing() ops.AlertTrouble   { return f.trouble }
func (f *fakeAlerts) OfflineAfter() time.Duration { return f.after }

// hop is a hop in a bubble of fake time, with its web pages.
type hop struct {
	*testing.T
	ctx     context.Context
	path    string // of the database
	store   *store.Store
	ops     *ops.Ops
	live    *fakeLive
	alice   int64
	next    byte // for keys of machines
	site    *site
	handler http.Handler
}

func siteConfig(o *ops.Ops, s *store.Store) Config {
	return Config{Script: []byte("#!/bin/bash\n"), Ping: s.Ping, Ops: o, PublicURL: "https://hop.example.com",
		Address: install.Address{Host: "hop.example.com", Port: 17300}, HostKey: testKey(250)}
}

func inHop(t *testing.T, test func(h *hop)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "hop.db")
		db := must(store.Create(path))
		defer db.Close()
		h := &hop{T: t, ctx: t.Context(), path: path, store: db, live: &fakeLive{status: map[int64]hub.Status{}}}
		h.live.may = func(person, machine int64) bool { return must(db.MayLogin(h.ctx, person, machine)) }
		h.ops = ops.New(db, h.live, "https://hop.example.com")
		h.site = must(newSite(siteConfig(h.ops, db)))
		h.handler = h.site.handler()
		h.at("2026-10-01 09:00")
		h.alice = h.person("alice", 100, "alice@laptop")
		test(h)
	})
}

// at lets time pass until a moment such as 2026-12-22 15:00.
func (h *hop) at(moment string) {
	h.Helper()
	t := must(time.ParseInLocation("2006-01-02 15:04", moment, time.Local))
	if t.Before(time.Now()) {
		h.Fatalf("%s is over", moment)
	}
	time.Sleep(time.Until(t))
}

func (h *hop) person(name string, key byte, comment string) int64 {
	h.Helper()
	return must(h.ops.AddPerson(h.ctx, h.alice, name, []byte(keyLine(key, comment)), h.newcomer(name))).Person.ID
}

// newcomer is what to add somebody with: an administrator, if they are not there yet.
func (h *hop) newcomer(name string) ops.AccessEdit {
	if _, err := h.store.PersonByName(h.ctx, name); err == nil {
		return ops.AccessEdit{}
	}
	return asAdmin
}

func (h *hop) invite(name string, o ops.InviteOptions) string {
	h.Helper()
	return must(h.ops.Invite(h.ctx, h.alice, name, o)).Code
}

func (h *hop) enroll(code string) (check string) {
	h.Helper()
	h.next++
	return must(h.ops.Enroll(h.ctx, ops.EnrollRequest{
		Code: code, Key: testKey(h.next), RemoteIP: fmt.Sprintf("203.0.113.%d", h.next), Hostname: fmt.Sprintf("edge-node-%02d", h.next),
		OS: "Debian 12", Arch: "x86_64", HostKeys: []string{keyLine(200+h.next, "")},
	})).CheckCode
}

func (h *hop) pending(name string, o ops.InviteOptions) (check string) {
	h.Helper()
	return h.enroll(h.invite(name, o))
}

func (h *hop) active(name string, o ops.InviteOptions) ops.Machine {
	h.Helper()
	return must(h.ops.Confirm(h.ctx, h.alice, name, h.pending(name, o))).Machine
}

// direct adds a machine that hop connects to.
func (h *hop) direct(name, address string, o ops.InviteOptions) ops.Machine {
	h.Helper()
	return must(h.ops.AddDirect(h.ctx, h.alice, name, address, []byte(keyLine(199, "")), o)).Machine
}

func (h *hop) connect(m ops.Machine, state hub.State, c *hub.Check, logins ...hub.Login) {
	h.Helper()
	must(h.store.StartPresence(h.ctx, m.ID, m.IP, time.Now()))
	if c != nil {
		c.At = time.Now()
	}
	h.live.set(m.ID, hub.Status{State: state, Since: time.Now(), RemoteIP: m.IP, Check: c, Logins: logins})
}

func (h *hop) disconnect(m ops.Machine, reason string) {
	h.Helper()
	rows := must(h.store.Presence(h.ctx, m.ID))
	check(h.T, h.store.EndPresence(h.ctx, rows[len(rows)-1].ID, reason, time.Now()))
	h.live.set(m.ID, hub.Status{State: hub.StateOffline})
}

func (h *hop) record(kind string, person int64, m ops.Machine, detail map[string]any) {
	h.Helper()
	check(h.T, h.store.AddEvent(h.ctx, store.NewEvent{At: time.Now(), Kind: kind, PersonID: person, MachineID: m.ID, Detail: detail}))
}

func settingsOf(group, until, note string) ops.InviteOptions {
	return ops.InviteOptions{Settings: ops.Settings{Group: &group, Until: &until, Note: &note}}
}

func (h *hop) machine(name string) ops.Machine {
	h.Helper()
	return must(h.ops.Machine(h.ctx, h.alice, name))
}

// browser keeps the cookies that hop sets, as a browser would.
type browser struct {
	h       *hop
	cookies map[string]string
	header  http.Header // sent with every request
}

func (h *hop) browser() *browser {
	return &browser{h: h, cookies: map[string]string{}, header: http.Header{}}
}

// loggedIn is a browser in which the person has opened a link of ssh hop web.
func (h *hop) loggedIn(person int64) *browser {
	h.Helper()
	b := h.browser()
	if a := b.logIn(h.webCode(person), ""); a.Code != http.StatusSeeOther {
		h.Fatalf("logging in: %d %s", a.Code, a.Body)
	}
	return b
}

func (h *hop) webCode(person int64) string {
	h.Helper()
	link, _, err := h.ops.NewWebLink(person)
	check(h.T, err)
	return must(url.Parse(link)).Fragment
}

func (b *browser) logIn(code, next string) *httptest.ResponseRecorder {
	return b.post("/login", "code", code, "next", next)
}

func (b *browser) get(path string) *httptest.ResponseRecorder {
	return b.do(httptest.NewRequest("GET", path, nil))
}

// poll is what the script of an open page does every few seconds.
func (b *browser) poll(path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.Header.Set("X-Hop-Poll", "1")
	return b.do(r)
}

// post sends a form of names and values.
func (b *browser) post(path string, fields ...string) *httptest.ResponseRecorder {
	form := url.Values{}
	for i := 0; i < len(fields); i += 2 {
		form.Add(fields[i], fields[i+1])
	}
	r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return b.do(r)
}

func (b *browser) do(r *http.Request) *httptest.ResponseRecorder {
	for name, value := range b.cookies {
		r.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	for name, values := range b.header {
		r.Header[name] = values
	}
	w := httptest.NewRecorder()
	b.h.handler.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c.Value
		}
	}
	return w
}
