package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// team has administrators alice and bob, and the members carol, who has a group,
// dave, who has a machine by itself, and 王工, who has nothing.
func (s *scene) team() {
	s.t.Helper()
	ok := func() *hub.Check { return &hub.Check{OK: true, HostKeyOK: true, At: time.Now()} }
	s.at("2026-12-22 09:00")
	s.person("bob", 101, "bob@work")
	lab := s.active("lab-1", ops.InviteOptions{Settings: ops.Settings{Note: new("放在 3 楼")}, User: new("ubuntu")})
	c0 := s.active("ctrl-0", settingsOf("现场", "", "东门控制器"))
	c1 := s.active("ctrl-1", settingsOf("现场", "2027-03-31", "西门控制器"))
	a := s.active("dock-1", settingsOf("码头", "", ""))
	must(s.ops.Revoke(s.ctx, s.alice, s.active("old-nas", ops.InviteOptions{}).Name))
	member := func(name string, key byte, e ops.AccessEdit) hub.Login {
		id := must(s.ops.AddPerson(s.ctx, s.alice, name, []byte(keyLine(key, name+"@home")), e)).Person.ID
		return hub.Login{PersonID: id, Person: name, StartedAt: time.Now()}
	}
	carol := member("carol", 102, ops.AccessEdit{AddGroups: []string{"现场"}})
	dave := member("dave", 103, ops.AccessEdit{AddMachines: []string{"lab-1"}})
	member("王工", 104, ops.AccessEdit{})
	alice := hub.Login{PersonID: s.alice, Person: "alice", StartedAt: time.Now()}
	s.connect(lab, hub.StateOnline, ok(), dave, alice)
	s.connect(c0, hub.StateOnline, ok(), alice, carol, carol)
	s.connect(a, hub.StateOnline, ok(), alice)
	s.connect(c1, hub.StateOnline, ok())
	s.at("2026-12-22 13:41")
	s.disconnect(c1, store.ReasonTimeout)
	s.at("2026-12-22 14:51")
	s.pending("dock-2", settingsOf("码头", "", ""))
	s.at(present)
}

func TestGoldenAccess(t *testing.T) {
	inScene(t, func(s *scene) {
		s.team()
		s.say("grant 王工 --group 现场")
		s.say("grant 王工 --group 现场")
		s.say("grant 王工 --machine lab-1 --machine Dock-1.hop")
		s.invite("cam-1", settingsOf("学校", "", ""))
		s.say("grant dave --group 学校")
		s.say("grant dave --machine cam-1")
		s.say("ungrant dave --machine lab-1")
		s.golden("grant")

		s.say("grant dave --group 学 校")
		s.say("grant dave --group 学效")
		s.say("grant dave --machine nobody")
		s.say("grant dave --machine old-nas")
		s.say("grant nobody --machine lab-1")
		s.say("grant bob --machine lab-1")
		s.say("grant dave")
		s.say("grant")
		s.golden("grant-errors")
	})
	inScene(t, func(s *scene) {
		s.team()
		s.say("ungrant carol --group 现场")
		must(s.ops.EditAccess(s.ctx, s.alice, "carol", ops.AccessEdit{AddGroups: []string{"现场"}, AddMachines: []string{"ctrl-0", "lab-1"}}))
		s.say("ungrant carol --group 现场")
		s.say("ungrant carol --all")
		s.golden("ungrant")

		s.say("ungrant carol --all")
		s.say("ungrant dave --group 现场")
		s.say("ungrant dave --machine ctrl-0")
		must(s.ops.EditAccess(s.ctx, s.alice, "carol", ops.AccessEdit{AddGroups: []string{"现场"}}))
		s.say("ungrant carol --machine ctrl-0")
		s.say("ungrant bob --machine ctrl-0")
		s.say("ungrant bob --all")
		s.say("ungrant dave")
		s.say("ungrant dave --all --machine lab-1")
		s.golden("ungrant-errors")
	})
}

