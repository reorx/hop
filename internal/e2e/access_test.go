package e2e

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/store"
)

const noAccess = " is not a known machine, or you have no access to it\n"

// adds makes somebody new with ssh hop person add, with its options.
func (p *person) adds(name string, options ...string) *person {
	p.h.Helper()
	added := p.h.stranger(name)
	p.runWith(added.key.line()+" "+name+"\n", append([]string{"hop", "person", "add", name}, options...)...).want(p.h.T, 0, "已加入")
	p.h.withStore(func(s *store.Store) { added.id = must(s.PersonByName(context.Background(), name)).ID })
	return added
}

func (p *person) does(line string) {
	p.h.Helper()
	p.run("hop", line).want(p.h.T, 0, "")
}

// Two members are logged in to two machines each, one because of its group and one
// by itself. Of all these logins and those of an administrator, exactly those end
// that are not allowed any more.
func TestExactlyTheLoginsThatAreNotAllowedEnd(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		bob    []string // how bob is added
		line   string   // what alice does
		ends   string   // the logins that end
		reason string
	}{
		"taking a group away":   {[]string{"--group", "site", "--machine", "lab-1"}, "ungrant bob --group site", "bob@site-1", store.ReasonUngranted},
		"taking a machine away": {[]string{"--group", "site", "--machine", "lab-1"}, "ungrant bob --machine lab-1", "bob@lab-1", store.ReasonUngranted},
		"taking all away":       {[]string{"--group", "site", "--machine", "lab-1"}, "ungrant bob --all", "bob@site-1 bob@lab-1", store.ReasonUngranted},
		"making a member":       {[]string{"--admin"}, "person set bob --member --group site", "bob@lab-1", store.ReasonUngranted},
		"another group":         {[]string{"--group", "site", "--machine", "lab-1"}, "set site-1 --group elsewhere", "bob@site-1 carol@site-1", store.ReasonUngranted},
		"removing a person":     {[]string{"--group", "site", "--machine", "lab-1"}, "person rm bob", "bob@site-1 bob@lab-1", store.ReasonPersonRemoved},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHop(t)
			alice := h.person("alice")
			machines := map[string]*machine{"site-1": h.machine("site-1"), "lab-1": h.machine("lab-1")}
			alice.does("set site-1 --group site")
			people := map[string]*person{"alice": alice, "bob": alice.adds("bob", c.bob...), "carol": alice.adds("carol", "--group", "site", "--machine", "lab-1")}
			logins := map[string]*login{}
			for who, p := range people {
				for where := range machines {
					logins[who+"@"+where] = p.login(where)
				}
			}
			alice.does(c.line)
			limit := time.Now().Add(atOnce)
			ends := map[string]bool{}
			for _, l := range strings.Fields(c.ends) {
				ends[l] = true
				logins[l].wantEndWithin(time.Until(limit))
			}
			for name, l := range logins {
				who, where, _ := strings.Cut(name, "@")
				if !ends[name] {
					l.wantAlive()
					continue
				}
				says := where + noAccess
				if c.reason == store.ReasonPersonRemoved {
					says = "Permission denied"
				}
				people[who].run(where+".hop", "true").wantRefused(t, name, says)
			}
			byID := map[int64]string{}
			for who, p := range people {
				byID[p.id] = who
			}
			for where, m := range machines {
				if m.dialer.hasExited() || m.lastPresence().OfflineAt != nil {
					t.Errorf("%s should stay connected", where)
				}
				for _, s := range m.sessions() {
					if ended := ends[byID[s.PersonID]+"@"+where]; ended != (s.EndedAt != nil) || ended && s.Reason != c.reason {
						t.Errorf("%s@%s: %+v", byID[s.PersonID], where, s)
					}
				}
			}
		})
	}
}

// Access goes away after hop has looked and before the machine has answered.
func TestAccessTakenAwayWhileLoggingIn(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice, m := h.person("alice"), h.machine("lab-1")
	bob := alice.adds("bob", "--machine", "lab-1")

	m.freeze()
	done := make(chan result, 1)
	go func() { done <- bob.run("lab-1.hop", "echo in") }()
	time.Sleep(time.Second) // enough to be waiting for the machine
	alice.does("ungrant bob --machine lab-1")
	m.thaw()
	(<-done).wantRefused(t, "while the machine was slow", "lab-1"+noAccess)

	// At any moment.
	random := rand.New(rand.NewPCG(1, 2))
	got := map[string]int{}
	for range 12 {
		alice.does("grant bob --machine lab-1")
		go func() { done <- bob.run("lab-1.hop", "echo in; exec sleep 20") }()
		time.Sleep(time.Duration(random.IntN(400)) * time.Millisecond)
		alice.does("ungrant bob --machine lab-1")
		limit := time.After(atOnce + 2*time.Second) // a login that has just begun takes a moment to be refused
		select {
		case r := <-done:
			if r.code == 0 {
				t.Errorf("the login ended by itself: %+v", r)
			}
			got[map[bool]string{true: "ended", false: "refused"}[r.stdout == "in\n"]]++
		case <-limit:
			t.Fatal("bob is logged in all the same")
		}
		if n := len(m.status().Logins); n != 0 {
			t.Errorf("%d logins are left", n)
		}
	}
	t.Logf("%v", got)
}

