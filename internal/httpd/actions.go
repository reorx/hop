package httpd

import (
	"cmp"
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
}

func (s *site) actions() map[string]action {
	return map[string]action{
		"invite": {do: s.inviteAgain}, "confirm": {do: s.confirm}, "refuse": {do: s.refuse}, "set": {do: s.set},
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
		s.noMachine(w, r, who)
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
	var more []string
	switch {
	case errors.Is(err, errOtherMachine), errors.As(err, &status), errors.Is(err, store.ErrNotFound):
		d.Problem, unexpected = err.Error()+"。", false
	case errors.As(err, &bad):
		d.Errors[bad.Field], unexpected = err.Error(), false
	case errors.As(err, &several):
		d.Errors, unexpected = several.inWords(), false
	case errors.Is(err, ops.ErrCodeMismatch):
		d.Errors[ops.FieldCode], unexpected = err.Error()+"。请对方重新看一遍屏幕；还是对不上，说明这不是要接入的机器，应该拒绝。", false
	case errors.Is(err, errNotRecorded):
		d.Errors[action] = errNotRecorded.Error()
	case action == "check" && d.Checked == "": // the button has gone
		d.Problem = broken
	default:
		d.Errors[action] = broken
	}
	if unexpected {
		code = http.StatusInternalServerError
		slog.Error("an action on the web page failed", "action", action, "machine", m.Name, "person", who.Person, "error", err)
	}
	if d.Problem == "" {
		more = d.reopen(action, r, f)
	}
	s.showMachine(w, r, who, code, f, d, more...)
}

// reopen brings back the question or the form that the action came from, with
// what was typed into it. It returns the state of the page for its address.
func (d *detail) reopen(action string, r *http.Request, f *fleet) (more []string) {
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
		d.Edit = editForm(d.Machine, f)
		d.Edit.typed(r)
		d.Edit.Errors = d.Errors
		return []string{"edit", "1"}
	}
	if d.Ask != "" {
		return []string{"ask", d.Ask}
	}
	return nil
}

// typed fills in the form as it was sent.
func (f *settingsForm) typed(r *http.Request) {
	f.Group, f.Until, f.Note = entered(r, "group"), entered(r, "until"), entered(r, "note")
}

func entered(r *http.Request, field string) string { return strings.TrimSpace(r.PostFormValue(field)) }

// ---- Machines ----

func (s *site) invite(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	form := &inviteForm{Name: entered(r, "name"), User: entered(r, "user")}
	form.typed(r)
	o := ops.InviteOptions{Settings: ops.Settings{Group: &form.Group, Until: &form.Until, Note: &form.Note}}
	o.User = new(cmp.Or(form.User, "root"))
	form.Errors = mistakes(o.Mistakes(form.Name)).inWords()
	if form.Name == "" {
		form.Errors[ops.FieldName] = "请填一个名字"
	}
	f, err := s.fleet(r.Context(), who)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if m, ok := f.find(hostName(form.Name)); ok && !isRevoked(m) {
		form.Errors[ops.FieldName] = nameTaken(&ops.StatusError{Action: ops.ActionInvite, Machine: m.Name, Status: m.Status})
	}
	if len(form.Errors) > 0 {
		s.showNew(w, r, who, http.StatusUnprocessableEntity, f, form)
		return
	}
	in, err := s.Ops.Invite(r.Context(), who.PersonID, form.Name, o)
	if err == nil {
		s.showFresh(w, r, who, in, filter{})
		return
	}
	if errors.Is(err, ops.ErrNotAllowed) {
		s.forbidden(w, r, who)
		return
	}
	code := http.StatusUnprocessableEntity
	var status *ops.StatusError
	var bad *ops.InputError
	switch {
	case errors.As(err, &status):
		form.Errors[ops.FieldName] = nameTaken(status)
	case errors.As(err, &bad):
		form.Errors[bad.Field] = err.Error()
	default:
		code = http.StatusInternalServerError
		form.Errors["invite"] = broken
		slog.Error("cannot invite a machine from the web page", "person", who.Person, "error", err)
	}
	s.showNew(w, r, who, code, f, form)
}

// nameTaken is why there cannot be a new machine of that name. On the command
// line, a new invitation replaces the earlier one on purpose. Here it is more
// likely that somebody forgot about it.
func nameTaken(by *ops.StatusError) string {
	if by.Status == store.StatusInvited {
		return by.Machine + " 已经有一条接入命令，要换一条就打开它重新生成"
	}
	return by.Error() + "，换一个名字"
}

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
	s.showFresh(w, r, who, in, filterOf(r))
	return nil
}

