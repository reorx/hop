package httpd

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

const (
	hintUsed  = "这个登录链接已经失效"
	hintEnded = "登录已失效，请重新登录"
)

func wantLoginPage(t *testing.T, what string, w *httptest.ResponseRecorder, hint string) {
	t.Helper()
	body := w.Body.String()
	if w.Code != http.StatusUnauthorized || !strings.Contains(body, "用 SSH 密钥登录") {
		t.Errorf("%s: %d, want the login page\n%.300s", what, w.Code, body)
	}
	for _, h := range []string{hintUsed, hintEnded} {
		if strings.Contains(body, h) != (h == hint) {
			t.Errorf("%s: shows %q: %v, want only %q", what, h, strings.Contains(body, h), hint)
		}
	}
}

// every request there is a route for, with something in place of the wildcards.
func (h *hop) everyRequest() (requests []*http.Request) {
	for pattern := range h.site.pages() {
		method, path, ok := strings.Cut(pattern, " ")
		if !ok {
			method, path = "GET", pattern
		}
		path = strings.NewReplacer("{$}", "", "{name}", "vendor-a").Replace(path)
		if !strings.Contains(path, "{action}") {
			requests = append(requests, httptest.NewRequest(method, path, nil))
			continue
		}
		for action := range h.site.actions() {
			requests = append(requests, httptest.NewRequest(method, strings.ReplaceAll(path, "{action}", action), nil))
		}
	}
	return requests
}

// Whoever is not logged in learns nothing, not even which addresses there are.
func TestNothingWithoutLoggingIn(t *testing.T) {
	inHop(t, func(h *hop) {
		h.person("bob", 101, "bob@work")
		h.active("vendor-a", settingsOf("group-x", "", "note-x"))
		h.pending("vendor-b", ops.InviteOptions{})
		wants := func(when string, b *browser, hint string) {
			t.Helper()
			requests := h.everyRequest()
			if len(requests) < 18 {
				t.Fatalf("only %d routes", len(requests))
			}
			for _, r := range []struct{ method, path string }{
				{"GET", "/nothing/here"}, {"GET", "/m/nobody"}, {"PUT", "/"}, {"DELETE", "/m/vendor-a"}, {"POST", "/m/vendor-a/nonsense"},
				{"GET", "/static"}, {"GET", "/install.sh/x"}, {"GET", "/loginx"}, {"GET", "/m/vendor-a?q=/login"},
			} {
				requests = append(requests, httptest.NewRequest(r.method, r.path, nil))
			}
			before := len(must(h.store.Events(h.ctx, store.EventFilter{})))
			for _, r := range requests {
				w := b.do(r)
				what := when + ": " + r.Method + " " + r.URL.String()
				if hint != "" { // the first answer takes the cookie away
					wantLoginPage(t, what, w, hint)
				} else if w.Code != http.StatusUnauthorized {
					t.Errorf("%s: %d", what, w.Code)
				}
				for _, secret := range []string{"vendor", "alice", "bob", "group-x", "note-x", "edge-node", "203.0.113", "Debian"} {
					if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Header().Get("Location"), secret) {
						t.Errorf("%s tells about %s", what, secret)
					}
				}
				if hint != "" {
					b.cookies["__Host-hop"] = "made-up"
				}
			}
			if after := len(must(h.store.Events(h.ctx, store.EventFilter{}))); after != before {
				t.Errorf("%s: something was recorded", when)
			}
		}
		wants("no cookie", h.browser(), "")
		b := h.browser()
		b.cookies["__Host-hop"] = "made-up"
		wants("a made-up cookie", b, hintEnded)

		// These need no login.
		for path, want := range map[string]int{"/login": 200, "/install.sh": 200, "/healthz": 200, asset("app.js"): 200, asset("console.css"): 200} {
			if w := h.browser().get(path); w.Code != want {
				t.Errorf("GET %s: %d", path, w.Code)
			}
		}
	})
}

