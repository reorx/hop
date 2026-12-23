package cli

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/text"
	"github.com/reorx/hop/internal/version"
)

type command struct {
	name    string   // as typed, such as "person add"
	params  []string // the arguments it takes
	most    int      // how many of them are optional
	rest    bool     // the last one may have several words
	flags   []string // besides --help
	many    []string // the flags that can be given several times
	usage   string   // what follows the name
	summary string
	about   string            // for the help, after the usage; summary if empty
	help    map[string]string // of flags that are about something else than flagHelp says
	run     func(*CLI, context.Context, call) (result, error)
	// member makes of the command what it is for members. Without it, only
	// administrators can use the command.
	member func(command) command
}

// asItIs is for commands that are the same for everybody.
func asItIs(c command) command { return c }

const (
	sectionLook    = "查看"
	sectionMachine = "接入和管理机器"
	sectionPeople  = "管理人"
	sectionOther   = "其他"
)

type section struct {
	title    string
	commands []*command
}

// flagValues is what follows a flag, for messages and the help.
var flagValues = map[string]string{
	"group":   "组名，例如 --group 供应商",
	"until":   "日期，例如 --until 2027-03-31",
	"user":    "用户名，例如 --user ubuntu",
	"since":   "多久以前或日期，例如 --since 7d",
	"machine": "机器的名字，例如 --machine vendor-a",

	"address":     "地址，例如 --address 192.0.2.31:2222",
	"alert-after": "时间，例如 --alert-after 12h",
}

var flagHelp = map[string]string{
	"all":   "--all            连同已吊销的机器",
	"json":  "--json           输出 JSON，给程序用",
	"qr":    "--qr             连同二维码一起输出，用手机扫",
	"group": "--group 组       分组，不能有空格。写 - 是没有分组",
	"until": "--until 日期     到期日，例如 2027-03-31，当天结束时自动吊销。写 never 是一直有效",
	"user":  "--user 用户      登录这台机器用哪个用户，默认 root。没有 root 权限，或者机器禁止 root 登录时用",
	"note":  "--note 备注      要放在最后，后面的内容全部算备注",
	"since": "--since 时间     从什么时候起：30m、12h、7d 是多久以前，也可以写日期。默认 7d",

	"admin":   "--admin          管理员：能登录所有机器，也能接入、吊销机器和增减人员",
	"member":  "--member         成员：只能登录开放给他的机器，也只看得到这些",
	"machine": "--machine 机器   单独开放这一台，可以写多次",

	"address":     "--address 地址   只用于 hop 直接连接的机器：换成这个地址。端口不是 22 时写成 192.0.2.31:2222",
	"alert-after": "--alert-after 时间\n                   断开多久才通知，例如 30m、12h、2d。写 never 是不通知，写 default 是改回默认",
}

// granting is the help of --group where it is about people.
var granting = map[string]string{
	"group": "--group 组       开放这个分组的所有机器，包括以后接入的，可以写多次",
}

const whoIsWho = "管理员能登录所有机器，也能接入、吊销机器和增减人员。成员只能登录开放给他的机器，也只看得到这些。"

var sections []section

