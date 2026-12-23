package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// live is a hub without connections. It does what the buttons of the pages ask for,
// and takes about as long as the real one.
type live struct {
	store  *store.Store
	mu     sync.Mutex
	status map[int64]hub.Status
}

func newLive(s *store.Store) *live { return &live{store: s, status: map[int64]hub.Status{}} }

func (l *live) set(id int64, s hub.Status) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.status[id] = s
}

func (l *live) Status(id int64) hub.Status {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s, ok := l.status[id]; ok {
		return s
	}
	return hub.Status{State: hub.StateOffline}
}

func (l *live) Check(_ context.Context, id int64) (hub.Status, error) {
	time.Sleep(time.Second)
	s := l.Status(id)
	if s.Check != nil {
		c := *s.Check
		c.At = time.Now()
		s.Check = &c
		l.set(id, s)
	}
	return s, nil
}

func (l *live) DropMachine(id int64, _ string) { l.set(id, hub.Status{State: hub.StateOffline}) }

func (l *live) DropSessions(id int64) int {
	s := l.Status(id)
	n := len(s.Logins)
	s.Logins = nil
	l.set(id, s)
	return n
}

func (l *live) DropPerson(int64) { must(l.DropNotAllowed()) }

func (l *live) DropNotAllowed() (dropped []hub.Dropped, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for id, s := range l.status {
		s.Logins = slices.DeleteFunc(slices.Clone(s.Logins), func(in hub.Login) bool {
			may := must(l.store.MayLogin(context.Background(), in.PersonID, id))
			if !may {
				dropped = append(dropped, hub.Dropped{PersonID: in.PersonID, MachineID: id})
			}
			return !may
		})
		l.status[id] = s
	}
	return dropped, nil
}

func (l *live) Watch(id int64) {
	now := time.Now()
	must(l.store.StartPresence(context.Background(), id, "", now))
	l.set(id, hub.Status{State: hub.StateOnline, Since: now, Check: &hub.Check{OK: true, HostKeyOK: true, At: now}})
}

// Probe finds what the address says: far… cannot be reached, other… has another key.
func (l *live) Probe(_ context.Context, address string, _ []string) error {
	time.Sleep(time.Second)
	switch {
	case strings.HasPrefix(address, "far"):
		return hub.ErrUnreachable
	case strings.HasPrefix(address, "other"):
		return hub.ErrHostKey
	}
	return nil
}

// KeysInUse are the keys that somebody is logged in with, here the first of alice.
func (l *live) KeysInUse() map[string]bool {
	return map[string]bool{ssh.FingerprintSHA256(key(aliceKey)): true}
}

// alerts are sent nowhere.
type alerts struct {
	fail bool
	now  time.Time
}

const alertTrouble = "通知服务器没有回应"

func (a alerts) Test(context.Context) error {
	time.Sleep(time.Second)
	if a.fail {
		return &ops.AlertError{Err: errors.New(alertTrouble)}
	}
	return nil
}

func (a alerts) Failing() ops.AlertTrouble {
	if !a.fail {
		return ops.AlertTrouble{}
	}
	return ops.AlertTrouble{Since: a.now.Add(-140 * time.Minute), Reason: alertTrouble}
}

func (a alerts) OfflineAfter() time.Duration { return 10 * time.Minute }
