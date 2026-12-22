package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/reorx/hop/internal/store"
)

// request is what a receiver on this computer has got.
type request struct {
	method, path, body string
	header             http.Header
}

type receiver struct {
	*httptest.Server
	mu     sync.Mutex
	got    []request
	answer http.HandlerFunc // 200 if nil
}

func newReceiver(t *testing.T, answer http.HandlerFunc) *receiver {
	r := &receiver{answer: answer}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		body, _ := io.ReadAll(q.Body)
		r.mu.Lock()
		r.got = append(r.got, request{q.Method, q.URL.RequestURI(), string(body), q.Header})
		r.mu.Unlock()
		if r.answer != nil {
			r.answer(w, q)
		}
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *receiver) requests() []request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.got)
}

var example = Message{Kind: store.AlertHostKey, Title: "先不要登录 vendor-a：主机密钥变了，这个标题故意写得很长，超过一个编码单词的 75 个字符", Text: "第一行\n第二行 <&>", Machines: []string{"vendor-a"},
	URL: "https://hop.example.com/m/vendor-a", At: time.Date(2026, 12, 22, 7, 0, 0, 0, time.UTC)}

func TestWhatNtfyGets(t *testing.T) {
	r := newReceiver(t, nil)
	check(t, newNtfy(r.URL+"/topic", "tk_secret").deliver(t.Context(), example, true))
	check(t, newNtfy(r.URL+"/topic", "").deliver(t.Context(), example, false))
	got := r.requests()
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	for i, want := range []struct{ priority, authorization string }{{"high", "Bearer tk_secret"}, {"default", ""}} {
		g := got[i]
		title := must(new(mime.WordDecoder).DecodeHeader(g.header.Get("X-Title")))
		if g.method != "POST" || g.path != "/topic" || g.body != example.Text || title != example.Title || g.header.Get("X-Click") != example.URL ||
			g.header.Get("X-Priority") != want.priority || g.header.Get("Authorization") != want.authorization {
			t.Errorf("%+v\ntitle %q", g, title)
		}
	}
}

func TestWhatAWebhookGets(t *testing.T) {
	r := newReceiver(t, nil)
	check(t, newWebhook(r.URL+"/in?key=secret").deliver(t.Context(), example, true))
	got := r.requests()
	if len(got) != 1 || got[0].method != "POST" || got[0].path != "/in?key=secret" || got[0].header.Get("Content-Type") != "application/json" {
		t.Fatalf("%+v", got)
	}
	var m Message
	check(t, json.Unmarshal([]byte(got[0].body), &m))
	if !reflect.DeepEqual(m, example) {
		t.Errorf("%+v", m)
	}
	const want = `{"kind":"host-key","title":"` // the names are a promise
	var fields map[string]any
	check(t, json.Unmarshal([]byte(got[0].body), &fields))
	if !strings.HasPrefix(got[0].body, want) || len(fields) != 6 || fields["at"] != "2026-12-22T07:00:00Z" || fields["machines"] == nil || fields["text"] == nil || fields["url"] == nil {
		t.Errorf("%s", got[0].body)
	}
}

// Whatever goes wrong, neither the address nor the token may show up anywhere.
func TestWhyItDidNotArrive(t *testing.T) {
	var logged bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	defer slog.SetDefault(before)

	elsewhere := newReceiver(t, nil)
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", elsewhere.URL+"/secret-place")
			w.WriteHeader(code)
			io.WriteString(w, "secret-body")
		}
	}
	closed := newReceiver(t, nil)
	closed.Close()
	hangUp := newReceiver(t, func(w http.ResponseWriter, _ *http.Request) {
		c, _, _ := w.(http.Hijacker).Hijack()
		c.Close()
	})
	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	untrusted.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)
	defer untrusted.Close()
	for _, c := range []struct {
		name, url, want string
	}{
		{"moved", newReceiver(t, status(301)).URL, "ntfy 服务器要求转到另一个地址，要直接写最终的地址（HTTP 301）"},
		{"moved for now", newReceiver(t, status(307)).URL, "ntfy 服务器要求转到另一个地址，要直接写最终的地址（HTTP 307）"},
		{"no token", newReceiver(t, status(401)).URL, "ntfy 服务器拒绝了，检查令牌和它的权限（HTTP 401）"},
		{"wrong token", newReceiver(t, status(403)).URL, "ntfy 服务器拒绝了，检查令牌和它的权限（HTTP 403）"},
		{"wrong place", newReceiver(t, status(404)).URL, "ntfy 服务器上没有这个地址（HTTP 404）"},
		{"too much", newReceiver(t, status(429)).URL, "ntfy 服务器拒绝了，因为发得太多（HTTP 429）"},
		{"nonsense", newReceiver(t, status(400)).URL, "ntfy 服务器没有接受（HTTP 400）"},
		{"broken", newReceiver(t, status(502)).URL, "ntfy 服务器自己出错了（HTTP 502）"},
		{"nobody there", closed.URL, "连不上 ntfy 服务器"},
		{"hangs up", hangUp.URL, "连不上 ntfy 服务器"},
		{"certificate", untrusted.URL, "ntfy 服务器的 HTTPS 证书无效"},
	} {
		n := New(Config{NtfyURL: c.url + "/secret-topic", NtfyToken: "secret-token", PublicURL: "https://hop.example.com", OfflineAfter: time.Minute}, nil, nil)
		err := n.Test(t.Context())
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: %v, want %s", c.name, err, c.want)
			continue
		}
		slog.Warn("as in the log", "err", err)
		n.Test(t.Context())
		reason := n.Failing().Reason
		if all := err.Error() + reason + logged.String(); strings.Contains(all, "secret") || strings.Contains(all, "127.0.0.1") || strings.Contains(all, "http://") {
			t.Errorf("%s: %s", c.name, all)
		}
	}
	if got := elsewhere.requests(); len(got) != 0 {
		t.Errorf("followed a redirect: %+v", got)
	}
	// Not with a real name, because some networks have an answer for all of them.
	noName := fmt.Errorf("Post %q: %w", "http://secret-host", &net.DNSError{Name: "secret-host"})
	if got := unreachable(t.Context(), "ntfy 服务器", noName); got != "找不到 ntfy 服务器，检查地址里的域名" {
		t.Error(got)
	}
}

