# 快速开始

从一台空服务器，到你和同事都能用 `ssh vendor-a.hop` 登录机器，一共六步：

| 步骤 | 谁做 | 在哪里做 |
|---|---|---|
| [1. 部署 hop](#1-部署-hop) | 管理员，只做一次 | 服务器 |
| [2. 设置自己的电脑](#2-设置自己的电脑) | 每个人，各做一次 | 自己的电脑 |
| [3. 接入机器](#3-接入机器) | 管理员，每台机器一次 | 自己的电脑，有的还要请人在机器上执行一条命令 |
| [4. 登录](#4-登录) | 每个人 | 自己的电脑 |
| [5. 打开网页](#5-打开网页) | 每个人 | 浏览器 |
| [6. 让同事也能登录](#6-让同事也能登录) | 管理员 | 自己的电脑，或者网页 |

**管理员**部署 hop、接入机器、决定谁能登录哪一台。**成员**只能登录开放给自己的机器。hop 已经有人部署好的，从第 2 步开始。

下面的 `hop.example.com` 换成你的域名，`vendor-a` 换成机器的名字。

## 1. 部署 hop

准备一台有公网地址的 Linux 服务器和一个域名，照着 [部署 hop](deploy/install.md) 做。

做完记下 **hop 的主机密钥指纹**，形如 `SHA256:…`。每个人第一次连接 hop 时都要核对它。

## 2. 设置自己的电脑

hop 靠你的 SSH 公钥认出你。部署时加进去的第一个人就是管理员；hop 是别人部署的，就把你的公钥文件（一般是 `~/.ssh/id_ed25519.pub`）发给管理员，请对方加上你。

把这段加到 `~/.ssh/config`，没有这个文件就新建一个：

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

然后连接一次：

```sh
ssh hop
```

ssh 会显示 hop 的指纹，问你要不要继续。**粘贴第 1 步记下的指纹，按回车**，它会替你比对，一样才继续：

```
ED25519 key fingerprint is SHA256:Hb6t5ic9gLkAE7zGzzLysIxNbroZ8K8yWfgUkZNbyEE.
Are you sure you want to continue connecting (yes/no/[fingerprint])?
```

看到“还没有机器”和怎么接入第一台的说明，或者机器的列表，就设置好了。看到别的，见 [设置自己的电脑](login/setup.md#3-核对-hop-的主机密钥)。

## 3. 接入机器

先看机器属于哪一种：

- **在机房或内网里，从外面连不进去**：请人在机器上执行一条命令，它会主动连到 hop。
- **有公网地址，或者和 hop 在同一个内网**：填一个地址，由 hop 去连它。

### 从外面连不进去的机器

给机器起个名字，生成接入命令：

```sh
ssh hop invite vendor-a
```

它会输出一条命令，24 小时内有效，只能用一次。把命令发给能操作那台机器的人，请对方用 root 执行。没有 root 权限也能执行，屏幕上会问要不要改用自己的用户接入：

```sh
curl -fsSL https://hop.example.com/install.sh | bash -s -- 7F3K-92QD
```

对方想先知道它会做什么，就把 [在机器上执行接入命令](machines/on-the-machine.md) 一起发过去。

执行完，机器的屏幕上会显示核对码，请对方发给你：

```
已经登记，这台机器在 hop 里叫 vendor-a，登录用户是 root。

核对码：K7QF-2MXA-9DTE-T4VN
```

填上核对码，放行：

```sh
ssh hop confirm vendor-a K7QF-2MXA-9DTE-T4VN
```

约 10 秒后，机器会自己连上。

> [!IMPORTANT]
> 核对码对不上，hop 不会放行。那说明执行命令的不是你要接入的那台机器，先问清楚。

### hop 能直接连到的机器

不用在机器上执行命令。用你平时登录它的办法取来主机公钥，交给 hop：

```sh
ssh root@cloud-1.example.com 'cat /etc/ssh/ssh_host_*_key.pub' | ssh hop add cloud-1 cloud-1.example.com
```

hop 会先连一次，主机公钥一致才加入。输出里还有两条命令，按顺序在自己的电脑上执行：先取回主机密钥，再执行最后那条**补装公钥的命令**。

这样的机器最好先设置一下，免得一个人登录失败连累别人，见 [加入 hop 能直接连到的机器](machines/direct.md)。

## 4. 登录

先取回机器的主机密钥，第一次登录就不会再问你是否信任它：

```sh
ssh hop known-hosts > ~/.ssh/known_hosts.hop
```

然后登录：

```sh
ssh vendor-a.hop
```

对方用自己的用户接入的，要写上用户名，例如 `ssh deploy@vendor-a.hop`。

`scp`、`rsync`、`ssh -L` 都照常用，主机名写 `vendor-a.hop`。

## 5. 打开网页

```sh
ssh hop web
```

在浏览器里打开它输出的链接就登录了。链接 5 分钟内有效，只能用一次，不要发给别人。

网页上能看到每台机器现在能不能登录、最近 7 天什么时候断过。接入机器、加人、开放机器，也都能在网页上做。

![hop 的网页：左边是机器列表，右边是一台机器的详情](images/web-light.png#gh-light-mode-only)
![hop 的网页：左边是机器列表，右边是一台机器的详情](images/web-dark.png#gh-dark-mode-only)

## 6. 让同事也能登录

请对方把公钥文件（`.pub` 结尾）发给你，存成 `bob.pub`。把 bob 加进来，同时开放一台机器：

```sh
ssh hop person add bob --machine vendor-a < bob.pub
```

输出里有一条**补装公钥的命令**，粘贴到你自己的电脑上执行。机器上有了 bob 的公钥，bob 才登录得了。

再把域名和第 1 步的指纹告诉 bob，请对方做第 2 步和第 4 步。

bob 是成员，只看得到开放给自己的机器。按分组开放、改成管理员、收回，见 [加人和开放机器](people/access.md)。

## 接下来

- **现在就备份一次**。hop 的主机密钥丢了，所有机器都要重新接入。见 [备份、恢复和换服务器](deploy/backup.md)。
- **打开通知**。机器登录不了满 10 分钟，手机上会收到一条。见 [设置通知](deploy/alerts.md)。
- **登录不上时**，照着看到的提示找原因。见 [登录不上时](login/troubleshooting.md)。
