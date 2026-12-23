package httpd

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
	"github.com/reorx/hop/internal/text"
)

// An action that worked leads to the page that shows the result, so that loading
// that page again does not repeat it. One that did not work answers with the
// page it came from and says there what is wrong.

func seeOther(w http.ResponseWriter, r *http.Request, address string) {
	http.Redirect(w, r, address, http.StatusSeeOther)
}

// action is something that can be done to a machine. Unless it is marked for
// members, only administrators can do it.
type action struct {
	// do answers by itself, or returns why it did not work.
	do     func(w http.ResponseWriter, r *http.Request, who ops.WebSession, m ops.Machine) error
	member bool
	// preview is like that of a page.
	preview func(w http.ResponseWriter, r *http.Request, who ops.WebSession, m ops.Machine)
}

func (s *site) actions() map[string]action {
	return map[string]action{
		"invite": {do: s.inviteAgain}, "confirm": {do: s.confirm}, "refuse": {do: s.refuse}, "set": {do: s.set, preview: s.previewSet},
		"check": {do: s.check, member: true}, "kick": {do: s.kick}, "revoke": {do: s.revoke},
	}
}

func (s *site) act(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	name := r.PathValue("action")
	a, ok := s.actions()[name]
	if !ok {
		s.notFound(w, r, who)
		return
	}
	s.perform(w, r, who, name, a)
}

// previewAct tells what an action would do, if it is one that can.
func (s *site) previewAct(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	a := s.actions()[r.PathValue("action")]
	m, err := s.Ops.Machine(r.Context(), who.PersonID, machineName(r))
	if a.preview == nil || who.Member || err != nil || s.sameMachine(r, m) != nil {
		noPreview(w)
		return
	}
	a.preview(w, r, who, m)
}

// perform refuses members before it looks at the machine: whether there is one is
// not for them to know.
func (s *site) perform(w http.ResponseWriter, r *http.Request, who ops.WebSession, name string, a action) {
	if who.Member && !a.member {
		s.forbidden(w, r, who)
		return
	}
	f, m, ok := s.lookUp(w, r, who)
	if !ok {
		return
	}
	err := s.sameMachine(r, m)
	if err == nil {
		err = a.do(w, r, who, m)
	}
	if err == nil {
		return
	}
	s.didNot(w, r, who, name, m, f, err)
}

// errOtherMachine is a page that was open for so long that its machine has been
// revoked and the name given to another one.
var errOtherMachine = errors.New("这个名字现在属于另一台机器，没有执行。下面是它现在的情况")

func (s *site) sameMachine(r *http.Request, m ops.Machine) error {
	if r.PostFormValue("id") != strconv.FormatInt(m.ID, 10) {
		return errOtherMachine
	}
	return nil
}

