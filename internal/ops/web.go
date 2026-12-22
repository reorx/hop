package ops

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/reorx/hop/internal/store"
)

const (
	webLinkLife    = 5 * time.Minute
	maxWebLinks    = 5 // of one person at a time
	webUseEvery    = 5 * time.Minute
	maxUserAgent   = 200
	webSecretBytes = 32
)

// ErrNotLoggedIn is a browser without a session, or with one that has ended.
var ErrNotLoggedIn = errors.New("没有登录")

// webLinks are the links that have not been opened. They are only kept in memory.
type webLinks struct {
	mu   sync.Mutex
	open []webLink // oldest first
}

type webLink struct {
	codeHash  string
	personID  int64
	expiresAt time.Time
}

func (l *webLinks) add(link webLink, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	sameToo := 0
	kept := l.open[:0]
	for _, o := range l.open {
		if o.expiresAt.After(now) {
			kept = append(kept, o)
			if o.personID == link.personID {
				sameToo++
			}
		}
	}
	l.open = kept
	if sameToo >= maxWebLinks {
		l.dropFirst(func(o webLink) bool { return o.personID == link.personID })
	}
	l.open = append(l.open, link)
}

// take finds a link and uses it up.
func (l *webLinks) take(codeHash string, now time.Time) (personID int64, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	link, ok := l.dropFirst(func(o webLink) bool { return o.codeHash == codeHash })
	return link.personID, ok && link.expiresAt.After(now)
}

func (l *webLinks) dropFirst(match func(webLink) bool) (webLink, bool) {
	for i, o := range l.open {
		if match(o) {
			l.open = append(l.open[:i], l.open[i+1:]...)
			return o, true
		}
	}
	return webLink{}, false
}

func (l *webLinks) dropPerson(personID int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for found := true; found; {
		_, found = l.dropFirst(func(o webLink) bool { return o.personID == personID })
	}
}

// WebSession is a browser in which somebody is logged in.
type WebSession struct {
	ID       int64
	PersonID int64
	Person   string
	Member   bool // and not an administrator, when this was looked up
	Renewed  bool // the week until it ends has just begun again
}

func newWebSecret() (secret, hash string) {
	b := make([]byte, webSecretBytes)
	rand.Read(b)
	secret = base64.RawURLEncoding.EncodeToString(b)
	return secret, hashWebSecret(secret)
}

func hashWebSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// NewWebLink makes a link that logs a browser in as the person, once. The code
// is behind the #, where neither the log of a proxy nor a preview in a chat
// program gets to see it.
func (o *Ops) NewWebLink(personID int64) (url string, expiresAt time.Time, err error) {
	code, hash := newWebSecret()
	now := time.Now()
	expiresAt = now.Add(webLinkLife)
	o.webLinks.add(webLink{hash, personID, expiresAt}, now)
	return o.publicURL + "/login#" + code, expiresAt, nil
}

// OpenWebSession logs a browser in with the code of a link. token is what the
// browser has to show from now on. A code that does not work, for whatever
// reason, is ErrInvalidCode.
func (o *Ops) OpenWebSession(ctx context.Context, code, ip, userAgent string) (token string, s WebSession, err error) {
	now := time.Now()
	personID, ok := o.webLinks.take(hashWebSecret(code), now)
	if !ok {
		return "", s, ErrInvalidCode
	}
	token, hash := newWebSecret()
	_, err = o.store.StartWebSession(ctx, store.NewWebSession{
		TokenHash: hash, PersonID: personID, RemoteIP: ip, UserAgent: Shorten(OneLine(userAgent), maxUserAgent),
	}, now)
	if errors.Is(err, store.ErrNotFound) {
		return "", s, ErrInvalidCode
	}
	if err != nil {
		return "", s, err
	}
	s, err = o.WebSession(ctx, token, false)
	return token, s, err
}

// WebSession finds who is logged in with a token, or returns ErrNotLoggedIn. The
// session ends a week after it was last used. use is false for what a page does
// by itself: a page that is only left open does not stay logged in for ever.
func (o *Ops) WebSession(ctx context.Context, token string, use bool) (WebSession, error) {
	now := time.Now()
	row, err := o.store.WebSession(ctx, hashWebSecret(token), now.Add(-store.WebSessionLife))
	if errors.Is(err, store.ErrNotFound) {
		return WebSession{}, ErrNotLoggedIn
	}
	if err != nil {
		return WebSession{}, err
	}
	admin, err := o.IsAdmin(ctx, row.PersonID)
	if errors.Is(err, ErrNotAllowed) { // removed just now
		return WebSession{}, ErrNotLoggedIn
	}
	if err != nil {
		return WebSession{}, err
	}
	s := WebSession{ID: row.ID, PersonID: row.PersonID, Person: row.Person, Member: !admin}
	if use && now.Sub(row.LastUsedAt) >= webUseEvery {
		s.Renewed = true
		err = o.store.TouchWebSession(ctx, row.ID, now)
	}
	return s, err
}

// CloseWebSession logs out one browser, or all of the person.
func (o *Ops) CloseWebSession(ctx context.Context, s WebSession, all bool) error {
	if all {
		return o.store.EndWebSessions(ctx, s.PersonID)
	}
	return o.store.EndWebSession(ctx, s.ID)
}
