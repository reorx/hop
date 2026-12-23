package cli

import (
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// These types are the promise of --json: fields may be added, never changed.

type jsonShow struct {
	Machine jsonMachine  `json:"machine"`
	Access  []jsonAccess `json:"access,omitzero"` // nil for members, like the events
	Events  []jsonEvent  `json:"events,omitzero"`
}

type jsonAccess struct {
	Person string `json:"person"`
	Via    string `json:"via"` // admin group machine
}

type jsonMachine struct {
	Name      string        `json:"name"`
	Status    string        `json:"status"` // invited pending connecting online unresponsive offline revoked
	Since     time.Time     `json:"since"`
	Group     string        `json:"group,omitempty"`
	Note      string        `json:"note,omitempty"`
	Mode      string        `json:"mode"` // dial direct
	Address   string        `json:"address,omitempty"`
	User      string        `json:"user"`
	ExpiresAt *time.Time    `json:"expires_at,omitempty"`
	SSHD      *jsonSSHD     `json:"sshd,omitempty"`
	Sessions  []jsonSession `json:"sessions"`
	System    *jsonSystem   `json:"system,omitempty"`

	AlertAfter      string     `json:"alert_after,omitempty"`       // 12h, 90m, never; missing for the default
	InviteExpiresAt *time.Time `json:"invite_expires_at,omitempty"` // only while invited
}

type jsonSSHD struct {
	OK        bool      `json:"ok"`
	HostKeyOK bool      `json:"host_key_ok"`
	Refused   string    `json:"refused,omitempty"`
	CheckedAt time.Time `json:"checked_at"`

	Unreachable bool `json:"unreachable,omitempty"` // hop could not connect to it, only if mode is direct
}

type jsonSession struct {
	Person    string    `json:"person"`
	StartedAt time.Time `json:"started_at"`
}

type jsonSystem struct {
	Hostname string `json:"hostname,omitempty"`
	OS       string `json:"os,omitempty"`
	Arch     string `json:"arch,omitempty"`
	IP       string `json:"ip,omitempty"`
	Startup  string `json:"startup,omitempty"` // service cron manual; missing if it is a system service
}

type jsonEvent struct {
	At      time.Time      `json:"at"`
	Kind    string         `json:"kind"`
	Machine string         `json:"machine,omitempty"`
	Person  string         `json:"person,omitempty"`
	Detail  map[string]any `json:"detail,omitempty"`
}

type jsonPerson struct {
	Name      string          `json:"name"`
	Role      string          `json:"role"` // admin member
	Groups    []string        `json:"groups,omitempty"`
	Machines  []string        `json:"machines,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
	Keys      []jsonPersonKey `json:"keys"`
}

type jsonPersonKey struct {
	Fingerprint string     `json:"fingerprint"`
	Type        string     `json:"type"`
	Comment     string     `json:"comment,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
}

type jsonWebLink struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// jsonTime is in UTC and whole seconds, the only form that fromdate of jq reads.
func jsonTime(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

func jsonTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	return new(jsonTime(*t))
}

func machineToJSON(m ops.Machine) jsonMachine {
	j := jsonMachine{
		Name: m.Name, Status: string(m.State), Since: jsonTime(m.Since), Group: m.Group, Note: m.Note, Mode: m.Mode, Address: m.Address, User: m.LoginUser,
		ExpiresAt: jsonTimePtr(m.ExpiresAt), Sessions: []jsonSession{},
		AlertAfter: alertAfter(m.AlertAfter),
	}
	if c := m.Check; c != nil {
		j.SSHD = &jsonSSHD{c.OK, c.HostKeyOK, c.Refused, jsonTime(c.At), c.Unreachable}
	}
	for _, l := range m.Logins {
		j.Sessions = append(j.Sessions, jsonSession{l.Person, jsonTime(l.StartedAt)})
	}
	if m.EnrolledAt != nil && !m.Direct() { // members are not told, and a direct one has not told hop
		j.System = &jsonSystem{m.Hostname, m.OS, m.Arch, m.IP, m.Startup}
	}
	if m.State == ops.StateInvited {
		j.InviteExpiresAt = jsonTimePtr(m.InviteExpiresAt)
	}
	return j
}

// alertAfter writes a duration the way that people give it: in the largest unit
// that fits.
func alertAfter(d *time.Duration) string {
	switch {
	case d == nil:
		return ""
	case *d == 0:
		return "never"
	case *d%time.Hour == 0:
		return fmt.Sprintf("%dh", *d/time.Hour)
	case *d%time.Minute == 0:
		return fmt.Sprintf("%dm", *d/time.Minute)
	}
	return fmt.Sprintf("%ds", *d/time.Second)
}

func accessToJSON(access []ops.PersonMachine) []jsonAccess {
	out := []jsonAccess{}
	for _, l := range access {
		out = append(out, jsonAccess{l.Person, l.Via})
	}
	return out
}

func eventsToJSON(events []store.Event) []jsonEvent {
	out := []jsonEvent{}
	for _, e := range events {
		out = append(out, jsonEvent{jsonTime(e.At), e.Kind, e.Machine, e.Person, detailToJSON(e.Detail)})
	}
	return out
}

// detailToJSON gives the times in a detail, all named …_at, the form of the others.
func detailToJSON(detail map[string]any) map[string]any {
	detail = maps.Clone(detail)
	for key, value := range detail {
		s, _ := value.(string)
		if t, err := time.Parse(time.RFC3339, s); err == nil && strings.HasSuffix(key, "_at") {
			detail[key] = jsonTime(t)
		}
	}
	return detail
}

func peopleToJSON(people []store.Person) []jsonPerson {
	out := []jsonPerson{}
	for _, p := range people {
		j := jsonPerson{p.Name, p.Role, p.Groups, p.Machines, jsonTime(p.CreatedAt), []jsonPersonKey{}}
		for _, k := range p.Keys {
			j.Keys = append(j.Keys, jsonPersonKey{k.Fingerprint, keyType(k), k.Comment, jsonTime(k.CreatedAt), jsonTimePtr(k.LastUsedAt)})
		}
		out = append(out, j)
	}
	return out
}

func keyType(k store.PersonKey) string {
	name, _, _ := strings.Cut(k.PublicKey, " ")
	return name
}
