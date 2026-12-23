# 登录不上时

给登录不上的人：照着看到的提示，查它是什么意思、谁能解决、怎么做。

hop 知道原因时，会在 ssh 的输出里用一句英文说明，像这样：

```
channel 0: open failed: connect failed: vendor-a is offline since 2026-12-23 14:50
stdio forwarding failed
Connection closed by UNKNOWN port 65535
```

要看的是第一行 `connect failed:` 后面的那一句。后面几行是 ssh 自己加的，每台电脑不完全一样，不用管。

> [!TIP]
> 提示里有机器的名字和时间。在这个网站上搜索时**去掉这两样**，例如搜 `is offline since`，整句粘贴是搜不到的。

不知道从哪里查起，就执行这一条，它会用中文说明原因和下一步怎么做：

```sh
ssh hop show vendor-a
```

## 连 hop 就失败

先看 `ssh hop` 能不能用。它也不行，问题就出在你的电脑和 hop 之间，和机器没有关系。

### 执行 `ssh hop` 提示 `Permission denied (publickey)`

hop 不认得你用的这把公钥。

- 还没有请管理员加上你：把 `~/.ssh/id_ed25519.pub` 发给管理员，见 [设置自己的电脑](setup.md#1-准备密钥)。
- 已经加过：看看 `~/.ssh/config` 里 `Host hop` 下面的 `IdentityFile`，是不是发给管理员的那一把。执行 `ssh-keygen -lf ~/.ssh/id_ed25519.pub`，把指纹发给管理员核对。
- 换了电脑：新电脑上的公钥也要加，见 [换电脑，或者再加一台](setup.md#换电脑或者再加一台)。
- 以前一直能用：你可能被移除了，问管理员。

### 提示 `Could not resolve hostname hop`

ssh 没有用上配置。看看 `~/.ssh/config` 里有没有 [那两段](setup.md#2-写好-ssh-配置)，`Host hop` 有没有写错。提示里是 `vendor-a.hop` 的，检查 `Host *.hop` 那一段；是你们的域名的，检查 `HostName` 那一行和这台电脑的网络。

### 提示 `Connection refused` 或 `Operation timed out`，后面是 17300 端口

连不上 hop 的服务器。先换一个网络试试：有的公司网络不许访问 17300 端口。换了也不行，就是 hop 停了或者服务器有问题，告诉管理员。

### 连 hop 时提示 `Host key verification failed`

第一次连接时，没有通过 [核对指纹](setup.md#3-核对-hop-的主机密钥) 这一步。粘贴指纹之后，ssh 又问一遍 `Please type 'yes', 'no' or the fingerprint`，就是对不上。向管理员再要一次指纹；还是对不上，你连到的可能不是真的 hop，不要继续。

同时有 `REMOTE HOST IDENTIFICATION HAS CHANGED!`，并且提到的是 17300 端口，说明 hop 的主机密钥变了。这很少见，只有 [hop 的主机密钥丢了](../deploy/backup.md#主机密钥丢了会怎样) 才会这样。先问管理员，得到确认和新的指纹之后，再清掉旧的重新连接：

```sh
ssh-keygen -R '[hop.example.com]:17300'
```

## hop 说明了为什么连不到机器

`ssh hop` 能用，登录某一台机器时失败，`connect failed:` 后面是下面的某一句。

### `vendor-a is offline since 2026-12-23 14:50`

机器从这个时间起就没有连着 hop：可能关机了、断网了，或者它访问不了 hop。时间按 hop 服务器的时区。

- **谁能解决**：能接触到机器的人。
- **怎么做**：机器恢复之后会自己连上，不用重新接入，过一会儿再登录就行。机器开着却一直离线，请对方在机器上 [检查](../machines/on-the-machine.md#检查哪里有问题)。
- **机器重启过，却没有自己连上**：个别机器设不了开机自启，要有人在机器上启动一次。`ssh hop show vendor-a` 里会说“或者重启过”，管理员看到的还有要执行的命令，见 [机器重启之后](../machines/on-the-machine.md#机器重启之后)。

### `hop cannot reach vendor-a`

这台机器由 hop 去连，刚才没有连上：可能关机了、断网了，或者防火墙不让 hop 访问。

- **谁能解决**：能接触到机器的人。
- **怎么做**：恢复之后再登录一次，hop 会马上重新连接。机器开着却连不上，请管理员看 [防火墙和地址](../machines/direct.md#加入之后)。

### `vendor-a is connected but its sshd is not responding`

机器连着 hop，但它的登录服务 sshd 停了，或者没有回应。

- **谁能解决**：能接触到机器的人。
- **怎么做**：在机器上启动 sshd。Debian 和 Ubuntu 上是 `systemctl restart ssh`，AlmaLinux、Rocky Linux 上是 `systemctl restart sshd`。

### `vendor-a can be reached but its sshd is not responding`

hop 能访问到这台机器，但它的 sshd 停了，或者防火墙拒绝了 hop。

- **谁能解决**：能接触到机器的人。
- **怎么做**：看 sshd 是否在运行，再看防火墙有没有放行 hop 服务器的地址。

### `vendor-a's sshd refused the connection: Not allowed at this time`

机器拒绝了这次连接，冒号后面是它自己的原话。最常见的就是 `Not allowed at this time`：短时间内登录失败太多次，机器暂时拒绝所有经 hop 的登录，不只是你。

- **谁能解决**：不用谁处理，最长 10 分钟后自动恢复。
- **怎么做**：等一会儿再登录，不要反复重试。经常这样，请管理员看 [暂时拒绝登录反复出现](../machines/status.md#暂时拒绝登录反复出现)。

### `vendor-a did not answer in time`

hop 请机器接通这次登录，10 秒内没有等到回答。多半是机器的网络刚断，或者它太忙。

- **谁能解决**：先自己再试一次。
- **怎么做**：过半分钟再登录。机器真的断了，提示会变成 `is offline since`。

### `vendor-a is not a known machine, or you have no access to it`

你是成员，名字写错了，或者这台机器没有开放给你。hop 不会告诉你是哪一种。

- **谁能解决**：管理员。
- **怎么做**：执行 `ssh hop ls` 看你能登录哪些机器。里面没有，就请管理员 [开放给你](../people/access.md)。

### `vendor-a is not a known machine`

你是管理员，这台机器没有接入，或者名字写错了。

- **谁能解决**：你自己。
- **怎么做**：执行 `ssh hop ls --all` 核对名字。还没有接入，就 [接入它](../machines/enroll.md)。

### `vendor-a has not been enrolled yet`

接入命令已经生成，还没有人在机器上执行。

- **谁能解决**：能操作那台机器的人。
- **怎么做**：请对方执行。命令找不到了、过期了，由管理员 [重新生成](../machines/enroll.md#命令找不到了过期了发错了)。

### `vendor-a is waiting for confirmation`

对方执行了接入命令，还没有核对放行。

- **谁能解决**：管理员。
- **怎么做**：向对方要核对码，[核对后放行](../machines/enroll.md#3-核对放行)。

### `vendor-a has been revoked`

机器被吊销，或者到期了，不能再登录。

- **谁能解决**：管理员。
- **怎么做**：还要用它，就 [用同一个名字重新接入](../machines/manage.md#用同一个名字重新接入)。

### `only port 22 is available, use ssh -L for other ports`

命令或者配置里给机器写了别的端口，例如 `ssh -p 2222 vendor-a.hop`。经 hop 只能连到机器的登录服务，这里的端口总是 22，机器上的 sshd 实际用哪个端口都一样。

- **谁能解决**：你自己。
- **怎么做**：去掉 `-p` 或者配置里的 `Port`。要访问机器上的其他端口，用 [`ssh -L`](connect.md#访问机器上的其他端口)。

### `hop is restarting, try again in a moment`

hop 正在重启，一般是在升级。

- **谁能解决**：不用谁处理。
- **怎么做**：等十几秒再登录。

### `try again in a moment`

你的权限刚刚改过，这次登录正好赶在中间。

- **谁能解决**：不用谁处理。
- **怎么做**：再登录一次。

### `you are no longer allowed to use hop`

你已经被移除，不能再经过 hop 登录任何机器。

- **谁能解决**：管理员。
- **怎么做**：还要用，请管理员重新加上你。

### `hop has an internal error, see its log`

hop 自己出错了。

- **谁能解决**：管 hop 服务器的人。
- **怎么做**：把时间告诉对方，请对方在服务器上看 [日志](../reference/settings.md#日志)。

## 连到了机器，但登录不进去

没有上面的提示，说明 hop 已经接通，是机器没有让你进去。

### 登录机器时提示 `Permission denied (publickey)`

像这样，前面是机器的名字：

```
root@vendor-a.hop: Permission denied (publickey).
```

- 别的机器能登录，只有这一台不行：机器上还没有你的公钥。它在开放给你之前就接入了，要 [补装一次](../people/keys.md#补装公钥)。请管理员执行，或者请能操作机器的人 [修复](../machines/on-the-machine.md#修复)。
- 登录用户不对：执行 `ssh hop show vendor-a` 看“登录用户”，不是 root 就要 [写上用户名](connect.md#登录用户不是-root-的机器)。

### 提示 `The authenticity of host 'vendor-a.hop (…)' can't be established`

不是出错。你的电脑还没有这台机器的主机密钥，所以问你信不信任它。先回答 `no`，取回主机密钥，再登录就不问了：

```sh
ssh hop known-hosts > ~/.ssh/known_hosts.hop
```

### 登录机器时提示 `REMOTE HOST IDENTIFICATION HAS CHANGED!`

机器的主机密钥和接入时不同，它可能重装过系统，也可能有人在冒充它。先不要登录，见 [机器重装，或者换了主机密钥](connect.md#机器重装或者换了主机密钥)。

## 网页打不开，或者看不到想看的

### 这个登录链接已经失效

![登录链接失效时的页面，写着重新取得链接的命令](../images/link-expired-light.png#gh-light-mode-only)
![登录链接失效时的页面，写着重新取得链接的命令](../images/link-expired-dark.png#gh-dark-mode-only)

链接只能用一次，5 分钟内有效。再执行一次 `ssh hop web`，打开新的链接。

### 登录已失效，请重新登录

超过 7 天没有使用，或者在别处退出了所有浏览器，也可能是你被移除了。执行 `ssh hop web` 重新登录。

### 连不上 hop，正在重试

页面上还是断开之前的内容，可能已经变了。hop 重启、你的电脑断网时会这样，恢复后页面自己更新，不用刷新。一直不恢复，看看 `ssh hop` 能不能用。

### 还没有开放给你的机器

你已经加入 hop，但管理员还没有给你开放机器。开放之后会自动出现在这里。`ssh hop` 说的是同一句话。

### 没有叫 vendor-a 的机器，或者没有开放给你

你是成员，打开了一台没有开放给你的机器，或者网址里的名字写错了。要登录它，请管理员开放。

### 这个页面只有管理员能打开

人员、记录和接入新机器，只有管理员能用。你是成员，点“看我能登录的机器”回到自己的机器。
