package ops

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/store"
)

// AccessEdit is one change of what a person is and may log in to. It happens at
// once, so logins that stay allowed do not end in between.
type AccessEdit struct {
	Role         string // store.RoleAdmin, store.RoleMember or "" to leave it; for a new person "" is a member
	AddGroups    []string
	DropGroups   []string
	AddMachines  []string // names, as people type them
	DropMachines []string
	DropAll      bool
}

func (e AccessEdit) adds() bool  { return len(e.AddGroups)+len(e.AddMachines) > 0 }
func (e AccessEdit) drops() bool { return e.DropAll || len(e.DropGroups)+len(e.DropMachines) > 0 }

// AccessChange tells what a change did to who may log in where, and what is left
// to do on the machines, which hop cannot change by itself.
type AccessChange struct {
	// Now is how it is after the change: all the machines of the person whom the
	// change was about, or all the people of the machine.
	Now          []PersonMachine
	Gained, Lost []PersonMachine
	// Same is set if the person was all that before and had all that is granted.
	Same bool
	// Still is what was taken away and is allowed all the same, for another reason.
	Still []PersonMachine
	// Dropped has an entry for each login that was ended, or that would be.
	Dropped []PersonMachine
	// Install and Remove are commands to run on one's own computer, for the public
	// keys on the machines. They are empty if there is nothing to do, and in previews.
	Install, Remove string
	Unreachable     []string // machines in these commands that nobody can log in to now
}

// PersonMachine is a person who may log in to a machine. If there are several
// reasons, Via is the first of store.ViaAdmin, store.ViaGroup and store.ViaMachine.
type PersonMachine struct {
	Person   string
	Machine  string
	Via      string
	Group    string // of the machine
	User     string // to log in as
	Enrolled bool   // or else logging in works once it has enrolled
}

// IsAdmin tells administrators from members. Whoever is neither, because they have
// been removed, is ErrNotAllowed. It is asked anew for everything that somebody
// does: connections last for days, and roles change.
func (o *Ops) IsAdmin(ctx context.Context, by int64) (bool, error) {
	role, err := o.store.Role(ctx, by)
	if errors.Is(err, store.ErrNotFound) {
		return false, ErrNotAllowed
	}
	return role == store.RoleAdmin, err
}

// EditAccess changes what a person is and may log in to, and ends the logins that
// are not allowed any more.
func (o *Ops) EditAccess(ctx context.Context, by int64, person string, e AccessEdit) (AccessChange, error) {
	id, edit, err := o.readEdit(ctx, by, person, e)
	if err != nil {
		return AccessChange{}, err
	}
	changed, err := o.store.EditAccess(ctx, id, edit.AccessEdit, by, time.Now())
	if err != nil {
		// Perhaps somebody else was faster. Then reading it again says what is wrong.
		if _, _, now := o.readEdit(ctx, by, person, e); now != nil {
			err = now
		}
		return AccessChange{}, err
	}
	out := o.accessChange(changed)
	out.Same = edit.same
	if e.Role != "" { // that says it all: nobody asked about single grants
		out.Still = nil
	}
	if err := o.dropNotAllowed(&out, changed); err != nil {
		return out, err
	}
	about := changed.After
	if e.Role == "" {
		about = slices.DeleteFunc(slices.Clone(changed.After), func(a store.Access) bool { return !edit.adding(a) })
	}
	return out, o.keyCommands(ctx, &out, person, machineIDs(about), []string{person}, machineIDs(lost(changed)))
}

// PreviewAccess tells what EditAccess would do, or AddPerson if person is empty,
// and does nothing. Dropped are the logins that would end.
func (o *Ops) PreviewAccess(ctx context.Context, by int64, person string, e AccessEdit) (AccessChange, error) {
	id, edit, err := o.readEdit(ctx, by, person, e)
	if err != nil {
		return AccessChange{}, err
	}
	changed, err := o.store.PreviewAccess(ctx, id, edit.AccessEdit, by)
	if err != nil {
		return AccessChange{}, err
	}
	out := o.accessChange(changed)
	out.Same = edit.same
	if e.Role != "" {
		out.Still = nil
	}
	o.wouldDrop(&out, changed)
	return out, nil
}

