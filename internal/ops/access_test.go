package ops

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/store"
)

func (w *world) person(name string, key byte, e AccessEdit) int64 {
	w.Helper()
	added, err := w.ops.AddPerson(w.ctx, w.alice, name, []byte(keyLine(key, "")), e)
	check(w.T, err)
	return added.Person.ID
}

func (w *world) into(name, group string) {
	w.Helper()
	_, _, err := w.ops.Update(w.ctx, w.alice, name, Settings{Group: &group})
	check(w.T, err)
}

func (w *world) edit(person string, e AccessEdit) AccessChange {
	w.Helper()
	c, err := w.ops.EditAccess(w.ctx, w.alice, person, e)
	check(w.T, err)
	return c
}

// brief writes each as "person machine via", with what stands out after it.
func brief(all []PersonMachine) string {
	var out []string
	for _, p := range all {
		s := p.Person + " " + p.Machine + " " + p.Via
		if p.User != "root" {
			s += " as " + p.User
		}
		if !p.Enrolled {
			s += " later"
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

type wantChange struct {
	now, gained, lost, still, dropped string
	install, remove, unreachable      string
}

func (w *world) wantChange(what string, c AccessChange, want wantChange) {
	w.Helper()
	got := wantChange{brief(c.Now), brief(c.Gained), brief(c.Lost), brief(c.Still), brief(c.Dropped), "", "", strings.Join(c.Unreachable, " ")}
	if c.Install != "" {
		of, _, _ := strings.Cut(strings.TrimPrefix(c.Install, "pub=$(ssh hop keys "), ")")
		got.install = of + ": " + targetsOf(c.Install)
	}
	if c.Remove != "" {
		_, of, _ := strings.Cut(c.Remove, `sed -i.hop "`)
		of, _, _ = strings.Cut(of, `"`)
		got.remove = of + ": " + targetsOf(c.Remove)
	}
	if got != want {
		w.Errorf("%s:\n%+v\nwant\n%+v", what, got, want)
	}
}

func TestGrantingAndTakingAway(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		for i, name := range []string{"cam-1", "relay-1", "relay-2"} {
			w.active(name, byte(i+1))
		}
		w.into("relay-1", "学校现场")
		w.into("relay-2", "学校现场")
		w.invite("later", InviteOptions{Settings: Settings{Group: new("学校现场")}, User: new("ubuntu")})
		bob := w.person("bob", 101, AccessEdit{})
		carol := w.person("carol", 102, AccessEdit{})
		w.connect(w.machine("relay-1").ID, hub.StateOnline)

		w.wantChange("a group", w.edit("bob", AccessEdit{AddGroups: []string{"学校现场"}}), wantChange{
			now:     "bob later group as ubuntu later, bob relay-1 group, bob relay-2 group",
			gained:  "bob later group as ubuntu later, bob relay-1 group, bob relay-2 group",
			install: "bob: root@relay-1.hop root@relay-2.hop", unreachable: "relay-2",
		})
		w.wantChange("one more machine", w.edit("bob", AccessEdit{AddMachines: []string{"Cam-1.hop", "relay-1", "cam-1"}}), wantChange{
			now:     "bob cam-1 machine, bob later group as ubuntu later, bob relay-1 group, bob relay-2 group",
			gained:  "bob cam-1 machine",
			install: "bob: root@cam-1.hop root@relay-1.hop", unreachable: "cam-1",
		})
		w.wantChange("the same again gives the command again", w.edit("bob", AccessEdit{AddMachines: []string{"cam-1"}}), wantChange{
			now:     "bob cam-1 machine, bob later group as ubuntu later, bob relay-1 group, bob relay-2 group",
			install: "bob: root@cam-1.hop", unreachable: "cam-1",
		})
		login := func(id int64, name string) hub.Login { return hub.Login{PersonID: id, Person: name} }
		w.edit("carol", AccessEdit{AddMachines: []string{"relay-1"}})
		w.connect(w.machine("relay-1").ID, hub.StateOnline, login(bob, "bob"), login(carol, "carol"), login(w.alice, "alice"))
		w.connect(w.machine("relay-2").ID, hub.StateOnline, login(bob, "bob"), login(bob, "bob"))
		w.wantChange("the group", w.edit("bob", AccessEdit{DropGroups: []string{"学校现场"}}), wantChange{
			now:  "bob cam-1 machine, bob relay-1 machine",
			lost: "bob later group as ubuntu later, bob relay-2 group", still: "bob relay-1 machine",
			dropped: "bob relay-2 group, bob relay-2 group",
			remove:  `/ hop:bob\$/d: root@relay-2.hop`,
		})
		if left := w.machine("relay-1").Logins; len(left) != 3 {
			t.Errorf("on relay-1 are %+v", left)
		}
		w.wantChange("all", w.edit("bob", AccessEdit{DropAll: true}), wantChange{
			lost: "bob cam-1 machine, bob relay-1 machine", dropped: "bob relay-1 machine",
			remove: `/ hop:bob\$/d: root@cam-1.hop root@relay-1.hop`, unreachable: "cam-1",
		})
	})
}

func TestChangingTheRole(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.active("cam-1", 1)
		w.active("relay-1", 2)
		w.into("relay-1", "学校现场")
		bob := w.person("bob", 101, asAdmin)
		for _, name := range []string{"cam-1", "relay-1"} {
			w.connect(w.machine(name).ID, hub.StateOnline, hub.Login{PersonID: bob, Person: "bob"})
		}
		// The login that stays allowed does not end in between.
		w.wantChange("a member with a group", w.edit("bob", AccessEdit{Role: store.RoleMember, AddGroups: []string{"学校现场"}}), wantChange{
			now: "bob relay-1 group", lost: "bob cam-1 admin", dropped: "bob cam-1 admin",
			install: "bob: root@relay-1.hop", remove: `/ hop:bob\$/d: root@cam-1.hop`,
		})
		if left := w.machine("relay-1").Logins; len(left) != 1 {
			t.Errorf("on relay-1 are %+v", left)
		}
		w.wantChange("an administrator", w.edit("bob", asAdmin), wantChange{
			now: "bob cam-1 admin, bob relay-1 admin", gained: "bob cam-1 admin",
			install: "bob: root@cam-1.hop root@relay-1.hop",
		})
		w.wantChange("a member again starts from nothing", w.edit("bob", AccessEdit{Role: store.RoleMember}), wantChange{
			lost: "bob cam-1 admin, bob relay-1 admin", dropped: "bob relay-1 admin",
			remove: `/ hop:bob\$/d: root@cam-1.hop root@relay-1.hop`,
		})
	})
}

