---
created: 2026-12-23
tags:
  - deploy
  - backup
  - upgrade
  - runbook
---

# 部署和维护 hop

写给部署和维护 hop 服务器的人：从一台空服务器做到能接入机器，备份、恢复、升级、回退怎么做，怎么打开通知，以及机器和人的日常维护。每个使用的人怎么设置自己的电脑，见 [配置自己的电脑](your-computer.md)。

文中的 `hop.example.com` 都换成你自己的域名，`alice` 换成第一个管理员的名字。每段命令前面写了在哪里执行，“在服务器上”的都用 root 执行。

## 需要准备什么

- **一台 Linux 服务器**，x86_64 或 arm64，用 systemd，机器和人都能连到它。1 核 1 GB 内存足够：100 台机器同时在线，hop 占用不到 100 MB。
- **一个域名**，解析到这台服务器。机器记住的是域名，以后换服务器只要改解析，所以不要直接用 IP。服务器在中国大陆的，域名要先备案，否则云服务商会拦截对 80 和 443 端口的访问。
- **三个对外开放的 TCP 端口**，云服务商的安全组和服务器自己的防火墙都要放行：

  | 端口 | 用途 |
  |---|---|
  | 17300 | 机器和人都用 SSH 连接这里。要对所有来源开放，机器从哪里连过来通常不固定 |
  | 443 | 机器从这里下载安装脚本，人从这里打开网页 |
  | 80 | 自动申请 HTTPS 证书时验证域名 |

- **自己的电脑**，能用 `ssh root@hop.example.com` 登录服务器。编译 hop 需要 `make`、`git` 和 Go 1.21 以上，Go 会自动下载项目指定的版本。

服务器自己的登录端口（一般是 22）和 hop 没有关系，照旧使用。

## 部署

### 1. 编译，传到服务器

在自己的电脑上，进入 hop 的源码目录：

```sh
make dist GO=go
ssh root@hop.example.com uname -m
```

第二条命令显示 `x86_64` 就用 `dist/hop-linux-amd64`，显示 `aarch64` 就把下面的 `amd64` 换成 `arm64`：

```sh
scp dist/hop-linux-amd64 root@hop.example.com:/tmp/hop
scp deploy/hop.service.example deploy/Caddyfile.example root@hop.example.com:/tmp/
scp ~/.ssh/id_ed25519.pub root@hop.example.com:/tmp/alice.pub
```

最后一个文件是第一个管理员的**公钥**，文件名以 `.pub` 结尾。还没有的话，先按 [配置自己的电脑](your-computer.md) 的第 1 步生成。

### 2. 安装程序，生成数据

在服务器上：

```sh
install -m 755 /tmp/hop /usr/local/bin/hop
useradd --system --user-group --home-dir /var/lib/hop --shell /usr/sbin/nologin hop
install -d -o hop -g hop -m 700 /var/lib/hop
runuser -u hop -- /usr/local/bin/hop init
runuser -u hop -- /usr/local/bin/hop person add alice --key-file /tmp/alice.pub
```

