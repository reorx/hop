package httpd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// site is the web pages with everything around them.
type site struct {
	Config
	origin string // of the pages: scheme and host
	secure bool   // whether they are served over HTTPS
	others *http.CrossOriginProtection
}

func newSite(c Config) (*site, error) {
	u, err := url.Parse(c.PublicURL)
	if err != nil {
		return nil, fmt.Errorf("public URL: %w", err)
	}
	s := &site{Config: c, origin: u.Scheme + "://" + u.Host, secure: u.Scheme == "https", others: http.NewCrossOriginProtection()}
	if err := s.others.AddTrustedOrigin(s.origin); err != nil {
		return nil, fmt.Errorf("public URL: %w", err)
	}
	return s, nil
}

// page answers a request of somebody who is logged in. Every page and every
// action gets the person from here. Unless it is marked for members, only
// administrators can use it.
type page struct {
	answer func(w http.ResponseWriter, r *http.Request, who ops.WebSession)
	member bool
	// preview answers a form that is sent with preview=1: with what sending it would
	// do, without doing anything. A page without it does not take such a form.
	preview func(w http.ResponseWriter, r *http.Request, who ops.WebSession)
}

// pages are the addresses behind the gate. What does not need a login is in
// handler.
func (s *site) pages() map[string]page {
	return map[string]page{
		"GET /{$}":                {answer: s.home, member: true},
		"GET /m/{name}":           {answer: s.machine, member: true},
		"GET /new":                {answer: s.newMachine},
		"GET /people":             {answer: s.people},
		"GET /people/new":         {answer: s.newPerson},
		"GET /people/access":      {answer: s.access},
		"GET /log":                {answer: s.log},
		"POST /new":               {answer: s.invite, preview: s.previewNew(false)},
		"POST /add":               {answer: s.addDirect, preview: s.previewNew(true)},
		"POST /m/{name}/{action}": {answer: s.act, preview: s.previewAct, member: true}, // each action says who can use it
		"POST /people/add":        {answer: s.addPerson, preview: s.previewPerson},
		"POST /people/access":     {answer: s.saveAccess, preview: s.previewAccess},
		"POST /people/remove":     {answer: s.removePerson},
		"POST /notify/test":       {answer: s.testAlert},
		"POST /logout":            {answer: s.logOut, member: true},
		"/":                       {answer: s.notFound, member: true},
	}
}

const (
	maxForm    = 64 << 10
	pollHeader = "X-Hop-Poll" // on requests that an open page makes by itself
	csp        = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
)

// handler asks for a login by default: only the addresses in the first mux are
// open. An address that nobody has thought of here is behind the gate.
func (s *site) handler() http.Handler {
	open := http.NewServeMux()
	open.HandleFunc("GET /install.sh", s.script)
	open.HandleFunc("GET /healthz", s.health)
	open.Handle("GET /static/{version}/{file}", guarded(http.HandlerFunc(static)))
	open.Handle("GET /login", guarded(http.HandlerFunc(s.loginPage)))
	open.Handle("POST /login", guarded(s.sameOrigin(http.HandlerFunc(s.logIn))))

	behind := guarded(s.sameOrigin(s.requireLogin(s.inside(s.pages()))))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := open.Handler(r); pattern != "" {
			open.ServeHTTP(w, r)
			return
		}
		behind.ServeHTTP(w, r)
	})
}

// inside serves pages to those who are logged in.
func (s *site) inside(pages map[string]page) http.Handler {
	mux := http.NewServeMux()
	for pattern, p := range pages {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			who := r.Context().Value(whoKey{}).(ops.WebSession)
			if who.Member && !p.member {
				s.forbidden(w, r, who)
				return
			}
			if r.Method == http.MethodPost { // is finished and recorded even if the browser goes away
				r = r.WithContext(context.WithoutCancel(r.Context()))
			}
			switch {
			case !r.PostForm.Has("preview"):
				p.answer(w, r, who)
			case p.preview == nil:
				noPreview(w)
			default:
				p.preview(w, r, who)
			}
		})
	}
	return mux
}

func noPreview(w http.ResponseWriter) {
	http.Error(w, "这里没有可以预览的，hop 没有执行。", http.StatusBadRequest)
}

// guarded sets what every answer of the pages has in common.
func guarded(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for key, value := range map[string]string{
			"Cache-Control": "no-store", "Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff", "Content-Security-Policy": csp,
		} {
			w.Header().Set(key, value)
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxForm)
		next.ServeHTTP(w, r)
	})
}

