---
created: 2026-12-23
tags:
  - docs
  - zensical
  - screenshots
  - github-pages
---

# 修改文档站

写给修改 hop 使用文档的人：文档放在哪、怎么写、怎么预览和检查、怎么重拍截图、怎么升级文档工具。

`docs/` 里的 Markdown 有两种看法：由 [Zensical](https://zensical.org/) 做成网站，也能直接在 GitHub 上看。两边认的写法有出入，下面的大部分规则都是为了让两边显示得一样。

> [!IMPORTANT]
> `docs/` 里的每个 `.md` 文件都会发布到网站上，没写进目录的也会。草稿、内部说明和 `AGENTS.md` 不要放进去。

## 改一页

1. 执行 `make docs-serve`，在浏览器打开 <http://localhost:8000/hop/>。
2. 改 `docs/` 里的文件，保存后网页自己更新。
3. 改完执行 `make docs`。它先跑检查，再把网站构建到 `dist/docs/`，全程几秒。有问题就失败，并说出是哪个文件的哪一行、要怎么改。

预览时坏链接只有一行提示，不会失败，所以最后一定要跑 `make docs`。

需要先装好 `uv`（`brew install uv`）。Zensical 不用装，第一次执行时自动下载。

想看在 GitHub 上是什么样子，用 `gh markdown-preview docs/quick-start.md`。它是 `gh` 的扩展，用 `gh extension install yusukebe/gh-markdown-preview` 安装，会把这一页的内容发给 GitHub 转换。它和 GitHub 有两处不同，不用管：浅色和深色两张图会一起显示，路径以 `../` 开头的图片显示不出来。

### 加一页、改名、删除

- 加一页：新建 `.md` 文件，再写进 `zensical.toml` 的 `nav`。两边对不上，检查就不通过。
- 网址跟着文件名走：`docs/login/setup.md` 是 `/hop/login/setup/`。所以**公开以后不要改文件名**，别人存的链接会失效。目录里显示的名字可以随便改。

## 怎么写

内容：

- 每一页只回答一件事。开头一句说明给谁看、做完能怎样，然后是步骤，每一步写出应该看到什么。
- 给管理员的页面先讲在网页上怎么做，再给效果一样的命令。给使用者的页面先讲命令。
- 界面和命令里的词照原样写，不另起名字。
- 例子只用 `hop.example.com`、`vendor-a`、`alice`、`bob` 这类虚构的名字，并写明哪里要换成自己的。

写法。除了“输出另放一块”和最后一条，都由检查把关：

| 写法 | 不这样会怎样 |
|---|---|
| 列表里的内容缩进 4 个空格，再往里一层 8 个 | 缩进 2、3 个时，网站把一个列表拆成几段 |
| 列表和表格前面空一行 | 网站把它们当成上一段的文字 |
| 加粗的文字不要以标点结尾又紧跟汉字，写 `**甲**。乙`，不写 `**甲。**乙` | GitHub 不加粗，直接显示星号 |
| 提示块只用 `> [!NOTE]`、`[!TIP]`、`[!IMPORTANT]`、`[!WARNING]`、`[!CAUTION]`，文字从下一行开始，不放在列表里 | GitHub 显示成普通的引用 |
| 不用 Zensical 自己的 `!!!`、`???`、`===` | GitHub 原样显示这些符号 |
| 命令放在 `sh` 代码块里，前面不带 `$`；输出另放一块，不写 `sh` | 复制按钮会把 `$` 和输出一起复制走 |
| 链接到别的页面，用相对路径写到 `.md` 文件，如 `../login/setup.md#小标题` | 两边总有一边打不开 |
| 图片放在 `docs/images/`，浅色、深色各一张，写成下面的两行 | 只有一张时，另一种颜色下看不到图 |
| 每页只有一个一级标题，就是页面的名字 | 右侧的小标题目录会乱 |

图片的两行，说明文字要一样：

```markdown
![记录：接入、上下线和登录](../images/log-light.png#gh-light-mode-only)
![记录：接入、上下线和登录](../images/log-dark.png#gh-dark-mode-only)
```

## 哪些内容不能漏

有五类内容必须逐条写到，由 `internal/docs/coverage_test.go` 检查。代码里多了一种、改了文字，`make docs` 就失败，并说出缺哪一句、来自哪个文件、该写进哪一页：

| 内容 | 写在哪 | 怎样算写到了 |
|---|---|---|
| 机器的状态 | `machines/status.md` | 第一列叫“状态”的表里有这一行 |
| 登录失败的英文提示 | `login/troubleshooting.md` | 有一个小标题就是这句话，放在反引号里，机器名写 `vendor-a` |
| 启动参数和环境变量 | `reference/settings.md` | 第一列叫“设置”的表里，参数和环境变量两个名字都有 |
| 通知的种类 | `deploy/alerts.md` | 第一列叫“写法”的表里有这一行 |
| 记录的种类 | `reference/json.md` | 第一列叫 `kind` 的表里有这一行 |

反过来，代码里已经没有的，页面上还留着，也不通过。检查只看有没有写到，写得对不对要自己看。

它按名字找代码里的函数和常量。改了那边的名字，检查会失败并说出找不到哪一个，在 `coverage_test.go` 里跟着改。

## “命令”这一页

`docs/reference/commands.md` 由程序从 `ssh hop` 的命令表生成，不要手改。改了命令之后执行：

```sh
mise exec -- go test ./internal/cli -update
```

开头的几句说明和各组的标题在 `internal/cli/docs_test.go` 里改，改完执行同一条命令。

## 截图

截图是程序拍的：`internal/demo` 用真实的页面代码加虚构的机器和人，`scripts/docs-shots.sh` 打开它，逐页拍浅色和深色。网页的样子变了就重拍：

```sh
make docs-shots
```

全部重拍约 20 秒。只拍其中几张：

```sh
make docs-shots SHOTS="log edit"
```

- 需要 `agent-browser` 和 ImageMagick，没装时脚本会说怎么装。
- 示例里总是下午 3 点，数据每次都一样。同一天重拍，文件一模一样；换一天，只有日期不同。所以没有改到的图不用重拍，免得仓库里白白多出一批图片。
- 拍完逐张看一遍再提交：有没有切掉半行字，缩进正文之后字看不看得清。

加一张：在脚本的 `all` 里加名字，在 `shoot` 里写打开哪个地址、点什么、拍到哪里为止，再把两行图片写进页面。没有页面用到的图片，检查不通过。首页的示意图 `how-it-works-light.svg` 和 `-dark.svg` 是手工画的，两张只有颜色不同，要一起改。

- 宽度用默认的 700 px，和正文一样宽，字不会缩小。要同时看到左右两栏才用 1100 px。
- 每张不超过 150 KB，超过时脚本会失败，少拍一点就行。
- 需要新的机器或状态，加到 `internal/demo/seed.go`。名字和地址都要是虚构的，地址用 `example.com` 或文档专用的网段。

## 网站的样子

- 颜色、字体和直角在 `docs/style/hop.css`，颜色和 hop 的网页一致，只改一边检查就不通过。
- 字体和图标是符号链接，指到 `internal/httpd/static/`，只有一份。
- 不从别的网站加载任何东西。所以 `zensical.toml` 里关掉了 Google 字体，也不写 `repo_url`，它会让读者的浏览器去请求 GitHub。流程图用 SVG，不用 Mermaid。

## 升级 Zensical

版本和日期在 `Makefile` 的 `ZENSICAL` 一行，本机和 GitHub 用的是同一行。日期锁住 Zensical 依赖的其他包：只用在那之前发布的版本。

1. 两处一起改。日期写新版本发布之后、今天之前的某一天。写成将来的日期就锁不住，两次构建用的包可能不一样。
2. 执行 `make docs`。
3. 执行 `make docs-serve`，在浏览器里看“快速开始”“加人和开放机器”“命令”三页：1280 和 390 两种宽度，浅色和深色。`hop.css` 改的是 Zensical 主题的样式，主题变了，这里最容易坏。
4. 搜一次“核对码”，点一次复制按钮，在开发者工具里确认没有向别的网站发请求。

Zensical 还没到 1.0，小版本也可能改写法。不需要新功能时可以不升级。

## 发布

`.github/workflows/docs.yml` 在 `master` 收到文档改动时运行，也能在 GitHub 上手动运行。它先用 `make docs-site` 构建，成功了才发布到 <https://reorx.github.io/hop/>。有坏链接或缺图片就停在构建这一步，网站保持原样。

- GitHub 上只构建，不跑 Go 的检查。推送之前在本机跑 `make docs`。
- 在别的分支上手动运行，只会构建，发布会被 GitHub 拒绝。
- 推送之后半分钟到一分钟网站更新。没有更新时用 `gh run list` 看运行结果。
- 推送就是公开，先得到用户同意。
- 国内不用代理，可能打不开 `github.io`：在一处网络上测过，17 次只打开 6 次。连不上的是 GitHub Pages 的地址，只绑一个自己的域名没有用。

## 相关文件

- `zensical.toml` — 目录、搜索、配色等全部配置
- `internal/docs/check_test.go` — 写法的每一条检查，`docs_test.go` 里有每一条通过和不通过的例子
- `internal/docs/coverage_test.go` — 五类内容有没有漏
- `internal/cli/docs_test.go` — 生成“命令”这一页
- `internal/demo/`、`scripts/docs-shots.sh` — 示例数据和拍截图
- `kb/plans/2026-12-23-docs-site/index.md` — 为什么选 Zensical，每一页要讲什么