// What was opened as an administrator is no way around being a member now: neither
// a connection that ssh keeps open for later commands nor the pages in a browser.
func TestWhatWasOpenBeforeARoleChanged(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice := h.person("alice")
	h.machine("lab-1")
	h.machine("site-1")
	alice.does("set site-1 --group site")
	bob := alice.adds("bob", "--admin")

	short := must(os.MkdirTemp("/tmp", "hop")) // the path of a socket cannot be long
	t.Cleanup(func() { os.RemoveAll(short) })
	socket := short + "/s"
	printLogOnFailure(t, h.path("master.log"))
	master := start(t, h.path("master.log"), bob.ssh("-M", "-S", socket, "-N", "hop")...)
	shared := func(args ...string) result { return bob.run(append([]string{"-S", socket}, args...)...) }
	waitFor(t, "the shared connection", func() bool { return shared("-O", "check", "hop").code == 0 })
	web := bob.openWeb()
	id := fmt.Sprint(must(h.Store.MachineByName(context.Background(), "lab-1")).ID)

	shared("hop", "person ls").want(t, 0, "alice")
	shared("-W", "lab-1:22", "hop").want(t, 0, "SSH-2.0-")
	if code, body := web.get("/people"); code != http.StatusOK || !strings.Contains(body, "alice") {
		t.Errorf("the page of people: %d", code)
	}

	alice.does("person set bob --member --group site")
	shared("hop", "person ls").want(t, 1, "person ls 只有管理员能用")
	shared("hop", "revoke lab-1").want(t, 1, "revoke 只有管理员能用")
	shared("hop", "show lab-1").want(t, 1, "没有叫 lab-1 的机器，或者没有开放给你")
	shared("-W", "lab-1:22", "hop").wantRefused(t, "another login", "") // the ssh that shares its connection shows why
	if !master.logContains("lab-1" + strings.TrimSuffix(noAccess, "\n")) {
		t.Error("it does not say why")
	}
	shared("-W", "site-1:22", "hop").want(t, 0, "SSH-2.0-")
	if code, body := web.get("/people"); code != http.StatusForbidden || strings.Contains(body, "alice") {
		t.Errorf("the page of people: %d", code)
	}
	if answer := web.post("/m/lab-1/revoke", "id", id); answer.StatusCode != http.StatusForbidden {
		t.Errorf("revoking on the web: %d", answer.StatusCode)
	}
	if m := must(h.Store.MachineByName(context.Background(), "lab-1")); m.Status != store.StatusActive {
		t.Errorf("lab-1 is %s", m.Status)
	}

	alice.does("person rm bob")
	master.wantExitWithin(t, atOnce)
	if code, _ := web.get("/"); code != http.StatusUnauthorized {
		t.Errorf("the machines: %d", code)
	}
}

// Whatever a member tries, a machine that is there and one that is not get the same
// answer, except for the name.
func TestMembersCannotTellMachinesApart(t *testing.T) {
	t.Parallel()
	h := newHop(t)
	alice := h.person("alice")
	h.machine("mine-1")
	h.machine("here-1")
	h.offlineMachine("away-1")
	silent := h.machine("mute-1")
	silent.sshd.kill()
	h.newMachine("newer1").invite()
	waiting := h.newMachine("wait-1")
	waiting.invite()
	waiting.enroll()
	gone := h.offlineMachine("gone-1")
	alice.does("revoke gone-1")
	h.direct("web-1")
	h.direct("dumb-1").sshd.kill()
	alice.does("check dumb-1")
	alice.login("here-1")
	alice.login("web-1")
	bob := alice.adds("bob", "--machine", "mine-1")
	web := bob.openWeb()
	hidden := []string{"here-1", "away-1", "mute-1", "newer1", "wait-1", "gone-1", "web-1", "dumb-1"}

	page := func(w *http.Response) string { return fmt.Sprintf("%d %s", w.StatusCode, must(io.ReadAll(w.Body))) }
	tries := map[string]func(name string) string{
		"web page": func(name string) string { return page(web.do("GET", "/m/"+name, nil)) },
		"web check": func(name string) string {
			return page(web.post("/m/"+name+"/check", "id", fmt.Sprint(gone.ID)))
		},
	}
	for _, args := range [][]string{{"NAME.hop", "true"}, {"-p", "80", "NAME.hop", "true"}, {"-p", "2222", "NAME.hop", "true"}, {"-N", "NAME.hop"}, {"-W", "NAME:22", "hop"}, {"-W", "NAME:22022", "hop"},
		{"hop", "show NAME"}, {"hop", "show NAME --json"}, {"hop", "check NAME"}, {"hop", "check NAME --json"}, {"hop", "revoke NAME"}} {
		tries["ssh "+strings.Join(args, " ")] = func(name string) string {
			with := make([]string, len(args))
			for i, a := range args {
				with[i] = strings.ReplaceAll(a, "NAME", name)
			}
			r := bob.run(with...)
			if r.code == 0 {
				t.Errorf("%v works", with)
			}
			return fmt.Sprintf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
		}
	}
	for what, try := range tries {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			want := strings.ReplaceAll(try("nobody"), "nobody", "NAME")
			for _, name := range hidden {
				if got := strings.ReplaceAll(try(name), name, "NAME"); got != want {
					t.Errorf("%s:\n%s\nwant\n%s", name, got, want)
				}
			}
			if strings.HasSuffix(what, "NAME.hop true") && !strings.Contains(want, "NAME"+strings.TrimSuffix(noAccess, "\n")) {
				t.Errorf("it does not say why:\n%s", want)
			}
		})
	}
	seen := bob.run("hop", "ls --json").stdout + bob.run("hop").stdout + bob.run("hop", "known-hosts").stdout + bob.run("hop", "show mine-1").stdout
	_, body := web.get("/")
	seen += body
	for _, word := range append(hidden, "alice") {
		if strings.Contains(seen, word) {
			t.Errorf("bob gets to see %s", word)
		}
	}
	if !strings.Contains(seen, "mine-1") {
		t.Error("bob does not see the machine that is open to them")
	}
}
