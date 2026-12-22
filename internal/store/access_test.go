package store

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// anAdmin is what tests add people as when it is not about access.
var anAdmin = AccessEdit{Role: RoleAdmin}

// made is must for what also tells how the change affected who may log in where.
func made[T any](v T, _ AccessChange, err error) T { return must(v, err) }

// noChange drops that from what returns nothing else.
func noChange(_ AccessChange, err error) error { return err }

// The rules once more, written down the way they are explained to people.
type (
	modelPerson struct {
		id       int64
		name     string
		role     string // empty once removed
		groups   map[string]bool
		machines map[int64]bool
	}
	modelMachine struct {
		id     int64
		name   string
		group  string
		status string
	}
	model struct {
		people   []*modelPerson
		machines []*modelMachine
	}
)

func (w *model) reasons(p *modelPerson, m *modelMachine) (via []string) {
	switch {
	case p.role == RoleAdmin:
		return []string{ViaAdmin}
	case p.role != RoleMember || m.status == StatusRevoked:
		return nil
	}
	if m.group != "" && p.groups[m.group] {
		via = append(via, ViaGroup)
	}
	if p.machines[m.id] {
		via = append(via, ViaMachine)
	}
	return via
}

// access lists what Store.Access would, for the people and machines that are picked.
func (w *model) access(pick func(*modelPerson, *modelMachine) bool) (all []string) {
	for _, p := range w.people {
		for _, m := range w.machines {
			if m.status != StatusRevoked && pick(p, m) {
				for _, via := range w.reasons(p, m) {
					all = append(all, accessText(p.name, m.name, via))
				}
			}
		}
	}
	slices.Sort(all)
	return all
}

func accessText(person, machine, via string) string { return person + " " + machine + " " + via }

func accessTexts(rows []Access) (all []string) {
	for _, a := range rows {
		all = append(all, accessText(a.Person, a.Machine, a.Via))
	}
	slices.Sort(all)
	return all
}

func (w *model) revoke(m *modelMachine) {
	m.status = StatusRevoked
	for _, p := range w.people {
		delete(p.machines, m.id)
	}
}

func (w *model) living(pick func(*modelMachine) bool) (found []*modelMachine) {
	for _, m := range w.machines {
		if m.status != StatusRevoked && pick(m) {
			found = append(found, m)
		}
	}
	return found
}

func anyMachine(*modelMachine) bool { return true }

func (w *model) present() (found []*modelPerson) {
	for _, p := range w.people {
		if p.role != "" {
			found = append(found, p)
		}
	}
	return found
}

func pickOne[T any](random *rand.Rand, from []T) (one T, ok bool) {
	if len(from) == 0 {
		return one, false
	}
	return from[random.IntN(len(from))], true
}

func some[T any](random *rand.Rand, from []T) (picked []T) {
	for _, v := range from {
		if random.IntN(3) == 0 {
			picked = append(picked, v)
		}
	}
	return picked
}

func sortedKeys[K comparable](set map[K]bool, compare func(a, b K) int) []K {
	return slices.SortedFunc(maps.Keys(set), compare)
}

var modelGroups = []string{"east", "west", "学校现场"}

// edit changes the model like EditAccess, and says how many events that makes.
func (p *modelPerson) edit(e AccessEdit) (events int) {
	if e.Role != "" && e.Role != p.role {
		p.role = e.Role
		clear(p.groups)
		clear(p.machines)
		events++
	}
	put := func(changed bool, change func()) {
		if changed {
			change()
			events++
		}
	}
	for _, g := range e.AddGroups {
		put(!p.groups[g], func() { p.groups[g] = true })
	}
	for _, m := range e.AddMachines {
		put(!p.machines[m], func() { p.machines[m] = true })
	}
	for _, g := range e.DropGroups {
		put(p.groups[g], func() { delete(p.groups, g) })
	}
	for _, m := range e.DropMachines {
		put(p.machines[m], func() { delete(p.machines, m) })
	}
	if e.DropAll {
		events += len(p.groups) + len(p.machines)
		clear(p.groups)
		clear(p.machines)
	}
	return events
}