// didNot shows the machine as it is now, with the reason where people look for it.
func (s *site) didNot(w http.ResponseWriter, r *http.Request, who ops.WebSession, action string, m ops.Machine, before *fleet, err error) {
	if errors.Is(err, ops.ErrNotAllowed) {
		s.forbidden(w, r, who)
		return
	}
	code, unexpected := http.StatusUnprocessableEntity, true
	f, readErr := s.fleet(r.Context(), who)
	if readErr != nil { // then what was read a moment ago has to do
		f = before
	}
	now, ok := f.byID(m.ID)
	if !ok { // a member cannot log in to it any more
		s.noMachine(w, r, who, f)
		return
	}
	m = now
	d, readErr := s.detail(r.Context(), who, f, m, filterOf(r))
	if readErr != nil {
		s.fail(w, r, errors.Join(err, readErr))
		return
	}
	var status *ops.StatusError
	var bad *ops.InputError
	var several mistakes
	var probe *ops.ProbeError
	var noAddress *ops.NoAddressError
	var more []string
	switch {
	case errors.Is(err, errOtherMachine), errors.As(err, &status), errors.As(err, &noAddress), errors.Is(err, store.ErrNotFound):
		d.Problem, unexpected = err.Error()+"。", false
	case errors.As(err, &bad):
		d.Errors[bad.Field], unexpected = err.Error(), false
	case errors.As(err, &probe): // the keys are not in the form, so it is about the address in any case
		d.Errors[ops.FieldAddress], unexpected = err.Error()+"。", false
	case errors.As(err, &several):
		d.Errors, unexpected = several.inWords(), false
	case errors.Is(err, ops.ErrCodeMismatch):
		d.Errors[ops.FieldCode], unexpected = err.Error()+"。请对方重新看一遍屏幕；还是对不上，说明这不是要接入的机器，应该拒绝。", false
	case errors.Is(err, errNotRecorded):
		d.Errors[action] = errNotRecorded.Error()
	case action == "check" && !d.CanCheck(): // the button has gone
		d.Problem = broken
	default:
		d.Errors[action] = broken
	}
	if unexpected {
		code = http.StatusInternalServerError
		slog.Error("an action on the web page failed", "action", action, "machine", m.Name, "person", who.Person, "error", err)
	}
	if d.Problem == "" {
		more, readErr = s.reopen(d, action, r, who, f)
	}
	if readErr != nil {
		s.fail(w, r, errors.Join(err, readErr))
		return
	}
	s.showMachine(w, r, who, code, f, d, more...)
}

// reopen brings back the question or the form that the action came from, with
// what was typed into it. It returns the state of the page for its address. What
// another group would change is left out if it cannot be worked out: the page is
// about what went wrong.
func (s *site) reopen(d *detail, action string, r *http.Request, who ops.WebSession, f *fleet) (more []string, err error) {
	switch action {
	case "revoke", "refuse":
		d.Ask = action
	case "kick":
		if len(d.Machine.Logins) > 0 {
			d.Ask = action
		}
	case "confirm":
		d.Typed = r.PostFormValue("code")
	case "set":
		d.Edit = editForm(d.Machine, f, s.Ops.OfflineAfter())
		d.Edit.typed(r)
		d.Edit.Errors = d.Errors
		if effect, err := s.effectOn(r.Context(), who.PersonID, d.Machine, d.Edit.Group); err == nil {
			d.Edit.Effect = effect
		}
		return []string{"edit", "1"}, nil
	}
	if d.Ask != "" {
		return []string{"ask", d.Ask}, s.warnAboutGrants(r.Context(), who, d)
	}
	return nil, nil
}

func entered(r *http.Request, field string) string { return strings.TrimSpace(r.PostFormValue(field)) }

// ---- Machines ----

// mistakes is all that is wrong with a form, by field.
type mistakes map[string]error

func (mistakes) Error() string { return "the form cannot be used" }

func (m mistakes) inWords() map[string]string {
	out := map[string]string{}
	for field, err := range m {
		out[field] = err.Error()
	}
	return out
}

func (s *site) inviteAgain(w http.ResponseWriter, r *http.Request, who ops.WebSession, m ops.Machine) error {
	if m.State != ops.StateInvited { // a revoked one would come back with a new command
		return &ops.StatusError{Action: ops.ActionInvite, Machine: m.Name, Status: m.Status}
	}
	in, err := s.Ops.Invite(r.Context(), who.PersonID, m.Name, ops.InviteOptions{})
	if err != nil {
		return err
	}
	s.showDone(w, r, who, in.Machine, filterOf(r), fresh(in))
	return nil
}

func fresh(in ops.Invitation) func(*detail) {
	return func(d *detail) {
		d.Fresh = &freshCommand{Command: in.Command, Letter: letter(in.Command, in.Machine.LoginUser)}
	}
}

