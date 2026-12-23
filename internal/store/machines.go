package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// Machine statuses.
const (
	StatusInvited = "invited" // the invite code has not been used yet
	StatusPending = "pending" // enrolled, waiting for the check code
	StatusActive  = "active"
	StatusRevoked = "revoked"
)

// Values of Machine.Mode.
const (
	ModeDial   = "dial"   // the machine connects to hop
	ModeDirect = "direct" // hop connects to the machine
)

// Reasons in Machine.RevokeReason.
const (
	RevokeManual  = "manual"
	RevokeRefused = "refused"
	RevokeExpired = "expired"
)

// Values of Machine.Startup.
const (
	StartupService = "service" // a systemd service of the login user's own
	StartupCron    = "cron"
	StartupManual  = "manual" // somebody has to log in and start it
)

type Machine struct {
	ID              int64
	Name            string
	Group           string
	Note            string
	Status          string
	Mode            string
	Address         string // host:port, only for ModeDirect
	LoginUser       string
	Startup         string // how it dials in again after a restart if LoginUser has installed it; empty if root has, or if ModeDirect
	InviteExpiresAt *time.Time
	PublicKey       string // "type base64", empty until enrolled; see Key
	Fingerprint     string // SHA256:…, empty until enrolled
	HostKeys        []string
	Hostname        string
	OS              string
	Arch            string
	EnrolledIP      string
	ExpiresAt       *time.Time
	AlertAfter      *time.Duration // how long it may be away before people are told: nil is the default, 0 is never
	CreatedAt       time.Time      // of the latest invitation, or of when a ModeDirect one was added
	EnrolledAt      *time.Time
	ConfirmedAt     *time.Time
	RevokedAt       *time.Time
	RevokeReason    string
}

// CanConnect is the rule for hop and a machine to be connected, whichever of them
// does it. It holds from the very moment of expiry, before ExpireDue has changed
// the status.
func (m Machine) CanConnect(now time.Time) bool {
	return m.Status == StatusActive && !m.expired(now)
}

func (m Machine) expired(now time.Time) bool {
	return m.ExpiresAt != nil && !now.Before(*m.ExpiresAt)
}

// Key parses PublicKey.
func (m Machine) Key() (ssh.PublicKey, error) {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(m.PublicKey))
	return key, err
}

// Invitation describes a machine that has not enrolled yet. CodeHash comes from
// names.HashInviteCode.
type Invitation struct {
	Name          string
	Group         string
	Note          string
	LoginUser     string
	ExpiresAt     *time.Time
	CodeHash      string
	CodeExpiresAt time.Time
}

// Direct describes a machine that hop connects to. Making sure that it is at the
// address and has the host keys is up to the caller.
type Direct struct {
	Name      string
	Group     string
	Note      string
	LoginUser string
	ExpiresAt *time.Time
	Address   string // host:port
	HostKeys  []ssh.PublicKey
}

// Enrollment is what a machine reports about itself. Hostname, OS and Arch are
// stored as given and come from a machine nobody has checked yet. User and Startup
// are only set if the machine was not set up as a system service: then it lets
// nobody log in but User, who has run the script. InsteadOf is the login user of the
// invitation if the person at the machine agreed to replace it with User. Which one
// may be replaced is up to the caller.
type Enrollment struct {
	CodeHash string
	Key      ssh.PublicKey
	HostKeys []ssh.PublicKey
	Hostname string
	OS       string
	Arch     string
	IP       string

	User, Startup, InsteadOf string
}

// OtherUserError is a machine that lets somebody log in who is not the one that the
// invitation is for, which is User.
type OtherUserError struct{ Name, User string }

func (e *OtherUserError) Error() string {
	return "the invitation for " + e.Name + " is for logging in as " + e.User
}

// MachineUpdate changes the fields that are not nil. A zero ExpiresAt removes
// the expiry, and a negative AlertAfter goes back to the default.
type MachineUpdate struct {
	Group      *string
	Note       *string
	ExpiresAt  *time.Time
	Address    *string
	AlertAfter *time.Duration // in whole seconds
}