// randomEdit makes an edit that is allowed for somebody of that role.
func (w *model) randomEdit(random *rand.Rand, role string) (e AccessEdit) {
	e.Role = []string{"", "", "", RoleMember, RoleAdmin}[random.IntN(5)]
	if e.Role == RoleAdmin || e.Role == "" && role == RoleAdmin {
		return e
	}
	ids := func() (ids []int64) {
		for _, m := range some(random, w.living(anyMachine)) {
			ids = append(ids, m.id)
		}
		return ids
	}
	e.AddGroups, e.AddMachines = some(random, modelGroups), ids()
	if random.IntN(2) == 0 {
		e.DropGroups, e.DropMachines = some(random, modelGroups), ids()
	}
	e.DropAll = random.IntN(8) == 0
	return e
}

// Whatever is done in whatever order, the database and the rules agree on who
// may log in where and why.
func TestAccessFollowsTheRules(t *testing.T) {
	for seed := range uint64(12) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			followTheRules(t, seed)
		})
	}
}

func followTheRules(t *testing.T, seed uint64) {
	random := rand.New(rand.NewPCG(seed, 7))
	s, ctx, w := newStore(t), t.Context(), &model{}
	now := t0
	countEvents := func() (n int) {
		check(t, s.db.QueryRow("SELECT COUNT(*) FROM events").Scan(&n))
		return n
	}
	for step := range 160 {
		now = now.Add(time.Minute)
		group := append(modelGroups, "")[random.IntN(4)]
		what, events := "", 1
		// Only one person or one machine is affected, and the change says how.
		var affected func(*modelPerson, *modelMachine) bool
		var got AccessChange
		var err error
		before := func(pick func(*modelPerson, *modelMachine) bool) []string { affected = pick; return w.access(pick) }
		var was []string
		switch random.IntN(12) {
		case 0: // a new person, or one who comes back
			name := fmt.Sprintf("p%d", random.IntN(6))
			if slices.ContainsFunc(w.present(), func(p *modelPerson) bool { return p.name == name }) {
				continue
			}
			e := w.randomEdit(random, RoleMember)
			what = fmt.Sprintf("add %s %+v", name, e)
			was = before(func(p *modelPerson, _ *modelMachine) bool { return p.name == name })
			var added Person
			added, got, err = s.AddPerson(ctx, name, must(generateKeyFrom(random)), "", e, 0, now)
			p := &modelPerson{id: added.ID, name: name, groups: map[string]bool{}, machines: map[int64]bool{}}
			w.people = slices.DeleteFunc(w.people, func(old *modelPerson) bool { return old.name == name })
			w.people = append(w.people, p)
			p.role = RoleMember
			events += p.edit(e)
			if e.Role == RoleAdmin { // that is part of being added
				events--
			}
		case 1:
			p, ok := pickOne(random, w.present())
			if !ok || random.IntN(2) == 0 {
				continue
			}
			what = "remove " + p.name
			was = before(func(q *modelPerson, _ *modelMachine) bool { return q == p })
			got, err = s.RemovePerson(ctx, p.id, 0, now)
			p.role = ""
			clear(p.groups)
			clear(p.machines)
		case 2, 3:
			if len(w.living(anyMachine)) > 9 {
				continue
			}
			name := fmt.Sprintf("m%d", step)
			if random.IntN(4) == 0 {
				what = fmt.Sprintf("add %s, which hop connects to, into %q", name, group)
				was = before(func(_ *modelPerson, m *modelMachine) bool { return m.name == name })
				d := direct(t, name)
				d.Group = group
				var m Machine
				m, got, err = s.AddDirect(ctx, d, 0, now)
				w.machines = append(w.machines, &modelMachine{m.ID, name, group, StatusActive})
				break
			}
			if replaced, ok := pickOne(random, w.living(func(m *modelMachine) bool { return m.status == StatusInvited })); ok && random.IntN(2) == 0 {
				name = replaced.name
			}
			what = fmt.Sprintf("invite %s into %q", name, group)
			was = before(func(_ *modelPerson, m *modelMachine) bool { return m.name == name })
			in := invite(name)
			in.Group = group
			var m Machine
			m, got, err = s.Invite(ctx, in, 0, now)
			if old := w.living(func(old *modelMachine) bool { return old.name == name }); len(old) > 0 {
				old[0].group = group
			} else {
				w.machines = append(w.machines, &modelMachine{m.ID, name, group, StatusInvited})
			}
		case 4:
			m, ok := pickOne(random, w.living(anyMachine))
			if !ok || m.status == StatusActive {
				continue
			}
			what = "enroll or confirm " + m.name
			was = before(func(_ *modelPerson, n *modelMachine) bool { return n == m })
			if m.status == StatusInvited {
				e := enrollment(t, m.name, 0)
				e.Key = must(generateKeyFrom(random))
				must(s.Enroll(ctx, e, t0))
				got = AccessChange{Before: must(s.AccessTo(ctx, m.id)), After: must(s.AccessTo(ctx, m.id))}
				m.status = StatusPending
			} else {
				got, err = s.Confirm(ctx, m.id, 0, now)
				m.status = StatusActive
			}
		case 5:
			m, ok := pickOne(random, w.living(anyMachine))
			if !ok {
				continue
			}
			what = "revoke or refuse " + m.name
			was = before(func(_ *modelPerson, n *modelMachine) bool { return n == m })
			if m.status == StatusPending {
				got, err = s.Refuse(ctx, m.id, 0, now)
			} else {
				got, err = s.Revoke(ctx, m.id, 0, now)
			}
			w.revoke(m)
		case 6: // expiring
			m, ok := pickOne(random, w.living(anyMachine))
			if !ok || random.IntN(2) == 0 {
				continue
			}
			what, events = "expire "+m.name, 2
			affected = func(*modelPerson, *modelMachine) bool { return false }
			check(t, noChange(s.UpdateMachine(ctx, m.id, MachineUpdate{ExpiresAt: &now}, 0, now)))
			must(s.ExpireDue(ctx, now))
			w.revoke(m)
		case 7:
			m, ok := pickOne(random, w.living(anyMachine))
			if !ok {
				continue
			}
			what = fmt.Sprintf("move %s from %q to %q", m.name, m.group, group)
			was = before(func(_ *modelPerson, n *modelMachine) bool { return n == m })
			got, err = s.UpdateMachine(ctx, m.id, MachineUpdate{Group: &group}, 0, now)
			m.group = group
		default:
			p, ok := pickOne(random, w.present())
			if !ok {
				continue
			}
			e := w.randomEdit(random, p.role)
			what = fmt.Sprintf("edit %s %+v", p.name, e)
			was = before(func(q *modelPerson, _ *modelMachine) bool { return q == p })
			recorded, dump := countEvents(), dumpAll(t, s)
			preview := must(s.PreviewAccess(ctx, p.id, e, 0))
			if after := dumpAll(t, s); after != dump {
				t.Fatalf("seed %d step %d: previewing %s changed the database", seed, step, what)
			}
			got, err = s.EditAccess(ctx, p.id, e, 0, now)
			if !reflect.DeepEqual(preview, got) {
				t.Fatalf("seed %d step %d: %s\npreview %+v\nand then %+v", seed, step, what, preview, got)
			}
			events = countEvents() - recorded
			if want := p.edit(e); events != want {
				t.Fatalf("seed %d step %d: %s: %d events, want %d", seed, step, what, events, want)
			}
		}
		if err != nil {
			t.Fatalf("seed %d step %d: %s: %v", seed, step, what, err)
		}
		if b, a := accessTexts(got.Before), accessTexts(got.After); !slices.Equal(b, was) || !slices.Equal(a, w.access(affected)) {
			t.Fatalf("seed %d step %d: %s\nbefore %q\nwant   %q\nafter %q\nwant  %q", seed, step, what, b, was, a, w.access(affected))
		}
		w.compare(t, s, fmt.Sprintf("seed %d step %d: %s", seed, step, what))
	}
}