// showFresh answers with the invite command right away instead of leading to the
// page of the machine: hop does not keep the command and could not show it there.
func (s *site) showFresh(w http.ResponseWriter, r *http.Request, who ops.WebSession, in ops.Invitation, by filter) {
	fresh := &freshCommand{Command: in.Command, Letter: letter(in.Command)}
	f, err := s.fleet(r.Context(), who)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.detail(r.Context(), who, f, in.Machine, by)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d.Fresh = fresh
	s.showMachine(w, r, who, http.StatusOK, f, d)
}

// letter is what to send to whoever is at the machine.
func letter(command string) string {
	return fmt.Sprintf(`请在要接入的机器上，用 root 执行下面这条命令：

%s

执行完，屏幕上会显示一个 16 位的核对码，请把它发给我。
这条命令 24 小时内有效，只能用一次。`, command)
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

// set only touches what was changed on this page: somebody else may have changed
// the rest since it was opened.
func (s *site) set(w http.ResponseWriter, r *http.Request, who ops.WebSession, m ops.Machine) error {
	changed := func(field string) *string {
		// Browsers take line breaks out of what is in an input.
		was := strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "").Replace(r.PostFormValue("was_" + field)))
		if now := entered(r, field); now != was {
			return &now
		}
		return nil
	}
	settings := ops.Settings{Group: changed("group"), Until: changed("until"), Note: changed("note")}
	if wrong := settings.Mistakes(); len(wrong) > 0 {
		return mistakes(wrong)
	}
	out, update, err := s.Ops.Update(r.Context(), who.PersonID, m.Name, settings)
	if err != nil {
		return err
	}
	if len(out.Access.Gained)+len(out.Access.Lost) > 0 {
		s.showMoved(w, r, who, out)
		return nil
	}
	done := "saved"
	if update == (store.MachineUpdate{}) {
		done = "same"
	}
	seeOther(w, r, filterOf(r).to("/m/"+m.Name, "done", done))
	return nil
}

// showMoved tells who can log in to a machine now that it is in another group. It
// answers right away: the commands about keys are only known now.
func (s *site) showMoved(w http.ResponseWriter, r *http.Request, who ops.WebSession, m ops.ChangedMachine) {
	f, err := s.fleet(r.Context(), who)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.detail(r.Context(), who, f, m.Machine, filterOf(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	gained, lost := text.People(m.Access.Gained), text.People(m.Access.Lost)
	d.Result = &result{Title: "已保存", Keys: keysAfter(m.Access, gained, lost)}
	if len(gained) > 0 {
		d.Result.Say = append(d.Result.Say, strings.Join(gained, "、")+" 现在也能登录这台机器。")
	}
	if len(lost) > 0 {
		d.Result.Say = append(d.Result.Say, strings.Join(lost, "、")+" 不能再登录这台机器。"+dropped(m.Access))
	}
	s.showMachine(w, r, who, http.StatusOK, f, d)
}

func (s *site) check(w http.ResponseWriter, r *http.Request, who ops.WebSession, m ops.Machine) error {
	m, err := s.Ops.Check(r.Context(), who.PersonID, m.Name)
	if err != nil {
		return err
	}
	done := "checked"
	switch {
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
	form := personForm{Name: entered(r, "name"), Key: strings.TrimSpace(r.PostFormValue("key")), KeyFor: r.PostFormValue("key_for")}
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
		form.Errors[ops.FieldName] = "已经有 " + name + " 了。要加一把公钥，点名字旁边的“加公钥”"
	}
	// Whatever holds a private key must not come back in the page.
	for _, field := range []*string{&form.Key, &form.Name} {
		if ops.HasPrivateKey([]byte(*field)) {
			*field = ""
		}
	}
	if len(form.Errors) > 0 {
		s.showPersonForm(w, r, who, http.StatusUnprocessableEntity, form)
		return
	}
	added, err := s.Ops.AddPerson(r.Context(), who.PersonID, name, []byte(form.Key), ops.AccessEdit{})
	if err != nil && added.Person.ID == 0 {
		if errors.Is(err, ops.ErrNotAllowed) {
			s.forbidden(w, r, who)
			return
		}
		code := http.StatusUnprocessableEntity
		var bad *ops.InputError
		var used *ops.KeyInUseError
		switch {
		case errors.As(err, &bad):
			form.Errors[bad.Field] = err.Error()
		case errors.As(err, &used):
			form.Errors[ops.FieldKey] = err.Error()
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

func (s *site) added(a ops.AddedPerson) *result {
	name := a.Person.Name
	out := &result{Title: "已给 " + name + " 加上这把公钥", Keys: keysAfter(a.Access, []string{name}, nil)}
	if !a.New {
		out.Keys.Need = "机器上有了这把公钥，" + name + " 才能用它登录。"
		return out
	}
	out.Title = "已加入" + text.Role(a.Person.Role) + " " + name
	out.Say = []string{text.CanLogIn(name, a.Person.Role, a.Access.Now)}
	if len(a.Access.Now) == 0 {
		out.Grant = name
	}
	out.Address = s.origin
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
