package hub

import (
	"context"
	"io"
	"math/rand/v2"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/reorx/hop/internal/store"
)

// Everything at once, in real time, for the race detector. Whatever the order,
// nothing may be left connected or without an end in the history.
func TestEverythingAtOnce(t *testing.T) {
	s := must(store.Create(filepath.Join(t.TempDir(), "hop.db")))
	defer s.Close()
	w := &world{T: t, hub: New(s, fakeHostKey), store: s}
	ctx := context.Background()
	machines := []store.Machine{w.newMachine("vendor-a"), w.newMachine("vendor-b"), w.newMachine("vendor-c")}
	alice := must(s.AddPerson(ctx, "alice", w.newKey(), "", 0, time.Now()))

	stop := make(chan struct{})
	var workers, sessions sync.WaitGroup
	forever := func(seed uint64, step func(r *rand.Rand)) {
		r := rand.New(rand.NewPCG(20261222, seed))
		workers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					step(r)
					time.Sleep(time.Duration(r.IntN(3)) * time.Millisecond)
				}
			}
		})
	}
	pick := func(r *rand.Rand) store.Machine { return machines[r.IntN(len(machines))] }
	for i := range uint64(4) {
		forever(i, func(r *rand.Rand) {
			l := newLink("192.0.2.10")
			if w.attach(pick(r), l) != nil {
				return
			}
			time.Sleep(time.Duration(r.IntN(30)) * time.Millisecond)
			l.Close()
		})
		forever(10+i, func(r *rand.Rand) {
			l := newLink(personIP)
			p, err := w.hub.AttachPerson(ctx, alice.ID, alice.Keys[0].Fingerprint, l)
			if err != nil {
				return
			}
			near, person := newDuplex()
			go io.Copy(io.Discard, person)
			id := pick(r).ID
			sessions.Go(func() {
				w.hub.Open(ctx, p, id, func() (io.ReadWriteCloser, error) { return near, nil })
			})
			time.Sleep(time.Duration(r.IntN(10)) * time.Millisecond)
			person.Close()
			p.Detach()
		})
	}
	forever(20, func(r *rand.Rand) {
		m := pick(r)
		switch r.IntN(4) {
		case 0:
			w.hub.DropMachine(m.ID, store.ReasonRevoked)
		case 1:
			w.hub.DropSessions(m.ID)
		case 2:
			w.hub.DropPerson(alice.ID)
		case 3:
			w.hub.Check(ctx, m.ID)
		}
		w.hub.Status(m.ID)
	})
	time.Sleep(time.Second)
	w.hub.Stop()
	close(stop)
	workers.Wait()
	sessions.Wait()

	open := 0
	for _, m := range machines {
		if st := w.hub.Status(m.ID); st.State != StateOffline || len(st.Logins) != 0 {
			t.Errorf("%s: %+v", m.Name, st)
		}
		var last time.Time
		for _, p := range w.presence(m) {
			if p.OfflineAt == nil || p.Reason == "" {
				t.Errorf("%s: presence without an end: %+v", m.Name, p)
			} else if p.OnlineAt.Before(last) {
				t.Errorf("%s: online twice at the same time: %+v", m.Name, p)
			} else {
				last = *p.OfflineAt
			}
		}
		for _, l := range w.sessions(m) {
			open++
			if l.EndedAt == nil || l.Reason == "" {
				t.Errorf("%s: session without an end: %+v", m.Name, l)
			}
		}
	}
	if open < 20 {
		t.Errorf("only %d sessions came about, the test proves little", open)
	}
	if len(w.hub.people) != 0 {
		t.Errorf("%d people are still connected", len(w.hub.people))
	}
}
