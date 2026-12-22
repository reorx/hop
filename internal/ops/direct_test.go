package ops

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/store"
)

func (w *world) add(name string) Machine {
	w.Helper()
	m, err := w.ops.AddDirect(w.ctx, w.alice, name, name+".example.com", []byte(keyLine(200, "")), InviteOptions{})
	check(w.T, err)
	return m.Machine
}

// dump is everything in the database that can be seen from here.
func (w *world) dump() string {
	w.Helper()
	return fmt.Sprintf("%+v\n%+v", must(w.ops.Machines(w.ctx, 0, true)), must(w.store.Events(w.ctx, store.EventFilter{})))
}

func TestAddDirect(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.active("vendor-a", 1)
		w.into("vendor-a", "own")
		w.person("bob", 101, AccessEdit{AddGroups: []string{"own"}})
		w.person("carol", 102, AccessEdit{})
		keys := keyLine(200, "root@web-1") + "\n" + keyLine(201, "root@web-1") + "\n"
		got, err := w.ops.AddDirect(w.ctx, w.alice, "Web-1.hop", "Web-1.Example.com:2222", []byte(keys),
			InviteOptions{Settings: Settings{Group: new("own"), Until: new("2027-03-31"), Note: new("first floor")}, User: new("ubuntu")})
		check(t, err)
		bare := func(n byte) string { return strings.TrimSpace(keyLine(n, "")) }
		if want := []string{"web-1.example.com:2222 " + bare(200) + "," + bare(201)}; !reflect.DeepEqual(w.live.probed, want) {
			t.Errorf("looked at %q, want %q", w.live.probed, want)
		}
		if want := []string{"web-1 at web-1.example.com:2222"}; !reflect.DeepEqual(w.live.watched, want) {
			t.Errorf("watched %q", w.live.watched)
		}
		m := w.machine("web-1")
		if !m.Direct() || m.Address != "web-1.example.com:2222" || m.Group != "own" || m.LoginUser != "ubuntu" || m.Note != "first floor" ||
			LastDay(*m.ExpiresAt) != "2027-03-31" || !reflect.DeepEqual(m.HostKeys, []string{bare(200), bare(201)}) ||
			m.State != StateOnline || m.Check == nil || m.IP != "" || !m.EnrolledAt.Equal(noon) {
			t.Errorf("%+v", m)
		}
		if !reflect.DeepEqual(got.Machine, m) {
			t.Errorf("the result is %+v\nand then %+v", got.Machine, m)
		}
		const who = "alice web-1 admin as ubuntu, bob web-1 group as ubuntu"
		w.wantChange("adding", got.Access, wantChange{now: who, gained: who, install: "--machine web-1: ubuntu@web-1.hop"})
		if !strings.HasSuffix(w.kinds(), " added") {
			t.Errorf("events: %s", w.kinds())
		}
		if lines := must(w.ops.KnownHosts(w.ctx, w.alice)); !slices.Contains(lines, "web-1.hop "+bare(200)) || !slices.Contains(lines, "web-1.hop "+bare(201)) {
			t.Errorf("known hosts: %q", lines)
		}
	})
}

