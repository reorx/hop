# 备份、恢复和换服务器

给管服务器的人：备份什么、多久备份一次，服务器坏了或者要换的时候怎么恢复。

## 备份什么，什么时候备份

`hop backup` 会把要紧的两样放在一起：

- **主机密钥**，机器和人都靠它认出 hop，丢了没有办法补救，见 [主机密钥丢了会怎样](#主机密钥丢了会怎样)。它一直不变。
- **数据库**，记着有哪些机器、哪些人，和所有记录。

通知的设置不在里面，在 `/etc/hop.env`。换服务器时要自己带过去。

**部署好之后马上备份一次**。以后每次机器和人有变化，也都要备份：接入、加入和吊销机器，加人和移除人，开放和收回机器，改成管理员或成员；还有每次升级之前。

用旧的备份恢复，备份之后接入的机器要重新接入，之后移除的人、收回的机器会重新能登录。

## 备份一次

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

第二条命令应该列出 `hop.db`、`host_ed25519`、`host_ed25519.pub` 三个文件。

> [!CAUTION]
> 拿到这份备份的人能冒充 hop，请像私钥一样保管。

## 定时备份，加密后传到别处

手动备份容易忘。可以让服务器定时备份，并用 [age](https://age-encryption.org) 加密：服务器上只放公钥，备份被人拿到也打不开。它保护的是存放备份的地方，能用 root 登录服务器的人本来就能读到 hop 的数据。

### 1. 准备加密用的密钥

在自己的电脑上生成一对密钥，把公钥传到服务器：

```sh
age-keygen -pq=false -o hop-backup.key
age-keygen -y hop-backup.key > hop-backup.pub
scp hop-backup.pub root@hop.example.com:/etc/hop-backup.pub
```

- `hop-backup.key` 是私钥，**丢了备份就打不开**。另外存一份到密码管理器，不要和备份放在一起。
- `-pq=false` 生成传统格式的密钥，服务器上发行版自带的旧版 age 才认得。电脑上的 age 旧于 1.3 时，去掉这个参数。

### 2. 让服务器定时备份

在服务器上装 age，Debian 和 Ubuntu 是 `apt-get install -y age`。再用编辑器新建三个文件。

`/usr/local/sbin/hop-backup-encrypted`：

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

`/etc/systemd/system/hop-backup.timer`，每 6 小时一次：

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
chmod 755 /usr/local/sbin/hop-backup-encrypted
systemctl daemon-reload
systemctl enable --now hop-backup.timer
systemctl start hop-backup.service
ls -l /var/backups/hop-encrypted
```

最后一条应该列出一个 `.tar.age` 文件。服务器上保留 30 天。

### 3. 让另一台机器来取

只放在服务器上不算备份。最好是让另一台一直开着的机器来取，服务器上就不用放访问存储的凭据。

在**存放备份的机器**上，用 root 生成一把专用的密钥，显示公钥：

```sh
ssh-keygen -q -t ed25519 -N '' -C hop-backup -f /root/.ssh/hop-backup
cat /root/.ssh/hop-backup.pub
```

在 **hop 的服务器**上，用编辑器新建 `/usr/local/sbin/hop-backup-send`。它先说出最近一份备份的校验值和文件名，再送出内容：

```sh
#!/bin/sh
set -eu
file=$(ls /var/backups/hop-encrypted/*.tar.age | tail -n 1)
exec 3<"$file"
echo "$(sha256sum </proc/self/fd/3 | cut -c1-64) ${file##*/}"
exec cat /proc/self/fd/3
```

执行 `chmod 755 /usr/local/sbin/hop-backup-send`，再把刚才的公钥加到 `/root/.ssh/authorized_keys`，前面写上限制，这把密钥就只能取备份，不能登录：

```
restrict,command="/usr/local/sbin/hop-backup-send" ssh-ed25519 AAAA… hop-backup
```

回到**存放备份的机器**，用编辑器新建 `/usr/local/sbin/hop-backup-fetch`：

```sh
#!/bin/bash
set -euo pipefail
umask 077
out=/var/backups/hop-from-server
mkdir -p "$out"
trap 'rm -f "${out:?}/.part"' EXIT
ssh -i /root/.ssh/hop-backup -o IdentitiesOnly=yes -o BatchMode=yes root@hop.example.com | {
  read -r sum name
  [[ $name =~ ^[0-9]{8}-[0-9]{6}\.tar\.age$ ]]
  cat >"$out/.part"
  [ "$(sha256sum <"$out/.part")" = "$sum  -" ] # 对得上才算收完整了，只看 ssh 有没有报错不够
  [ -e "$out/$name" ] || mv "$out/.part" "$out/$name" # 取过的不再写一遍，文件的修改时间才看得出备份停了
}
```

先手动取一次。第一次连接会问你信不信任服务器，核对之后回答 `yes`：

```sh
chmod 755 /usr/local/sbin/hop-backup-fetch
ssh -i /root/.ssh/hop-backup -o IdentitiesOnly=yes root@hop.example.com | head -n 1
/usr/local/sbin/hop-backup-fetch
ls -l /var/backups/hop-from-server
```

列出了文件，就加上定时。用 `crontab -e` 加一行，在服务器备份之后半小时来取。没有这个命令的，先装上 `cron`：

```
15 1-23/6 * * * /usr/local/sbin/hop-backup-fetch
```

文件名是服务器备份的时间。**备份停了 hop 不会告诉你**，所以在这台机器上看最新一份的修改时间，超过 13 小时没有新的，就是连着两次没有取到，应该报警。把它接到你现有的监控上。旧的备份在这里不会自动删除。

### 4. 解密

恢复时，在自己的电脑上解密成 `hop-backup.tar`，再照下一节做：

```sh
age -d -i hop-backup.key 备份文件.tar.age > hop-backup.tar
```

- 新版 age 解密时会先显示一行 warning，说以后可能被量子计算机解开，不影响恢复。
- 恢复完，删掉电脑上解密出来的 `hop-backup.tar`，它是明文。

最好现在就试着解密一次，确认私钥和备份对得上。

## 恢复，或者换一台服务器

有备份就能在新服务器上恢复，机器不用重新接入，每个人的电脑也不用改。

1. 旧服务器还在运行的话，先停掉它，再做一次备份并取回。否则机器会继续连着旧的。在旧服务器上：

    ```sh
    systemctl disable --now hop
    ```

2. 把域名解析到新服务器。提前把解析的缓存时间（TTL）改短，机器能更快连过来。
3. 在自己的电脑上，照着 [编译，传到服务器](install.md#1-编译传到服务器) 把文件传到新服务器，另外传上备份：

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

5. 打开过通知的，把旧服务器的 `/etc/hop.env` 也放过来。加密的定时备份里已经带着它，见 [通知的设置](#通知的设置)。
6. 接着做 [部署 hop](install.md#3-启动-hop) 的第 3、4、5 步。机器会自己连过来，用 `ssh hop ls` 查看。
7. 有 [hop 直接连的机器](../machines/direct.md) 时，它们设置过放行的地址都要改成新服务器的。
8. 设置过定时备份的，在新服务器上再设置一次。

### 服务器没有换，只是数据坏了

先像上面第 3 步那样把 `hop-backup.tar` 传到服务器，再在服务器上：

```sh
systemctl stop hop
mv /var/lib/hop /var/lib/hop.broken
install -d -o hop -g hop -m 700 /var/lib/hop
tar xf /tmp/hop-backup.tar -C /var/lib/hop
chown -R hop:hop /var/lib/hop
rm /tmp/hop-backup.tar
systemctl start hop
```

用 `ssh hop ls` 确认机器都连回来了，再删掉 `/var/lib/hop.broken`，里面也有主机密钥。

### 通知的设置

加密的定时备份里带着 `hop.env`。解包到 `/var/lib/hop` 之后，在服务器上把它挪回原处，再启动 hop。没有这个文件时，这条命令什么都不做：

```sh
[ ! -f /var/lib/hop/hop.env ] || { mv /var/lib/hop/hop.env /etc/hop.env; chown root:root /etc/hop.env; chmod 600 /etc/hop.env; }
```

## 主机密钥丢了会怎样

每台机器都记着 hop 的主机密钥，只肯连接有这把密钥的 hop。它丢了又没有备份，**所有机器都要重新接入**，没有别的办法。所以 hop 找不到主机密钥时会拒绝启动，不会自己换一把新的。

真的丢了：

1. 像 [部署](install.md#1-编译传到服务器) 时那样，把第一个人的公钥传到服务器的 `/tmp/alice.pub`。然后在服务器上生成新的密钥，把这个人加进去：

    ```sh
    systemctl stop hop
    mv /var/lib/hop /var/lib/hop.lost
    install -d -o hop -g hop -m 700 /var/lib/hop
    runuser -u hop -- /usr/local/bin/hop init
    runuser -u hop -- /usr/local/bin/hop person add alice --key-file /tmp/alice.pub
    systemctl start hop
    ```

2. 每个人清掉旧的指纹 `ssh-keygen -R '[hop.example.com]:17300'`，再核对新的指纹。
3. 每台机器用 `ssh hop invite` 生成新的接入命令，请对方执行。机器上原来装的不用先卸载。hop 直接连的机器，重新加入一次。

主机密钥**泄露**了也要这样换掉。拿到它的人能冒充 hop，看到谁在连接哪台机器，但看不到登录后的内容，也登录不了机器。
