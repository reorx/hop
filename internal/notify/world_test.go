package notify

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

func TestMain(m *testing.M) {
	time.Local = must(time.LoadLocation("Asia/Shanghai"))
	slog.SetDefault(slog.New(slog.DiscardHandler))
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		os.Unsetenv(name) // of whoever runs the tests
	}
	os.Exit(m.Run())
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testKey(n int) ssh.PublicKey {
	seed := make([]byte, ed25519.SeedSize)
	seed[0], seed[1] = byte(n), byte(n>>8)
	return must(ssh.NewPublicKey(ed25519.NewKeyFromSeed(seed).Public()))
}

// fakeHub is one in which the test decides who is connected. The rest of what ops
// wants from a hub is of no use here.
type fakeHub struct {
	ops.Live
	mu     sync.Mutex
	status map[int64]hub.Status
}

func (f *fakeHub) Status(id int64) hub.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.status[id]; ok {
		return s
	}
	return hub.Status{State: hub.StateOffline}
}

func (f *fakeHub) set(id int64, s hub.Status) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status[id] = s
}

// inbox is a phone. Nothing arrives while err is set.
type inbox struct {
	mu    sync.Mutex
	err   error
	tries int
	got   []Message
}

func (i *inbox) send(_ context.Context, m Message, _ bool) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.tries++
	if i.err != nil {
		return i.err
	}
	i.got = append(i.got, m)
	return nil
}

func (i *inbox) breaks(err error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.err = err
}

// tried is how many times somebody has tried to send something.
func (i *inbox) tried() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.tries
}

// take returns what has arrived since the last time.
func (i *inbox) take() []Message {
	i.mu.Lock()
	defer i.mu.Unlock()
	got := i.got
	i.got = nil
	return got
}

// world is a hop in a bubble of fake time, with machines that do what the test says.
type world struct {
	t      *testing.T
	ctx    context.Context
	config Config
	poll   time.Duration
	store  *store.Store
	hub    *fakeHub
	ops    *ops.Ops
	phone  *inbox
	extra  map[string]*inbox // other targets, by name
	n      *Notifier

	stop     func()
	machines map[string]*fakeMachine
	keys     int
}

type fakeMachine struct {
	id       int64
	presence int64 // 0 if it is not connected
}

func inWorld(t *testing.T, test func(w *world)) {
	t.Helper()
	inWorldWith(t, eventsEvery, test)
}

// overDays is inWorld for tests in which a lot of time passes. They would take long
// if hop looked for new events every few seconds.
func overDays(t *testing.T, test func(w *world)) {
	t.Helper()
	inWorldWith(t, lookEvery, test)
}

func inWorldWith(t *testing.T, poll time.Duration, test func(w *world)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		db := must(store.Create(filepath.Join(t.TempDir(), "hop.db")))
		defer db.Close()
		w := &world{t: t, poll: poll, ctx: t.Context(), store: db, hub: &fakeHub{status: map[int64]hub.Status{}}, phone: &inbox{}, machines: map[string]*fakeMachine{},
			config: Config{NtfyURL: "https://ntfy.example.com/topic", PublicURL: "https://hop.example.com", OfflineAfter: 10 * time.Minute, Kinds: store.AlertKinds}}
		w.ops = ops.New(db, w.hub, w.config.PublicURL)
		w.at("2026-12-22 08:00")
		w.start()
		defer func() { w.stop() }()
		test(w)
	})
}

// at lets time pass until a moment.
func (w *world) at(moment string) {
	w.t.Helper()
	t := must(time.ParseInLocation("2006-01-02 15:04", moment, time.Local))
	if t.Before(time.Now()) {
		w.t.Fatalf("%s is over", moment)
	}
	time.Sleep(time.Until(t))
	synctest.Wait()
}

func (w *world) pass(d time.Duration) { time.Sleep(d); synctest.Wait() }

// start does what hop serve does.
func (w *world) start() {
	w.t.Helper()
	w.config.StoppedAt, w.config.StartedAt = must(w.store.LastAlive(w.ctx)), time.Now()
	check(w.t, w.store.MarkAlive(w.ctx, time.Now()))
	w.n = New(w.config, w.store, w.ops)
	w.n.poll = w.poll
	w.n.targets = []*target{{name: "ntfy", label: "ntfy 服务器", send: w.phone.send}}
	for name, i := range w.extra {
		w.n.targets = append(w.n.targets, &target{name: name, label: name + " 的服务器", send: i.send})
	}
	ctx, cancel := context.WithCancel(w.ctx)
	done := make(chan struct{})
	go func() { w.n.Run(ctx); close(done) }()
	w.stop = sync.OnceFunc(func() { cancel(); <-done })
	synctest.Wait()
}

