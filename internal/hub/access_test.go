package hub

import (
	"context"
	"io"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/reorx/hop/internal/store"
)

// member connects somebody who may log in to these machines.
func (w *world) member(name string, machines ...store.Machine) *PersonConn {
	w.Helper()
	var e store.AccessEdit
	for _, m := range machines {
		e.AddMachines = append(e.AddMachines, m.ID)
	}
	c, _ := w.connect(made(w.store.AddPerson(context.Background(), name, w.newKey(), "", e, 0, time.Now())))
	return c
}

func (w *world) edit(p *PersonConn, e store.AccessEdit) {
	w.Helper()
	must(w.store.EditAccess(context.Background(), p.ID, e, 0, time.Now()))
}

func TestOnlyLoginsThatAreNotAllowedEnd(t *testing.T) {
	inWorld(t, func(w *world) {
		a, onA := w.online("vendor-a", "192.0.2.10")
		b, onB := w.online("vendor-b", "192.0.2.11")
		alice, _ := w.newPerson("alice")
		bob, carol := w.member("bob", a, b), w.member("carol", a, b)
		stay := []*session{w.login(alice, a, onA), w.login(bob, b, onB), w.login(carol, a, onA), w.login(carol, b, onB)}
		end := []*session{w.login(bob, a, onA), w.login(bob, a, onA)}

		if got := must(w.hub.DropNotAllowed()); len(got) != 0 {
			t.Fatalf("everything is allowed, but %+v were ended", got)
		}
		w.edit(bob, store.AccessEdit{DropMachines: []int64{a.ID}})
		start := time.Now()
		if got, one := must(w.hub.DropNotAllowed()), (Dropped{bob.ID, a.ID}); !reflect.DeepEqual(got, []Dropped{one, one}) {
			t.Errorf("ended %+v", got)
		}
		for _, s := range end {
			io.ReadAll(s.person)
			if !s.ended() || time.Since(start) != 0 {
				t.Errorf("it took %s", time.Since(start))
			}
		}
		for i, s := range stay {
			if s.ended() {
				t.Errorf("login %d has ended, too", i)
			}
		}
		reasons := map[string]int{}
		for _, s := range w.sessions(a) {
			reasons[s.Reason]++
		}
		if !reflect.DeepEqual(reasons, map[string]int{"": 2, store.ReasonUngranted: 2}) {
			t.Errorf("sessions: %v", reasons)
		}
		// The connection to hop stays, and so does the rest of what it is for.
		w.login(bob, b, onB)
		_, err := w.open(bob, a)
		wantErr(t, err, ErrNoAccess)

		// An administrator who becomes a member keeps what is granted right away.
		more := w.login(alice, b, onB)
		w.edit(alice, store.AccessEdit{Role: store.RoleMember, AddMachines: []int64{b.ID}})
		if got := must(w.hub.DropNotAllowed()); !reflect.DeepEqual(got, []Dropped{{alice.ID, a.ID}}) || more.ended() || !stay[0].ended() {
			t.Errorf("ended %+v", got)
		}
	})
}

// open is an attempt to log in that does not wait for the machine.
func (w *world) open(p *PersonConn, m store.Machine) (accepted bool, err error) {
	err = w.hub.Open(context.Background(), p, m.ID, func() (io.ReadWriteCloser, error) {
		accepted = true
		return nil, io.EOF
	})
	return accepted, err
}

// Access is taken away while a login is on its way in: before the machine has
// answered, or between that and the person's ssh taking it.
func TestAccessEndsWhileLoggingIn(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.online("vendor-a", "192.0.2.10")
		l.sshd = make(chan duplex) // the machine answers only when the test takes it
		bob := w.member("bob", m)
		result := make(chan error, 1)
		go func() {
			accepted, err := w.open(bob, m)
			if accepted {
				t.Error("the person was let in")
			}
			result <- err
		}()
		synctest.Wait()
		w.edit(bob, store.AccessEdit{DropAll: true})
		if got := must(w.hub.DropNotAllowed()); len(got) != 0 {
			t.Errorf("ended %+v, which had not begun", got)
		}
		<-l.sshd
		wantErr(t, <-result, ErrNoAccess)
		if got := w.sessions(m); len(got) != 0 {
			t.Errorf("sessions: %+v", got)
		}

		w.edit(bob, store.AccessEdit{AddMachines: []int64{m.ID}})
		near, person := newDuplex()
		go func() {
			result <- w.hub.Open(context.Background(), bob, m.ID, func() (io.ReadWriteCloser, error) {
				w.edit(bob, store.AccessEdit{DropAll: true})
				if got := must(w.hub.DropNotAllowed()); !reflect.DeepEqual(got, []Dropped{{bob.ID, m.ID}}) {
					t.Errorf("ended %+v", got)
				}
				return near, nil
			})
		}()
		<-l.sshd
		check(t, <-result)
		if got, err := io.ReadAll(person); err != nil || len(got) != 0 {
			t.Errorf("the person got %q, %v", got, err)
		}
		if got := w.sessions(m); len(got) != 1 || got[0].Reason != store.ReasonUngranted {
			t.Errorf("sessions: %+v", got)
		}
	})
}

// If the database fails, nobody is thrown out who may be allowed, and the caller
// gets to know.
func TestAccessThatCannotBeLookedUp(t *testing.T) {
	inWorld(t, func(w *world) {
		m, l := w.online("vendor-a", "192.0.2.10")
		s := w.login(w.member("bob", m), m, l)
		w.store.Close()
		if got, err := w.hub.DropNotAllowed(); err == nil || len(got) != 0 || s.ended() {
			t.Errorf("ended %+v, %v", got, err)
		}
	})
}