func TestGoldenRoles(t *testing.T) {
	inScene(t, func(s *scene) {
		s.team()
		s.say("person set carol --admin")
		s.say("person set carol --admin")
		s.say("person set carol --member --group 码头 --machine ctrl-0")
		s.say("person set carol --member")
		s.say("person set bob --member")
		s.golden("person-set")

		s.say("person set alice --member")
		s.say("person set carol --member --group 现场")
		s.say("person set carol --admin --group 现场")
		s.say("person set carol --admin --member")
		s.say("person set carol")
		s.say("person set nobody --admin")
		s.golden("person-set-errors")
	})
	inScene(t, func(s *scene) {
		s.team()
		s.sayWith("person add erin --admin", "< erin.pub", keyLine(110, "erin@home"))
		s.sayWith("person add frank --group 现场 --group 码头 --machine lab-1", "< frank.pub", keyLine(111, "frank@home"))
		s.sayWith("person add carol", "< carol2.pub", keyLine(112, "carol@work"))
		s.sayWith("person add carol --group 码头", "< carol3.pub", keyLine(113, ""))
		s.sayWith("person add grace --admin --group 码头", "< grace.pub", keyLine(113, ""))
		s.sayWith("person add grace --group 学校", "< grace.pub", keyLine(113, ""))
		s.golden("person-add-access")
		s.invite("cam-1", settingsOf("码头", "", ""))
		s.say("person ls")
		s.say("person ls --json")
		s.golden("person-ls-access")
		s.say("keys carol")
		s.say("keys --machine lab-1")
		s.say("keys --machine nobody")
		s.say("keys --machine old-nas")
		s.say("keys nobody")
		s.say("keys carol --machine lab-1")
		s.golden("keys-access")
	})
}

func TestGoldenAccessToAMachine(t *testing.T) {
	inScene(t, func(s *scene) {
		s.team()
		s.say("show ctrl-0")
		s.say("show ctrl-0 --json")
		s.golden("show-access")
		must(s.ops.EditAccess(s.ctx, s.alice, "dave", ops.AccessEdit{AddMachines: []string{"ctrl-0", "dock-2"}}))
		must(s.ops.EditAccess(s.ctx, s.alice, "carol", ops.AccessEdit{AddMachines: []string{"ctrl-0"}}))
		s.say("set ctrl-0 --group 码头")
		s.say("set ctrl-1 --group -")
		s.say("set lab-1 --group 现场 --note 换了位置")
		s.golden("set-group")

		s.say("invite cam-1 --group 现场")
		s.say("confirm cam-1 " + s.pending("cam-1", ops.InviteOptions{}))
		s.golden("enroll-access")

		s.invite("cam-2", ops.InviteOptions{})
		must(s.ops.EditAccess(s.ctx, s.alice, "dave", ops.AccessEdit{AddMachines: []string{"cam-2"}}))
		s.say("revoke cam-2")
		s.say("refuse dock-2")
		s.say("revoke ctrl-0")
		s.golden("revoke-access")
		s.say("log --since 1h")
		s.golden("log-access")
	})
}

func TestGoldenForMembers(t *testing.T) {
	inScene(t, func(s *scene) {
		s.team()
		s.sayAs("carol", "")
		s.sayAs("carol", "ls")
		s.sayAs("carol", "ls --json")
		s.sayAs("carol", "show ctrl-0")
		s.sayAs("carol", "show ctrl-1")
		s.sayAs("carol", "show ctrl-0 --json")
		s.sayAs("carol", "check ctrl-0")
		s.sayAs("carol", "check ctrl-1")
		s.sayAs("carol", "known-hosts")
		s.golden("member")
		for _, c := range available(true)[0].commands {
			s.sayAs("carol", "help "+c.name)
		}
		s.golden("member-help")
		s.sayAs("carol", "invite vendor-c --group 现场")
		s.sayAs("carol", "person")
		s.sayAs("carol", "log --json")
		s.sayAs("carol", "help revoke")
		s.sayAs("carol", "ls --all")
		s.sayAs("carol", "nonsense")
		s.sayAs("carol", "show dock-1")
		s.sayAs("carol", "show nobody --json")
		s.golden("member-errors")

		s.sayAs("王工", "")
		s.sayAs("王工", "ls --json")
		s.sayAs("王工", "known-hosts")
		s.golden("member-with-nothing")
	})
	inScene(t, func(s *scene) {
		s.team()
		for i, state := range []hub.Status{
			{State: hub.StateUnresponsive, Check: &hub.Check{}},
			{State: hub.StateUnresponsive, Check: &hub.Check{Refused: "Not allowed at this time"}},
			{State: hub.StateOnline, Check: &hub.Check{OK: true}},
			{State: hub.StateConnecting},
		} {
			m := s.active(fmt.Sprintf("cam-%d", i), settingsOf("现场", "", ""))
			state.Since = time.Now()
			if state.Check != nil {
				state.Check.At = time.Now()
			}
			s.live.set(m.ID, state)
		}
		s.active("cam-9", settingsOf("现场", "", ""))
		s.sayAs("carol", "ls")
		for _, name := range []string{"cam-0", "cam-1", "cam-2", "cam-3", "cam-9"} {
			s.sayAs("carol", "show "+name)
		}
		s.golden("member-show-less-common")
	})
}

// snapshot is everything in the database.
func (s *scene) snapshot() string {
	s.t.Helper()
	return fmt.Sprintf("%+v\n%+v\n%+v", must(s.store.ListPeople(s.ctx)), must(s.store.ListMachines(s.ctx, true)), must(s.store.Events(s.ctx, store.EventFilter{})))
}