func init() { // not an initializer, because the help refers back to sections
	sections = []section{
		{sectionLook, []*command{
			{name: "ls", flags: []string{"all", "json"}, usage: "[--all]", summary: "列出机器", run: (*CLI).list,
				about: "列出机器的状态、从什么时候起、有几个人在登录、哪天到期。",
				member: func(c command) command {
					c.flags, c.usage, c.summary = []string{"json"}, "", "列出你能登录的机器"
					c.about = "列出开放给你的机器：状态、从什么时候起、你有几个正在进行的登录、哪天到期。"
					return c
				}},
			{name: "show", params: []string{"名字"}, flags: []string{"json"}, usage: "名字", summary: "一台机器的详情和最近的记录", run: (*CLI).show,
				about: "显示一台机器的状态、系统、来源地址、谁能登录、谁在登录和最近的记录。登录不了时，说明可能的原因和怎么办。",
				member: func(c command) command {
					c.summary = "一台机器的详情"
					c.about = "显示一台机器的状态、登录命令、到期日和你正在进行的登录。登录不了时，说明可能的原因和怎么办。"
					return c
				}},
			{name: "log", params: []string{"名字"}, most: 1, flags: []string{"since", "json"}, usage: "[名字] [--since 7d]", summary: "接入、上下线、登录、吊销等记录", run: (*CLI).log,
				about: "按时间顺序列出记录，最新的在最后。写了名字就只看这台机器的。记录保留一年。"},
			{name: "known-hosts", summary: "输出所有机器的主机密钥", run: (*CLI).knownHosts,
				about: "输出所有机器在接入时登记的主机密钥。存成文件后，第一次登录不会再提示无法确认主机真实性：\n  ssh hop known-hosts > ~/.ssh/known_hosts.hop",
				member: func(c command) command {
					c.summary = "输出你能登录的机器的主机密钥"
					c.about = strings.Replace(c.about, "所有机器", "开放给你的机器", 1) + "\n给你开放了新的机器以后，再执行一次。"
					return c
				}},
		}},
		{sectionMachine, []*command{
			{name: "invite", params: []string{"名字"}, flags: []string{"group", "until", "user", "note"}, usage: "名字 [--group 组] [--until 日期] [--user 用户] [--note 备注]", summary: "生成接入命令", run: (*CLI).invite,
				about: "生成一条接入命令，24 小时内有效，只能用一次。对方在机器上执行后，把屏幕上的核对码发给你。\n名字以后用来登录，只能用字母、数字和连字符，接入后不能改。\n对还没执行接入命令的机器再次使用，会换一条新命令，旧的作废，没写的选项沿用上次的。"},
			{name: "add", params: []string{"名字", "地址"}, flags: []string{"group", "until", "user", "note"}, usage: "名字 地址 [--group 组] [--until 日期] [--user 用户] [--note 备注] < 主机公钥", summary: "加入 hop 能直接访问到的机器", run: (*CLI).add,
				about: "加入一台 hop 能直接访问到的机器，不用在机器上执行接入命令。在你自己的电脑上执行，前半段取来机器的主机公钥，hop 连一次，比对一致才加入：\n  " +
					ops.AddCommand("web-1", "root", "web-1.example.com") + "\n以前登录过这台机器的，前半段也可以换成本机记住的那一份：\n  ssh-keygen -F web-1.example.com | ssh hop add web-1 web-1.example.com\n端口不是 22 时，地址写成 web-1.example.com:2222。"},
			{name: "confirm", params: []string{"名字", "核对码"}, rest: true, usage: "名字 核对码", summary: "核对后放行", run: (*CLI).confirm,
				about: "由 hop 比对核对码，对上了才放行。核对码不分大小写，连字符可以省略。"},
			{name: "refuse", params: []string{"名字"}, usage: "名字", summary: "拒绝等待确认的机器", run: (*CLI).refuse,
				about: "拒绝等待确认的机器，它的密钥永久作废。"},
			{name: "set", params: []string{"名字"}, flags: []string{"group", "until", "alert-after", "address", "note"}, usage: "名字 [--group 组] [--until 日期或 never] [--alert-after 时间] [--address 地址] [--note 备注]", summary: "修改分组、到期日、多久才通知、地址、备注", run: (*CLI).set,
				about: "修改一台机器的资料，没写的选项不变。\n换地址时，hop 先连一次，主机公钥和加入时一样才保存。"},
			{name: "check", params: []string{"名字"}, usage: "名字", summary: "立刻检查一次登录服务", run: (*CLI).check,
				about:  "立刻检查一次机器上的登录服务（sshd）。不手动检查时，hop 每 10 分钟检查一次，没响应期间每 1 分钟一次。\nhop 直接连接的机器是每 5 分钟一次，登录不了时每 1 分钟一次。",
				member: asItIs},
			{name: "kick", params: []string{"名字"}, usage: "名字", summary: "断开正在进行的登录，机器保持连接", run: (*CLI).kick,
				about: "断开所有人在这台机器上正在进行的登录。机器保持连接，可以重新登录。"},
			{name: "revoke", params: []string{"名字"}, usage: "名字", summary: "吊销机器", run: (*CLI).revoke,
				about: "立刻断开机器和正在进行的登录，永久作废它的密钥。不能撤销，要再用这台机器就得重新接入。\n还没执行接入命令的，作废那条命令。\nhop 直接连接的机器，吊销后 hop 不再连接它。能直接访问到它的人仍然可以用机器上的公钥登录。"},
		}},
		{sectionPeople, []*command{
			{name: "person ls", flags: []string{"json"}, summary: "列出所有人、他们的公钥、能登录哪些机器", run: (*CLI).personList,
				about: "列出所有人和他们的公钥，以及每个人是管理员还是成员、能登录哪些机器。\n" + whoIsWho},
			{name: "person add", params: []string{"名字"}, flags: []string{"admin", "group", "machine"}, many: []string{"group", "machine"}, help: granting,
				usage: "名字 [--admin] [--group 组]… [--machine 机器]… < 公钥文件.pub", summary: "加人，或给已有的人加一把公钥", run: (*CLI).personAdd,
				about: "加人，公钥从标准输入读：\n  ssh hop person add alice --group 供应商 < alice.pub\n加进来的是成员，能登录这里写的分组和机器。都不写就什么都登录不了，以后用 ssh hop grant 开放。\n名字已经存在，就给这个人再加一把公钥，这时不能写别的选项。\n" + whoIsWho},
			{name: "person set", params: []string{"名字"}, flags: []string{"admin", "member", "group", "machine"}, many: []string{"group", "machine"}, help: granting,
				usage: "名字 --admin 或 --member [--group 组]… [--machine 机器]…", summary: "改成管理员或成员", run: (*CLI).personSet,
				about: "把一个人改成管理员或成员。改成成员时可以同时开放分组和机器，没有写的都不能再登录，正在进行的登录立刻断开。不能把自己改成成员。\n" + whoIsWho},
			{name: "person rm", params: []string{"名字"}, usage: "名字", summary: "移除人", run: (*CLI).personRemove,
				about: "立刻断开这个人的所有登录，作废他的公钥。不能移除自己。"},
			{name: "grant", params: []string{"人名"}, flags: []string{"group", "machine"}, many: []string{"group", "machine"}, help: granting,
				usage: "人名 [--group 组]… [--machine 机器]…", summary: "给成员开放分组或单台机器", run: (*CLI).grant,
				about: "给成员开放分组或单台机器：\n  ssh hop grant alice --group 供应商 --machine ctrl-1\n已经开放过的可以再执行一次，会再给出补装公钥的命令。"},
			{name: "ungrant", params: []string{"人名"}, flags: []string{"group", "machine", "all"}, many: []string{"group", "machine"}, help: map[string]string{
				"group":   "--group 组       收回开放给他的这个分组，可以写多次",
				"machine": "--machine 机器   收回单独开放给他的这一台，可以写多次",
				"all":     "--all            全部收回",
			}, usage: "人名 [--group 组]… [--machine 机器]… 或 --all", summary: "收回开放给成员的分组或机器", run: (*CLI).ungrant,
				about: "收回开放给成员的分组或单台机器。不能再登录的机器上，正在进行的登录立刻断开，其他的不受影响。"},
			{name: "keys", params: []string{"人名"}, most: 1, flags: []string{"machine"}, help: map[string]string{
				"machine": "--machine 机器   能登录这台机器的所有人的公钥",
			}, usage: "[人名] 或 --machine 机器", summary: "输出公钥，用来补装到已接入的机器上", run: (*CLI).keys,
				about: "输出公钥，每行一把，可以直接写进机器的 authorized_keys。不写人名就输出所有人的。\n和对方发来的公钥文件核对指纹：\n  ssh hop keys alice | ssh-keygen -lf -"},
		}},
		{sectionOther, []*command{
			{name: "web", flags: []string{"qr", "json"}, usage: "[--qr]", summary: "取得登录网页的链接", run: (*CLI).web,
				about: "输出一个登录网页的链接，5 分钟内有效，只能用一次。在 Mac 上可以直接打开浏览器：\n  open \"$(ssh hop web)\"\n要在手机上用，加上 --qr，再用手机扫屏幕上的二维码。", member: asItIs},
			{name: "notify test", summary: "发一条测试通知，看能不能收到", run: (*CLI).notifyTest,
				about: "发一条测试通知，并显示送到了没有。机器断开、等你确认之类的通知发到哪里，由部署 hop 的人在启动参数里设置。"},
			{name: "help", params: []string{"命令"}, most: 1, rest: true, usage: "[命令]", summary: "显示用法", run: (*CLI).help, member: asItIs},
			{name: "version", summary: "显示 hop 的版本号", run: (*CLI).version, member: asItIs},
		}},
	}
}

