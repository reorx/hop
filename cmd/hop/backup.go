package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/reorx/hop/internal/store"
)

func init() {
	register(command{name: "backup", summary: "备份数据库和主机密钥，hop 运行时也能执行", run: runBackup})
}

const backupAbout = `把数据库和主机密钥备份到一个目录，它必须是空的或不存在。hop 正在运行时也能执行。
恢复时停掉 hop，把备份目录当作数据目录使用。`

func runBackup(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	path := dataDirFlag(fs)
	positional, err := parseFlags(fs, args, out, backupAbout, "目录")
	if err != nil {
		return err
	}
	from, to := dataDir(*path), dataDir(positional[0])
	if err := to.fill(func() error { return copyData(ctx, from, to) }); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "已备份到 %s。里面有 hop 的主机密钥，拿到它就能冒充 hop，请妥善保管。\n", to)
	return err
}

func copyData(ctx context.Context, from, to dataDir) error {
	for _, file := range []struct{ from, to string }{
		{from.hostKey(), to.hostKey()},
		{from.hostPublicKey(), to.hostPublicKey()},
	} {
		content, err := os.ReadFile(file.from)
		if err != nil {
			return err
		}
		if err := writePrivate(file.to, content); err != nil {
			return err
		}
	}
	return store.Backup(ctx, from.database(), to.database())
}