func TestAddDirectChecksItsInputBeforeItConnects(t *testing.T) {
	key := keyLine(200, "")
	inWorld(t, noon, func(w *world) {
		w.invite("invited", InviteOptions{})
		w.pending("pending", 1)
		w.active("active", 2)
		w.add("direct")
		w.live.probed, w.live.watched = nil, nil
		before := w.dump()
		for _, c := range []struct {
			name, address, keys string
			options             InviteOptions
			field, says         string
		}{
			{"no_name", "a.example.com", key, InviteOptions{}, FieldName, "机器名只能用"},
			{"a", "", key, InviteOptions{}, FieldAddress, "没有写"},
			{"a", "a.example.com", key, InviteOptions{User: new("a b")}, FieldUser, "登录用户"},
			{"a", "a.example.com", key, InviteOptions{Settings: Settings{Until: new("2026-12-21")}}, FieldUntil, "不能早于今天"},
			{"a", "a.example.com", key, InviteOptions{Settings: Settings{Group: new("a b")}}, FieldGroup, "分组"},
			{"a", "a.example.com", "", InviteOptions{}, FieldHostKey, "没有收到主机公钥"},
			{"invited", "a.example.com", key, InviteOptions{}, "", "invited 已经有一条接入命令"},
			{"pending", "a.example.com", key, InviteOptions{}, "", "pending 已经执行过接入命令"},
			{"active", "a.example.com", key, InviteOptions{}, "", "已经有一台叫 active 的机器"},
			{"direct", "a.example.com", key, InviteOptions{}, "", "已经有一台叫 direct 的机器"},
		} {
			_, err := w.ops.AddDirect(w.ctx, w.alice, c.name, c.address, []byte(c.keys), c.options)
			var bad *InputError
			var status *StatusError
			if err == nil || !strings.Contains(err.Error(), c.says) || errors.As(err, &bad) != (c.field != "") || bad != nil && bad.Field != c.field || errors.As(err, &status) != (c.field == "") {
				t.Errorf("%s: %v", c.says, err)
			}
			if got := DirectMistakes(c.name, c.address, []byte(c.keys), c.options); c.field != "" && (len(got) != 1 || got[c.field] == nil) {
				t.Errorf("%s: mistakes %v", c.says, got)
			}
		}
		if len(w.live.probed)+len(w.live.watched) > 0 || w.dump() != before {
			t.Error("something was done all the same")
		}
		if got := DirectMistakes("no_name", "a b", nil, InviteOptions{User: new("")}); len(got) != 4 {
			t.Errorf("all mistakes at once: %v", got)
		}
	})
}

// refusals are all that can go wrong when hop looks for a machine.
var refusals = []struct {
	err         error
	field       string
	adds, moves string // what people are told
}{
	{hub.ErrHostKey, FieldHostKey, "a.example.com:2222 的主机公钥和你给的不一样，没有加入", "a.example.com:2222 的主机公钥和这台机器加入时的不一样，地址没有改"},
	{hub.ErrNoHostKey, FieldHostKey, "没有共同支持的算法", "没有共同支持的算法"},
	{fmt.Errorf("%w: %w", hub.ErrUnreachable, &net.OpError{Op: "dial", Err: timeout{}}), FieldAddress, "hop 连不上 a.example.com:2222，等了 10 秒没有回应，没有加入", "等了 10 秒没有回应，地址没有改"},
	{fmt.Errorf("%w: no route to host", hub.ErrUnreachable), FieldAddress, "hop 连不上 a.example.com:2222，没有加入", "hop 连不上 a.example.com:2222，地址没有改"},
	{fmt.Errorf("%w: %w", hub.ErrUnreachable, &net.DNSError{Name: "a.example.com", IsNotFound: true}), FieldAddress, "hop 查不到 a.example.com 的地址，没有加入", "hop 查不到 a.example.com 的地址，地址没有改"},
	{hub.ErrNotListening, FieldAddress, "拒绝了 hop 的连接，没有加入", "拒绝了 hop 的连接，地址没有改"},
	{hub.ErrSSHD, FieldAddress, "没有等到 SSH 的回应，没有加入", "没有等到 SSH 的回应，地址没有改"},
	{&hub.RefusedError{Line: "220 mail"}, FieldAddress, "没有按 SSH 回应，没有加入。它说的是：“220 mail”", "没有按 SSH 回应，地址没有改。它说的是：“220 mail”"},
}

type timeout struct{}

func (timeout) Error() string { return "i/o timeout" }
func (timeout) Timeout() bool { return true }

func TestAddDirectWithoutTheMachine(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		before := w.dump()
		for _, c := range refusals {
			w.live.probe = c.err
			_, err := w.ops.AddDirect(w.ctx, w.alice, "a", "a.example.com:2222", []byte(keyLine(200, "")), InviteOptions{})
			var got *ProbeError
			if !errors.As(err, &got) || got.Field() != c.field || !strings.Contains(err.Error(), c.adds) || !errors.Is(err, c.err) {
				t.Errorf("%v: %v", c.err, err)
			}
		}
		if len(w.live.watched) > 0 || w.dump() != before {
			t.Error("something was done all the same")
		}
	})
}