func TestMovingAMachine(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		m := w.active("relay-1", 1)
		for i, group := range []string{"east", "west"} {
			w.invite(group+"-1", InviteOptions{Settings: Settings{Group: &group}})
			w.person("of-"+group, byte(110+i), AccessEdit{AddGroups: []string{group}})
			w.person("too.of-"+group, byte(120+i), AccessEdit{AddGroups: []string{group}})
		}
		both := w.person("of-both", 130, AccessEdit{AddGroups: []string{"east", "west"}, AddMachines: []string{"relay-1"}})
		of := must(w.store.PersonByName(w.ctx, "of-east")).ID
		w.into("relay-1", "east")
		w.connect(m.ID, hub.StateOnline, hub.Login{PersonID: of, Person: "of-east"}, hub.Login{PersonID: both, Person: "of-both"})
		want := wantChange{
			now:  "alice relay-1 admin, of-both relay-1 group, of-west relay-1 group, too.of-west relay-1 group",
			lost: "of-east relay-1 group, too.of-east relay-1 group", gained: "of-west relay-1 group, too.of-west relay-1 group",
			dropped: "of-east relay-1 group",
		}
		preview, err := w.ops.PreviewGroup(w.ctx, w.alice, "relay-1", "west")
		check(t, err)
		w.wantChange("before", preview, want)
		changed, _, err := w.ops.Update(w.ctx, w.alice, "relay-1", Settings{Group: new("west")})
		check(t, err)
		want.install, want.remove = "--machine relay-1: root@relay-1.hop", `/ hop:of-east\$/d;/ hop:too\.of-east\$/d: root@relay-1.hop`
		w.wantChange("after", changed.Access, want)

		changed, _, err = w.ops.Update(w.ctx, w.alice, "relay-1", Settings{Group: new("")})
		check(t, err)
		w.wantChange("without a group", changed.Access, wantChange{
			now: "alice relay-1 admin, of-both relay-1 machine", lost: "of-west relay-1 group, too.of-west relay-1 group", still: "of-both relay-1 machine",
			remove: `/ hop:of-west\$/d;/ hop:too\.of-west\$/d: root@relay-1.hop`,
		})
		changed, _, err = w.ops.Update(w.ctx, w.alice, "relay-1", Settings{Note: new("x")})
		check(t, err)
		w.wantChange("another setting", changed.Access, wantChange{now: "alice relay-1 admin, of-both relay-1 machine"})
	})
}