// Every command there is: a member can use it because it is on this list, or is
// refused, and then nothing happens.
func TestMembersCanUseOnlyTheseCommands(t *testing.T) {
	allowed := []string{"ls", "show", "check", "known-hosts", "web", "help", "version"}
	inScene(t, func(s *scene) {
		s.team()
		carol := must(s.store.PersonByName(s.ctx, "carol")).ID
		var seen []string
		for _, section := range sections {
			for _, c := range section.commands {
				before := s.snapshot()
				for _, args := range [][]string{{}, {"ctrl-0"}, {"carol"}, {"ctrl-0", "x"}, {"dave", "--machine", "ctrl-0"}, {"dave", "--admin"}, {"dave", "--all"}, {"dock-2"}, {"--json"}, {"--help"}, {"--nonsense"}} {
					line := strings.TrimSpace(c.name + " " + strings.Join(args, " "))
					code, out, errOut := s.runAs(carol, "carol", line, keyLine(120, ""))
					if slices.Contains(allowed, c.name) {
						if strings.Contains(errOut, "只有管理员能用") && !strings.HasPrefix(line, "help ") {
							t.Errorf("%s was refused: %s", line, errOut)
						}
						continue
					}
					want := c.name + " 只有管理员能用。你能用的命令：ls、show、known-hosts、check、web、help、version\n"
					if code != ExitFailed || errOut != want || !slices.Contains(args, "--json") && out != "" {
						t.Errorf("%s: exit code %d, %q, %q", line, code, out, errOut)
					}
				}
				if s.snapshot() != before {
					t.Errorf("%s changed something", c.name)
				}
				if slices.Contains(allowed, c.name) {
					seen = append(seen, c.name)
				}
			}
		}
		if len(seen) != len(allowed) {
			t.Errorf("there are only %v", seen)
		}
		// The help lists these and no others.
		_, help, _ := s.runAs(carol, "carol", "help", "")
		for _, section := range sections {
			for _, c := range section.commands {
				if got, want := strings.Contains(help, "\n  "+c.name+" "), slices.Contains(allowed, c.name); got != want {
					t.Errorf("%s in the help: %t", c.name, got)
				}
			}
		}
	})
}

// Somebody adds a command and does not say who it is for.
func TestNewCommandsAreForAdministrators(t *testing.T) {
	inScene(t, func(s *scene) {
		s.team()
		ran := 0
		before := sections
		sections = append(slices.Clone(sections), section{"新的", []*command{{name: "new", flags: []string{"json"}, summary: "新命令", run: func(*CLI, context.Context, call) (result, error) {
			ran++
			return result{text: "done\n"}, nil
		}}}})
		defer func() { sections = before }()
		carol := must(s.store.PersonByName(s.ctx, "carol")).ID
		if code, out, errOut := s.runAs(carol, "carol", "new", ""); code != ExitFailed || ran != 0 || out != "" || !strings.HasPrefix(errOut, "new 只有管理员能用。") {
			t.Errorf("a member: exit code %d, %q, %q", code, out, errOut)
		}
		if code, _, _ := s.run("new", ""); code != ExitOK || ran != 1 {
			t.Errorf("an administrator: exit code %d", code)
		}
		if _, help, _ := s.runAs(carol, "carol", "help", ""); strings.Contains(help, "新命令") {
			t.Error("the help shows it to members")
		}
	})
}

// A machine that is there and one that is not get the same answer, except for the
// name, and nothing a member gets to see has the name of a machine that they may
// not log in to.
func TestMembersDoNotLearnAboutOtherMachines(t *testing.T) {
	inScene(t, func(s *scene) {
		s.team()
		carol := must(s.store.PersonByName(s.ctx, "carol")).ID
		hidden := []string{"lab-1", "dock-1", "dock-2", "old-nas"} // with access, without it, pending and revoked
		for _, line := range []string{"show %s", "show %s --json", "check %s", "check %s --json", "show %s x", "confirm %s x", "help %s"} {
			answer := func(name string) string {
				code, out, errOut := s.runAs(carol, "carol", fmt.Sprintf(line, name), "")
				return strings.ReplaceAll(fmt.Sprintf("%d\n%s\n%s", code, out, errOut), name, "NAME")
			}
			want := answer("nowhere")
			for _, name := range hidden {
				if got := answer(name); got != want {
					t.Errorf(line+": %s\nwant %s", name, got, want)
				}
			}
		}

		random := rand.New(rand.NewPCG(11, 12))
		answers := 0
		for i := range 3000 {
			line := randomLine(random)
			if i%2 == 0 {
				line = []string{"ls ", "show ", "check ", "known-hosts ", "help ", "web "}[random.IntN(6)] + line[:len(line)*random.IntN(2)]
			}
			code, out, errOut := s.runAs(carol, "carol", line, "")
			if code == ExitOK {
				answers++
			}
			for _, name := range append(hidden, "放在 3 楼", "东门", "edge-node", "203.0.113", "码头") {
				if strings.Contains(out+errOut, name) && !strings.Contains(line, name) {
					t.Fatalf("%q shows %s:\n%s%s", line, name, out, errOut)
				}
			}
			for _, name := range []string{"alice", "bob", "dave"} {
				if strings.Contains(out, name) && !strings.Contains(line, name) {
					t.Fatalf("%q shows %s:\n%s", line, name, out)
				}
			}
		}
		if answers < 200 {
			t.Errorf("only %d commands worked, the test proves little", answers)
		}
	})
}

