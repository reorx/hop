package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/reorx/hop/internal/cli"
	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

func init() {
	register(command{name: "person", summary: "加一个管理员：hop person add 名字 --key-file 文件", run: runPerson})
}

const personAbout = `加一个管理员，或者给已有的人加一把公钥。hop 正在运行时也能执行。
部署时用它加第一个人，之后就能在自己的电脑上用 ssh hop person 管理。
管理员能登录所有机器，也能接入、吊销机器和增减人员，只加完全信任的人。
给已有的人加公钥时，原来是成员的仍然是成员。`

// runPerson only has add. The rest is for ssh hop, where it is known who asks.
func runPerson(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("person add", flag.ContinueOnError)
	path := dataDirFlag(flags)
	keyFile := flags.String("key-file", "", "公钥`文件`，名字以 .pub 结尾，必填")
	switch {
	case len(args) > 0 && args[0] == "add":
		args = args[1:]
	case len(args) == 0 || args[0][0] != '-':
		return usageError{"服务器上只有 hop person add 这一个用法，其他的在自己的电脑上用 ssh hop person。\n执行 hop person add -h 查看用法。"}
	}
	positional, err := parseFlags(flags, args, out, personAbout, "名字")
	if err != nil {
		return err
	}
	if *keyFile == "" {
		return usageError{"缺少 --key-file 公钥文件。\n执行 hop person add -h 查看用法。"}
	}
	added, err := addPerson(ctx, dataDir(*path), positional[0], *keyFile)
	var bad *ops.InputError
	if errors.As(err, &bad) && bad.Field == ops.FieldName {
		return usageError{bad.Error()}
	}
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, cli.AddedPerson(added))
	return err
}

func addPerson(ctx context.Context, dir dataDir, name, keyFile string) (ops.AddedPerson, error) {
	key, err := os.ReadFile(keyFile)
	if err != nil {
		return ops.AddedPerson{}, err
	}
	s, err := store.Open(dir.database())
	if errors.Is(err, fs.ErrNotExist) {
		return ops.AddedPerson{}, fmt.Errorf("%s 里没有 hop 的数据库。先执行 hop init，或者用 --data-dir 指定数据目录", dir)
	}
	if err != nil {
		return ops.AddedPerson{}, err
	}
	defer s.Close()
	edit := ops.AccessEdit{Role: store.RoleAdmin}
	if _, err := s.PersonByName(ctx, name); err == nil { // only gets another key
		edit = ops.AccessEdit{}
	}
	return ops.New(s, elsewhere{}, "").AddPerson(ctx, 0, name, key, edit)
}

// elsewhere stands in for the hub, which is in the process of hop serve. Whether a
// machine is online cannot be known here, so nobody is told that it is not. The
// rest of ops.Live is not needed to add a person.
type elsewhere struct{ ops.Live }

func (elsewhere) Status(int64) hub.Status { return hub.Status{State: hub.StateOnline} }
