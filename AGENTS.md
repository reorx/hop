# hop

一个 Go 程序，让人用 `ssh 名字.hop` 登录分散在各处的服务器。连不进去的机器用系统自带的 `ssh -N -R` 拨入，人用系统自带的 `ssh` 经 `ProxyJump` 登录，hop 按名字把两边接起来。

现状：第 1 期（拨入与命令行）和第 2 期（网页）做完了，在一次性虚拟机里通过了验收，还没有部署到真实的服务器。下一步是第 3 期的分组授权、直连和通知。

## 代码在哪

- `cmd/hop` — 入口：`serve`、`init`、`backup`、`person add`、`version`。
- `internal/ops` — 接入、确认、吊销等全部操作。`internal/cli`（`ssh hop` 的命令）和网页都只调用它，不绕过它直接改库或断连接。`timeline.go` 从连接记录算出每台机器的在线时段。
- `internal/hub` — 在线连接表、接线、断开，不依赖 SSH 库；`internal/sshd` — SSH 监听和认证，把连接交给 `hub`、`cli`、`ops`。
- `internal/store` — SQLite；`internal/names` — 名字、核对码的规则；`internal/text` — 中文写法。
- `internal/install` — 安装脚本模板和机器拨入用的 ssh 参数；`internal/httpd` — HTTP：安装脚本、健康检查和网页。`gate.go` 是登录校验和全部地址，默认都要登录；`actions.go` 是网页上的操作；`views/` 是模板，`static/` 是样式、脚本和字体，都编进程序。
- `internal/serve` — 把上面各部分组装成运行中的 hop，`hop serve` 和 `internal/e2e` 的端到端测试共用。
- `deploy/` — systemd 服务和反向代理的配置示例。

## 常用命令

- `make test` — 全部静态检查和测试。只测一个包：`mise exec -- go test ./internal/store`
- `scripts/e2e-linux.sh [Lima 模板]` — 在一次性的 Linux 虚拟机里跑端到端测试，默认 `debian-12`，约半分钟
- `scripts/install-linux.sh [系统…]` — 在一次性虚拟机里测安装脚本，默认四个系统同时跑，约 17 分钟，只测 `debian-12` 约 6 分钟；改了 `internal/install/install.sh` 就要跑。加 `--slow` 测断网、重启、开机时没有网络
- `make build` — 编译本机用的 `dist/hop`
- `make -j2 dist` — 编译部署用的 `dist/hop-linux-amd64`、`dist/hop-linux-arm64`，静态链接

## 先读

- `kb/plans/2026-12-22-hop/index.md` — 总 plan：概念、状态、安全承诺、分期、关键决策。做任何一期之前先读。
- `kb/plans/2026-12-22-hop/dial-in-cli.md` — 第 1 期的 spec，`web-console.md` 是第 2 期，`access-direct-alerts.md` 是第 3 期。
- `kb/plans/2026-12-22-hop/poc/` — 验证程序和实测结果，只作参考。
- `kb/plans/2026-12-22-hop/mockups/console.html` — 网页的可点击原型，用户确认过。改界面或文案之前先看它。
- `internal/httpd/static/app.js` 的开头 — 页面怎么自动更新，模板里的 `data-…` 属性是什么意思。改 `views/` 之前先读。

## 文档

- `README.md` — 只写给使用 hop 的人。开发信息放本文件或 `kb/docs/`；改了使用者能感知的行为或限制，同步改它。
- `kb/docs/deploy.md` — 部署、备份、恢复、升级、回退。改 `hop` 的启动参数、数据目录、`deploy/`、数据库格式之前先读，改完同步。改了里面的命令，要在全新的虚拟机上照着执行一遍。
- `kb/docs/your-computer.md` — 每个人怎么配置自己的电脑，登录不上时怎么办。改 ssh 配置的写法、`known-hosts`、登录失败的英文说明时同步。

## 约束

- hop 不保存任何能登录机器的密码或私钥，会话内容对它必须始终是密文。
- 仓库以后可能公开：代码、测试数据、`kb/` 和提交信息里不写真实的服务器地址、域名、内部主机名和客户名。部署配置和上线计划放在部署方自己的仓库。
- 拒绝 SSH 通道时附带的说明只能用 ASCII，OpenSSH 会把中文显示成乱码。
- 网页的内容安全策略禁止内联的样式和脚本，也不从别的网站加载任何东西。页面上会变的内容都要放在带 `data-part` 的块里，否则自动更新不到。

## 约定

- 行为测试先写，再实现。Go 版本由 mise 管理，命令前加 `mise exec --`。
- 给人看的中文：状态、时间、事件的写法在 `internal/text`，操作失败的说明在 `internal/ops/errors.go`，命令行和网页共用。改了 `ssh hop` 的输出，用 `mise exec -- go test ./internal/cli -update` 重新生成 golden 文件，再看差异。
- 临时产物放 `tmp/<日期>-<任务>/`，不进 git。
