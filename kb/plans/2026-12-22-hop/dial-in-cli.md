---
created: 2026-12-22
tags:
  - hop
  - ssh
  - cli
  - enrollment
---

# 第 1 期：拨入与命令行

[总 plan](index.md) 的第 1 期，概念、状态和安全承诺都在那里。没有前置的期。

## PRD

### 背景

最急的是外面连不进去的机器：现在靠共用令牌的内网穿透，令牌一泄露就能被冒充。这一期先让这类机器安全地接入，用命令行管理。网页放到下一期。

### 目标

- 对方在机器上执行一条命令，我核对一次，之后用名字登录。
- 用 `ssh hop …` 完成查看、接入、吊销，不需要登录 hop 所在的服务器。

### 功能与交互

**第一次配置自己的电脑**

在 `~/.ssh/config` 里加一段，以后新增机器都不用再改：

```
Host hop
  HostName hop.example.com
  Port 17300
  IdentityFile ~/.ssh/id_ed25519
  IdentitiesOnly yes

Host *.hop
  ProxyJump hop
  User root
  UserKnownHostsFile ~/.ssh/known_hosts ~/.ssh/known_hosts.hop
```

`ssh hop known-hosts > ~/.ssh/known_hosts.hop` 取回所有机器在接入时登记的主机密钥，这样第一次登录也不会提示“无法确认主机真实性”。

**接入一台机器**

1. 我执行 `ssh hop invite vendor-b --until 2027-03-31`，得到一条命令：
   `curl -fsSL https://hop.example.com/install.sh | bash -s -- 7F3K-92QD`，并提示 24 小时内有效、只能用一次。
2. 对方在机器上用 root 执行。脚本先检查条件，缺什么就说清楚并退出，不留下任何改动；都满足才开始安装。
3. 机器上显示核对码，并提示：“把核对码发给给你命令的人。确认后会自动连上，不用再操作。”
4. 我执行 `ssh hop confirm vendor-b K7QF-2MXA-9DTE-T4VN`，核对码由 hop 比对，不分大小写，连字符可省略。对不上时拒绝，并提示不要放行。
5. 约 10 秒后机器自动连上，`ssh vendor-b.hop` 可以登录。

边界情况：

- 接入码过期、用过或写错：机器上提示“接入码无效、已过期或已用过，请向对方要一条新命令”，不改动机器。
- 登记成功但回应丢失：在同一台机器上重跑同一条命令，得到同样的结果，不算第二次使用。
- 机器还没用过接入命令时，再次 `invite` 同一个名字会换一个新的接入码，旧的作废。
- 不是要接入的那台：`ssh hop refuse vendor-b`，这把密钥作废。
- 机器禁止 root 登录：`invite` 时加 `--user ubuntu`，公钥装给该用户，`ls` 和 `show` 会显示要用哪个用户登录。

**日常查看**

`ssh hop ls`（直接执行 `ssh hop` 也是同样的输出，末尾附命令说明）：

```
名字       状态             时间                登录中  到期
vendor-a   可以登录         今天 07:13 起       1       2027-03-31
vendor-b   等你确认         今天 14:51 登记     -       2027-01-31
ctrl-0     登录服务没响应   今天 12:30 起       0       -
ctrl-1     离线             昨天 13:41 起       -       -
```

没有机器时，提示怎么接入第一台。已吊销的默认不列，加 `--all` 才显示。

**登录不上时**

ssh 会显示 hop 给出的原因，这几句是英文，因为 ssh 会把中文显示成乱码：

- `vendor-a is offline since 2026-12-21 22:10`
- `vendor-a is connected but its sshd is not responding`
- `vendor-x is not a known machine`
- `vendor-b is waiting for confirmation`

**全部命令**

