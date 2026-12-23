package text

import (
	"reflect"
	"strings"
	"testing"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

func on(user string, enrolled bool, machines ...string) (out []ops.PersonMachine) {
	for _, m := range machines {
		out = append(out, ops.PersonMachine{Person: "alice", Machine: m, Via: store.ViaGroup, Group: "现场", User: user, Enrolled: enrolled})
	}
	return out
}

func TestCanLogIn(t *testing.T) {
	many := strings.Fields("a b c d e f g h i")
	for _, c := range []struct {
		role string
		now  []ops.PersonMachine
		want string
	}{
		{store.RoleAdmin, on("root", true, "relay-1"), "alice 现在能登录所有机器，也能管理 hop。"},
		{store.RoleMember, nil, "alice 现在什么都登录不了。"},
		{store.RoleMember, on("root", true, "relay-1"), "alice 现在能以 root 登录 relay-1。"},
		{store.RoleMember, on("root", true, "relay-1", "ctrl-0", "ctrl-1"), "alice 现在能以 root 登录 3 台机器：relay-1、ctrl-0、ctrl-1。"},
		{store.RoleMember, on("root", true, many...), "alice 现在能以 root 登录 9 台机器：a、b、c、d、e、f、g、h 等。"},
		{store.RoleMember, append(on("root", true, "a", "b"), on("ubuntu", true, "c")...), "alice 现在能以 root 登录 a、b，以 ubuntu 登录 c。"},
		{store.RoleMember, append(on("root", true, many...), on("ubuntu", true, "z")...), "alice 现在能以 root 登录 a、b、c、d、e、f、g、h 等 9 台，以 ubuntu 登录 z。"},
		{store.RoleMember, on("root", false, "new-1"), "alice 现在还没有能登录的机器。new-1 接入后就能登录，公钥会自动装上。"},
		{store.RoleMember, append(on("root", true, "a"), on("ubuntu", false, "new-1", "new-2")...), "alice 现在能以 root 登录 a。new-1、new-2 接入后也能登录，公钥会自动装上。"},
	} {
		if got := CanLogIn("alice", c.role, c.now); got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
}

func TestWhoMayLogIn(t *testing.T) {
	all := []ops.PersonMachine{{Person: "alice", Via: store.ViaAdmin}, {Person: "bob", Via: store.ViaMachine}, {Person: "carol", Via: store.ViaGroup, Group: "东区"}, {Person: "王工", Via: store.ViaAdmin}}
	if got, want := WhoMayLogIn(all), []string{"alice、王工（管理员）", "carol（开放了分组 东区）", "bob（单独开放）"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
	for via, want := range map[string]string{
		store.ViaAdmin: "bob 仍然能登录 a，因为是管理员。", store.ViaGroup: "bob 仍然能登录 a，因为开放了分组 东区。", store.ViaMachine: "bob 仍然能登录 a，因为这一台是单独开放的。",
	} {
		if got := StillMay(ops.PersonMachine{Person: "bob", Machine: "a", Via: via, Group: "东区"}); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

// Members get advice wherever administrators do, and none of it is something that
// they cannot do.
func TestAdviceForMembers(t *testing.T) {
	seen := map[string]bool{}
	direct := store.Machine{Mode: store.ModeDirect, Address: "web-1.example.com:22"}
	for _, m := range []ops.Machine{
		{Machine: direct, State: ops.StateOffline, Check: &hub.Check{Unreachable: true}},
		{Machine: direct, State: ops.StateUnresponsive, Check: &hub.Check{}},
		{Machine: direct, State: ops.StateOnline, Check: &hub.Check{Unreachable: true}},
		{State: ops.StateOffline}, {State: ops.StateOffline, NeverConnected: true},
		{Machine: store.Machine{LoginUser: "deploy", Startup: store.StartupManual}, State: ops.StateOffline},
		{State: ops.StateUnresponsive}, {State: ops.StateUnresponsive, Check: &hub.Check{Refused: "Not allowed at this time"}},
		{State: ops.StateOnline, Check: &hub.Check{OK: true}},
	} {
		advice := AdviceForMembers(m)
		if advice == "" || seen[advice] || strings.Contains(advice, "ssh hop") || strings.Contains(advice, "curl") || strings.Contains(advice, "example.com") {
			t.Errorf("%+v: %q", m, advice)
		}
		seen[advice] = true
	}
	for _, m := range []ops.Machine{{State: ops.StateConnecting}, {State: ops.StateOnline, Check: &hub.Check{OK: true, HostKeyOK: true}}} {
		if advice := AdviceForMembers(m); advice != "" {
			t.Errorf("%+v: %q", m, advice)
		}
	}
}