// overview is what ssh hop does without a command.
var overview = &command{flags: []string{"all", "json"}, run: (*CLI).overview}

// available are the commands that somebody can use, the way they are for them.
func available(member bool) []section {
	if !member {
		return sections
	}
	look, other := section{title: sectionLook}, section{title: sectionOther}
	for _, s := range sections {
		into := &look
		if s.title == sectionOther {
			into = &other
		}
		for _, c := range s.commands {
			if c.member != nil {
				into.commands = append(into.commands, new(c.member(*c)))
			}
		}
	}
	return []section{look, other}
}

// notAllowedError is a member giving a command that is for administrators.
type notAllowedError struct{ command string }

func (e *notAllowedError) Error() string {
	var names []string
	for _, s := range available(true) {
		for _, c := range s.commands {
			names = append(names, c.name)
		}
	}
	return e.command + " 只有管理员能用。你能用的命令：" + join(names)
}

// findFor is find for somebody who may be a member.
func findFor(member bool, args []string) (cmd *command, rest []string, err error) {
	cmd, rest, err = find(args)
	switch {
	case !member:
		return cmd, rest, err
	case cmd != nil && cmd.member != nil:
		return new(cmd.member(*cmd)), rest, nil
	case cmd != nil:
		return cmd, rest, &notAllowedError{cmd.name}
	case args[0] == "person", args[0] == "notify":
		return nil, nil, &notAllowedError{args[0]}
	}
	return nil, nil, err
}

