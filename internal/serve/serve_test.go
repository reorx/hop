package serve

import (
	"context"
	"crypto/ed25519"
	"encoding/pem"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/install"
	"github.com/reorx/hop/internal/notify"
	"github.com/reorx/hop/internal/store"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// silentListener is a listener that nobody connects to.
type silentListener struct {
	closed chan struct{}
	close  func()
}

func newSilentListener() *silentListener {
	closed := make(chan struct{})
	return &silentListener{closed, sync.OnceFunc(func() { close(closed) })}
}

func (l *silentListener) Accept() (net.Conn, error) { <-l.closed; return nil, net.ErrClosed }
func (l *silentListener) Close() error              { l.close(); return nil }
func (l *silentListener) Addr() net.Addr            { return &net.TCPAddr{} }

func newConfig(t *testing.T) Config {
	t.Helper()
	c := Config{Database: filepath.Join(t.TempDir(), "hop.db"), HostKey: filepath.Join(t.TempDir(), "host"), PublicURL: "https://hop.example.com/",
		Address: install.Address{Host: "hop.example.com", Port: 17300}}
	check(t, must(store.Create(c.Database)).Close())
	key := must(ssh.MarshalPrivateKey(ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)), ""))
	check(t, os.WriteFile(c.HostKey, pem.EncodeToMemory(key), 0o600))
	return c
}

// After a crash, whatever was open ends at the last mark.
func TestMarksThatItIsAlive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := must(Open(newConfig(t), Listeners{newSilentListener(), newSilentListener()}))
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error)
		go func() { done <- s.Run(ctx) }()

		start := time.Now()
		m, _, err := s.Store.Invite(ctx, store.Invitation{Name: "vendor-a", LoginUser: "root", CodeHash: "c", CodeExpiresAt: start}, 0, start)
		check(t, err)
		must(s.Store.StartPresence(ctx, m.ID, "192.0.2.1", start))
		time.Sleep(3*markEvery + markEvery/2)
		check(t, s.Store.Recover(ctx)) // what the next run would do
		if p := must(s.Store.Presence(ctx, m.ID))[0]; p.OfflineAt == nil || !p.OfflineAt.Equal(start.Add(3*markEvery).UTC().Truncate(time.Millisecond)) {
			t.Errorf("it began at %s and ended at %s", start, p.OfflineAt)
		}
		cancel()
		check(t, <-done)
	})
}

// systemd starts hop again, which is better than to go on without a part.
func TestEndsIfAPartFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, l := newConfig(t), newSilentListener()
		s := must(Open(c, Listeners{SSH: l, HTTP: newSilentListener()}))
		time.AfterFunc(time.Minute, l.close)
		if err := s.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "SSH server") {
			t.Errorf("%v", err)
		}
		again := must(store.Open(c.Database))
		defer again.Close()
		var kinds []string
		for _, e := range must(again.Events(t.Context(), store.EventFilter{})) {
			kinds = append(kinds, e.Kind)
		}
		if !slices.Equal(kinds, []string{store.EventStopped, store.EventStarted}) {
			t.Errorf("%v", kinds)
		}
	})
}

func TestHTTPShowsWhatIsRunning(t *testing.T) {
	c := newConfig(t)
	s := must(Open(c, Listeners{newSilentListener(), newSilentListener()}))
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.http.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	script := get("/install.sh").Body.String()
	key := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(must(readHostKey(c.HostKey)).PublicKey())))
	for _, want := range []string{"\nsite='https://hop.example.com'\n", "\nhop_known_host='[hop.example.com]:17300 " + key + "'\n"} {
		if !strings.Contains(script, want) {
			t.Errorf("the script has no %q", want)
		}
	}
	if w := get("/healthz"); w.Code != 200 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	check(t, s.Store.Close())
	if w := get("/healthz"); w.Code != 503 {
		t.Errorf("without a database: %d %s", w.Code, w.Body)
	}
}

// With notifications, hop needs to know for how long it was not running.
func TestNotificationsPickUpWhereTheyStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newConfig(t)
		c.Notify = notify.Config{NtfyURL: "http://ntfy.example.com/topic", Kinds: store.AlertKinds, OfflineAfter: time.Minute}
		run := func(lasts time.Duration) *notify.Notifier {
			s := must(Open(c, Listeners{newSilentListener(), newSilentListener()}))
			ctx, cancel := context.WithTimeout(t.Context(), lasts)
			defer cancel()
			check(t, s.Run(ctx))
			return s.notifier
		}
		began := time.Now()
		if n := run(time.Hour); !n.StoppedAt.IsZero() || !n.StartedAt.Equal(began) || n.PublicURL != "https://hop.example.com" {
			t.Errorf("%+v", n.Config)
		}
		time.Sleep(20 * time.Minute)
		if n := run(time.Hour); !n.StoppedAt.Equal(began.Add(time.Hour)) || !n.StartedAt.Equal(began.Add(80*time.Minute)) {
			t.Errorf("%+v", n.Config)
		}

		again := must(store.Open(c.Database))
		if _, found, err := again.AlertPlace(t.Context()); !found || err != nil {
			t.Errorf("the place was not saved: %v", err)
		}
		check(t, again.Close())
		c.Notify = notify.Config{Kinds: store.AlertKinds, OfflineAfter: time.Minute}
		if n := run(time.Hour); n != nil {
			t.Errorf("there is nowhere to send to: %+v", n)
		}
		again = must(store.Open(c.Database))
		defer again.Close()
		if _, found, err := again.AlertPlace(t.Context()); found || err != nil {
			t.Errorf("the place is still there: %v", err)
		}
	})
}
