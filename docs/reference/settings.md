# 服务器设置

给管服务器的人：`hop` 在服务器上的命令、启动参数和环境变量，数据放在哪，用哪些端口。

## 启动参数和环境变量

每一项都可以写成 `hop serve` 的参数，也可以写成环境变量：

- 参数写在 `/etc/systemd/system/hop.service` 的 `ExecStart=` 那一行，改完执行 `systemctl daemon-reload`。
- 环境变量写在 `/etc/hop.env`，一行一个，不要写 `export`。含有密码的只能写在这里，写在启动命令里，服务器上的其他用户也能看到。
- 两边都写了，以参数为准。环境变量的值是空的，等于没写。
- 改完都要执行 `systemctl restart hop`，所有登录会断开一次。写错了，hop 会拒绝启动，原因在 [日志](#日志) 里。

| 设置 | 默认 | 说明 |
|---|---|---|
| `--addr`<br>`HOP_ADDR` | 必填 | 机器和人用来连接 SSH 端口的地址，要带端口，如 `hop.example.com:17300`。会写进接入脚本 |
| `--public-url`<br>`HOP_PUBLIC_URL` | 必填 | 网页和安装脚本的网址，如 `https://hop.example.com`。只能是整个域名，后面不能带路径 |
| `--listen`<br>`HOP_LISTEN` | `:17300` | SSH 监听的地址和端口 |
| `--http`<br>`HOP_HTTP` | `127.0.0.1:7300` | HTTP 监听的地址和端口。它没有加密，前面要有反向代理提供 HTTPS |
| `--data-dir`<br>`HOP_DATA_DIR` | `/var/lib/hop` | 存放数据库和主机密钥的目录 |
| `--ntfy-url`<br>`HOP_NTFY_URL` | 不发 | 把通知发到 ntfy，填主题的完整网址，如 `https://ntfy.example.com/hop`。知道主题名的人就能看到通知，要当密码保管 |
| `--ntfy-token`<br>`HOP_NTFY_TOKEN` | 没有 | 主题需要的访问令牌。只用环境变量给 |
| `--webhook-url`<br>`HOP_WEBHOOK_URL` | 不发 | 把通知用 POST 发到这个网址，内容是 JSON。可以和 ntfy 同时用 |
| `--notify`<br>`HOP_NOTIFY` | 除 `login` 外全部 | 通知哪些事，用逗号分开，见 [通知哪些事](../deploy/alerts.md#通知哪些事) |
| `--offline-after`<br>`HOP_OFFLINE_AFTER` | `10m` | 机器登录不了多久才通知，如 `30m`、`1h`。每台机器可以单独设置 |

> [!WARNING]
> 接入了机器以后，不要改 `--addr` 里的域名和端口。每台机器都记着它，改了就连不上来。要换服务器，改域名的解析就行，见 [换一台服务器](../deploy/backup.md#恢复或者换一台服务器)。

`--listen` 用 1024 以下的端口时，要给服务加上权限，写法在 `hop.service` 的注释里。

## 服务器上的命令

人和机器都用 `ssh hop` 管理，服务器上只有下面几条。都要用 `hop` 这个账号执行，在前面加上 `runuser -u hop --`：

| 命令 | 做什么 |
|---|---|
| `hop init` | 生成主机密钥和空的数据库，部署时执行一次。目录里已经有文件时不会覆盖 |
| `hop person add 名字 --key-file 公钥文件` | 加一个管理员，或者给已有的人加一把公钥。hop 正在运行时也能执行 |
| `hop backup 目录` | 把数据库和主机密钥备份到一个空的或不存在的目录。hop 正在运行时也能执行 |
| `hop serve` | 运行 hop，由系统服务执行 |
| `hop version` | 显示版本号 |
| `hop help` | 显示用法。`hop help serve` 显示全部启动参数 |

例如再加一个管理员：

```sh
runuser -u hop -- /usr/local/bin/hop person add bob --key-file /tmp/bob.pub
```

换了数据目录的，每条命令都要加上 `--data-dir`。

## 数据放在哪

| 位置 | 内容 |
|---|---|
| `/var/lib/hop/hop.db` | 数据库：机器、人、权限和记录 |
| `/var/lib/hop/host_ed25519` | hop 的主机密钥，丢了所有机器都要重新接入，**一定要 [备份](../deploy/backup.md)** |
| `/var/lib/hop/host_ed25519.pub` | 主机密钥的公钥 |
| `/etc/hop.env` | 通知的设置，没有就是没打开 |
| `/etc/systemd/system/hop.service` | 系统服务 |
| `/usr/local/bin/hop` | 程序，只有一个文件 |

不要直接改数据库。记录保留一年，更早的自动删除。

### 主机密钥指纹

每个人第一次连接 hop 时要核对它。在服务器上看：

```sh
ssh-keygen -lf /var/lib/hop/host_ed25519.pub
```

已经连过 hop 的，在自己的电脑上也能看：

```sh
ssh-keygen -l -F '[hop.example.com]:17300'
```

## 端口

| 端口 | 谁监听 | 对谁开放 |
|---|---|---|
| 17300 | hop | 所有来源。机器和人都用 SSH 连接这里 |
| 443、80 | 反向代理 | 所有来源。网页和安装脚本，80 用来申请证书 |
| 7300 | hop，只在本机 | 不要对外开放，由反向代理访问 |

## 日志

```sh
journalctl -u hop -n 50
```

- 公网上总有人扫描端口，日志里会有很多连接失败的内容，如 `connection refused`，这是正常的。
- 谁在什么时候登录过哪台机器，不在日志里，在网页的 [记录](../machines/status.md#查记录) 里。

## 健康检查

```sh
curl https://hop.example.com/healthz
```

```json
{"status":"ok","version":"v0.1.0"}
```

正常时返回 200，数据库出问题时返回 503。不用登录就能访问，适合接到外部的监控上。

## 配置示例

在源码的 `deploy/` 目录里：

- `hop.service.example`：系统服务，只给了 hop 需要的权限
- `Caddyfile.example`、`nginx.conf.example`：反向代理
