package sshd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/store"
)

// invite returns the code for a new machine.
func (w *world) invite(name string) string {
	w.Helper()
	return w.inviteAs(name, "ubuntu")
}

func (w *world) inviteAs(name, user string) string {
	w.Helper()
	code := names.NewInviteCode()
	made(w.store.Invite(context.Background(), store.Invitation{Name: name, LoginUser: user,
		CodeHash: must(names.HashInviteCode(code)), CodeExpiresAt: time.Now().Add(24 * time.Hour)}, 0, time.Now()))
	return code
}

type answer struct {
	out, err string
	code     int
}

// says returns the values that the answer has for key.
func (a answer) says(key string) (values []string) {
	for line := range strings.Lines(a.out) {
		if k, v, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " "); k == key {
			values = append(values, v)
		}
	}
	return values
}

// enrollFrom does what the install script does with ssh.
func (w *world) enrollFrom(ip string, key ssh.Signer, command, input string) (a answer, err error) {
	w.Helper()
	client, _, err := w.dial(ip, "enroll", key)
	if err != nil {
		return a, err
	}
	defer client.Close()
	return runCommand(client, command, strings.NewReader(input))
}

func runCommand(client *ssh.Client, command string, input io.Reader) (a answer, err error) {
	session, err := client.NewSession()
	if err != nil {
		return a, err
	}
	var out, errOut bytes.Buffer
	session.Stdin, session.Stdout, session.Stderr = input, &out, &errOut
	err = session.Run(command)
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		a.code, err = exit.ExitStatus(), nil
	}
	a.out, a.err = out.String(), errOut.String()
	return a, err
}

func (w *world) enroll(key ssh.Signer, command, input string) answer {
	w.Helper()
	time.Sleep(time.Minute) // for the rate limit
	a, err := w.enrollFrom("192.0.2.10", key, command, input)
	check(w.T, err)
	return a
}

func report(hostKeys ...ssh.Signer) string {
	s := "hostname edge-node-01\nos Debian 12\narch x86_64\n"
	for _, k := range hostKeys {
		s += "host-key " + string(ssh.MarshalAuthorizedKey(k.PublicKey()))
	}
	return s
}

func TestEnroll(t *testing.T) {
	inWorld(t, func(w *world) {
		ctx, alice := context.Background(), newSigner()
		made(w.store.AddPerson(ctx, "alice", alice.PublicKey(), "", anAdmin, 0, time.Now()))
		code, key, host1, host2 := w.invite("vendor-b"), newSigner(), newSigner(), newSigner()

		a := w.enroll(key, strings.ToLower(code), report(host1, host2))
		want := answer{out: fmt.Sprintf("name vendor-b\nuser ubuntu\ncheck %s\nkey %s hop:alice\n",
			names.CheckCode(key.PublicKey()), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(alice.PublicKey()))))}
		if a != want {
			t.Fatalf("got %+v\nwant %+v", a, want)
		}
		m := must(w.store.MachineByName(ctx, "vendor-b"))
		if m.Status != store.StatusPending || m.Fingerprint != ssh.FingerprintSHA256(key.PublicKey()) || m.EnrolledIP != "192.0.2.10" ||
			m.Hostname != "edge-node-01" || m.OS != "Debian 12" || m.Arch != "x86_64" || len(m.HostKeys) != 2 {
			t.Errorf("%+v", m)
		}

		// The answer was lost, and the machine asks again.
		if again := w.enroll(key, code, report(host1, host2)); again != want {
			t.Errorf("the second time: %+v", again)
		}
		// Somebody else has seen the command.
		if other := w.enroll(newSigner(), code, report(host1)); other.code != 3 || other.out != "" {
			t.Errorf("with another key: %+v", other)
		}
		if n := len(must(w.store.Events(ctx, store.EventFilter{Machine: "vendor-b"}))); n != 2 {
			t.Errorf("%d events, want one invited and one enrolled", n)
		}
	})
}

func TestCodesThatDoNotWork(t *testing.T) {
	inWorld(t, func(w *world) {
		expired := w.invite("late")
		time.Sleep(24 * time.Hour)
		revoked := w.invite("gone")
		must(w.store.Revoke(context.Background(), must(w.store.MachineByName(context.Background(), "gone")).ID, 0, time.Now()))
		for _, code := range []string{expired, revoked, names.NewInviteCode(), "7F3K", "KEYS", "keys now", "7F3K-92QD; id"} {
			if a := w.enroll(newSigner(), code, report(newSigner())); a.code != 3 || a.out != "" || a.err == "" {
				t.Errorf("%q: %+v", code, a)
			}
		}
	})
}