| 命令 | 作用 |
|---|---|
| `ls [--all]` | 列出机器 |
| `show 名字` | 一台机器的详情：状态、系统、来源地址、谁在登录、最近的记录 |
| `invite 名字 [--group 组] [--until 日期] [--user 用户] [--note 备注]` | 生成接入命令 |
| `confirm 名字 核对码` | 核对后放行 |
| `refuse 名字` | 拒绝等待确认的机器 |
| `set 名字 [--group 组] [--until 日期或 never] [--note 备注]` | 修改 |
| `kick 名字` | 断开正在进行的登录，机器保持连接 |
| `revoke 名字` | 吊销 |
| `check 名字` | 立刻检查一次登录服务 |
| `log [名字] [--since 7d]` | 接入、上下线、登录、吊销等记录 |
| `known-hosts` | 输出所有机器的主机密钥 |
| `person ls`、`person add 名字`、`person rm 名字` | 管理人。`add` 从标准输入读公钥：`ssh hop person add alice < alice.pub`；名字已存在就加一把公钥 |
| `keys` | 输出所有人的公钥，用来补装到已接入的机器上 |
| `help`、`version` | |

- 查询类命令（`ls`、`show`、`log`、`person ls`）都支持 `--json`。
- `--note` 要放在最后，后面的内容全部算备注。
- 不能移除自己，也就不会把最后一个人移除。
- 到期日当天 24:00 吊销，按服务器的时区。

**机器上的脚本**

同一个地址，三种用法：带接入码是接入；不带参数是修复（重写系统服务、补回公钥、重启）；`--check` 是只读体检，依次检查出网、到 hop 的连接、系统服务、sshd、公钥，并给出结论；`--uninstall` 卸载，只删除本脚本装的东西。可以重复执行，内容没有变化就不重启。

### 不做的事

- 网页、直连、按分组授权、通知推送。这一期登记的人都能登录和管理所有机器，所以只加完全信任的人。
- 只开放机器的登录端口。要访问机器上的其他端口，用 `ssh -L`。
- 修改名字。要改名就吊销后重新接入。
- 密码登录。

### 验收标准

1. 按上面的五步，能接入一台 Linux 机器并登录；scp、rsync、`ssh -L` 正常。
2. 接入码过期、重复使用、写错都被拒，机器上没有留下改动。
3. 核对码不对时不放行；没确认的机器拨不进来。
4. 机器的密钥不能执行 hop 命令、不能访问别的机器、不能登录成人。
5. 吊销和到期都会在 1 秒内断开机器和正在进行的登录，之后拒绝这把密钥，其他机器不受影响。移除一个人同理。
6. 机器断网 5 分钟后恢复、重启、开机时没有网络，都能自己重新连上。
7. 停掉机器的 sshd，`check` 立刻显示“登录服务没响应”；不手动检查时最多 10 分钟显示。
8. 重启 hop 后机器自动连回，记录里没有一直“在线”的假数据。
9. `--uninstall` 之后，机器上没有残留的服务、用户、文件和本脚本加的公钥。
10. 100 台机器同时在线，hop 的内存在 100 MB 以内。

## Tech Design

### 方案

连接和身份的做法见总 plan。这一期自己的决策：

| 决策 | 理由 | 否决的备选 |
|---|---|---|
| 接入登记走同一个 SSH 端口，用户名 `enroll` | SSH 握手本身就证明了对方持有这把私钥，机器也已固定 hop 的主机密钥；不用再设计一套 HTTP 接口 | HTTP 登记接口 |
| 安装脚本由 hop 通过 HTTP 提供，每次按当前配置生成 | 地址、主机密钥和脚本永远一致，不会忘了重新上传 | 上传到对象存储 |
| 新连接到来时先探测旧连接，旧的 5 秒没回应就替换 | 断网恢复快；同一把密钥两处使用能被发现 | 等旧连接超时 |
| 带接入码就生成新密钥，登记成功后才替换旧的 | 吊销过的密钥永久作废，规则简单；登记失败不影响原有连接 | 复用旧密钥 |
| 检查 sshd 时握手到拿到主机密钥为止 | 不需要登录凭据，能顺便比对主机密钥 | 只看端口通不通 |

### 数据变动

数据目录（默认 `/var/lib/hop`，权限 0700）：`hop.db`、`host_ed25519`、`host_ed25519.pub`，文件权限 0600。时间存 RFC3339 的 UTC 文本。

