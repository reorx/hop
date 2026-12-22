package httpd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/version"
)

func request(h http.Handler, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

func healthy(context.Context) error { return nil }

func handlerFor(c Config) http.Handler {
	c.PublicURL, c.HostKey = "https://hop.example.com", testKey(250)
	return must(Handler(c))
}

func TestScript(t *testing.T) {
	h := handlerFor(Config{Script: []byte("#!/bin/bash\necho 你好\n"), Ping: healthy})
	w := request(h, "GET", "/install.sh")
	if w.Code != 200 || w.Body.String() != "#!/bin/bash\necho 你好\n" ||
		w.Header().Get("Content-Type") != "text/plain; charset=utf-8" || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("%d %v %s", w.Code, w.Header(), w.Body)
	}
	for _, c := range []struct {
		method, path string
		want         int
	}{
		{"HEAD", "/install.sh", 200}, {"POST", "/install.sh", 401}, {"GET", "/", 401}, {"GET", "/install.sh/", 401}, {"POST", "/healthz", 401},
	} {
		if w := request(h, c.method, c.path); w.Code != c.want {
			t.Errorf("%s %s: %d, want %d", c.method, c.path, w.Code, c.want)
		}
	}
}

func TestHealth(t *testing.T) {
	for _, c := range []struct {
		name   string
		ping   func(context.Context) error
		code   int
		status string
	}{
		{"works", healthy, 200, "ok"},
		{"broken", func(context.Context) error { return errors.New("disk I/O error: /secret/path") }, 503, "database unavailable"},
	} {
		w := request(handlerFor(Config{Ping: c.ping}), "GET", "/healthz")
		var got map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != c.code || got["status"] != c.status || got["version"] != version.Version {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), "secret") {
			t.Errorf("%s: it tells everybody what is wrong: %s", c.name, w.Body)
		}
	}
}

func TestStuckDatabaseIsUnavailable(t *testing.T) {
	if testing.Short() {
		t.Skip("takes 5 seconds")
	}
	t.Parallel()
	w := request(handlerFor(Config{Ping: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}), "GET", "/healthz")
	if w.Code != 503 {
		t.Errorf("%d", w.Code)
	}
}

func TestServe(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, ln, handlerFor(Config{Script: []byte("hello"), Ping: healthy})) }()
	r, err := http.Get("http://" + ln.Addr().String() + "/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if string(body) != "hello" {
		t.Errorf("%s", body)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("%v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it does not stop")
	}
}

func TestServeReportsAFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	if err := Serve(t.Context(), ln, http.NotFoundHandler()); err == nil {
		t.Error("no error")
	}
}
