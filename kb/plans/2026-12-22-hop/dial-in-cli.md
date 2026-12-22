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
- `vendor-a's sshd refused the connection: Not allowed at this time`：短时间内多次登录失败后，新版 sshd 会暂时拒绝所有经 hop 的登录，最长 10 分钟后自动恢复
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

同一个地址，三种用法：带接入码是接入；不带参数是修复（重写系统服务、让登录公钥和 hop 现在的名单一致、重启）；`--check` 是只读体检，依次检查出网、到 hop 的连接、系统服务、sshd、公钥，并给出结论；`--uninstall` 卸载，只删除本脚本装的东西。可以重复执行，内容没有变化就不重启。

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
  - 移除一个人时保留 `people` 里的行（记录要引用），删掉他的公钥，以后能重新加回来。
  - 同一把公钥不能既是机器的又是人的，登记机器和加人时都要查另一边。否则机器的密钥就能以人的身份操作 hop。
- **`presence`**：`id`、`machine_id`、`online_at`、`offline_at`、`remote_ip`、`reason`（`closed` / `timeout` / `replaced` / `revoked` / `server_stop`）
- **`sessions`**：`id`、`person_id`、`machine_id`、`started_at`、`ended_at`、`bytes_up`、`bytes_down`、`reason`（`closed` / `kicked` / `revoked` / `person_removed` / `machine_offline` / `server_stop`）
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
| `enroll` | 任意公钥 | 只接受一次 `exec`，命令是接入码或 `keys` |
| 其他 | 没被移除的人的公钥 | `direct-tcpip`（目标端口 22）和 `session` |

`enroll` 的输入是标准输入里的若干行 `键 值`，最多 16 KB：`hostname`、`os`、`arch`、`host-key`（可多行）。输出同样格式：`name`、`user`、`check`（核对码）、`key`（要装的登录公钥，可多行）。退出码 3 表示接入码无效。

