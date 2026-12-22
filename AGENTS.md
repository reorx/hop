# hop

一个 Go 程序，让人用 `ssh 名字.hop` 登录分散在各处的服务器。连不进去的机器用系统自带的 `ssh -N -R` 拨入，人用系统自带的 `ssh` 经 `ProxyJump` 登录，hop 按名字把两边接起来。

现状：第 1 期开发中。已有名字规则（`internal/names`）、数据库（`internal/store`）和 `hop init`、`hop backup`、`hop version`；`internal/hub`、`internal/ops`、`internal/cli` 只有类型和空实现，还不能接入或登录机器。进度看第 1 期 spec 的「实施步骤」。

## 常用命令

- `make test` — 全部静态检查和测试。只测一个包：`mise exec -- go test ./internal/store`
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
- 临时产物放 `tmp/<日期>-<任务>/`，不进 git。
