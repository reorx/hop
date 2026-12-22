package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
	"github.com/reorx/hop/internal/text"
)

func (c *CLI) personList(ctx context.Context, in call) (result, error) {
	people, err := c.ops.People(ctx, in.PersonID)
	if err != nil {
		return result{}, err
	}
	machines, err := c.ops.Machines(ctx, in.PersonID, false)
	if err != nil {
		return result{}, err
	}
	now := time.Now()
	rows := [][]string{{"名字", "公钥类型", "指纹", "上次使用", "注释"}}
	for _, p := range people {
		for _, k := range p.Keys {
			used := "还没用过"
			if k.LastUsedAt != nil {
				used = text.When(*k.LastUsedAt, now)
			}
			rows = append(rows, []string{p.Name, keyType(k), k.Fingerprint, used, ops.OneLine(k.Comment)})
		}
	}
	t := text.Table(rows, nil) + "\n能登录哪些机器\n" + text.Table(whatPeopleMay(people, machines), nil)
	return result{text: t, json: map[string]any{"people": peopleToJSON(people)}}, nil
}

// whatPeopleMay has a line for each person, and more for members with several grants.
func whatPeopleMay(people []store.Person, machines []ops.Machine) (rows [][]string) {
	namesOf := func(may func(ops.Machine) bool) string {
		var names []string
		for _, m := range machines {
			if may(m) {
				name := m.Name
				if m.State == ops.StateInvited {
					name += "（还没接入）"
				}
				names = append(names, name)
			}
		}
		return join(names)
	}
	for _, p := range people {
		var lines []string
		for _, g := range p.Groups {
			names := namesOf(func(m ops.Machine) bool { return m.Group == g })
			if names == "" {
				names = "现在没有机器"
			}
			lines = append(lines, "分组 "+g+"："+names)
		}
		if len(p.Machines) > 0 {
			lines = append(lines, "单独开放："+namesOf(func(m ops.Machine) bool { return slices.Contains(p.Machines, m.Name) }))
		}
		switch {
		case p.Role == store.RoleAdmin:
			lines = []string{"所有机器"}
		case len(lines) == 0:
			lines = []string{"还没有开放任何机器"}
		}
		name, role := p.Name, text.Role(p.Role)
		for _, line := range lines {
			rows = append(rows, []string{name, role, line})
			name, role = "", ""
		}
	}
	return rows
}

func (c *CLI) personAdd(ctx context.Context, in call) (result, error) {
	name, edit := in.args[0], ops.AccessEdit{AddGroups: in.flags["group"], AddMachines: in.flags["machine"]}
	if in.has("admin") {
		edit.Role = store.RoleAdmin
		if in.has("group") || in.has("machine") {
			return result{}, errAdminHasAll
		}
	}
	key, err := readKey(ctx, in.Request, personKey)
	if err != nil {
		return result{}, err
	}
	added, err := c.ops.AddPerson(ctx, in.PersonID, name, key, edit)
	if err != nil {
		return result{}, err
	}
	return result{text: AddedPerson(added)}, nil
}

var errAdminHasAll = misuse("管理员能登录所有机器，不用再写 --group 和 --machine")

func (c *CLI) personSet(ctx context.Context, in call) (result, error) {
	name := in.args[0]
	edit := ops.AccessEdit{Role: store.RoleMember, AddGroups: in.flags["group"], AddMachines: in.flags["machine"]}
	switch {
	case in.has("admin") == in.has("member"):
		return result{}, misuse("要写 --admin 或者 --member，两个里面写一个")
	case in.has("admin") && len(in.flags) > 1:
		return result{}, errAdminHasAll
	case in.has("admin"):
		edit.Role = store.RoleAdmin
	}
	changed, err := c.ops.EditAccess(ctx, in.PersonID, name, edit)
	if err != nil {
		return result{}, err
	}
	t := "已把 " + name + " 改成" + text.Role(edit.Role) + "。"
	if changed.Same {
		t = "没有改动，" + name + " 本来就是" + text.Role(edit.Role) + "。"
	}
	t += text.CanLogIn(name, edit.Role, changed.Now) + "\n" + lossText(changed) + howToGrant(name, edit.Role, changed.Now)
	t += keysText(changed, needKeys([]string{name}), []string{name}) + later(changed, edit.Role, edit.AddGroups)
	return result{text: t}, nil
}