func TestSomeTargetsWork(t *testing.T) {
	fine := newReceiver(t, nil)
	broken := newReceiver(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) })
	n := New(Config{NtfyURL: fine.URL, WebhookURL: broken.URL, OfflineAfter: time.Minute}, nil, nil)
	if err := n.Test(t.Context()); err == nil || err.Error() != "webhook 的服务器自己出错了（HTTP 500）（ntfy 正常）" {
		t.Errorf("%v", err)
	}
	n = New(Config{NtfyURL: broken.URL, WebhookURL: broken.URL, OfflineAfter: time.Minute}, nil, nil)
	if err := n.Test(t.Context()); err == nil || err.Error() != "ntfy 服务器自己出错了（HTTP 500），webhook 的服务器自己出错了（HTTP 500）" {
		t.Errorf("%v", err)
	}
	if got := fine.requests(); len(got) != 1 || got[0].body == "" {
		t.Errorf("%+v", got)
	}
}

// silentServer takes connections and says nothing, in a bubble of fake time.
func silentServer(n *target) {
	client := newClient()
	client.Transport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		near, far := net.Pipe()
		go io.Copy(io.Discard, far)
		return near, nil
	}}
	n.send = func(ctx context.Context, m Message, _ bool) error {
		return post(ctx, client, n.label, "http://ntfy.example.com/topic", http.Header{}, []byte(m.Text))
	}
}

func TestNoAnswerForTenSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := New(Config{NtfyURL: "http://ntfy.example.com/topic", OfflineAfter: time.Minute}, nil, nil)
		silentServer(n.targets[0])
		began := time.Now()
		err := n.Test(t.Context())
		if took := time.Since(began); took != 10*time.Second || err == nil || err.Error() != "ntfy 服务器 10 秒内没有回应" {
			t.Errorf("after %s: %v", took, err)
		}

		// Somebody who does not wait for the answer says nothing about the server.
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		n.Test(ctx)
		if reason := n.Failing().Reason; reason != "" {
			t.Errorf("%s", reason)
		}
	})
}

// A message that is on its way when hop stops gets a moment to arrive.
func TestStoppingWhileSending(t *testing.T) {
	inWorld(t, func(w *world) {
		w.machine("vendor-a")
		sending, answer := make(chan struct{}, 1), make(chan struct{})
		w.n.targets[0].send = func(ctx context.Context, m Message, urgent bool) error {
			sending <- struct{}{}
			select {
			case <-answer:
				return w.phone.send(ctx, m, urgent)
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		w.event(store.EventKeyReused, "vendor-a", 0, nil)
		<-sending
		time.AfterFunc(time.Second, func() { close(answer) })
		began := time.Now()
		w.stop()
		if took := time.Since(began); took != time.Second {
			t.Errorf("it took %s to stop", took)
		}
		w.want("while stopping", "key-reused vendor-a")
		w.start()
		w.pass(time.Hour)
		w.want("not again")

		w.n.targets[0].send = func(ctx context.Context, _ Message, _ bool) error {
			sending <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}
		w.invited("vendor-b")
		<-sending
		began = time.Now()
		w.stop()
		if took := time.Since(began); took != finishTime {
			t.Errorf("it took %s to give up", took)
		}
		w.start()
		w.pass(time.Second)
		w.want("nobody knows whether it arrived", "pending vendor-b")
	})
}

// If the first message gets no answer, the others would not either.
func TestDoesNotWaitForEachMessage(t *testing.T) {
	inWorld(t, func(w *world) {
		w.machine("vendor-a")
		silentServer(w.n.targets[0])
		w.event(store.EventKeyReused, "vendor-a", 0, nil)
		w.event(store.EventHostKeyChanged, "vendor-a", 0, nil)
		w.invited("vendor-b")
		w.pass(5 * time.Second)
		w.pass(10 * time.Second)
		if next := w.n.targets[0].nextTry(); next.Sub(time.Now()) != time.Minute {
			t.Errorf("it tries again in %s", time.Until(next))
		}
	})
}
