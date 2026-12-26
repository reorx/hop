# hop

一个 Go 程序，让人用 `ssh 名字.hop` 登录分散在各处的服务器。连不进去的机器用系统自带的 `ssh -N -R` 拨入，人用系统自带的 `ssh` 经 `ProxyJump` 登录，hop 按名字把两边接起来。

现状：三期都做完了，在一次性虚拟机里通过了验收，2026-12-23 部署到了一台真实的服务器（部署方的记录在部署方自己的仓库）。第 1 期是拨入与命令行，第 2 期是网页，第 3 期是管理员和成员、按分组和单台开放机器，直连（hop 主动连接能访问到的服务器），以及机器出了问题时发到手机上的通知。之后又让没有 root 权限的用户也能接入机器，测过了，也升级到了那台服务器上，在一台真实的机器上接入成功。

## 代码在哪

- `cmd/hop` — 入口：`serve`、`init`、`backup`、`person add`、`version`。
- `internal/ops` — 接入、确认、吊销等全部操作。`internal/cli`（`ssh hop` 的命令）和网页都只调用它，不绕过它直接改库或断连接。`timeline.go` 从连接记录算出每台机器的在线时段。
- `internal/hub` — 在线连接表、接线、断开，不依赖 SSH 库，`direct.go` 是对直连机器的检查和重连；`internal/sshd` — SSH 监听和认证，把连接交给 `hub`、`cli`、`ops`。
- `internal/store` — SQLite；`internal/names` — 名字、核对码的规则；`internal/text` — 中文写法。
- `internal/install` — 安装脚本模板和机器拨入用的 ssh 参数。脚本有两种装法，看执行它的人自己决定：root 加 systemd，装成系统服务，东西在 `/etc/hop`；其余的装在执行者的家目录 `~/.config/hop`，由里面的 `dial` 保持连接，开机时靠用户服务或定时任务启动它，都不行就要人启动。hop 里用 `Machine.Startup` 区分，前一种是空的，不要用“登录用户是不是 root”判断。
- `internal/httpd` — HTTP：安装脚本、健康检查和网页。`gate.go` 是登录校验和全部地址，默认都要登录；`actions.go` 是对一台机器的操作，`forms.go` 是接入、加入和修改资料，`access.go` 是改权限，`bell.go` 是通知的提示；`views/` 是模板，`static/` 是样式、脚本和字体，都编进程序。
- `internal/notify` — 通知：看机器的状态和新的事件，先记进 `alerts` 再发到 ntfy 或 webhook。文字在 `message.go`，每一种的样子在 `testdata/messages.txt`。
- `internal/serve` — 把上面各部分组装成运行中的 hop，`hop serve` 和 `internal/e2e` 的端到端测试共用。
- `deploy/` — systemd 服务和反向代理的配置示例。
- `docs/`、`zensical.toml` — 文档站，`docs/` 里的每个 `.md` 都会发布，草稿和内部说明不放进去。`internal/docs` 只有测试，检查目录、写法、截图和内容有没有漏；`internal/demo` 是拍截图用的示例，真实的页面加虚构的数据，不编进 hop。

## 常用命令

- `make test` — 全部静态检查和测试。只测一个包：`mise exec -- go test ./internal/store`
- `scripts/e2e-linux.sh [Lima 模板]` — 在一次性的 Linux 虚拟机里跑端到端测试，默认 `debian-12`，约半分钟
- `scripts/install-linux.sh [系统…]` — 在一次性虚拟机里测安装脚本，默认四个系统同时跑，约 20 分钟，只测 `debian-12` 约 10 分钟；改了 `internal/install/install.sh` 就要跑。加 `--slow` 测断网、重启、开机时没有网络
- `make build` — 编译本机用的 `dist/hop`
- `make -j2 dist` — 编译部署用的 `dist/hop-linux-amd64`、`dist/hop-linux-arm64`，静态链接
- `make docs` — 检查文档并把网站构建到 `dist/docs/`，几秒。`make docs-serve` 在本机预览，`make docs-shots` 重拍截图，约 20 秒，加 `SHOTS="log edit"` 只拍这几张

## 先读