func TestTheEndOfAMachineAndOfAPerson(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.active("east-1", 1)
		w.active("past", 2)
		w.active("gone", 3)
		w.into("east-1", "east")
		w.invite("invited", InviteOptions{Settings: Settings{Group: new("east")}})
		w.pending("pending", 4)
		bob := w.person("bob", 101, AccessEdit{AddGroups: []string{"east"}, AddMachines: []string{"east-1", "pending", "invited", "past", "gone"}})
		w.person("carol", 102, AccessEdit{AddMachines: []string{"east-1"}})
		for _, name := range []string{"past", "gone"} {
			id := must(w.store.StartSession(w.ctx, bob, w.machine(name).ID, "", time.Now()))
			check(t, w.store.EndSession(w.ctx, id, store.SessionEnd{At: time.Now(), Reason: store.ReasonClosed}))
		}
		w.edit("bob", AccessEdit{DropMachines: []string{"past"}})
		w.connect(w.machine("east-1").ID, hub.StateOnline, hub.Login{PersonID: bob, Person: "bob"})

		revoked, err := w.ops.Revoke(w.ctx, w.alice, "gone")
		check(t, err)
		w.wantChange("revoking", revoked.Access, wantChange{lost: "alice gone admin, bob gone machine"})
		if !slices.Equal(revoked.Granted, []string{"bob"}) {
			t.Errorf("gone was granted to %q", revoked.Granted)
		}
		refused, err := w.ops.Refuse(w.ctx, w.alice, "pending")
		check(t, err)
		w.wantChange("refusing", refused.Access, wantChange{lost: "alice pending admin, bob pending machine"})
		void, err := w.ops.Revoke(w.ctx, w.alice, "invited") // both reasons, and only one of them survives
		check(t, err)
		if !slices.Equal(void.Granted, []string{"bob"}) {
			t.Errorf("invited was granted to %q", void.Granted)
		}
		again := w.invite("invited", InviteOptions{Settings: Settings{Group: new("east")}})
		w.wantChange("inviting it again", again.Access, wantChange{
			now: "alice invited admin later, bob invited group later", gained: "alice invited admin later, bob invited group later",
		})
		if p := must(w.store.PersonByName(w.ctx, "bob")); !slices.Equal(p.Machines, []string{"east-1"}) {
			t.Errorf("bob: %+v", p)
		}

		removed, err := w.ops.RemovePerson(w.ctx, w.alice, "bob")
		check(t, err)
		w.wantChange("removing bob, who was on past before", removed.Access, wantChange{
			lost: "bob east-1 group, bob invited group later", dropped: "bob east-1 group",
			remove: `/ hop:bob\$/d: root@east-1.hop root@past.hop`, unreachable: "past",
		})
	})
}