- 用 `install` 而不是 `mv`：开着 SELinux 的系统上，从 `/tmp` 移过去的程序会被拦住，启动不了。
- 数据必须属于 `hop` 这个账号，所以后两条用 `runuser` 执行。直接用 root 执行，服务会读不了自己的数据。
- `hop init` 会显示主机密钥指纹，形如 `SHA256:…`。**记下来，发给每个要使用的人**，他们第一次连接时要核对。以后再看：`ssh-keygen -lf /var/lib/hop/host_ed25519.pub`。
- 在服务器上加的人是**管理员**，能登录所有机器，也能接入、吊销机器和增减人员，只加完全信任的人。以后加人不用再登录服务器，也可以只让他登录一部分机器，见 [加人，开放机器](#加人开放机器)。

hop 显示的时间和机器的到期日，都按服务器的时区。需要的话先改好：

```sh
timedatectl set-timezone Asia/Shanghai
```

### 3. 启动 hop

在服务器上，把两处域名改成自己的，再启动：

```sh
install -m 644 /tmp/hop.service.example /etc/systemd/system/hop.service
sed -i 's/hop\.example\.com/hop.example.com/g' /etc/systemd/system/hop.service
systemctl daemon-reload
systemctl enable --now hop
systemctl status hop --no-pager
```

`sed` 那条命令里，后一个 `hop.example.com` 换成你的域名。最后一条命令应该显示 `active (running)`。没有的话看日志：`journalctl -u hop -n 50`。

### 4. 反向代理和防火墙

hop 的 HTTP 只监听本机的 7300 端口，HTTPS 由前面的反向代理提供。把整个域名都转给 hop，不要只转某几个地址，也不能放在某个路径下面，否则网页打不开。

**用 Caddy**，证书会自动申请和续期。Debian 和 Ubuntu 上：

```sh
apt-get update
apt-get install -y caddy
sed 's/hop\.example\.com/hop.example.com/g' /tmp/Caddyfile.example > /etc/caddy/Caddyfile
systemctl restart caddy
```

这里的 `sed` 也一样，后一个 `hop.example.com` 换成你的域名。

上面的命令会覆盖 Caddy 原来的配置。**这台服务器上已经有别的网站时不要用它们**，改成在原来的配置后面加上 hop 这一段，再让 Caddy 重新读取配置：

```sh
cp -p /etc/caddy/Caddyfile /etc/caddy/Caddyfile.before-hop
sed 's/hop\.example\.com/hop.example.com/g' /tmp/Caddyfile.example >> /etc/caddy/Caddyfile
systemctl reload caddy
```

用 `reload`，不要 `restart`：配置有错时 `reload` 会失败，Caddy 继续按原来的配置运行，别的网站不受影响。失败了看 `journalctl -u caddy -n 20`，改好后再执行一次，或者用 `Caddyfile.before-hop` 换回去。

**用 nginx**，适合已经在用它、有现成证书的服务器：参考 `deploy/nginx.conf.example`。开着 SELinux 的系统还要允许 nginx 连接 hop：`setsebool -P httpd_can_network_connect 1`。

服务器开着防火墙的话，放行端口。用 ufw 的（Ubuntu 常见）：

```sh
ufw allow 80,443,17300/tcp
```

用 firewalld 的（AlmaLinux、Rocky Linux 常见）：

```sh
firewall-cmd --permanent --add-port=80/tcp --add-port=443/tcp --add-port=17300/tcp
firewall-cmd --reload
```

### 5. 检查

在自己的电脑上：

```sh
curl https://hop.example.com/healthz
ssh-keyscan -t ed25519 -p 17300 hop.example.com | ssh-keygen -lf -
```

第一条显示 `"status":"ok"` 和版本号，说明 HTTPS 通了。第二条显示的指纹和 `hop init` 给出的一样，说明 SSH 端口也通了。

- 第一条失败：Caddy 刚启动时，申请证书要几秒到一分钟，先等一会儿再试。还不行就在服务器上看 `journalctl -u caddy -n 50`，常见原因是域名还没解析过来，或者 80 端口没有放行，证书申请不下来。
- 第二条没有输出：17300 端口没有放行，检查安全组和防火墙。

都正常之后：

1. **马上备份一次**，见下一节。
2. 按 [配置自己的电脑](your-computer.md) 设置好自己的电脑，执行 `ssh hop`，它会说明怎么接入第一台机器。
3. 执行 `ssh hop web`，在浏览器里打开它给出的链接，看到 hop 的页面，说明网页也通了。
4. 想在机器出问题时收到通知，按 [通知](#通知) 一节设置。

## 备份

要备份的只有两样，`hop backup` 会放在一起：

- **主机密钥**，机器和人都靠它认出 hop，丢了没有办法补救，见 [主机密钥丢了会怎样](#主机密钥丢了会怎样)。它一直不变。
- **数据库**，记着有哪些机器、哪些人，和所有记录。

在服务器上，hop 不用停：

```sh
install -d -o hop -g hop -m 700 /var/backups/hop
runuser -u hop -- /usr/local/bin/hop backup /var/backups/hop/$(date +%Y%m%d-%H%M%S)
```

备份要放到别的地方才有用。在自己的电脑上，取回最近的一份：

```sh
(umask 077; ssh root@hop.example.com 'cd /var/backups/hop/$(ls /var/backups/hop | tail -n 1) && tar cf - .' > hop-backup.tar)
tar tf hop-backup.tar
```

第二条命令应该列出 `hop.db`、`host_ed25519`、`host_ed25519.pub` 三个文件。拿到这份备份的人能冒充 hop，请像私钥一样保管。

**什么时候备份**：机器和人有变化之后，包括接入、加入和吊销机器，加人和移除人，开放和收回机器，改成管理员或成员；还有每次升级之前。用旧的备份恢复，备份之后接入的机器要重新接入，之后移除的人、收回的机器会重新能登录。

通知的设置不在备份里，在 `/etc/hop.env`。换服务器时要自己带过去。

### 定时备份，加密后传到别处

手动备份容易忘。可以让服务器定时备份，并用 [age](https://age-encryption.org) 加密：服务器上只放公钥，备份被人拿到也打不开。它保护的是存放备份的地方，能用 root 登录服务器的人本来就能读到 hop 的数据。

在自己的电脑上生成一对密钥，把公钥传到服务器。`hop-backup.key` 是私钥，丢了备份就打不开，另外存一份到密码管理器，不要和备份放在一起。`-pq=false` 生成传统格式的密钥，服务器上发行版自带的旧版 age 才认得；电脑上的 age 旧于 1.3 时去掉这个参数。

```sh
age-keygen -pq=false -o hop-backup.key
age-keygen -y hop-backup.key > hop-backup.pub
scp hop-backup.pub root@hop.example.com:/etc/hop-backup.pub
```

在服务器上装 age（Debian 和 Ubuntu 是 `apt-get install -y age`），用编辑器新建三个文件。

`/usr/local/sbin/hop-backup-encrypted`，写好后执行 `chmod 755 /usr/local/sbin/hop-backup-encrypted`：

```sh
#!/bin/sh
set -eu
umask 077
out=/var/backups/hop-encrypted
work=$(mktemp -d /run/hop-backup.XXXXXX) # /run 是内存盘，明文不落硬盘
trap 'rm -rf "${work:?}" "${out:?}/.part"' EXIT
chown hop:hop "$work"
cd /
runuser -u hop -- /usr/local/bin/hop backup "$work/data" >/dev/null
[ ! -f /etc/hop.env ] || cp /etc/hop.env "$work/data/hop.env"
tar -C "$work/data" -cf "$work/backup.tar" .
mkdir -p "$out"
age -R /etc/hop-backup.pub -o "$out/.part" "$work/backup.tar"
mv "$out/.part" "$out/$(date +%Y%m%d-%H%M%S).tar.age" # 写完才改名，磁盘写满时不会留下解不开的备份
find "$out" -name '*.tar.age' -mtime +30 -delete
```

`/etc/systemd/system/hop-backup.service`：

```ini
[Unit]
Description=Encrypted backup of hop

[Service]
Type=oneshot
ExecStart=/usr/local/sbin/hop-backup-encrypted
```

`/etc/systemd/system/hop-backup.timer`：

```ini
[Unit]
Description=Back up hop every six hours

[Timer]
OnCalendar=*-*-* 00/6:45:00
Persistent=true

[Install]
WantedBy=timers.target
```

打开定时，并马上做一次：

```sh
systemctl daemon-reload
systemctl enable --now hop-backup.timer
systemctl start hop-backup.service
ls -l /var/backups/hop-encrypted
```

- **传到别处**：只放在服务器上不算备份。把 `/var/backups/hop-encrypted/` 里的文件传到另一台机器或对象存储。最好是让另一台机器来取，服务器上就不用放访问存储的凭据。
- **失败了怎么发现**：备份停了 hop 不会告诉你。在存放备份的那一边看最新一份的时间，超过两个周期没有新的就报警，接到你现有的监控上。
- **恢复**：在自己的电脑上解密成 `hop-backup.tar`，再照 [恢复，或者换一台服务器](#恢复或者换一台服务器) 做：

  ```sh
  age -d -i hop-backup.key 备份文件.tar.age > hop-backup.tar
  ```

  新版 age 解密时会先显示一行 warning，说以后可能被量子计算机解开，不影响恢复。

  这种备份里带着通知设置 `hop.env`。解包到 `/var/lib/hop` 之后，在服务器上把它挪回原处，再启动 hop：

  ```sh
  [ ! -f /var/lib/hop/hop.env ] || { mv /var/lib/hop/hop.env /etc/hop.env; chown root:root /etc/hop.env; chmod 600 /etc/hop.env; }
  ```

  用完删掉电脑上解密出来的 `hop-backup.tar`，它是明文。换了服务器的，要在新服务器上再设置一次定时备份。

## 恢复，或者换一台服务器

有备份就能在新服务器上恢复，机器不用重新接入，每个人的电脑也不用改。

1. 旧服务器还在运行的话，先停掉它，再做一次备份并取回。否则机器会继续连着旧的。在旧服务器上：

   ```sh
   systemctl disable --now hop
   ```

2. 把域名解析到新服务器。提前把解析的缓存时间（TTL）改短，机器能更快连过来。
3. 在自己的电脑上，照着 [编译，传到服务器](#1-编译传到服务器) 把文件传到新服务器，另外传上备份：

   ```sh
   scp hop-backup.tar root@hop.example.com:/tmp/
   ```

   同一个域名换了服务器，`ssh root@hop.example.com` 会提示服务器的主机密钥变了，这是正常的。清掉旧的再连：`ssh-keygen -R hop.example.com`。

4. 在新服务器上安装程序，用备份代替 `hop init` 和 `hop person add`：

   ```sh
   install -m 755 /tmp/hop /usr/local/bin/hop
   useradd --system --user-group --home-dir /var/lib/hop --shell /usr/sbin/nologin hop
   install -d -o hop -g hop -m 700 /var/lib/hop
   tar xf /tmp/hop-backup.tar -C /var/lib/hop
   chown -R hop:hop /var/lib/hop
   rm /tmp/hop-backup.tar
   ```

5. 接着做「部署」的第 3、4、5 步。机器会自己连过来，用 `ssh hop ls` 查看。
6. 打开过通知的，把旧服务器的 `/etc/hop.env` 也放过来，见 [通知](#通知)。
7. 有 [hop 直接连的机器](#加入-hop-能直接连到的机器) 时，它们设置过放行的地址都要改成新服务器的。

服务器没有换，只是数据坏了或者误删了，就在原来的服务器上恢复。先像第 3 步那样把 `hop-backup.tar` 传到服务器，再在服务器上：

```sh
systemctl stop hop
mv /var/lib/hop /var/lib/hop.broken
install -d -o hop -g hop -m 700 /var/lib/hop
tar xf /tmp/hop-backup.tar -C /var/lib/hop
chown -R hop:hop /var/lib/hop
rm /tmp/hop-backup.tar
systemctl start hop
```

## 升级

升级会让所有登录断开一次，机器约 10 秒后自己连回来，不用重新接入。打开着的网页会显示连不上，恢复后自己变回来，不用重新登录。

1. 按「备份」一节做一次备份，并取回自己的电脑。
2. 在自己的电脑上，更新源码后重新编译，传到服务器（arm64 的服务器换成 `arm64`）：

   ```sh
   make dist GO=go
   scp dist/hop-linux-amd64 root@hop.example.com:/tmp/hop
   ```

3. 在服务器上，留下现在的程序，换上新的：

   ```sh
   cp -p /usr/local/bin/hop /usr/local/bin/hop.old
   install -m 755 /tmp/hop /usr/local/bin/hop
   systemctl restart hop
   ```

4. 在自己的电脑上确认版本号变了，机器都连回来了：

   ```sh
   ssh hop version
   ssh hop ls
   ```

5. 从人不分管理员和成员的版本升级上来的，**原有的人都变成管理员**，能做的事和以前一样。逐个看一遍，把不该管理所有机器的人改成成员，同时开放他要用的机器，他在这些机器上正在进行的登录不会断：

   ```sh
   ssh hop person ls
   ssh hop person set bob --member --group 现场 --machine vendor-a
   ```

   在网页的“人员”里点“改权限”也一样。

6. 从没有通知的版本升级上来的，想用的话按 [通知](#通知) 一节打开。不打开就和以前一样。

## 回退到旧版本

在服务器上，换回升级时留下的程序：

```sh
install -m 755 /usr/local/bin/hop.old /usr/local/bin/hop
systemctl restart hop
systemctl status hop --no-pager
```

显示 `active (running)` 就完成了。

如果 hop 启动不了，日志（`journalctl -u hop -n 20`）里说数据库是更新版本的 hop 写的，说明那次升级改过数据的格式，要连同升级前的备份一起换回。升级之后接入或加入的机器、加的人，都要重新做一次。加上网页的那次升级，和把人分成管理员和成员的那次升级，都改过格式。

**换回不分管理员和成员的版本，所有人又都能登录和管理所有机器。**有人不该这样，就先不要回退，或者回退后马上把他移除（`ssh hop person rm 名字`）：

```sh
systemctl stop hop
mv /var/lib/hop /var/lib/hop.new
install -d -o hop -g hop -m 700 /var/lib/hop
cp /var/backups/hop/$(ls /var/backups/hop | tail -n 1)/* /var/lib/hop/
chown -R hop:hop /var/lib/hop
systemctl start hop
```

这里用的是最近一份备份，确认它是升级之前做的。

## 卸载

卸载会删掉主机密钥，以后重装，所有机器都要重新接入。还想保留的话，先按 [备份](#备份) 一节取回一份。

1. 在接入过的每台机器上用 root 执行 `curl -fsSL https://hop.example.com/install.sh | bash -s -- --uninstall`。hop 直接连的机器，按 [机器上的公钥](#机器上的公钥) 删掉公钥。
2. 在服务器上：

   ```sh
   systemctl disable --now hop
   rm /etc/systemd/system/hop.service
   systemctl daemon-reload
   userdel hop
   rm -rf /usr/local/bin/hop /usr/local/bin/hop.old /var/lib/hop /var/backups/hop /etc/hop.env
   ```

3. 设置过 [定时备份](#定时备份加密后传到别处) 的，再删掉它。`/var/backups/hop-encrypted` 里还要保留的备份先取走：

   ```sh
   systemctl disable --now hop-backup.timer
   rm /etc/systemd/system/hop-backup.service /etc/systemd/system/hop-backup.timer
   systemctl daemon-reload
   rm -rf /usr/local/sbin/hop-backup-encrypted /etc/hop-backup.pub /var/backups/hop-encrypted
   ```

4. 从反向代理的配置里去掉 hop 那一段，让它重新读取配置（Caddy 是 `systemctl reload caddy`），再收回防火墙和安全组里的 17300 端口。

## 主机密钥丢了会怎样

每台机器都记着 hop 的主机密钥，只肯连接有这把密钥的 hop。它丢了又没有备份，**所有机器都要重新接入**，没有别的办法。所以 hop 找不到主机密钥时会拒绝启动，不会自己换一把新的。

真的丢了：

1. 像「部署」第 1 步那样，把第一个人的公钥传到服务器的 `/tmp/alice.pub`。然后在服务器上生成新的密钥，把他加进去：

   ```sh
   systemctl stop hop
   mv /var/lib/hop /var/lib/hop.lost
   install -d -o hop -g hop -m 700 /var/lib/hop
   runuser -u hop -- /usr/local/bin/hop init
   runuser -u hop -- /usr/local/bin/hop person add alice --key-file /tmp/alice.pub
   systemctl start hop
   ```

2. 每个人清掉旧的指纹 `ssh-keygen -R '[hop.example.com]:17300'`，再核对新的指纹。
3. 每台机器用 `ssh hop invite` 生成新的接入命令，请对方执行。机器上原来装的不用先卸载。

主机密钥**泄露**了也要这样换掉。拿到它的人能冒充 hop，看到谁在连接哪台机器，但看不到登录后的内容，也登录不了机器。

## 通知

hop 可以在机器出问题时把通知发到手机上。默认不发，设置好才发。通知只有一份，发到同一个地方，要收的人都订阅它。

### 打开通知

用 [ntfy](https://ntfy.sh) 最省事：手机上装它的应用，不用注册。

1. 选一个 ntfy 服务器，用自己搭的，或者公共的 `https://ntfy.sh`。通知里有机器的名字和 hop 的网址，不想让第三方看到就用自己搭的。
2. 起一个别人猜不到的主题名，例如 `hop-` 加上这条命令的输出。知道主题名的人就能看到通知，**要像密码一样保管**：

   ```sh
   openssl rand -hex 8
   ```

3. 在手机的应用里订阅这个主题。用自己搭的服务器，订阅时填上它的网址。iPhone 要及时收到，自己搭的服务器还得在 ntfy 的配置里设 `upstream-base-url: "https://ntfy.sh"`，否则可能晚几个小时；经过 ntfy.sh 的只有一个编号，没有通知的内容。
4. 在 hop 的服务器上，用编辑器新建 `/etc/hop.env`，写入主题的完整网址。ntfy 服务器要令牌才能发送的，再加一行：

   ```
   HOP_NTFY_URL=https://ntfy.example.com/hop-0123456789abcdef
   HOP_NTFY_TOKEN=tk_…
   ```

   不要把它们写进 `hop.service` 或者启动命令，那里的内容服务器上的其他用户也能看到。

5. 让 hop 用上这个文件。第二条命令只在服务文件里没有这一行时才加，重启会让所有登录断开一次：

   ```sh
   chmod 600 /etc/hop.env
   grep -q '^EnvironmentFile=' /etc/systemd/system/hop.service || sed -i '/^ExecStart=/i EnvironmentFile=-/etc/hop.env' /etc/systemd/system/hop.service
   systemctl daemon-reload
   systemctl restart hop
   ```

6. 在自己的电脑上发一条测试，看手机收到没有：

   ```sh
   ssh hop notify test
   ```

   没有收到时，它会说明原因。网页右上角的菜单里也能发。

刚打开时，已经离线的机器会在大约 10 分钟后通知一次，不想再收到就把它们吊销，或者用 `ssh hop set 名字 --alert-after never` 关掉这一台的。

以后通知发不出去，网页顶上会有红字提醒，`ssh hop ls` 的末尾也会写。

### 通知哪些事，多久才通知

都写在 `/etc/hop.env` 里，改完执行 `systemctl restart hop`：

| 设置 | 默认 | 说明 |
|---|---|---|
| `HOP_OFFLINE_AFTER` | `10m` | 机器离线或登录服务没响应，满这么久才通知，如 `30m`、`1h` |
| `HOP_NOTIFY` | 除 `login` 外全部 | 通知哪些事，用逗号分开 |
| `HOP_WEBHOOK_URL` | 不发 | 把通知发到这个网址，可以和 ntfy 同时用 |

`HOP_NOTIFY` 里可以写：

| 写法 | 什么时候通知 |
|---|---|
| `offline` | 机器离线，或者登录服务没响应；恢复后再通知一次 |
| `pending` | 有新机器执行了接入命令，等管理员确认 |
| `host-key` | 机器的主机密钥和接入时不同 |
| `key-reused` | 有人在别处用一台机器的密钥连接 |
| `expiring` | 机器 3 天后到期。早上 9 点发，按服务器的时区 |
| `login` | 有人登录了机器。每次登录都发，默认不开 |

一台机器可以单独设置多久才通知，用 `ssh hop set vendor-a --alert-after 12h`，或者在网页上修改它的资料。每晚固定关机的机器适合设成 12 小时。`never` 是不通知，`default` 是改回默认。

### 转发给别的服务

设了 `HOP_WEBHOOK_URL`，hop 会把每条通知用 POST 发过去，内容是 JSON：

```json
{
  "kind": "offline",
  "title": "vendor-a 离线",
  "text": "从今天 14:50 起登录不了，已经 10 分钟。…",
  "machines": ["vendor-a"],
  "url": "https://hop.example.com/m/vendor-a",
  "at": "2026-12-22T15:00:00+08:00"
}
```

`kind` 是上面表里的一种，恢复时是 `recovered`，测试时是 `test`。对方回答 2xx 就算送到，否则过一会儿再发。

### hop 自己停了

这时发不出通知，经它登录的机器也都登录不了。用外部的监控定时访问 `https://hop.example.com/healthz`：正常时返回 200，数据库出问题时返回 503。

## 日常维护

### 加入 hop 能直接连到的机器

机器有公网地址，或者和 hop 在同一个内网，由 hop 去连它，不用在机器上执行接入命令。先在机器上设置，再加入。

**1. 让机器放过 hop 的地址。**经 hop 的登录，在机器看来都来自 hop 的服务器。一个人用错密钥试了几次，机器可能把这个地址挡住一阵，所有人都登录不了。在机器上用 root 执行 `ssh -V` 看版本，把下面的 `203.0.113.10` 换成 hop 服务器连它时用的地址：

- OpenSSH 9.8 或更新，加一个设置文件。同一个地址写两遍，因为有的系统上 sshd 看到的是后一种写法，只写前一种不起作用。更旧的 OpenSSH 没有这个限制，不用加：

  ```sh
  echo 'PerSourcePenaltyExemptList 203.0.113.10,::ffff:203.0.113.10' > /etc/ssh/sshd_config.d/hop.conf
  sshd -t && systemctl reload ssh
  ```

  AlmaLinux、Rocky Linux 等系统上，最后的 `ssh` 写成 `sshd`。

- 装了 fail2ban 的，在 `/etc/fail2ban/jail.local` 的 `[DEFAULT]` 下面设置 `ignoreip`，已经有这一行就把 hop 的地址加在后面，再执行 `systemctl reload fail2ban`：

  ```
  [DEFAULT]
  ignoreip = 127.0.0.1/8 ::1 203.0.113.10
  ```

**2. 加入。**在自己的电脑上，用平时登录它的办法取来主机公钥，直接交给 hop：

```sh
ssh root@cloud-1.example.com 'cat /etc/ssh/ssh_host_*_key.pub' | ssh hop add cloud-1 cloud-1.example.com --group 现场
```

登录端口不是 22 的，地址写成 `cloud-1.example.com:2222`。也可以在网页的“接入新机器”里选“能”，把第一条命令的输出粘贴进去。hop 会连一次，主机公钥一致才加入，然后给出补装公钥的命令。

**3. 可选：登录端口只对 hop 开放。**这样最安全，但 hop 停了就谁都登录不了，先留好另一条路，例如云服务商的网页终端。

加入之后：

- hop 每 5 分钟检查它一次，登录不了时每分钟一次。所以停了 sshd 或者断网，最多约 6 分钟才显示出来。
- 防火墙不让 hop 访问时，有的显示“离线”，有的显示“登录服务没响应”，看防火墙是不回答还是回答拒绝。两种都先检查有没有放行 hop 的地址。
- 换了地址用 `ssh hop set cloud-1 --address 新地址`。重装过系统的，主机公钥会变，要吊销后重新加入。
- **吊销和收回只管经过 hop 的登录。**机器上的公钥还在，能直接访问到它的人仍然可以登录，见 [机器上的公钥](#机器上的公钥)。

### 加人，开放机器

请对方按 [配置自己的电脑](your-computer.md) 生成密钥，把公钥文件（`.pub` 结尾）发给你。在自己的电脑上：

```sh
ssh hop person add bob --group 现场 < bob.pub
```

bob 是成员，只能登录“现场”这个分组里的机器，包括以后接入到这个分组的。把 hop 的主机密钥指纹一起告诉他。

- 开放单台机器用 `--machine vendor-a`。`--group` 和 `--machine` 都能写多次，都不写就先什么都登录不了，以后再开放。
- 要加的是管理员，就写 `--admin`。
- 以后再开放：`ssh hop grant bob --group 学校`。
- 收回：`ssh hop ungrant bob --group 现场`，全部收回用 `--all`。他在这些机器上的登录立刻断开。
- 改成管理员：`ssh hop person set bob --admin`。改回成员用 `--member`，后面可以接着写要开放的分组和机器。
- 移除：`ssh hop person rm bob`。他的登录立刻断开，打开的网页也会退出，不能再经过 hop 登录。
- 查看每个人是哪一种、能登录什么：`ssh hop person ls`。查看谁能登录一台机器：`ssh hop show vendor-a`。

机器的分组用 `ssh hop set vendor-a --group 现场` 修改。换分组会改变哪些成员能登录它，输出里会写明。

这些在网页的“人员”里也都能做，保存之前会写明他能登录哪些机器、多了哪些、少了哪些。

### 机器上的公钥

hop 管的是谁能**经过它**登录。机器认的是自己的 `authorized_keys`，hop 登录不了机器，改不了这个文件。所以上面的命令在需要时会再给出一条补装或删除公钥的命令，在自己的电脑上粘贴执行。命令找不到了，可以请对方在机器上重新执行一次安装脚本，效果一样。

- **收回授权、移除人之后，一定要把删除公钥的命令执行完**。公钥还在机器上的话，在能直接访问到机器的网络里，他仍然能登录。
- **想让一个人始终只能经过 hop 登录**，在机器的 `authorized_keys` 里，他那一行的最前面加上 `from="127.0.0.1"` 和一个空格。经 hop 来的登录，在机器看来都来自本机。hop 直接连的机器，引号里写 hop 服务器的地址。补装和修复都不会去掉它。
- **补装之前想核对公钥是不是本人的**，比对两个指纹，一样才对。第一条是 hop 给出的，第二条是对方发来的文件：

  ```sh
  ssh hop keys bob | ssh-keygen -lf -
  ssh-keygen -lf bob.pub
  ```

### 密钥丢了，没有人能用 `ssh hop` 时

还有别的管理员能用的话，不用登录服务器，请他执行 `ssh hop person add` 就行，名字写原来的，不用写分组和机器：原来是哪一种、开放了什么都不变。

没有别的管理员时，在自己的电脑上生成新的密钥，把公钥传到服务器：

```sh
scp ~/.ssh/id_ed25519.pub root@hop.example.com:/tmp/alice.pub
```

在服务器上加进去，名字写原来的。原来是成员的，加完仍然是成员；要多一个管理员，就写一个新名字：

```sh
runuser -u hop -- /usr/local/bin/hop person add alice --key-file /tmp/alice.pub
```

现在能用 `ssh hop` 了，但已经接入的机器上还没有这把公钥。输出里的补装命令要能登录机器才有用，所以改成请对方在每台机器上用 root 执行一次安装脚本，不带接入码，它会补上缺的公钥：

```sh
curl -fsSL https://hop.example.com/install.sh | bash
```

旧密钥可能被别人拿走了的话，要让它失效。不能移除自己，所以上面的 `person add` 改用一个新名字（如 `alice2`），再用新密钥移除旧的：`ssh hop person rm alice`。

### 日志

`journalctl -u hop`。公网上总有人扫描端口，日志里会有很多 `connection refused`，这是正常的。

## 相关文件

- `deploy/hop.service.example`、`deploy/Caddyfile.example`、`deploy/nginx.conf.example`：配置示例
- `hop help`、`hop serve -h`：服务器上的命令和全部参数，每个参数都可以用环境变量设置
- `cmd/hop/`：这些命令的代码
- [总 plan](../plans/2026-12-22-hop/index.md)：为什么这样设计
