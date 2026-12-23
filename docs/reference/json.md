# JSON 和 webhook

给写程序的人：`--json` 输出的格式、错误的格式，和 webhook 收到的内容。

`ls`、`show`、`log`、`person ls`、`web` 加上 `--json`，就在标准输出里输出 JSON：

```sh
ssh hop ls --json | jq -r '.machines[] | select(.status != "online") | .name'
```

- 时间都是 UTC，精确到秒，如 `2026-12-22T06:51:00Z`。命令行和网页上显示的是服务器的时区，两边会不一样。
- 以后可能多出新的字段，已有的不会改名，也不会换意思。没有值的字段一般不出现。
- 成员用这些命令，看到的只有自己能登录的机器和自己的登录。

## 机器

`ssh hop ls --json` 输出 `{"machines": […]}`，加上 `--all` 连同已吊销的。每台机器：

```json
{
  "name": "vendor-a",
  "status": "online",
  "since": "2026-12-21T23:13:00Z",
  "group": "供应商",
  "note": "机房每晚断电，早上恢复",
  "mode": "dial",
  "user": "root",
  "expires_at": "2027-03-31T16:00:00Z",
  "sshd": {
    "ok": true,
    "host_key_ok": true,
    "checked_at": "2026-12-22T06:51:00Z"
  },
  "sessions": [
    {
      "person": "alice",
      "started_at": "2026-12-22T06:35:00Z"
    }
  ],
  "system": {
    "hostname": "edge-node-01",
    "os": "Debian 12",
    "arch": "x86_64",
    "ip": "203.0.113.1"
  },
  "alert_after": "12h"
}
```

| 字段 | 说明 |
|---|---|
| `status` | `invited` 等机器执行命令，`pending` 等你确认，`connecting` 正在检查，`online` 可以登录，`unresponsive` 登录服务没响应或暂时拒绝登录，`offline` 离线，`revoked` 已吊销 |
| `since` | 从什么时候起是这个状态 |
| `mode` | `dial` 是机器自己连到 hop，`direct` 是 hop 直接连它 |
| `address` | hop 连它用的地址，只有 `direct` 的有 |
| `user` | 登录用户 |
| `expires_at` | 到这一刻自动吊销。没有就是一直有效 |
| `sshd` | 最近一次检查登录服务的结果。`host_key_ok` 是 `false`、同时 `ok` 是 `true`，说明主机密钥变了；`refused` 是机器暂时拒绝登录时的原话；`unreachable` 是 `true` 说明 hop 没连上它 |
| `sessions` | 正在进行的登录 |
| `system` | 接入时机器自己报的，只有 `dial` 的有。`startup` 是机器重启后靠什么连回来：`service` 是用户服务，`cron` 是定时任务，`manual` 是要有人在机器上启动一次。用 root 装成系统服务的，没有 `startup` |
| `alert_after` | 登录不了多久才通知，如 `12h`、`90m`、`never`。没有就是用默认的 |
| `invite_expires_at` | 接入命令什么时候过期，只有 `invited` 的有 |

`ssh hop show vendor-a --json` 输出 `machine`、`access`、`events` 三项。`access` 是谁能登录它：

```json
{
  "person": "bob",
  "via": "group"
}
```

`via` 是 `admin`（管理员）、`group`（开放了分组）或 `machine`（单独开放）。成员看不到 `access` 和 `events`。

## 人

`ssh hop person ls --json` 输出 `{"people": […]}`：

```json
{
  "name": "bob",
  "role": "member",
  "groups": ["现场"],
  "machines": ["vendor-a"],
  "created_at": "2026-11-02T02:00:00Z",
  "keys": [
    {
      "fingerprint": "SHA256:Nh8i+fRGZUECpS1YUH4GSEh/EGwkVOiMhj1YdLo3fJo",
      "type": "ssh-ed25519",
      "comment": "bob@work",
      "created_at": "2026-11-02T02:00:00Z",
      "last_used_at": "2026-12-22T05:20:00Z"
    }
  ]
}
```

`role` 是 `admin` 或 `member`。`groups` 和 `machines` 是开放给成员的分组和单台机器。

## 网页链接

`ssh hop web --json` 输出登录网页的链接和它什么时候过期：

```json
{
  "url": "https://hop.example.com/login#cVd4Jm2sTqYp7LkXw9RbNf0ZhGe5UaCi8OoE1yMtKxQ",
  "expires_at": "2026-12-22T07:05:00Z"
}
```

## 记录

`ssh hop log --json` 输出 `{"events": […]}`，最早的在最前面：

```json
{
  "at": "2026-12-22T06:32:00Z",
  "kind": "logout",
  "machine": "vendor-a",
  "person": "bob",
  "detail": {
    "bytes_down": 73728,
    "bytes_up": 5120,
    "reason": "closed",
    "started_at": "2026-12-22T05:20:00Z"
  }
}
```

`machine` 是哪台机器，`person` 是谁做的，和它们没有关系的就不出现。`detail` 里有什么，每种不一样：