const machineColumns = `id, name, group_name, note, status, mode, address, login_user, COALESCE(startup, ''), invite_expires_at,
	COALESCE(public_key, ''), COALESCE(fingerprint, ''), host_keys, hostname, os, arch, enrolled_ip,
	expires_at, alert_after, created_at, enrolled_at, confirmed_at, revoked_at, revoke_reason`

func scanMachine(rows *sql.Rows) (m Machine, err error) {
	var hostKeys string
	var alertAfter *int64
	err = rows.Scan(&m.ID, &m.Name, &m.Group, &m.Note, &m.Status, &m.Mode, &m.Address, &m.LoginUser, &m.Startup, intoPtr(&m.InviteExpiresAt),
		&m.PublicKey, &m.Fingerprint, &hostKeys, &m.Hostname, &m.OS, &m.Arch, &m.EnrolledIP,
		intoPtr(&m.ExpiresAt), &alertAfter, into(&m.CreatedAt), intoPtr(&m.EnrolledAt), intoPtr(&m.ConfirmedAt), intoPtr(&m.RevokedAt), &m.RevokeReason)
	if hostKeys != "" {
		m.HostKeys = strings.Split(hostKeys, "\n")
	}
	if alertAfter != nil {
		m.AlertAfter = new(time.Duration(*alertAfter) * time.Second)
	}
	return m, err
}

// machines runs a query for whole rows; rest is what follows FROM machines.
func machines(ctx context.Context, q querier, rest string, args ...any) ([]Machine, error) {
	return collect(ctx, q, scanMachine, "SELECT "+machineColumns+" FROM machines "+rest, args...)
}

func (s *Store) MachineByID(ctx context.Context, id int64) (Machine, error) {
	return first(machines(ctx, s.db, "WHERE id = ?", id))
}

// MachineByName finds the machine that has the name now, or else the one that
// was the last to have it and is revoked.
func (s *Store) MachineByName(ctx context.Context, name string) (Machine, error) {
	return s.MachineFor(ctx, 0, name)
}

// MachineByFingerprint also finds revoked machines.
func (s *Store) MachineByFingerprint(ctx context.Context, fingerprint string) (Machine, error) {
	return first(machines(ctx, s.db, "WHERE fingerprint = ?", fingerprint))
}

// ListMachines sorts by name.
func (s *Store) ListMachines(ctx context.Context, withRevoked bool) ([]Machine, error) {
	return s.MachinesFor(ctx, 0, withRevoked)
}

// Invite adds a machine, or replaces an invitation for the same name that has
// not been used: all its settings, its code and its creation time. It returns
// ErrNameTaken once a machine has enrolled under the name.
func (s *Store) Invite(ctx context.Context, in Invitation, by int64, at time.Time) (m Machine, c AccessChange, err error) {
	m, err = s.changeMachine(ctx, func(tx *sql.Tx) (id int64, err error) {
		c, err = change(ctx, tx, by, "m.name = ?", in.Name, func() error {
			id, err = inviteMachine(ctx, tx, in, by, at)
			return err
		})
		return id, err
	})
	return m, c, err
}

func inviteMachine(ctx context.Context, tx *sql.Tx, in Invitation, by int64, at time.Time) (int64, error) {
	id, err := putInvitation(ctx, tx, in, at)
	if err != nil {
		return 0, err
	}
	return id, addEvent(ctx, tx, NewEvent{At: at, Kind: EventInvited, PersonID: by, MachineID: id,
		Detail: beginning(in.LoginUser, in.Group, in.ExpiresAt)})
}

// beginning is what is recorded about a machine that is new.
func beginning(loginUser, group string, expiresAt *time.Time) map[string]any {
	detail := map[string]any{"user": loginUser}
	if group != "" {
		detail["group"] = group
	}
	if expiresAt != nil {
		detail["expires_at"] = expiresAt.UTC().Format(time.RFC3339)
	}
	return detail
}