// A connection to hop lasts for days. What somebody may do is looked up for every
// command.
func TestRolesAreLookedUpEveryTime(t *testing.T) {
	inScene(t, func(s *scene) {
		s.team()
		bob := must(s.store.PersonByName(s.ctx, "bob")).ID
		as := func(line string) (int, string) {
			code, out, errOut := s.runAs(bob, "bob", line, "")
			return code, out + errOut
		}
		if code, out := as("person ls"); code != ExitOK {
			t.Fatal(out)
		}
		must(s.ops.EditAccess(s.ctx, s.alice, "bob", ops.AccessEdit{Role: store.RoleMember}))
		if code, out := as("person ls"); code != ExitFailed || !strings.Contains(out, "只有管理员能用") {
			t.Errorf("as a member: %d, %s", code, out)
		}
		if code, out := as("ls"); code != ExitOK || !strings.Contains(out, "名字是 bob") {
			t.Errorf("as a member: %d, %s", code, out)
		}
		must(s.ops.RemovePerson(s.ctx, s.alice, "bob"))
		for _, line := range []string{"", "ls", "help", "version", "web", "nonsense", "person ls"} {
			if code, out := as(line); code != ExitFailed || out != "你已经被移除，不能再使用 hop\n要继续使用，请联系管理员\n" {
				t.Errorf("%q after being removed: %d, %s", line, code, out)
			}
		}
		_, out := as("ls --json")
		var got struct{ Error struct{ Code string } }
		if err := json.Unmarshal([]byte(out[:strings.LastIndex(out, "}")+1]), &got); err != nil || got.Error.Code != "not_allowed" {
			t.Errorf("%s: %v", out, err)
		}
	})
}

// Somebody who stops being an administrator while a command is waiting for input
// does not finish it.
func TestRoleChangesDuringACommand(t *testing.T) {
	inScene(t, func(s *scene) {
		s.team()
		bob := must(s.store.PersonByName(s.ctx, "bob")).ID
		var out, errOut strings.Builder
		code := s.cli.Run(s.ctx, Request{PersonID: bob, Person: "bob", Line: "person add erin --admin", Stdout: &out, Stderr: &errOut, Stdin: readerFunc(func() string {
			must(s.ops.EditAccess(s.ctx, s.alice, "bob", ops.AccessEdit{Role: store.RoleMember}))
			return keyLine(120, "")
		})})
		if code != ExitFailed || out.String() != "" || !strings.HasPrefix(errOut.String(), "person add 只有管理员能用。") {
			t.Errorf("exit code %d, %q, %q", code, out.String(), errOut.String())
		}
		if _, err := s.store.PersonByName(s.ctx, "erin"); err == nil {
			t.Error("erin was added all the same")
		}
	})
}

// readerFunc is asked once for all there is to read.
func readerFunc(content func() string) *lazyReader { return &lazyReader{content: content} }

type lazyReader struct {
	content func() string
	left    *strings.Reader
}

func (r *lazyReader) Read(b []byte) (int, error) {
	if r.left == nil {
		r.left = strings.NewReader(r.content())
	}
	return r.left.Read(b)
}

func TestAlertAfterInJSON(t *testing.T) {
	for want, d := range map[string]*time.Duration{
		"": nil, "never": new(time.Duration(0)), "12h": new(12 * time.Hour), "48h": new(48 * time.Hour), "90m": new(90 * time.Minute), "45s": new(45 * time.Second),
	} {
		if got := alertAfter(d); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
}

// Programs rely on what was there before there were members: system is there even
// if the machine has told nothing about itself.
func TestSystemInJSON(t *testing.T) {
	enrolled := ops.Machine{Machine: store.Machine{Name: "m", Status: store.StatusActive, EnrolledAt: new(time.Now())}}
	for want, m := range map[string]ops.Machine{`"system":{}`: enrolled, `"sessions":[]`: {}} {
		got := string(must(json.Marshal(machineToJSON(m))))
		if !strings.Contains(got, want) || strings.Contains(got, "system") != (m.EnrolledAt != nil) {
			t.Errorf("%s", got)
		}
	}
}
