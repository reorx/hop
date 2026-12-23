package ops

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/store"
)

// State is what a machine is doing: its status in the store and, once it is
// active, what the hub says.
type State string

const (
	StateInvited      State = store.StatusInvited
	StatePending      State = store.StatusPending
	StateConnecting         = State(hub.StateConnecting)
	StateOnline             = State(hub.StateOnline)
	StateUnresponsive       = State(hub.StateUnresponsive)
	StateOffline            = State(hub.StateOffline)
	StateRevoked      State = store.StatusRevoked
)

type Machine struct {
	store.Machine
	State          State
	Since          time.Time
	NeverConnected bool       // offline since it was confirmed: the first connection is still to come. Never so if Direct
	Check          *hub.Check // nil unless connected and checked; if Direct, it is there when offline, too
	Logins         []hub.Login
	IP             string // where it is connected from, or else enrolled from; empty if Direct
}

// Direct tells whether hop connects to the machine, at its Address, instead of the
// machine to hop.
func (m Machine) Direct() bool { return m.Mode == store.ModeDirect }

// ScriptUser is who has to run the script on the machine to check, repair or uninstall
// hop: whoever installed it. The login user does not tell, because root can install it
// for another one.
func (m Machine) ScriptUser() string {
	if m.Startup == "" {
		return defaultUser
	}
	return m.LoginUser
}

// WithoutRoot tells whether somebody without root has set the machine up. Then only
// they can log in.
func (m Machine) WithoutRoot() bool { return m.ScriptUser() != defaultUser }

// StartedByHand tells whether the machine does not connect by itself after a restart:
// somebody has to run StartCommand there, as ScriptUser.
func (m Machine) StartedByHand() bool { return m.Startup == store.StartupManual }

// Active tells whether the machine has been let in, connected or not.
func (m Machine) Active() bool { return m.Status == store.StatusActive }

// InviteExpired tells whether the invite command has not been used in time.
func (m Machine) InviteExpired(now time.Time) bool {
	return m.State == StateInvited && m.InviteExpiresAt != nil && !now.Before(*m.InviteExpiresAt)
}

// HostKeyChanged tells whether the machine now has another host key than when
// it enrolled. Without an answer from its sshd that is not known.
func (m Machine) HostKeyChanged() bool { return m.Check != nil && m.Check.OK && !m.Check.HostKeyOK }

// TurnedAway is what the sshd said when it refused the latest check, or "".
func (m Machine) TurnedAway() string {
	if m.Check == nil {
		return ""
	}
	return m.Check.Refused
}

// JustMissed tells whether hop could not connect to the machine a moment ago. It
// tries once more before the machine counts as offline.
func (m Machine) JustMissed() bool {
	return m.Check != nil && m.Check.Unreachable && m.State != StateOffline
}

// Target is what to log in to with ssh.
func (m Machine) Target() string { return m.LoginUser + "@" + m.Name + names.Suffix }

// LoginCommand leaves out root: it is the user in the ssh config that people are
// told to use.
func (m Machine) LoginCommand() string {
	if m.LoginUser == defaultUser {
		return "ssh " + m.Name + names.Suffix
	}
	return "ssh " + m.Target()
}

// Machines sorts by name. A member gets those that have been let in: the others are
// for administrators to deal with.
func (o *Ops) Machines(ctx context.Context, by int64, withRevoked bool) ([]Machine, error) {
	admin, err := o.IsAdmin(ctx, by)
	if err != nil {
		return nil, err
	}
	rows, err := o.store.MachinesFor(ctx, by, withRevoked)
	if err != nil {
		return nil, err
	}
	if !admin {
		rows = slices.DeleteFunc(rows, func(m store.Machine) bool { return m.Status != store.StatusActive })
	}
	machines, err := o.view(ctx, rows)
	if err != nil || admin {
		return machines, err
	}
	for i := range machines {
		machines[i] = machines[i].forMember(by)
	}
	return machines, nil
}

