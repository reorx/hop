package main

import (
	"context"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/store"
)

// Everything here is made up. Addresses are from the ranges that are reserved for
// documentation, and names from example.com.

// Times are hours since the midnight at the beginning of the week that the pages
// show. That is six days ago, so today began at hour 144, and the demo
// starts at hour 159, at 15:00.
const present = 159.0

// Numbers of keys. Those of machines are 1 and 200 more than their index.
const (
	aliceKey  = 100
	aliceKey2 = 101
	bobKey    = 102
	wangKey   = 103
	carolKey  = 104
)

type span struct{ from, to float64 }

type login struct {
	who  string
	from float64
}

type machine struct {
	name, group, note string
	user              string // root if empty
	startup           string // of one that user has set up, without root
	until             string // a date
	alertAfter        time.Duration
	address           string // of one that hop connects to

	// Of the others: when the command was made and what enrolled with it.
	invited      float64
	host, os, ip string
	arch         string

	confirmed float64
	online    []span
	unwell    []span // sshd does not answer
	refused   string // what it says then
	badKey    bool

	state   hub.State // none if it is offline
	since   float64
	checked float64 // minutes ago
	logins  []login
}

func machines(day time.Time) []machine {
	nights := []span{{-16.78, -1.83}} // off every night
	for d := 0.0; d < 7; d++ {
		nights = append(nights, span{d*24 + 7.22, min(d*24+22.17, present)})
	}
	monthEnd := func(months int) string {
		return time.Date(day.Year(), day.Month()+time.Month(months)+1, 0, 0, 0, 0, 0, time.Local).Format(time.DateOnly)
	}
	return []machine{
		{name: "vendor-a", group: "供应商", note: "机房每晚断电，早上恢复", until: monthEnd(3), alertAfter: 12 * time.Hour,
			host: "edge-node-01", os: "openEuler 22.03", arch: "aarch64", ip: "203.0.113.17", confirmed: -1000, online: nights,
			state: hub.StateOnline, since: 151.22, checked: 3, logins: []login{{"alice", 158.03}}},
		{name: "vendor-b", group: "供应商", until: monthEnd(1), invited: 158.5,
			host: "edge-node-02", os: "Debian 12", arch: "x86_64", ip: "203.0.113.24"},
		{name: "vendor-c", group: "供应商", note: "等对方的运维下周一处理", invited: 154.3},
		{name: "relay-1", group: "现场", note: "中继服务器", user: "ubuntu",
			host: "relay-1", os: "Ubuntu 24.04", arch: "x86_64", ip: "198.51.100.8", confirmed: -380, online: []span{{-370, 1}, {1.02, present}},
			state: hub.StateOnline, since: 1.02, checked: 6, logins: []login{{"王工", 157.9}}},
		{name: "ctrl-0", group: "现场", note: "东门控制器",
			host: "ctrl-0", os: "Debian 12", arch: "aarch64", ip: "198.51.100.21", confirmed: -330, online: []span{{-329, present}}, unwell: []span{{61, 63.5}, {156.5, present}},
			state: hub.StateUnresponsive, since: 156.5, checked: 1},
		{name: "ctrl-1", group: "现场", note: "西门控制器",
			host: "ctrl-1", os: "Debian 12", arch: "aarch64", ip: "198.51.100.22", confirmed: -330, online: []span{{-329, 133.68}}},
		{name: "ctrl-2", group: "现场", invited: 108},
		{name: "web-1", group: "自有服务器", note: "应用服务器",
			host: "web-1", os: "AlmaLinux 9", arch: "x86_64", ip: "192.0.2.31", confirmed: -1000, online: []span{{-999, 152.9}, {153.2, present}}, badKey: true,
			state: hub.StateOnline, since: 153.2, checked: 4},
		{name: "web-2", group: "自有服务器", note: "应用服务器，备用",
			host: "web-2", os: "Debian 13", arch: "x86_64", ip: "192.0.2.32", confirmed: -1000, online: []span{{-370, present}}, unwell: []span{{158.87, present}}, refused: "Not allowed at this time",
			state: hub.StateUnresponsive, since: 158.87, checked: 2},
		{name: "db-1", group: "自有服务器", note: "数据库", until: day.AddDate(0, 0, 9).Format(time.DateOnly),
			host: "db-1", os: "AlmaLinux 9", arch: "x86_64", ip: "192.0.2.40", confirmed: 34, online: []span{{34.004, 61}, {61.6, present}},
			state: hub.StateOnline, since: 61.6, checked: 8, logins: []login{{"bob", 157.4}, {"alice", 158.7}}},
		{name: "cloud-1", group: "自有服务器", note: "官网", address: "cloud-1.example.com:22", confirmed: -300, online: []span{{-299.9, present}},
			state: hub.StateOnline, since: -299.9, checked: 4},
		{name: "cloud-2", note: "测试环境", address: "192.0.2.77:2222", confirmed: -290, online: []span{{-290, 157.2}},
			state: hub.StateOffline, checked: 1},
	}
}