func TestMovingADirectMachine(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.add("web-1")
		w.active("vendor-a", 1)
		w.live.probed, w.live.watched = nil, nil
		before := w.dump()
		for _, c := range refusals {
			w.live.probe = c.err
			_, _, err := w.ops.Update(w.ctx, w.alice, "web-1", Settings{Address: new("a.example.com:2222"), Note: new("moved")})
			var got *ProbeError
			if !errors.As(err, &got) || got.Field() != c.field || !strings.Contains(err.Error(), c.moves) {
				t.Errorf("%v: %v", c.err, err)
			}
		}
		w.live.probe, w.live.probed = nil, nil
		for _, address := range []string{"", "a b", "root@a.example.com"} {
			var bad *InputError
			if _, _, err := w.ops.Update(w.ctx, w.alice, "web-1", Settings{Address: &address}); !errors.As(err, &bad) || bad.Field != FieldAddress {
				t.Errorf("%q: %v", address, err)
			}
		}
		var none *NoAddressError
		if _, _, err := w.ops.Update(w.ctx, w.alice, "vendor-a", Settings{Address: new("a.example.com")}); !errors.As(err, &none) || none.Machine != "vendor-a" {
			t.Errorf("a machine that dials in: %v", err)
		}
		if _, u, err := w.ops.Update(w.ctx, w.alice, "web-1", Settings{Address: new("WEB-1.example.com:22")}); err != nil || u != (store.MachineUpdate{}) {
			t.Errorf("the same address: %+v, %v", u, err)
		}
		if len(w.live.probed)+len(w.live.watched) > 0 || w.dump() != before {
			t.Error("something was done all the same")
		}

		_, u, err := w.ops.Update(w.ctx, w.alice, "web-1", Settings{Address: new("192.0.2.31:2222")})
		check(t, err)
		if want := []string{"192.0.2.31:2222 " + strings.TrimSpace(keyLine(200, ""))}; !reflect.DeepEqual(w.live.probed, want) {
			t.Errorf("looked at %q, want %q", w.live.probed, want)
		}
		if want := []string{"web-1 at 192.0.2.31:2222"}; !reflect.DeepEqual(w.live.watched, want) || *u.Address != "192.0.2.31:2222" {
			t.Errorf("watched %q after %+v", w.live.watched, u)
		}
		if m := w.machine("web-1"); m.Address != "192.0.2.31:2222" || m.State != StateOnline {
			t.Errorf("%+v", m)
		}
	})
}

func TestAlertAfter(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.active("vendor-a", 1) // any machine has it
		for _, c := range []struct {
			value   string
			want    *time.Duration
			changed bool
		}{
			{"default", nil, false},
			{"12h", new(12 * time.Hour), true},
			{"720m", new(12 * time.Hour), false},
			{"2d", new(48 * time.Hour), true},
			{"never", new(time.Duration(0)), true},
			{"never", new(time.Duration(0)), false},
			{"1m", new(time.Minute), true},
			{"30d", new(30 * 24 * time.Hour), true},
			{"default", nil, true},
		} {
			_, u, err := w.ops.Update(w.ctx, w.alice, "vendor-a", Settings{AlertAfter: &c.value})
			check(t, err)
			if got := w.machine("vendor-a").AlertAfter; !reflect.DeepEqual(got, c.want) || (u.AlertAfter != nil) != c.changed {
				t.Errorf("%s: %v, changed %+v", c.value, got, u)
			}
		}
		before := w.dump()
		for _, value := range []string{"", "12", "h", "0h", "31d", "-1h", "1h30m", "12 h", "99999999d", "Never", "1.5h"} {
			var bad *InputError
			if _, _, err := w.ops.Update(w.ctx, w.alice, "vendor-a", Settings{AlertAfter: &value}); !errors.As(err, &bad) || bad.Field != FieldAlertAfter {
				t.Errorf("%q: %v", value, err)
			}
		}
		if w.dump() != before {
			t.Error("something was changed all the same")
		}
	})
}

