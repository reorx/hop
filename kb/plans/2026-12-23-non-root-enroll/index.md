---
created: 2026-12-23
tags:
  - hop
  - enroll
  - install-script
  - systemd
---

# 没有 root 权限也能接入机器

**状态**：用户 2026-12-23 已确认，当天做完 [实施步骤](#实施步骤) 的第 1 到 3 步，结果见 [验收结果](#验收结果)。第 4 步升级线上的 hop、第 5 步推送，动手之前都要再问用户。

## PRD

### 背景

用户用一个没有 root 权限的用户登录机器，执行接入命令，被拒绝了：“要用 root 执行”。这样一来，拿不到 root 的机器就没法接入，限制太硬。

hop 本身不需要 root。只有接入命令执行的那个脚本要，因为它把连接做成了系统服务：新建一个专用账号，往系统目录里写文件，注册服务。这些都是为了开机自启和隔离，不是连接本身要的。hop 能直接连到的机器，现在就可以用普通用户加入（`--user deploy`），全程不需要 root；这次改的是从外面连不进去、要在机器上执行命令的那一种。

用户的决定：先保证像 FRP 那样，任何用户直接运行就能接入；注册成系统服务是在这之上的加分项，不能因为注册不了服务，就不让普通用户接入。

### 目标

- 能登录某台机器的人，不管有没有 root 权限，执行一条命令就能把它接入 hop，以后以这个用户登录。前提是机器允许这个用户用公钥登录，见 [接不进来的情况](#接不进来的情况)。
- 能设成开机自启的就设好；设不了的照样能用，并且让双方都知道机器重启后要做什么。
- 用 root 接入的办法、已经接入的机器，都和现在一样。

### 功能与交互

#### 和用 root 接入的关系

用户的理解是：选了非 root 用户，生成的命令就按新的来，底层还是同一个运行。方案就是这样做的：

| | 用 root 执行（和现在一样） | 用普通用户执行（新） |
|---|---|---|
| 命令 | `curl … \| bash -s -- 接入码` | 同一条 |
| 连接 | 系统自带的 `ssh` 主动连到 hop | 同一种连接，不装别的程序 |
| 核对、放行、登录 | 对方发来核对码，对上了才放行 | 一样 |
| 由谁运行连接 | 专用账号 `hop-dial` | 执行命令的用户自己，不新建账号 |
| 东西放在哪 | 系统目录 | 这个用户自己的家目录 |
| 开机自启 | 系统服务 | 能设就设，见 [机器重启之后](#机器重启之后) |
| 以后以谁登录 | 生成命令时选的用户 | 执行命令的用户 |

只有一处和“生成的命令按新的来”不同：**命令本身不变样**，变的是网页和说明里写的“用谁执行”。脚本看执行它的人有没有 root 权限，自己决定怎么装。这样同一条命令交给谁执行都对：选了 `deploy` 的命令，拿到 root 的人也能执行，装成系统服务，和现在一样；也不用先弄清对方有没有 root，再决定发哪一种命令。

#### 生成接入命令

还是在“登录这台机器用哪个用户”里填，或者在命令行里写 `--user deploy`。填了 root 以外的用户，说明就跟着变：

| 现在 | 改成 |
|---|---|
| ![填了 deploy，说明仍然是“在机器上用 root 执行”](mockups/choose-user-before.png) | ![说明变成“在机器上用 deploy 执行，不需要 root 权限”](mockups/choose-user-after.png) |

不填还是 root。这时页面上多一句“对方没有 root 权限也能执行，屏幕上会问要不要改用自己的用户接入。”（[图](mockups/command-root-after.png)）

#### 在机器上执行

普通用户直接粘贴执行，几秒后显示：

```
做了这些：
- 把连接程序和这台机器的密钥放在了 /home/deploy/.config/hop
- 给用户 deploy 加上了登录公钥：alice、bob
- 启动了连接，以后开机会自己启动（deploy 自己的服务 hop-dial）

已经登记，这台机器在 hop 里叫 vendor-a，登录用户是 deploy。

核对码：K7QF-2MXA-9DTE-T4VN

把核对码发给给你命令的人。确认后会自动连上，不用再操作。
```

接入之前先把条件都查清楚，查不过就什么都不改，接入码也不会用掉：能不能连上 hop、机器的登录服务在哪个端口、这个用户能不能用公钥登录。最后一条是真的试着登录一次：临时加一把只能回一句话的公钥，试完马上删掉。

退出登录之后，连接不会断。

#### 命令是给 root 的，却由普通用户执行

不知道对方没有 root、或者自己忘了加 `sudo`，都会遇到。先问一句：

```
这条命令是让对方以 root 登录这台机器的，但现在执行它的是 deploy。

  1  用 deploy 接入：对方以后以 deploy 登录，不需要 root 权限
  2  先不接入：有 root 权限的话，把命令里的 bash 换成 sudo bash 再执行

输入 1 或 2：
```

- 选 1，继续接入，登录用户从 root 改成 deploy。对方核对时，页面上会写明这一点。
- 选 2，或者直接按 Ctrl-C，什么都没改，同一条命令还能用。
- 没有终端可以问，例如写在脚本里执行时，按 2 处理，并说明怎么办：请对方生成命令时把登录用户填成 deploy。

反过来，生成命令时选了普通用户，例如 `deploy`：

- 由 root 执行：能接入，和现在一样装成系统服务，以 `deploy` 登录。[没有 systemd 的机器](#没有-systemd-的机器) 除外。
- 由另一个普通用户执行：不问，直接说明要用 `deploy` 执行。生成命令的人已经选定了，不能由机器这边改掉。

#### 核对和登录

核对的办法不变。普通用户接入的机器，页面上多一句“这台机器是用 deploy 接入的，放行后以 **deploy** 登录，不能以 root 登录。”（[图](mockups/pending-after.png)）

放行后照旧登录，写上用户名：`ssh deploy@vendor-a.hop`。

#### 机器重启之后

接入时按顺序试，用第一个能用的：

1. **用户服务**：systemd 替这个用户在开机时启动，不需要 root。
2. **定时任务**：开机时启动；中途停掉了，5 分钟内重新启动。
3. **都不行**：照样接入，现在就能用。屏幕上最后多一段：

   ```
   注意：这台机器设不了开机自启。机器重启后，要用 deploy 登录上来执行一次：

     ~/.config/hop/dial
   ```

第 3 种情况，管理员这边也看得到：机器的资料里有一行“开机自启：没有”；离线时，页面、`ssh hop show` 和通知都会说明它可能是重启过，请能操作机器的人执行哪条命令。这时管理员没法经 hop 登录上去，只能请人在机器上启动：

| 现在 | 改成 |
|---|---|
| ![现在的离线说明：恢复之后会自己连上](mockups/offline-before.png) | ![先给出重启后要执行的命令，再给出查原因的命令](mockups/offline-after.png) |

`~/.config/hop/dial` 就是一直保持连接的那个程序。不带参数是在后台运行，退出登录也不会停；已经在运行，它就说一声，不会再开一个。加 `--foreground` 是在前台运行，给容器或别的进程管理工具用。

#### 检查、修复、卸载

命令和现在一样，用接入时的那个用户执行，都不需要 root：

- **检查**：一步一步说明哪里正常、哪里有问题。连接程序没有在运行、开机自启没设上，都会说出来，并给出要执行的命令。
- **修复**：把程序、开机自启和登录公钥恢复成该有的样子。原来设不了开机自启、现在能设了，也会补上，hop 里显示的跟着变。
- **卸载**：只删除自己装的东西，机器回到接入前的样子。

换成别的用户执行，会说明这台机器是谁接入的、该用谁执行。

#### 接不进来的情况

每一种都说明原因，不改动机器，也不用掉接入码：

| 情况 | 屏幕上说什么 |
|---|---|
| 机器的 sshd 不让这个用户用公钥登录 | 查得到原因就说原因，例如“sshd 不允许用公钥登录（PubkeyAuthentication no）”；查不到就给出 sshd 的原话。这要机器的管理员改设置，hop 绕不过去 |
| 找不到机器的登录服务 | 请机器的管理员启动 sshd |
| 连不上 hop | 和现在一样，写明域名和端口 |
| 家目录写不了 | 写明是哪个目录 |
| root 已经用这个用户接入过 | 说明先要用 root 卸载，再用这个用户接入。两边一起管同一份登录公钥，会互相删掉对方加的 |
| 几台机器共用一个家目录，已经接入了另一台 | 写明是哪一台。只能接入其中一台 |
| 用户名或家目录的路径里有空格、中文这样的字符 | 写明能用哪些字符。路径这一条是开发时发现的，用户 2026-12-23 看过后定为限制，不支持 |

用了公钥之后还要再输密码或验证码的机器，可以接入，只提醒一句：经 hop 登录时也要输。

#### 没有 systemd 的机器

现在会被拒绝。以后用 root 执行也能接入：做法和普通用户一样，放在 root 的家目录里，用定时任务启动，没有定时任务就直接运行。命令是给 `deploy` 的，就说明要用 `deploy` 执行，因为这种做法只能以执行它的那个用户登录。

### 不做的事

- 没有 root 权限时，不能以 root 登录，也不能登录成这台机器上的别的用户。
- 不另外做一个像 `frpc` 那样的客户端程序。系统自带的 `ssh` 就是那个单独运行的程序，不用下载，也不用跟着 hop 升级。
- 不支持 macOS 和 Windows 的机器，和现在一样。
- 接入后不能换登录用户，要换就吊销后重新接入，和现在一样。
- 不替人执行 `sudo`。
- 不把已经用 root 接入的机器自动改成普通用户的装法。

### 验收标准

1. 在 Debian 12、Ubuntu 24.04、AlmaLinux 9、AlmaLinux 8 上，没有 `sudo` 权限的用户执行接入命令，核对后 30 秒内能以这个用户登录。
2. 退出登录后连接还在。重启机器，没有人登录过，2 分钟内又能登录。用户服务和定时任务两种都这样。
3. 两种开机自启都被禁止时也能接入，退出登录后连接还在。机器屏幕、`ssh hop show`、网页、离线的通知都写明重启后要做什么，照着做就能恢复。
4. 命令是给 root 的，由普通用户执行：选 1 就接入，登录用户变成他，核对的页面上看得到；选 2、按 Ctrl-C、没有终端，机器没有任何变化，同一条命令还能用。
5. 命令是给另一个用户的，或者属于“接不进来的情况”里的任何一种：说明原因，机器没有任何变化，同一条命令还能用。
6. 普通用户接入的机器，检查、修复、卸载都不需要 root。经 hop 登录进来执行也可以。卸载后机器和接入前完全一样。
7. 在 systemd 的机器上用 root 执行，和现在完全一样；已经接入的机器在 hop 升级后不用做任何事。
8. 在没有 systemd 的机器上用 root 执行，能接入，能登录。
9. 网页、命令行和通知里的文字和 [文字对照](#文字对照) 一致；文档站对应的页面都更新了。

## Tech Design

### 方案

服务端只加一件事：登记时机器可以报告“只能以哪个用户登录”和“怎么开机启动”。其余都在 `install.sh` 里：没有 root（或者没有 systemd）时，走一条新的路，把东西装在执行者的家目录。连接用的 `ssh` 命令仍然由 `install.Dial` 一处生成，两条路共用。

动手前在一次性虚拟机里验证过，原型是 [`poc/enroll-as-user.sh`](poc/enroll-as-user.sh)，配今天的 hop 就能用：

| 验证了什么 | 结果 |
|---|---|
| 没有 `sudo` 的用户用用户服务接入，重启后没有人登录 | 四个系统都自己连回来：Debian 12、Ubuntu 24.04、AlmaLinux 9 重启后 4–10 秒；AlmaLinux 8 是模拟的，45 秒 |
| 改用定时任务 | Debian 12、Ubuntu 24.04、AlmaLinux 9 重启后 7–9 秒 |
| 两种都被禁止，直接在后台运行 | Debian 12、AlmaLinux 9 都能接入，退出登录后还连着。Debian 12 上重启过，手动执行一次就恢复 |
| 用 `sudo -u` 切过去的用户，没有登录会话（Ubuntu 24.04） | 能设用户服务 |
| 看不到 systemd，登录端口不是 22（AlmaLinux 9，SELinux 设成只警告） | 能接入 |
| 经 hop 登录着，重启这条连接 | 几秒后能重新登录 |
| 公钥之外还要密码的 sshd | 试登录能认出来：公钥被接受了，还要别的 |

| 决策 | 理由 | 否决的备选 |
|---|---|---|
| 同一个脚本、同一条命令，看执行者决定怎么装 | 命令交给谁执行都对，文档只有一种命令 | 给普通用户另一条命令或另一个参数：生成时就得知道对方有没有 root，发错了要重来 |
| 连接由执行者自己运行，不新建账号 | 建账号要 root。专用账号的作用是隔离，而这里能动连接的只有这个用户自己 | 请机器的 root 先建好账号：又回到要 root |
| 只有一个保持连接的程序，三种启动方式都运行它 | 只有一份逻辑要测；手动运行、容器、别的进程管理工具也能用 | 用户服务直接运行 `ssh`，定时任务另写一个循环：两套行为，还是没有给人手动运行的东西 |
| 用户服务 → 定时任务 → 直接运行 | 用户服务断了马上重启；定时任务到处都有，但最多要等 5 分钟；都没有也不拒绝 | 只支持其中一种：没装 polkit 的 Debian 设不了用户服务，Debian 的云镜像又没有 cron |
| 命令是给 root 的，由普通用户执行时问一句 | 忘了加 `sudo` 时，悄悄接成了普通用户，要到核对时才发现，只能作废重来 | 直接按执行者接入：少按一个键，错了要重来；直接拒绝：没有 root 的人还得回头要一条新命令 |
| 登录用户只有是 root 时，才能由机器这边改成执行者 | root 是默认值，多半没有人特意选过；别的用户是生成命令的人特意选的 | 都能改：选择就没有意义了 |
| 用一把临时公钥真的登录一次 | 普通用户读不到 sshd 的完整设置（AlmaLinux 上连配置文件都读不了），试一次最准 | 只检查能读到的设置：漏掉的情况要等放行后才发现登录不了 |
| hop 记下机器怎么开机启动 | 不记的话，对不能自启的机器，页面和通知仍然会说“恢复之后会自己连上”，这是错的 | 只在机器屏幕上提醒：管理员看不到 |
| 没有 systemd 时，root 也走这条路 | 和“不能因为注册不了服务就不让接入”是同一个道理，几乎不用多写代码 | 继续拒绝 |

### 数据变动

- `machines` 加一列，迁移只加这一条：

  ```sql
  -- How the connection comes back when the machine starts, if the login user has set
  -- it up in the home directory. NULL if root has installed a system service.
  ALTER TABLE machines ADD COLUMN startup TEXT CHECK (startup IN ('service', 'cron', 'manual'));
  ```

  已有的机器都是 `NULL`，意思正好对：都是 root 装的系统服务，或者是直连的。加了迁移，升级后就不能只换回旧程序，要连同升级前的备份一起换回，这是现有的规则。
- 普通用户接入时，`machines.login_user` 可能从 `root` 改成执行者，和用掉接入码在同一个事务里。
- 事件 `enrolled` 的 `detail` 多出 `user`、`startup`；登录用户被改过的，再加 `instead_of: "root"`。用 root 接入的不多出任何字段。
- 机器上，都属于执行者，目录 700、文件 600，`dial` 是 700：

  ```
  ~/.config/hop/
    id_ed25519       这台机器连接 hop 用的密钥
    known_hosts      hop 的主机密钥
    state            安装记录：名字、用户、接入码的指纹、机器 ID、主机名、怎么启动、linger 是不是脚本开的、新建过什么
    dial             保持连接的程序
    lock, pid, log   正在运行的那一个；log 只有最近一次连接的错误
  ~/.config/systemd/user/hop-dial.service    用户服务，只在用它启动时有
  crontab 里两行，都含有 /.config/hop/dial     只在用定时任务启动时有
  ~/.ssh/authorized_keys                     加上能登录的人的公钥，行尾是 hop:人名，和现在一样
  ```

### 接口变动

#### 登记协议

`enroll@hop` 的标准输入里，新的三行都可以没有；用 root 装系统服务时不发，协议和现在一样：

| 行 | 意思 |
|---|---|
| `user deploy` | 只能以这个用户登录。要通过 `ops` 的 `checkUser` |
| `startup service` | `service`、`cron` 或 `manual`。和 `user` 必须一起出现，否则算格式错误（退出码 2） |
| `instead-of root` | 机器这边的人同意把登录用户从 root 换成 `user`。值只能是 `root` |

hop 的回答：

| 情况 | 结果 |
|---|---|
| 没有 `user` 行 | 和现在一样 |
| `user` 就是邀请里的登录用户 | 和现在一样，退出码 0 |
| 邀请里是 root，有 `instead-of root` | 登录用户改成 `user`，退出码 0 |
| 其他 | 退出码 **6**，标准输出是 `name` 和 `user`（邀请里的那个）两行。接入码没有用掉 |
| 同一把密钥已经登记过 | 和现在一样，返回同样的结果，不再比较用户 |

`keys` 命令的标准输入以前不读，现在可以有一行 `startup …`：这台机器的 `startup` 不是 `NULL` 而且不一样，就更新它。修复之后靠这个让 hop 知道。

#### Go

- `ops.EnrollRequest`、`store.Enrollment` 加 `User`、`Startup`、`InsteadOf string`；`store.Machine` 加 `Startup string`。
- `store.OtherUserError{Name, User string}`：接入码是给另一个用户的。`sshd` 把它变成退出码 6。
- `ops.Ops.LoginKeys(ctx, key, startup string)`，`sshd.Enroller` 跟着变。
- `ops.Machine.ScriptUser() string`：检查、修复、卸载要用谁执行。`Startup` 为空是 `root`，否则是 `LoginUser`。

#### 在机器上执行的命令

接入、修复、`--check`、`--uninstall` 的写法都不变，不加参数。新的程序：

```
~/.config/hop/dial                在后台运行，说明已经启动，或者原来就在运行
~/.config/hop/dial --foreground   在前台运行，给 systemd、cron、容器用
```

#### `--json` 和 webhook

机器的 `system` 里多出 `startup`，值同上；用 root 接入的没有这个字段。webhook 的字段不变，`offline` 的文字对不能自启的机器有变化。

#### 文字对照

例子里的登录用户都是 `deploy`；没有列出的不变：

| 在哪里 | 现在 | 改成 |
|---|---|---|
| “接入新机器”上方的条件 | 机器要能访问外网，系统是带 systemd 的 Linux。 | 机器要能访问外网，系统是 Linux。 |
| “登录这台机器用哪个用户”的说明 | 一般是 root。对方的机器禁止 root 登录时，填一个能登录的用户 | 一般是 root。对方没有 root 权限，或者机器禁止 root 登录时，填对方平时登录用的用户 |
| 生成命令后，命令上方，登录用户不是 root 时 | 在机器上用 root 执行 | 在机器上用 deploy 执行，不需要 root 权限 |
| 同一处，登录用户是 root 时，下面多一句 | | 对方没有 root 权限也能执行，屏幕上会问要不要改用自己的用户接入。 |
| “连同说明一起复制”的第一句，登录用户不是 root 时 | 请在要接入的机器上，用 root 执行下面这条命令： | 请用 deploy 登录要接入的机器，执行下面这条命令，不需要 root 权限： |
| 同一处，登录用户是 root 时，最后多一句 | | 没有 root 权限的话，用你自己的用户执行也行，按屏幕上的提示选。 |
| 核对的页面，普通用户接入的多一句；`ssh hop show` 也有 | | 这台机器是用 deploy 接入的，放行后以 deploy 登录，不能以 root 登录。 |
| 离线和一直没连上时，检查命令的上方，普通用户接入的 | 在机器上用 root 执行 | 在机器上用 deploy 执行 |
| 离线的说明，不能自启的 | 可能是关机、断网，或者机器访问不了 hop。恢复之后会自己连上，不用重新接入。机器开着却一直离线，用下面的命令查原因： | 见 [图](mockups/offline-after.png)。`ssh hop show` 说同样的话，两条命令各占一行 |
| 资料，不能自启的多一行 | | 开机自启　没有，重启后要有人在机器上启动一次 |
| 还没有机器时的第 2 步，网页和 `ssh hop ls` 都有 | 请能操作那台机器的人用 root 执行，再把屏幕上的核对码发给你。 | 请能操作那台机器的人执行，再把屏幕上的核对码发给你。 |
| `ssh hop invite` 的第一句，登录用户不是 root 时 | 请对方在机器上用 root 执行这条命令，24 小时内有效，只能用一次： | 请对方在机器上用 deploy 执行这条命令，不需要 root 权限。24 小时内有效，只能用一次： |
| 同一处，登录用户是 root 时，命令下面多一句 | | 对方没有 root 权限也能执行，屏幕上会问要不要改用自己的用户接入。 |
| `ssh hop help` 里 `--user` 的说明 | 登录这台机器用哪个用户，默认 root。机器禁止 root 登录时用 | 登录这台机器用哪个用户，默认 root。没有 root 权限，或者机器禁止 root 登录时用 |
| 同一处，`invite` 的说明 | 对方在机器上用 root 执行后，把屏幕上的核对码发给你。 | 对方在机器上执行后，把屏幕上的核对码发给你。 |
| 记录，普通用户接入的 | 机器执行了接入命令，等你确认 | 机器用 deploy 执行了接入命令，等你确认 |
| 离线的通知，不能自启的 | 机器开着却一直离线，点开看怎么检查。 | 它设不了开机自启，重启过的话要有人在机器上启动一次，点开看怎么做。 |
| 成员看到的离线说明，不能自启的 | 可能是关机或断网，恢复后会自动连上。 | 可能是关机、断网，或者重启过。 |

### 风险与待定

- **推送和上线都要用户同意**，动手之前各再问一次。推送就会公开；升级线上的 hop，正在用的登录都会断开，机器约 10 秒后自己连回来，之后可以重新登录。
- **机器的规矩要机器的主人说了算**。普通用户也能接入之后，有人可能没跟机器的管理员打招呼就接了进来。hop 这边仍然要管理员核对才放行；文档里写明先征得机器主人的同意。
- **机器的 hop 密钥放在家目录里**，能登录这个用户的人都读得到。拿到它最多冒充这台机器连到 hop，看不到别人登录的内容，主机密钥对不上时 ssh 会警告。用 root 接入、以 root 登录的机器，现在也是这样。写进 `docs/reference/security.md`。
- **家目录在开机时还没有挂载**（网络盘，或者登录时才解密的），用户服务起不来，要等这个用户登录一次。没有单独处理，`--check` 能看出程序没有在运行。
- **退出登录就结束用户所有程序的机器**（logind 的 `KillUserProcesses=yes`），直接在后台运行的连接会被一起结束。用户服务不受影响，定时任务 5 分钟内会重新启动。两种都没有时，脚本读出这个设置并说明：连接只在你登录着的时候有。Debian 12、Ubuntu 24.04、AlmaLinux 9 默认都不结束。
- **定时任务每 5 分钟会在系统日志里留一行**。
- **比 AlmaLinux 8 更老的系统没有试过**，原来就不在支持范围内。CentOS 7 没有用户服务，应该会落到定时任务。

> 以上是用户确认过的决定，实现时要偏离先问用户；用户不在场就选最保守的做法继续，交付时第一条汇报。以下是实现细节，可以按实际调整，改的地方写一句原因。

### 现状

- `internal/install/install.sh`（901 行，Go 模板，全部内容在一对花括号里）。`enroll`、`repair`、`check`、`uninstall` 开头都是 `need_root` 和 `need_systemd`，不满足就退出。装的是 `/etc/hop/`、账号 `hop-dial`、`/etc/systemd/system/hop-dial.service`。
- 用哪个用户登录，要等 hop 回答了接入码才知道，所以 `can_log_in` 在用掉接入码之后才检查；登录不了，就请对方执行 `ssh hop refuse` 再重新邀请。
- `sshd_settings` 靠 `sshd -T`，不是 root 时它只会说 `no hostkeys available`。`find_sshd`、`host_keys`、`can_log_in`、`locate_keys`、`check_penalties` 都依赖它。
- 登录公钥由 `sync_keys` 维护，`set_keys` 用 `runuser` 以登录用户的身份执行它。
- `internal/sshd/enroll.go` 的 `parseReport` 只认 `hostname`、`os`、`arch`、`host-key`，多一行就算格式错误。退出码 0 到 5 已用。`enrollAtMost` 是每个来源每分钟 10 次。
- `internal/store/machines.go` 的 `Enroll` 在一个事务里核对接入码、写入机器的资料、记下事件。
- 写着“用 root 执行”的地方：`internal/cli/act.go`、`commands.go`、`look.go`，`internal/httpd/actions.go` 的 `letter`，`views/detail.html`（两处）、`console.html`、`forms.html`。
- 虚拟机测试在 `internal/e2e/install_test.go`、`vm_test.go`，由 `scripts/install-linux.sh` 运行。`TestVMFailuresLeaveNothing` 里“not root”和“no systemd”两项，现在要求拒绝。

### 逻辑变动

**服务端**

- `internal/store`：加迁移、`Machine.Startup`、`OtherUserError`；`Enroll` 按接口变动里的表比较和改写登录用户，都在原来的事务里；加一个更新 `startup` 的方法。
- `internal/ops`：`Enroll` 用 `checkUser` 检查报告里的用户，检查 `startup` 和 `instead-of` 的值；`LoginKeys` 更新 `startup`；加 `ScriptUser`。`checkUser` 上方的注释说“脚本以 root 运行”，跟着改。
- `internal/sshd/enroll.go`：`parseReport` 认识新的三行；`keys` 读标准输入，空的也可以；退出码 6 和它的标准输出。

**文字**：按 [文字对照](#文字对照) 改 `internal/text`、`internal/cli`、`internal/httpd`、`internal/notify`。同一句话在几处出现的，放进 `internal/text`。普通用户接入的判断一律用 `Machine.Startup`，不要用“登录用户不是 root”：用 root 执行 `--user ubuntu` 的命令，登录用户也不是 root，但检查仍然要用 root。改完用 `mise exec -- go test ./internal/cli -update` 重新生成 golden 文件和命令页。

**`internal/install/install.sh`**

- 开头判断装在哪里：root 而且有 systemd，和现在一样；否则装在家目录。去掉 `need_root` 和 `need_systemd`。`dir`、`key`、`known_hosts`、`state` 等变量按这个设；家目录从 `getent passwd` 取，不用 `HOME`，`su` 过来时它可能是别人的。
- 装在家目录时：
  - **程序**：要有 `ssh`、`ssh-keygen`、`ssh-keyscan`、`timeout`、`flock`、`setsid`、`getent`、`sha256sum`。不要求 `sshd` 命令在 `PATH` 里，也不要求 `useradd`、`runuser`。临时目录用 `mktemp -d`，写不了 `/run`。
  - **用户名**：不合 `ops` 的 `checkUser` 的，例如域用户 `deploy@example.com`，登记之前就说明 hop 不支持这样的用户名，不改动机器。
  - **找 sshd**：依次试 `SSH_CONNECTION` 里的端口、22、`ss -ltnH` 列出的其他端口，先试 `127.0.0.1`。能回 `SSH-` 开头的，还要通过下面的试登录才算数：别的程序也可能带 SSH 服务，例如代码托管。
  - **主机公钥**：`ssh-keyscan` 从选中的端口取，sshd 实际出示什么就登记什么。
  - **试登录**：生成一把临时密钥，在 `authorized_keys` 末尾加一行 `restrict,command="echo …"`，用 `-o LogLevel=VERBOSE` 登录一次，再删掉这一行；脚本中途退出也要删掉。输出里有 `partial success`，说明公钥被接受了，还要别的验证，算通过，提醒一句。
  - **说明登录不了的原因**：试登录失败后，用 `sshd -T -h 临时密钥` 读设置，不需要 root；配置文件读得到（Debian、Ubuntu）就能用现有的 `can_log_in` 找出原因，读不到（AlmaLinux 是 600）就给出 sshd 的原话。
  - **选启动方式**，并且真的设一次，确认能用：
    - 用户服务：`/run/systemd/system` 存在，`loginctl --no-ask-password enable-linger 用户名` 成功。一定要写用户名，不写时 systemd 取的是登录会话的主人，`su` 过来时会是别人。之后设 `XDG_RUNTIME_DIR=/run/user/UID`，最多等 5 秒，到 `systemctl --user show-environment` 成功。
    - 定时任务：有 `crontab` 命令，cron 在运行，写得进去（`cron.allow`、`cron.deny` 可能不许）。
    - 之后的登记没有成功，`undo` 要把 linger 和 crontab 恢复原样。
  - **登记**：报告里加 `user` 和 `startup`。退出码 6，而且邀请里是 root：从 `/dev/tty` 问，选 1 就加上 `instead-of root` 再登记一次；没有终端按 2 处理。脚本的标准输入已经关掉，只能从 `/dev/tty` 读；空行、别的输入重新问，最多三次。选 2 和按 Ctrl-C，都要先恢复原样再退出。
  - **冲突**：`state` 里的机器 ID 不是这一台，拒绝，写明 `state` 里的主机名。`/etc/hop` 存在，而自己的 `authorized_keys` 里有 `hop:` 结尾的行，说明 root 用这个用户接入过，拒绝。反过来，root 接入时发现登录用户的家目录里有 `state`，也拒绝。
  - **登录公钥**：直接调用 `sync_keys`，不经过 `runuser`。
- `dial` 由脚本生成，`ssh` 命令用同一个 `{{.Dial}}`：
  - 先比较 `/etc/machine-id` 和接入时记下的，不一样就退出。共用家目录时，别的机器上的用户服务也会启动它，不拦住就会以错误的主机连上 hop。
  - `flock` 拿不到锁，说明已经在运行。拿到之后把自己的 PID 写进 `pid`。
  - 循环：运行 `ssh`，错误写进 `log`（每次覆盖），断开后等 10 秒。`ssh` 和 `sleep` 都要关掉锁的文件描述符，否则 `dial` 被结束后锁还占着。收到 `TERM`、`INT`、`HUP` 时，先结束 `ssh` 再退出，否则会留下一条没人管的连接。
  - 不带参数时，用 `setsid` 启动自己的 `--foreground`，确认拿到了锁再说已经启动。
- 用户服务运行 `%h/.config/hop/dial --foreground`，`Restart=always`、`RestartSec=10`、`StartLimitIntervalSec=0`、`WantedBy=default.target`。定时任务是 `@reboot` 和 `*/5 * * * *` 两行，输出丢掉。
- **重启连接**：这次登录可能就是经它进来的，和现在一样推迟 2 秒，等脚本结束。用户服务用 `systemd-run --user --on-active=2`；另外两种用 `setsid` 起一个小任务，结束 `pid` 里的进程，再启动新的。
- **检查**：`check_service` 换成看锁有没有被占、开机自启在不在，连不上的原因从 `log` 里取，判断的办法和现在读系统日志的一样。只读，所以不做试登录，改为检查家目录、`.ssh`、`authorized_keys` 的属主和权限，再比较公钥名单。
- **卸载**：先删公钥、crontab 的两行和文件，最后才停掉连接，因为这次登录可能会断。linger 只在 `state` 记着是脚本开的、而且没有别的用户服务要用时才关。新建的 `.ssh`、`.config` 等目录，空了才删。
- root 执行检查、修复、卸载，而 `/etc/hop` 不存在：找各个用户家目录里的 `state`，说明是谁接入的。普通用户执行，自己没有接入过而 `/etc/hop` 存在：说明要用 root 执行。
- 开头的说明和 `usage` 写清两种装法。

**文档**：`docs/machines/enroll.md`、`docs/machines/on-the-machine.md`（两种装法各装了什么、重启后手动启动、容器里怎么用、先征得机器主人同意）、`docs/machines/status.md`、`docs/login/troubleshooting.md`、`docs/quick-start.md`、`docs/deploy/upgrade.md`（卸载那一步要用接入时的用户）、`docs/reference/json.md`、`docs/reference/security.md`、`docs/index.md` 和 `README.md` 里写了 systemd 的那几句。网页的文字变了的截图用 `make docs-shots` 重拍，至少有 `new`。`AGENTS.md` 里 `internal/install` 的说明补上两种装法。

### 实施步骤

第 1、2 步改的文件不重叠，登记协议以上面的表为准，可以同时做。第 2 步只有“问要用哪个用户接入”和报告怎么启动要等第 1 步的登记协议，其余的今天的 hop 就够用。每一步自己验证自己的结果：脚本要在真的机器上跑过才算写完，所以虚拟机测试和脚本放在同一步。

- [x] **1. 服务端和文字**：先是登记协议（`internal/store`、`internal/ops`、`internal/sshd`），单独提交；再是文字（`internal/text`、`internal/cli`、`internal/httpd`、`internal/notify`），和 `docs/reference/commands.md`、`docs/reference/json.md`。先写测试
- [x] **2. 脚本和虚拟机测试**：`internal/install`、`internal/e2e/install_test.go`、`vm_test.go`、`scripts/install-linux.sh`。先在一台 Debian 12 虚拟机上走通接入、检查、修复、卸载，再让四个系统全过，加上重启
- [x] **3. 文档、截图，照着做一遍**：`docs/` 的其余页面、`README.md`、`AGENTS.md`。在全新的虚拟机上照着“在机器上执行接入命令”那一页，用普通用户做一遍；再对照验收标准逐条给出结果
- [ ] **4. 升级线上的 hop**：准备好之后，动手之前再问用户一次。升级前备份，升级后请用户用一台没有 root 权限的机器走一遍
- [ ] **5. 推送**：动手之前另外问用户。推送就会公开，文档站跟着更新。最好在用户用自己的机器试过之后，发现的问题可以先改好

### 测试与验证

| 验收标准 | 怎么验 |
|---|---|
| 1、2、6 | 新的虚拟机测试，在四个系统上用没有 `sudo` 的用户经真正的 ssh 登录后执行：接入、核对、登录、检查、修复（含经 hop 登录进来执行）、卸载，前后用 `snapshot` 比较。它现在不看 `/var/lib` 的下级目录，要加上 linger 的目录 |
| 2 | `--slow` 里加重启：用户服务、定时任务各一台，重启后不登录，等它自己连上 |
| 3 | 用 polkit 规则禁止自己开 linger，用 `cron.deny` 禁止定时任务，各种组合都接入一次；`hop` 的 `startup` 和屏幕上说的一致；重启后手动执行 `dial`。页面、命令行、通知的文字用 golden 文件和网页测试 |
| 4 | 用 `ssh -tt` 执行，分别输入 1、2、空行、Ctrl-C；再不带终端执行一次。之后用 `snapshot` 比较，并确认同一条命令还能用 |
| 5 | 在 `TestVMFailuresLeaveNothing` 里加：给别的用户的命令、`PubkeyAuthentication no`、`AllowUsers` 不含他、公钥文件不在家目录、家目录写不了、root 已经用他接入过、机器 ID 不同。接受公钥但还要密码的，要能接入 |
| 7 | 现有的虚拟机测试全部通过，只改“not root”和“no systemd”两项的预期；渲染出来的系统服务文件和改之前逐字节相同 |
| 8 | 把 `/run/systemd` 盖住，用 root 接入、登录、卸载，沿用“no systemd”那一项的做法 |
| 9 | golden 文件、`make docs`，网页在浏览器里各看一遍 |

服务端的单元测试另外覆盖：报告的每一种组合（缺 `user` 或 `startup`、值不认识、重复）；接入码在每一种拒绝之后仍然可用；两台机器同时用同一个接入码；旧脚本的报告和现在的结果一样；旧数据库升级后 `startup` 是空的。

`dial` 不需要虚拟机也能测一部分：把 `ssh` 换成假的，检查同时只有一个在运行、结束时 `ssh` 一起结束、机器 ID 不同时退出。

### 验收结果

2026-12-23，全部在一次性虚拟机里。“照文档”是把命令从 `docs/` 的 Markdown 里取出来，在全新的虚拟机上从部署 hop 做到从机器上卸载，屏幕上的输出和页面逐行比较；“虚拟机测试”是 `scripts/install-linux.sh`。

| 验收标准 | 结果 | 怎么验的 |
|---|---|---|
| 1. 四个系统上普通用户能接入 | 通过，放行后 9–12 秒能登录 | 四个系统的虚拟机测试；照文档在 Debian 12 上又做了一遍，约 10 秒 |
| 2. 退出登录还在，重启后自己连回来 | 通过，6–35 秒 | 用户服务：Debian 12、Ubuntu 24.04、AlmaLinux 9；定时任务：Debian 12、AlmaLinux 9。`--slow` 在 Debian 12 和 AlmaLinux 9 上都跑过，含断网 |
| 3. 设不了开机自启也能接入，四处写明怎么办 | 通过，执行 `dial` 后 1–2 秒恢复 | 没有 polkit 和 cron 的 Debian 12，照文档：机器屏幕、`ssh hop show`、网页、发到自己起的接收程序的通知。请管理员打开 linger 再修复，下次重启就自己连回来。照文档在没有 systemd 和 cron 的容器里也接入过，重建容器后用 `dial --foreground` 3 秒连回来 |
| 4. 命令是给 root 的，由普通用户执行 | 通过 | 四个系统的虚拟机测试；照文档：选 1、选 2、按 Ctrl-C、没有终端 |
| 5. 接不进来的情况都不改动机器 | 通过 | 四个系统的虚拟机测试，每一种前后比较 |
| 6. 检查、修复、卸载不要 root，卸载后和接入前一样 | 通过 | 四个系统的虚拟机测试；照文档，含经 hop 登录进来修复 |
| 7. 用 root 执行不变，已接入的机器不用管 | 通过，升级后 13 秒自己连回来 | 原有的虚拟机测试；`b826888` 编译的旧版接入一台机器，换成新版，机器上的文件没有变化；连同备份退回旧版也恢复，7–11 秒 |
| 8. 没有 systemd，root 也能接入 | 通过 | 四个系统的虚拟机测试，把 `/run/systemd` 盖住 |
| 9. 文字和文字对照一致，文档都更新了 | 通过 | golden 文件和网页测试；`make docs`；改过的 10 页和 `README.md` 在浏览器里看过，1280 和 390 宽、浅色和深色 |

没有验证的：

- 用户当初遇到问题的那台机器。不知道它是什么系统，等第 4 步之后由用户来试。
- AlmaLinux 8 用正式的脚本接入后再重启，只在动手前用原型试过。
- 真实的手机推送。通知只发到了自己起的 webhook 接收程序，发到手机的部分这次没有改。