// forMember leaves out what is not a member's business.
func (m Machine) forMember(personID int64) Machine {
	m.Note, m.Hostname, m.OS, m.Arch, m.EnrolledIP, m.IP, m.Address = "", "", "", "", "", "", ""
	m.EnrolledAt, m.AlertAfter = nil, nil
	m.Logins = slices.DeleteFunc(slices.Clone(m.Logins), func(l hub.Login) bool { return l.PersonID != personID })
	return m
}

// Machine finds the machine that has the name now, or else the last revoked one
// that had it.
func (o *Ops) Machine(ctx context.Context, by int64, name string) (Machine, error) {
	name, err := names.ParseHost(name)
	if err != nil {
		return Machine{}, &InputError{FieldName, err}
	}
	row, err := o.store.MachineFor(ctx, by, name)
	return o.seen(ctx, by, name, row, err)
}

// MachineByID also finds the older ones of several revoked machines that had the
// same name.
func (o *Ops) MachineByID(ctx context.Context, by, id int64) (Machine, error) {
	may, err := o.store.MayLogin(ctx, by, id)
	if err == nil && !may && by != 0 {
		err = store.ErrNotFound
	}
	if err != nil {
		return Machine{}, err
	}
	row, err := o.store.MachineByID(ctx, id)
	return o.seen(ctx, by, row.Name, row, err)
}

// seen is a row the way that somebody gets to see it, or the error from looking it up.
func (o *Ops) seen(ctx context.Context, by int64, name string, row store.Machine, err error) (Machine, error) {
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return Machine{}, err
	}
	admin, roleErr := o.IsAdmin(ctx, by)
	if roleErr != nil {
		return Machine{}, roleErr
	}
	if err != nil || !admin && row.Status != store.StatusActive {
		return Machine{}, &NotFoundError{Machine: name, Member: !admin}
	}
	m, err := o.viewOne(ctx, row)
	if err == nil && !admin {
		m = m.forMember(by)
	}
	return m, err
}

func (o *Ops) viewOne(ctx context.Context, row store.Machine) (Machine, error) {
	seen, err := o.view(ctx, []store.Machine{row})
	if err != nil {
		return Machine{}, err
	}
	return seen[0], nil
}

// view adds to the rows what is going on now.
func (o *Ops) view(ctx context.Context, rows []store.Machine) ([]Machine, error) {
	lastOffline, err := o.store.LastOffline(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Machine, len(rows))
	for i, row := range rows {
		m := Machine{Machine: row, State: State(row.Status), IP: row.EnrolledIP}
		switch row.Status {
		case store.StatusInvited:
			m.Since = row.CreatedAt
		case store.StatusPending:
			m.Since = *row.EnrolledAt
		case store.StatusRevoked:
			m.Since = *row.RevokedAt
		case store.StatusActive:
			m.connection(o.live.Status(row.ID), lastOffline[row.ID])
		}
		out[i] = m
	}
	return out, nil
}

// connection fills in what the hub says. lastOffline is zero if the machine has
// never disconnected.
func (m *Machine) connection(s hub.Status, lastOffline time.Time) {
	m.State, m.Since, m.Check, m.Logins = State(s.State), s.Since, s.Check, s.Logins
	switch {
	case s.State != hub.StateOffline:
		m.IP = s.RemoteIP
	case lastOffline.IsZero():
		m.Since, m.NeverConnected = *m.ConfirmedAt, !m.Direct()
	default:
		m.Since = lastOffline
	}
}

var notRevoked = []string{store.StatusInvited, store.StatusPending, store.StatusActive}

// findFor is Machine for an action that needs an administrator and one of the
// given statuses. The store makes sure once more that it is an administrator, in the
// transaction in which it changes something.
func (o *Ops) findFor(ctx context.Context, by int64, name, action string, statuses ...string) (Machine, error) {
	if err := o.store.RequireAdmin(ctx, by); err != nil {
		return Machine{}, err
	}
	return o.find(ctx, name, action, statuses...)
}