func TestAddresses(t *testing.T) {
	for in, want := range map[string]string{
		"web-1.example.com":       "web-1.example.com:22",
		" Web-1.Example.COM ":     "web-1.example.com:22",
		"web-1.example.com:2222":  "web-1.example.com:2222",
		"web-1.example.com:00022": "web-1.example.com:22",
		"web_1":                   "web_1:22",
		"192.0.2.31":              "192.0.2.31:22",
		"192.0.2.31:65535":        "192.0.2.31:65535",
		"[2001:db8::31]":          "[2001:db8::31]:22",
		"[2001:DB8:0::31]:2222":   "[2001:db8::31]:2222",
	} {
		got, err := parseAddress(in)
		if err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
		if again, err := parseAddress(ShortAddress(got)); err != nil || again != got {
			t.Errorf("%q is written as %q, which is %q, %v", got, ShortAddress(got), again, err)
		}
	}
	for in, says := range map[string]string{
		"":                             "没有写",
		"root@web-1.example.com":       "登录用户要另外写",
		"2001:db8::31":                 "方括号",
		"web-1.example.com:":           "端口",
		"web-1.example.com:0":          "端口",
		"web-1.example.com:65536":      "端口",
		"web-1.example.com:ssh":        "端口",
		":22":                          "地址写成",
		"-oProxyCommand=x":             "地址写成",
		"web-1.example.com/":           "地址写成",
		"ssh://web-1.example.com":      "地址写成",
		"https://web-1.example.com:22": "地址写成",
		"web-1.example.com.":           "地址写成",
		"[192.0.2.31]":                 "地址写成",
		"[2001:db8::31":                "地址写成",
		"[2001:db8::31%en0]":           "地址写成",
		"web 1":                        "地址写成",
		"wéb.example.com":              "地址写成",
		strings.Repeat("a", 254):       "地址写成",
		"web-1.example.com\n192.0.2.1": "地址写成",
	} {
		_, err := parseAddress(in)
		var bad *InputError
		if !errors.As(err, &bad) || bad.Field != FieldAddress || !strings.Contains(err.Error(), says) {
			t.Errorf("%q: %v", in, err)
		}
	}
}