// compare checks everything that the store answers about access.
func (w *model) compare(t *testing.T, s *Store, when string) {
	t.Helper()
	ctx := t.Context()
	people := map[string]Person{}
	for _, p := range must(s.ListPeople(ctx)) {
		people[p.Name] = p
	}
	if len(people) != len(w.present()) {
		t.Fatalf("%s: people %+v", when, people)
	}
	for _, p := range w.people {
		var names []string
		for _, id := range sortedKeys(p.machines, func(a, b int64) int { return int(a - b) }) {
			names = append(names, must(s.MachineByID(ctx, id)).Name)
		}
		slices.Sort(names)
		if got := people[p.name]; p.role != got.Role || !slices.Equal(got.Groups, sortedKeys(p.groups, strings.Compare)) || !slices.Equal(got.Machines, names) {
			t.Fatalf("%s: %+v\nwant %+v", when, got, p)
		}
		if got, want := accessTexts(must(s.AccessOf(ctx, p.id))), w.access(func(q *modelPerson, _ *modelMachine) bool { return q == p }); !slices.Equal(got, want) {
			t.Fatalf("%s: %s: %q\nwant %q", when, p.name, got, want)
		}
		for _, m := range w.machines {
			via := w.reasons(p, m)
			if got := must(s.MayLogin(ctx, p.id, m.id)); got != (len(via) > 0) {
				t.Fatalf("%s: may %s log in to %s: %v, want %v", when, p.name, m.name, got, via)
			}
			if p.role == RoleMember && len(p.groups)+len(p.machines) == 0 && len(via) > 0 || slices.Contains(via, ViaGroup) && m.group == "" {
				t.Fatalf("the model is wrong about %+v and %+v", p, m)
			}
		}
	}
	for _, m := range w.machines {
		if got, want := accessTexts(must(s.AccessTo(ctx, m.id))), w.access(func(_ *modelPerson, n *modelMachine) bool { return n == m }); !slices.Equal(got, want) {
			t.Fatalf("%s: %s: %q\nwant %q", when, m.name, got, want)
		}
	}
	var left int
	check(t, s.db.QueryRow(`SELECT COUNT(*) FROM grants g LEFT JOIN machines m ON m.id = g.machine_id JOIN people p ON p.id = g.person_id
WHERE p.removed_at IS NOT NULL OR p.role = 'admin' OR m.status = 'revoked'`).Scan(&left))
	if left > 0 {
		t.Fatalf("%s: %d grants are left over", when, left)
	}
}