func TestEditsWithMistakes(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.active("east-1", 1)
		w.active("cam-1", 2)
		w.active("old", 3)
		w.into("east-1", "east")
		_, err := w.ops.Revoke(w.ctx, w.alice, "old")
		check(t, err)
		w.person("bob", 101, AccessEdit{AddGroups: []string{"east"}})
		w.person("nothing", 102, AccessEdit{})
		w.person("root", 103, asAdmin)
		before := w.kinds()
		member := store.RoleMember
		for _, c := range []struct {
			person string
			edit   AccessEdit
			want   string
		}{
			{"bob", AccessEdit{AddGroups: []string{"eats"}}, "没有叫 eats 的分组。现有的分组：east"},
			{"bob", AccessEdit{AddMachines: []string{"cam-2"}}, "没有叫 cam-2 的机器"},
			{"bob", AccessEdit{AddMachines: []string{"old"}}, "old 已经吊销了"},
			{"bob", AccessEdit{AddMachines: []string{"a_b"}}, "机器名只能用字母、数字和连字符，以字母或数字开头，最长 31 个字符"},
			{"bob", AccessEdit{AddMachines: []string{"cam-1"}, DropMachines: []string{"east-1"}}, "east-1 没有单独开放给 bob，什么都没改。bob 能登录它，是因为开放了分组 east"},
			{"bob", AccessEdit{DropMachines: []string{"cam-1"}}, "cam-1 没有开放给 bob，什么都没改。现在开放给 bob 的有：分组 east"},
			{"bob", AccessEdit{DropGroups: []string{"east", "west"}}, "分组 west 没有开放给 bob，什么都没改。现在开放给 bob 的有：分组 east"},
			{"nothing", AccessEdit{DropGroups: []string{"east"}}, "分组 east 没有开放给 nothing，什么都没改。现在什么都没有开放给 nothing"},
			{"nothing", AccessEdit{DropAll: true}, "现在什么都没有开放给 nothing，没有要收回的"},
			{"root", AccessEdit{AddGroups: []string{"east"}}, "root 是管理员，本来就能登录所有机器，不用开放"},
			{"root", AccessEdit{DropAll: true}, "root 是管理员，能登录所有机器，不能只收回一部分"},
			{"bob", AccessEdit{Role: member, AddMachines: []string{"cam-1"}}, "bob 本来就是成员，什么都没改"},
			{"alice", AccessEdit{Role: member}, "不能把自己改成成员"},
			{"carol", AccessEdit{Role: member}, "没有叫 carol 的人"},
			{"bob", AccessEdit{Role: "owner"}, "只能是管理员或成员"},
		} {
			_, err := w.ops.EditAccess(w.ctx, w.alice, c.person, c.edit)
			_, previewed := w.ops.PreviewAccess(w.ctx, w.alice, c.person, c.edit)
			if err == nil || err.Error() != c.want || previewed == nil || previewed.Error() != c.want {
				t.Errorf("%s %+v:\n%v\n%v\nwant %s", c.person, c.edit, err, previewed, c.want)
			}
		}
		for _, e := range []AccessEdit{asAdmin, {Role: member}, {AddGroups: []string{"east"}}} {
			_, err := w.ops.AddPerson(w.ctx, w.alice, "bob", []byte(keyLine(110, "")), e)
			var exists *PersonExistsError
			if !errors.As(err, &exists) {
				t.Errorf("adding bob with %+v: %v", e, err)
			}
		}
		if _, err := w.ops.AddPerson(w.ctx, w.alice, "dave", []byte(keyLine(110, "")), AccessEdit{AddGroups: []string{"eats"}}); err == nil {
			t.Error("added somebody with a group that is not there")
		}
		if after := w.kinds(); after != before {
			t.Errorf("a refused edit was recorded: %s", after)
		}
		// The group has no machine any more, but it is still granted, which is no mistake.
		w.into("east-1", "west")
		w.edit("bob", AccessEdit{AddGroups: []string{"east"}})
		w.edit("bob", AccessEdit{DropGroups: []string{"east"}})
	})
}

// What a preview says is what happens, and a preview alone changes nothing.
func TestPreviewsTellWhatHappens(t *testing.T) {
	for seed := range uint64(6) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			inWorld(t, noon, func(w *world) { previewAndDo(w, rand.New(rand.NewPCG(seed, 8))) })
		})
	}
}

