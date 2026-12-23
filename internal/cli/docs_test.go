package cli

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The page of the documentation about the commands is made from the command table.
const commandsPage = "../../docs/reference/commands.md"

func TestCommandsPage(t *testing.T) {
	got := commandsMarkdown()
	if *update {
		if err := os.WriteFile(commandsPage, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	const again = "Write the page again: mise exec -- go test ./internal/cli -update"
	want, err := os.ReadFile(commandsPage)
	if err != nil {
		t.Fatalf("%v. %s", err, again)
	}
	is, should := strings.Split(string(want), "\n"), strings.Split(got, "\n")
	for i := range max(len(is), len(should)) {
		a, b := "nothing", "nothing"
		if i < len(is) {
			a = fmt.Sprintf("%q", is[i])
		}
		if i < len(should) {
			b = fmt.Sprintf("%q", should[i])
		}
		if a != b {
			t.Fatalf("docs/reference/commands.md:%d differs from the command table in internal/cli/commands.go. %s\nthe page:  %s\nthe table: %s", i+1, again, a, b)
		}
	}
}

// Everything that ssh hop help says about a command is in the part of the page
// about it, for administrators and for members.
func TestCommandsPageSaysWhatHelpSays(t *testing.T) {
	page := commandsMarkdown()
	// How the page marks code and tables, and how the help makes columns.
	plain := func(s string) string { return strings.NewReplacer("`", "", "|", "", ">", "", " ", "", "\n", "").Replace(s) }
	seen := 0
	for _, member := range []bool{false, true} {
		for _, s := range available(member) {
			for _, c := range s.commands {
				seen++
				_, about, found := strings.Cut(page, "\n### "+c.name+"\n")
				if !found {
					t.Errorf("the page has no %q", c.name)
					continue
				}
				about, _, _ = strings.Cut(about, "\n##")
				help := must((&CLI{}).help(context.Background(), call{parsed: parsed{args: strings.Fields(c.name)}, member: member})).text
				for line := range strings.Lines(help) {
					usage, isUsage := strings.CutPrefix(line, "用法：")
					if line == "选项：\n" || isUsage && member { // the page shows the usage for administrators
						continue
					}
					if !strings.Contains(plain(about), plain(usage)) {
						t.Errorf("the page does not say about %s (member: %v): %s", c.name, member, usage)
					}
				}
			}
		}
	}
	if seen < 23 {
		t.Errorf("only %d commands were compared", seen)
	}
}

func commandsMarkdown() string {
	var b strings.Builder
	b.WriteString(`# 命令

<!-- 这一页是从 internal/cli/commands.go 的命令表生成的，手改的内容会被盖掉。改了命令表或者 internal/cli/docs_test.go 以后执行：mise exec -- go test ./internal/cli -update -->

给要查一个命令怎么写的人：` + "`ssh hop`" + ` 的全部命令和选项，和 ` + "`ssh hop help`" + ` 说的一样。

- 单独执行 ` + "`ssh hop`" + `，先列出机器，再显示全部命令。
- ` + "`ssh hop help 命令`" + ` 显示一个命令的用法，在命令后面加 ` + "`--help`" + ` 也一样。
- 用法里的方括号是可以不写的，` + "`…`" + ` 是可以写多次的。
`)
	var overview, details strings.Builder
	var withJSON []string
	for _, s := range sections {
		fmt.Fprintf(&details, "\n## %s\n", s.title)
		for _, c := range s.commands {
			who := "管理员"
			if c.member != nil {
				who = "所有人"
			}
			fmt.Fprintf(&overview, "| [`%s`](#%s) | %s | %s |\n", c.name, strings.ReplaceAll(c.name, " ", "-"), cell(c.summary), who)
			if slices.Contains(c.flags, "json") {
				withJSON = append(withJSON, "`"+c.name+"`")
			}
			details.WriteString("\n" + commandMarkdown(c))
		}
	}
	fmt.Fprintf(&b, "- %s 加上 `--json` 就输出 JSON，给程序用。格式见 [JSON 和 webhook](json.md)。\n", join(withJSON))
	b.WriteString("\n## 全部命令\n\n| 命令 | 做什么 | 谁能用 |\n|---|---|---|\n" + overview.String() + details.String())
	return b.String()
}

func commandMarkdown(c *command) string {
	var b strings.Builder
	help := c.helpText()
	usage, rest, _ := strings.Cut(strings.TrimPrefix(help, "用法："), "\n\n")
	about, _, _ := strings.Cut(rest, "\n选项：\n")
	fmt.Fprintf(&b, "### %s\n\n```sh\n%s\n```\n\n%s", c.name, usage, paragraphs(about))
	if len(c.flags) > 0 {
		b.WriteString("\n| 选项 | 说明 |\n|---|---|\n")
	}
	for _, f := range c.flags {
		about, ok := c.help[f]
		if !ok {
			about = flagHelp[f]
		}
		flag := flagLine.FindStringSubmatch(about)
		if flag == nil {
			panic("the help of --" + f + " has no two columns: " + about)
		}
		fmt.Fprintf(&b, "| `%s` | %s |\n", flag[1], cell(flag[2]))
	}
	if c.member != nil {
		b.WriteString("\n" + membersMarkdown(c))
	}
	return b.String()
}

// flagLine takes the help of a flag apart: the flag with its value, and what it does.
var flagLine = regexp.MustCompile(`(?s)^(--\S+(?: \S+)?)\s{2,}(.+)$`)

// membersMarkdown says what is different if a member gives the command.
func membersMarkdown(c *command) string {
	m := c.member(*c)
	var missing []string
	for _, f := range c.flags {
		if !slices.Contains(m.flags, f) {
			missing = append(missing, "`--"+f+"`")
		}
	}
	says := "成员也能用"
	if len(missing) > 0 {
		says += "，但不能写 " + join(missing)
	}
	if m.about == c.about {
		return says + "。\n"
	}
	quote := strings.TrimSuffix(paragraphs(m.about), "\n")
	return says + "，看到的说明是：\n\n> " + strings.ReplaceAll(strings.ReplaceAll(quote, "\n", "\n> "), "> \n", ">\n") + "\n"
}

// paragraphs makes Markdown of a text of the help. Lines that begin with two spaces
// are commands.
func paragraphs(help string) string {
	var out []string
	for line := range strings.SplitSeq(strings.TrimSuffix(help, "\n"), "\n") {
		if command, ok := strings.CutPrefix(line, "  "); ok {
			out = append(out, "```sh\n"+command+"\n```\n")
		} else {
			out = append(out, marked(line)+"\n")
		}
	}
	return strings.Join(out, "\n")
}

var (
	codeInHelp = regexp.MustCompile(`ssh hop( [a-z][a-z-]*)+|--[a-z][a-z-]*`)
	special    = regexp.MustCompile("[\\\\`*<\\[|]")
)

// marked writes a line of the help in Markdown, with the commands and flags in it as
// code.
func marked(line string) string {
	return codeInHelp.ReplaceAllString(special.ReplaceAllString(line, `\$0`), "`$0`")
}

func cell(s string) string { return marked(strings.Join(strings.Fields(s), " ")) }
