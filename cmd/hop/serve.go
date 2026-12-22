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

	"github.com/reorx/hop/internal/install"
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
	listen := fs.String("listen", ":17300", "SSH 监听的`地址`")
	addr := fs.String("addr", "", "机器和人用来连接 SSH 端口的`地址`，如 hop.example.com:17300，会写进安装脚本，必填")
	http := fs.String("http", "127.0.0.1:7300", "HTTP 监听的`地址`，前面要有反向代理提供 HTTPS")
	publicURL := fs.String("public-url", "", "网页和安装脚本的`网址`，如 https://hop.example.com，必填。只能是整个域名，不能带路径")
	if _, err := parseFlags(fs, args, out, serveAbout); err != nil {
		return err
	}
	address, err := install.ParseAddress(*addr)
	if err != nil {
		return usageError{fmt.Sprintf("--addr %v，现在是 %q。\n执行 hop serve -h 查看用法。", err, *addr)}
	}
	u, err := url.Parse(*publicURL)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return usageError{fmt.Sprintf("--public-url 要填完整的网址，如 https://hop.example.com，现在是 %q。\n执行 hop serve -h 查看用法。", *publicURL)}
	}
	if u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return usageError{fmt.Sprintf("--public-url 只能是整个域名，后面不能带路径，如 https://hop.example.com，现在是 %q。\n执行 hop serve -h 查看用法。", *publicURL)}
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	var on serve.Listeners
	if on.SSH, err = net.Listen("tcp", *listen); err != nil {
		return err
	}
	if on.HTTP, err = net.Listen("tcp", *http); err != nil {
		on.SSH.Close()
		return err
	}
	dir := dataDir(*path)
	server, err := serve.Open(serve.Config{Database: dir.database(), HostKey: dir.hostKey(), Address: address, PublicURL: *publicURL}, on)
	if err != nil {
		return err
	}
	return server.Run(ctx)
}