// find is Machine for an action that needs one of the given statuses.
func (o *Ops) find(ctx context.Context, name, action string, statuses ...string) (Machine, error) {
	m, err := o.Machine(ctx, 0, name)
	if err != nil {
		return m, err
	}
	for _, s := range statuses {
		if m.Status == s {
			return m, nil
		}
	}
	return Machine{}, statusError(action, m.Machine)
}

// changed explains the error of a change to m. The status may have changed since
// m was read: somebody else was faster, or it expired.
func (o *Ops) changed(ctx context.Context, m Machine, action string, err error) error {
	if !errors.Is(err, store.ErrWrongStatus) {
		return err
	}
	now, readErr := o.store.MachineByID(ctx, m.ID)
	if readErr != nil {
		return readErr
	}
	return statusError(action, now)
}

type InviteOptions struct {
	Settings
	User *string // who to log in as, "root" unless set
}

// ChangedMachine is a machine after a change, with who may log in to it then.
type ChangedMachine struct {
	Machine
	Access AccessChange
}

type Invitation struct {
	Machine  Machine
	Access   AccessChange
	Code     string // is not stored and cannot be had again
	Command  string // to run on the machine
	Replaced bool   // an earlier command for this name has stopped working
}

const (
	defaultUser = "root"
	inviteLife  = 24 * time.Hour
)

// Invite makes a new machine, or a new code for one that has not used its code.
// What the options leave out stays as it was in the earlier invitation: leaving
// out the expiry must not remove it silently.
func (o *Ops) Invite(ctx context.Context, by int64, name string, options InviteOptions) (Invitation, error) {
	if err := o.store.RequireAdmin(ctx, by); err != nil {
		return Invitation{}, err
	}
	now := time.Now()
	name, err := names.ParseHost(name)
	if err != nil {
		return Invitation{}, &InputError{FieldName, err}
	}
	settings, err := options.update(now)
	if err != nil {
		return Invitation{}, err
	}
	if options.User != nil {
		if err := checkUser(*options.User); err != nil {
			return Invitation{}, err
		}
	}
	earlier, replaced, err := o.earlierInvitation(ctx, name)
	if err != nil {
		return Invitation{}, err
	}
	code := names.NewInviteCode()
	hash, err := names.HashInviteCode(code)
	if err != nil {
		return Invitation{}, err
	}
	in := store.Invitation{Name: name, Group: earlier.Group, Note: earlier.Note, LoginUser: earlier.LoginUser, ExpiresAt: earlier.ExpiresAt,
		CodeHash: hash, CodeExpiresAt: now.Add(inviteLife)}
	if settings.Group != nil {
		in.Group = *settings.Group
	}
	if settings.Note != nil {
		in.Note = *settings.Note
	}
	if options.User != nil {
		in.LoginUser = *options.User
	}
	if at := settings.ExpiresAt; at != nil {
		in.ExpiresAt = at
		if at.IsZero() {
			in.ExpiresAt = nil
		}
	}
	row, changed, err := o.store.Invite(ctx, in, by, now)
	if errors.Is(err, store.ErrNameTaken) { // it has enrolled in the meantime
		_, _, err = o.earlierInvitation(ctx, name)
	}
	if err != nil {
		return Invitation{}, err
	}
	o.lookAgain()
	m, err := o.viewOne(ctx, row)
	return Invitation{Machine: m, Access: o.accessChange(changed), Code: code, Command: o.ScriptCommand(code), Replaced: replaced}, err
}

// earlierInvitation finds an invitation to replace. It is a StatusError if a
// machine has the name.
func (o *Ops) earlierInvitation(ctx context.Context, name string) (earlier store.Machine, found bool, err error) {
	earlier, err = o.store.MachineByName(ctx, name)
	switch {
	case errors.Is(err, store.ErrNotFound), err == nil && earlier.Status == store.StatusRevoked:
		return store.Machine{LoginUser: defaultUser}, false, nil
	case err == nil && earlier.Status != store.StatusInvited:
		return earlier, false, statusError(ActionInvite, earlier)
	}
	return earlier, true, err
}

