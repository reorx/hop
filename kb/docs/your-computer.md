---
created: 2026-12-23
tags:
  - ssh
  - client
  - known-hosts
  - guide
---

# 配置自己的电脑

写给每个要用 hop 登录机器的人：第一次怎么设置，之后机器有变化时怎么办。每台电脑只要设置一次，新接入的机器不用再改配置。

需要的只有系统自带的 `ssh`，macOS 和 Linux 都有。文中的 `hop.example.com` 换成你们自己的域名，`vendor-a` 换成机器的名字。

## 第一次设置

### 1. 准备密钥

已经有 `~/.ssh/id_ed25519.pub` 就跳过。没有的话生成一把，建议设一个密码：

```sh
ssh-keygen -t ed25519
```

把 `~/.ssh/id_ed25519.pub` 发给 hop 的管理员，请他加上你，并给你开放要用的机器。只发 `.pub` 结尾的文件，另一个是私钥，不要给任何人。同时向他要 **hop 的主机密钥指纹**，形如 `SHA256:…`，第 3 步要用。

### 2. 写好 ssh 配置

把下面这段加到 `~/.ssh/config`，没有这个文件就新建一个：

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

密钥不在 `~/.ssh/id_ed25519` 的，改掉 `IdentityFile` 那一行，并在 `Host *.hop` 下面也加上同样的一行。

### 3. 核对 hop 的主机密钥

```sh
ssh hop
```

第一次连接会显示 hop 的指纹，问你要不要继续：

```
The authenticity of host '[hop.example.com]:17300 (203.0.113.10)' can't be established.
ED25519 key fingerprint is SHA256:Hb6t5ic9gLkAE7zGzzLysIxNbroZ8K8yWfgUkZNbyEE.
...
Are you sure you want to continue connecting (yes/no/[fingerprint])?
```

**把第 1 步拿到的指纹粘贴进去，按回车**，ssh 会替你比对，一样才继续。不一样就停下，告诉管理员：你连到的可能不是真的 hop。

通过之后会列出你能登录的机器，说明你已经能用 hop 了。

- 显示“还没有开放给你的机器”：你已经加入了，请管理员给你开放。
- 显示 `Permission denied (publickey)`：你的公钥还没有加上。

### 4. 取回机器的主机密钥

```sh
ssh hop known-hosts > ~/.ssh/known_hosts.hop
```

机器接入时，管理员已经核对过它的身份，hop 记下了它的主机密钥。取回来之后，第一次登录这些机器都不用再逐个确认。里面只有你能登录的机器，以后又开放了别的，再执行一次。

### 5. 登录

```sh
ssh vendor-a.hop
```

`scp`、`rsync`、`ssh -L` 都照常用，把主机名写成 `vendor-a.hop` 就行。

`ssh hop ls` 里“登录用户”不是 root 的机器，要写上用户名，例如 `ssh ubuntu@vendor-a.hop`。

提示 `Permission denied`，而别的机器能登录，说明这台机器上还没有你的公钥：它在开放给你之前就接入了。请管理员补装，命令在 `ssh hop grant` 的输出里，也在网页上这台机器的页面里；或者请能操作机器的人重新执行一次安装脚本。

### 6. 打开网页

```sh
ssh hop web
```

在浏览器里打开它输出的链接，就登录了。链接 5 分钟内有效，只能用一次，不要发给别人。

- 在 Mac 上可以一步打开：`open "$(ssh hop web)"`。Linux 桌面上把 `open` 换成 `xdg-open`。
- 要在手机上用，执行 `ssh hop web --qr`，用手机扫终端里的二维码。

之后 7 天内用过就不用再登录。直接打开网址显示登录页，或者提示链接已经失效，就再执行一次上面的命令。

## 机器重装或者换了主机密钥之后

登录时出现下面的警告，说明机器的主机密钥和接入时不同：

```
@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@
@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @
@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@
```

先问清楚机器是不是重装过。确实重装过，由管理员重新接入它：

```sh
ssh hop show vendor-a
ssh hop revoke vendor-a
ssh hop invite vendor-a
```

第一条显示它原来的登录用户、到期日、分组和备注，设过的要在 `invite` 时重新写上，写法见 `ssh hop help invite`。然后请对方在机器上执行得到的命令，再按提示核对、放行。按分组开放给成员的不用管；单独开放过这一台的，`revoke` 的输出里写着是谁，要用 `ssh hop grant` 再开放一次。

hop 直接连的机器（`show` 里有“地址”一行），第三条换成重新加入，不用在机器上执行命令：

```sh
ssh root@vendor-a.example.com 'cat /etc/ssh/ssh_host_*_key.pub' | ssh hop add vendor-a vendor-a.example.com
```

重新接入之后，**每个能登录它的人**都更新一次自己电脑上的记录：

```sh
ssh hop known-hosts > ~/.ssh/known_hosts.hop
ssh-keygen -R vendor-a.hop
```

第二条清掉你自己以前确认过的旧记录，显示 `not found` 就是本来没有，不用管。

机器没有重装过，主机密钥却变了，先不要登录：你连到的可能不是那台机器。

## 换电脑，或者再加一台电脑

在新电脑上从第 1 步做起，生成新的密钥，不要复制旧的私钥。把新的公钥发给管理员，请他用同一个名字再加一次，两把会同时有效。旧电脑丢了或不再使用，也告诉他：现在只能先移除你，再把还在用的公钥加回来，原来开放给你的机器也要重新开放。

## 登录不上时

| 看到的提示 | 意思 |
|---|---|
| `vendor-a is offline since …` | 机器关机、断网，或者访问不了 hop。恢复之后会自己连上 |
| `vendor-a is connected but its sshd is not responding` | 机器在线，它的登录服务停了，要请能接触到机器的人启动 sshd |
| `hop cannot reach vendor-a` | hop 刚才没能连上这台机器，可能是关机或断网。恢复之后再登录一次，hop 会马上重新连接 |
| `vendor-a can be reached but its sshd is not responding` | hop 能访问到这台机器，它的登录服务停了，或者防火墙拒绝了 hop，要请能接触到机器的人检查 |
| `vendor-a's sshd refused the connection: …` | 短时间内登录失败太多次，机器暂时拒绝所有登录，最长等 10 分钟 |
| `vendor-a is waiting for confirmation` | 对方执行了接入命令，还没有核对放行 |
| `vendor-x is not a known machine, or you have no access to it` | 名字写错了，或者没有开放给你。用 `ssh hop ls` 查看你能登录的机器，里面没有就请管理员开放 |
| `vendor-x is not a known machine` | 你是管理员，这台机器没有接入，或者名字写错了 |

`ssh hop show vendor-a` 会说明原因和下一步怎么做。

## 相关文档

- [部署和维护 hop](deploy.md)：给管理服务器的人
- `ssh hop help`：全部命令
