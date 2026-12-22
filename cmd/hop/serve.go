package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/reorx/hop/internal/install"
	"github.com/reorx/hop/internal/notify"
	"github.com/reorx/hop/internal/serve"
	"github.com/reorx/hop/internal/store"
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
	readNotify := notifyFlags(fs)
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
	notifyConfig, err := readNotify()
	if err != nil {
		return usageError{fmt.Sprintf("%v。\n执行 hop serve -h 查看用法。", err)}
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
	server, err := serve.Open(serve.Config{Database: dir.database(), HostKey: dir.hostKey(), Address: address, PublicURL: *publicURL, Notify: notifyConfig}, on)
	if err != nil {
		return err
	}
	return server.Run(ctx)
}

// notifyKinds is what people can be told about, with what to call it here.
var notifyKinds = []struct{ kind, about string }{
	{store.AlertOffline, "离线，或登录服务没响应"},
	{store.AlertPending, "有新机器等你确认"},
	{store.AlertHostKey, "主机密钥变了"},
	{store.AlertKeyReused, "有人在别处使用机器的密钥"},
	{store.AlertExpiring, "3 天后到期"},
	{store.AlertLogin, "有人登录"},
}

const defaultNotify = store.AlertOffline + "," + store.AlertPending + "," + store.AlertHostKey + "," + store.AlertKeyReused + "," + store.AlertExpiring

func listNotifyKinds() string {
	var all []string
	for _, k := range notifyKinds {
		all = append(all, k.kind+"（"+k.about+"）")
	}
	return strings.Join(all, "、")
}

// notifyFlags adds the flags about notifications. What it returns reads them, once
// they have been parsed. Its errors never have an address, which can be a secret.
func notifyFlags(fs *flag.FlagSet) func() (notify.Config, error) {
	ntfyURL := fs.String("ntfy-url", "", "把通知发到 ntfy，填主题的完整`网址`，如 https://ntfy.example.com/hop。知道主题名的人就能看到通知，要当密码保管")
	ntfyToken := fs.String("ntfy-token", "", "主题需要的访问`令牌`。用环境变量给，写在命令行里，这台服务器上的其他用户也能看到")
	webhookURL := fs.String("webhook-url", "", "把通知用 POST 发到这个`网址`，内容是 JSON。可以和 ntfy 同时用")
	kinds := fs.String("notify", defaultNotify, "通知哪些`情况`，用逗号分开。可以写的有："+listNotifyKinds())
	offlineAfter := fs.String("offline-after", "10m", "机器断开`多久`才通知，如 10m、1h、12h。每台机器可以单独设置")
	return func() (c notify.Config, err error) {
		c.NtfyToken = strings.TrimSpace(*ntfyToken)
		if c.NtfyURL, err = targetURL(*ntfyURL); err != nil || c.NtfyURL != "" && !strings.Contains(strings.SplitN(c.NtfyURL, "://", 2)[1], "/") || strings.HasSuffix(c.NtfyURL, "/") {
			return c, errors.New("--ntfy-url 要填主题的完整网址，如 https://ntfy.example.com/hop")
		}
		if c.WebhookURL, err = targetURL(*webhookURL); err != nil {
			return c, errors.New("--webhook-url 要填完整的网址，如 https://example.com/hook")
		}
		if c.Kinds, err = parseNotifyKinds(*kinds); err != nil {
			return c, err
		}
		c.OfflineAfter, err = time.ParseDuration(*offlineAfter)
		if c.OfflineAfter <= 0 && (err == nil || *offlineAfter == "never") {
			return c, fmt.Errorf("--offline-after 要写断开多久才通知，如 10m、1h、12h，现在是 %q。不想收到离线的通知，就在 --notify 里去掉 offline", *offlineAfter)
		}
		if err != nil || c.OfflineAfter < time.Second {
			return c, fmt.Errorf("--offline-after 要写断开多久才通知，如 10m、1h、12h，现在是 %q", *offlineAfter)
		}
		return c, nil
	}
}

// targetURL is "" for no URL.
func targetURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	if s != "" && (err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "") {
		return "", errors.New("not a URL")
	}
	return s, nil
}

func parseNotifyKinds(s string) (kinds []string, err error) {
	for kind := range strings.SplitSeq(s, ",") {
		kind = strings.TrimSpace(kind)
		switch {
		case kind == "" || slices.Contains(kinds, kind):
		case !slices.Contains(store.AlertKinds, kind):
			return nil, fmt.Errorf("--notify 里的 %q 不认识。可以写的有：%s，用逗号分开", kind, listNotifyKinds())
		default:
			kinds = append(kinds, kind)
		}
	}
	if len(kinds) == 0 {
		return nil, fmt.Errorf("--notify 至少要写一种。可以写的有：%s，用逗号分开", listNotifyKinds())
	}
	return kinds, nil
}
