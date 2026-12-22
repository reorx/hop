package cli

import (
	"context"
	"time"

	"github.com/reorx/hop/internal/text"
)

func (c *CLI) notifyTest(ctx context.Context, in call) (result, error) {
	if err := c.ops.TestAlert(ctx, in.PersonID); err != nil {
		return result{}, err
	}
	return result{text: "测试通知已经发出，看看手机收到没有。\n没有收到，就检查手机上订阅的主题和 hop 启动参数里写的是不是同一个。\n"}, nil
}

const (
	alertsOffHint = `由部署 hop 的人在 hop serve 的启动参数里设置，再重启 hop：
  发到 ntfy：--ntfy-url 主题的完整地址，或环境变量 HOP_NTFY_URL
  发到别的程序：--webhook-url 接收的地址，或环境变量 HOP_WEBHOOK_URL`
	alertErrorHint = "由部署 hop 的人检查 hop serve 启动参数里的通知地址和令牌，改了要重启 hop"
)

// alertsFailing goes below the list of machines, because without alerts nobody is
// told when something happens to them. It is "" if all is well.
func (c *CLI) alertsFailing(ctx context.Context, in call) (string, error) {
	since, reason, err := c.ops.AlertsFailing(ctx, in.PersonID)
	if err != nil || reason == "" {
		return "", err
	}
	return "\n注意：" + text.AlertsFailing(since, reason, time.Now()) + "修好后发一条测试通知：ssh hop notify test\n", nil
}