func (c *CLI) grant(ctx context.Context, in call) (result, error) {
	name, groups, machines := in.args[0], in.flags["group"], in.flags["machine"]
	if len(groups)+len(machines) == 0 {
		return result{}, misuse("没有写要开放什么，加上 --group 组 或 --machine 机器")
	}
	changed, err := c.ops.EditAccess(ctx, in.PersonID, name, ops.AccessEdit{AddGroups: groups, AddMachines: machines})
	if err != nil {
		return result{}, err
	}
	t := "已给 " + name + " 开放" + listed(groups, machines) + "。"
	if changed.Same {
		t = "没有改动，已经给 " + name + " 开放过" + listed(groups, machines) + "。"
	}
	t += text.CanLogIn(name, store.RoleMember, changed.Now) + "\n"
	return result{text: t + keysText(changed, needKeys([]string{name}), nil) + later(changed, store.RoleMember, groups)}, nil
}

func (c *CLI) ungrant(ctx context.Context, in call) (result, error) {
	name, groups, machines := in.args[0], in.flags["group"], in.flags["machine"]
	what := "全部分组和机器"
	switch {
	case !in.has("all") && len(groups)+len(machines) == 0:
		return result{}, misuse("没有写要收回什么，加上 --group 组 或 --machine 机器，全部收回就写 --all")
	case in.has("all") && len(groups)+len(machines) > 0:
		return result{}, misuse("--all 是全部收回，不能再写 --group 和 --machine")
	case !in.has("all"):
		what = strings.TrimPrefix(listed(groups, machines), " ")
	}
	changed, err := c.ops.EditAccess(ctx, in.PersonID, name, ops.AccessEdit{DropGroups: groups, DropMachines: machines, DropAll: in.has("all")})
	if err != nil {
		return result{}, err
	}
	t := "已收回开放给 " + name + " 的" + spaced(what) + "。" + text.CanLogIn(name, store.RoleMember, changed.Now) + "\n"
	return result{text: t + lossText(changed) + keysText(changed, "", []string{name})}, nil
}

// listed names what is granted or taken away.
func listed(groups, machines []string) string {
	var all []string
	for _, g := range groups {
		all = append(all, "分组 "+g)
	}
	for _, m := range machines {
		all = append(all, strings.TrimSuffix(strings.ToLower(m), names.Suffix))
	}
	slices.Sort(all[len(groups):])
	return spaced(join(slices.Compact(all)))
}

// spaced puts a space before Latin letters and digits, like everywhere between
// them and Chinese.
func spaced(t string) string {
	if t != "" && t[0] < utf8.RuneSelf {
		return " " + t
	}
	return t
}

// lossText tells who cannot log in any more, and who still can.
func lossText(c ops.AccessChange) string {
	t := ""
	if machines := text.Enrolled(c.Lost); len(machines) > 0 {
		t = join(text.People(c.Lost)) + " 不能再登录 " + text.Machines(machines)
		if n := len(c.Dropped); n > 0 {
			t += fmt.Sprintf("，断开了 %d 个正在进行的登录", n)
		}
		t += "。\n"
	}
	for _, l := range c.Still {
		t += text.StillMay(l) + "\n"
	}
	return t
}

func needKeys(people []string) string {
	return "机器上还要有 " + join(people) + " 的公钥才能登录。"
}

// keysText tells what is left to do about public keys on the machines. need says
// why some have to be installed, and lost are the people whose keys have to go.
func keysText(c ops.AccessChange, need string, lost []string) string {
	t := ""
	if c.Install != "" {
		t += fmt.Sprintf(`
%s
在你自己的电脑上执行下面的命令补装。可以重复执行，已经有的会跳过：

%s
`, need, indent(c.Install))
	}
	if c.Remove != "" {
		comments := make([]string, len(lost))
		for i, name := range lost {
			comments[i] = "hop:" + name
		}
		t += fmt.Sprintf(`
机器上还留着 %s 的公钥，在能直接访问到机器的网络里，仍然可以用它登录。
在你自己的电脑上执行下面的命令，从这些机器的 authorized_keys 里删掉注释为 %s 的行：

%s
`, join(lost), join(comments), indent(c.Remove))
	}
	if len(c.Unreachable) > 0 {
		again := "等能登录了再执行一次"
		if c.Install != "" && c.Remove != "" {
			again = "等能登录了，把上面两条命令再执行一次"
		}
		t += "\n" + join(c.Unreachable) + " 现在登录不了，" + again + "。\n"
	}
	return t
}

// later tells about machines that enroll from now on.
func later(c ops.AccessChange, role string, groups []string) string {
	which := ""
	switch {
	case role == store.RoleAdmin:
		which = "以后接入的机器"
	case len(groups) > 0:
		which = "以后接入到 " + join(groups) + " 的机器"
	default:
		return ""
	}
	if (c.Install != "" || c.Remove != "") && len(c.Unreachable) == 0 {
		which = "\n" + which
	}
	if c.Install == "" || c.Remove != "" {
		return which + "会自动装上公钥。\n"
	}
	return which + "会自动装上，不用再执行。\n"
}