func previewAndDo(w *world, random *rand.Rand) {
	groups, machines, people := []string{"east", "west", "学校现场", ""}, []string{"m0", "m1", "m2", "m3", "m4"}, []string{"bob", "carol", "dave"}
	for i, name := range machines {
		if i < 3 {
			w.active(name, byte(i+1))
		} else {
			w.invite(name, InviteOptions{})
		}
		w.into(name, groups[random.IntN(4)])
	}
	ids := map[string]int64{}
	for i, name := range people {
		ids[name] = w.person(name, byte(101+i), AccessEdit{})
	}
	some := func(from []string) (picked []string) {
		for _, v := range from {
			if random.IntN(3) == 0 && v != "" {
				picked = append(picked, v)
			}
		}
		return picked
	}
	snapshot := func() string {
		return fmt.Sprint(must(w.store.ListPeople(w.ctx)), must(w.store.ListMachines(w.ctx, true)), len(must(w.store.Events(w.ctx, store.EventFilter{}))))
	}
	same := func(what string, preview, done AccessChange) {
		done.Install, done.Remove, done.Unreachable = "", "", nil
		if !reflect.DeepEqual(preview, done) {
			w.Fatalf("%s\npreview %+v\nand then %+v", what, preview, done)
		}
	}
	saved, refused := 0, 0
	for step := range 150 {
		for _, name := range machines[:3] { // somebody is logged in wherever they may
			id := w.machine(name).ID
			var logins []hub.Login
			for _, p := range people {
				if must(w.store.MayLogin(w.ctx, ids[p], id)) && random.IntN(2) == 0 {
					logins = append(logins, hub.Login{PersonID: ids[p], Person: p})
				}
			}
			w.connect(id, hub.StateOnline, logins...)
		}
		before := snapshot()
		if step%3 == 0 {
			name, group := machines[random.IntN(5)], groups[random.IntN(4)]
			preview, err := w.ops.PreviewGroup(w.ctx, w.alice, name, group)
			check(w.T, err)
			if snapshot() != before {
				w.Fatal("a preview changed something")
			}
			done, _, err := w.ops.Update(w.ctx, w.alice, name, Settings{Group: &group})
			check(w.T, err)
			same(fmt.Sprintf("%s into %q", name, group), preview, done.Access)
			continue
		}
		person := people[random.IntN(3)]
		e := AccessEdit{Role: []string{"", "", store.RoleMember, store.RoleAdmin}[random.IntN(4)]}
		switch random.IntN(5) {
		case 0, 1:
			e.AddGroups, e.AddMachines = some(groups), some(machines)
		case 2:
			e.DropGroups, e.DropMachines = some(groups), some(machines)
		case 3:
			e.DropAll = random.IntN(3) == 0
		}
		preview, previewErr := w.ops.PreviewAccess(w.ctx, w.alice, person, e)
		if snapshot() != before {
			w.Fatal("a preview changed something")
		}
		done, err := w.ops.EditAccess(w.ctx, w.alice, person, e)
		if fmt.Sprint(err) != fmt.Sprint(previewErr) {
			w.Fatalf("%s %+v: %v, but the preview said %v", person, e, err, previewErr)
		}
		if err != nil {
			refused++
			continue
		}
		saved++
		what := fmt.Sprintf("%s %+v", person, e)
		same(what, preview, done)
		if nothing := snapshot() == before; done.Same != nothing {
			w.Fatalf("%s: Same is %t", what, done.Same)
		}
	}
	if saved < 20 || refused < 5 {
		w.Errorf("%d edits were saved and %d refused, the test proves little", saved, refused)
	}

	// Somebody and something that are not there yet.
	e := AccessEdit{AddGroups: some([]string{must(w.ops.Machine(w.ctx, 0, "m0")).Group}), AddMachines: some(machines)}
	preview, err := w.ops.PreviewAccess(w.ctx, w.alice, "", e)
	check(w.T, err)
	added, err := w.ops.AddPerson(w.ctx, w.alice, "", nil, e)
	var bad *InputError
	if !errors.As(err, &bad) {
		w.Errorf("added somebody without a name: %+v", added)
	}
	added, err = w.ops.AddPerson(w.ctx, w.alice, "erin", []byte(keyLine(120, "")), e)
	check(w.T, err)
	same("a new person", named(preview, func(p *PersonMachine) { p.Person = "erin" }), added.Access)
	preview, err = w.ops.PreviewGroup(w.ctx, w.alice, "", "east")
	check(w.T, err)
	invited := w.invite("m5", InviteOptions{Settings: Settings{Group: new("east")}})
	same("a new machine", named(preview, func(p *PersonMachine) { p.Machine, p.User = "m5", "root" }), invited.Access)
}

func named(c AccessChange, set func(*PersonMachine)) AccessChange {
	for _, list := range [][]PersonMachine{c.Now, c.Gained} {
		for i := range list {
			set(&list[i])
		}
	}
	return c
}

