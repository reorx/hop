package e2e

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// webPage is a browser with the cookie of somebody who has opened the link that
// ssh hop web gave them. What the pages do is tested in internal/httpd.
type webPage struct {
	h      *hopServer
	cookie *http.Cookie
}

func (p *person) openWeb() *webPage {
	p.h.Helper()
	r := p.run("hop", "web").want(p.h.T, 0, "只能用一次")
	link, err := url.Parse(strings.TrimSpace(r.stdout))
	check(p.h.T, err)
	w := &webPage{h: p.h}
	answer := w.post("/login", "code", link.Fragment)
	if answer.StatusCode != http.StatusSeeOther || len(answer.Cookies()) != 1 {
		p.h.Fatalf("logging in: %s", answer.Status)
	}
	w.cookie = answer.Cookies()[0]
	if again := (&webPage{h: p.h}).post("/login", "code", link.Fragment); again.StatusCode != http.StatusUnauthorized {
		p.h.Errorf("the link worked again: %s", again.Status)
	}
	return w
}

func (w *webPage) do(method, path string, body io.Reader) *http.Response {
	w.h.Helper()
	r := must(http.NewRequest(method, "http://"+w.h.HTTPAddr().String()+path, body))
	if body != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if w.cookie != nil {
		r.AddCookie(w.cookie)
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	answer, err := client.Do(r)
	check(w.h.T, err)
	w.h.Cleanup(func() { answer.Body.Close() })
	return answer
}

func (w *webPage) get(path string) (int, string) {
	w.h.Helper()
	answer := w.do("GET", path, nil)
	return answer.StatusCode, string(must(io.ReadAll(answer.Body)))
}

func (w *webPage) post(path string, fields ...string) *http.Response {
	w.h.Helper()
	form := url.Values{}
	for i := 0; i < len(fields); i += 2 {
		form.Set(fields[i], fields[i+1])
	}
	return w.do("POST", path, strings.NewReader(form.Encode()))
}

func TestWebAccessEndsWithThePerson(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, bob := h.person("alice"), h.person("bob")
	alices, bobs := alice.openWeb(), bob.openWeb()
	for name, w := range map[string]*webPage{"alice": alices, "bob": bobs} {
		if code, body := w.get("/"); code != http.StatusOK || !strings.Contains(body, name) {
			t.Errorf("%s: %d", name, code)
		}
	}
	alice.run("hop", "log").want(t, 0, "bob 登录了网页")
	alice.run("hop", "person", "rm", "bob").want(t, 0, "已移除 bob")
	began := time.Now()
	if code, _ := bobs.get("/"); code != http.StatusUnauthorized || time.Since(began) > atOnce {
		t.Errorf("after bob was removed: %d", code)
	}
	if code, _ := alices.get("/"); code != http.StatusOK {
		t.Errorf("alice: %d", code)
	}
}