// dumpAll is everything in the database.
func dumpAll(t *testing.T, s *Store) string {
	t.Helper()
	var b strings.Builder
	for _, table := range must(collect(t.Context(), s.db, func(rows *sql.Rows) (name string, err error) {
		err = rows.Scan(&name)
		return name, err
	}, "SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name")) {
		rows := must(s.db.Query("SELECT * FROM " + table))
		columns := must(rows.Columns())
		for rows.Next() {
			values := make([]any, len(columns))
			for i := range values {
				values[i] = new(any)
			}
			check(t, rows.Scan(values...))
			fmt.Fprint(&b, table)
			for i, v := range values {
				fmt.Fprintf(&b, " %s=%v", columns[i], *v.(*any))
			}
			b.WriteByte('\n')
		}
		check(t, rows.Err())
		rows.Close()
	}
	return b.String()
}

func TestWhatAnEditRecords(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice := made(s.AddPerson(ctx, "alice", testKey(t, 1), "", anAdmin, 0, t0))
	in := invite("ctrl-0")
	in.Group = "east"
	m := made(s.Invite(ctx, in, alice.ID, t0))
	bob := made(s.AddPerson(ctx, "bob", testKey(t, 2), "", AccessEdit{AddGroups: []string{"east"}, AddMachines: []int64{m.ID}}, alice.ID, t0))
	if bob.Role != RoleMember || !slices.Equal(bob.Groups, []string{"east"}) || !slices.Equal(bob.Machines, []string{"ctrl-0"}) {
		t.Errorf("added %+v", bob)
	}
	must(s.EditAccess(ctx, bob.ID, AccessEdit{AddGroups: []string{"east", "west"}, DropMachines: []int64{m.ID}}, alice.ID, t0)) // east is not new
	must(s.EditAccess(ctx, bob.ID, AccessEdit{DropGroups: []string{"east"}}, alice.ID, t0))
	must(s.EditAccess(ctx, bob.ID, AccessEdit{Role: RoleAdmin}, alice.ID, t0)) // takes west with it
	must(s.EditAccess(ctx, bob.ID, AccessEdit{Role: RoleAdmin}, alice.ID, t0)) // he is one already
	must(s.EditAccess(ctx, bob.ID, AccessEdit{Role: RoleMember, AddMachines: []int64{m.ID}}, alice.ID, t0))

	var got []string
	for _, e := range slices.Backward(must(s.Events(ctx, EventFilter{}))) {
		delete(e.Detail, "fingerprint")
		got = append(got, fmt.Sprintf("%s %s %s %v", e.Person, e.Kind, e.Machine, e.Detail))
	}
	want := []string{
		" person_added  map[name:alice role:admin]",
		"alice invited ctrl-0 map[group:east user:root]",
		"alice person_added  map[name:bob role:member]",
		"alice granted  map[group:east name:bob]",
		"alice granted ctrl-0 map[machine:ctrl-0 name:bob]",
		"alice granted  map[group:west name:bob]",
		"alice ungranted ctrl-0 map[machine:ctrl-0 name:bob]",
		"alice ungranted  map[group:east name:bob]",
		"alice role_changed  map[name:bob role:admin]",
		"alice role_changed  map[name:bob role:member]",
		"alice granted ctrl-0 map[machine:ctrl-0 name:bob]",
	}
	if !slices.Equal(got, want) {
		t.Errorf("recorded\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestEditsThatAreRefused(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice := made(s.AddPerson(ctx, "alice", testKey(t, 1), "", anAdmin, 0, t0))
	bob := made(s.AddPerson(ctx, "bob", testKey(t, 2), "", AccessEdit{}, 0, t0))
	gone := made(s.AddPerson(ctx, "gone", testKey(t, 3), "", AccessEdit{}, 0, t0))
	check(t, noChange(s.RemovePerson(ctx, gone.ID, 0, t0)))
	m, revoked := activeMachine(t, s, "ctrl-0", 4), activeMachine(t, s, "old", 5)
	check(t, noChange(s.Revoke(ctx, revoked.ID, 0, t0)))
	before := dumpAll(t, s)
	for name, c := range map[string]struct {
		person int64
		edit   AccessEdit
		want   error
	}{
		"granting a group to an administrator":     {alice.ID, AccessEdit{AddGroups: []string{"east"}}, ErrIsAdmin},
		"granting a machine to an administrator":   {alice.ID, AccessEdit{AddMachines: []int64{m.ID}}, ErrIsAdmin},
		"taking everything from an administrator":  {alice.ID, AccessEdit{DropAll: true}, ErrIsAdmin},
		"making an administrator, and granting":    {bob.ID, AccessEdit{Role: RoleAdmin, AddMachines: []int64{m.ID}}, ErrIsAdmin},
		"making an administrator, and taking away": {bob.ID, AccessEdit{Role: RoleAdmin, DropGroups: []string{"east"}}, ErrIsAdmin},
		"a machine that is revoked":                {bob.ID, AccessEdit{AddGroups: []string{"east"}, AddMachines: []int64{revoked.ID}}, ErrWrongStatus},
		"a machine that never was":                 {bob.ID, AccessEdit{AddMachines: []int64{999}}, ErrNotFound},
		"somebody who was removed":                 {gone.ID, AccessEdit{Role: RoleAdmin}, ErrNotFound},
		"nobody":                                   {999, AccessEdit{Role: RoleAdmin}, ErrNotFound},
	} {
		if _, err := s.EditAccess(ctx, c.person, c.edit, alice.ID, t0); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := s.PreviewAccess(ctx, c.person, c.edit, alice.ID); !errors.Is(err, c.want) {
			t.Errorf("previewing %s: %v", name, err)
		}
	}
	for name, e := range map[string]AccessEdit{"a role": {Role: "owner"}, "a group without a name": {AddGroups: []string{""}}} {
		if _, err := s.EditAccess(ctx, bob.ID, e, alice.ID, t0); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// Whoever is there keeps their access when a key is added to them.
	for _, e := range []AccessEdit{anAdmin, {Role: RoleMember}, {AddGroups: []string{"east"}}, {AddMachines: []int64{m.ID}}} {
		if _, _, err := s.AddPerson(ctx, "bob", testKey(t, 9), "", e, alice.ID, t0); !errors.Is(err, ErrPersonExists) {
			t.Errorf("adding bob again with %+v: %v", e, err)
		}
	}
	if after := dumpAll(t, s); after != before {
		t.Errorf("before\n%s\nafter\n%s", before, after)
	}
}

// Who comes back after a removal starts again with nothing.
func TestComingBackIsANewStart(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice := made(s.AddPerson(ctx, "alice", testKey(t, 1), "", anAdmin, 0, t0))
	bob := made(s.AddPerson(ctx, "bob", testKey(t, 2), "", anAdmin, alice.ID, t0))
	m := activeMachine(t, s, "ctrl-0", 3)
	check(t, noChange(s.RemovePerson(ctx, bob.ID, alice.ID, t0)))
	bob = made(s.AddPerson(ctx, "bob", testKey(t, 2), "", AccessEdit{}, alice.ID, t0))
	if bob.Role != RoleMember || must(s.MayLogin(ctx, bob.ID, m.ID)) {
		t.Errorf("%+v", bob)
	}
	wantErr(t, s.RequireAdmin(ctx, bob.ID), ErrNotAllowed)
}

// Every way to change something asks who does it, before anything else.
func TestOnlyAdministratorsChangeThings(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice := made(s.AddPerson(ctx, "alice", testKey(t, 1), "", anAdmin, 0, t0))
	member := made(s.AddPerson(ctx, "member", testKey(t, 2), "", AccessEdit{AddGroups: []string{"east"}}, alice.ID, t0))
	removed := made(s.AddPerson(ctx, "removed", testKey(t, 3), "", anAdmin, alice.ID, t0))
	check(t, noChange(s.RemovePerson(ctx, removed.ID, alice.ID, t0)))
	pending, active := pendingMachine(t, s, "pending", 4), activeMachine(t, s, "active", 5)
	before := dumpAll(t, s)
	for who, by := range map[string]int64{"a member": member.ID, "somebody who was removed": removed.ID, "nobody": 999, "a negative ID": -1} {
		for what, try := range map[string]func() error{
			"AddPerson": func() error {
				_, _, err := s.AddPerson(ctx, "mallory", testKey(t, 6), "", AccessEdit{}, by, t0)
				return err
			},
			"a key for alice": func() error {
				_, _, err := s.AddPerson(ctx, "alice", testKey(t, 6), "", AccessEdit{}, by, t0)
				return err
			},
			"RemovePerson":  func() error { return noChange(s.RemovePerson(ctx, alice.ID, by, t0)) },
			"EditAccess":    func() error { return noChange(s.EditAccess(ctx, member.ID, anAdmin, by, t0)) },
			"PreviewAccess": func() error { return noChange(s.PreviewAccess(ctx, member.ID, anAdmin, by)) },
			"PreviewGroup":  func() error { return noChange(s.PreviewGroup(ctx, active.ID, "east", by)) },
			"Invite": func() error {
				_, _, err := s.Invite(ctx, invite("new"), by, t0)
				return err
			},
			"AddDirect": func() error {
				_, _, err := s.AddDirect(ctx, direct(t, "new"), by, t0)
				return err
			},
			"Confirm": func() error { return noChange(s.Confirm(ctx, pending.ID, by, t0)) },
			"Refuse":  func() error { return noChange(s.Refuse(ctx, pending.ID, by, t0)) },
			"Revoke":  func() error { return noChange(s.Revoke(ctx, active.ID, by, t0)) },
			"UpdateMachine": func() error {
				return noChange(s.UpdateMachine(ctx, active.ID, MachineUpdate{Group: new("east")}, by, t0))
			},
			"a machine that is not there": func() error {
				return noChange(s.Revoke(ctx, 999, by, t0))
			},
			"RequireAdmin": func() error { return s.RequireAdmin(ctx, by) },
		} {
			if err := try(); !errors.Is(err, ErrNotAllowed) {
				t.Errorf("%s, %s: %v", who, what, err)
			}
		}
	}
	if after := dumpAll(t, s); after != before {
		t.Errorf("before\n%s\nafter\n%s", before, after)
	}
	for _, by := range []int64{0, alice.ID} {
		check(t, s.RequireAdmin(ctx, by))
	}
}

// Two administrators who turn on each other at the same moment: one of them is
// first, and the other is no longer allowed to.
func TestThereIsAlwaysAnAdministrator(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hop.db")
	one := must(Create(path))
	defer one.Close()
	two := must(Open(path)) // like a second process, so that they really meet
	defer two.Close()
	ctx := t.Context()
	ways := map[string]func(s *Store, target, by int64) error{
		"demote": func(s *Store, target, by int64) error {
			return noChange(s.EditAccess(ctx, target, AccessEdit{Role: RoleMember}, by, t0))
		},
		"remove": func(s *Store, target, by int64) error { return noChange(s.RemovePerson(ctx, target, by, t0)) },
	}
	key := byte(0)
	for round := range 40 {
		var admins [2]int64
		for i, name := range []string{"alice", "bob"} {
			key++
			if p, err := one.PersonByName(ctx, name); err == nil {
				check(t, noChange(one.RemovePerson(ctx, p.ID, 0, t0)))
			}
			admins[i] = made(one.AddPerson(ctx, name, testKey(t, key), "", anAdmin, 0, t0)).ID
		}
		way := []string{"demote", "remove"}
		first, second := ways[way[round%2]], ways[way[round/2%2]]
		var errs [2]error
		var wait sync.WaitGroup
		wait.Go(func() { errs[0] = first(one, admins[1], admins[0]) })
		wait.Go(func() { errs[1] = second(two, admins[0], admins[1]) })
		wait.Wait()
		if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs[:]...), ErrNotAllowed) {
			t.Fatalf("round %d: %v", round, errs)
		}
		var left int
		check(t, one.db.QueryRow("SELECT COUNT(*) FROM people WHERE role = 'admin' AND removed_at IS NULL").Scan(&left))
		if left != 1 {
			t.Fatalf("round %d: %d administrators are left", round, left)
		}
	}
}

// What a form shows before it is saved, while the person or the machine is not there yet.
func TestPreviewsOfWhatIsNotThereYet(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice := made(s.AddPerson(ctx, "alice", testKey(t, 1), "", anAdmin, 0, t0))
	bob := made(s.AddPerson(ctx, "bob", testKey(t, 2), "", AccessEdit{AddGroups: []string{"east"}}, 0, t0))
	in := invite("ctrl-0")
	in.Group = "east"
	m := made(s.Invite(ctx, in, 0, t0))
	before := dumpAll(t, s)
	for name, c := range map[string]struct {
		got  AccessChange
		want []string
	}{
		"nobody yet":        {must(s.PreviewAccess(ctx, 0, AccessEdit{}, alice.ID)), nil},
		"with a group":      {must(s.PreviewAccess(ctx, 0, AccessEdit{Role: RoleMember, AddGroups: []string{"east"}}, alice.ID)), []string{" ctrl-0 group"}},
		"with a machine":    {must(s.PreviewAccess(ctx, 0, AccessEdit{AddMachines: []int64{m.ID}}, alice.ID)), []string{" ctrl-0 machine"}},
		"an administrator":  {must(s.PreviewAccess(ctx, 0, anAdmin, alice.ID)), []string{" ctrl-0 admin"}},
		"machine, no group": {must(s.PreviewGroup(ctx, 0, "", alice.ID)), []string{"alice  admin"}},
		"machine, a group":  {must(s.PreviewGroup(ctx, 0, "east", alice.ID)), []string{"alice  admin", "bob  group"}},
	} {
		if got := accessTexts(c.got.After); len(c.got.Before) > 0 || !slices.Equal(got, c.want) {
			t.Errorf("%s: %+v, want %q", name, c.got, c.want)
		}
	}
	if got, want := must(s.PreviewGroup(ctx, m.ID, "west", alice.ID)), []string{"alice ctrl-0 admin"}; !slices.Equal(accessTexts(got.After), want) || len(got.Before) != 2 {
		t.Errorf("moving ctrl-0: %+v", got)
	}
	if after := dumpAll(t, s); after != before {
		t.Errorf("before\n%s\nafter\n%s", before, after)
	}
	if got := must(s.UpdateMachine(ctx, m.ID, MachineUpdate{Group: new("west")}, alice.ID, t0)); !slices.Equal(accessTexts(got.After), []string{"alice ctrl-0 admin"}) {
		t.Errorf("moved: %+v", got)
	}
	_ = bob
}

func TestMachinesFor(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	alice := made(s.AddPerson(ctx, "alice", testKey(t, 1), "", anAdmin, 0, t0))
	a, b, old := activeMachine(t, s, "a", 2), pendingMachine(t, s, "b", 3), activeMachine(t, s, "old", 4)
	bob := made(s.AddPerson(ctx, "bob", testKey(t, 5), "", AccessEdit{AddMachines: []int64{a.ID, b.ID, old.ID}}, 0, t0))
	session := must(s.StartSession(ctx, bob.ID, old.ID, "", t0))
	check(t, s.EndSession(ctx, session, SessionEnd{At: t0, Reason: ReasonClosed}))
	must(s.StartSession(ctx, bob.ID, a.ID, "", t0))
	must(s.StartSession(ctx, bob.ID, a.ID, "", t0))
	check(t, noChange(s.Revoke(ctx, old.ID, 0, t0)))
	names := func(found []Machine, err error) string {
		var names []string
		for _, m := range must(found, err) {
			names = append(names, m.Name)
		}
		return strings.Join(names, " ")
	}
	for name, c := range map[string]struct{ got, want string }{
		"hop itself":         {names(s.MachinesFor(ctx, 0, true)), "a b old"},
		"an administrator":   {names(s.MachinesFor(ctx, alice.ID, true)), "a b old"},
		"without the old":    {names(s.MachinesFor(ctx, alice.ID, false)), "a b"},
		"a member":           {names(s.MachinesFor(ctx, bob.ID, true)), "a b"},
		"nobody":             {names(s.MachinesFor(ctx, 999, true)), ""},
		"where bob has been": {names(s.MachinesUsedBy(ctx, bob.ID)), "a"},
		"nowhere":            {names(s.MachinesUsedBy(ctx, alice.ID)), ""},
	} {
		if c.got != c.want {
			t.Errorf("%s: %q, want %q", name, c.got, c.want)
		}
	}
	for who, found := range map[int64]map[string]bool{
		0: {"a": true, "b": true, "old": true}, alice.ID: {"a": true, "b": true, "old": true}, bob.ID: {"a": true, "b": true}, 999: {},
	} {
		for _, name := range []string{"a", "b", "old", "nothing"} {
			m, err := s.MachineFor(ctx, who, name)
			if found[name] && (err != nil || m.Name != name) || !found[name] && !errors.Is(err, ErrNotFound) {
				t.Errorf("%s for %d: %+v, %v", name, who, m, err)
			}
		}
	}
}