// sameOrigin refuses what another site makes a browser send. GET changes nothing,
// so only the rest is looked at.
func (s *site) sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := s.others.Check(r); err != nil {
			slog.Info("a request from another site was refused", "path", r.URL.Path, "origin", r.Header.Get("Origin"), "ip", clientIP(r))
			http.Error(w, "这个请求来自别的网站，hop 没有执行。", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type whoKey struct{}

func (s *site) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		polling := r.Header.Get(pollHeader) != ""
		cookie, _ := r.Cookie(s.cookieName())
		var who ops.WebSession
		err := ops.ErrNotLoggedIn
		if cookie != nil {
			who, err = s.Ops.WebSession(r.Context(), cookie.Value, !polling)
		}
		if errors.Is(err, ops.ErrNotLoggedIn) {
			hint := ""
			// Pages poll, and have forms, only for those who were logged in.
			if cookie != nil || polling || r.Method == http.MethodPost {
				hint = loginEnded
			}
			s.forget(w)
			s.showLogin(w, r, "", hint)
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if who.Renewed {
			s.remember(w, cookie.Value)
		}
		if err := parseForm(r); err != nil {
			http.Error(w, "提交的内容太长或者格式不对，hop 没有执行。", http.StatusRequestEntityTooLarge)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), whoKey{}, who)))
	})
}

func parseForm(r *http.Request) error {
	if r.Method != http.MethodPost {
		return nil
	}
	return r.ParseForm()
}

func (s *site) cookieName() string {
	if s.secure {
		return "__Host-hop" // browsers only take it from this very host, over HTTPS
	}
	return "hop"
}

func (s *site) setCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: s.cookieName(), Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode,
	})
}

func (s *site) remember(w http.ResponseWriter, token string) {
	s.setCookie(w, token, int(store.WebSessionLife.Seconds()))
}

func (s *site) forget(w http.ResponseWriter) { s.setCookie(w, "", -1) }

// Hints on the login page.
const (
	linkUsed   = "used"
	loginEnded = "ended"
)

// loginView is what the login page needs.
type loginView struct {
	Hint        string
	In          bool // logged in already
	SSHConfig   string
	Fingerprint string
}

// loginPage does not send people away who are logged in: there may be a code
// behind the #, which hop does not get to see. The script decides.
func (s *site) loginPage(w http.ResponseWriter, r *http.Request) {
	in := false
	if cookie, err := r.Cookie(s.cookieName()); err == nil {
		_, err = s.Ops.WebSession(r.Context(), cookie.Value, false)
		in = err == nil
	}
	s.showLoginAs(w, r, http.StatusOK, "/login", loginView{In: in})
}

func (s *site) showLogin(w http.ResponseWriter, r *http.Request, address, hint string) {
	s.showLoginAs(w, r, http.StatusUnauthorized, address, loginView{Hint: hint})
}

func (s *site) showLoginAs(w http.ResponseWriter, r *http.Request, code int, address string, v loginView) {
	v.SSHConfig, v.Fingerprint = s.sshConfig(), ssh.FingerprintSHA256(s.HostKey)
	s.show(w, r, code, "login", frame{Title: "登录", Address: address}, v)
}

// sshConfig is the same as in kb/docs/your-computer.md.
func (s *site) sshConfig() string {
	return fmt.Sprintf(`Host hop
  HostName %s
  Port %d
  IdentityFile ~/.ssh/id_ed25519
  IdentitiesOnly yes

Host *.hop
  ProxyJump hop
  User root
  UserKnownHostsFile ~/.ssh/known_hosts ~/.ssh/known_hosts.hop`, s.Address.Host, s.Address.Port)
}

func (s *site) logIn(w http.ResponseWriter, r *http.Request) {
	if err := parseForm(r); err != nil {
		http.Error(w, "提交的内容太长或者格式不对。", http.StatusRequestEntityTooLarge)
		return
	}
	token, _, err := s.Ops.OpenWebSession(r.Context(), r.PostFormValue("code"), clientIP(r), r.UserAgent())
	if errors.Is(err, ops.ErrInvalidCode) {
		s.showLogin(w, r, "/login", linkUsed)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.endSessionOf(r)
	s.remember(w, token)
	http.Redirect(w, r, wayBack(r.PostFormValue("next")), http.StatusSeeOther)
}

// endSessionOf ends the session whose cookie is about to be replaced.
func (s *site) endSessionOf(r *http.Request) {
	cookie, err := r.Cookie(s.cookieName())
	if err != nil {
		return
	}
	before, err := s.Ops.WebSession(r.Context(), cookie.Value, false)
	if err == nil {
		err = s.Ops.CloseWebSession(r.Context(), before, false)
	}
	if err != nil && !errors.Is(err, ops.ErrNotLoggedIn) {
		slog.Error("cannot end the earlier web session", "error", err)
	}
}

// wayBack is where to go after logging in: an address on this site that the page
// remembered, or else the machines.
func wayBack(next string) string {
	u, err := url.Parse(next)
	if err != nil || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n\t\x00") ||
		u.Host != "" || u.Scheme != "" || u.Path == "/login" {
		return "/"
	}
	return next
}

func (s *site) logOut(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	if err := s.Ops.CloseWebSession(r.Context(), who, r.PostFormValue("all") != ""); err != nil {
		s.fail(w, r, err)
		return
	}
	s.forget(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// clientIP is who sent the request. The reverse proxy adds the address to the
// end of X-Forwarded-For; from anywhere else, that header could be made up.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return ""
	}
	if peer, err := netip.ParseAddr(host); err != nil || !peer.IsLoopback() {
		return host
	}
	forwarded := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	if last, err := netip.ParseAddr(strings.TrimSpace(forwarded[len(forwarded)-1])); err == nil {
		return last.String()
	}
	return host
}
