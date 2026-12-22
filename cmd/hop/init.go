package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"flag"
	"fmt"
	"io"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/store"
)

func init() {
	register(command{name: "init", summary: "生成主机密钥和数据库，部署时执行一次", run: runInit})
}

const initAbout = `生成 hop 的主机密钥和空数据库。目录必须是空的或不存在，已有的文件不会被覆盖。`

func runInit(_ context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	path := dataDirFlag(fs)
	if _, err := parseFlags(fs, args, out, initAbout); err != nil {
		return err
	}
	dir := dataDir(*path)
	var hostKey ssh.PublicKey
	if err := dir.fill(func() (err error) {
		hostKey, err = createData(dir)
		return err
	}); err != nil {
		return err
	}
	option := ""
	if *path != defaultDataDir {
		option = " --data-dir " + *path
	}
	_, err := fmt.Fprintf(out, `已在 %s 生成主机密钥和数据库。
主机密钥指纹：%s

接下来：
1. 加第一个能登录的人：hop person add 名字 --key-file 公钥文件%s
2. 备份，并把备份存到别的机器上：hop backup 目录%s
   主机密钥丢了又没有备份，所有机器都要重新接入。
`, dir, ssh.FingerprintSHA256(hostKey), option, option)
	return err
}

func createData(dir dataDir) (ssh.PublicKey, error) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	hostKey, err := ssh.NewPublicKey(public)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(private, "hop")
	if err != nil {
		return nil, err
	}
	if err := writePrivate(dir.hostKey(), pem.EncodeToMemory(block)); err != nil {
		return nil, err
	}
	if err := writePrivate(dir.hostPublicKey(), ssh.MarshalAuthorizedKey(hostKey)); err != nil {
		return nil, err
	}
	s, err := store.Create(dir.database())
	if err != nil {
		return nil, err
	}
	return hostKey, s.Close()
}
