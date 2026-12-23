package main

import (
	"context"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/reorx/hop/internal/store"
)

// The addresses that the screenshots are taken of, and who looks at them.
var shown = map[string][]string{
	"alice": {"/", "/m/vendor-a", "/m/vendor-b", "/m/vendor-c", "/m/ctrl-1", "/m/cloud-1", "/m/cloud-2", "/m/cloud-1?edit=1", "/m/db-1?ask=revoke",
		"/new", "/new?how=direct", "/people", "/people/new", "/people/access?name=王工", "/log"},
	"王工": {"/", "/m/relay-1", "/m/ctrl-1"},
}

// visit logs in and returns what the pages say.
func visit(t *testing.T, pages http.Handler, name string) map[string]string {
	t.Helper()
	ask := func(method, address, body string, cookies ...*http.Cookie) *http.Response {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		u.RawQuery = u.Query().Encode()
		r := httptest.NewRequest(method, u.String(), strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		pages.ServeHTTP(w, r)
		return w.Result()
	}
	_, code, ok := strings.Cut(ask("GET", "/demo/login?me="+name, "").Header.Get("Location"), "/login#")
	if !ok {
		t.Fatalf("/demo/login does not lead %s to a login", name)
	}
	cookies := ask("POST", "/login", "code="+code).Cookies()
	out := map[string]string{}
	for _, address := range shown[name] {
		answer := ask("GET", address, "", cookies...)
		body := new(strings.Builder)
		if err := answer.Write(body); err != nil {
			t.Fatal(err)
		}
		if answer.StatusCode != http.StatusOK {
			t.Fatalf("%s gets %d for %s", name, answer.StatusCode, address)
		}
		_, out[name+" "+address], _ = strings.Cut(body.String(), "\r\n\r\n")
	}
	return out
}

// all are the pages for everybody, of a demo that starts now. unusual turns on all
// that the demo only shows when it is asked for.
func all(t *testing.T, unusual bool) map[string]string {
	t.Helper()
	before := time.Local
	time.Local = afternoon(time.Now())
	defer func() { time.Local = before }()
	st := must(store.Create(filepath.Join(t.TempDir(), "hop.db")))
	t.Cleanup(func() { check(st.Close()) })
	pages := newDemo(context.Background(), st, time.Now(), unusual, unusual)
	out := visit(t, pages, "alice")
	for address, body := range visit(t, pages, "王工") {
		out[address] = body
	}
	return out
}

func TestWithoutRoot(t *testing.T) {
	const byHand, start = "设不了开机自启", "~/.config/hop/dial"
	for _, asked := range []bool{false, true} {
		pages := all(t, asked)
		for address, want := range map[string]string{"alice /m/vendor-b": "这台机器是用 deploy 接入的", "alice /m/ctrl-1": start, "王工 /m/ctrl-1": "或者重启过"} {
			if strings.Contains(pages[address], want) != asked {
				t.Errorf("%s says %q: %v", address, want, !asked)
			}
		}
		if strings.Contains(pages["王工 /m/ctrl-1"], start) || strings.Contains(pages["王工 /m/ctrl-1"], byHand) {
			t.Error("a member sees how to start a machine")
		}
	}
}

var (
	ipAddress = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	hostName  = regexp.MustCompile(`\b(?:[a-z0-9-]+\.)+(?:com|net|org|io|cn|dev|local|localhost)\b|\blocalhost\b`)
)

func TestEverythingIsMadeUp(t *testing.T) {
	var reserved []netip.Prefix // RFC 5737
	for _, p := range []string{"192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24"} {
		reserved = append(reserved, netip.MustParsePrefix(p))
	}
	isReserved := func(ip string) bool {
		a, err := netip.ParseAddr(ip)
		for _, p := range reserved {
			if err == nil && p.Contains(a) {
				return true
			}
		}
		return false
	}
	this, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	ips, hosts := 0, 0
	for address, body := range all(t, true) {
		for _, ip := range ipAddress.FindAllString(body, -1) {
			ips++
			if !isReserved(ip) {
				t.Errorf("%s shows %s, which is not reserved for documentation", address, ip)
			}
		}
		for _, host := range hostName.FindAllString(body, -1) {
			hosts++
			if host != "example.com" && !strings.HasSuffix(host, ".example.com") {
				t.Errorf("%s shows %s, which is not in example.com", address, host)
			}
		}
		if strings.Contains(body, this) {
			t.Errorf("%s shows the name of this computer", address)
		}
	}
	if ips == 0 || hosts == 0 {
		t.Errorf("the pages have %d IP addresses and %d host names, so this has looked at nothing", ips, hosts)
	}
}

// What the pages say may only change with the day, or a screenshot that is taken
// again shows more than what has changed in hop.
var changing = regexp.MustCompile(`(?:\d{4}-)?\b\d\d-\d\d\b|周[一二三四五六日]|(?:\d+ 月 )?\d+ 日|\b\d{1,2}/\d{1,2}\b|data-(?:clock|offset|state)="[^"]*"|datetime="[^"]*"|before=\d+|页面上的时间是 [^，]*，|还有 \d+ 天`)

func TestOnlyTheDatesChange(t *testing.T) {
	const minutesOfTwoYears = 2 * 365 * 24 * 60
	r := rand.New(rand.NewPCG(7, 8))
	synctest.Test(t, func(t *testing.T) { // time begins in the year 2000 here
		first := all(t, false)
		for range 12 {
			time.Sleep(time.Duration(r.IntN(minutesOfTwoYears/12))*time.Minute + time.Duration(r.IntN(60))*time.Second)
			for address, body := range all(t, false) {
				is, was := changing.ReplaceAllString(body, "…"), changing.ReplaceAllString(first[address], "…")
				if is != was {
					t.Fatalf("%s is different at %s\n%s", address, time.Now().UTC(), firstDifference(is, was))
				}
			}
		}
	})
}

func firstDifference(a, b string) string {
	i := 0
	for i < min(len(a), len(b)) && a[i] == b[i] {
		i++
	}
	near := func(s string) string { return strings.ToValidUTF8(s[max(0, min(i, len(s))-120):min(len(s), i+120)], "") }
	return "now:   " + near(a) + "\nfirst: " + near(b)
}
