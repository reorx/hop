package httpd

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
	"github.com/reorx/hop/internal/text"
)

// The forms for a new machine, of which there are two kinds, and for what people
// decide about one that is there.

// settingsForm is what people decide about a machine. It has what they typed,
// even if it cannot be used.
type settingsForm struct {
	Group, Until, Note string
	WasGroup, WasUntil string // before anybody changed it
	WasNote            string
	Groups             []string
	Today              string
	Effect             *groupEffect
	Errors             map[string]string

	// Only of a machine that hop connects to.
	Address, WasAddress string

	AlertAfter, WasAlertAfter string
	Alerts                    []option // none if nobody is told about machines that are away
}

func editForm(m ops.Machine, f *fleet, offlineAfter time.Duration) *settingsForm {
	form := &settingsForm{Group: m.Group, Note: m.Note, WasGroup: m.Group, WasNote: m.Note, Groups: f.groups(), Today: today(f.now), Errors: map[string]string{}}
	if m.ExpiresAt != nil {
		form.Until = ops.LastDay(*m.ExpiresAt)
		form.WasUntil = form.Until
	}
	if m.Direct() {
		form.Address = ops.ShortAddress(m.Address)
		form.WasAddress = form.Address
	}
	form.AlertAfter = alertValue(m.AlertAfter)
	form.WasAlertAfter = form.AlertAfter
	form.Alerts = alertChoices(m.AlertAfter, offlineAfter)
	return form
}

// alertValue is the setting as ops.Settings takes it.
func alertValue(after *time.Duration) string {
	const day = 24 * time.Hour
	switch {
	case after == nil:
		return "default"
	case *after == 0:
		return "never"
	case *after%day == 0:
		return fmt.Sprintf("%dd", *after/day)
	case *after%time.Hour == 0:
		return fmt.Sprintf("%dh", *after/time.Hour)
	}
	return fmt.Sprintf("%dm", *after/time.Minute)
}

func alertChoices(now *time.Duration, usual time.Duration) (out []option) {
	if usual == 0 {
		return nil
	}
	add := func(after *time.Duration, label string) {
		value := alertValue(after)
		out = append(out, option{Value: value, Label: label, Chosen: value == alertValue(now)})
	}
	add(nil, text.Span(usual)+"（默认）")
	common := []time.Duration{time.Hour, 12 * time.Hour, 24 * time.Hour}
	for _, after := range common {
		if after != usual || now != nil && *now == after {
			add(&after, text.Span(after))
		}
	}
	if now != nil && *now != 0 && !slices.Contains(common, *now) { // set with ssh hop
		add(now, text.Span(*now))
	}
	return append(out, option{Value: "never", Label: "不通知", Chosen: now != nil && *now == 0})
}

func today(now time.Time) string { return now.In(time.Local).Format(time.DateOnly) }

// typed fills in the form as it was sent.
func (f *settingsForm) typed(r *http.Request) {
	f.Group, f.Until, f.Note, f.Address = entered(r, "group"), entered(r, "until"), entered(r, "note"), entered(r, "address")
	if after := entered(r, "alert_after"); after != "" {
		f.AlertAfter = after
		for i := range f.Alerts {
			f.Alerts[i].Chosen = f.Alerts[i].Value == after
		}
	}
}

// forgetPrivateKeys makes sure that none comes back in the page, wherever somebody
// has put it. The browser should not even have sent it.
func forgetPrivateKeys(errors map[string]string, fields map[string]*string) {
	for name, value := range fields {
		if ops.HasPrivateKey([]byte(*value)) {
			*value = ""
			if name != ops.FieldHostKey && name != ops.FieldKey { // which have a message of their own
				errors[name] = "这里收到的是私钥。hop 没有保存它。私钥不要给任何人"
			}
		}
	}
}

// ---- A new machine ----

// inviteForm is for a new machine: one that connects to hop, or a Direct one.
type inviteForm struct {
	settingsForm
	Name, User string
	Direct     bool
	HostKey    string

	Do, Cancel       string
	Dialing, Reached string // the addresses of the two kinds
	Fetch            string // the command that gets the host keys
	Line             string // the command that does the same
}

func (s *site) newMachine(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	f, err := s.fleet(r.Context(), who)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	q := r.URL.Query()
	form := &inviteForm{Direct: q.Get("how") == "direct"}
	again := []string{}
	if name := q.Get("name"); name != "" {
		again = []string{"name", name}
		form.Name = name
		if m, ok := f.find(name); ok {
			form.Group, form.Note, form.Address = m.Group, m.Note, ops.ShortAddress(m.Address)
			if m.LoginUser != "root" {
				form.User = m.LoginUser
			}
		}
	}
	s.showNew(w, r, who, http.StatusOK, f, form, again...)
}