func TestReportsThatMakeNoSense(t *testing.T) {
	inWorld(t, func(w *world) {
		code := w.invite("vendor-b")
		host := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(newSigner().PublicKey())))
		complete := "hostname a\nos b\narch c\nhost-key " + host + "\n"
		for name, input := range map[string]string{
			"nothing":               "",
			"no hostname":           strings.Replace(complete, "hostname a\n", "", 1),
			"no os":                 strings.Replace(complete, "os b\n", "", 1),
			"no arch":               strings.Replace(complete, "arch c\n", "", 1),
			"no host key":           "hostname a\nos b\narch c\n",
			"empty value":           strings.Replace(complete, "os b", "os ", 1),
			"key without a value":   strings.Replace(complete, "os b", "os", 1),
			"hostname twice":        complete + "hostname d\n",
			"os twice":              complete + "os d\n",
			"arch twice":            complete + "arch d\n",
			"unknown key":           complete + "color blue\n",
			"host key is not one":   complete + "host-key ssh-ed25519 AAAA\n",
			"host key with options": complete + "host-key restrict " + host + "\n",
			"too many host keys":    complete + strings.Repeat("host-key "+host+"\n", 16),
			"more than 16 KB":       strings.Replace(complete, "hostname a", "hostname "+strings.Repeat("a", 16<<10), 1),
			"binary":                "\x00\xff\n",

			"user without startup":       complete + "user ubuntu\n",
			"startup without user":       complete + "startup service\n",
			"instead-of alone":           complete + "instead-of root\n",
			"instead-of without startup": complete + "user ubuntu\ninstead-of root\n",
			"instead-of without user":    complete + "startup service\ninstead-of root\n",
			"user without a value":       complete + "user\nstartup service\n",
			"startup without a value":    complete + "user ubuntu\nstartup \n",
			"instead-of without a value": complete + "user ubuntu\nstartup service\ninstead-of\n",
			"unknown startup":            complete + "user ubuntu\nstartup systemd\n",
			"unknown instead-of":         complete + "user ubuntu\nstartup service\ninstead-of ubuntu\n",
			"user twice":                 complete + "user ubuntu\nuser ubuntu\nstartup service\n",
			"startup twice":              complete + "user ubuntu\nstartup service\nstartup cron\n",
			"instead-of twice":           complete + "user ubuntu\nstartup service\ninstead-of root\ninstead-of root\n",
			"user of a domain":           complete + "user ubuntu@example.com\nstartup service\n",
			"user with a space":          complete + "user ubuntu root\nstartup service\n",
			"user like an option":        complete + "user -lroot\nstartup service\n",
		} {
			if a := w.enroll(newSigner(), code, input); a.code != 2 || a.out != "" || a.err == "" {
				t.Errorf("%s: %+v", name, a)
			}
		}
		// None of that has used the code up. A last line without an end is fine.
		if a := w.enroll(newSigner(), code, strings.TrimSuffix(complete, "\n")); a.code != 0 {
			t.Errorf("%+v", a)
		}
	})
}

// The rows of the table in the plan: what the invitation says, what the machine adds
// to its report, and what comes of it.
func TestEnrollWithoutRoot(t *testing.T) {
	inWorld(t, func(w *world) {
		ctx := context.Background()
		for i, c := range []struct {
			invited, lines string
			code           int
			user           string // in the answer
			startup        string
		}{
			{"root", "", 0, "root", ""},
			{"deploy", "", 0, "deploy", ""},
			{"deploy", "user deploy\nstartup service\n", 0, "deploy", "service"},
			{"root", "startup cron\nuser root\n", 0, "root", "cron"},
			{"root", "user deploy\nstartup manual\ninstead-of root\n", 0, "deploy", "manual"},
			{"deploy", "user deploy\nstartup service\ninstead-of root\n", 0, "deploy", "service"},
			{"root", "user deploy\nstartup service\n", 6, "root", ""},
			{"ubuntu", "user deploy\nstartup service\n", 6, "ubuntu", ""},
			{"ubuntu", "user deploy\nstartup service\ninstead-of root\n", 6, "ubuntu", ""},
			{"deploy", "user root\nstartup cron\n", 6, "deploy", ""},
		} {
			name, key := fmt.Sprintf("vendor-%d", i), newSigner()
			code := w.inviteAs(name, c.invited)
			invited := must(w.store.MachineByName(ctx, name))
			a := w.enroll(key, code, report(newSigner())+c.lines)
			m := must(w.store.MachineByName(ctx, name))
			if c.code == 0 {
				if want := fmt.Sprintf("name %s\nuser %s\ncheck %s\n", name, c.user, names.CheckCode(key.PublicKey())); a.code != 0 || a.out != want {
					t.Errorf("%+v: %+v", c, a)
				}
				if m.Status != store.StatusPending || m.LoginUser != c.user || m.Startup != c.startup {
					t.Errorf("%+v: %+v", c, m)
				}
				// The answer was lost. Who asks this time does not matter any more.
				if again := w.enroll(key, code, report(newSigner())+"user somebody\nstartup cron\n"); again != a {
					t.Errorf("%+v, once more: %+v", c, again)
				}
				continue
			}
			if want := fmt.Sprintf("name %s\nuser %s\n", name, c.user); a.code != c.code || a.out != want || a.err == "" {
				t.Errorf("%+v: %+v", c, a)
			}
			if !reflect.DeepEqual(m, invited) {
				t.Errorf("%+v changed %+v into %+v", c, invited, m)
			}
			if a := w.enroll(newSigner(), code, report(newSigner())); a.code != 0 {
				t.Errorf("%+v: the code should still work: %+v", c, a)
			}
		}
	})
}

