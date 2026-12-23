# hop

用 `ssh 名字.hop` 登录分散在各处的服务器，包括机房里、内网里、从外面连不进去的那些。

hop 是一个程序，运行在一台有公网地址的服务器上。连不进去的机器主动连到它并保持连接，它本来就能访问到的机器由它去连；你登录时，它按名字把两边接起来。机器上和你的电脑上都不用装新软件，用的是系统自带的 `ssh`。

```
$ ssh hop
名字       状态             时间                登录中  到期
ctrl-0     登录服务没响应   今天 12:30 起       0       -
ctrl-1     离线             昨天 13:41 起       -       -
vendor-a   可以登录         今天 07:13 起       1       2027-03-31
vendor-b   等你确认         今天 14:51 登记     -       2027-01-31

$ ssh vendor-a.hop
root@edge-node-01:~#
```

也可以在浏览器里看和操作：

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/web-dark.png">
  <img src="docs/images/web-light.png" alt="hop 的网页：左边是按分组排的机器和它们最近 7 天的在线情况，右边是一台机器的详情">
</picture>

示例里的机器和人都是虚构的。

**[使用文档](https://reorx.github.io/hop/)** · [快速开始](https://reorx.github.io/hop/quick-start/) · [登录不上时](https://reorx.github.io/hop/login/troubleshooting/) · [命令](https://reorx.github.io/hop/reference/commands/)

## 能做什么

- **按名字登录**。不用记地址和端口，也不用关心机器在哪里。`scp`、`rsync`、`ssh -L` 都照常用。
- **一条命令接入一台机器**。对方在机器上粘贴执行，你核对一次，就能登录了，不需要机器的 root 权限。hop 能直接连到的机器，填个地址就行。
- **看得出为什么登录不了**。是机器离线，还是它的登录服务停了，列表里和 ssh 的提示里都写着。
- **看得出什么时候断过**。网页上有每台机器最近 7 天的在线情况，每晚固定断电的机器一眼就能看出来。
- **自己恢复**。机器断网、断电、重启之后会自动连回来。个别机器设不了开机自启，重启后要有人启动一次，hop 会写明怎么做。
- **出了问题告诉你**。打开通知之后，机器登录不了满 10 分钟，手机上收到一条，恢复后再收到一条。
- **每个人只能登录开放给自己的机器**。按分组或单台开放，没有开放的机器连名字都看不到。
- **随时切断**。收回授权、吊销一台机器或移除一个人，正在进行的登录立刻断开，别的不受影响。
- **有记录**。谁在什么时候登录过哪台机器、机器什么时候上下线，保留一年。

## 开始使用

1. 准备一台有公网地址的 Linux 服务器和一个域名，[部署 hop](https://reorx.github.io/hop/deploy/install/)。
2. [设置自己的电脑](https://reorx.github.io/hop/login/setup/)，每个使用的人做一次。
3. 执行 `ssh hop invite vendor-a`，把得到的命令发给能操作那台机器的人执行，核对之后就能用 `ssh vendor-a.hop` 登录。

从空服务器到同事也能登录，一步一步的做法见 [快速开始](https://reorx.github.io/hop/quick-start/)。有人请你在机器上执行接入命令，想先知道它会做什么，见 [在机器上执行接入命令](https://reorx.github.io/hop/machines/on-the-machine/)。

## 安全和限制

- hop 不保存任何能登录机器的密码或私钥。登录会话从你的电脑一直加密到机器，hop 只转发，看不到内容。
- 从外面连不进去的机器不用对外开放任何端口；hop 能直接连到的机器，登录端口可以只对 hop 开放。
- 管理员能登录和管理所有机器，只让完全信任的人当管理员。
- 收回授权后，机器上还留着对方的公钥，要执行 hop 给出的命令删掉它。
- 用接入命令只能接入有 OpenSSH 的 Linux 机器，机器要允许登录用户用公钥登录。
- hop 停了，经它的机器就都登录不了，重要的机器要另外留一条路。
- 网页和命令都是中文。

全部见 [安全和限制](https://reorx.github.io/hop/reference/security/)。

## 许可证

[MIT](LICENSE)
