# 登录和传文件

给已经 [设置好电脑](setup.md) 的人：怎么登录机器、传文件、转发端口，怎么看自己能登录哪些机器。

## 登录

```sh
ssh vendor-a.hop
```

`vendor-a` 是机器在 hop 里的名字，后面加上 `.hop`。不用记机器的地址和端口，也不用管它在哪里。

你能登录的机器都在这里：

```sh
ssh hop ls
```

```
名字       状态       时间            你的登录  到期
ctrl-0     可以登录   昨天 09:05 起   0         -
vendor-a   可以登录   今天 07:13 起   1         2027-03-31
```

登录不上，见 [登录不上时](troubleshooting.md)。

### 登录用户不是 root 的机器

`ssh hop ls` 里多出“登录用户”一列时，不是 root 的要写上用户名：

```sh
ssh ubuntu@vendor-a.hop
```

经常登录的，在 `~/.ssh/config` 里 `Host *.hop` 的**前面**加上这一段，以后不用再写：

```
Host vendor-a.hop
  User ubuntu
```

## 传文件

`scp`、`rsync`、`sftp` 都照常用，主机名写成 `vendor-a.hop`：

```sh
scp backup.tar vendor-a.hop:/tmp/
scp vendor-a.hop:/var/log/syslog .
rsync -av site/ vendor-a.hop:/srv/site/
```

## 访问机器上的其他端口

经 hop 只能连到机器的登录服务。要在自己的电脑上打开机器里的网站或数据库，用 `ssh -L`：

```sh
ssh -N -L 8080:localhost:80 vendor-a.hop
```

命令运行期间，在浏览器里打开 `http://localhost:8080`，看到的就是机器上 80 端口的网站。按 Ctrl+C 结束。

## 查看一台机器

```sh
ssh hop show vendor-a
```

会显示它的状态、登录命令、到期日和你正在进行的登录。登录不了时，还会说明可能的原因和怎么办。管理员另外能看到谁能登录、谁在登录和最近的记录。

别人刚修好一台机器，想马上知道能不能登录：

```sh
ssh hop check vendor-a
```

全部用法见 [命令](../reference/commands.md)，也可以执行 `ssh hop help`。

## 又开放了新的机器

再取一次主机密钥，第一次登录就不会问你信不信任它：

```sh
ssh hop known-hosts > ~/.ssh/known_hosts.hop
```

## 机器重装，或者换了主机密钥

登录时出现下面的警告，说明机器的主机密钥和接入时不同：

```
@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@
@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @
@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@
```

先问清楚机器是不是重装过系统。**没有重装过，就不要登录**，你连到的可能不是那台机器，告诉管理员。

确实重装过的，由管理员 [用同一个名字重新接入](../machines/manage.md#用同一个名字重新接入)。之后，每个能登录它的人都在自己的电脑上更新一次：

```sh
ssh hop known-hosts > ~/.ssh/known_hosts.hop
ssh-keygen -R vendor-a.hop
```

第二条清掉你自己以前确认过的旧记录，显示 `not found` 就是本来没有，不用管。