type seeder struct {
	ctx    context.Context
	store  *store.Store
	live   *live
	week   time.Time // when the week began
	people map[string]int64
}

func (s *seeder) at(hours float64) time.Time {
	return s.week.Add(time.Duration(hours * float64(time.Hour)))
}

func (s *seeder) event(hours float64, kind string, person, machine int64, detail map[string]any) {
	check(s.store.AddEvent(s.ctx, store.NewEvent{At: s.at(hours), Kind: kind, PersonID: person, MachineID: machine, Detail: detail}))
}

// setUpWithoutRoot are the machines that deploy has set up if the demo is asked for
// that, with how they start.
var setUpWithoutRoot = map[string]string{"vendor-b": store.StartupService, "ctrl-1": store.StartupManual}

func seed(ctx context.Context, st *store.Store, l *live, at time.Time, withoutRoot bool) {
	s := &seeder{ctx: ctx, store: st, live: l, people: map[string]int64{},
		week: time.Date(at.Year(), at.Month(), at.Day()-6, 0, 0, 0, 0, time.Local)}
	started := map[string]any{"version": "0.1.0"}
	s.event(-1382.2, store.EventStarted, 0, 0, started)
	s.addPeople()
	s.event(1, store.EventStopped, 0, 0, nil)
	s.event(1.01, store.EventStarted, 0, 0, started)
	s.event(157, store.EventWebLogin, s.people["alice"], 0, map[string]any{"ip": "198.51.100.7"})
	for i, m := range machines(at) {
		if startup := setUpWithoutRoot[m.name]; withoutRoot && startup != "" {
			m.user, m.startup = "deploy", startup
		}
		if m.address != "" {
			s.addDirect(byte(i), m)
		} else {
			s.addDialIn(byte(i), m)
		}
	}
	s.addGone()
	must(st.EditAccess(ctx, s.people["王工"], store.AccessEdit{AddGroups: []string{"现场"}, AddMachines: []int64{must(st.MachineByName(ctx, "db-1")).ID}}, s.people["alice"], s.at(40.1)))
}

func (s *seeder) addPeople() {
	for _, p := range []struct {
		name    string
		key     byte
		comment string
		role    string
		joined  float64
		used    float64 // when the key was used last, if it was
	}{
		{"alice", aliceKey, "alice@laptop", store.RoleAdmin, -1382, 0},
		{"bob", bobKey, "bob@work", store.RoleAdmin, -1000, 157.4},
		{"王工", wangKey, "", "", -300, 157.9},
		{"alice", aliceKey2, "alice@desktop", "", 10.2, 90.33},
		{"carol", carolKey, "carol@home", "", 136.4, 136.52},
	} {
		person, _, err := s.store.AddPerson(s.ctx, p.name, key(p.key), p.comment, store.AccessEdit{Role: p.role}, s.people["alice"], s.at(p.joined))
		check(err)
		s.people[p.name] = person.ID
		if p.used != 0 {
			check(s.store.TouchKey(s.ctx, ssh.FingerprintSHA256(key(p.key)), s.at(p.used)))
		}
	}
}

func (s *seeder) wasOnline(id int64, ip string, spans []span, reason string) {
	for _, p := range spans {
		presence := must(s.store.StartPresence(s.ctx, id, ip, s.at(p.from)))
		if p.to < present {
			why := reason
			if p.to == 1 { // hop itself was stopped then
				why = "server_stop"
			}
			check(s.store.EndPresence(s.ctx, presence, why, s.at(p.to)))
		}
	}
}

func (m machine) loginUser() string {
	if m.user == "" {
		return "root"
	}
	return m.user
}

func (s *seeder) addDirect(i byte, m machine) {
	row, _, err := s.store.AddDirect(s.ctx, store.Direct{Name: m.name, Group: m.group, Note: m.note, LoginUser: m.loginUser(), Address: m.address,
		HostKeys: []ssh.PublicKey{key(200 + i)}}, s.people["alice"], s.at(m.confirmed))
	check(err)
	s.wasOnline(row.ID, "", m.online, "unreachable")
	s.live.set(row.ID, s.status(m))
}

func (s *seeder) status(m machine) hub.Status {
	st := hub.Status{State: m.state, RemoteIP: m.ip,
		Check: &hub.Check{OK: m.state == hub.StateOnline, HostKeyOK: !m.badKey, Refused: m.refused, At: s.at(present - m.checked/60)}}
	if m.state != hub.StateOffline {
		st.Since = s.at(m.since)
	}
	for _, l := range m.logins {
		st.Logins = append(st.Logins, hub.Login{PersonID: s.people[l.who], Person: l.who, StartedAt: s.at(l.from)})
	}
	return st
}