// letter is what to send to whoever is at the machine, which others will log in to as
// user.
func letter(command, user string) string {
	begin, end := "请用 "+user+" 登录要接入的机器，执行下面这条命令，不需要 root 权限：", ""
	if user == "root" {
		begin, end = "请在要接入的机器上，用 root 执行下面这条命令：", "\n没有 root 权限的话，用你自己的用户执行也行，按屏幕上的提示选。"
	}
	return fmt.Sprintf(`%s

%s

执行完，屏幕上会显示一个 16 位的核对码，请把它发给我。
这条命令 24 小时内有效，只能用一次。%s`, begin, command, end)
}

func (s *site) confirm(w http.ResponseWriter, r *http.Request, who ops.WebSession, m ops.Machine) error {
	code := entered(r, "code")
	if code == "" && m.State == ops.StatePending {
		return &ops.InputError{Field: ops.FieldCode, Err: errors.New("请填对方发来的核对码")}
	}
	if _, err := s.Ops.Confirm(r.Context(), who.PersonID, m.Name, code); err != nil {
		return err
	}
	seeOther(w, r, filterOf(r).to("/m/"+m.Name))
	return nil
}

func (s *site) refuse(w http.ResponseWriter, r *http.Request, who ops.WebSession, m ops.Machine) error {
	if _, err := s.Ops.Refuse(r.Context(), who.PersonID, m.Name); err != nil {
		return err
	}
	seeOther(w, r, filterOf(r).to("/m/"+m.Name))
	return nil
}

func (s *site) revoke(w http.ResponseWriter, r *http.Request, who ops.WebSession, m ops.Machine) error {
	if _, err := s.Ops.Revoke(r.Context(), who.PersonID, m.Name); err != nil {
		return err
	}
	seeOther(w, r, filterOf(r).to("/m/"+m.Name))
	return nil
}

func (s *site) check(w http.ResponseWriter, r *http.Request, who ops.WebSession, m ops.Machine) error {
	m, err := s.Ops.Check(r.Context(), who.PersonID, m.Name)
	if err != nil {
		return err
	}
	done := "checked"
	switch {
	case m.JustMissed():
		done = "missed"
	case m.State == ops.StateOffline && m.Direct():
		done = "unreachable"
	case m.State == ops.StateOffline:
		done = "offline"
	case m.TurnedAway() != "":
		done = "refused"
	case m.State != ops.StateOnline:
		done = "mute"
	}
	seeOther(w, r, filterOf(r).to("/m/"+m.Name, "done", done))
	return nil
}

// errNotRecorded is a success that left no record.
var errNotRecorded = errors.New("登录已经断开，但是 hop 内部出错了，这件事没有记下来。")

func (s *site) kick(w http.ResponseWriter, r *http.Request, who ops.WebSession, m ops.Machine) error {
	n, err := s.Ops.Kick(r.Context(), who.PersonID, m.Name)
	if err != nil && n > 0 {
		return errors.Join(errNotRecorded, err)
	}
	if err != nil {
		return err
	}
	done := []string{"done", "unkicked"}
	if n > 0 {
		done = []string{"done", "kicked", "n", strconv.Itoa(n)}
	}
	seeOther(w, r, filterOf(r).to("/m/"+m.Name, done...))
	return nil
}

// ---- People ----

