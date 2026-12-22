package httpd

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
	"github.com/reorx/hop/internal/text"
)

// ---- What is ticked ----

// ticks are the boxes that are ticked in a form about what somebody is and may log
// in to.
type ticks struct {
	role     string
	groups   []string
	machines []single
}

// single is a machine that is granted by itself, with the group that it had when
// the page was made. Neither of the names has a space in it.
type single struct{ name, group string }

func (m single) String() string { return m.name + " " + m.group }

// ticksIn reads a form. Fields that begin with was_ are how it was when it was opened.
func ticksIn(r *http.Request, was string) (t ticks) {
	t.role, t.groups = r.PostFormValue(was+"role"), r.PostForm[was+"group"]
	for _, v := range r.PostForm[was+"machine"] {
		name, group, _ := strings.Cut(v, " ")
		t.machines = append(t.machines, single{name, group})
	}
	return t
}

func ticksOf(p store.Person, machines []ops.Machine) ticks {
	t := ticks{role: p.Role, groups: p.Groups}
	for _, m := range machines {
		if slices.Contains(p.Machines, m.Name) {
			t.machines = append(t.machines, single{m.Name, m.Group})
		}
	}
	return t
}

func (t ticks) has(name string) bool {
	return slices.ContainsFunc(t.machines, func(m single) bool { return m.name == name })
}

// counted are the machines that are not below a group that is ticked. The boxes of
// those cannot be used then, so browsers do not send them.
func (t ticks) counted(of []single) (out []string) {
	for _, m := range of {
		if m.group == "" || !slices.Contains(t.groups, m.group) {
			out = append(out, m.name)
		}
	}
	return out
}

func without(all, others []string) []string {
	return slices.DeleteFunc(slices.Clone(all), func(s string) bool { return slices.Contains(others, s) })
}

func with(all, others []string) []string {
	return slices.DeleteFunc(slices.Clone(all), func(s string) bool { return !slices.Contains(others, s) })
}

// errNowAdmin is somebody who has been made an administrator while what they may
// log in to as a member was being changed.
var errNowAdmin = errors.New("刚刚被改成了管理员，没有保存")

// since is what has to be done for a person so that everything is as it is ticked
// that was ticked differently before. The rest stays as it is now: somebody else may
// have changed it in the meantime.
func (t ticks) since(was ticks, p store.Person) (e ops.AccessEdit, err error) {
	if t.role == "" {
		t.role = was.role
	}
	if t.role == store.RoleAdmin {
		if was.role != store.RoleAdmin && p.Role != store.RoleAdmin {
			e.Role = store.RoleAdmin
		}
		return e, nil
	}
	is, before := t.counted(t.machines), t.counted(was.machines)
	e = ops.AccessEdit{AddGroups: without(t.groups, was.groups), DropGroups: without(was.groups, t.groups), AddMachines: without(is, before), DropMachines: without(before, is)}
	switch {
	case p.Role != store.RoleAdmin:
		e.AddGroups, e.DropGroups = without(e.AddGroups, p.Groups), with(e.DropGroups, p.Groups)
		e.AddMachines, e.DropMachines = without(e.AddMachines, p.Machines), with(e.DropMachines, p.Machines)
	case was.role == store.RoleAdmin:
		e = ops.AccessEdit{Role: t.role, AddGroups: t.groups, AddMachines: is}
	case !changesNothing(e):
		return ops.AccessEdit{}, errNowAdmin
	}
	return e, nil
}

func changesNothing(e ops.AccessEdit) bool {
	return e.Role == "" && len(e.AddGroups)+len(e.DropGroups)+len(e.AddMachines)+len(e.DropMachines) == 0
}

// forNew is what a new person gets.
func (t ticks) forNew() ops.AccessEdit {
	if t.role == store.RoleAdmin {
		return ops.AccessEdit{Role: t.role}
	}
	return ops.AccessEdit{AddGroups: t.groups, AddMachines: t.counted(t.machines)}
}