func TestLoggingInWithALink(t *testing.T) {
	inHop(t, func(h *hop) {
		code := h.webCode(h.alice)
		b := h.browser()
		r := httptest.NewRequest("POST", "/login", strings.NewReader(url.Values{"code": {code}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Forwarded-For", "192.0.2.66, 198.51.100.7")
		r.RemoteAddr = "127.0.0.1:4000"
		w := b.do(r)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
			t.Fatalf("%d to %s", w.Code, w.Header().Get("Location"))
		}
		c := w.Result().Cookies()[0]
		if c.Name != "__Host-hop" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" || c.MaxAge != 7*24*60*60 {
			t.Errorf("the cookie: %+v", c)
		}
		if w := b.get("/"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "alice") {
			t.Errorf("%d %s", w.Code, w.Body)
		}
		if e := must(h.store.Events(h.ctx, store.EventFilter{Limit: 1}))[0]; e.Kind != store.EventWebLogin || e.Person != "alice" || e.Detail["ip"] != "198.51.100.7" {
			t.Errorf("recorded %+v", e)
		}

		other := h.browser()
		wantLoginPage(t, "the link again", other.logIn(code, ""), hintUsed)
		late := h.webCode(h.alice)
		time.Sleep(5 * time.Minute)
		wantLoginPage(t, "after 5 minutes", other.logIn(late, ""), hintUsed)
		wantLoginPage(t, "no code", other.logIn("", ""), hintUsed)
		if len(other.cookies) != 0 {
			t.Errorf("cookies without a login: %v", other.cookies)
		}
		if w := b.get("/"); w.Code != http.StatusOK {
			t.Errorf("the first browser: %d", w.Code)
		}
	})
}

func TestWhereTheLoginLeads(t *testing.T) {
	inHop(t, func(h *hop) {
		for next, want := range map[string]string{
			"": "/", "/": "/", "/m/vendor-a?edit=1": "/m/vendor-a?edit=1", "/log?machine=a&since=7": "/log?machine=a&since=7",
			"//evil.example": "/", "https://evil.example/": "/", "/\\evil.example": "/", "\\\\evil.example": "/", "javascript:alert(1)": "/",
			"m/vendor-a": "/", "/\t/evil.example": "/", "/login": "/", " /": "/", "/x\r\nSet-Cookie: a=b": "/",
		} {
			if got := h.browser().logIn(h.webCode(h.alice), next).Header().Get("Location"); got != want {
				t.Errorf("%q leads to %q, want %q", next, got, want)
			}
		}
	})
}

func TestLoggingInAgainEndsTheOldSession(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		old := h.browser()
		old.cookies["__Host-hop"] = b.cookies["__Host-hop"]
		b.logIn(h.webCode(h.person("bob", 101, "")), "")
		wantLoginPage(t, "with the old cookie", old.get("/"), hintEnded)
		if w := b.get("/"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "bob") {
			t.Errorf("%d", w.Code)
		}
	})
}

func TestLoggingOut(t *testing.T) {
	inHop(t, func(h *hop) {
		laptop, phone, desktop := h.loggedIn(h.alice), h.loggedIn(h.alice), h.loggedIn(h.alice)
		kept := laptop.cookies["__Host-hop"]
		if w := laptop.post("/logout"); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" || len(laptop.cookies) != 0 {
			t.Errorf("%d to %s, cookies %v", w.Code, w.Header().Get("Location"), laptop.cookies)
		}
		wantLoginPage(t, "after logging out", laptop.get("/"), "")
		laptop.cookies["__Host-hop"] = kept
		wantLoginPage(t, "with the old cookie", laptop.get("/"), hintEnded)
		if w := phone.get("/"); w.Code != http.StatusOK {
			t.Errorf("another browser: %d", w.Code)
		}
		phone.post("/logout", "all", "1")
		wantLoginPage(t, "everywhere", desktop.poll("/"), hintEnded)
	})
}