`keys` 给修复用，没有输入，输出 `name`、`user`、`key`：现在该装在这台机器上的登录公钥。只回答等待确认和已放行的机器，凭它自己的密钥认出是哪一台；其他密钥得到退出码 3。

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

	InviteExpiresAt *time.Time `json:"invite_expires_at,omitempty"` // 只有 invited 时有
}
type SSHD struct {
	OK        bool      `json:"ok"`
	HostKeyOK bool      `json:"host_key_ok"`
	Refused   string    `json:"refused,omitempty"` // sshd 在，但拒绝了检查：它给的原因
	CheckedAt time.Time `json:"checked_at"`
}
type Session struct {
	Person    string    `json:"person"`
	StartedAt time.Time `json:"started_at"`
}
```

`connecting` 是刚连上、第一次检查还没完成的几秒，文本里显示“刚连上，正在检查”。

查询命令的最外层都是对象，以后加字段不影响已有用法：`ls` 是 `{"machines":[…]}`，`show` 是 `{"machine":{…},"events":[…]}`，`log` 是 `{"events":[…]}`，`person ls` 是 `{"people":[…]}`。错误的 `code` 有 `usage`、`not_found`、`internal`。

```go
type Event struct {
	At      time.Time      `json:"at"`
	Kind    string         `json:"kind"`
	Machine string         `json:"machine,omitempty"`
	Person  string         `json:"person,omitempty"` // 谁做的，或谁在登录；自动发生的没有
	Detail  map[string]any `json:"detail,omitempty"`
}
type Person struct {
	Name      string      `json:"name"`
	CreatedAt time.Time   `json:"created_at"`
	Keys      []PersonKey `json:"keys"`
}
type PersonKey struct {
	Fingerprint string     `json:"fingerprint"`
	Type        string     `json:"type"`
	Comment     string     `json:"comment,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
}
```

| 类别 | `kind` |
|---|---|
| 接入和修改 | `invited` `enrolled` `code_mismatch` `confirmed` `refused` `updated` `revoked` `expired` |
| 连接 | `online` `offline` `sshd_down` `sshd_up` `host_key_changed` `key_reused` |
| 登录 | `login` `logout` `kicked` |
| 人 | `person_added` `person_key_added` `person_removed`，被操作的人名在 `detail.name` |
| hop | `started` `stopped` |

`sshd_down` 和 `sshd_up` 要带准确时间：第 2 期的 7 天在线条靠它们画出“登录服务没响应”的时段。机器每次重新连上后，第一次检查没响应就记一条 `sshd_down`，不管断开前是什么状态；第一次就正常则不记。之后只在变化时记。机器断开就算这一段结束，不补 `sshd_up`。`host_key_changed` 同理：每次重新连上后记一次，之后换成另一把才再记。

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
- **SELinux**：在 AlmaLinux 9 上实测，systemd 直接执行 `/usr/bin/ssh` 会被拦（`203/EXEC`），经 `/usr/bin/env ssh` 启动就正常，读 `/etc/hop` 下的密钥、连非标准端口都没问题（[vm-variants.out](poc/vm-variants.out)）。更老的版本没有验证，`--check` 仍要能指出是被 SELinux 拦的。
- **移除的人仍可能直接登录机器**：`person rm` 只管 hop 这一侧，他的公钥还留在机器的 `authorized_keys` 里，在能直接访问机器的网络里仍能登录。按安全承诺，hop 不能改机器上的文件，所以 `person rm` 的输出给出一条命令，由管理员在自己的电脑上执行，删掉各台机器上注释为 `hop:人名` 的行。
- **新加的人登录不了已接入的机器**：同样因为 hop 不能改机器上的文件，在他之前接入的机器上没有他的公钥。`person add` 的输出给出一条补装命令，可以重复执行。
- **一个人登录失败会连累所有人**：OpenSSH 9.8 起默认按来源地址处罚失败的登录，经 hop 的登录在机器看来都来自 127.0.0.1。[实测](poc/penalties.out)（10.3 默认设置）连续失败 4 次，所有人在约 20 秒内都登录不了，继续失败最长 10 分钟。hop 要认出这种情况，不能报成“没响应”。多人使用的机器可以在 sshd 配置里加 `PerSourcePenaltyExemptList 127.0.0.1`，前提是没有别的工具把登录端口暴露到外面；hop 不替人改 sshd 配置，`--check` 会提示。
- **经 hop 登录后重跑脚本**：会重启自己正在用的连接。内容有变化时用 `systemd-run` 延迟 2 秒重启，没有变化就不重启。
- **机器同时装着别的穿透工具**：它的卸载脚本可能删掉相同的公钥。不带参数重跑就能补回：脚本用机器自己的密钥向 hop 取现在的名单。机器上不另存一份名单，否则已经移除的人会被装回去。

> 以上是用户确认过的决定，实现时要偏离先问用户；用户不在场就选最保守的做法继续，交付时第一条汇报。以下是实现细节，可以按实际调整，改的地方写一句原因。

### 现状

没有正式代码。[poc/main.go](poc/main.go) 里 `attach`、`open`、`patch`、`check` 对应下面 hub 和 sshd 的核心部分，换成 `x/crypto` v0.62.0 后重跑 `poc/test2.sh`，结果不变。SQLite 的打开方式和迁移照 `~/Code/hookploy/internal/store/store.go`（单连接、WAL、`migrations` 数组），命令行参数加环境变量的写法照 `~/Code/tinyhost/cmd/tinyhost-server/flags.go`。

### 逻辑变动

**版本**：Go 1.27.5（1.27.4 和 1.27.5 都修了 `net/http` 的安全问题）；`golang.org/x/crypto` v0.62.0（v0.59 之前，在连接刚断开时打开通道可能一直等不到结果，接线正好会碰到）；`modernc.org/sqlite` v1.64.0。

**`names`**
- `ParseHost` 去掉 `.hop` 后缀并转小写。`CheckCode` 取公钥 SHA-256 的前 80 位，用 32 字符表 `ABCDEFGHJKLMNPQRSTUVWXYZ23456789`（没有 I、O、0、1）编码；接入码 8 个随机字符，用同一个字符表。比对前都去掉空白和各种连字符（聊天软件会把 `-` 换成长横线）、转成大写。大小写只转 ASCII 字母，否则 `K`（开尔文符号）这类字符会变成合法的 `k`。
- 人名可以用各国文字的字母、数字和 `-_.`，以字母或数字开头（`-x` 会被当成选项），最长 31 个字符。空白和控制字符一律不收：人名会写进机器的 `authorized_keys`，混进换行就等于能加任意公钥。

**`store`**
- 每个迁移和它的 `user_version` 在同一个事务里提交。参考实现是分开写的，中途断电会把迁移重复执行一遍。
- `hop.db` 先以 0600 建好再打开，SQLite 的 `-wal`、`-shm` 会沿用它的权限。
- 改动机器、人、`presence`、`sessions` 的方法，在同一个事务里写好对应的 `events`，调用方不用再写。只有 `code_mismatch`、`kicked`、`sshd_down`、`sshd_up`、`host_key_changed`、`key_reused`、`started`、`stopped` 由调用方用 `AddEvent` 写。每种事件的 `detail` 有哪些字段，列在 `internal/store/events.go`。
- 不收 SSH 证书。证书的指纹和里面的公钥不同，收了的话，吊销过的密钥换张证书就能再登记。
- `Backup` 不做迁移。升级前的备份可能是用新程序做的，迁移过就退不回去了。
- `hop serve` 占住 SSH 端口之后、接受连接之前调用一次 `Recover`（补结束时间），之后每 30 秒调用 `MarkAlive`。先占端口，是防止误开第二个 `serve` 时把正在运行的那个的记录都结束掉。

**`hub`**
- `Attach`：旧连接 5 秒内有回应就拒绝新的，记 `key_reused` 事件；没回应就关掉旧的再登记。登记前在锁内重新确认机器仍是 `active`，防止认证之后、登记之前刚好被吊销。同一台机器的多个新连接排队处理。被拒的一方每 10 秒重试一次，所以 `key_reused` 每台机器每小时最多记一条。
- 人的连接也登记在这里，登记时同样在锁内重新确认这个人和这把公钥还在，`DropPerson` 靠它断开。
- 每 15 秒探测一次，15 秒没回应就断开，即最多 30 秒判定离线。人的连接同样处理。
- `Open`：给人和机器接线，双向复制，处理半关闭，统计字节数，登记到 `sessions`。先打开机器一侧，读到它的 sshd 发来 `SSH-` 开头的一行，才接受人的通道，并把读过的原样转给人；这样失败原因能随拒绝一起显示。断开前没有读到这一行、读了 4 KB 还没有、或者超时，都是拒绝，说明里带上 sshd 给的那行字（只留可打印 ASCII，最长 100 字符）。限时 10 秒：机器刚断网时，要过最多 30 秒才会判定离线。通道没打开就超时的，说 `did not answer in time`；打开了却什么都没收到的，说 `its sshd is not responding`。
- `Open` 因为机器那边连不上 sshd 而失败时，顺便触发一次检查，`ls` 马上就准。
- `DropMachine`、`DropSessions`、`DropPerson`：先改数据库再断开，顺序不能反。不在数据库事务里调用 hub，数据库只有一个连接，会互相等死。

**`sshd`**
- 认证结果放进 `Permissions.Extensions`，后面只从那里取身份。`PublicKeyCallback` 被调用不代表对方持有这把密钥，回调里不能有副作用；`last_used_at` 在握手完成后更新。
- `MaxAuthTries` 设 10。握手限时 20 秒；未认证的连接总数上限 100，单个 IP 上限 10；`enroll` 单个 IP 每分钟 10 次。总数满了就关掉最早的那条，不拒绝新来的，否则 10 个地址各占 10 条就能让所有机器连不回来。
- 转发 `forwarded-tcpip` 时，监听地址要原样用机器发来的字符串，否则客户端会拒绝。
- `session`：接受 `pty-req`，有终端时换行用 `\r\n`；`env` 忽略；`shell` 等同于 `ls` 加帮助。
- 拒绝通道的说明只用 ASCII，有测试保证。PRD 里没列的几种：`vendor-b has not been enrolled yet`、`vendor-a has been revoked`、`vendor-a did not answer in time`、`only port 22 is available, use ssh -L for other ports`。

**`ops`**
- 接入、确认、拒绝、吊销、到期、改属性、管理人，每个操作都写 `events`。`revoke` 对还没用掉接入命令、等待确认的机器同样有效。
- 失败都是 `errors.go` 里能用 `errors.Is`、`errors.As` 区分的错误：`InputError`（带是哪一项填错了）、`NotFoundError`、`StatusError`、`KeyInUseError` 等，`Error()` 就是给人看的中文。下一步该执行什么由 `cli` 或网页各自补上。
- 到期走吊销的同一条路径。定时到最近的一个到期时间，最长等 1 分钟（防止系统时间被调过）；改了到期日会立刻重新定时。只按固定间隔每分钟查一次，满足不了验收标准 5 的 1 秒。
- 到期日当天 24:00 不总是次日 0 点：有的时区在 0 点调整夏令时，0 点不存在或出现两次，取次日的第一个时刻。
- 机器的 `status` 和 `since` 按这个顺序判断：

  | 条件 | `status` | `since` |
  |---|---|---|
  | 已吊销 | `revoked` | `revoked_at` |
  | 接入命令没用过 | `invited` | `created_at`，重新生成接入命令时更新 |
  | 等待确认 | `pending` | `enrolled_at` |
  | 已放行，hub 里没有连接 | `offline` | 上次断开的时间；从没连上过就用 `confirmed_at`，并标记 `NeverConnected`，文字写“已放行，等它连上来” |
  | 已放行，hub 里有连接 | hub 给的状态 | hub 给的时间 |

  `NeverConnected` 靠 `presence` 判断，所以每天的清理保留每台机器最近的一条，不管多久以前。
- 对还没执行接入命令的机器再次 `invite`，没写的选项沿用上次的。否则漏写 `--until` 会悄悄去掉到期日。
- 机器上报的主机名、系统、架构和公钥的注释，去掉控制字符、最长 100 个字符再保存。旧系统的 DSA 主机密钥跳过，不算登记失败：`x/crypto` 已经不支持。
- 人的公钥不收 DSA、2048 位以下的 RSA、带限制条件的（`command="…"` 之类，hop 不会执行这些限制）。`--user` 只收 `[A-Za-z_][A-Za-z0-9_.-]*`，因为它会传给以 root 执行的脚本。
- 补装和删除公钥的两条命令由 `commands.go` 生成，网页也用它。补装和 `install.sh` 一样，按公钥本身比对：行首加了限制的、注释不同的，都算已经有了。不能比整行，否则会在管理员限制过的公钥（如 `from=`）后面再加一行没有限制的，限制就失效了。写法见 [key-commands.sh](poc/key-commands.sh)。

**`text`**：状态、时间、事件的中文写法和表格对齐，命令行和网页共用，两边说法一致。

**`cli`**
- 核对码对不上时只说对不上，`show` 和 `--json` 也不给出 hop 算的核对码。看得到就会有人直接抄过来，等于没核对。位数不对时说位数不对，不记 `code_mismatch`。
- `person add` 收到私钥时拒绝，内容不保存也不写日志，并提示要用 `.pub` 文件。私钥写在命令行里也一样。2 秒没有收到内容就提示用法，满 1 分钟以退出码 2 结束。
- 表格按显示宽度对齐，中文算两格。`ls` 按名字排序；有机器的登录用户不是 root 时，多一列“登录用户”。
- 所有选项在各个命令里意思相同，拆分命令行时不用先知道是哪个命令，所以选项可以写在任何位置。`--group -` 是去掉分组，因为 ssh 会丢掉空的参数。
- `log` 默认最近 7 天，和 `show` 的记录一样按时间顺序，最新的在最后。
- `--json` 出错时，标准错误照样写给人看的说明：标准输出常常直接交给了 `jq`。时间是 UTC、精确到秒，`jq` 的 `fromdate` 只认这种。
- 输出里来自用户和机器的文字都去掉控制字符，否则能篡改终端显示。`--json` 里的备注保持原样，由 JSON 转义。
- 命令的输出都有 golden 文件，在 `internal/cli/testdata/`。改了文案，用 `go test ./internal/cli -update` 重新生成，再看差异。

**检查 sshd**：连上 2 秒后、之后每 10 分钟、以及 `check` 时执行；没响应期间改为每 1 分钟，恢复后能很快显示出来。sshd 没发版本号、只回一行字就断开时，是它在但暂时拒绝连接：算没响应，原因放进 `Refused`。用登记过的密钥类型去协商，比对主机密钥；不一致时记事件，`ls` 标出“主机密钥和接入时不同”，不阻止登录，由人的 ssh 自己拒绝。检查时接受旧算法，否则老系统会被误报成没响应；这一步不传任何机密。

**`enroll`**
- 任何人都能以 `enroll` 登录，所以这种连接一直算在“未认证的连接”名额里，握手后最多 20 秒，不管有没有答复都断开。
- 退出码除了 3，还有：1 是 hop 内部出错，2 是上报的内容不对，4 是这把密钥已经属于某个人或别的机器，5 是一分钟内超过 10 次。只有 1 和没收到答复时，机器不知道自己登记了没有。
- 上报的内容缺字段、有重复或不认识的字段，都不登记，接入码仍然可用。日志不记接入码。

**`httpd`**：`/install.sh` 用 `text/plain`，方便先在浏览器里看一遍再执行；不许缓存，因为内容跟着 hop 的地址和主机密钥变。`--addr` 的主机只收普通域名和 IP，它会写进 shell、systemd 服务文件和 `known_hosts`。

**`install.sh`**
- 整个脚本包在一对花括号里，bash 读完整个才开始执行，下载到一半断掉就什么都不执行。不用“包在函数里、最后一行调用”的写法，因为正好断在 `main` 之后时，会变成不带参数的修复。脚本是从标准输入读进来的，一开始就把标准输入换成 `/dev/null`，免得里面的命令去读它。
- 前置检查：root、systemd、`ssh`、`ssh-keygen`、本机 sshd 有响应且允许公钥登录、能连上 `--addr`。任何一项不过就退出，此前不写任何文件；缺几项一次全说出来。不检查 `curl`，脚本自己不需要它，根证书太旧时脚本就是用别的方式传过去的。
- 新密钥先放在 `/etc/hop/` 里按接入码区分的临时位置，登记成功才换成正式的。hop 明确答复接入码无效就删掉，恢复成没动过的样子；连不上或没收到答复就留着，重跑同一条命令时用的还是这把，这样“登记成功但回应丢失”才能得到同样的结果。接入成功后再跑同一条命令，也用现在这把，核对码不变，服务不重启。
- 登录用户要等登记后才知道。它不存在或者不能用公钥登录时，机器上不留改动，并给出对方该执行的 `refuse` 和 `invite --user` 两条命令。能不能登录看的是 `sshd -T` 的结果（`PermitRootLogin`、`AllowUsers` 等）、登录 shell、家目录和 `authorized_keys` 的权限。
- 文件：`/etc/hop/`（`id_ed25519`、`known_hosts`、`state`）、系统用户 `hop-dial`、`/etc/systemd/system/hop-dial.service`。`state` 记着机器名、登录用户、接入码的摘要，和脚本自己建的目录、文件，卸载时靠它恢复原样；不记公钥名单。私钥属于 root，`hop-dial` 只能读。hop 服务端自己的账号叫 `hop`、服务叫 `hop.service`，都不重名：hop 所在的服务器也可能被接入，重名的话 `--uninstall` 会删掉服务端的账号。
- 脚本自己连 hop 时，把密钥复制到 `/run`（内存里）再用，用完就删。`ssh` 不肯用 root 所有、别的组可读的私钥。
- 系统服务执行的命令，参数和端到端测试共用一个模板。`ssh` 要经 `/usr/bin/env` 启动，原因见「风险与待定」的 SELinux；以后给服务加 `NoNewPrivileges` 之类的限制，也要在开着 SELinux 的系统上重新验证：
  ```
  /usr/bin/env ssh -N -T -F /dev/null -i /etc/hop/id_ed25519 -p PORT
      -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes
      -o UserKnownHostsFile=/etc/hop/known_hosts -o GlobalKnownHostsFile=/dev/null
      -o ExitOnForwardFailure=yes -o ConnectTimeout=15
      -o ServerAliveInterval=15 -o ServerAliveCountMax=3
      -R 22:127.0.0.1:SSHD_PORT machine@HOST
  ```
  `Restart=always`、`RestartSec=10`、`StartLimitIntervalSec=0`。sshd 没有监听 127.0.0.1 时，转发目标换成它实际监听的地址。
- sshd 的地址只从 `sshd -T` 取，再连上去确认它发来 `SSH-`。不去找“正在监听的 sshd 进程”：别的穿透工具转发进来的端口也属于 sshd 进程，可能通到另一台机器。
- Debian 和 Ubuntu 的 sshd 没运行过时没有 `/run/sshd`，`sshd -T` 会报错。脚本临时建一个，用完删掉。
- 登录公钥追加到登录用户的 `authorized_keys`，行尾注释写 `hop:人名`；已有相同公钥就跳过，卸载时只删带这个注释的行。以登录用户的身份去改，免得他用符号链接让 root 改到别的文件。管理员在行首加的限制（如 `from=`）保留。有 SELinux 时执行 `restorecon`。
- 修复时用 `enroll` 的 `keys` 取名单：缺的补上，注释是 `hop:人名` 但不在名单里的删掉。取不到或者名单是空的，就不动公钥，并说明原因。hop 不接受这把密钥（已吊销或到期）时，什么都不改。
- 服务正在运行、内容又有变化时，用 `systemd-run` 延迟 2 秒重启；否则立刻启动。
- `--check` 在 sshd 开着 `PerSourcePenalties`、又没有豁免 127.0.0.1 时给出提示，不算不通过。还没接入的机器执行 `--check`，说的是接入的条件够不够。
- 卸载时先删公钥和文件，停服务、删用户放在最后，交给 `systemd-run` 执行：经 hop 登录进来卸载时，停服务会切断自己这次登录。这条命令必须写成一行：systemd 239（AlmaLinux 8）在 `daemon-reload` 之后读不回带换行的命令，会一直卡在错误状态，下次卸载就失败。
- 卸载不能指望东西都还在：服务文件被人手工删掉后，`systemctl disable --now` 既不停服务也不删开机启动的链接，开着 SELinux 时还要先 `daemon-reload` 才停得掉；`sshd` 的配置有错时，`sshd -T` 说不出公钥文件在哪，就用默认的 `.ssh/authorized_keys`。

**`hop serve` 退出**：收到 SIGTERM 后写好 `presence` 和 `sessions` 的结束时间再关连接。

**包之间的接口**：第 1 步先提交这些类型和能编译的空实现，第 2、3 步才能同时做。

```go
// internal/hub，第 2 步实现 Hub
type State string // offline connecting online unresponsive
type Check struct {
	OK, HostKeyOK bool
	Refused       string // sshd 在，但拒绝了这次检查：它给的那一行；此时 OK 为 false
	At            time.Time
}
type Login struct {
	PersonID  int64
	Person    string
	StartedAt time.Time
}
type Status struct {
	State    State
	Since    time.Time // offline 时是零值，由 ops 从 presence 取
	RemoteIP string
	Check    *Check
	Logins   []Login
}

// internal/ops，第 3 步实现。Live 由 *hub.Hub 满足，ops 的测试用假的
type Live interface {
	Status(machineID int64) hub.Status
	Check(ctx context.Context, machineID int64) (hub.Status, error) // 立刻检查一次
	DropMachine(machineID int64, reason string)
	DropSessions(machineID int64) int // 返回断开了几个登录
	DropPerson(personID int64)
}
type EnrollRequest struct {
	Code               string
	Key                ssh.PublicKey
	RemoteIP           string
	Hostname, OS, Arch string
	HostKeys           []string
}
type EnrollResult struct {
	Name, User, CheckCode string
	LoginKeys             []string
}
func (o *Ops) Enroll(ctx context.Context, r EnrollRequest) (EnrollResult, error) // 接入码无效时是 ErrInvalidCode
func (o *Ops) LoginKeys(ctx context.Context, key ssh.PublicKey) (EnrollResult, error) // 修复用，没有 CheckCode；不是等待确认或已放行的机器时是 ErrInvalidCode
func (o *Ops) Run(ctx context.Context) error // 到期和每天的清理，由 hop serve 启动，ctx 结束时返回

// internal/cli，第 3 步实现。人执行 ssh hop <命令> 时由 sshd 调用，返回退出码
type Request struct {
	PersonID       int64
	Person         string
	Line           string // ssh 送来的原始命令行，没有命令时为空
	TTY            bool   // 为真时，Stdout 和 Stderr 已经把 \n 换成 \r\n
	Stdin          io.Reader
	Stdout, Stderr io.Writer
}
func (c *CLI) Run(ctx context.Context, r Request) int

// 由 hop serve 组装：hub → ops → cli
func ops.New(s *store.Store, live ops.Live, publicURL string) *ops.Ops // publicURL 即 --public-url，拼接入命令用
func cli.New(o *ops.Ops) *cli.CLI
```

`cmd/hop` 每个子命令一个文件，在自己的 `init()` 里调用 `register`，加命令不用改别的文件。参数用 `parseFlags` 解析，它负责环境变量、`-h` 和用法错误。

### 实施步骤

每一步做完都单独验证、单独提交。第 2、3 步在第 1 步之后可以同时做，其余按顺序。

- [x] **1. 骨架、名字规则、存储**：`go.mod`（`github.com/reorx/hop`）、`mise.toml`、`Makefile`、版本号注入；`names`，带属性测试；`store` 的表结构、迁移、权限、启动时补结束时间；`hop init`、`backup`、`version`；包之间的接口
- [x] **2. 接线**：`hub`，用内存里的假连接加 `synctest` 测替换、超时、断开、吊销竞争；`sshd` 和端到端测试框架，用真实 ssh 登录、scp、rsync、`-L`，以及越权的各种拒绝；检查 sshd；`hop serve`
- [x] **3. 操作和命令**：`ops` 和 `cli` 的全部命令，文本和 JSON 输出，命令行拆分带属性测试；到期、清理；`hop person add`
- [x] **4. 接入**：`enroll`、`install.sh`、`httpd`；在 Linux 虚拟机里走完接入、修复、体检、断网、重启、卸载
- [ ] **5. 交付**：`README.md`、`AGENTS.md`、`kb/docs/` 里的部署说明、`deploy/hop.service.example`、`make dist`；照着部署说明在全新的虚拟机上从零部署一遍，逐条过验收标准
- [ ] **6. 上线**：在部署方的环境上线并完成验收（部署方自己的上线 plan）

### 测试与验证

| 验收标准 | 步骤 | 怎么测 |
|---|---|---|
| 1、3、4、5 | 2、3 | 端到端测试，覆盖 `poc/test.sh` 和 `poc/test2.sh` 的全部有效用例，另加：到期、移除人、确认码错误、认证后登记前被吊销 |
| 1、2 | 4 | 端到端测 hop 一侧；脚本一侧在虚拟机上执行前后各列一次文件、用户、服务，比对一致 |
| 6 | 2、4 | 端到端用暂停进程模拟断网；在虚拟机里用防火墙规则断网 5 分钟、重启、开机时没有网络各做一次 |
| 7 | 2 | 端到端停掉测试用的 sshd，执行 `check`；10 分钟的周期用假时间测 |
| 8 | 2 | 端到端强制结束 hop 再启动，检查 `presence` |
| 9 | 4 | 虚拟机上装完卸载后比对，直接登录和经 hop 登录各卸载一次 |
| 10 | 2 | Linux 虚拟机上用 `poc/load.go` 的做法模拟 100 台，记录内存 |

- `--json` 输出用 golden 文件固定。
- `install.sh` 过 `shellcheck`，并测试渲染时对 shell 特殊字符的转义。
- 端到端测试用的 sshd，版本是 9.8 以上时配置里写 `PerSourcePenalties no`，否则连着几次失败登录就会偶发失败。另有用例打开它，确认 hop 能认出暂时拒绝。
- 移除一个人、在机器上跑修复之后，他的公钥从 `authorized_keys` 里消失；机器原有的公钥不变。
- 端到端测试在 macOS 和 Linux 都要能跑，只使用自己的 ssh 配置（`-F`），不读写 `~/.ssh`。给 Linux 用 `go test -c` 交叉编译后传过去执行，`scripts/e2e-linux.sh debian-13` 会建虚拟机、跑完、确认 `~/.ssh` 没被碰过，再删掉虚拟机。
- Linux 用本机的一次性虚拟机（Lima，`limactl`），不碰真实的服务器，用完删除。实测建一台约 1 分半，虚拟机里重启 14 秒后可用。第 4 步要过四个系统：Debian 12（一般情况）、Ubuntu 24.04（sshd 由 socket 启动）、AlmaLinux 9（开着 SELinux）、AlmaLinux 8（较老的 OpenSSH 和 systemd）。
- 安装脚本的测试是 `internal/e2e/install_test.go`，`scripts/install-linux.sh` 建好虚拟机再跑它，加 `--slow` 测断网 5 分钟、重启、开机时没有网络。hop 在 Mac 上运行，虚拟机经网络连过来，和真实使用时一样。
- AlmaLinux 8 的 arm64 内核只支持 64 KB 的内存页，苹果的处理器没有，Lima 启动不了它。`scripts/almalinux-8-vm.sh` 在一台 Debian 虚拟机里用 qemu 软件模拟，慢三四倍，但内核、SELinux 和 systemd 都是它自己的。
