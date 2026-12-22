package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/text"
)

func (c *CLI) personList(ctx context.Context, _ call) (result, error) {
	people, err := c.ops.People(ctx)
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
	return result{text: text.Table(rows, nil), json: map[string]any{"people": peopleToJSON(people)}}, nil
}

func (c *CLI) personAdd(ctx context.Context, in call) (result, error) {
	name := in.args[0]
	key, err := readKey(ctx, in.Request)
	if err != nil {
		return result{}, err
	}
	added, err := c.ops.AddPerson(ctx, in.PersonID, name, key)
	if err != nil {
		return result{}, err
	}
	return result{text: AddedPerson(added)}, nil
}

const (
	maxKeyFile = 64 << 10
	hintAfter  = 2 * time.Second
	giveUp     = time.Minute
)

// readKey reads stdin. Somebody who forgot the < sees nothing but a waiting ssh,
// so it says what it waits for, and stops waiting if nothing comes.
func readKey(ctx context.Context, r Request) ([]byte, error) {
	if r.TTY { // no end of file can come from a terminal in raw mode
		return nil, misuse("公钥要从文件传进来，不要用 ssh -t：ssh hop person add 名字 < 公钥文件.pub")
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
			_, err = io.Copy(&b, io.LimitReader(r.Stdin, maxKeyFile))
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
			io.WriteString(r.Stderr, "正在等公钥。按 Ctrl-C 停下，把公钥文件传进来：\n  ssh hop person add 名字 < 公钥文件.pub\n也可以把公钥那一行粘贴到这里，按回车，再按 Ctrl-D。\n")
		case <-stop:
			return nil, misuse("等了 1 分钟，没有收到公钥")
		case got := <-done:
			return got.text, got.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// AddedPerson is what to tell whoever added a person, here or on the server.
func AddedPerson(added ops.AddedPerson) string {
	name := added.Person.Name
	t := "已加入 " + name
	if !added.New {
		t = "已给 " + name + " 加上一把公钥"
	}
	t += fmt.Sprintf("：%s %s", keyType(added.Key), added.Key.Fingerprint)
	if comment := ops.OneLine(added.Key.Comment); comment != "" {
		t += " " + comment
	}
	t += "\n以后接入的机器会自动带上这把公钥。\n"
	if len(added.Without) == 0 {
		return t
	}
	return t + fmt.Sprintf(`
已经接入的 %d 台机器上还没有它，%s 用这把公钥登录不了这几台。
在你自己的电脑上执行下面的命令补装。可以重复执行，已经有的会跳过：

%s
%s`, len(added.Without), name, indent(ops.InstallKeysCommand(added.Without)), unreachable(added.Without))
}

func (c *CLI) personRemove(ctx context.Context, in call) (result, error) {
	removed, err := c.ops.RemovePerson(ctx, in.PersonID, in.args[0])
	if err != nil {
		return result{}, err
	}
	t := "已移除 " + removed.Name
	if removed.Logins > 0 {
		t += fmt.Sprintf("，断开了 %d 个正在进行的登录", removed.Logins)
	}
	t += "。" + removed.Name + " 不能再通过 hop 登录任何机器。\n"
	if len(removed.Machines) > 0 {
		t += fmt.Sprintf(`
机器上还留着 %s 的公钥，在能直接访问到机器的网络里，仍然可以用它登录。
在你自己的电脑上执行下面的命令，从各台机器的 authorized_keys 里删掉注释为 hop:%s 的行：

%s
%s`, removed.Name, removed.Name, indent(ops.RemoveKeysCommand(removed.Name, removed.Machines)), unreachable(removed.Machines))
	}
	return result{text: t}, nil
}

// unreachable names the machines that a command for all of them will not reach now.
func unreachable(machines []ops.Machine) string {
	var names []string
	for _, m := range machines {
		if m.State != ops.StateOnline {
			names = append(names, m.Name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "\n" + join(names) + " 现在登录不了，等能登录了再执行一次。\n"
}

func indent(command string) string { return "  " + strings.ReplaceAll(command, "\n", "\n  ") }

func (c *CLI) keys(ctx context.Context, _ call) (result, error) {
	lines, err := c.ops.Keys(ctx)
	if err != nil {
		return result{}, err
	}
	return result{text: strings.Join(lines, "\n") + "\n"}, nil
}