// down stops hop, or lets it crash up to 30 seconds after the last mark, and starts
// it again later. Machines that were connected are back after a moment, except for
// those in gone.
func (w *world) down(d, crash time.Duration, gone ...string) {
	w.t.Helper()
	w.stop()
	check(w.t, w.store.MarkAlive(w.ctx, time.Now().Add(-crash)))
	var back []string
	for name, m := range w.machines {
		if m.presence != 0 {
			w.disconnect(name)
			if !slices.Contains(gone, name) {
				back = append(back, name)
			}
		}
	}
	time.Sleep(d)
	w.start()
	w.pass(7 * time.Second)
	for _, name := range back {
		w.connect(name)
	}
}

func (w *world) invited(name string, until ...time.Time) *fakeMachine {
	w.t.Helper()
	in := store.Invitation{Name: name, LoginUser: "root", CodeHash: "code of " + name + time.Now().String(), CodeExpiresAt: time.Now().Add(time.Hour)}
	if len(until) > 0 {
		in.ExpiresAt = &until[0]
	}
	m, _, err := w.store.Invite(w.ctx, in, 0, time.Now())
	check(w.t, err)
	w.machines[name] = &fakeMachine{id: m.ID}
	w.keys++
	must(w.store.Enroll(w.ctx, store.Enrollment{CodeHash: in.CodeHash, Key: testKey(w.keys), HostKeys: []ssh.PublicKey{testKey(10000 + w.keys)}, IP: "203.0.113.9", Hostname: "edge-node-02"}, time.Now()))
	return w.machines[name]
}

// confirmed is a machine that has been let in and has not connected yet.
func (w *world) confirmed(name string, until ...time.Time) *fakeMachine {
	w.t.Helper()
	m := w.invited(name, until...)
	must(w.store.Confirm(w.ctx, m.id, 0, time.Now()))
	return m
}

// machine is one that can be logged in to, without anybody having been told that
// it was added.
func (w *world) machine(name string, until ...time.Time) *fakeMachine {
	w.t.Helper()
	m := w.confirmed(name, until...)
	w.connect(name)
	return m
}

func (w *world) fleet(n int) (names []string) {
	w.t.Helper()
	for i := range n {
		names = append(names, fmt.Sprintf("m%02d", i+1))
		w.machine(names[i])
	}
	return names
}

func (w *world) connect(name string) {
	w.t.Helper()
	m := w.machines[name]
	if m.presence == 0 {
		m.presence = must(w.store.StartPresence(w.ctx, m.id, "203.0.113.9", time.Now()))
	}
	w.hub.set(m.id, hub.Status{State: hub.StateOnline, Since: time.Now(), Check: &hub.Check{OK: true, HostKeyOK: true, At: time.Now()}})
}

func (w *world) connecting(name string) {
	w.t.Helper()
	w.connect(name)
	w.hub.set(w.machines[name].id, hub.Status{State: hub.StateConnecting, Since: time.Now()})
}

// silent is connected with an sshd that does not answer.
func (w *world) silent(name string) {
	w.t.Helper()
	w.connect(name)
	w.hub.set(w.machines[name].id, hub.Status{State: hub.StateUnresponsive, Since: time.Now(), Check: &hub.Check{At: time.Now()}})
}

func (w *world) disconnect(name string) {
	w.t.Helper()
	m := w.machines[name]
	check(w.t, w.store.EndPresence(w.ctx, m.presence, store.ReasonTimeout, time.Now()))
	m.presence = 0
	w.hub.set(m.id, hub.Status{State: hub.StateOffline})
}

func (w *world) event(kind, name string, person int64, detail map[string]any) {
	w.t.Helper()
	check(w.t, w.store.AddEvent(w.ctx, store.NewEvent{At: time.Now(), Kind: kind, MachineID: w.machines[name].id, PersonID: person, Detail: detail}))
}

func (w *world) update(name string, u store.MachineUpdate) {
	w.t.Helper()
	must(w.store.UpdateMachine(w.ctx, w.machines[name].id, u, 0, time.Now()))
}

func (w *world) revoke(name string) {
	w.t.Helper()
	must(w.store.Revoke(w.ctx, w.machines[name].id, 0, time.Now()))
	w.hub.set(w.machines[name].id, hub.Status{State: hub.StateOffline})
}

// told is what has arrived, as "kind machine machine…".
func told(messages []Message) []string {
	out := []string{}
	for _, m := range messages {
		out = append(out, strings.Join(append([]string{m.Kind}, m.Machines...), " "))
	}
	return out
}

// want compares what has arrived since the last time.
func (w *world) want(when string, messages ...string) []Message {
	w.t.Helper()
	got := w.phone.take()
	if !slices.Equal(told(got), messages) {
		w.t.Errorf("%s: got %q, want %q", when, told(got), messages)
	}
	return got
}

// saved are all alerts in the database.
func (w *world) saved() (all []store.Alert) {
	w.t.Helper()
	for _, m := range must(w.store.ListMachines(w.ctx, true)) {
		for _, k := range store.AlertKinds {
			all = append(all, must(w.store.AlertsSince(w.ctx, m.ID, k, time.Time{}))...)
		}
	}
	return all
}