const checkCodeLength = 16

// Confirm lets a machine in if code is the check code of its key. Nothing tells
// the right code: whoever could see it would copy it instead of asking the
// person at the machine.
func (o *Ops) Confirm(ctx context.Context, by int64, name, code string) (ChangedMachine, error) {
	none := ChangedMachine{}
	m, err := o.findFor(ctx, by, name, ActionConfirm, store.StatusPending)
	if err != nil {
		return none, err
	}
	key, err := m.Key()
	if err != nil {
		return none, err
	}
	now := time.Now()
	if !names.MatchCheckCode(key, code) {
		if n := codeLength(code); n != checkCodeLength {
			return none, badInput(FieldCode, "核对码是 %d 位，收到的是 %d 位", checkCodeLength, n)
		}
		if err := o.store.AddEvent(ctx, store.NewEvent{At: now, Kind: store.EventCodeMismatch, PersonID: by, MachineID: m.ID}); err != nil {
			return none, err
		}
		return none, ErrCodeMismatch
	}
	changed, err := o.store.Confirm(ctx, m.ID, by, now)
	if err != nil {
		return none, o.changed(ctx, m, ActionConfirm, err)
	}
	m, err = o.MachineByID(ctx, 0, m.ID)
	return ChangedMachine{m, o.accessChange(changed)}, err
}

// codeLength counts what names.MatchCheckCode compares.
func codeLength(code string) int {
	return utf8.RuneCountInString(strings.Map(func(c rune) rune {
		if unicode.IsSpace(c) || unicode.Is(unicode.Dash, c) {
			return -1
		}
		return c
	}, code))
}

// EndedMachine is a machine that has been refused or revoked, with who could log in
// to it until then.
type EndedMachine struct {
	Machine
	Access AccessChange
	// Granted are the people to whom it was granted by itself, which is over.
	// Whatever gets the name next is another machine.
	Granted []string
}

func (o *Ops) ended(m Machine, c store.AccessChange) EndedMachine {
	out := EndedMachine{Machine: m, Access: o.accessChange(c)}
	for _, a := range c.Before {
		if a.Via == store.ViaMachine {
			out.Granted = append(out.Granted, a.Person)
		}
	}
	return out
}

// Refuse turns away a machine that waits for confirmation, for good.
func (o *Ops) Refuse(ctx context.Context, by int64, name string) (EndedMachine, error) {
	m, err := o.findFor(ctx, by, name, ActionRefuse, store.StatusPending)
	if err != nil {
		return EndedMachine{}, err
	}
	changed, err := o.store.Refuse(ctx, m.ID, by, time.Now())
	if err != nil {
		return EndedMachine{}, o.changed(ctx, m, ActionRefuse, err)
	}
	m, err = o.MachineByID(ctx, 0, m.ID)
	return o.ended(m, changed), err
}

// Revoke disconnects a machine and everybody logged in to it, and refuses its key
// for good. It returns the machine as it was before.
func (o *Ops) Revoke(ctx context.Context, by int64, name string) (EndedMachine, error) {
	m, err := o.findFor(ctx, by, name, ActionRevoke, notRevoked...)
	if err != nil {
		return EndedMachine{}, err
	}
	changed, err := o.store.Revoke(ctx, m.ID, by, time.Now())
	if err != nil {
		return EndedMachine{}, o.changed(ctx, m, ActionRevoke, err)
	}
	out := o.ended(m, changed)
	o.wouldDrop(&out.Access, changed)
	if m.Active() {
		o.live.DropMachine(m.ID, store.ReasonRevoked)
	}
	return out, nil
}