// PreviewGroup tells what moving a machine to a group would do, or inviting one
// into it if machine is empty, and does nothing.
func (o *Ops) PreviewGroup(ctx context.Context, by int64, machine, group string) (AccessChange, error) {
	if err := o.store.RequireAdmin(ctx, by); err != nil {
		return AccessChange{}, err
	}
	if err := checkGroup(group); err != nil {
		return AccessChange{}, err
	}
	var id int64
	if machine != "" {
		m, err := o.find(ctx, machine, ActionUpdate, notRevoked...)
		if err != nil {
			return AccessChange{}, err
		}
		id = m.ID
	}
	changed, err := o.store.PreviewGroup(ctx, id, group, by)
	if err != nil {
		return AccessChange{}, err
	}
	out := o.accessChange(changed)
	o.wouldDrop(&out, changed)
	return out, nil
}

// edit is a store.AccessEdit that has been checked.
type edit struct {
	store.AccessEdit
	same bool
}

// adding tells whether somebody may log in because of what is added, new or not.
func (e edit) adding(a store.Access) bool {
	return a.Via == store.ViaGroup && slices.Contains(e.AddGroups, a.Group) || a.Via == store.ViaMachine && slices.Contains(e.AddMachines, a.MachineID)
}

// readEdit checks an edit and finds what it is about. person is empty for somebody
// who is not there yet; then the ID is 0.
func (o *Ops) readEdit(ctx context.Context, by int64, person string, e AccessEdit) (id int64, out edit, err error) {
	if err := o.store.RequireAdmin(ctx, by); err != nil {
		return 0, out, err
	}
	p := store.Person{Role: store.RoleMember}
	if person != "" {
		if p, err = o.person(ctx, person); err != nil {
			return 0, out, err
		}
	}
	if err := checkRole(p, by, e); err != nil {
		return 0, out, err
	}
	out.AccessEdit = store.AccessEdit{Role: e.Role, AddGroups: unique(e.AddGroups), DropGroups: unique(e.DropGroups), DropAll: e.DropAll}
	out.same = p.ID != 0 && (e.Role == "" || e.Role == p.Role) && !e.drops()
	if !e.adds() && !e.drops() {
		return p.ID, out, nil
	}
	machines, err := o.store.ListMachines(ctx, false)
	if err != nil {
		return 0, out, err
	}
	if e.Role != "" && e.Role != p.Role { // starts from nothing
		p.Groups, p.Machines = nil, nil
	}
	for _, g := range out.AddGroups {
		if slices.Contains(p.Groups, g) {
			continue
		}
		if groups := groupsOf(machines); !slices.Contains(groups, g) {
			return 0, out, &NoGroupError{g, groups}
		}
		out.same = false
	}
	for _, g := range out.DropGroups {
		if !slices.Contains(p.Groups, g) {
			return 0, out, &NotGrantedError{Person: p, Group: g}
		}
	}
	find := func(name string) (store.Machine, error) {
		name, err := names.ParseHost(name)
		if err != nil {
			return store.Machine{}, &InputError{FieldName, err}
		}
		if i := slices.IndexFunc(machines, func(m store.Machine) bool { return m.Name == name }); i >= 0 {
			return machines[i], nil
		}
		if _, err := o.store.MachineByName(ctx, name); err == nil {
			return store.Machine{}, &StatusError{ActionUpdate, name, store.StatusRevoked}
		}
		return store.Machine{}, &NotFoundError{Machine: name}
	}
	for _, name := range e.AddMachines {
		m, err := find(name)
		if err != nil {
			return 0, out, err
		}
		out.AddMachines = append(out.AddMachines, m.ID)
		out.same = out.same && slices.Contains(p.Machines, m.Name)
	}
	for _, name := range e.DropMachines {
		m, err := find(name)
		if err != nil {
			return 0, out, err
		}
		if !slices.Contains(p.Machines, m.Name) {
			return 0, out, &NotGrantedError{Person: p, Machine: m.Name, ViaGroup: viaGroup(p, m)}
		}
		out.DropMachines = append(out.DropMachines, m.ID)
	}
	if e.DropAll && len(p.Groups)+len(p.Machines) == 0 {
		return 0, out, &NotGrantedError{Person: p}
	}
	out.AddMachines, out.DropMachines = unique(out.AddMachines), unique(out.DropMachines)
	return p.ID, out, nil
}