func (s *seeder) addDialIn(i byte, m machine) {
	alice := s.people["alice"]
	in := store.Invitation{Name: m.name, Group: m.group, Note: m.note, LoginUser: m.loginUser()}
	if m.until != "" {
		end := must(time.ParseInLocation(time.DateOnly, m.until, time.Local)).AddDate(0, 0, 1)
		in.ExpiresAt = &end
	}
	invited := m.invited
	if m.confirmed != 0 {
		invited = m.confirmed - 1
	}
	in.CodeHash, in.CodeExpiresAt = must(names.HashInviteCode(names.NewInviteCode())), s.at(invited+24)
	row, _, err := s.store.Invite(s.ctx, in, alice, s.at(invited))
	check(err)
	if m.host == "" {
		return
	}
	enrolled := invited + 0.2
	if m.confirmed == 0 {
		enrolled = 158.85
	}
	report := store.Enrollment{CodeHash: in.CodeHash, Key: key(i + 1), HostKeys: []ssh.PublicKey{key(200 + i)},
		Hostname: m.host, OS: m.os, Arch: m.arch, IP: m.ip}
	if m.startup != "" {
		report.User, report.Startup = m.user, m.startup
	}
	must(s.store.Enroll(s.ctx, report, s.at(enrolled)))
	if m.confirmed == 0 {
		return
	}
	must(s.store.Confirm(s.ctx, row.ID, alice, s.at(m.confirmed)))
	if m.alertAfter != 0 {
		must(s.store.UpdateMachine(s.ctx, row.ID, store.MachineUpdate{AlertAfter: &m.alertAfter}, alice, s.at(m.confirmed+1)))
	}
	s.wasOnline(row.ID, m.ip, m.online, "timeout")
	s.happened(row.ID, m)
	for _, l := range m.logins {
		must(s.store.StartSession(s.ctx, s.people[l.who], row.ID, "198.51.100.7", s.at(l.from)))
	}
	if m.state != "" {
		s.live.set(row.ID, s.status(m))
	}
}

// happened adds what the records of a machine say besides going on and off.
func (s *seeder) happened(id int64, m machine) {
	for _, u := range m.unwell {
		detail := map[string]any{}
		if m.refused != "" {
			detail["refused"] = m.refused
		}
		s.event(u.from, store.EventSSHDDown, 0, id, detail)
		if u.to < present {
			s.event(u.to, store.EventSSHDUp, 0, id, nil)
		}
	}
	if m.badKey {
		s.event(153.25, store.EventHostKeyChanged, 0, id, nil)
	}
	past := func(who string, from, to float64) {
		session := must(s.store.StartSession(s.ctx, s.people[who], id, "198.51.100.7", s.at(from)))
		check(s.store.EndSession(s.ctx, session, store.SessionEnd{At: s.at(to), Reason: "closed"}))
	}
	switch m.name {
	case "relay-1":
		s.event(57.1, store.EventKeyReused, 0, id, nil)
		past("王工", 154.57, 155.77)
	case "web-2":
		past("alice", 20, 21)
	case "ctrl-1":
		s.event(134.1, store.EventUpdated, s.people["alice"], id, map[string]any{"note": m.note})
	}
}

// addGone adds a machine that was revoked and one that has expired.
func (s *seeder) addGone() {
	alice := s.people["alice"]
	for i, m := range []struct {
		name, group, note string
		end               float64
		expires           bool
	}{
		{"old-nas", "自有服务器", "已经退役", 82.5, false},
		{"trial-1", "供应商", "", 72, true},
	} {
		in := store.Invitation{Name: m.name, Group: m.group, Note: m.note, LoginUser: "root",
			CodeHash: must(names.HashInviteCode(names.NewInviteCode())), CodeExpiresAt: s.at(-900)}
		if m.expires {
			end := s.at(m.end)
			in.ExpiresAt = &end
		}
		row, _, err := s.store.Invite(s.ctx, in, alice, s.at(-924))
		check(err)
		must(s.store.Enroll(s.ctx, store.Enrollment{CodeHash: in.CodeHash, Key: key(byte(50 + i)), HostKeys: []ssh.PublicKey{key(60)}, Hostname: m.name, OS: "Debian 12", Arch: "x86_64"}, s.at(-923)))
		must(s.store.Confirm(s.ctx, row.ID, alice, s.at(-922)))
		if m.expires {
			must(s.store.ExpireDue(s.ctx, s.at(m.end)))
		} else {
			must(s.store.Revoke(s.ctx, row.ID, alice, s.at(m.end)))
		}
	}
}