// find splits off the name of the command.
func find(args []string) (cmd *command, rest []string, err error) {
	for _, s := range sections {
		for _, c := range s.commands {
			words := strings.Fields(c.name)
			if len(args) >= len(words) && slices.Equal(args[:len(words)], words) {
				return c, args[len(words):], nil
			}
		}
	}
	if args[0] == "person" {
		if len(args) == 1 {
			return nil, nil, misuse("person 后面要写 ls、add、set 或 rm")
		}
		return nil, nil, misuse("person 后面只能写 ls、add、set 或 rm，没有 %s", quote(args[1]))
	}
	if args[0] == "notify" {
		return nil, nil, misuse("notify 后面要写 test")
	}
	return nil, nil, misuse("没有 %s 这个命令", quote(args[0]))
}

// accepts checks the arguments and flags after the name of the command.
func (c *command) accepts(p parsed) error {
	for _, flag := range slices.Sorted(maps.Keys(p.flags)) {
		if !slices.Contains(c.flags, flag) {
			return misuse("%s 没有 --%s 这个选项", c.name, flag)
		}
	}
	if err := c.repeats(p); err != nil {
		return err
	}
	if missing := c.params[min(len(p.args), len(c.params)):]; len(missing) > c.most {
		return misuse("缺少%s", join(missing))
	}
	if len(p.args) > len(c.params) && !c.rest {
		return c.tooMany(p)
	}
	return nil
}

// repeats refuses flags that were given twice and can only be given once.
func (c *command) repeats(p parsed) error {
	for _, flag := range slices.Sorted(maps.Keys(p.flags)) {
		if len(p.flags[flag]) > 1 && !slices.Contains(c.many, flag) {
			return misuse("--%s 写了两次", flag)
		}
	}
	return nil
}

