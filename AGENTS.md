# hop

一个 Go 程序，让人用 `ssh 名字.hop` 登录分散在各处的服务器。连不进去的机器用系统自带的 `ssh -N -R` 拨入，人用系统自带的 `ssh` 经 `ProxyJump` 登录，hop 按名字把两边接起来。

现状：第 1 期开发中。接入、登录、管理、修复、卸载都能用；还缺 README、部署说明，和照着它从零部署一遍。进度看第 1 期 spec 的「实施步骤」。

## 常用命令

- `make test` — 全部静态检查和测试。只测一个包：`mise exec -- go test ./internal/store`
- `scripts/e2e-linux.sh [Lima 模板]` — 在一次性的 Linux 虚拟机里跑端到端测试，默认 `debian-12`，约半分钟
- `scripts/install-linux.sh [系统…]` — 在一次性虚拟机里测安装脚本，默认四个系统同时跑，约 17 分钟，只测 `debian-12` 约 6 分钟；改了 `internal/install/install.sh` 就要跑。加 `--slow` 测断网、重启、开机时没有网络
- `make build` — 编译本机用的 `dist/hop`
- `make -j2 dist` — 编译 Linux 用的 `dist/hop-linux-amd64`、`dist/hop-linux-arm64`，静态链接

## 先读

- `kb/plans/2026-12-22-hop/index.md` — 总 plan：概念、状态、安全承诺、分期、关键决策。做任何一期之前先读。
- `kb/plans/2026-12-22-hop/dial-in-cli.md` — 第 1 期的 spec。
- `kb/plans/2026-12-22-hop/poc/` — 验证程序和实测结果，只作参考。
- `kb/plans/2026-12-22-hop/mockups/console.html` — 第 2 期网页的可点击原型。

## 约束

- hop 不保存任何能登录机器的密码或私钥，会话内容对它必须始终是密文。
- 仓库以后可能公开：代码、测试数据、`kb/` 和提交信息里不写真实的服务器地址、域名、内部主机名和客户名。部署配置和上线计划放在部署方自己的仓库。
- 拒绝 SSH 通道时附带的说明只能用 ASCII，OpenSSH 会把中文显示成乱码。

## 约定

- 行为测试先写，再实现。Go 版本由 mise 管理，命令前加 `mise exec --`。
- 给人看的中文：状态、时间、事件的写法在 `internal/text`，操作失败的说明在 `internal/ops/errors.go`，命令行和网页共用。改了 `ssh hop` 的输出，用 `mise exec -- go test ./internal/cli -update` 重新生成 golden 文件，再看差异。
- 临时产物放 `tmp/<日期>-<任务>/`，不进 git。