// The page of somebody who has been removed asks every 3 seconds, so it is gone
// after that time at the latest.
func TestRemovedPersonIsLoggedOutAtOnce(t *testing.T) {
	inHop(t, func(h *hop) {
		bob, alice := h.loggedIn(h.person("bob", 101, "")), h.loggedIn(h.alice)
		h.active("vendor-a", ops.InviteOptions{})
		if w := bob.poll("/"); w.Code != http.StatusOK {
			t.Fatalf("%d", w.Code)
		}
		must(h.ops.RemovePerson(h.ctx, h.alice, "bob"))
		cookie := bob.cookies["__Host-hop"]
		for _, r := range h.everyRequest() {
			bob.cookies["__Host-hop"] = cookie
			wantLoginPage(t, r.Method+" "+r.URL.Path, bob.do(r), hintEnded)
		}
		bob.cookies["__Host-hop"] = cookie
		wantLoginPage(t, "polling", bob.poll("/m/vendor-a"), hintEnded)
		// Another tab, after the first one has lost the cookie.
		wantLoginPage(t, "polling in another tab", bob.poll("/"), hintEnded)
		if w := alice.get("/"); w.Code != http.StatusOK {
			t.Errorf("alice: %d", w.Code)
		}
	})
}

func TestAWeekWithoutUse(t *testing.T) {
	inHop(t, func(h *hop) {
		used, left := h.loggedIn(h.alice), h.loggedIn(h.alice)
		for day := range 8 {
			if w := used.get("/"); w.Code != http.StatusOK || (day > 0) != (len(w.Result().Cookies()) == 1) {
				t.Errorf("day %d: %d, cookies %v", day, w.Code, w.Result().Cookies())
			}
			if w := left.poll("/"); day < 7 && (w.Code != http.StatusOK || len(w.Result().Cookies()) > 0) {
				t.Errorf("day %d, only left open: %d", day, w.Code)
			} else if day == 7 {
				wantLoginPage(t, "left open for a week", w, hintEnded)
			}
			time.Sleep(24 * time.Hour)
		}
	})
}

// Another site can make a browser send requests, with the cookie.
func TestRequestsFromOtherSites(t *testing.T) {
	inHop(t, func(h *hop) {
		id := strconv.FormatInt(h.active("vendor-a", ops.InviteOptions{}).ID, 10)
		for name, header := range map[string]http.Header{
			"another site":      {"Sec-Fetch-Site": {"cross-site"}, "Origin": {"https://evil.example"}},
			"a sibling domain":  {"Sec-Fetch-Site": {"same-site"}, "Origin": {"https://evil.example.com"}},
			"an old browser":    {"Origin": {"https://evil.example"}},
			"a hidden origin":   {"Origin": {"null"}},
			"plain HTTP origin": {"Origin": {"http://hop.example.com"}, "Sec-Fetch-Site": {"cross-site"}},
		} {
			for _, r := range h.everyRequest() {
				if r.Method != "POST" {
					continue
				}
				path := r.URL.Path
				b := h.loggedIn(h.alice)
				b.header = header
				before := len(must(h.store.Events(h.ctx, store.EventFilter{})))
				if w := b.post(path, "name", "vendor-z", "key", keyLine(77, ""), "id", id); w.Code != http.StatusForbidden {
					t.Errorf("%s: %s: %d", name, path, w.Code)
				}
				if after := len(must(h.store.Events(h.ctx, store.EventFilter{}))); after != before {
					t.Errorf("%s: %s has done something", name, path)
				}
				b.header = http.Header{}
				if w := b.get("/"); w.Code != http.StatusOK {
					t.Errorf("%s: %s has logged alice out", name, path)
				}
			}
			b := h.browser()
			b.header = header
			if w := b.logIn(h.webCode(h.alice), ""); w.Code != http.StatusForbidden || len(b.cookies) > 0 {
				t.Errorf("%s: logging in: %d", name, w.Code)
			}
		}
		for name, header := range map[string]http.Header{
			"the page itself":                  {"Sec-Fetch-Site": {"same-origin"}, "Origin": {"https://hop.example.com"}},
			"behind a proxy that changes Host": {"Origin": {"https://hop.example.com"}, "X-Test": {"1"}},
		} {
			b := h.loggedIn(h.alice)
			b.header = header
			if w := b.post("/logout"); w.Code != http.StatusSeeOther {
				t.Errorf("%s: %d", name, w.Code)
			}
		}
	})
}

