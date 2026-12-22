package text

import (
	"fmt"
	"slices"
	"strings"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// Role is what somebody is.
func Role(role string) string {
	if role == store.RoleAdmin {
		return "管理员"
	}
	return "成员"
}

// Via is why somebody may log in to a machine.
func Via(l ops.PersonMachine) string {
	switch l.Via {
	case store.ViaAdmin:
		return "管理员"
	case store.ViaGroup:
		return "开放了分组 " + l.Group
	}
	return "单独开放"
}

const mostNames = 8

// Machines names machines, or some of them if there are many.
func Machines(names []string) string {
	if len(names) > mostNames {
		return fmt.Sprintf("%s 等 %d 台", strings.Join(names[:mostNames], "、"), len(names))
	}
	return strings.Join(names, "、")
}

// CanLogIn is a sentence about all that a person may log in to now.
func CanLogIn(person, role string, now []ops.PersonMachine) string {
	if role == store.RoleAdmin {
		return person + " 现在能登录所有机器，也能管理 hop。"
	}
	var users, later []string
	byUser := map[string][]string{}
	for _, l := range now {
		if !l.Enrolled {
			later = append(later, l.Machine)
			continue
		}
		if byUser[l.User] == nil {
			users = append(users, l.User)
		}
		byUser[l.User] = append(byUser[l.User], l.Machine)
	}
	switch {
	case len(users) == 0 && len(later) == 0:
		return person + " 现在什么都登录不了。"
	case len(users) == 0:
		return person + " 现在还没有能登录的机器。" + Machines(later) + " 接入后就能登录，公钥会自动装上。"
	}
	can := make([]string, len(users))
	for i, u := range users {
		can[i] = "以 " + u + " 登录 " + Machines(byUser[u])
	}
	if one := byUser[users[0]]; len(users) == 1 && len(one) > 1 {
		can[0] = fmt.Sprintf("以 %s 登录 %d 台机器：%s", users[0], len(one), strings.Join(one[:min(len(one), mostNames)], "、"))
		if len(one) > mostNames {
			can[0] += " 等"
		}
	}
	t := person + " 现在能" + strings.Join(can, "，") + "。"
	if len(later) > 0 {
		t += Machines(later) + " 接入后也能登录，公钥会自动装上。"
	}
	return t
}

// WhoMayLogIn lists people by the reason why they may log in to a machine, such as
// "alice、bob（管理员）".
func WhoMayLogIn(all []ops.PersonMachine) (groups []string) {
	for _, via := range []string{store.ViaAdmin, store.ViaGroup, store.ViaMachine} {
		var names []string
		why := ""
		for _, l := range all {
			if l.Via == via {
				names, why = append(names, l.Person), Via(l)
			}
		}
		if len(names) > 0 {
			groups = append(groups, strings.Join(names, "、")+"（"+why+"）")
		}
	}
	return groups
}

// StillMay explains why something that was taken away makes no difference.
func StillMay(l ops.PersonMachine) string {
	return l.Person + " 仍然能登录 " + l.Machine + "，因为" + viaClause(l) + "。"
}

func viaClause(l ops.PersonMachine) string {
	switch l.Via {
	case store.ViaAdmin:
		return "是管理员"
	case store.ViaMachine:
		return "这一台是单独开放的"
	}
	return Via(l)
}

// People are the names in l, each once.
func People(l []ops.PersonMachine) (names []string) {
	for _, one := range l {
		if !slices.Contains(names, one.Person) {
			names = append(names, one.Person)
		}
	}
	return names
}

// Enrolled are the names of the machines in l that have enrolled, each once.
func Enrolled(l []ops.PersonMachine) (names []string) {
	for _, one := range l {
		if one.Enrolled && !slices.Contains(names, one.Machine) {
			names = append(names, one.Machine)
		}
	}
	return names
}

// GrantsGone tells what else ends with a machine that people could log in to
// because it was granted to them by itself, or is "" if nobody could.
func GrantsGone(m ops.EndedMachine) string {
	if len(m.Granted) == 0 {
		return ""
	}
	again := "重新接入"
	if m.Direct() {
		again = "重新加入"
	}
	return "单独开放给 " + strings.Join(m.Granted, "、") + " 的授权也去掉了，用同一个名字" + again + "后要再开放。"
}

// NothingGranted is for a member who cannot log in to any machine: what is the
// matter, and what to do.
func NothingGranted(name string) (title, about string) {
	return "还没有开放给你的机器", "你已经加入 hop，名字是 " + name + "。请管理员给你开放要用的机器。"
}

// AdviceForMembers tells members what the state of a machine means and what helps,
// or is "" if all is well. They cannot do anything on the machine.
func AdviceForMembers(m ops.Machine) string {
	const orAsk = "一直没恢复，就告诉管理员。"
	switch {
	case m.HostKeyChanged():
		return "先不要登录。这台机器的主机密钥和登记时不同，可能重装过系统，也可能是有人冒充。请管理员确认之后再登录。"
	case m.State == ops.StateUnresponsive && m.TurnedAway() != "":
		return "短时间内有人多次登录失败，机器暂时拒绝所有经 hop 的登录，最长 10 分钟后自动恢复。"
	case m.JustMissed():
		return justMissed + orAsk
	case m.State == ops.StateUnresponsive && m.Direct():
		return "hop 能访问到这台机器，但它的登录服务没有回应。" + orAsk
	case m.State == ops.StateUnresponsive:
		return "机器连着，但它的登录服务没有回应。" + orAsk
	case m.State == ops.StateOffline && m.Direct():
		return "hop 连不上它，可能是关机或断网。恢复之后，登录时 hop 会马上重新连接。" + orAsk
	case m.State == ops.StateOffline && m.NeverConnected:
		return "它刚接入，通常 10 秒内会连上。一直没连上，就告诉管理员。"
	case m.State == ops.StateOffline:
		return "可能是关机或断网，恢复后会自动连上。" + orAsk
	}
	return ""
}