- `kb/plans/2026-12-22-hop/index.md` — 总 plan：概念、状态、安全承诺、分期、关键决策。做任何一期之前先读。
- `kb/plans/2026-12-22-hop/dial-in-cli.md` — 第 1 期的 spec，`web-console.md` 是第 2 期，`access-direct-alerts.md` 是第 3 期。
- `kb/plans/2026-12-23-non-root-enroll/index.md` — 没有 root 权限也能接入：两种装法的关系、登记协议、机器上装的文件、接不进来的情况。改 `internal/install` 或登记之前先读。
- `kb/plans/2026-12-22-hop/poc/` — 验证程序和实测结果，只作参考。
- `kb/plans/2026-12-22-hop/mockups/console-phase3.html` — 网页的可点击原型，用户确认过，包括第 2 期的 `console.html` 里的全部内容。改界面或文案之前先看它。
- `internal/httpd/static/app.js` 的开头 — 页面怎么自动更新，模板里的 `data-…` 属性是什么意思。改 `views/` 之前先读。

## 文档

`docs/` 写给使用 hop 的人，每个 `.md` 都会发布到 <https://reorx.github.io/hop/>；开发信息放本文件或 `kb/docs/`。改之前先读 `kb/docs/docs-site.md`：怎么写、预览、重拍截图、升级 Zensical、发布。

改了使用者能感知的行为或限制，在同一个提交里改对应的页面：

| 改了什么 | 同步哪里 |
|---|---|
| 机器的状态，登录失败的英文说明，启动设置，通知，记录的种类 | `make docs` 会说出缺哪一句、该写进哪一页 |
| `ssh hop` 的命令和输出 | `docs/reference/commands.md` 重新生成，见「约定」；用到它的页面里的输出 |
| 网页的样子和文案 | 引用了这些字的页面，`make docs-shots` 重拍截图 |
| `internal/install` | `docs/machines/on-the-machine.md` |
| 直连的检查和重连 | `docs/machines/direct.md`、`docs/machines/status.md` |
| ssh 配置的写法、`known-hosts` | `docs/login/setup.md`、`docs/quick-start.md` |
| 启动参数、数据目录、数据库格式、`deploy/` | `docs/deploy/` 里的 `install.md`、`backup.md`、`upgrade.md` |
| `--json` 和 webhook 的格式 | `docs/reference/json.md` |
| 谁能看到、能做什么，能防住什么 | `docs/people/access.md`、`docs/reference/security.md` |
| 主要功能和限制 | `README.md`，它只留概要，细节在文档站 |

改了页面里的命令，要在全新的虚拟机上照着执行一遍。

## 约束

- hop 不保存任何能登录机器的密码或私钥，会话内容对它必须始终是密文。
- 新的命令和页面默认只有管理员能用：`internal/cli/commands.go` 的命令表和 `internal/httpd` 的路由表、操作表里，标了 `member` 的成员才能用。要标，就先确认输出里没有他不能登录的机器和别人的名字。
- 谁能登录哪台机器只有一个定义：数据库的 `access` 视图。`internal/store` 在写入的同一个事务里确认操作的人是管理员。命令行和网页不自己判断。
- 仓库是公开的：<https://github.com/reorx/hop>。推送就会公开，收不回来，改了 `docs/` 的约半分钟后就上线，所以**每次推送前先得到用户同意**。
- 代码、测试数据、`kb/` 和提交信息里不写真实的服务器地址、域名、内部主机名和客户名。示例里的机器、分组、备注和人用中性的虚构名字，不取自真实的用途，优先沿用 `internal/demo/seed.go` 里的。部署配置和上线计划放在部署方自己的仓库。
- 拒绝 SSH 通道时附带的说明只能用 ASCII，OpenSSH 会把中文显示成乱码。
- 网页的内容安全策略禁止内联的样式和脚本，也不从别的网站加载任何东西。页面上会变的内容都要放在带 `data-part` 的块里，否则自动更新不到。

## 约定

- 行为测试先写，再实现。Go 版本由 mise 管理，命令前加 `mise exec --`。
- 给人看的中文：状态、时间、事件的写法在 `internal/text`，操作失败的说明在 `internal/ops/errors.go`，命令行和网页共用。改了 `ssh hop` 的输出，用 `mise exec -- go test ./internal/cli -update` 重新生成 golden 文件和 `docs/reference/commands.md`，再看差异。
- 临时产物放 `tmp/<日期>-<任务>/`，不进 git。