func TestHeadersOfPages(t *testing.T) {
	const policy = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		for name, w := range map[string]*httptest.ResponseRecorder{
			"login page": h.browser().get("/login"), "not logged in": h.browser().get("/"), "machines": b.get("/"),
			"unknown page": b.get("/nothing"), "redirect": b.post("/logout"),
		} {
			for key, want := range map[string]string{
				"Cache-Control": "no-store", "Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff", "Content-Security-Policy": policy,
			} {
				if got := w.Header().Get(key); got != want {
					t.Errorf("%s: %s is %q", name, key, got)
				}
			}
			if body := w.Body.String(); strings.Contains(body, "style=") || strings.Contains(body, "<style") || strings.Contains(body, " on") && strings.Contains(body, "onclick") {
				t.Errorf("%s: it has something the policy forbids", name)
			}
		}
		w := h.browser().get(asset("console.css"))
		if got := w.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
			t.Errorf("static files: Cache-Control is %q", got)
		}
		if w := h.browser().get("/static/old/console.css"); w.Code != http.StatusNotFound || strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("static files of another version: %d %s", w.Code, w.Header().Get("Cache-Control"))
		}
	})
}

// For development hop runs without HTTPS, where browsers refuse such cookies.
func TestCookieWithoutHTTPS(t *testing.T) {
	inHop(t, func(h *hop) {
		c := siteConfig(h.ops, h.store)
		c.PublicURL = "http://127.0.0.1:7300"
		h.handler = must(Handler(c))
		b := h.browser()
		w := b.logIn(h.webCode(h.alice), "")
		if got := w.Result().Cookies()[0]; got.Name != "hop" || got.Secure || !got.HttpOnly {
			t.Errorf("%+v", got)
		}
		if w := b.get("/"); w.Code != http.StatusOK {
			t.Errorf("%d", w.Code)
		}
	})
}

func TestClientIP(t *testing.T) {
	for _, c := range []struct {
		peer      string
		forwarded []string
		want      string
	}{
		{"127.0.0.1:5000", []string{"192.0.2.1"}, "192.0.2.1"},
		{"[::1]:5000", []string{"192.0.2.1, 198.51.100.2"}, "198.51.100.2"},
		{"127.0.0.1:5000", []string{"192.0.2.1", "2001:db8::1"}, "2001:db8::1"},
		{"127.0.0.1:5000", nil, "127.0.0.1"},
		{"127.0.0.1:5000", []string{"<script>"}, "127.0.0.1"},
		{"203.0.113.9:5000", []string{"192.0.2.1"}, "203.0.113.9"}, // anybody can write that
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.peer
		for _, f := range c.forwarded {
			r.Header.Add("X-Forwarded-For", f)
		}
		if got := clientIP(r); got != c.want {
			t.Errorf("%s %v: %s, want %s", c.peer, c.forwarded, got, c.want)
		}
	}
}

func TestLoginPageHelpsWithTheFirstTime(t *testing.T) {
	inHop(t, func(h *hop) {
		body := h.browser().get("/").Body.String()
		for _, want := range []string{"HostName hop.example.com", "Port 17300", "SHA256:", "ssh hop web --qr", "ssh hop known-hosts &gt; ~/.ssh/known_hosts.hop"} {
			if !strings.Contains(body, want) {
				t.Errorf("the login page lacks %q", want)
			}
		}
	})
}

func TestTooMuchInput(t *testing.T) {
	inHop(t, func(h *hop) {
		b := h.loggedIn(h.alice)
		if w := b.post("/logout", "x", strings.Repeat("x", 64<<10)); w.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("%d", w.Code)
		}
	})
}
