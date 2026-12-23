package httpd

import (
	"cmp"
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
	"github.com/reorx/hop/internal/text"
)

// console is the page with the list of machines and, beside it, either one
// machine or the form for a new one.
type console struct {
	Empty  bool // there has never been a machine
	Open   bool // narrow screens show what is beside the list
	List   list
	Detail *detail
	Form   *inviteForm
	// Missing is a machine that is not there, or that a member may not log in to.
	Missing *missing
	// Nothing is for members who cannot log in to any machine, instead of how to
	// add the first one.
	Nothing *nothing
}

type nothing struct{ Title, About string }

type missing struct{ Name, Message string }

// State tells the script when the page is another one altogether.
func (c console) State() string {
	switch {
	case !c.Empty:
		return "machines"
	case c.Form != nil:
		return "first"
	}
	return "none"
}

// filter is what the list is narrowed down to. It stays while people go from
// machine to machine.
type filter struct{ Query, Show string }

func filterOf(r *http.Request) filter {
	f := filter{Query: strings.TrimSpace(r.URL.Query().Get("q")), Show: r.URL.Query().Get("show")}
	if !slices.ContainsFunc(shows, func(s show) bool { return s.key == f.Show }) {
		f.Show = ""
	}
	return f
}

// to is an address that keeps the filter. more are names and values.
func (f filter) to(path string, more ...string) string {
	q := url.Values{}
	for _, pair := range [][2]string{{"q", f.Query}, {"show", f.Show}} {
		if pair[1] != "" {
			q.Set(pair[0], pair[1])
		}
	}
	for i := 0; i < len(more); i += 2 {
		q.Set(more[i], more[i+1])
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

// address is a path with names and values after it.
func address(path string, more ...string) string { return filter{}.to(path, more...) }

type show struct {
	key, label string
	has        func(ops.Machine) bool
}

func canLogIn(m ops.Machine) bool { return m.State == ops.StateOnline }
func isRevoked(m ops.Machine) bool {
	return m.State == ops.StateRevoked
}

var shows = []show{
	{"", "在用", func(m ops.Machine) bool { return !isRevoked(m) }},
	{"up", "能登录", canLogIn},
	{"no", "不能登录", func(m ops.Machine) bool { return !isRevoked(m) && !canLogIn(m) }},
	{"dead", "已吊销", isRevoked},
}

// matches looks for the words in the name, the note, the hostname, the address and
// the group.
func (f filter) matches(m ops.Machine) bool {
	one := slices.IndexFunc(shows, func(s show) bool { return s.key == f.Show })
	return shows[one].has(m) &&
		strings.Contains(strings.ToLower(strings.Join([]string{m.Name, m.Note, m.Hostname, ops.ShortAddress(m.Address), m.Group}, " ")), strings.ToLower(f.Query))
}

// fleet is all machines that somebody may see at one moment, with what they did
// in the last week, which is only for administrators.
type fleet struct {
	who       ops.WebSession
	now       time.Time
	week      week
	machines  []ops.Machine
	timelines map[int64][]ops.Segment
	stories   map[int64]story
}

func (s *site) fleet(ctx context.Context, who ops.WebSession) (*fleet, error) {
	now := time.Now()
	f := &fleet{who: who, now: now, week: lastWeek(now), stories: map[int64]story{}}
	var err error
	if f.machines, err = s.Ops.Machines(ctx, who.PersonID, true); err != nil || who.Member {
		return f, err
	}
	var ids []int64
	for _, m := range f.machines {
		if m.Active() && !m.NeverConnected {
			ids = append(ids, m.ID)
		}
	}
	if f.timelines, err = s.Ops.Timeline(ctx, who.PersonID, ids, f.week.from, now); err != nil {
		return nil, err
	}
	for id, segments := range f.timelines {
		f.stories[id] = f.week.tell(segments)
	}
	return f, nil
}

// find works like ops.Machine: of several machines that had the name, it is the
// one that has it now or had it last.
func (f *fleet) find(name string) (found ops.Machine, ok bool) {
	for _, m := range f.machines {
		if m.Name == name && (!ok || !isRevoked(m) || isRevoked(found) && m.ID > found.ID) {
			found, ok = m, true
		}
	}
	return found, ok
}

func (f *fleet) byID(id int64) (ops.Machine, bool) {
	i := slices.IndexFunc(f.machines, func(m ops.Machine) bool { return m.ID == id })
	if i < 0 {
		return ops.Machine{}, false
	}
	return f.machines[i], true
}

// addressOf is the page of a machine. Older ones that share their name need the ID.
func (f *fleet) addressOf(m ops.Machine) (path string, more []string) {
	if last, _ := f.find(m.Name); last.ID != m.ID {
		more = []string{"id", strconv.FormatInt(m.ID, 10)}
	}
	return "/m/" + m.Name, more
}

// groups are the names of all groups in use.
func (f *fleet) groups() []string {
	var out []string
	for _, m := range f.machines {
		if m.Group != "" && !isRevoked(m) {
			out = append(out, m.Group)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// ---- The list ----

type list struct {
	Filter  filter
	Fields  string // where it looks for what people type
	Shows   []choice
	New     string // the address of the form for a new machine, or ""
	Waiting []entry
	Axis    []mark
	Groups  []group
	None    string // why there is nothing in it

	first ops.Machine // the one on top
	found bool
}

type choice struct {
	Label, Href string
	Current     bool
}

type group struct {
	Name    string
	Entries []entry
}

type entry struct {
	Href, Name, About string
	Status            status
	Strip             template.HTML
	HostKeyChanged    string
	Extra             string
	Current           bool
}

// status is how a machine is doing, in a form, a color and words.
type status struct{ Dot, State, Since string }

func statusOf(m ops.Machine, now time.Time) status {
	s := status{State: text.State(m, now), Since: text.Since(m, now)}
	switch m.State {
	case ops.StateInvited:
		s.Dot, s.Since = "inv", ""
		if !m.InviteExpired(now) && m.InviteExpiresAt != nil {
			s.Since = text.When(*m.InviteExpiresAt, now) + " 前有效"
		}
	case ops.StatePending:
		s.Dot = "wait"
	case ops.StateConnecting:
		s.Dot, s.Since = "conn", ""
	case ops.StateOnline:
		s.Dot = "up"
	case ops.StateUnresponsive:
		s.Dot = "mute"
	case ops.StateOffline:
		s.Dot = "off"
		if m.NeverConnected { // the state says already that it was let in
			s.Since = text.When(m.Since, now)
		}
	case ops.StateRevoked:
		s.Dot, s.Since = "dead", text.When(m.Since, now)
	}
	return s
}

func (f *fleet) list(by filter) list {
	l := list{Filter: by, Fields: "名字、备注、主机名、地址或分组", New: by.to("/new")}
	if f.who.Member {
		l.Fields, l.New = "名字或分组", ""
	}
	for _, s := range shows {
		if s.key == "dead" && f.who.Member { // they do not get to see these
			continue
		}
		count := 0
		for _, m := range f.machines {
			if s.has(m) {
				count++
			}
		}
		l.Shows = append(l.Shows, choice{Label: fmt.Sprintf("%s %d", s.label, count), Href: filter{by.Query, s.key}.to("/"), Current: s.key == by.Show})
	}
	var rest []ops.Machine
	for _, m := range f.machines {
		switch {
		case !by.matches(m):
		case m.State == ops.StatePending:
			l.Waiting = append(l.Waiting, f.entry(m, by))
			l.offer(m)
		default:
			rest = append(rest, m)
		}
	}
	slices.SortStableFunc(rest, func(a, b ops.Machine) int {
		if a.Group == "" || b.Group == "" { // those without a group come last
			return cmp.Compare(b.Group, a.Group)
		}
		return cmp.Compare(a.Group, b.Group)
	})
	for _, m := range rest {
		l.offer(m)
		if _, ok := f.timelines[m.ID]; ok {
			l.Axis = f.week.axis()
		}
		name := m.Group
		if name == "" {
			name = "没有分组"
		}
		if n := len(l.Groups); n == 0 || l.Groups[n-1].Name != name {
			l.Groups = append(l.Groups, group{Name: name})
		}
		last := &l.Groups[len(l.Groups)-1]
		last.Entries = append(last.Entries, f.entry(m, by))
	}
	if !l.found {
		l.None = map[string]string{"": "没有在用的机器。", "up": "没有能登录的机器。", "no": "没有不能登录的机器。", "dead": "没有已吊销的机器。"}[by.Show]
		if by.Query != "" {
			l.None = "没有找到“" + by.Query + "”。可以按" + l.Fields + "查找。"
		}
	}
	return l
}

func (l *list) offer(m ops.Machine) {
	if !l.found {
		l.first, l.found = m, true
	}
}

// mark says which entry is shown beside the list.
func (l *list) mark(href string) {
	for i := range l.Waiting {
		l.Waiting[i].Current = l.Waiting[i].Href == href
	}
	for _, g := range l.Groups {
		for i := range g.Entries {
			g.Entries[i].Current = g.Entries[i].Href == href
		}
	}
}

func (f *fleet) entry(m ops.Machine, by filter) entry {
	path, more := f.addressOf(m)
	e := entry{Href: by.to(path, more...), Name: m.Name, About: cmp.Or(m.Note, system(m), ops.ShortAddress(m.Address), "没有备注"), Status: statusOf(m, f.now)}
	if f.who.Member {
		e.About = ""
	}
	if segments, ok := f.timelines[m.ID]; ok {
		e.Strip = f.week.whole(segments, f.stories[m.ID].Text)
	}
	if isRevoked(m) {
		return e
	}
	if m.HostKeyChanged() {
		e.HostKeyChanged = "主机密钥和" + joining(m) + "时不同"
	}
	var extra []string
	if who := loggedInTo(m); len(who) > 0 && f.who.Member { // that is nobody else
		extra = append(extra, "你在登录")
	} else if len(who) > 0 {
		extra = append(extra, strings.Join(who, "、")+" 在登录")
	}
	if soon := expiresSoon(m, f.now); soon != "" {
		extra = append(extra, soon)
	}
	e.Extra = strings.Join(extra, "，")
	return e
}

// joining is how a machine came to hop.
func joining(m ops.Machine) string {
	if m.Direct() {
		return "加入"
	}
	return "接入"
}

func system(m ops.Machine) string { return strings.Trim(m.OS+"，"+m.Arch, "，") }

// loggedInTo names everybody once, however often they are logged in.
func loggedInTo(m ops.Machine) []string {
	var who []string
	for _, l := range m.Logins {
		if !slices.Contains(who, l.Person) {
			who = append(who, l.Person)
		}
	}
	return who
}

const soonDays = 14

func expiresSoon(m ops.Machine, now time.Time) string {
	if m.ExpiresAt == nil {
		return ""
	}
	// Noon to noon, because days are not always 24 hours long.
	noon := func(t time.Time) time.Time {
		t = t.In(time.Local)
		return time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, time.UTC)
	}
	switch days := int(noon(m.ExpiresAt.Add(-time.Nanosecond)).Sub(noon(now)) / (24 * time.Hour)); {
	case days <= 0:
		return "今天到期"
	case days == 1:
		return "明天到期"
	case days <= soonDays:
		return fmt.Sprintf("%d 天后到期", days)
	}
	return ""
}

// ---- One machine ----

// detail is what is known about one machine and what can be done to it.
type detail struct {
	Machine ops.Machine
	Status  status
	Expired bool // the invite command has not been used in time
	Member  bool // this is for a member, who can only log in and check it
	Advice  advice

	filter filter
	path   string
	more   []string

	Ask     string            // which question is open: revoke, refuse or kick
	Done    string            // what has just been done
	Result  *result           // the same, with what is left to do
	Problem string            // why something could not be done, unless that belongs to a button or field
	Errors  map[string]string // by action or field
	Typed   string            // the check code that did not fit
	Edit    *settingsForm
	Fresh   *freshCommand

	Who       []whoLine // who may log in to it
	Keys      *keysLeft // the command that installs their keys
	GrantsGo  string    // what else ends with it
	Alert     string    // when people are told that it is away
	Diagnose  string    // the command that tells why it does not connect
	Checked   string    // how long ago its sshd was checked
	Week      []row
	Story     story
	Hours     []mark
	Until     string
	Recent    []line
	WhyDead   string
	Log       string // the address of all that is recorded about it
	Reuse     string // the address of the form that brings it back
	LoggedIn  string // who is logged in
	ExpiresOn string
}

// advice is what a member can do about the state of a machine.
type advice struct{ Alert, Text string }

func adviceFor(m ops.Machine) advice {
	t := text.AdviceForMembers(m)
	if !m.HostKeyChanged() {
		return advice{Text: t}
	}
	alert, rest, _ := strings.Cut(t, "。")
	return advice{alert, rest}
}

// freshCommand is shown once: hop does not keep the code in it.
type freshCommand struct{ Command, Letter string }

// To is another state of the page of this machine.
func (d *detail) To(more ...string) string {
	return d.filter.to(d.path, append(slices.Clone(d.more), more...)...)
}

// Do is where the form for an action goes.
func (d *detail) Do(action string) string { return d.filter.to(d.path + "/" + action) }

// Back leads to the list on narrow screens.
func (d *detail) Back() string { return d.filter.to("/") }

// Kind is which of the four pages it is.
func (d *detail) Kind() string { return d.Machine.Status }

// State changes with all that the page as a whole depends on.
func (d *detail) State() string {
	return fmt.Sprintf("%d %s %s", d.Machine.ID, d.Machine.Status, d.Status.State)
}

func (d *detail) Count() int { return len(d.Machine.Logins) }

type login struct{ Person, Since string }

func (d *detail) Logins() []login {
	out := make([]login, len(d.Machine.Logins))
	for i, l := range d.Machine.Logins {
		out[i] = login{l.Person, text.When(l.StartedAt, time.Now()) + " 起"}
	}
	return out
}

func (d *detail) System() string { return system(d.Machine) }

// Joined is the word for how the machine came to hop, and Again for doing that once more.
func (d *detail) Joined() string { return joining(d.Machine) }
func (d *detail) Again() string  { return text.Again(d.Machine) }

func (d *detail) Address() string {
	if d.Machine.Address == "" { // members do not get to know it
		return ""
	}
	return text.Address(d.Machine)
}

// WhoTitle says from when on people can log in.
func (d *detail) WhoTitle() string {
	switch d.Kind() {
	case store.StatusInvited:
		return "接入后谁能登录"
	case store.StatusPending:
		return "放行后谁能登录"
	}
	return "谁能登录"
}

// DirectAdvice is what the state of a machine means that hop connects to.
func (d *detail) DirectAdvice() string {
	if d.Machine.HostKeyChanged() { // which has a place of its own
		return ""
	}
	return text.AdviceForDirect(d.Machine)
}

// TriesAgain tells whether a login or a check brings it back at once.
func (d *detail) TriesAgain() bool {
	m := d.Machine
	return m.State == ops.StateOffline || m.State == ops.StateUnresponsive && m.TurnedAway() == "" && !m.JustMissed()
}

func (d *detail) StillReachable() string { return text.StillReachable }

// ForRoot tells whether the invite command is for root to run.
func (d *detail) ForRoot() bool { return d.Machine.LoginUser == "root" }

// InviteAs says who runs the invite command, and CheckAs who runs the others.
func (d *detail) InviteAs() string {
	if d.ForRoot() {
		return text.RunAs(d.Machine.LoginUser)
	}
	return text.RunAs(d.Machine.LoginUser) + "，不需要 root 权限"
}
func (d *detail) CheckAs() string { return text.RunAs(d.Machine.ScriptUser()) }

func (d *detail) AnybodyCan() string        { return text.AnybodyCan }
func (d *detail) OnlyAs() *text.Stressed    { return text.OnlyAs(d.Machine) }
func (d *detail) MayBeOff() string          { return text.MayBeOff }
func (d *detail) StartAgain() text.Stressed { return text.StartAgain }
func (d *detail) StartCommand() string      { return ops.StartCommand }
func (d *detail) StillOffline() string      { return text.StillOffline }

func (d *detail) Autostart() string {
	if d.Member { // they cannot do anything about it
		return ""
	}
	return text.Autostart(d.Machine)
}

// NextCheck is only known for a machine that hop connects to.
func (d *detail) NextCheck() string {
	if !d.Machine.Direct() || d.Member {
		return ""
	}
	return "，" + text.NextCheck(d.Machine)
}

// CanCheck tells whether there is something to check now. hop can try to connect
// to a direct machine at any time.
func (d *detail) CanCheck() bool {
	return d.Checked != "" || d.Machine.Direct() && d.Machine.State == ops.StateOffline
}

func (d *detail) EnrolledOn() string {
	if d.Machine.EnrolledAt == nil {
		return ""
	}
	return d.Machine.EnrolledAt.In(time.Local).Format(time.DateOnly)
}

const recentEvents = 5

func (s *site) detail(ctx context.Context, who ops.WebSession, f *fleet, m ops.Machine, by filter) (*detail, error) {
	d := &detail{Machine: m, Status: statusOf(m, f.now), Expired: m.InviteExpired(f.now), Member: who.Member, filter: by, Errors: map[string]string{},
		LoggedIn: strings.Join(loggedInTo(m), "、"), Hours: hours}
	d.path, d.more = f.addressOf(m)
	if m.ExpiresAt != nil {
		d.ExpiresOn = ops.LastDay(*m.ExpiresAt)
	}
	if m.Check != nil {
		d.Checked = "刚刚"
		if ago := f.now.Sub(m.Check.At); ago >= time.Minute {
			d.Checked = text.Span(ago) + "前"
		}
	}
	if who.Member {
		d.Advice = adviceFor(m)
		return d, nil
	}
	d.Diagnose, d.Reuse = s.Ops.ScriptCommand("--check"), by.to("/new", "name", m.Name)
	if m.Direct() {
		d.Reuse = by.to("/new", "name", m.Name, "how", "direct")
	}
	d.Log = "/log?" + url.Values{"machine": {m.Name}, "since": {"all"}}.Encode()
	if !isRevoked(m) {
		all, err := s.Ops.WhoMayLogin(ctx, who.PersonID, m.ID)
		if err != nil {
			return nil, err
		}
		d.Who = whoLines(all)
	}
	if m.Active() {
		d.Keys = keysFor(ops.ToMachine(m.Name), []ops.Machine{m})
	}
	if m.EnrolledAt != nil {
		d.Alert = s.alertFor(m)
	}
	if segments, ok := f.timelines[m.ID]; ok {
		d.Story = f.stories[m.ID]
		d.Week = f.week.rows(segments, *m.ConfirmedAt, d.Story.Text)
	}
	if m.State == ops.StateInvited || m.State == ops.StatePending {
		return d, nil
	}
	events, err := s.Ops.Events(ctx, who.PersonID, store.EventFilter{MachineID: m.ID, Limit: recentEvents})
	if err != nil {
		return nil, err
	}
	for _, e := range events {
		d.Recent = append(d.Recent, line{Time: text.When(e.At, f.now), Text: text.Event(e)})
	}
	if isRevoked(m) {
		d.WhyDead, err = s.whyRevoked(ctx, who, m)
	}
	return d, err
}

func (s *site) whyRevoked(ctx context.Context, by ops.WebSession, m ops.Machine) (string, error) {
	events, err := s.Ops.Events(ctx, by.PersonID, store.EventFilter{MachineID: m.ID, Limit: 1,
		Kinds: []string{store.EventRevoked, store.EventRefused, store.EventExpired}})
	if err != nil {
		return "", err
	}
	who := ""
	if len(events) > 0 && events[0].Person != "" { // records are only kept for a year
		who = events[0].Person + " "
	}
	switch {
	case m.RevokeReason == store.RevokeExpired:
		return "到期，自动吊销", nil
	case m.RevokeReason == store.RevokeRefused:
		return who + "拒绝了这次接入", nil
	case m.EnrolledAt == nil:
		return who + "作废了接入命令", nil
	}
	return who + "手动吊销", nil
}

// warnAboutGrants adds to a question what else the answer would end.
func (s *site) warnAboutGrants(ctx context.Context, who ops.WebSession, d *detail) error {
	if d.Ask != "revoke" && d.Ask != "refuse" {
		return nil
	}
	granted, err := s.grantedAlone(ctx, who.PersonID, d.Machine)
	d.GrantsGo = text.GrantsWillGo(granted, d.Machine)
	return err
}

// alertFor is when people are told that a machine is away.
func (s *site) alertFor(m ops.Machine) string {
	usual := s.Ops.OfflineAfter()
	switch {
	case !s.Ops.AlertsOn():
		return "hop 没有开启通知"
	case usual == 0:
		return "hop 没有开启离线的通知"
	case m.AlertAfter != nil:
		return text.AlertAfter(*m.AlertAfter)
	}
	return text.AlertAfter(usual)
}

// ---- Pages ----

// home is the page of all machines. On wide screens it shows the first one
// beside the list.
func (s *site) home(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	f, err := s.fleet(r.Context(), who)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	by := filterOf(r)
	c := console{Empty: len(f.machines) == 0, List: f.list(by)}
	if c.Empty && who.Member {
		title, about := text.NothingGranted(who.Person)
		c.Nothing = &nothing{title, strings.TrimSuffix(about, "。") + "，开放之后会自动出现在这里。"}
	}
	shown, ok := c.List.first, c.List.found
	// An open page stays with the machine that it shows, although another one may
	// have come first in the meantime.
	if m, still := f.find(r.Header.Get(shownHeader)); still && by.matches(m) {
		shown, ok = m, true
	}
	if ok {
		if c.Detail, err = s.detail(r.Context(), who, f, shown, by); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.showConsole(w, r, who, http.StatusOK, "机器", by.to("/"), c)
}

const shownHeader = "X-Hop-Shown" // which machine is beside the list on the page that asks

func (s *site) showConsole(w http.ResponseWriter, r *http.Request, who ops.WebSession, code int, title, address string, c console) {
	if c.Detail != nil {
		c.List.mark(c.Detail.To())
	}
	s.show(w, r, code, "console", frame{Title: title, Address: address, Who: who, Section: "machines"}, c)
}

func (s *site) machine(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	f, m, ok := s.lookUp(w, r, who)
	if !ok {
		return
	}
	q := r.URL.Query()
	if id, err := strconv.ParseInt(q.Get("id"), 10, 64); err == nil {
		if m, ok = f.byID(id); !ok || m.Name != machineName(r) {
			s.noMachine(w, r, who, f)
			return
		}
	}
	d, err := s.detail(r.Context(), who, f, m, filterOf(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d.Done = doneIn(q)
	address := []string{}
	switch ask := q.Get("ask"); {
	case who.Member: // there is nothing that they could answer
	case q.Get("edit") != "" && !isRevoked(m):
		d.Edit = editForm(m, f, s.Ops.OfflineAfter())
		address = []string{"edit", "1"}
	case ask == "revoke" && !isRevoked(m), ask == "refuse" && m.State == ops.StatePending, ask == "kick" && len(m.Logins) > 0:
		d.Ask = ask
		address = []string{"ask", ask}
		if err := s.warnAboutGrants(r.Context(), who, d); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.showMachine(w, r, who, http.StatusOK, f, d, address...)
}

// showMachine shows a machine beside the list. more is the state of the page
// that belongs into its address.
func (s *site) showMachine(w http.ResponseWriter, r *http.Request, who ops.WebSession, code int, f *fleet, d *detail, more ...string) {
	s.showConsole(w, r, who, code, d.Machine.Name, d.To(more...), console{Open: true, List: f.list(d.filter), Detail: d})
}

func machineName(r *http.Request) string { return hostName(r.PathValue("name")) }

// hostName is the name of a machine as somebody typed it, or "".
func hostName(s string) string {
	name, err := names.ParseHost(s)
	if err != nil {
		return ""
	}
	return name
}

// lookUp finds the machine in the address, or answers that there is none.
func (s *site) lookUp(w http.ResponseWriter, r *http.Request, who ops.WebSession) (*fleet, ops.Machine, bool) {
	f, err := s.fleet(r.Context(), who)
	if err != nil {
		s.fail(w, r, err)
		return nil, ops.Machine{}, false
	}
	m, ok := f.find(machineName(r))
	if !ok {
		s.noMachine(w, r, who, f)
	}
	return f, m, ok
}

// noMachine says so beside the list, if there is anything in it.
func (s *site) noMachine(w http.ResponseWriter, r *http.Request, who ops.WebSession, f *fleet) {
	title := "没有这台机器"
	none := &missing{Name: title, Message: "网址里的名字写得不对。"}
	if name := machineName(r); name != "" {
		title = (&ops.NotFoundError{Machine: name, Member: who.Member}).Error()
		none = &missing{Name: name, Message: title + "。"}
	}
	if who.Member {
		none.Message += "需要登录它的话，请管理员开放。"
	}
	if len(f.machines) == 0 {
		s.show(w, r, http.StatusNotFound, "missing", frame{Title: title, Refused: refusal(r), Who: who, Section: "machines"}, missing{Name: title, Message: strings.TrimPrefix(none.Message, title+"。")})
		return
	}
	s.showConsole(w, r, who, http.StatusNotFound, title, "", console{Open: true, List: f.list(filterOf(r)), Missing: none})
}

// What an action did is in the address that it leads to, as a word, so that
// nobody can make this page say something else with a link.
var doneWords = map[string]string{
	"saved":       "已保存",
	"same":        "没有改动",
	"checked":     "检查过了，登录服务正常",
	"mute":        "检查过了，登录服务仍然没响应",
	"refused":     "检查过了，仍然暂时拒绝登录",
	"offline":     "没有检查成，机器现在没有连上 hop",
	"missed":      "又连了一次，没有连上，30 秒后再试",
	"unreachable": "又连了一次，还是连不上",
	"unkicked":    "现在没有人在登录，没有断开任何登录",
}

func doneIn(q url.Values) string {
	if n, err := strconv.Atoi(q.Get("n")); err == nil && n > 0 && q.Get("done") == "kicked" {
		return fmt.Sprintf("已断开 %d 个登录", n)
	}
	return doneWords[q.Get("done")]
}

// broken is the message for an error that is not about what somebody entered.
const broken = "没有成功，hop 内部出错了，什么都没有改变。可以再试一次。"
