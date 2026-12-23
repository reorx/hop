# 部署 hop

给管服务器的人：从一台空的 Linux 服务器开始，到 `ssh hop` 能用、网页能打开。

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

## 1. 编译，传到服务器

在自己的电脑上，取来 hop 的源码，编译：

```sh
git clone https://github.com/reorx/hop.git
cd hop
make dist GO=go
```

看一下服务器是哪一种：

```sh
ssh root@hop.example.com uname -m
```

显示 `x86_64` 就用 `dist/hop-linux-amd64`，显示 `aarch64` 就把下面的 `amd64` 换成 `arm64`：

```sh
scp dist/hop-linux-amd64 root@hop.example.com:/tmp/hop
scp deploy/hop.service.example deploy/Caddyfile.example root@hop.example.com:/tmp/
scp ~/.ssh/id_ed25519.pub root@hop.example.com:/tmp/alice.pub
```

最后一个文件是第一个管理员的**公钥**，文件名以 `.pub` 结尾。还没有的话，先用 `ssh-keygen -t ed25519` 生成。

## 2. 安装程序，生成数据

在服务器上：

```sh
install -m 755 /tmp/hop /usr/local/bin/hop
useradd --system --user-group --home-dir /var/lib/hop --shell /usr/sbin/nologin hop
install -d -o hop -g hop -m 700 /var/lib/hop
runuser -u hop -- /usr/local/bin/hop init
runuser -u hop -- /usr/local/bin/hop person add alice --key-file /tmp/alice.pub
```

`hop init` 会显示主机密钥指纹，形如 `SHA256:…`。**记下来，发给每个要使用的人**，第一次连接时要核对。

- 用 `install` 而不是 `mv`：开着 SELinux 的系统上，从 `/tmp` 移过去的程序会被拦住，启动不了。
- 数据必须属于 `hop` 这个账号，所以后两条用 `runuser` 执行。直接用 root 执行，服务会读不了自己的数据。
- 在服务器上加的人是**管理员**，能登录所有机器，也能接入、吊销机器和增减人员，只加完全信任的人。以后加人不用再登录服务器，也可以只开放一部分机器，见 [加人和开放机器](../people/access.md)。

hop 显示的时间和机器的到期日，都按服务器的时区。需要的话先改好：

```sh
timedatectl set-timezone Asia/Shanghai
```

## 3. 启动 hop

在服务器上，把两处域名改成自己的，再启动：

```sh
install -m 644 /tmp/hop.service.example /etc/systemd/system/hop.service
sed -i 's/hop\.example\.com/hop.example.com/g' /etc/systemd/system/hop.service
systemctl daemon-reload
systemctl enable --now hop
systemctl status hop --no-pager
```

`sed` 那条命令里，**后一个** `hop.example.com` 换成你的域名。最后一条命令应该显示 `active (running)`。没有的话看日志：`journalctl -u hop -n 50`。

## 4. 反向代理和防火墙

hop 的 HTTP 只监听本机的 7300 端口，HTTPS 由前面的反向代理提供。把**整个域名**都转给 hop，不要只转某几个地址，也不能放在某个路径下面，否则网页打不开。

### 用 Caddy

证书会自动申请和续期。Debian 和 Ubuntu 上：

```sh
apt-get update
apt-get install -y caddy
sed 's/hop\.example\.com/hop.example.com/g' /tmp/Caddyfile.example > /etc/caddy/Caddyfile
systemctl restart caddy
```

这里的 `sed` 也一样，后一个 `hop.example.com` 换成你的域名。

> [!WARNING]
> 上面的命令会覆盖 Caddy 原来的配置。这台服务器上已经有别的网站时，不要用它们，用下面的。

已经有别的网站时，在原来的配置后面加上 hop 这一段，再让 Caddy 重新读取配置：

```sh
cp -p /etc/caddy/Caddyfile /etc/caddy/Caddyfile.before-hop
sed 's/hop\.example\.com/hop.example.com/g' /tmp/Caddyfile.example >> /etc/caddy/Caddyfile
systemctl reload caddy
```

用 `reload`，不要 `restart`：配置有错时 `reload` 会失败，Caddy 继续按原来的配置运行，别的网站不受影响。失败了看 `journalctl -u caddy -n 20`，改好后再执行一次，或者用 `Caddyfile.before-hop` 换回去。

### 用 nginx

适合已经在用它、有现成证书的服务器，参考源码里的 `deploy/nginx.conf.example`。开着 SELinux 的系统还要允许 nginx 连接 hop：

```sh
setsebool -P httpd_can_network_connect 1
```

### 防火墙

服务器开着防火墙的话，放行端口。用 ufw 的（Ubuntu 常见）：

```sh
ufw allow 80,443,17300/tcp
```

用 firewalld 的（AlmaLinux、Rocky Linux 常见）：

```sh
firewall-cmd --permanent --add-port=80/tcp --add-port=443/tcp --add-port=17300/tcp
firewall-cmd --reload
```

## 5. 检查

在自己的电脑上：

```sh
curl https://hop.example.com/healthz
ssh-keyscan -t ed25519 -p 17300 hop.example.com | ssh-keygen -lf -
```

- 第一条显示 `"status":"ok"` 和版本号，说明 HTTPS 通了。
- 第二条显示的指纹和 `hop init` 给出的一样，说明 SSH 端口也通了。

不对的话：

- 第一条失败：Caddy 刚启动时，申请证书要几秒到一分钟，先等一会儿再试。还不行就在服务器上看 `journalctl -u caddy -n 50`，常见原因是域名还没解析过来，或者 80 端口没有放行，证书申请不下来。
- 第二条没有输出：17300 端口没有放行，检查安全组和防火墙。

## 接下来

1. **马上 [备份](backup.md) 一次**。hop 的主机密钥丢了，所有机器都要重新接入。
2. [设置自己的电脑](../login/setup.md)，执行 `ssh hop`，看到“还没有机器”，它会说明怎么接入第一台。
3. 执行 `ssh hop web`，在浏览器里打开它给出的链接，看到 hop 的页面，说明网页也通了。
4. 想在机器出问题时收到通知，[设置通知](alerts.md)。
