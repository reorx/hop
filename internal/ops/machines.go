package ops

import (
	"context"
	"errors"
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
	NeverConnected bool       // offline since it was confirmed: the first connection is still to come
	Check          *hub.Check // nil unless connected and checked
	Logins         []hub.Login
	IP             string // where it is connected from, or else enrolled from
}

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

// Machines sorts by name.
func (o *Ops) Machines(ctx context.Context, withRevoked bool) ([]Machine, error) {
	rows, err := o.store.ListMachines(ctx, withRevoked)
	if err != nil {
		return nil, err
	}
	return o.view(ctx, rows)
}

// Machine finds the machine that has the name now, or else the last revoked one
// that had it.
func (o *Ops) Machine(ctx context.Context, name string) (Machine, error) {
	name, err := names.ParseHost(name)
	if err != nil {
		return Machine{}, &InputError{FieldName, err}
	}
	row, err := o.store.MachineByName(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return Machine{}, &NotFoundError{Machine: name}
	}
	if err != nil {
		return Machine{}, err
	}
	return o.viewOne(ctx, row)
}

// MachineByID also finds the older ones of several revoked machines that had the
// same name.
func (o *Ops) MachineByID(ctx context.Context, id int64) (Machine, error) {
	row, err := o.store.MachineByID(ctx, id)
	if err != nil {
		return Machine{}, err
	}
	return o.viewOne(ctx, row)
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
		m.Since, m.NeverConnected = *m.ConfirmedAt, true
	default:
		m.Since = lastOffline
	}
}

// find is Machine for an action that needs one of the given statuses.
func (o *Ops) find(ctx context.Context, name, action string, statuses ...string) (Machine, error) {
	m, err := o.Machine(ctx, name)
	if err != nil {
		return m, err
	}
	for _, s := range statuses {
		if m.Status == s {
			return m, nil
		}
	}
	return Machine{}, &StatusError{action, m.Name, m.Status}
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
	return &StatusError{action, now.Name, now.Status}
}

type InviteOptions struct {
	Settings
	User *string // who to log in as, "root" unless set
}

type Invitation struct {
	Machine  Machine
	Code     string // is not stored and cannot be had again
	Command  string // to run as root on the machine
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
	row, err := o.store.Invite(ctx, in, by, now)
	if errors.Is(err, store.ErrNameTaken) { // it has enrolled in the meantime
		_, _, err = o.earlierInvitation(ctx, name)
	}
	if err != nil {
		return Invitation{}, err
	}
	o.lookAgain()
	m, err := o.viewOne(ctx, row)
	return Invitation{Machine: m, Code: code, Command: o.ScriptCommand(code), Replaced: replaced}, err
}

// earlierInvitation finds an invitation to replace. It is a StatusError if a
// machine has the name.
func (o *Ops) earlierInvitation(ctx context.Context, name string) (earlier store.Machine, found bool, err error) {
	earlier, err = o.store.MachineByName(ctx, name)
	switch {
	case errors.Is(err, store.ErrNotFound), err == nil && earlier.Status == store.StatusRevoked:
		return store.Machine{LoginUser: defaultUser}, false, nil
	case err == nil && earlier.Status != store.StatusInvited:
		return earlier, false, &StatusError{ActionInvite, name, earlier.Status}
	}
	return earlier, true, err
}

const checkCodeLength = 16

// Confirm lets a machine in if code is the check code of its key. Nothing tells
// the right code: whoever could see it would copy it instead of asking the
// person at the machine.
func (o *Ops) Confirm(ctx context.Context, by int64, name, code string) (Machine, error) {
	m, err := o.find(ctx, name, ActionConfirm, store.StatusPending)
	if err != nil {
		return m, err
	}
	key, err := m.Key()
	if err != nil {
		return Machine{}, err
	}
	now := time.Now()
	if !names.MatchCheckCode(key, code) {
		if n := codeLength(code); n != checkCodeLength {
			return Machine{}, badInput(FieldCode, "核对码是 %d 位，收到的是 %d 位", checkCodeLength, n)
		}
		if err := o.store.AddEvent(ctx, store.NewEvent{At: now, Kind: store.EventCodeMismatch, PersonID: by, MachineID: m.ID}); err != nil {
			return Machine{}, err
		}
		return Machine{}, ErrCodeMismatch
	}
	if err := o.store.Confirm(ctx, m.ID, by, now); err != nil {
		return Machine{}, o.changed(ctx, m, ActionConfirm, err)
	}
	return o.MachineByID(ctx, m.ID)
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

// Refuse turns away a machine that waits for confirmation, for good.
func (o *Ops) Refuse(ctx context.Context, by int64, name string) (Machine, error) {
	m, err := o.find(ctx, name, ActionRefuse, store.StatusPending)
	if err != nil {
		return m, err
	}
	if err := o.store.Refuse(ctx, m.ID, by, time.Now()); err != nil {
		return Machine{}, o.changed(ctx, m, ActionRefuse, err)
	}
	return o.MachineByID(ctx, m.ID)
}

// Revoke disconnects a machine and everybody logged in to it, and refuses its key
// for good. It returns the machine as it was before.
func (o *Ops) Revoke(ctx context.Context, by int64, name string) (Machine, error) {
	m, err := o.find(ctx, name, ActionRevoke, store.StatusInvited, store.StatusPending, store.StatusActive)
	if err != nil {
		return m, err
	}
	if err := o.store.Revoke(ctx, m.ID, by, time.Now()); err != nil {
		return Machine{}, o.changed(ctx, m, ActionRevoke, err)
	}
	if m.Active() {
		o.live.DropMachine(m.ID, store.ReasonRevoked)
	}
	return m, nil
}

// Update changes settings and tells which of them were different before.
func (o *Ops) Update(ctx context.Context, by int64, name string, s Settings) (Machine, store.MachineUpdate, error) {
	none := store.MachineUpdate{}
	m, err := o.find(ctx, name, ActionUpdate, store.StatusInvited, store.StatusPending, store.StatusActive)
	if err != nil {
		return m, none, err
	}
	now := time.Now()
	u, err := s.update(now)
	if err != nil {
		return Machine{}, none, err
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
	if u == none {
		return m, u, nil
	}
	if err := o.store.UpdateMachine(ctx, m.ID, u, by, now); err != nil {
		return Machine{}, none, o.changed(ctx, m, ActionUpdate, err)
	}
	o.lookAgain()
	m, err = o.MachineByID(ctx, m.ID)
	return m, u, err
}

// Kick ends the logins to a machine, which stays connected, and tells how many
// there were.
func (o *Ops) Kick(ctx context.Context, by int64, name string) (int, error) {
	m, err := o.find(ctx, name, ActionKick, store.StatusActive)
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
// machine is offline, is a result, not an error.
func (o *Ops) Check(ctx context.Context, name string) (Machine, error) {
	m, err := o.find(ctx, name, ActionCheck, store.StatusActive)
	if err != nil {
		return m, err
	}
	if _, err := o.live.Check(ctx, m.ID); err != nil {
		return Machine{}, err
	}
	return o.MachineByID(ctx, m.ID)
}

// KnownHosts has a line for each host key of the machines that were let in, for
// the known_hosts file of ssh.
func (o *Ops) KnownHosts(ctx context.Context) ([]string, error) {
	rows, err := o.store.ListMachines(ctx, false)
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
