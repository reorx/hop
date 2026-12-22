package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/reorx/hop/internal/text"
	"github.com/reorx/hop/internal/version"
)

type command struct {
	name    string   // as typed, such as "person add"
	params  []string // the arguments it takes
	most    int      // how many of them are optional
	rest    bool     // the last one may have several words
	flags   []string // besides --help
	usage   string   // what follows the name
	summary string
	about   string // for the help, after the usage; summary if empty
	run     func(*CLI, context.Context, call) (result, error)
}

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
	"group": "组名，例如 --group 供应商",
	"until": "日期，例如 --until 2027-03-31",
	"user":  "用户名，例如 --user ubuntu",
	"since": "多久以前或日期，例如 --since 7d",
}

var flagHelp = map[string]string{
	"all":   "--all            连同已吊销的机器",
	"json":  "--json           输出 JSON，给程序用",
	"qr":    "--qr             连同二维码一起输出，用手机扫",
	"group": "--group 组       分组，不能有空格。写 - 是没有分组",
	"until": "--until 日期     到期日，例如 2027-03-31，当天结束时自动吊销。写 never 是一直有效",
	"user":  "--user 用户      登录这台机器用哪个用户，默认 root。机器禁止 root 登录时用",
	"note":  "--note 备注      要放在最后，后面的内容全部算备注",
	"since": "--since 时间     从什么时候起：30m、12h、7d 是多久以前，也可以写日期。默认 7d",
}

var sections []section

func init() { // not an initializer, because the help refers back to sections
	sections = []section{
		{sectionLook, []*command{
			{name: "ls", flags: []string{"all", "json"}, usage: "[--all]", summary: "列出机器", run: (*CLI).list,
				about: "列出机器的状态、从什么时候起、有几个人在登录、哪天到期。"},
			{name: "show", params: []string{"名字"}, flags: []string{"json"}, usage: "名字", summary: "一台机器的详情和最近的记录", run: (*CLI).show,
				about: "显示一台机器的状态、系统、来源地址、谁在登录和最近的记录。登录不了时，说明可能的原因和怎么办。"},
			{name: "log", params: []string{"名字"}, most: 1, flags: []string{"since", "json"}, usage: "[名字] [--since 7d]", summary: "接入、上下线、登录、吊销等记录", run: (*CLI).log,
				about: "按时间顺序列出记录，最新的在最后。写了名字就只看这台机器的。记录保留一年。"},
			{name: "known-hosts", summary: "输出所有机器的主机密钥", run: (*CLI).knownHosts,
				about: "输出所有机器在接入时登记的主机密钥。存成文件后，第一次登录不会再提示无法确认主机真实性：\n  ssh hop known-hosts > ~/.ssh/known_hosts.hop"},
		}},
		{sectionMachine, []*command{
			{name: "invite", params: []string{"名字"}, flags: []string{"group", "until", "user", "note"}, usage: "名字 [--group 组] [--until 日期] [--user 用户] [--note 备注]", summary: "生成接入命令", run: (*CLI).invite,
				about: "生成一条接入命令，24 小时内有效，只能用一次。对方在机器上用 root 执行后，把屏幕上的核对码发给你。\n名字以后用来登录，只能用字母、数字和连字符，接入后不能改。\n对还没执行接入命令的机器再次使用，会换一条新命令，旧的作废，没写的选项沿用上次的。"},
			{name: "confirm", params: []string{"名字", "核对码"}, rest: true, usage: "名字 核对码", summary: "核对后放行", run: (*CLI).confirm,
				about: "由 hop 比对核对码，对上了才放行。核对码不分大小写，连字符可以省略。"},
			{name: "refuse", params: []string{"名字"}, usage: "名字", summary: "拒绝等待确认的机器", run: (*CLI).refuse,
				about: "拒绝等待确认的机器，它的密钥永久作废。"},
			{name: "set", params: []string{"名字"}, flags: []string{"group", "until", "note"}, usage: "名字 [--group 组] [--until 日期或 never] [--note 备注]", summary: "修改分组、到期日、备注", run: (*CLI).set,
				about: "修改一台机器的资料，没写的选项不变。"},
			{name: "check", params: []string{"名字"}, usage: "名字", summary: "立刻检查一次登录服务", run: (*CLI).check,
				about: "立刻检查一次机器上的登录服务（sshd）。不手动检查时，hop 每 10 分钟检查一次，没响应期间每 1 分钟一次。"},
			{name: "kick", params: []string{"名字"}, usage: "名字", summary: "断开正在进行的登录，机器保持连接", run: (*CLI).kick,
				about: "断开所有人在这台机器上正在进行的登录。机器保持连接，可以重新登录。"},
			{name: "revoke", params: []string{"名字"}, usage: "名字", summary: "吊销机器", run: (*CLI).revoke,
				about: "立刻断开机器和正在进行的登录，永久作废它的密钥。不能撤销，要再用这台机器就得重新接入。\n还没执行接入命令的，作废那条命令。"},
		}},
		{sectionPeople, []*command{
			{name: "person ls", flags: []string{"json"}, summary: "列出所有人和他们的公钥", run: (*CLI).personList,
				about: "列出所有人和他们的公钥。这里的每个人都能登录和管理所有机器，只加完全信任的人。"},
			{name: "person add", params: []string{"名字"}, usage: "名字 < 公钥文件.pub", summary: "加人，或给已有的人加一把公钥", run: (*CLI).personAdd,
				about: "加人，公钥从标准输入读：\n  ssh hop person add alice < alice.pub\n名字已经存在，就给这个人再加一把公钥。\n加进来的人能登录和管理所有机器，只加完全信任的人。"},
			{name: "person rm", params: []string{"名字"}, usage: "名字", summary: "移除人", run: (*CLI).personRemove,
				about: "立刻断开这个人的所有登录，作废他的公钥。不能移除自己。"},
			{name: "keys", summary: "输出所有人的公钥，用来补装到已接入的机器上", run: (*CLI).keys,
				about: "输出所有人的公钥，每行一把，可以直接写进机器的 authorized_keys。"},
		}},
		{sectionOther, []*command{
			{name: "web", flags: []string{"qr", "json"}, usage: "[--qr]", summary: "取得登录网页的链接", run: (*CLI).web,
				about: "输出一个登录网页的链接，5 分钟内有效，只能用一次。在 Mac 上可以直接打开浏览器：\n  open \"$(ssh hop web)\"\n要在手机上用，加上 --qr，再用手机扫屏幕上的二维码。"},
			{name: "help", params: []string{"命令"}, most: 1, rest: true, usage: "[命令]", summary: "显示用法", run: (*CLI).help},
			{name: "version", summary: "显示 hop 的版本号", run: (*CLI).version},
		}},
	}
}