// AddDirect adds a machine that hop connects to. It is let in from the start. It
// returns ErrNameTaken even if there is only an invitation for the name: somebody
// may be about to use that.
func (s *Store) AddDirect(ctx context.Context, d Direct, by int64, at time.Time) (m Machine, c AccessChange, err error) {
	m, err = s.changeMachine(ctx, func(tx *sql.Tx) (id int64, err error) {
		c, err = change(ctx, tx, by, "m.name = ?", d.Name, func() error {
			id, err = addDirect(ctx, tx, d, by, at)
			return err
		})
		return id, err
	})
	return m, c, err
}

func addDirect(ctx context.Context, tx *sql.Tx, d Direct, by int64, at time.Time) (int64, error) {
	switch _, err := first(machines(ctx, tx, "WHERE name = ? AND status <> 'revoked'", d.Name)); {
	case err == nil:
		return 0, ErrNameTaken
	case !errors.Is(err, ErrNotFound):
		return 0, err
	}
	now := formatTime(at)
	id, err := insertedID(tx.ExecContext(ctx, `
INSERT INTO machines (name, group_name, note, login_user, expires_at, mode, address, host_keys, status, created_at, enrolled_at, confirmed_at)
VALUES (?, ?, ?, ?, ?, 'direct', ?, ?, 'active', ?, ?, ?)`,
		d.Name, d.Group, d.Note, d.LoginUser, formatTimePtr(d.ExpiresAt), d.Address, keyTexts(d.HostKeys), now, now, now))
	if err != nil {
		return 0, err
	}
	detail := beginning(d.LoginUser, d.Group, d.ExpiresAt)
	detail["address"] = d.Address
	return id, addEvent(ctx, tx, NewEvent{At: at, Kind: EventAdded, PersonID: by, MachineID: id, Detail: detail})
}

// keyTexts is how host keys are stored.
func keyTexts(keys []ssh.PublicKey) string {
	lines := make([]string, len(keys))
	for i, k := range keys {
		lines[i] = keyText(k)
	}
	return strings.Join(lines, "\n")
}

func putInvitation(ctx context.Context, tx *sql.Tx, in Invitation, at time.Time) (int64, error) {
	current, err := first(machines(ctx, tx, "WHERE name = ? AND status <> 'revoked'", in.Name))
	values := []any{in.Name, in.Group, in.Note, in.LoginUser, in.CodeHash, formatTime(in.CodeExpiresAt), formatTimePtr(in.ExpiresAt), formatTime(at)}
	switch {
	case errors.Is(err, ErrNotFound):
		return insertedID(tx.ExecContext(ctx, `
INSERT INTO machines (name, group_name, note, login_user, invite_hash, invite_expires_at, expires_at, created_at, status)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'invited')`, values...))
	case err != nil:
		return 0, err
	case current.Status != StatusInvited:
		return 0, ErrNameTaken
	}
	_, err = tx.ExecContext(ctx, `
UPDATE machines SET name = ?, group_name = ?, note = ?, login_user = ?, invite_hash = ?, invite_expires_at = ?, expires_at = ?, created_at = ?
WHERE id = ?`, append(values, current.ID)...)
	return current.ID, err
}

// Enroll uses up an invite code and ties the machine to its key. The same key
// presenting the same code again gets the same machine back, without another
// event: its first answer may have been lost. Any other code that does not work
// is ErrInvalidCode. A key that somebody has is a *KeyInUseError, and a user who
// does not fit is an *OtherUserError; both leave the code usable.
func (s *Store) Enroll(ctx context.Context, e Enrollment, at time.Time) (Machine, error) {
	return s.changeMachine(ctx, func(tx *sql.Tx) (int64, error) {
		m, err := first(machines(ctx, tx, "WHERE invite_hash = ?", e.CodeHash))
		if errors.Is(err, ErrNotFound) || err == nil && (m.Status == StatusRevoked || m.expired(at)) {
			return 0, ErrInvalidCode
		}
		if err != nil {
			return 0, err
		}
		if m.Status != StatusInvited {
			if m.Fingerprint != ssh.FingerprintSHA256(e.Key) {
				return 0, ErrInvalidCode
			}
			return m.ID, nil
		}
		if !at.Before(*m.InviteExpiresAt) {
			return 0, ErrInvalidCode
		}
		return m.ID, enroll(ctx, tx, m, e, at)
	})
}