- **`machines`**：`id`、`name`、`group_name`、`note`、`status`（`invited` / `pending` / `active` / `revoked`）、`login_user`、`invite_hash`、`invite_expires_at`、`public_key`、`fingerprint`、`host_keys`（多行）、`hostname`、`os`、`arch`、`enrolled_ip`、`expires_at`、`created_at`、`enrolled_at`、`confirmed_at`、`revoked_at`、`revoke_reason`（`manual` / `refused` / `expired`）
  - `name` 在未吊销的行里唯一；`fingerprint` 在全表唯一，吊销后也不能再用。
  - 接入码只存 SHA-256，用过之后保留，用来识别同一把密钥的重试。
- **`people`**：`id`、`name`、`created_at`、`removed_at`
- **`person_keys`**：`id`、`person_id`、`public_key`、`fingerprint`（唯一）、`comment`、`created_at`、`last_used_at`
- **`presence`**：`id`、`machine_id`、`online_at`、`offline_at`、`remote_ip`、`reason`（`closed` / `timeout` / `replaced` / `revoked` / `server_stop`）
- **`sessions`**：`id`、`person_id`、`machine_id`、`started_at`、`ended_at`、`bytes_up`、`bytes_down`、`reason`
- **`events`**：`id`、`at`、`kind`、`person_id`、`machine_id`、`detail`（JSON）
- **`meta`**：`key`、`value`。`last_alive` 每 30 秒更新一次，启动时用它给上次没写完的 `presence`、`sessions` 补上结束时间。

`presence`、`sessions`、`events` 保留一年，每天清理一次。没通过认证的连接只进日志，不进 `events`，避免被扫描刷满。

配置用命令行参数，每个都有对应的 `HOP_*` 环境变量，命令行优先：

| 参数 | 默认 | 说明 |
|---|---|---|
| `--data-dir` | `/var/lib/hop` | |
| `--listen` | `:17300` | SSH 端口 |
| `--addr` | 必填 | 机器和人用来连接的地址，如 `hop.example.com:17300` |
| `--http` | `127.0.0.1:7300` | HTTP，放在反向代理后面 |
| `--public-url` | 必填 | 安装脚本的外部地址，如 `https://hop.example.com` |

### 接口变动

**SSH**

| 用户名 | 认证 | 允许做的 |
|---|---|---|
| `machine` | 状态为 `active`、没到期的机器公钥 | 只接受 `tcpip-forward`，端口必须是 22；拒绝它打开任何通道 |
| `enroll` | 任意公钥 | 只接受一次 `exec`，命令是接入码 |
| 其他 | 没被移除的人的公钥 | `direct-tcpip`（目标端口 22）和 `session` |

`enroll` 的输入是标准输入里的若干行 `键 值`，最多 16 KB：`hostname`、`os`、`arch`、`host-key`（可多行）。输出同样格式：`name`、`user`、`check`（核对码）、`key`（要装的登录公钥，可多行）。退出码 3 表示接入码无效。

**`ssh hop` 的退出码**：0 成功，1 操作失败，2 用法错误。`--json` 出错时在标准输出给 `{"error":{"code":"…","message":"…"}}`。

**JSON**（时间都是 RFC3339，没有值的字段省略）：