func (c *command) tooMany(p parsed) error {
	extra := p.args[len(c.params):]
	message := "多余的内容：" + quote(strings.Join(extra, " "))
	switch {
	case c.name == "person add" && looksLikeKey(extra[0]):
		message = "公钥不能写在命令里，要从文件传进来：ssh hop person add 名字 < 公钥文件.pub"
	case c.name == "add" && looksLikeKey(extra[0]):
		message = "主机公钥不能写在命令里，要传进来：" + ops.AddCommand("名字", "root", "地址")
	case p.has("group") || p.has("machine") && len(c.many) > 0:
		message += "。分组名里不能有空格"
		if len(c.many) > 0 {
			message = "多余的内容：" + quote(strings.Join(extra, " ")) + "。每个分组前面都要写 --group，每台机器前面都要写 --machine"
		}
	case slices.Contains(c.flags, "note"):
		message += "。备注要写在 --note 后面"
	}
	return misuse("%s", message)
}

func looksLikeKey(word string) bool {
	return strings.HasPrefix(word, "ssh-") || strings.HasPrefix(word, "ecdsa-") || strings.HasPrefix(word, "sk-")
}

// helpFor is the command that shows the help of the command with that name.
func helpFor(name string) *command {
	return &command{name: "help", run: func(c *CLI, ctx context.Context, in call) (result, error) {
		in.args = strings.Fields(name)
		delete(in.flags, "json")
		return c.help(ctx, in)
	}}
}

func (c *CLI) help(_ context.Context, in call) (result, error) {
	if len(in.args) == 0 {
		return result{text: helpText(in.member)}, nil
	}
	cmd, rest, err := findFor(in.member, in.args)
	if err != nil {
		return result{}, err
	}
	if len(rest) > 0 {
		return result{}, misuse("没有 %s 这个命令", quote(strings.Join(in.args, " ")))
	}
	return result{text: cmd.helpText()}, nil
}

func helpText(member bool) string {
	sections := available(member)
	var withJSON []string
	var b strings.Builder
	b.WriteString("用法：ssh hop 命令 [参数]\n")
	var rows [][]string
	for _, s := range sections {
		for _, c := range s.commands {
			rows = append(rows, []string{"  " + c.synopsis(), c.summary})
			if slices.Contains(c.flags, "json") {
				withJSON = append(withJSON, c.name)
			}
		}
	}
	lines := strings.SplitAfter(helpTable(rows), "\n")
	for _, s := range sections {
		n := 0
		for _, c := range s.commands {
			n += c.helpLines()
		}
		b.WriteString("\n" + s.title + "\n" + strings.Join(lines[:n], ""))
		lines = lines[n:]
	}
	b.WriteString("\n登录机器：ssh 名字.hop\n查看一个命令的用法：ssh hop help 命令\n" + join(withJSON) + " 加上 --json 就输出 JSON，给程序用。\n")
	return b.String()
}

// helpWidth is how much room the left side of the overview has. A longer
// synopsis has its summary on the next line.
const helpWidth = 26

func (c *command) synopsis() string { return strings.TrimSpace(c.name + " " + c.usage) }

func (c *command) helpLines() int {
	if text.Width("  "+c.synopsis()) > helpWidth {
		return 2
	}
	return 1
}

func helpTable(rows [][]string) string {
	var out [][]string
	for _, r := range rows {
		if text.Width(r[0]) > helpWidth {
			out = append(out, []string{r[0]}, []string{"", r[1]})
			continue
		}
		out = append(out, r)
	}
	// Only the short ones count for the width of the column.
	var b strings.Builder
	for _, r := range out {
		if len(r) == 1 {
			b.WriteString(r[0] + "\n")
			continue
		}
		b.WriteString(text.Table([][]string{r}, []int{helpWidth}))
	}
	return b.String()
}

func (c *command) helpText() string {
	var b strings.Builder
	usage := c.synopsis()
	if slices.Contains(c.flags, "json") {
		usage += " [--json]"
	}
	about := c.about
	if about == "" {
		about = c.summary + "。"
	}
	fmt.Fprintf(&b, "用法：ssh hop %s\n\n%s\n", usage, about)
	if len(c.flags) > 0 {
		b.WriteString("\n选项：\n")
		for _, f := range c.flags {
			about, ok := c.help[f]
			if !ok {
				about = flagHelp[f]
			}
			b.WriteString("  " + about + "\n")
		}
	}
	return b.String()
}

func (c *CLI) version(context.Context, call) (result, error) {
	return result{text: version.Version + "\n"}, nil
}