| kind | 什么事 | detail |
|---|---|---|
| `invited` | 生成了接入命令 | `user`，设了的话有 `group`、`expires_at` |
| `enrolled` | 机器执行了接入命令，等管理员确认 | `ip`、`hostname`、`os`、`arch`。不是用 root 装成系统服务的，还有 `user`（用哪个用户接入的）和 `startup`；登录用户因此从 root 改成了这个用户的，还有 `instead_of`，值是 `root` |
| `code_mismatch` | 填的核对码对不上，没有放行 | |
| `confirmed` | 核对通过，允许接入 | |
| `refused` | 拒绝了这次接入 | |
| `added` | 加入了一台 hop 直接连的机器 | `address`、`user`，设了的话有 `group`、`expires_at` |
| `updated` | 修改了资料 | 改了的那几项：`group`、`note`、`address`；`expires_at`，`null` 是改成一直有效；`alert_after`，单位是秒，`0` 是不通知，`null` 是改回默认 |
| `revoked` | 吊销了机器，或者作废了接入命令 | |
| `expired` | 到期，自动吊销 | |
| `online` | 机器连上了 | `ip`；hop 直接连的是 `address` |
| `offline` | 机器断开了 | `reason`：`timeout` 没有回应，`unreachable` hop 连不上它，`replaced` 机器重新连了一次，`server_stop` hop 停止运行，其他的是连接结束了 |
| `sshd_down` | 登录服务没响应 | 机器暂时拒绝登录时有 `refused`，是它的原话 |
| `sshd_up` | 登录服务恢复 | |
| `host_key_changed` | 主机密钥和接入时不同 | `fingerprint` 是现在的指纹；hop 直接连的有 `address` |
| `key_reused` | 有人在别处用这台机器的密钥连接，已拒绝 | `ip` 是对方的地址 |
| `login` | 开始登录 | `ip` 是登录的人的地址 |
| `logout` | 结束登录 | `started_at`、`bytes_up`、`bytes_down`（hop 异常退出过的没有后两项）。`reason`：`closed` 自己结束的，`kicked` 被断开，`ungranted` 权限被收回，`person_removed` 人被移除，`revoked` 机器被吊销，`machine_offline` 机器断开了，`server_stop` hop 停止运行 |
| `kicked` | 断开了这台机器上的登录 | `count` 是断开了几个 |
| `web_login` | 登录了网页 | `ip` |
| `person_added` | 加了一个人 | `name`、`fingerprint`、`role` |
| `person_key_added` | 给一个人加了一把公钥 | `name`、`fingerprint` |
| `person_removed` | 移除了一个人 | `name` |
| `role_changed` | 改成了管理员或成员 | `name`、`role` |
| `granted` | 给一个成员开放了分组或机器 | `name`，和 `group` 或 `machine` |
| `ungranted` | 收回了开放给成员的分组或机器 | `name`，和 `group` 或 `machine` |
| `started` | hop 开始运行 | `version` |
| `stopped` | hop 停止运行 | |

## 出错的时候

带着 `--json` 的命令失败时，标准输出里仍然是 JSON，给人看的说明在标准错误里：

```json
{
  "error": {
    "code": "not_found",
    "message": "没有叫 vendor-x 的机器"
  }
}
```

| `code` | 意思 | 退出码 |
|---|---|---|
| `usage` | 命令写错了 | 2 |
| `not_found` | 没有这台机器或这个人。成员问到没有开放给自己的机器也是这个 | 1 |
| `not_allowed` | 这条命令只有管理员能用，或者你已经被移除 | 1 |
| `internal` | hop 自己出错了，原因在服务器的日志里 | 1 |

所有 `ssh hop` 命令的退出码都一样：`0` 成功，`1` 没做成，`2` 命令写错了。连不上 hop 时是 ssh 自己的 `255`。

程序判断对错用 `code`，不要用 `message`，那是给人看的，以后可能改写。

## webhook

设了 [`HOP_WEBHOOK_URL`](../deploy/alerts.md#转发给别的服务)，hop 会把每条通知用 POST 发过去，`Content-Type` 是 `application/json`：

```json
{
  "kind": "offline",
  "title": "vendor-a 离线",
  "text": "从今天 14:50 起登录不了，已经 10 分钟。可能是关机、断网，或者机器访问不了 hop。\n机器开着却一直离线，点开看怎么检查。恢复后会再通知你。",
  "machines": ["vendor-a"],
  "url": "https://hop.example.com/m/vendor-a",
  "at": "2026-12-22T07:00:00Z"
}
```

| 字段 | 说明 |
|---|---|
| `kind` | 哪种通知，写法见 [通知哪些事](../deploy/alerts.md#通知哪些事)。另外两种：`recovered` 是恢复了，`test` 是测试 |
| `title`、`text` | 和手机上收到的一样，`text` 里可能有换行 |
| `machines` | 是关于哪几台机器的，可能有好几台。测试时是空的 |
| `url` | 这台机器的页面，有好几台时是首页 |
| `at` | 发出的时间，UTC |

对方在 10 秒内回答 2xx 就算送到。否则过 1 分钟再发，之后逐渐拉长到 10 分钟一次。hop 不会跟着跳转到别的地址。

请求里没有签名。接收的一方要确认是不是 hop 发的，就在网址里放一段别人猜不到的内容，并把整个网址当密码保管。