// checkRole finds what does not fit together with the role that p has or gets.
func checkRole(p store.Person, by int64, e AccessEdit) error {
	switch {
	case e.Role != "" && e.Role != store.RoleAdmin && e.Role != store.RoleMember:
		return badInput(FieldRole, "只能是管理员或成员")
	case e.Role == store.RoleMember && p.ID == by && p.ID != 0:
		return ErrDemoteSelf
	case (e.Role == store.RoleAdmin || e.Role == "" && p.Role == store.RoleAdmin) && (e.adds() || e.drops()):
		return &AdminError{Person: p.Name, Drop: e.drops()}
	case e.Role == store.RoleMember && p.ID != 0 && p.Role == store.RoleMember && (e.adds() || e.drops()):
		return &MemberError{p.Name}
	}
	return nil
}

// viaGroup is the group that lets a member log in to m, or "". It is only for
// explaining a mistake.
func viaGroup(p store.Person, m store.Machine) string {
	if slices.Contains(p.Groups, m.Group) {
		return m.Group
	}
	return ""
}

// groupsOf sorts by name.
func groupsOf(machines []store.Machine) []string {
	var groups []string
	for _, m := range machines {
		if m.Group != "" {
			groups = append(groups, m.Group)
		}
	}
	slices.Sort(groups)
	return slices.Compact(groups)
}

