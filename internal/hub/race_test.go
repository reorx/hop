package hub

import (
	"context"
	"io"
	"math/rand/v2"
	"path/filepath"
	"slices"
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
	calm := w.newMachine("vendor-d") // stays connected for long enough to take access away from a login
	var grants store.AccessEdit      // bob has them all, so that what is taken away can come back
	for _, m := range append(machines, calm) {
		grants.AddMachines = append(grants.AddMachines, m.ID)
	}
	people := []store.Person{
		made(s.AddPerson(ctx, "alice", w.newKey(), "", anAdmin, 0, time.Now())),
		made(s.AddPerson(ctx, "bob", w.newKey(), "", grants, 0, time.Now())),
	}
	bob := people[1].ID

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
	logIn := func(who store.Person, m store.Machine, stay time.Duration) {
		p, err := w.hub.AttachPerson(ctx, who.ID, who.Keys[0].Fingerprint, newLink(personIP))
		if err != nil {
			return
		}
		near, person := newDuplex()
		go io.Copy(io.Discard, person)
		sessions.Go(func() {
			w.hub.Open(ctx, p, m.ID, func() (io.ReadWriteCloser, error) { return near, nil })
		})
		time.Sleep(stay)
		person.Close()
		p.Detach()
	}
	for i := range uint64(4) {
		forever(i, func(r *rand.Rand) {
			l := newLink("192.0.2.10")
			if w.attach(pick(r), l) != nil {
				return
			}
			time.Sleep(time.Duration(r.IntN(30)) * time.Millisecond)
			l.Close()
		})
		forever(10+i, func(r *rand.Rand) { logIn(people[r.IntN(2)], pick(r), time.Duration(r.IntN(10))*time.Millisecond) })
	}
	forever(15, func(r *rand.Rand) {
		l := newLink("192.0.2.11")
		if w.attach(calm, l) != nil {
			return
		}
		time.Sleep(time.Duration(r.IntN(300)) * time.Millisecond)
		l.Close()
	})
	forever(16, func(r *rand.Rand) { logIn(people[1], calm, time.Duration(r.IntN(50))*time.Millisecond) })
	forever(20, func(r *rand.Rand) {
		m := pick(r)
		switch r.IntN(4) {
		case 0:
			w.hub.DropMachine(m.ID, store.ReasonRevoked)
		case 1:
			w.hub.DropSessions(m.ID)
		case 2:
			w.hub.DropPerson(people[r.IntN(2)].ID)
		case 3:
			w.hub.Check(ctx, m.ID)
		}
		w.hub.Status(m.ID)
	})
	forever(21, func(r *rand.Rand) {
		id := calm.ID
		if r.IntN(3) == 0 {
			id = pick(r).ID
		}
		here := func() bool {
			return slices.ContainsFunc(w.hub.Status(id).Logins, func(l Login) bool { return l.PersonID == bob })
		}
		must(s.EditAccess(ctx, bob, store.AccessEdit{DropMachines: []int64{id}}, 0, time.Now()))
		must(w.hub.DropNotAllowed())
		// From now on bob is not there, whatever was on its way in.
		for range 3 {
			if here() {
				t.Error("bob is logged in to a machine that he may not log in to")
			}
			time.Sleep(time.Millisecond)
		}
		must(s.EditAccess(ctx, bob, store.AccessEdit{AddMachines: []int64{id}}, 0, time.Now()))
		time.Sleep(time.Duration(r.IntN(30)) * time.Millisecond)
	})
	time.Sleep(time.Second)
	w.hub.Stop()
	close(stop)
	workers.Wait()
	sessions.Wait()

	open, ungranted := 0, 0
	for _, m := range append(machines, calm) {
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
			if l.Reason == store.ReasonUngranted {
				ungranted++
				if l.PersonID != bob {
					t.Errorf("%s: ended for somebody who may log in: %+v", m.Name, l)
				}
			}
			if l.EndedAt == nil || l.Reason == "" {
				t.Errorf("%s: session without an end: %+v", m.Name, l)
			}
		}
	}
	if open < 20 || ungranted == 0 {
		t.Errorf("only %d sessions came about, and %d ended because they were not allowed any more: the test proves little", open, ungranted)
	}
	if len(w.hub.people) != 0 {
		t.Errorf("%d people are still connected", len(w.hub.people))
	}
}