func TestReadHostKeys(t *testing.T) {
	a, b := testKey(200), testKey(201)
	line := func(k ssh.PublicKey) string { return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) }
	const dsa = "ssh-dss AAAAB3NzaC1kc3MAAACBAOld"
	hashed := knownhosts.HashHostname("web-1.example.com")
	for name, c := range map[string]struct {
		text string
		want []ssh.PublicKey
	}{
		"one .pub file":       {line(a) + " root@web-1\n", []ssh.PublicKey{a}},
		"several of them":     {dsa + " root@web-1\n" + line(a) + " root@web-1\n" + line(b) + " root@web-1\n", []ssh.PublicKey{a, b}},
		"without a line end":  {line(a), []ssh.PublicKey{a}},
		"with Windows ones":   {line(a) + "\r\n\r\n" + line(b) + "\r\n", []ssh.PublicKey{a, b}},
		"ssh-keygen -F":       {"# Host web-1.example.com found: line 12 \nweb-1.example.com " + line(a) + "\n", []ssh.PublicKey{a}},
		"hashed":              {"# Host web-1.example.com found: line 12 \n" + hashed + " " + line(a) + "\n" + hashed + " " + line(b) + "\n", []ssh.PublicKey{a, b}},
		"with a port":         {"[web-1.example.com]:2222,[192.0.2.31]:2222 " + line(a) + "\n", []ssh.PublicKey{a}},
		"the same key twice":  {"web-1.example.com " + line(a) + "\n192.0.2.31 " + line(a) + "\n", []ssh.PublicKey{a}},
		"a DSA key of a host": {"web-1.example.com " + dsa + "\nweb-1.example.com " + line(a) + "\n", []ssh.PublicKey{a}},
	} {
		if got, err := readHostKeys([]byte(c.text)); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
	var many strings.Builder
	for i := range byte(17) {
		many.WriteString(line(testKey(i)) + "\n")
	}
	for name, c := range map[string]struct {
		text string
		says string
		want error
	}{
		"nothing":          {"", "", ErrNoHostKeys},
		"only a comment":   {"# Host web-1.example.com found: line 12\n\n", "", ErrNoHostKeys},
		"only DSA":         {dsa + "\n", "只有 DSA", nil},
		"revoked":          {line(a) + "\n@revoked web-1.example.com " + line(b) + "\n", "", ErrMarkedHostKey},
		"an authority":     {"@cert-authority *.example.com " + line(b) + "\n", "", ErrMarkedHostKey},
		"after a space":    {" @cert-authority *.example.com " + line(b) + "\n", "", ErrMarkedHostKey},
		"something else":   {line(a) + "\n\nbash: warning\n", "第 3 行不是主机公钥", nil},
		"half a key":       {line(a)[:40] + "\n", "第 1 行不是主机公钥", nil},
		"a certificate":    {certificate(), "", store.ErrCertificate},
		"too many keys":    {many.String(), "", ErrManyHostKeys},
		"too much of them": {strings.Repeat("# x\n", MaxHostKeyText/4+1), "", ErrManyHostKeys},
	} {
		got, err := readHostKeys([]byte(c.text))
		if err == nil || got != nil || c.want != nil && !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
}

// Whatever stands around the keys, all of them are found and nothing else is.
func TestReadAnyHostKeys(t *testing.T) {
	random := rand.New(rand.NewPCG(20261223, 1))
	for range 300 {
		var want []ssh.PublicKey
		var text strings.Builder
		for range 1 + random.IntN(12) {
			key := testKey(byte(random.IntN(20)))
			if !slices.ContainsFunc(want, func(k ssh.PublicKey) bool { return reflect.DeepEqual(k, key) }) {
				want = append(want, key)
			}
			before := []string{"", "", "web-1.example.com ", "[web-1.example.com]:2222 ", knownhosts.HashHostname("web-1") + " ", "a,b,192.0.2.1 "}[random.IntN(6)]
			after := []string{"", " root@web-1", " a comment with words"}[random.IntN(3)]
			between := []string{"\n", "\r\n", "\n\n", "\n# web-1\n", "\n  "}[random.IntN(5)]
			text.WriteString(before + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) + after + between)
		}
		if got, err := readHostKeys([]byte(text.String())); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%v from\n%s\n%v", got, text.String(), err)
		}
	}
}

func TestPrivateHostKeysLeaveNoTrace(t *testing.T) {
	_, private, err := ed25519.GenerateKey(nil)
	check(t, err)
	body := string(encodePEM(must(ssh.MarshalPrivateKey(private, "root@web-1"))))
	secret := strings.Split(body, "\n")[2]
	inWorld(t, noon, func(w *world) {
		w.add("web-1")
		before := w.dump()
		for name, text := range map[string]string{
			"alone":                 body,
			"after a public key":    keyLine(200, "") + "\n" + body,
			"without its beginning": strings.SplitN(body, "\n", 2)[1],
			"one line of it":        secret,
		} {
			_, err := w.ops.AddDirect(w.ctx, w.alice, "web-2", "web-2.example.com", []byte(text), InviteOptions{})
			var bad *InputError
			if !errors.As(err, &bad) || bad.Field != FieldHostKey || strings.Contains(err.Error(), secret) || strings.Contains(fmt.Sprintf("%+v", err), secret) {
				t.Errorf("%s: %v", name, err)
			}
			if wantsKind := strings.Contains(text, "PRIVATE KEY"); errors.Is(err, ErrPrivateHostKey) != wantsKind {
				t.Errorf("%s: %v", name, err)
			}
		}
		if w.dump() != before {
			t.Error("something was saved")
		}
	})
}