// unique keeps the order.
func unique[T comparable](values []T) (out []T) {
	for _, v := range values {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func (o *Ops) person(ctx context.Context, name string) (store.Person, error) {
	p, err := o.store.PersonByName(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return p, &NotFoundError{Person: name}
	}
	return p, err
}

// login is a person on a machine, whatever the reason.
type login struct{ personID, machineID int64 }

func loginOf(a store.Access) login { return login{a.PersonID, a.MachineID} }

func logins(rows []store.Access) map[login]bool {
	out := map[login]bool{}
	for _, a := range rows {
		out[loginOf(a)] = true
	}
	return out
}

// missing are the rows about logins that others do not have.
func missing(rows, others []store.Access) []store.Access {
	there := logins(others)
	return slices.DeleteFunc(slices.Clone(rows), func(a store.Access) bool { return there[loginOf(a)] })
}

func lost(c store.AccessChange) []store.Access { return missing(c.Before, c.After) }

// accessChange fills in everything but what happens to connections and keys.
func (o *Ops) accessChange(c store.AccessChange) AccessChange {
	var still []store.Access
	for _, was := range c.Before {
		now := slices.DeleteFunc(slices.Clone(c.After), func(a store.Access) bool { return loginOf(a) != loginOf(was) })
		if !slices.ContainsFunc(now, func(a store.Access) bool { return a.Via == was.Via }) {
			still = append(still, now...)
		}
	}
	return AccessChange{
		Now: personMachines(c.After), Gained: personMachines(missing(c.After, c.Before)), Lost: personMachines(lost(c)), Still: personMachines(still),
	}
}

// personMachines makes one of the several rows that a login can have. The store
// sorts them by the reason.
func personMachines(rows []store.Access) (out []PersonMachine) {
	seen := map[login]bool{}
	for _, a := range rows {
		if !seen[loginOf(a)] {
			seen[loginOf(a)] = true
			out = append(out, personMachine(a))
		}
	}
	return out
}

func personMachine(a store.Access) PersonMachine {
	return PersonMachine{Person: a.Person, Machine: a.Machine, Via: a.Via, Group: a.Group, User: a.LoginUser, Enrolled: a.Status != store.StatusInvited}
}

// dropNotAllowed ends logins that a change has made not allowed.
func (o *Ops) dropNotAllowed(out *AccessChange, c store.AccessChange) error {
	dropped, err := o.live.DropNotAllowed()
	for _, d := range dropped {
		if i := slices.IndexFunc(c.Before, func(a store.Access) bool { return loginOf(a) == login{d.PersonID, d.MachineID} }); i >= 0 {
			out.Dropped = append(out.Dropped, personMachine(c.Before[i]))
		}
	}
	sortLogins(out.Dropped)
	return err
}

// wouldDrop finds the logins that dropNotAllowed would end.
func (o *Ops) wouldDrop(out *AccessChange, c store.AccessChange) {
	gone := lost(c)
	for _, id := range machineIDs(gone) {
		for _, l := range o.live.Status(id).Logins {
			if i := slices.IndexFunc(gone, func(a store.Access) bool { return loginOf(a) == login{l.PersonID, id} }); i >= 0 {
				out.Dropped = append(out.Dropped, personMachine(gone[i]))
			}
		}
	}
	sortLogins(out.Dropped)
}

func sortLogins(all []PersonMachine) {
	slices.SortFunc(all, func(a, b PersonMachine) int {
		return cmp.Or(strings.Compare(a.Machine, b.Machine), strings.Compare(a.Person, b.Person))
	})
}

func machineIDs(rows []store.Access) (ids []int64) {
	for _, a := range rows {
		ids = append(ids, a.MachineID)
	}
	return unique(ids)
}

// keyCommands fills in what to do on the machines: install the keys that ssh hop
// keys prints with the argument installOf, and remove those of the people. Machines
// that have not enrolled are left out: they get the right keys when they do.
func (o *Ops) keyCommands(ctx context.Context, out *AccessChange, installOf string, installOn []int64, removeOf []string, removeFrom []int64) error {
	all, err := o.store.ListMachines(ctx, false)
	if err != nil {
		return err
	}
	pick := func(ids []int64) ([]Machine, error) {
		return o.view(ctx, slices.DeleteFunc(slices.Clone(all), func(m store.Machine) bool {
			return m.EnrolledAt == nil || !slices.Contains(ids, m.ID)
		}))
	}
	install, err := pick(installOn)
	if err != nil {
		return err
	}
	remove, err := pick(removeFrom)
	if err != nil {
		return err
	}
	if len(install) > 0 {
		out.Install = InstallKeysCommand(installOf, install)
	}
	if len(remove) > 0 && len(removeOf) > 0 {
		out.Remove = RemoveKeysCommand(removeOf, remove)
	}
	for _, m := range append(install, remove...) {
		if m.State != StateOnline {
			out.Unreachable = append(out.Unreachable, m.Name)
		}
	}
	slices.Sort(out.Unreachable)
	out.Unreachable = slices.Compact(out.Unreachable)
	return nil
}

// WhoMayLogin lists the people who may log in to a machine that is not revoked,
// and why.
func (o *Ops) WhoMayLogin(ctx context.Context, by, machineID int64) ([]PersonMachine, error) {
	if err := o.store.RequireAdmin(ctx, by); err != nil {
		return nil, err
	}
	rows, err := o.store.AccessTo(ctx, machineID)
	return personMachines(rows), err
}

// ToMachine is how the commands about keys name the people of one machine.
func ToMachine(name string) string { return "--machine " + name }