// ---- The boxes ----

// picker is the part of a form in which people choose what somebody is and may log
// in to.
type picker struct {
	Admin  bool
	Groups []pickGroup
	Loose  []pick // machines without a group
	None   bool   // there are no machines yet

	WasRole     string // or "" for a new person
	WasGroups   []string
	WasMachines []single
}

type pickGroup struct {
	Name     string
	On       bool
	Machines []pick
}

type pick struct {
	Name  string
	Value single
	On    bool // granted by itself
	Later bool // has not enrolled yet
}

func newPicker(machines []ops.Machine, was, now ticks) picker {
	p := picker{Admin: now.role == store.RoleAdmin, None: len(machines) == 0, WasRole: was.role, WasGroups: was.groups, WasMachines: was.machines}
	// Groups that are granted stay here even without machines, or else nobody could
	// take them away.
	all := slices.Concat(was.groups, now.groups)
	for _, m := range machines {
		if m.Group != "" {
			all = append(all, m.Group)
		}
	}
	slices.Sort(all)
	for _, g := range slices.Compact(all) {
		p.Groups = append(p.Groups, pickGroup{Name: g, On: slices.Contains(now.groups, g)})
	}
	for _, m := range machines {
		one := pick{Name: m.Name, Value: single{m.Name, m.Group}, On: now.has(m.Name), Later: m.State == ops.StateInvited}
		i := slices.IndexFunc(p.Groups, func(g pickGroup) bool { return g.Name == m.Group })
		if i < 0 {
			p.Loose = append(p.Loose, one)
			continue
		}
		if p.Groups[i].On { // the browser has not sent it
			one.On = one.On || was.has(m.Name)
		}
		p.Groups[i].Machines = append(p.Groups[i].Machines, one)
	}
	return p
}

// ---- What saving would do ----

// sum is what a form about access would come to.
type sum struct {
	Say        string
	More, Less string // machines, compared to now
	Cut        string // machines on which logins would end
	Closes     bool   // pages that are for administrators
	Commands   []string
	Problem    string // instead of all that
}

// Takes tells whether something is taken away, for the button.
func (s sum) Takes() bool { return s.Less != "" }

func (s *site) sumOfEdit(ctx context.Context, by int64, p store.Person, e ops.AccessEdit) (sum, error) {
	c, err := s.Ops.PreviewAccess(ctx, by, p.Name, e)
	if err != nil {
		return sum{}, err
	}
	role := p.Role
	if e.Role != "" {
		role = e.Role
	}
	out := sum{Say: text.WillLogIn("保存后", p.Name, role, c.Now), Less: text.Machines(machinesIn(c.Lost)), Cut: text.Machines(machinesIn(c.Dropped)),
		Closes: e.Role == store.RoleMember, Commands: commandsFor(p.Name, e)}
	if role == store.RoleMember {
		out.More = text.Machines(text.Enrolled(c.Gained))
	}
	return out, nil
}

func (s *site) sumOfNew(ctx context.Context, by int64, name string, e ops.AccessEdit) (sum, error) {
	c, err := s.Ops.PreviewAccess(ctx, by, "", e)
	if err != nil {
		return sum{}, err
	}
	if names.CheckPerson(name) != nil {
		name = "名字"
	}
	role := store.RoleMember
	if e.Role != "" {
		role = e.Role
	}
	return sum{Say: text.WillLogIn("加入后", name, role, c.Now), Commands: []string{"ssh hop person add " + name + flagsFor(e) + " < 公钥文件"}}, nil
}

// machinesIn are the names of the machines in l, each once.
func machinesIn(l []ops.PersonMachine) (out []string) {
	for _, one := range l {
		if !slices.Contains(out, one.Machine) {
			out = append(out, one.Machine)
		}
	}
	return out
}

