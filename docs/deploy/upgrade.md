# 升级、回退和卸载

给管服务器的人：怎么升级、出了问题怎么退回去，不用了怎么卸载干净。

## 升级

升级会让所有登录断开一次，机器约 10 秒后自己连回来，不用重新接入。打开着的网页会显示连不上，恢复后自己变回来，不用重新登录。

1. [备份一次](backup.md#备份一次)，并取回自己的电脑。
2. 在自己的电脑上，更新源码后重新编译，传到服务器（arm64 的服务器换成 `arm64`）：

    ```sh
    cd hop
    git pull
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

### 从早期的版本升级

- 从人不分管理员和成员的版本升级上来的，**原有的人都变成管理员**，能做的事和以前一样。逐个看一遍，把不该管理所有机器的人改成成员，同时开放要用的机器，在这些机器上正在进行的登录不会断。在网页的“人员”里点“改权限”，或者：

    ```sh
    ssh hop person ls
    ssh hop person set bob --member --group 现场 --machine vendor-a
    ```

- 从没有通知的版本升级上来的，想用的话 [打开它](alerts.md)。不打开就和以前一样。
- 从只能用 root 接入机器的版本升级上来的，已经接入的机器什么都不用做。这次升级改了数据的格式，要退回去就得 [连同升级前的备份一起换回](#hop-启动不了)。旧版本不认识用普通用户接入的机器，退回之后它们都登录不了，直到再次升级、重新接入。

## 回退到旧版本

在服务器上，换回升级时留下的程序：

```sh
install -m 755 /usr/local/bin/hop.old /usr/local/bin/hop
systemctl restart hop
sleep 3
systemctl status hop --no-pager
```

显示 `active (running)` 就完成了。显示别的，就是启动不了，照下面做。

### hop 启动不了

日志（`journalctl -u hop -n 20`）里说数据库是更新版本的 hop 写的，说明那次升级改过数据的格式，要连同升级前的备份一起换回。升级之后接入或加入的机器、加的人，都要重新做一次。

```sh
systemctl stop hop
mv /var/lib/hop /var/lib/hop.new
install -d -o hop -g hop -m 700 /var/lib/hop
cp /var/backups/hop/$(ls /var/backups/hop | tail -n 1)/* /var/lib/hop/
chown -R hop:hop /var/lib/hop
systemctl start hop
```

这里用的是最近一份备份，确认它是升级之前做的。

> [!CAUTION]
> 换回不分管理员和成员的版本，所有人又都能登录和管理所有机器。有人不该这样，就先不要回退，或者回退后马上移除：`ssh hop person rm 名字`。

## 卸载

卸载会删掉主机密钥，以后重装，所有机器都要重新接入。还想保留的话，先 [备份一次](backup.md#备份一次) 并取回。

1. 在接入过的每台机器上，用接入时的那个用户执行卸载，用错了它会说明该用谁。先做这一步，域名和 hop 还在，命令才能用：

    ```sh
    curl -fsSL https://hop.example.com/install.sh | bash -s -- --uninstall
    ```

    hop 直接连的机器没有装东西，只要删掉 `authorized_keys` 里最后写着 `hop:人名` 的行，见 [删除公钥](../people/keys.md#删除公钥)。

2. 在服务器上：

    ```sh
    systemctl disable --now hop
    rm /etc/systemd/system/hop.service
    systemctl daemon-reload
    userdel hop
    rm -rf /usr/local/bin/hop /usr/local/bin/hop.old /var/lib/hop /var/backups/hop /etc/hop.env
    ```

    恢复或者回退过的，`/var/lib` 里还有改了名的旧数据，例如 `hop.broken`、`hop.new`、`hop.lost`，里面有主机密钥，也要删掉。

3. 设置过 [定时备份](backup.md#定时备份加密后传到别处) 的，再删掉它。`/var/backups/hop-encrypted` 里还要保留的备份先取走：

    ```sh
    systemctl disable --now hop-backup.timer
    rm /etc/systemd/system/hop-backup.service /etc/systemd/system/hop-backup.timer
    systemctl daemon-reload
    rm -rf /usr/local/sbin/hop-backup-encrypted /usr/local/sbin/hop-backup-send /etc/hop-backup.pub /var/backups/hop-encrypted
    ```

    让另一台机器来取的，还要去掉 `/root/.ssh/authorized_keys` 里写着 `hop-backup-send` 的那一行，和那台机器上的定时任务。

4. 从反向代理的配置里去掉 hop 那一段，让它重新读取配置（Caddy 是 `systemctl reload caddy`），再收回防火墙和安全组里的 17300 端口。
5. 每个人从自己电脑的 `~/.ssh/config` 里删掉 `Host hop` 和 `Host *.hop` 两段。