```go
type Machine struct {
	Name      string     `json:"name"`
	Status    string     `json:"status"` // invited pending connecting online unresponsive offline revoked
	Since     time.Time  `json:"since"`
	Group     string     `json:"group,omitempty"`
	Note      string     `json:"note,omitempty"`
	Mode      string     `json:"mode"` // dial
	User      string     `json:"user"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	SSHD      *SSHD      `json:"sshd,omitempty"`
	Sessions  []Session  `json:"sessions"`
	System    *System    `json:"system,omitempty"` // hostname os arch ip
}
type SSHD struct {
	OK        bool      `json:"ok"`
	HostKeyOK bool      `json:"host_key_ok"`
	CheckedAt time.Time `json:"checked_at"`
}
type Session struct {
	Person    string    `json:"person"`
	StartedAt time.Time `json:"started_at"`
}
```

`connecting` 是刚连上、第一次检查还没完成的几秒，文本里显示“刚连上，正在检查”。

**服务器上的命令**：`hop init`（生成主机密钥和数据库，已存在就报错）、`hop serve`、`hop person add 名字 --key-file 文件`（加第一个人用）、`hop backup 目录`（数据库用 `VACUUM INTO`，连同主机密钥）、`hop version`。

**HTTP**：`GET /install.sh`；`GET /healthz` 返回版本，数据库不可用时 503。

**hub 对连接的抽象**，第 3 期的直连会再实现一种：

```go
type Link interface {
	Ping(ctx context.Context) error
	Open(ctx context.Context, origin string) (io.ReadWriteCloser, error)
	RemoteIP() string
	Close() error
}
```

### 风险与待定

- **旧系统的根证书**：老发行版可能不信任 HTTPS 证书，`curl` 会失败。验收时在目标机器上先试一次 `curl -I`。不行就把脚本用别的方式传过去执行，不要教人加 `-k`。
- **SELinux**：systemd 启动的 `ssh` 能不能读 `/etc/hop` 下的密钥，没有验证。`--check` 要能指出是被 SELinux 拦的。
- **经 hop 登录后重跑脚本**：会重启自己正在用的连接。内容有变化时用 `systemd-run` 延迟 2 秒重启，没有变化就不重启。
- **机器同时装着别的穿透工具**：它的卸载脚本可能删掉相同的公钥。登记时把公钥也存到 `/etc/hop/login_keys`，不带参数重跑就能补回。

> 以上是用户确认过的决定，实现时要偏离先问用户；用户不在场就选最保守的做法继续，交付时第一条汇报。以下是实现细节，可以按实际调整，改的地方写一句原因。

### 现状

没有正式代码。[poc/main.go](poc/main.go) 里 `attach`、`open`、`patch`、`check` 对应下面 hub 和 sshd 的核心部分。SQLite 的打开方式和迁移照 `~/Code/hookploy/internal/store/store.go`（单连接、WAL、`migrations` 数组），命令行参数加环境变量的写法照 `~/Code/tinyhost/cmd/tinyhost-server/flags.go`。

### 逻辑变动

**`names`**：`ParseHost` 去掉 `.hop` 后缀并转小写；`CheckCode` 取公钥 SHA-256 的前 80 位，用不含易混字符的 32 字符表编码；接入码 8 个随机字符，用同一个字符表。

**`hub`**
- `Attach`：旧连接 5 秒内有回应就拒绝新的，记 `key_reused` 事件；没回应就关掉旧的再登记。登记前在锁内重新确认机器仍是 `active`，防止认证之后、登记之前刚好被吊销。
- 每 15 秒探测一次，15 秒没回应就断开，即最多 30 秒判定离线。人的连接同样处理。
- `Open`：给人和机器接线，双向复制，处理半关闭，统计字节数，登记到 `sessions`。
- `DropMachine`、`DropSessions`、`DropPerson`：先改数据库再断开，顺序不能反。

**`sshd`**
- 认证结果放进 `Permissions.Extensions`，后面只从那里取身份。`PublicKeyCallback` 被调用不代表对方持有这把密钥，回调里不能有副作用；`last_used_at` 在握手完成后更新。
- `MaxAuthTries` 设 10。握手限时 20 秒；未认证的连接总数上限 100，单个 IP 上限 10；`enroll` 单个 IP 每分钟 10 次。
- 转发 `forwarded-tcpip` 时，监听地址要原样用机器发来的字符串，否则客户端会拒绝。
- `session`：接受 `pty-req`，有终端时换行用 `\r\n`；`env` 忽略；`shell` 等同于 `ls` 加帮助。
- 拒绝通道的说明只用 ASCII，有测试保证。

**`ops`**：接入、确认、拒绝、吊销、到期、改属性、管理人，每个操作都写 `events`。到期每分钟检查一次，走吊销的同一条路径。

**检查 sshd**：连上 2 秒后、之后每 10 分钟、以及 `check` 时执行。用登记过的密钥类型去协商，比对主机密钥；不一致时记事件，`ls` 标出“主机密钥和接入时不同”，不阻止登录，由人的 ssh 自己拒绝。

**`install.sh`**
- 前置检查：root、systemd、`curl`、`ssh`、`ssh-keygen`、本机 sshd 端口有监听且允许公钥登录、能连上 `--addr`。任何一项不过就退出，此前不写任何文件。
- 文件：`/etc/hop/`（`id_ed25519`、`known_hosts`、`login_keys`）、系统用户 `hop`、`/etc/systemd/system/hop-dial.service`。hop 服务端自己的服务叫 `hop.service`，两者不重名。
- 系统服务执行的命令，参数和端到端测试共用一个模板：
  ```
  ssh -N -T -F /dev/null -i /etc/hop/id_ed25519 -p PORT
      -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes
      -o UserKnownHostsFile=/etc/hop/known_hosts -o GlobalKnownHostsFile=/dev/null
      -o ExitOnForwardFailure=yes -o ConnectTimeout=15
      -o ServerAliveInterval=15 -o ServerAliveCountMax=3
      -R 22:127.0.0.1:SSHD_PORT machine@HOST
  ```
  `Restart=always`、`RestartSec=10`、`StartLimitIntervalSec=0`。
- 登录公钥追加到登录用户的 `authorized_keys`，行尾注释写 `hop:人名`；已有相同公钥就跳过，卸载时只删带这个注释的行。有 SELinux 时执行 `restorecon`。

**`hop serve` 退出**：收到 SIGTERM 后写好 `presence` 和 `sessions` 的结束时间再关连接。

### 实施步骤

- [ ] 骨架：`go.mod`（`github.com/reorx/hop`）、`mise.toml`（Go 1.27.3）、`Makefile`、版本号注入
- [ ] `names` 和命令行拆分，带属性测试
- [ ] `store`：表结构、迁移、权限、启动时补结束时间
- [ ] `hub`：用内存里的假连接加 `synctest` 测替换、超时、断开、吊销竞争
- [ ] `sshd` 和端到端测试框架：用真实 ssh 登录、scp、rsync、`-L`，以及越权的各种拒绝
- [ ] `ops` 和 `cli`：全部命令，文本和 JSON 输出
- [ ] 接入：`enroll`、`install.sh`、`httpd`
- [ ] 检查 sshd、到期、清理、`backup`
- [ ] 在一台 Linux 机器上跑端到端测试和安装脚本的完整流程
- [ ] 写 `README.md`、`AGENTS.md`、`kb/docs/` 里的部署说明和 `deploy/hop.service.example`
- [ ] 在部署方的环境上线并完成验收（部署方自己的上线 plan）

### 测试与验证

| 验收标准 | 怎么测 |
|---|---|
| 1、3、4、5 | 端到端测试，覆盖 `poc/test.sh` 和 `poc/test2.sh` 的全部有效用例，另加：到期、移除人、确认码错误、认证后登记前被吊销 |
| 2 | 端到端测 hop 一侧；脚本一侧在 Linux 上执行前后各列一次文件、用户、服务，比对一致 |
| 6 | 端到端用暂停进程模拟断网；在 Linux 实机上用防火墙规则断网 5 分钟、重启、关网卡后开机各做一次 |
| 7 | 端到端停掉测试用的 sshd，执行 `check`；10 分钟的周期用假时间测 |
| 8 | 端到端强制结束 hop 再启动，检查 `presence` |
| 9 | Linux 实机，装完卸载后比对 |
| 10 | Linux 上用 `poc/load.go` 的做法模拟 100 台，记录内存 |

- `--json` 输出用 golden 文件固定。
- `install.sh` 过 `shellcheck`，并测试渲染时对 shell 特殊字符的转义。
- 端到端测试在 macOS 和 Linux 都要能跑，只使用自己的 ssh 配置（`-F`），不读写 `~/.ssh`。给 Linux 用 `go test -c` 交叉编译后传过去执行。