func TestTwoMachinesUseOneCodeAtOnce(t *testing.T) {
	inWorld(t, func(w *world) {
		code := w.inviteAs("vendor-b", "root")
		answers := make(chan answer)
		for range 2 {
			key, input := newSigner(), report(newSigner())+"user deploy\nstartup service\ninstead-of root\n"
			go func() {
				a, err := w.enrollFrom("192.0.2.10", key, code, input)
				if err != nil {
					t.Error(err)
				}
				answers <- a
			}()
		}
		one, two := <-answers, <-answers
		if one.code != 0 {
			one, two = two, one
		}
		if one.code != 0 || !slices.Equal(one.says("user"), []string{"deploy"}) || two.code != 3 || two.out != "" {
			t.Errorf("%+v\n%+v", one, two)
		}
		if got := must(w.store.Events(context.Background(), store.EventFilter{Kinds: []string{store.EventEnrolled}})); len(got) != 1 {
			t.Errorf("enrolled %d times", len(got))
		}
	})
}

// A key that could do both would let the machine act as the person.
func TestKeyOfAPersonCannotEnroll(t *testing.T) {
	inWorld(t, func(w *world) {
		alice := newSigner()
		made(w.store.AddPerson(context.Background(), "alice", alice.PublicKey(), "", anAdmin, 0, time.Now()))
		code := w.invite("vendor-b")
		if a := w.enroll(alice, code, report(newSigner())); a.code != 4 || a.out != "" || a.err == "" {
			t.Errorf("%+v", a)
		}
		_, machine := w.newMachine("vendor-a")
		if a := w.enroll(machine, code, report(newSigner())); a.code != 4 || strings.Contains(a.err, "vendor-a") {
			t.Errorf("the key of another machine: %+v", a)
		}
		if a := w.enroll(newSigner(), code, report(newSigner())); a.code != 0 {
			t.Errorf("the code should still work: %+v", a)
		}
	})
}

func TestKeysForRepair(t *testing.T) {
	inWorld(t, func(w *world) {
		ctx := context.Background()
		made(w.store.AddPerson(ctx, "alice", newSigner().PublicKey(), "", anAdmin, 0, time.Now()))
		made(w.store.AddPerson(ctx, "bob", newSigner().PublicKey(), "", anAdmin, 0, time.Now()))
		m, key := w.newMachine("vendor-a")
		a := w.enroll(key, "keys", "")
		comments := []string{}
		for _, line := range a.says("key") {
			comments = append(comments, line[strings.LastIndex(line, " ")+1:])
		}
		if a.code != 0 || !slices.Equal(a.says("name"), []string{"vendor-a"}) || !slices.Equal(a.says("user"), []string{"root"}) ||
			!slices.Equal(comments, []string{"hop:alice", "hop:bob"}) || a.says("check") != nil {
			t.Errorf("%+v", a)
		}
		if a := w.enroll(newSigner(), "keys", ""); a.code != 3 || a.out != "" {
			t.Errorf("a key that nobody has: %+v", a)
		}
		must(w.store.Revoke(ctx, m.ID, 0, time.Now()))
		if a := w.enroll(key, "keys", ""); a.code != 3 || a.out != "" {
			t.Errorf("a revoked machine: %+v", a)
		}
	})
}