func (s *site) showNew(w http.ResponseWriter, r *http.Request, who ops.WebSession, code int, f *fleet, form *inviteForm, more ...string) {
	var err error
	if form.Effect, err = orNothing(s.effectOnNew(r.Context(), who.PersonID, form.Group)); err != nil {
		s.fail(w, r, err)
		return
	}
	by := filterOf(r)
	form.Dialing, form.Reached = by.to("/new", more...), by.to("/new", append(slices.Clone(more), "how", "direct")...)
	form.Cancel, form.Groups, form.Today = by.to("/"), f.groups(), today(f.now)
	form.commands()
	here := form.Dialing
	form.Do = by.to("/new")
	if form.Direct {
		here, form.Do = form.Reached, by.to("/add")
	}
	s.showConsole(w, r, who, code, "接入新机器", here, console{Empty: len(f.machines) == 0, Open: true, List: f.list(by), Form: form})
}

// commands fills in the commands for what is in the form.
func (f *inviteForm) commands() {
	name := cmp.Or(hostName(f.Name), "名字")
	rest := options("group", f.Group) + options("until", f.Until)
	note := options("note", f.Note) // takes the rest of the line, so it comes last
	if !f.Direct {
		if f.User != "root" {
			rest += options("user", f.User)
		}
		f.Line = "ssh hop invite " + name + rest + note
		return
	}
	// Until the user and the address are complete, there are others in their place.
	user, at := "root", "地址"
	wrong := ops.InviteOptions{Settings: ops.Settings{Address: &f.Address}, User: &f.User}.Mistakes("x")
	if wrong[ops.FieldUser] == nil {
		user = f.User
	}
	if wrong[ops.FieldAddress] == nil {
		at = strings.ToLower(f.Address)
	}
	f.Fetch, f.Line = ops.HostKeysCommand(user, at), ops.AddCommand(name, user, at)+rest+note
}

func newFormIn(r *http.Request, direct bool) *inviteForm {
	form := &inviteForm{Name: entered(r, "name"), User: entered(r, "user"), Direct: direct}
	form.typed(r)
	if direct {
		form.HostKey = strings.TrimSpace(r.PostFormValue("host_key"))
	}
	return form
}

func (f *inviteForm) options() ops.InviteOptions {
	o := ops.InviteOptions{Settings: ops.Settings{Group: &f.Group, Until: &f.Until, Note: &f.Note}}
	o.User = new(cmp.Or(f.User, "root"))
	return o
}

// previewNew tells who could log in, and what one would type. It does not look at
// the host keys, nor for the machine.
func (s *site) previewNew(direct bool) func(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	return func(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
		form := newFormIn(r, direct)
		var err error
		if form.Effect, err = orNothing(s.effectOnNew(r.Context(), who.PersonID, form.Group)); err != nil {
			s.fail(w, r, err)
			return
		}
		form.commands()
		s.effects(w, r, "new-effects", form)
	}
}

func (s *site) invite(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	form := newFormIn(r, false)
	form.Errors = mistakes(form.options().Mistakes(form.Name)).inWords()
	f, ok := s.checkNew(w, r, who, form, ops.ActionInvite)
	if !ok {
		return
	}
	in, err := s.Ops.Invite(r.Context(), who.PersonID, form.Name, form.options())
	if err != nil {
		s.notNew(w, r, who, f, form, err)
		return
	}
	s.showDone(w, r, who, in.Machine, filter{}, fresh(in))
}

// addDirect connects to the machine first, which takes a moment, and adds it if it
// is the right one.
func (s *site) addDirect(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	form := newFormIn(r, true)
	form.Errors = mistakes(ops.DirectMistakes(form.Name, form.Address, []byte(form.HostKey), form.options())).inWords()
	if form.Address == "" {
		form.Errors[ops.FieldAddress] = "请填 hop 要连接的地址"
	}
	if form.HostKey == "" {
		form.Errors[ops.FieldHostKey] = "请粘贴主机公钥。没有它，hop 不能确认连到的是不是这台机器"
	}
	f, ok := s.checkNew(w, r, who, form, ops.ActionAdd)
	if !ok {
		return
	}
	m, err := s.Ops.AddDirect(r.Context(), who.PersonID, form.Name, form.Address, []byte(form.HostKey), form.options())
	if err != nil {
		s.notNew(w, r, who, f, form, err)
		return
	}
	can := "能登录它的："
	if m.State == ops.StateOnline {
		can = "现在能以 " + m.LoginUser + " 登录的："
	}
	done := &result{Title: "已加入 " + m.Name, Keys: keysAfter(m.Access, text.People(m.Access.Now), nil)}
	done.Say = []string{text.Added(m.Machine, time.Now()) + can + strings.Join(text.WhoMayLogIn(m.Access.Now), "，") + "。"}
	s.showDone(w, r, who, m.Machine, filter{}, func(d *detail) { d.Result = done })
}

// checkNew adds what is wrong with the name, and answers if anything is wrong.
func (s *site) checkNew(w http.ResponseWriter, r *http.Request, who ops.WebSession, form *inviteForm, action string) (*fleet, bool) {
	if form.Name == "" {
		form.Errors[ops.FieldName] = "请填一个名字"
	}
	f, err := s.fleet(r.Context(), who)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	if m, ok := f.find(hostName(form.Name)); ok && !isRevoked(m) {
		form.Errors[ops.FieldName] = nameTaken(&ops.StatusError{Action: action, Machine: m.Name, Status: m.Status})
	}
	forgetPrivateKeys(form.Errors, map[string]*string{ops.FieldName: &form.Name, ops.FieldUser: &form.User, ops.FieldGroup: &form.Group, ops.FieldUntil: &form.Until,
		ops.FieldNote: &form.Note, ops.FieldAddress: &form.Address, ops.FieldHostKey: &form.HostKey})
	if len(form.Errors) > 0 {
		s.showNew(w, r, who, http.StatusUnprocessableEntity, f, form)
		return nil, false
	}
	return f, true
}