func enroll(ctx context.Context, tx *sql.Tx, m Machine, e Enrollment, at time.Time) error {
	key, fingerprint, err := claimKey(ctx, tx, e.Key)
	if err != nil {
		return err
	}
	detail := map[string]any{"ip": e.IP, "hostname": e.Hostname, "os": e.OS, "arch": e.Arch}
	loginUser := m.LoginUser
	if e.User != "" {
		loginUser = e.User
		detail["user"], detail["startup"] = e.User, e.Startup
	}
	if loginUser != m.LoginUser {
		if m.LoginUser != e.InsteadOf {
			return &OtherUserError{Name: m.Name, User: m.LoginUser}
		}
		detail["instead_of"] = m.LoginUser
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE machines SET status = 'pending', login_user = ?, startup = NULLIF(?, ''), public_key = ?, fingerprint = ?, host_keys = ?, hostname = ?, os = ?, arch = ?, enrolled_ip = ?, enrolled_at = ?
WHERE id = ?`, loginUser, e.Startup, key, fingerprint, keyTexts(e.HostKeys), e.Hostname, e.OS, e.Arch, e.IP, formatTime(at), m.ID); err != nil {
		return err
	}
	return addEvent(ctx, tx, NewEvent{At: at, Kind: EventEnrolled, MachineID: m.ID, Detail: detail})
}

// SetStartup notes that a machine now starts in another way. It does nothing if root
// has installed a system service there, and is not recorded as an event.
func (s *Store) SetStartup(ctx context.Context, id int64, startup string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE machines SET startup = ? WHERE id = ? AND startup IS NOT NULL", startup, id)
	return err
}

// Confirm lets a pending machine in. Comparing the check code is up to the caller.
func (s *Store) Confirm(ctx context.Context, id, by int64, at time.Time) (AccessChange, error) {
	return s.setStatus(ctx, id, []string{StatusPending}, "status = 'active', confirmed_at = ?", []any{formatTime(at)},
		NewEvent{At: at, Kind: EventConfirmed, PersonID: by})
}

// Refuse revokes a machine that is waiting for confirmation.
func (s *Store) Refuse(ctx context.Context, id, by int64, at time.Time) (AccessChange, error) {
	return s.setStatus(ctx, id, []string{StatusPending}, revocation, []any{formatTime(at), RevokeRefused},
		NewEvent{At: at, Kind: EventRefused, PersonID: by})
}

// Revoke revokes a machine in any other status. That it was granted to somebody by
// itself ends with it.
func (s *Store) Revoke(ctx context.Context, id, by int64, at time.Time) (AccessChange, error) {
	return s.setStatus(ctx, id, notRevoked, revocation, []any{formatTime(at), RevokeManual},
		NewEvent{At: at, Kind: EventRevoked, PersonID: by})
}

var notRevoked = []string{StatusInvited, StatusPending, StatusActive}

const revocation = "status = 'revoked', revoked_at = ?, revoke_reason = ?"

// UpdateMachine changes a machine that is not revoked.
func (s *Store) UpdateMachine(ctx context.Context, id int64, u MachineUpdate, by int64, at time.Time) (c AccessChange, err error) {
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
		c, err = change(ctx, tx, by, "m.id = ?", id, func() error { return updateMachine(ctx, tx, id, u, by, at) })
		return err
	})
	return c, err
}

func updateMachine(ctx context.Context, tx *sql.Tx, id int64, u MachineUpdate, by int64, at time.Time) error {
	var sets []string
	var args []any
	detail := map[string]any{}
	set := func(column string, arg any, field string, recorded any) {
		sets, args = append(sets, column+" = ?"), append(args, arg)
		detail[field] = recorded
	}
	if u.Group != nil {
		set("group_name", *u.Group, "group", *u.Group)
	}
	if u.Note != nil {
		set("note", *u.Note, "note", *u.Note)
	}
	if u.Address != nil {
		set("address", *u.Address, "address", *u.Address)
	}
	switch {
	case u.ExpiresAt == nil:
	case u.ExpiresAt.IsZero():
		set("expires_at", nil, "expires_at", nil)
	default:
		set("expires_at", formatTime(*u.ExpiresAt), "expires_at", u.ExpiresAt.UTC().Format(time.RFC3339))
	}
	switch {
	case u.AlertAfter == nil:
	case *u.AlertAfter < 0:
		set("alert_after", nil, "alert_after", nil)
	default:
		seconds := int64(*u.AlertAfter / time.Second)
		set("alert_after", seconds, "alert_after", seconds)
	}
	if len(sets) == 0 {
		return nil
	}
	return setStatus(ctx, tx, id, notRevoked, strings.Join(sets, ", "), args,
		NewEvent{At: at, Kind: EventUpdated, PersonID: by, Detail: detail})
}

// NextExpiry is the earliest time at which ExpireDue will find a machine, or nil.
func (s *Store) NextExpiry(ctx context.Context) (at *time.Time, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT MIN(expires_at) FROM machines WHERE status <> 'revoked'").Scan(intoPtr(&at))
	return at, err
}

// ExpireDue revokes every machine whose time is up at the given moment and
// returns them, for the caller to disconnect.
func (s *Store) ExpireDue(ctx context.Context, at time.Time) ([]Machine, error) {
	var due []Machine
	err := inTx(ctx, s.db, func(tx *sql.Tx) (err error) {
		due, err = collect(ctx, tx, scanMachine, `
UPDATE machines SET `+revocation+` WHERE status <> 'revoked' AND expires_at <= ?
RETURNING `+machineColumns, formatTime(at), RevokeExpired, formatTime(at))
		if err != nil {
			return err
		}
		for _, m := range due {
			if err := addEvent(ctx, tx, NewEvent{At: at, Kind: EventExpired, MachineID: m.ID}); err != nil {
				return err
			}
		}
		return dropGrantsOfRevoked(ctx, tx)
	})
	if err != nil {
		return nil, err
	}
	return due, nil
}

// changeMachine returns the machine as fn left it.
func (s *Store) changeMachine(ctx context.Context, fn func(*sql.Tx) (int64, error)) (m Machine, err error) {
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
		id, err := fn(tx)
		if err != nil {
			return err
		}
		m, err = first(machines(ctx, tx, "WHERE id = ?", id))
		return err
	})
	return m, err
}

// setStatus is a change of one machine; see the function setStatus.
func (s *Store) setStatus(ctx context.Context, id int64, from []string, set string, args []any, e NewEvent) (c AccessChange, err error) {
	err = inTx(ctx, s.db, func(tx *sql.Tx) error {
		c, err = change(ctx, tx, e.PersonID, "m.id = ?", id, func() error { return setStatus(ctx, tx, id, from, set, args, e) })
		return err
	})
	return c, err
}

// setStatus applies set to a machine and records e, if its status is one of from.
func setStatus(ctx context.Context, tx *sql.Tx, id int64, from []string, set string, args []any, e NewEvent) error {
	m, err := first(machines(ctx, tx, "WHERE id = ?", id))
	if err != nil {
		return err
	}
	if !slices.Contains(from, m.Status) {
		return ErrWrongStatus
	}
	if _, err := tx.ExecContext(ctx, "UPDATE machines SET "+set+" WHERE id = ?", append(args, id)...); err != nil {
		return err
	}
	if err := dropGrantsOfRevoked(ctx, tx); err != nil {
		return err
	}
	e.MachineID = id
	return addEvent(ctx, tx, e)
}