func TestWhatMembersSee(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		in := InviteOptions{Settings: Settings{Group: new("east"), Note: new("机房 3 楼"), Until: new("2027-03-31")}}
		w.pending("waiting", 9)
		for i, name := range []string{"mine", "hidden", "gone"} {
			r, err := w.enroll(w.invite(name, in).Code, byte(i+1))
			check(t, err)
			_, err = w.ops.Confirm(w.ctx, w.alice, name, r.CheckCode)
			check(t, err)
		}
		w.invite("invited", InviteOptions{})
		bob := w.person("bob", 101, AccessEdit{AddMachines: []string{"mine", "waiting", "invited", "gone"}})
		_, err := w.ops.Revoke(w.ctx, w.alice, "gone")
		check(t, err)
		w.connect(w.machine("mine").ID, hub.StateOnline, hub.Login{PersonID: w.alice, Person: "alice"}, hub.Login{PersonID: bob, Person: "bob"})
		w.connect(w.machine("hidden").ID, hub.StateOnline, hub.Login{PersonID: w.alice, Person: "alice"})

		one := func(m Machine) {
			t.Helper()
			if m.Name != "mine" || m.Group != "east" || m.ExpiresAt == nil || m.State != StateOnline || len(m.Logins) != 1 || m.Logins[0].Person != "bob" {
				t.Errorf("%+v", m)
			}
			if m.Note+m.Hostname+m.OS+m.Arch+m.IP+m.EnrolledIP+m.Address != "" || m.AlertAfter != nil || m.EnrolledAt != nil {
				t.Errorf("bob sees too much: %+v", m)
			}
		}
		for _, all := range []bool{true, false} {
			machines := must(w.ops.Machines(w.ctx, bob, all))
			if len(machines) != 1 {
				t.Fatalf("bob sees %+v", machines)
			}
			one(machines[0])
		}
		one(must(w.ops.Machine(w.ctx, bob, "MINE.hop")))
		one(must(w.ops.MachineByID(w.ctx, bob, w.machine("mine").ID)))
		one(must(w.ops.Check(w.ctx, bob, "mine")))
		if lines := must(w.ops.KnownHosts(w.ctx, bob)); len(lines) != 1 || !strings.HasPrefix(lines[0], "mine.hop ") {
			t.Errorf("known hosts: %q", lines)
		}
		// Whether it is there makes no difference.
		for _, name := range []string{"hidden", "waiting", "invited", "gone", "nothing"} {
			_, showing := w.ops.Machine(w.ctx, bob, name)
			_, checking := w.ops.Check(w.ctx, bob, name)
			want := NotFoundError{Machine: name, Member: true}
			for _, err := range []error{showing, checking} {
				var got *NotFoundError
				if !errors.As(err, &got) || *got != want || err.Error() != "没有叫 "+name+" 的机器，或者没有开放给你" {
					t.Errorf("%s: %v", name, err)
				}
			}
		}
		for _, id := range []int64{w.machine("hidden").ID, w.machine("gone").ID, 999} {
			if m, err := w.ops.MachineByID(w.ctx, bob, id); !errors.Is(err, store.ErrNotFound) || m.Name != "" {
				t.Errorf("machine %d: %+v, %v", id, m, err)
			}
		}
	})
}

func TestMembersAreRefusedEverythingElse(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.active("mine", 1)
		w.pending("waiting", 2)
		bob := w.person("bob", 101, AccessEdit{AddMachines: []string{"mine", "waiting"}})
		gone := w.person("gone", 102, asAdmin)
		w.connect(w.machine("mine").ID, hub.StateOnline, hub.Login{PersonID: w.alice, Person: "alice"})
		_, err := w.ops.RemovePerson(w.ctx, w.alice, "gone")
		check(t, err)
		before, dropped := w.kinds(), len(w.live.dropped)
		ctx, o := w.ctx, w.ops
		for who, by := range map[string]int64{"bob": bob, "somebody who was removed": gone} {
			for _, name := range []string{"mine", "waiting", "nothing", "a b"} {
				for what, try := range map[string]func() error{
					"Invite":        func() error { _, err := o.Invite(ctx, by, name, InviteOptions{}); return err },
					"Confirm":       func() error { _, err := o.Confirm(ctx, by, name, "x"); return err },
					"Refuse":        func() error { _, err := o.Refuse(ctx, by, name); return err },
					"Revoke":        func() error { _, err := o.Revoke(ctx, by, name); return err },
					"Update":        func() error { _, _, err := o.Update(ctx, by, name, Settings{Note: new("x")}); return err },
					"Kick":          func() error { _, err := o.Kick(ctx, by, name); return err },
					"AddPerson":     func() error { _, err := o.AddPerson(ctx, by, name, nil, asAdmin); return err },
					"RemovePerson":  func() error { _, err := o.RemovePerson(ctx, by, name); return err },
					"EditAccess":    func() error { _, err := o.EditAccess(ctx, by, name, asAdmin); return err },
					"PreviewAccess": func() error { _, err := o.PreviewAccess(ctx, by, name, asAdmin); return err },
					"PreviewGroup":  func() error { _, err := o.PreviewGroup(ctx, by, name, ""); return err },
					"People":        func() error { _, err := o.People(ctx, by); return err },
					"Keys":          func() error { _, err := o.Keys(ctx, by); return err },
					"KeysOf":        func() error { _, err := o.KeysOf(ctx, by, name); return err },
					"KeysFor":       func() error { _, err := o.KeysFor(ctx, by, name); return err },
					"Events":        func() error { _, err := o.Events(ctx, by, store.EventFilter{}); return err },
					"Timeline":      func() error { _, err := o.Timeline(ctx, by, nil, noon, noon); return err },
					"WhoMayLogin":   func() error { _, err := o.WhoMayLogin(ctx, by, 1); return err },
				} {
					if err := try(); !errors.Is(err, ErrNotAllowed) {
						t.Errorf("%s, %s %q: %v", who, what, name, err)
					}
				}
			}
		}
		if w.kinds() != before || len(w.live.dropped) != dropped {
			t.Errorf("something happened: %s, dropped %q", w.kinds(), w.live.dropped)
		}
		for what, err := range map[string]error{
			"Machines": func() error { _, err := o.Machines(ctx, gone, false); return err }(),
			"Machine":  func() error { _, err := o.Machine(ctx, gone, "mine"); return err }(),
			"KnownHosts": func() error {
				lines, err := o.KnownHosts(ctx, gone)
				return errors.Join(err, errors.New(strings.Join(lines, "")))
			}(),
		} {
			if err == nil || strings.Contains(err.Error(), "mine") {
				t.Errorf("%s for somebody who was removed: %v", what, err)
			}
		}
	})
}