// overview is what ssh hop does without a command.
var overview = &command{flags: []string{"all", "json"}, run: (*CLI).overview}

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
			return nil, nil, misuse("person 后面要写 ls、add 或 rm")
		}
		return nil, nil, misuse("person 后面只能写 ls、add 或 rm，没有 %s", quote(args[1]))
	}
	return nil, nil, misuse("没有 %s 这个命令", quote(args[0]))
}

// accepts checks the arguments and flags after the name of the command.
func (c *command) accepts(p parsed) error {
	for flag := range p.flags {
		if !slices.Contains(c.flags, flag) {
			return misuse("%s 没有 --%s 这个选项", c.name, flag)
		}
	}
	if missing := c.params[min(len(p.args), len(c.params)):]; len(missing) > c.most {
		return misuse("缺少%s", join(missing))
	}
	if len(p.args) > len(c.params) && !c.rest {
		return c.tooMany(p)
	}
	return nil
}

func (c *command) tooMany(p parsed) error {
	extra := p.args[len(c.params):]
	message := "多余的内容：" + quote(strings.Join(extra, " "))
	switch {
	case c.name == "person add" && looksLikeKey(extra[0]):
		message = "公钥不能写在命令里，要从文件传进来：ssh hop person add 名字 < 公钥文件.pub"
	case p.has("group"):
		message += "。分组名里不能有空格"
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
		return result{text: helpText()}, nil
	}
	cmd, rest, err := find(in.args)
	if err != nil {
		return result{}, err
	}
	if len(rest) > 0 {
		return result{}, misuse("没有 %s 这个命令", quote(strings.Join(in.args, " ")))
	}
	return result{text: cmd.helpText()}, nil
}

func helpText() string {
	var b strings.Builder
	b.WriteString("用法：ssh hop 命令 [参数]\n")
	var rows [][]string
	for _, s := range sections {
		for _, c := range s.commands {
			rows = append(rows, []string{"  " + c.synopsis(), c.summary})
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
	b.WriteString("\n登录机器：ssh 名字.hop\n查看一个命令的用法：ssh hop help 命令\nls、show、log、person ls、web 加上 --json 就输出 JSON，给程序用。\n")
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
			b.WriteString("  " + flagHelp[f] + "\n")
		}
	}
	return b.String()
}

func (c *CLI) version(context.Context, call) (result, error) {
	return result{text: version.Version + "\n"}, nil
}