// Update changes settings and tells which of them were different before. A new
// group can end logins. A new address has to lead to the same machine.
func (o *Ops) Update(ctx context.Context, by int64, name string, s Settings) (ChangedMachine, store.MachineUpdate, error) {
	none, same := ChangedMachine{}, store.MachineUpdate{}
	m, err := o.findFor(ctx, by, name, ActionUpdate, notRevoked...)
	if err != nil {
		return none, same, err
	}
	now := time.Now()
	u, err := s.update(now)
	if err != nil {
		return none, same, err
	}
	if u.Address != nil && !m.Direct() {
		return none, same, &NoAddressError{m.Name}
	}
	if u.Group != nil && *u.Group == m.Group {
		u.Group = nil
	}
	if u.Note != nil && *u.Note == m.Note {
		u.Note = nil
	}
	if at := u.ExpiresAt; at != nil && (at.IsZero() && m.ExpiresAt == nil || m.ExpiresAt != nil && at.Equal(*m.ExpiresAt)) {
		u.ExpiresAt = nil
	}
	if u.Address != nil && *u.Address == m.Address {
		u.Address = nil
	}
	if d := u.AlertAfter; d != nil && (*d < 0 && m.AlertAfter == nil || m.AlertAfter != nil && *d == *m.AlertAfter) {
		u.AlertAfter = nil
	}
	if u == same {
		who, err := o.store.AccessTo(ctx, m.ID)
		return ChangedMachine{m, AccessChange{Now: personMachines(who)}}, u, err
	}
	if u.Address != nil {
		if err := o.probe(ctx, *u.Address, m.HostKeys, true); err != nil {
			return none, same, err
		}
	}
	changed, err := o.store.UpdateMachine(ctx, m.ID, u, by, time.Now())
	if err != nil {
		return none, same, o.changed(ctx, m, ActionUpdate, err)
	}
	o.lookAgain()
	if u.Address != nil {
		o.connect(ctx, m.ID)
	}
	out := ChangedMachine{Access: o.accessChange(changed)}
	if err := o.moved(ctx, &out.Access, changed, m); err != nil {
		return none, u, err
	}
	out.Machine, err = o.MachineByID(ctx, 0, m.ID)
	return out, u, err
}

// moved does what follows from a machine being in another group.
func (o *Ops) moved(ctx context.Context, out *AccessChange, c store.AccessChange, m Machine) error {
	if err := o.dropNotAllowed(out, c); err != nil {
		return err
	}
	var gone []string
	for _, l := range out.Lost {
		gone = append(gone, l.Person)
	}
	return o.keyCommands(ctx, out, ToMachine(m.Name), machineIDs(missing(c.After, c.Before)), gone, machineIDs(lost(c)))
}

// Kick ends the logins to a machine, which stays connected, and tells how many
// there were.
func (o *Ops) Kick(ctx context.Context, by int64, name string) (int, error) {
	m, err := o.findFor(ctx, by, name, ActionKick, store.StatusActive)
	if err != nil {
		return 0, err
	}
	n := o.live.DropSessions(m.ID)
	if n == 0 {
		return 0, nil
	}
	return n, o.store.AddEvent(ctx, store.NewEvent{At: time.Now(), Kind: store.EventKicked, PersonID: by, MachineID: m.ID, Detail: map[string]any{"count": n}})
}

// Check checks the machine's sshd now. That it does not answer, or that the
// machine is offline, is a result, not an error. Members may do it, too.
func (o *Ops) Check(ctx context.Context, by int64, name string) (Machine, error) {
	m, err := o.Machine(ctx, by, name)
	if err != nil {
		return m, err
	}
	if m.Status != store.StatusActive {
		return Machine{}, statusError(ActionCheck, m.Machine)
	}
	if _, err := o.live.Check(ctx, m.ID); err != nil {
		return Machine{}, err
	}
	return o.Machine(ctx, by, name)
}

// KnownHosts has a line for each host key of the machines that were let in and
// that by may log in to, for the known_hosts file of ssh.
func (o *Ops) KnownHosts(ctx context.Context, by int64) ([]string, error) {
	rows, err := o.store.MachinesFor(ctx, by, false)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, m := range rows {
		if m.Status != store.StatusActive {
			continue
		}
		for _, key := range m.HostKeys {
			lines = append(lines, m.Name+names.Suffix+" "+key)
		}
	}
	return lines, nil
}