// A machine gets the keys of those who may log in to it, when it enrolls and
// whenever it is repaired.
func TestMachinesGetOnlyTheKeysOfWhoMayLogin(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		in := w.invite("relay-1", InviteOptions{Settings: Settings{Group: new("east")}})
		w.person("of-group", 101, AccessEdit{AddGroups: []string{"east"}})
		w.person("of-machine", 102, AccessEdit{AddMachines: []string{"relay-1"}})
		w.person("other", 103, AccessEdit{})
		w.person("root", 104, asAdmin)
		want := []string{keyLine(100, "hop:alice"), keyLine(101, "hop:of-group"), keyLine(102, "hop:of-machine"), keyLine(104, "hop:root")}
		r, err := w.enroll(in.Code, 1)
		check(t, err)
		if !slices.Equal(r.LoginKeys, want) {
			t.Errorf("enrolling: %q", r.LoginKeys)
		}
		if got := must(w.ops.KeysFor(w.ctx, w.alice, "relay-1")); !slices.Equal(got, want) {
			t.Errorf("keys for the machine: %q", got)
		}
		if got := must(w.ops.KeysOf(w.ctx, w.alice, "other")); !slices.Equal(got, []string{keyLine(103, "hop:other")}) {
			t.Errorf("keys of one person: %q", got)
		}
		w.edit("of-group", AccessEdit{DropAll: true})
		repaired, err := w.ops.LoginKeys(w.ctx, testKey(1))
		check(t, err)
		if !slices.Equal(repaired.LoginKeys, slices.Delete(slices.Clone(want), 1, 2)) {
			t.Errorf("repairing: %q", repaired.LoginKeys)
		}
		var status *StatusError
		_, err = w.ops.Revoke(w.ctx, w.alice, "relay-1")
		check(t, err)
		if _, err := w.ops.KeysFor(w.ctx, w.alice, "relay-1"); !errors.As(err, &status) {
			t.Errorf("keys for a revoked machine: %v", err)
		}
		var missing *NotFoundError
		if _, err := w.ops.KeysOf(w.ctx, w.alice, "nobody"); !errors.As(err, &missing) {
			t.Errorf("keys of nobody: %v", err)
		}
	})
}

// If ending the logins fails after the change is saved, Run makes up for it.
func TestRunEndsWhatIsNotAllowed(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		m := w.active("mine", 1)
		bob := w.person("bob", 101, AccessEdit{AddMachines: []string{"mine"}})
		w.connect(m.ID, hub.StateOnline, hub.Login{PersonID: bob, Person: "bob"})
		w.run()
		time.Sleep(time.Minute)
		if len(w.machine("mine").Logins) != 1 {
			t.Error("an allowed login was ended")
		}
		must(w.store.EditAccess(w.ctx, bob, store.AccessEdit{DropAll: true}, 0, time.Now()))
		time.Sleep(maxWait)
		if len(w.machine("mine").Logins) != 0 {
			t.Error("the login goes on")
		}
	})
}
