package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"

	"github.com/reorx/hop/internal/serve"
)

func init() {
	register(command{name: "serve", summary: "运行 hop，由系统服务启动", run: runServe})
}

const serveAbout = `运行 hop，直到收到 SIGTERM 或 Ctrl-C。日志写到标准错误。
数据目录要先用 hop init 生成。`

func runServe(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	path := dataDirFlag(fs)
	listen := fs.String("listen", ":17300", "SSH 监听的`地址`，机器和人都连接这里")
	publicURL := fs.String("public-url", "", "机器下载安装脚本的`网址`，如 https://hop.example.com，必填")
	if _, err := parseFlags(fs, args, out, serveAbout); err != nil {
		return err
	}
	if u, err := url.Parse(*publicURL); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return usageError{fmt.Sprintf("--public-url 要填完整的网址，如 https://hop.example.com，现在是 %q。\n执行 hop serve -h 查看用法。", *publicURL)}
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	dir := dataDir(*path)
	server, err := serve.Open(serve.Config{Database: dir.database(), HostKey: dir.hostKey(), PublicURL: *publicURL}, listener)
	if err != nil {
		return err
	}
	return server.Run(ctx)
}