// commandsFor are what one would type for the same change.
func commandsFor(person string, e ops.AccessEdit) (lines []string) {
	added := flagsFor(e)
	switch {
	case e.Role != "":
		return []string{"ssh hop person set " + person + added}
	case added != "":
		lines = append(lines, "ssh hop grant "+person+added)
	}
	if dropped := options("group", e.DropGroups...) + options("machine", e.DropMachines...); dropped != "" {
		lines = append(lines, "ssh hop ungrant "+person+dropped)
	}
	return lines
}

func flagsFor(e ops.AccessEdit) string {
	role := ""
	if e.Role != "" {
		role = " --" + e.Role
	}
	return role + options("group", e.AddGroups...) + options("machine", e.AddMachines...)
}

// options are for the command line of ssh hop. Those without a value are left out.
func options(name string, values ...string) (out string) {
	for _, v := range values {
		if v != "" {
			out += " --" + name + " " + shellWord(v)
		}
	}
	return out
}

var plainWord = regexp.MustCompile(`^[\p{L}\p{N} _.,:@%+=/，。、：；（）-]*$`)

// shellWord quotes what a shell would take for something else. ssh loses these
// quotes, and hop needs none, so spaces can stay as they are.
func shellWord(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ---- The page ----

// accessForm is the page on which all that somebody may do is changed at once.
type accessForm struct {
	Name    string
	Picker  picker
	Sum     sum
	Problem string    // on top
	Error   string    // next to the button
	Keys    *keysLeft // for all machines that they may log in to now
}

func accessOf(person string) string { return address("/people/access", "name", person) }

// subject finds the person whose access is to be changed, or answers that this is
// not possible.
func (s *site) subject(w http.ResponseWriter, r *http.Request, who ops.WebSession) (p store.Person, machines []ops.Machine, ok bool) {
	name := r.FormValue("name")
	people, err := s.Ops.People(r.Context(), who.PersonID)
	if err == nil {
		machines, err = s.Ops.Machines(r.Context(), who.PersonID, false)
	}
	if err != nil {
		s.fail(w, r, err)
		return p, nil, false
	}
	i := slices.IndexFunc(people, func(p store.Person) bool { return p.Name == name })
	switch {
	case i < 0:
		s.noPerson(w, r, who, name)
	case people[i].ID == who.PersonID:
		s.showPeople(w, r, who, http.StatusUnprocessableEntity, func(c *crew) { c.Problem = ops.ErrDemoteSelf.Error() + "。" })
	default:
		return people[i], machines, true
	}
	return p, nil, false
}

func (s *site) access(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	p, machines, ok := s.subject(w, r, who)
	if !ok {
		return
	}
	now := ticksOf(p, machines)
	s.showAccess(w, r, who, http.StatusOK, p, machines, now, now, accessForm{})
}

// showAccess shows the form with what is ticked, and with what form says is wrong.
func (s *site) showAccess(w http.ResponseWriter, r *http.Request, who ops.WebSession, code int, p store.Person, machines []ops.Machine, was, now ticks, form accessForm) {
	form.Name, form.Picker = p.Name, newPicker(machines, was, now)
	all, err := s.Ops.PreviewAccess(r.Context(), who.PersonID, p.Name, ops.AccessEdit{})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reach := text.Enrolled(all.Now)
	if in := slices.DeleteFunc(slices.Clone(machines), func(m ops.Machine) bool { return !slices.Contains(reach, m.Name) }); len(in) > 0 {
		form.Keys = keysFor(p.Name, in)
	}
	e, err := now.since(was, p)
	if err == nil {
		form.Sum, err = s.sumOfEdit(r.Context(), who.PersonID, p, e)
	}
	if err != nil { // then there is nothing to say about what is ticked
		form.Sum = sum{Problem: why(err)}
	}
	s.show(w, r, code, "access", frame{Title: p.Name + " 的权限", Address: accessOf(p.Name), Who: who, Section: "people"}, form)
}

// keysFor is the command that installs keys on machines, for when it was forgotten.
func keysFor(of string, machines []ops.Machine) *keysLeft {
	var away []string
	for _, m := range machines {
		if m.State != ops.StateOnline {
			away = append(away, m.Name)
		}
	}
	return &keysLeft{Install: ops.InstallKeysCommand(of, machines), Unreachable: text.Machines(away)}
}

func (s *site) previewAccess(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	people, err := s.Ops.People(r.Context(), who.PersonID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name := r.PostFormValue("name")
	i := slices.IndexFunc(people, func(p store.Person) bool { return p.Name == name })
	if i < 0 {
		s.effects(w, r, "sum-effects", sum{Problem: "没有这个人，可能刚刚被移除了。"})
		return
	}
	e, err := ticksIn(r, "").since(ticksIn(r, "was_"), people[i])
	if err != nil {
		s.effects(w, r, "sum-effects", sum{Problem: name + " " + err.Error() + "。"})
		return
	}
	s.showSum(w, r, func() (sum, error) { return s.sumOfEdit(r.Context(), who.PersonID, people[i], e) })
}

func (s *site) previewPerson(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	s.showSum(w, r, func() (sum, error) {
		return s.sumOfNew(r.Context(), who.PersonID, entered(r, "name"), ticksIn(r, "").forNew())
	})
}

func (s *site) showSum(w http.ResponseWriter, r *http.Request, find func() (sum, error)) {
	out, err := find()
	if err != nil && !understood(err) {
		s.fail(w, r, err)
		return
	}
	if err != nil {
		out = sum{Problem: why(err)}
	}
	s.effects(w, r, "sum-effects", out)
}

func (s *site) saveAccess(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	p, machines, ok := s.subject(w, r, who)
	if !ok {
		return
	}
	was, now := ticksIn(r, "was_"), ticksIn(r, "")
	e, err := now.since(was, p)
	if err != nil { // what is ticked makes no sense any more
		is := ticksOf(p, machines)
		s.showAccess(w, r, who, http.StatusUnprocessableEntity, p, machines, is, is, accessForm{Problem: p.Name + " " + err.Error() + "。下面是现在的情况。"})
		return
	}
	do := s.Ops.EditAccess
	if changesNothing(e) {
		do = s.Ops.PreviewAccess
	}
	c, err := do(r.Context(), who.PersonID, p.Name, e)
	if err == nil {
		s.showResult(w, r, who, savedAccess(p, e, c))
		return
	}
	if errors.Is(err, ops.ErrNotAllowed) {
		s.forbidden(w, r, who)
		return
	}
	code := http.StatusUnprocessableEntity
	if !understood(err) {
		code = http.StatusInternalServerError
		slog.Error("cannot change what somebody may do from the web page", "person", who.Person, "error", err)
	}
	s.showAccess(w, r, who, code, p, machines, was, now, accessForm{Error: why(err)})
}

func savedAccess(p store.Person, e ops.AccessEdit, c ops.AccessChange) *result {
	role := p.Role
	if e.Role != "" {
		role = e.Role
	}
	out := &result{Title: "已保存 " + p.Name + " 的权限", Say: []string{text.CanLogIn(p.Name, role, c.Now)}, Keys: keysAfter(c, []string{p.Name}, []string{p.Name})}
	if changesNothing(e) {
		out.Title = p.Name + " 的权限没有改动"
		return out
	}
	if gone := text.Enrolled(c.Lost); len(gone) > 0 {
		out.Say = append(out.Say, p.Name+" 不能再登录 "+text.Machines(gone)+"。"+dropped(c))
		out.Keys.On = " " + text.Machines(gone) + " "
	}
	if e.Role == store.RoleAdmin || len(e.AddGroups) > 0 {
		out.Keys.Later = text.LaterMachines(role, e.AddGroups, c.Install != "")
	}
	return out
}

// understood tells whether an error says what is wrong with what was ticked.
func understood(err error) bool {
	var input *ops.InputError
	var group *ops.NoGroupError
	var name *ops.NotFoundError
	var status *ops.StatusError
	var granted *ops.NotGrantedError
	var admin *ops.AdminError
	var member *ops.MemberError
	return errors.Is(err, errNowAdmin) || errors.As(err, &input) || errors.As(err, &group) || errors.As(err, &name) || errors.As(err, &status) || errors.As(err, &granted) ||
		errors.As(err, &admin) || errors.As(err, &member)
}

func why(err error) string {
	if understood(err) {
		return err.Error() + "。"
	}
	return broken
}

// ---- What another group would change ----

// groupEffect is what the group in a form changes about who may log in.
type groupEffect struct {
	Who          string // of a new machine: everybody
	When         string
	Gains, Loses string
	Cut          bool // logins would end
}

func (s *site) effectOnNew(ctx context.Context, by int64, group string) (*groupEffect, error) {
	c, err := s.Ops.PreviewGroup(ctx, by, "", group)
	return &groupEffect{Who: strings.Join(text.WhoMayLogIn(c.Now), "，")}, err
}

// effectOn is nil if the machine is in that group.
func (s *site) effectOn(ctx context.Context, by int64, m ops.Machine, group string) (*groupEffect, error) {
	if group == m.Group {
		return nil, nil
	}
	c, err := s.Ops.PreviewGroup(ctx, by, m.Name, group)
	when := "保存后"
	if !m.Active() {
		when = "接入后"
	}
	return &groupEffect{When: when, Gains: strings.Join(text.People(c.Gained), "、"), Loses: strings.Join(text.People(c.Lost), "、"), Cut: len(c.Dropped) > 0}, err
}

// orNothing leaves out what cannot be said about a group whose name is no good.
// The form says so when it is saved.
func orNothing(e *groupEffect, err error) (*groupEffect, error) {
	var bad *ops.InputError
	if errors.As(err, &bad) {
		return nil, nil
	}
	return e, err
}

// ---- What each person may log in to ----

// reach is a group or a machine that somebody may log in to.
type reach struct{ What, Which string }

func reachOf(p store.Person, machines []ops.Machine) (out []reach) {
	for _, g := range p.Groups {
		var there, later []string
		for _, m := range machines {
			switch {
			case m.Group != g:
			case m.State == ops.StateInvited:
				later = append(later, m.Name)
			default:
				there = append(there, m.Name)
			}
		}
		one := reach{"分组 " + g, "现在没有机器"}
		switch {
		case len(there) > 0:
			one.Which = text.Machines(there)
		case len(later) > 0:
			one.Which = text.Machines(later) + "，还没接入"
		}
		out = append(out, one)
	}
	for _, name := range p.Machines {
		one := reach{name, "单独开放"}
		if slices.ContainsFunc(machines, func(m ops.Machine) bool { return m.Name == name && m.State == ops.StateInvited }) {
			one.Which += "，还没接入"
		}
		out = append(out, one)
	}
	return out
}

// whoLine is the people who may log in to a machine for the same reason.
type whoLine struct {
	People []whoName
	Why    string
}

type whoName struct{ Name, Href string } // administrators have no page where that is changed

func whoLines(all []ops.PersonMachine) (out []whoLine) {
	for _, via := range []string{store.ViaAdmin, store.ViaGroup, store.ViaMachine} {
		var line whoLine
		for _, l := range all {
			if l.Via != via {
				continue
			}
			one := whoName{Name: l.Person}
			if via != store.ViaAdmin {
				one.Href = accessOf(l.Person)
			}
			line.People, line.Why = append(line.People, one), text.Via(l)
		}
		if len(line.People) > 0 {
			out = append(out, line)
		}
	}
	return out
}

// grantedAlone are the people to whom a machine is granted by itself.
func (s *site) grantedAlone(ctx context.Context, by int64, m ops.Machine) (out []string, err error) {
	people, err := s.Ops.People(ctx, by)
	for _, p := range people {
		if slices.Contains(p.Machines, m.Name) {
			out = append(out, p.Name)
		}
	}
	return out, err
}
