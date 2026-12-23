# 设置自己的电脑

给每个要登录机器的人：在自己的电脑上设置一次，以后用 `ssh 名字.hop` 就能登录，接入了新机器也不用再改。

只需要系统自带的 `ssh`，macOS 和 Linux 都有。文中的 `hop.example.com` 换成你们的域名，`vendor-a` 换成机器的名字。

## 1. 准备密钥

已经有 `~/.ssh/id_ed25519.pub` 就跳过。没有的话生成一把，建议设一个密码：

```sh
ssh-keygen -t ed25519
```

把 `~/.ssh/id_ed25519.pub` 发给 hop 的管理员，请对方加上你，并开放你要用的机器。**只发 `.pub` 结尾的文件**，另一个是私钥，不要给任何人。

同时向管理员要 **hop 的主机密钥指纹**，形如 `SHA256:…`，第 3 步要用。

## 2. 写好 ssh 配置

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

- 第一段让 `ssh hop` 连到 hop，第二段让所有 `名字.hop` 都经过它。以后接入新机器，不用再加。
- 密钥不在 `~/.ssh/id_ed25519` 的，改掉 `IdentityFile` 那一行，并在 `Host *.hop` 下面也加上同样的一行。
- 文件里已经有 `Host *` 的，把这两段放在它前面。ssh 以先读到的为准。

## 3. 核对 hop 的主机密钥

```sh
ssh hop
```

第一次连接会显示 hop 的指纹，问你要不要继续：

```
The authenticity of host '[hop.example.com]:17300 ([203.0.113.10]:17300)' can't be established.
ED25519 key fingerprint is SHA256:Hb6t5ic9gLkAE7zGzzLysIxNbroZ8K8yWfgUkZNbyEE.
…
Are you sure you want to continue connecting (yes/no/[fingerprint])?
```

**把第 1 步拿到的指纹粘贴进去，按回车**，ssh 会替你比对，一样才继续。

> [!WARNING]
> 它不继续，又问一遍 `Please type 'yes', 'no' or the fingerprint`，说明指纹对不上。回答 `no`，告诉管理员：你连到的可能不是真的 hop。

通过之后，看到什么就是什么情况：

| 看到 | 说明 |
|---|---|
| 机器的列表 | 设置好了，这些就是你能登录的机器 |
| “还没有机器” | 设置好了，你是管理员，可以 [接入第一台](../machines/enroll.md) |
| “还没有开放给你的机器” | 你已经加入了，请管理员给你开放 |
| `Permission denied (publickey)` | 你的公钥还没有加上，见 [登录不上时](troubleshooting.md#执行-ssh-hop-提示-permission-denied-publickey) |

## 4. 取回机器的主机密钥

```sh
ssh hop known-hosts > ~/.ssh/known_hosts.hop
```

机器接入时，管理员已经核对过它的身份，hop 记下了它的主机密钥。取回来之后，第一次登录这些机器，就不会再问你信不信任它。

里面只有你现在能登录的机器。以后又开放了别的，再执行一次。

现在可以 [登录](connect.md) 了：

```sh
ssh vendor-a.hop
```

## 换电脑，或者再加一台

在新电脑上从第 1 步做起，**生成新的密钥，不要复制旧的私钥**。把新的公钥发给管理员，请对方 [用同一个名字再加一次](../people/access.md#给一个人再加一把公钥)，两把公钥会同时有效。

已经接入的机器上还没有这把新公钥，管理员补装之后才能用新电脑登录。

## 密钥丢了，或者旧电脑不用了

告诉管理员，旧的公钥要作废。现在不能只删掉一个人的其中一把公钥，要先移除你，再把还在用的公钥加回来，原来开放给你的机器也要重新开放。

你就是管理员，并且没有别的管理员，见 [管理员的密钥丢了](../people/keys.md#管理员的密钥丢了)。