func TestRunWatchesDirectMachines(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.active("vendor-a", 1)
		w.add("web-1")
		w.add("web-2")
		w.add("gone")
		_, err := w.ops.Revoke(w.ctx, w.alice, "gone")
		check(t, err)
		_, err = w.ops.AddDirect(w.ctx, w.alice, "due", "due.example.com", []byte(keyLine(200, "")), InviteOptions{Settings: Settings{Until: new("2026-12-22")}})
		check(t, err)
		time.Sleep(48 * time.Hour) // hop does not run
		w.live.watched = nil
		w.run()
		time.Sleep(3 * time.Hour)
		if want := []string{"web-1 at web-1.example.com:22", "web-2 at web-2.example.com:22"}; !reflect.DeepEqual(w.live.watched, want) {
			t.Errorf("watched %q", w.live.watched)
		}
		if got := w.machine("due"); got.State != StateRevoked {
			t.Errorf("%+v", got)
		}
	})
}

// Nothing that people see about such a machine says that it has yet to dial in.
func TestStatesOfDirectMachines(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		m := w.add("web-1")
		time.Sleep(time.Hour)
		w.live.set(m.ID, hub.Status{State: hub.StateOffline, Check: &hub.Check{Unreachable: true, At: time.Now()}})
		if got := w.machine("web-1"); got.State != StateOffline || got.NeverConnected || !got.Since.Equal(noon) || !got.Check.Unreachable {
			t.Errorf("without a period online: %+v", got)
		}
		presence := must(w.store.StartPresence(w.ctx, m.ID, "", time.Now()))
		time.Sleep(time.Hour)
		check(t, w.store.EndPresence(w.ctx, presence, store.ReasonUnreachable, time.Now()))
		if got := w.machine("web-1"); got.State != StateOffline || got.NeverConnected || !got.Since.Equal(noon.Add(2*time.Hour)) {
			t.Errorf("after one: %+v", got)
		}
		_, err := w.ops.Revoke(w.ctx, w.alice, "web-1")
		check(t, err)
		if want := []string{"machine web-1: revoked"}; !reflect.DeepEqual(w.live.dropped, want) {
			t.Errorf("dropped %q", w.live.dropped)
		}
		w.add("web-1") // the name is free again
	})
}

func TestStatusErrorsOfDirectMachines(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		w.add("web-1")
		w.add("old")
		_, err := w.ops.Revoke(w.ctx, w.alice, "old")
		check(t, err)
		_, invite := w.ops.Invite(w.ctx, w.alice, "web-1", InviteOptions{})
		_, confirm := w.ops.Confirm(w.ctx, w.alice, "web-1", "AAAA-AAAA-AAAA-AAAA")
		_, refuse := w.ops.Refuse(w.ctx, w.alice, "web-1")
		_, checking := w.ops.Check(w.ctx, w.alice, "old")
		_, grant := w.ops.EditAccess(w.ctx, w.alice, "alice", AccessEdit{Role: store.RoleAdmin})
		check(t, grant)
		for says, err := range map[string]error{"已经有一台叫 web-1 的机器": invite, "web-1 是由 hop 直接连接的": errors.Join(confirm), "由 hop 直接连接的": refuse, "old 已经吊销了": checking} {
			var got *StatusError
			if !errors.As(err, &got) || got.Address != got.Machine+".example.com:22" || got.User != "root" || !strings.Contains(err.Error(), says) {
				t.Errorf("%s: %v", says, err)
			}
		}
	})
}

func TestAddDirectGivesUp(t *testing.T) {
	inWorld(t, noon, func(w *world) {
		ctx, cancel := context.WithCancel(w.ctx)
		cancel()
		w.live.probe = context.Canceled
		if _, err := w.ops.AddDirect(ctx, w.alice, "a", "a.example.com", []byte(keyLine(200, "")), InviteOptions{}); !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
}