// notNew shows the form again with the reason why there is no new machine.
func (s *site) notNew(w http.ResponseWriter, r *http.Request, who ops.WebSession, f *fleet, form *inviteForm, err error) {
	if errors.Is(err, ops.ErrNotAllowed) {
		s.forbidden(w, r, who)
		return
	}
	code := http.StatusUnprocessableEntity
	var status *ops.StatusError
	var bad *ops.InputError
	var probe *ops.ProbeError
	switch {
	case errors.As(err, &status):
		form.Errors[ops.FieldName] = nameTaken(status)
	case errors.As(err, &bad):
		form.Errors[bad.Field] = err.Error()
	case errors.As(err, &probe):
		form.Errors[probe.Field()] = err.Error() + "。"
	default:
		code = http.StatusInternalServerError
		form.Errors["new"] = broken
		slog.Error("cannot add a machine from the web page", "person", who.Person, "error", err)
	}
	s.showNew(w, r, who, code, f, form)
}

// nameTaken is why there cannot be a new machine of that name. On the command
// line, a new invitation replaces the earlier one on purpose. Here it is more
// likely that somebody forgot about it.
func nameTaken(by *ops.StatusError) string {
	switch {
	case by.Status == store.StatusInvited && by.Action == ops.ActionInvite:
		return by.Machine + " 已经有一条接入命令，要换一条就打开它重新生成"
	case by.Status == store.StatusInvited:
		return by.Error() + "。要用这个名字，就先打开它作废那条命令"
	}
	return by.Error() + "，换一个名字"
}

// ---- Settings ----

// changedIn is a field of the form, or nil if it has not been changed on this page:
// somebody else may have changed it since that was opened.
func changedIn(r *http.Request, field string) *string {
	// Browsers take line breaks out of what is in an input.
	was := strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "").Replace(r.PostFormValue("was_" + field)))
	if now := entered(r, field); now != was {
		return &now
	}
	return nil
}

func (s *site) set(w http.ResponseWriter, r *http.Request, who ops.WebSession, m ops.Machine) error {
	settings := ops.Settings{Group: changedIn(r, "group"), Until: changedIn(r, "until"), Note: changedIn(r, "note"), Address: changedIn(r, "address"), AlertAfter: changedIn(r, "alert_after")}
	if wrong := settings.Mistakes(); len(wrong) > 0 {
		return mistakes(wrong)
	}
	out, update, err := s.Ops.Update(r.Context(), who.PersonID, m.Name, settings)
	if err != nil {
		return err
	}
	if len(out.Access.Gained)+len(out.Access.Lost) > 0 {
		s.showDone(w, r, who, out.Machine, filterOf(r), func(d *detail) { d.Result = moved(out) })
		return nil
	}
	done := "saved"
	if update == (store.MachineUpdate{}) {
		done = "same"
	}
	seeOther(w, r, filterOf(r).to("/m/"+m.Name, "done", done))
	return nil
}

// moved tells who can log in to a machine now that it is in another group.
func moved(m ops.ChangedMachine) *result {
	gained, lost := text.People(m.Access.Gained), text.People(m.Access.Lost)
	out := &result{Title: "已保存", Keys: keysAfter(m.Access, gained, lost)}
	also, all := " 现在也能以 "+m.LoginUser+" 登录这台机器。", "现在能登录的："
	if !m.Active() {
		also, all = " 接入后也能以 "+m.LoginUser+" 登录这台机器。", "接入后能登录的："
	}
	if len(gained) > 0 {
		out.Say = append(out.Say, strings.Join(gained, "、")+also)
	}
	if len(lost) > 0 {
		out.Say = append(out.Say, strings.Join(lost, "、")+" 不能再登录这台机器。"+dropped(m.Access))
	}
	out.Say = append(out.Say, all+strings.Join(text.WhoMayLogIn(m.Access.Now), "，")+"。")
	return out
}

func (s *site) previewSet(w http.ResponseWriter, r *http.Request, who ops.WebSession, m ops.Machine) {
	effect, err := orNothing(s.effectOn(r.Context(), who.PersonID, m, entered(r, "group")))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.effects(w, r, "group-effect", effect)
}

// showDone answers with the page of the machine right away instead of leading to it:
// what is put there now is not kept, and could not be shown later.
func (s *site) showDone(w http.ResponseWriter, r *http.Request, who ops.WebSession, m ops.Machine, by filter, put func(*detail)) {
	f, err := s.fleet(r.Context(), who)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.detail(r.Context(), who, f, m, by)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	put(d)
	s.showMachine(w, r, who, http.StatusOK, f, d)
}