func (s *site) addPerson(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	form := personForm{Name: entered(r, "name"), Key: strings.TrimSpace(r.PostFormValue("key")), KeyFor: r.PostFormValue("key_for"), ticks: ticksIn(r, "")}
	name := form.Name
	if form.KeyFor != "" {
		name = form.KeyFor
	}
	known, err := s.known(r.Context(), who, name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if form.KeyFor != "" && !known { // adding the key would bring them back
		s.noPerson(w, r, who, form.KeyFor)
		return
	}
	form.Errors = mistakes(ops.PersonMistakes(name, []byte(form.Key))).inWords()
	if form.Name == "" && form.KeyFor == "" {
		form.Errors[ops.FieldName] = "请填名字"
	}
	if form.Key == "" {
		form.Errors[ops.FieldKey] = "请粘贴公钥"
	}
	if known && form.KeyFor == "" {
		form.Errors[ops.FieldName] = personTaken(name)
	}
	forgetPrivateKeys(form.Errors, map[string]*string{ops.FieldKey: &form.Key, ops.FieldName: &form.Name})
	if len(form.Errors) > 0 {
		s.showPersonForm(w, r, who, http.StatusUnprocessableEntity, form)
		return
	}
	access := ops.AccessEdit{}
	if form.KeyFor == "" {
		access = form.ticks.forNew()
	}
	added, err := s.Ops.AddPerson(r.Context(), who.PersonID, name, []byte(form.Key), access)
	if err != nil && added.Person.ID == 0 {
		if errors.Is(err, ops.ErrNotAllowed) {
			s.forbidden(w, r, who)
			return
		}
		code := http.StatusUnprocessableEntity
		var bad *ops.InputError
		var used *ops.KeyInUseError
		var exists *ops.PersonExistsError
		switch {
		case errors.As(err, &bad):
			form.Errors[bad.Field] = err.Error()
		case errors.As(err, &used):
			form.Errors[ops.FieldKey] = err.Error()
		case errors.As(err, &exists): // since a moment ago
			form.Errors[ops.FieldName] = personTaken(name)
		case understood(err):
			form.Errors["add"] = why(err)
		default:
			code = http.StatusInternalServerError
			form.Errors["add"] = broken
			slog.Error("cannot add a person from the web page", "person", who.Person, "error", err)
		}
		s.showPersonForm(w, r, who, code, form)
		return
	}
	s.showResult(w, r, who, s.added(added))
}

func personTaken(name string) string {
	return "已经有 " + name + " 了。要加一把公钥，点名字旁边的“加公钥”"
}

func (s *site) added(a ops.AddedPerson) *result {
	name, role := a.Person.Name, a.Person.Role
	out := &result{Title: "已给 " + name + " 加上这把公钥", Keys: keysAfter(a.Access, []string{name}, nil)}
	if a.New {
		out.Title = "已加入" + text.Role(role) + " " + name
		out.Say = []string{text.CanLogIn(name, role, a.Access.Now)}
		out.Address, out.Person = s.origin, name
		out.Keys.Later = text.LaterMachines(role, a.Person.Groups, a.Access.Install != "")
		return out
	}
	out.Keys.Need = "机器上有了这把公钥，" + name + " 才能用它登录。"
	if len(a.Access.Now) == 0 && role == store.RoleMember {
		out.Say = []string{name + " 现在什么都登录不了，开放机器之后这把公钥才用得上。"}
	} else if a.Access.Install != "" {
		out.Keys.Later = "以后接入的、" + name + " 能登录的机器会自动装上，不用再执行。"
	}
	return out
}

func (s *site) removePerson(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	name := r.PostFormValue("name")
	removed, err := s.Ops.RemovePerson(r.Context(), who.PersonID, name)
	switch {
	case err == nil:
		s.showResult(w, r, who, &result{Title: "已移除 " + removed.Name, Keys: keysAfter(removed.Access, nil, []string{removed.Name}),
			Say: []string{removed.Name + " 不能再通过 hop 登录任何机器。" + dropped(removed.Access)}})
	case errors.Is(err, ops.ErrNotAllowed):
		s.forbidden(w, r, who)
	case errors.Is(err, store.ErrNotFound):
		s.noPerson(w, r, who, name)
	case errors.Is(err, ops.ErrRemoveSelf):
		s.showPeople(w, r, who, http.StatusUnprocessableEntity, func(c *crew) { c.Problem = err.Error() + "。" })
	default:
		slog.Error("cannot remove a person from the web page", "person", who.Person, "error", err)
		r.Form.Set("remove", name) // the question stays open
		s.showPeople(w, r, who, http.StatusInternalServerError, func(c *crew) {
			for i := range c.People {
				if c.People[i].Asking {
					c.People[i].Error = broken
				}
			}
		})
	}
}