// After a repair, a machine that is set up in a home directory says how it starts now.
func TestKeysWithStartup(t *testing.T) {
	inWorld(t, func(w *world) {
		own := newSigner()
		if a := w.enroll(own, w.invite("own"), report(newSigner())+"user ubuntu\nstartup manual\n"); a.code != 0 {
			t.Fatalf("%+v", a)
		}
		_, system := w.newMachine("system")
		startup := func(name string) string {
			return must(w.store.MachineByName(context.Background(), name)).Startup
		}
		for _, c := range []struct {
			input string
			code  int
			want  string // of the machine own from then on
		}{
			{"", 0, "manual"},
			{"startup service\n", 0, "service"},
			{"startup cron", 0, "cron"},
			{"", 0, "cron"},
			{"startup cron\n", 0, "cron"},
			{"startup magic\n", 2, "cron"},
			{"startup\n", 2, "cron"},
			{"startup service\nstartup service\n", 2, "cron"},
			{"startup service\ncolor blue\n", 2, "cron"},
			{"user ubuntu\nstartup service\n", 2, "cron"},
			{"nonsense", 2, "cron"},
			{strings.Repeat("startup service\n", 2000), 2, "cron"},
			{"startup manual\n", 0, "manual"},
		} {
			for name, key := range map[string]ssh.Signer{"own": own, "system": system} {
				a := w.enroll(key, "keys", c.input)
				if a.code != c.code || (a.code == 0) != slices.Equal(a.says("name"), []string{name}) || (a.code == 0) != (a.err == "") {
					t.Errorf("%s, %.40q: %+v", name, c.input, a)
				}
			}
			if own, system := startup("own"), startup("system"); own != c.want || system != "" {
				t.Errorf("after %.40q: %q, and %q where root has installed it", c.input, own, system)
			}
		}
		if a := w.enroll(newSigner(), "keys", "startup cron\n"); a.code != 3 || a.out != "" {
			t.Errorf("a key that nobody has: %+v", a)
		}
	})
}

func TestTenEnrollmentsAMinute(t *testing.T) {
	inWorld(t, func(w *world) {
		key := newSigner()
		try := func(ip string) int {
			a, err := w.enrollFrom(ip, key, "keys", "")
			check(t, err)
			return a.code
		}
		for i := range 10 {
			if code := try("192.0.2.10"); code != 3 {
				t.Fatalf("number %d: exit code %d", i+1, code)
			}
			time.Sleep(time.Second)
		}
		if code := try("192.0.2.10"); code != 5 {
			t.Errorf("number 11: exit code %d, want 5", code)
		}
		if code := try("192.0.2.11"); code != 3 {
			t.Errorf("another address: exit code %d", code)
		}
		time.Sleep(50 * time.Second) // a minute after the first
		if code := try("192.0.2.10"); code != 3 {
			t.Errorf("a minute later: exit code %d", code)
		}
		if code := try("192.0.2.10"); code != 5 {
			t.Errorf("only the first is a minute old: exit code %d", code)
		}
	})
}

func TestEnrollingAllowsNothingElse(t *testing.T) {
	inWorld(t, func(w *world) {
		w.online("vendor-a")
		client, _, err := w.dial("192.0.2.1", "enroll", newSigner())
		check(t, err)
		defer client.Close()
		if _, err := open(client, "vendor-a", 22); err == nil {
			t.Error("reached a machine")
		}
		if requestForward(client, "localhost", 22) {
			t.Error("got a forward")
		}
		if a, err := runCommand(client, "ls", nil); err != nil || a.code != 2 || a.out != "" {
			t.Errorf("ls: %+v, %v", a, err)
		}
		if a, err := runCommand(client, "keys", nil); err == nil {
			t.Errorf("a second command: %+v", a)
		}
	})
}

// Anybody can log in as enroll, so these connections count as strangers until
// they are gone, and they have to hurry.
func TestEnrollingTakesAPlaceAndEnds(t *testing.T) {
	inWorld(t, func(w *world) {
		var last *memConn
		began := time.Now()
		for range maxWaitingPerSource {
			_, conn, err := w.dial("192.0.2.1", "enroll", newSigner())
			check(t, err)
			last = conn
		}
		if _, _, err := w.dial("192.0.2.1", "enroll", newSigner()); err == nil {
			t.Error("one more than there is room for got in")
		}
		for !last.isClosed() && time.Since(began) < time.Minute {
			time.Sleep(time.Second)
			synctest.Wait()
		}
		if took := time.Since(began); took > 2*handshakeTimeout {
			t.Errorf("closed after %s", took)
		}
		client, _, err := w.dial("192.0.2.1", "enroll", newSigner())
		check(t, err)
		client.Close()
	})
}

// The code and the keys of people are nobody's business.
func TestCodesAreNotLogged(t *testing.T) {
	inWorld(t, func(w *world) {
		code := w.invite("vendor-b")
		w.enroll(newSigner(), "WRNG-CDEX", report(newSigner()))
		w.enroll(newSigner(), code, report(newSigner()))
		if log := w.log.String(); strings.Contains(log, code) || strings.Contains(log, "WRNG") || !strings.Contains(log, "192.0.2.10") {
			t.Errorf("%s", log)
		}
	})
}
