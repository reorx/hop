// Package docs has tests only. They check what Zensical does not say when it builds
// the site from docs/: that every page is in the navigation, that the Markdown comes
// out the same on GitHub and on the site, and that every screenshot is there twice.
// How to write the pages is in kb/docs/docs-site.md.
package docs

import (
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

func TestDocs(t *testing.T) {
	for _, p := range must(check(os.DirFS("../.."))) {
		t.Error(p)
	}
}

// The site has the colors of hop's own pages, in a file of its own.
func TestColorsAreThoseOfThePages(t *testing.T) {
	repo := os.DirFS("../..")
	pages := string(must(fs.ReadFile(repo, "internal/httpd/static/console.css")))
	site := string(must(fs.ReadFile(repo, "docs/style/hop.css")))
	_, light, _ := strings.Cut(site, "[data-md-color-scheme=default]{")
	_, dark, _ := strings.Cut(site, "[data-md-color-scheme=slate]{")
	for name, inPages := range map[string]string{"ink": "ink", "paper": "bg", "grey": "grey", "line": "line", "soft": "soft", "red": "red"} {
		m := regexp.MustCompile(`--` + inPages + `:light-dark\((#\w+),(#\w+)\)`).FindStringSubmatch(pages)
		if m == nil {
			t.Errorf("console.css has no --%s:light-dark(…) any more", inPages)
			continue
		}
		for i, block := range []string{light, dark} {
			block, _, _ = strings.Cut(block, "}")
			if want := "--" + name + ":" + m[i+1] + ";"; !strings.Contains(block, want) {
				t.Errorf("docs/style/hop.css needs %s in %s, as in internal/httpd/static/console.css", want, []string{"[data-md-color-scheme=default]", "[data-md-color-scheme=slate]"}[i])
			}
		}
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// small is a site without problems.
var small = map[string]string{
	"zensical.toml": `[project]
nav = [
  { "首页" = "index.md" },
  # { "以后再写" = "later.md" },
  { "登录机器" = [
    { "登录" = "login/connect.md" },
  ] },
]
`,
	"README.md": "![网页](docs/images/web-light.png)\n",
	"docs/index.md": `# 首页

![网页](images/web-light.png#gh-light-mode-only)
![网页](images/web-dark.png#gh-dark-mode-only)

见 [登录](login/connect.md#登录)。
`,
	"docs/login/connect.md": `# 登录

1. 第一步：

    ` + "```sh" + `
    ssh hop
    ` + "```" + `

2. 第二步。
    - 里面的一条

> [!NOTE]
> 说明。

| 甲 | 乙 |
|---|---|
| **一。** | 二 |
`,
	"docs/images/web-light.png": "png",
	"docs/images/web-dark.png":  "png",
	"docs/style/hop.css":        "",
	"docs/.DS_Store":            "",
}

func siteWith(changes map[string]string) fs.FS {
	files := maps.Clone(small)
	maps.Copy(files, changes)
	out := fstest.MapFS{}
	for name, content := range files {
		if content != "gone" {
			out[name] = &fstest.MapFile{Data: []byte(content)}
		}
	}
	return out
}

func TestProblemsAreFound(t *testing.T) {
	page := func(lines ...string) map[string]string {
		return map[string]string{"docs/login/connect.md": strings.Join(lines, "\n") + "\n"}
	}
	for name, c := range map[string]struct {
		change map[string]string
		want   []string // what every problem says, in this order
	}{
		"nothing": {nil, nil},

		"a page that is not in the navigation": {
			map[string]string{"docs/login/web.md": "# 网页\n"},
			[]string{`docs/login/web.md: is not in the navigation. Add { "…" = "login/web.md" } to nav in zensical.toml`},
		},
		"a page that is only in a comment of the navigation": {
			map[string]string{"docs/later.md": "# 以后\n"},
			[]string{"docs/later.md: is not in the navigation"},
		},
		"a page of the navigation that does not exist": {
			map[string]string{"docs/login/connect.md": "gone", "docs/index.md": small["docs/login/connect.md"], "docs/images/web-light.png": "gone", "docs/images/web-dark.png": "gone", "README.md": ""},
			[]string{"zensical.toml:6: docs/login/connect.md does not exist"},
		},
		"a page that is in the navigation twice": {
			map[string]string{"zensical.toml": "nav = [\n{ \"a\" = \"index.md\" },\n{ \"b\" = \"login/connect.md\" },\n{ \"c\" = \"index.md\" },\n]\n"},
			[]string{"zensical.toml:4: index.md is already in line 2"},
		},
		"a navigation that cannot be found": {
			map[string]string{"zensical.toml": "[project]\n"},
			[]string{"zensical.toml: has no pages in nav = [ … ]"},
		},

		"3 spaces in a list": {
			page("1. 第一步", "", "   里面的一段", "", "2. 第二步"),
			[]string{"docs/login/connect.md:3: is indented by 3 spaces. Use 4"},
		},
		"2 spaces before a list in a list": {
			page("- 一", "  - 二"),
			[]string{"docs/login/connect.md:2: is indented by 2 spaces. Use 4"},
		},
		"6 spaces, code in a list in a list": {
			page("- 一", "    - 二", "", "      ```sh", "      ssh hop", "      ```"),
			[]string{"docs/login/connect.md:4: is indented by 6 spaces. Use 4 or 8"},
		},
		"3 spaces in a callout": {
			page("> [!NOTE]", "> 1. 一", ">", ">    里面的一段"),
			[]string{"docs/login/connect.md:4: is indented by 3 spaces"},
		},
		"the same in code": {page("```", "1. 一", "", "   段落", "```", "", "~~~sh", "  a", "```", "   b", "~~~"), nil},

		"bold text that ends with a full stop": {
			page("说明", "", "前面 **甲。**乙"),
			[]string{"docs/login/connect.md:3: GitHub does not make **甲。** bold, because it ends with 。 and 乙 follows"},
		},
		"bold code before a letter": {
			page("**`ssh hop`**执行"),
			[]string{"docs/login/connect.md:1: GitHub does not make **`ssh hop`** bold, because it ends with ` and 执 follows"},
		},
		"bold text that begins with a quote": {
			page("点**“保存”**。"),
			[]string{"docs/login/connect.md:1: GitHub does not make **“保存”** bold, because it begins with “ and 点 is before it"},
		},
		"bold text without an end": {
			page("**甲 乙"),
			[]string{"docs/login/connect.md:1: has a ** without a second one in the same line"},
		},
		"bold text that is fine": {page("**甲**乙，**丙。** 丁。**戊。**", "", "| **己。** |", "|---|", "", `\*\*庚。\*\*辛`), nil},
		"bold text in code":      {page("写成 `**甲。**乙` 不行", "", "``a ` **甲。**乙``", "", "```", "**甲。**乙", "```"), nil},

		"a list right after text": {
			page("有两种：", "- 一", "- 二"),
			[]string{"docs/login/connect.md:2: needs an empty line before it"},
		},
		"a list right after text that is not at the beginning": {
			page("# 标题", "", "说明", "", "有两种：", "分别是", "1. 一"),
			[]string{"docs/login/connect.md:7: needs an empty line before it"},
		},
		"a list right after text in a list": {
			page("- 一", "", "    有两种：", "    - 二"),
			[]string{"docs/login/connect.md:4: needs an empty line before it"},
		},
		"a list right after a quote": {
			page("> 引用", "- 一"),
			[]string{"docs/login/connect.md:2: needs an empty line before it"},
		},
		"a table right after a list": {
			page("- 一", "| 甲 |", "|---|"),
			[]string{"docs/login/connect.md:2: needs an empty line before it"},
		},
		"a list right after code": {
			page("```", "x", "```", "1. 一"),
			[]string{"docs/login/connect.md:4: needs an empty line before it"},
		},
		"lists where they are fine": {page("## 标题", "- 一", "- 二", "    - 三", "后面的话", "- 四", "", "段落 1. 不是列表", "**不是**列表", "", "> [!TIP]", "> - 五", "", "文字", "> 1. 六"), nil},

		"a dollar sign before a command": {
			page("```sh", "$ ssh hop", "```"),
			[]string{"docs/login/connect.md:2: has a $ before the command"},
		},
		"another name for sh": {
			page("```bash", "ssh hop", "```"),
			[]string{"docs/login/connect.md:1: write sh instead of bash"},
		},
		"output with a dollar sign": {page("```", "$ ssh hop", "```"), nil},
		"code that does not end": {
			page("说明", "", "```sh", "ssh hop"),
			[]string{"docs/login/connect.md:3: this code block does not end"},
		},

		"a callout that GitHub does not know": {
			page("> [!INFO]", "> 说明"),
			[]string{"docs/login/connect.md:1: [!INFO] is not one of NOTE, TIP, IMPORTANT, WARNING and CAUTION"},
		},
		"a callout with a title": {
			page("> [!NOTE] 标题", "> 说明"),
			[]string{"docs/login/connect.md:1: nothing can follow [!NOTE] in its line"},
		},
		"a callout in a list": {
			page("- 一", "", "    > [!NOTE]", "    > 说明"),
			[]string{"docs/login/connect.md:3: GitHub does not show a callout inside a list"},
		},
		"what only Zensical knows": {
			page("!!! note", "", "=== \"Linux\"", "", "??? tip"),
			[]string{"docs/login/connect.md:1: GitHub does not know !!!", "docs/login/connect.md:3: GitHub does not know ===", "docs/login/connect.md:5: GitHub does not know ???"},
		},

		"links that work on the site only": {
			page("[a](/login/connect/) [b](../login/connect/) [c](https://reorx.github.io/hop/login/connect/)"),
			[]string{"docs/login/connect.md:1: link to the .md file instead of /login/connect/", "docs/login/connect.md:1: link to the .md file instead of ../login/connect/", "docs/login/connect.md:1: link to the .md file instead of https://reorx.github.io/hop/login/connect/"},
		},
		"links that are fine": {page("[a](#b) [b](../index.md#c) [c](https://example.com/) `[d](/e/)`"), nil},

		"a screenshot with one color": {
			map[string]string{"docs/images/web-dark.png": "gone"},
			[]string{"docs/index.md:4: docs/images/web-dark.png does not exist", "docs/images/web-light.png: has no docs/images/web-dark.png"},
		},
		"a screenshot that is not there at all": {
			page("![人员](../images/people-light.png#gh-light-mode-only)", "![人员](../images/people-dark.png#gh-dark-mode-only)"),
			[]string{"docs/login/connect.md:1: docs/images/people-light.png does not exist", "docs/login/connect.md:2: docs/images/people-dark.png does not exist"},
		},
		"screenshots that no page uses": {
			map[string]string{"docs/images/people-light.png": "png", "docs/images/people-dark.png": "png"},
			[]string{"docs/images/people-dark.png: no page shows it", "docs/images/people-light.png: no page shows it"},
		},
		"a picture without a color in its name": {
			map[string]string{"docs/images/map.svg": "svg"},
			[]string{"docs/images/map.svg: the name must end with -light or -dark"},
		},
		"a picture somewhere else": {
			map[string]string{"docs/login/web-light.png": "png"},
			[]string{"docs/login/web-light.png: pictures belong in docs/images/"},
		},
		"a page that shows one color": {
			page("![网页](../images/web-light.png#gh-light-mode-only)"),
			[]string{"docs/login/connect.md:1: the next line must be ![网页](../images/web-dark.png#gh-dark-mode-only)"},
		},
		"a page that shows the dark one first": {
			page("![网页](../images/web-dark.png#gh-dark-mode-only)", "![网页](../images/web-light.png#gh-light-mode-only)"),
			[]string{"docs/login/connect.md:1: the line before must be ![网页](../images/web-light.png#gh-light-mode-only)", "docs/login/connect.md:2: the next line must be ![网页](../images/web-dark.png#gh-dark-mode-only)"},
		},
		"a page that shows both colors at once": {
			page("![网页](../images/web-light.png)", "![网页](../images/web-dark.png)"),
			[]string{"docs/login/connect.md:1: write ../images/web-light.png#gh-light-mode-only", "docs/login/connect.md:2: write ../images/web-dark.png#gh-dark-mode-only"},
		},
		"a picture from another site": {
			page("![图](https://example.com/a.png)"),
			[]string{"docs/login/connect.md:1: pictures must be in docs/images/, not https://example.com/a.png"},
		},
		"a README that shows a picture that is gone": {
			map[string]string{"README.md": "# hop\n\n<img src=\"docs/images/old-light.png\">\n"},
			[]string{"README.md:3: docs/images/old-light.png does not exist"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := must(check(siteWith(c.change)))
			ok := len(got) == len(c.want)
			for i := range min(len(got), len(c.want)) {
				ok = ok && strings.HasPrefix(got[i].String(), c.want[i])
			}
			if !ok {
				t.Errorf("got:\n%s\nwant:\n%s", joined(got), strings.Join(c.want, "\n"))
			}
		})
	}
}

func joined(problems []problem) string {
	var b strings.Builder
	for _, p := range problems {
		fmt.Fprintln(&b, p)
	}
	return b.String()
}

// words are what random pages are made of: everything that means something to a
// check, between things that do not.
var words = []string{"**", "**", "`", "甲", "乙", "a", " ", "。", "“", "”", "(", ")", "|", "- ", "1. ", "> ", "  ", "   ", "    ", "[!INFO]", "!!! ", "$ ", "\n", "\n", "\n\n", "[a](/b/)", "![a](b.png)", "\\"}

func randomText(r *rand.Rand, words []string) string {
	var b strings.Builder
	for range r.IntN(30) {
		b.WriteString(words[r.IntN(len(words))])
	}
	return b.String()
}

// Whatever a code block has in it, there is nothing to complain about, wherever
// the block is.
func TestNothingIsFoundInCode(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 5000 {
		text := randomText(r, words)
		indent := strings.Repeat("    ", r.IntN(3))
		fence := []string{"```", "~~~~", "````"}[r.IntN(3)]
		var b strings.Builder
		for line := range strings.SplitSeq(fence+"\n"+text+"\n"+fence, "\n") {
			b.WriteString(indent + line + "\n")
		}
		if got := checkPage("x.md", b.String(), newPictures()); len(got) > 0 {
			t.Fatalf("%q:\n%s", b.String(), joined(got))
		}
	}
}

// In a line with one piece of bold text, it is found exactly if GitHub would show
// the asterisks. This says when that is in another way than the check: with a space
// or punctuation on both sides, or without punctuation inside, it is always bold.
func TestBoldTextAnywhere(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	some := []string{"甲", "乙", "a", "7", "。", "，", "“", "”", "（", "）", ".", "`x`", "字"}
	isMark := func(s string) bool { return strings.Contains("。，“”（）.`x`", s) }
	for range 5000 {
		var in []string
		for range 1 + r.IntN(4) {
			in = append(in, some[r.IntN(len(some))])
		}
		before, after := some[r.IntN(len(some))], some[r.IntN(len(some))]
		if r.IntN(3) == 0 {
			before = " "
		}
		if r.IntN(3) == 0 {
			after = " "
		}
		opens := !isMark(in[0]) || before == " " || isMark(before)
		closes := !isMark(in[len(in)-1]) || after == " " || isMark(after)
		line := "字" + before + "**" + strings.Join(in, "") + "**" + after + "字"
		if got := checkPage("x.md", line+"\n", newPictures()); (len(got) == 0) != (opens && closes) {
			t.Fatalf("%q: opens %v, closes %v, got:\n%s", line, opens, closes, joined(got))
		}
	}
}

// Whatever a page says, no check panics, and every problem names a line of the page.
func TestAnyPageCanBeChecked(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for range 5000 {
		text := randomText(r, append([]string{"```", "~~~sh", "# "}, words...))
		lines := strings.Count(text, "\n") + 1
		for _, p := range checkPage("x.md", text, newPictures()) {
			if p.line < 1 || p.line > lines {
				t.Fatalf("%q has %d lines, but %s", text, lines, p)
			}
		}
	}
}
