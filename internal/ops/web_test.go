package ops

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/store"
)

// link gives alice a link and returns the code in it.
func (w *world) link(person int64) string {
	w.Helper()
	link, expiresAt, err := w.ops.NewWebLink(person)
	check(w.T, err)
	if !expiresAt.Equal(time.Now().Add(5 * time.Minute)) {
		w.Errorf("the link works until %s", expiresAt)
	}
	u := must(url.Parse(link))
	if u.Host != "hop.example.com" || u.Path != "/login" || u.RawQuery != "" || len(u.Fragment) < 40 {
		w.Errorf("the link is %s", link)
	}
	return u.Fragment
}

func (w *world) open(code string) (string, WebSession, error) {
	return w.ops.OpenWebSession(w.ctx, code, "192.0.2.7", "Browser")
}

func (w *world) logIn(person int64) string {
	w.Helper()
	token, _, err := w.open(w.link(person))
	check(w.T, err)
	return token
}

func (w *world) wantLoggedIn(token string, want bool) {
	w.Helper()
	s, err := w.ops.WebSession(w.ctx, token, false)
	if want && (err != nil || s.Person == "") {
		w.Errorf("not logged in: %+v, %v", s, err)
	}
	if !want {
		wantErr(w.T, err, ErrNotLoggedIn)
	}
}

func TestWebLinkWorksOnceForFiveMinutes(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		code := w.link(w.alice)
		token, s, err := w.open(code)
		check(t, err)
		if s.Person != "alice" || s.PersonID != w.alice || strings.Contains(token, code) {
			t.Errorf("%+v", s)
		}
		w.wantLoggedIn(token, true)
		_, _, err = w.open(code)
		wantErr(t, err, ErrInvalidCode)
		w.wantLoggedIn(token, true)

		late := w.link(w.alice)
		time.Sleep(5*time.Minute - time.Millisecond)
		inTime := w.link(w.alice)
		w.link(w.alice)
		_, _, err = w.open(inTime)
		check(t, err)
		time.Sleep(time.Millisecond)
		_, _, err = w.open(late)
		wantErr(t, err, ErrInvalidCode)
		for _, bad := range []string{"", "x", token} {
			_, _, err = w.open(bad)
			wantErr(t, err, ErrInvalidCode)
		}
		for _, bad := range []string{"", "x", code} {
			w.wantLoggedIn(bad, false)
		}
		if got := w.kinds(); got != "person_added web_login web_login" {
			t.Errorf("events: %s", got)
		}
	})
}

func TestOnlyTheLatestWebLinksWork(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		bob := must(w.ops.AddPerson(w.ctx, w.alice, "bob", []byte(keyLine(101, "")), asAdmin)).Person.ID
		bobs := w.link(bob)
		var codes []string
		for range 7 {
			codes = append(codes, w.link(w.alice))
			time.Sleep(time.Second)
		}
		for i, code := range codes {
			if _, _, err := w.open(code); (err == nil) != (i >= 2) {
				t.Errorf("link %d: %v", i, err)
			}
		}
		if _, s, err := w.open(bobs); err != nil || s.Person != "bob" {
			t.Errorf("the link of somebody else: %+v, %v", s, err)
		}
	})
}

// What the browser does by itself does not count as using it.
func TestWebSessionEndsAfterAWeekWithoutUse(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		const day = 24 * time.Hour
		token := w.logIn(w.alice)
		use := func(renewed bool) {
			t.Helper()
			if s, err := w.ops.WebSession(w.ctx, token, true); err != nil || s.Renewed != renewed {
				t.Errorf("%+v, %v, want renewed %v", s, err, renewed)
			}
		}
		time.Sleep(5*time.Minute - time.Millisecond)
		use(false) // not worth writing down
		time.Sleep(time.Millisecond)
		use(true)
		use(false)
		time.Sleep(7*day - time.Millisecond)
		use(true)
		for range 7*24*60 - 1 {
			time.Sleep(time.Minute)
			w.wantLoggedIn(token, true) // the page is open
		}
		time.Sleep(time.Minute)
		w.wantLoggedIn(token, false)
		_, err := w.ops.WebSession(w.ctx, token, true)
		wantErr(t, err, ErrNotLoggedIn)
	})
}

func TestLoggingOut(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		bob := must(w.ops.AddPerson(w.ctx, w.alice, "bob", []byte(keyLine(101, "")), asAdmin)).Person.ID
		laptop, phone, desktop, bobs := w.logIn(w.alice), w.logIn(w.alice), w.logIn(w.alice), w.logIn(bob)
		end := func(token string, all bool) {
			t.Helper()
			check(t, w.ops.CloseWebSession(w.ctx, must(w.ops.WebSession(w.ctx, token, false)), all))
		}
		end(laptop, false)
		w.wantLoggedIn(laptop, false)
		w.wantLoggedIn(phone, true)
		end(phone, true)
		w.wantLoggedIn(phone, false)
		w.wantLoggedIn(desktop, false)
		w.wantLoggedIn(bobs, true)
	})
}

func TestRemovingAPersonEndsTheirWebAccess(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		add := func() int64 {
			return must(w.ops.AddPerson(w.ctx, w.alice, "bob", []byte(keyLine(101, "")), asAdmin)).Person.ID
		}
		bob := add()
		token, unused, alices := w.logIn(bob), w.link(bob), w.logIn(w.alice)
		must(w.ops.RemovePerson(w.ctx, w.alice, "bob"))
		w.wantLoggedIn(token, false)
		_, _, err := w.open(unused)
		wantErr(t, err, ErrInvalidCode)
		w.wantLoggedIn(alices, true)

		// The same row comes back, but not what was given out before.
		if again := add(); again != bob {
			t.Fatalf("bob has ID %d, had %d", again, bob)
		}
		w.wantLoggedIn(token, false)
		_, _, err = w.open(unused)
		wantErr(t, err, ErrInvalidCode)
	})
}

func TestWebSecretsAreNotStored(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		code := w.link(w.alice)
		token, s, err := w.open(code)
		check(t, err)
		_, err = w.store.WebSession(w.ctx, token, time.Time{})
		wantErr(t, err, store.ErrNotFound) // it is only known by its hash
		for _, e := range must(w.store.Events(w.ctx, store.EventFilter{})) {
			for _, v := range e.Detail {
				if v == code || v == token {
					t.Errorf("%+v contains a secret", e)
				}
			}
		}
		if len(token) < 43 || s.ID == 0 {
			t.Errorf("token %q, %+v", token, s)
		}
	})
}