// howToGrant is for a member who cannot log in to anything.
func howToGrant(name, role string, now []ops.PersonMachine) string {
	if role == store.RoleAdmin || len(now) > 0 {
		return ""
	}
	return fmt.Sprintf("开放分组或单台机器：\n  ssh hop grant %s --group 组\n  ssh hop grant %s --machine 机器\n", name, name)
}

const (
	hintAfter = 2 * time.Second
	giveUp    = time.Minute
)

// expected is what a command wants on stdin, and what it says if that does not come.
type expected struct {
	name  string // of what is missing
	most  int64  // bytes; reading a little more shows that there is more
	tty   string
	still string
}

var personKey = expected{
	name:  "公钥",
	most:  64 << 10,
	tty:   "公钥要从文件传进来，不要用 ssh -t：ssh hop person add 名字 < 公钥文件.pub",
	still: "正在等公钥。按 Ctrl-C 停下，把公钥文件传进来：\n  ssh hop person add 名字 < 公钥文件.pub\n也可以把公钥那一行粘贴到这里，按回车，再按 Ctrl-D。\n",
}

// readKey reads stdin. Somebody who forgot the < sees nothing but a waiting ssh,
// so it says what it waits for, and stops waiting if nothing comes.
func readKey(ctx context.Context, r Request, want expected) ([]byte, error) {
	if r.TTY { // no end of file can come from a terminal in raw mode
		return nil, misuse("%s", want.tty)
	}
	type content struct {
		text []byte
		err  error
	}
	begun, done := make(chan struct{}), make(chan content, 1)
	go func() {
		var b bytes.Buffer
		_, err := io.CopyN(&b, r.Stdin, 1)
		close(begun)
		if err == nil {
			_, err = io.Copy(&b, io.LimitReader(r.Stdin, want.most))
		}
		if err == io.EOF {
			err = nil
		}
		done <- content{b.Bytes(), err}
	}()
	hint, stop := time.After(hintAfter), time.After(giveUp)
	for {
		select {
		case <-begun:
			begun, hint, stop = nil, nil, nil
		case <-hint:
			io.WriteString(r.Stderr, want.still)
		case <-stop:
			return nil, misuse("等了 1 分钟，没有收到%s", want.name)
		case got := <-done:
			return got.text, got.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// AddedPerson is what to tell whoever added a person, here or on the server.
func AddedPerson(added ops.AddedPerson) string {
	p := added.Person
	t := "已加入" + text.Role(p.Role) + " " + p.Name
	if !added.New {
		t = "已给 " + p.Name + " 加上一把公钥"
	}
	t += fmt.Sprintf("：%s %s", keyType(added.Key), added.Key.Fingerprint)
	if comment := ops.OneLine(added.Key.Comment); comment != "" {
		t += " " + comment
	}
	t += "\n" + text.CanLogIn(p.Name, p.Role, added.Access.Now) + "\n" + howToGrant(p.Name, p.Role, added.Access.Now)
	need := needKeys([]string{p.Name})
	if !added.New {
		need = "机器上还要有这把公钥，才能用它登录。"
	}
	return t + keysText(added.Access, need, nil) + later(added.Access, p.Role, p.Groups)
}

func (c *CLI) personRemove(ctx context.Context, in call) (result, error) {
	removed, err := c.ops.RemovePerson(ctx, in.PersonID, in.args[0])
	if err != nil {
		return result{}, err
	}
	t := "已移除 " + removed.Name
	if n := len(removed.Access.Dropped); n > 0 {
		t += fmt.Sprintf("，断开了 %d 个正在进行的登录", n)
	}
	t += "。" + removed.Name + " 不能再通过 hop 登录任何机器。\n"
	return result{text: t + keysText(removed.Access, "", []string{removed.Name})}, nil
}

func indent(command string) string { return "  " + strings.ReplaceAll(command, "\n", "\n  ") }

func (c *CLI) keys(ctx context.Context, in call) (result, error) {
	var keys []string
	var err error
	machine := in.value("machine")
	switch {
	case machine != nil && len(in.args) > 0:
		return result{}, misuse("人名和 --machine 只能写一个")
	case machine != nil:
		keys, err = c.ops.KeysFor(ctx, in.PersonID, *machine)
	case len(in.args) > 0:
		keys, err = c.ops.KeysOf(ctx, in.PersonID, in.args[0])
	default:
		keys, err = c.ops.Keys(ctx, in.PersonID)
	}
	if err != nil {
		return result{}, err
	}
	return result{text: strings.Join(keys, "\n") + "\n"}, nil
}
