package docs

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// covered is a kind of thing that people meet when they use hop. The code has all
// of them, and one page has to explain every one.
type covered struct {
	what string // for the name of the test
	page string
	how  string                       // where the page lists them
	find func(lines []line) []entry   // what the page lists
	from []func(repo *code) []meeting // what the code has
}

// meeting is a text or a name that the code has. In the text, … stands for what is
// different every time, such as the name of a machine.
type meeting struct {
	text string
	file string
	line int
	from string // the function, or what the constants begin with
}

// entry is what a page lists, and in which line.
type entry struct {
	text string
	n    int
}

var coverage = []covered{
	{"states", "docs/machines/status.md", "a table with 状态 as its first heading", keysOf("状态"), []func(*code) []meeting{
		textsIn("internal/text/text.go", "State"),
	}},
	{"refusals", "docs/login/troubleshooting.md", "a heading that is only the message, in backticks", messageHeadings, []func(*code) []meeting{
		textsIn("internal/sshd/person.go", "unknown"),
		textsIn("internal/sshd/person.go", "whyNotActive"),
		textsIn("internal/sshd/person.go", "explain"),
		textsIn("internal/sshd/person.go", "explainOffline"),
		argumentsOf("internal/sshd/person.go", "connect", "notReachable"),
	}},
	{"settings", "docs/reference/settings.md", "a table with 设置 as its first heading, both as --name and as HOP_NAME", keysOf("设置"), []func(*code) []meeting{
		flagsIn("cmd/hop/datadir.go", "dataDirFlag"),
		flagsIn("cmd/hop/serve.go", "runServe"),
		flagsIn("cmd/hop/serve.go", "notifyFlags"),
	}},
	{"alerts", "docs/deploy/alerts.md", "a table with 写法 as its first heading", keysOf("写法"), []func(*code) []meeting{
		constants("internal/store/alerts.go", "Alert"),
	}},
	{"records", "docs/reference/json.md", "a table with kind as its first heading", keysOf("kind"), []func(*code) []meeting{
		constants("internal/store/events.go", "Event"),
	}},
}

// check compares both ways. What only the page has is out of date, or the code has
// got another name and is not read any more.
func (c covered) check(repo fs.FS) (out []problem, err error) {
	text, err := fs.ReadFile(repo, c.page)
	if err != nil {
		return nil, err
	}
	entries := c.find((&pageCheck{name: c.page}).split(string(text)))
	source := &code{repo: repo}
	var all []meeting
	for _, read := range c.from {
		all = append(all, read(source)...)
	}
	if source.err != nil {
		return nil, fmt.Errorf("%w. If it only has another name now, change it in internal/docs/coverage_test.go too", source.err)
	}
	for _, m := range all {
		if !slices.ContainsFunc(entries, func(e entry) bool { return m.is(e.text) }) {
			out = append(out, problem{c.page, 0, fmt.Sprintf("does not explain “%s”, which is in %s:%d (%s). Add it to %s", m.text, m.file, m.line, m.from, c.how)})
		}
	}
	for _, e := range entries {
		if !slices.ContainsFunc(all, func(m meeting) bool { return m.is(e.text) }) {
			out = append(out, problem{c.page, e.n, fmt.Sprintf("explains “%s”, but it is not in %s any more. Take it out, or correct the text", e.text, strings.Join(placesOf(all), ", "))})
		}
	}
	return out, nil
}

func placesOf(all []meeting) (places []string) {
	for _, m := range all {
		if place := m.file + " (" + m.from + ")"; !slices.Contains(places, place) {
			places = append(places, place)
		}
	}
	return places
}

func (m meeting) is(text string) bool {
	parts := strings.Split(m.text, "…")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	return regexp.MustCompile("^" + strings.Join(parts, ".+") + "$").MatchString(text)
}

// ---- What the pages list ----

var inCode = regexp.MustCompile("`([^`]+)`")

// keysOf finds the first cells of the tables whose first heading is this one.
func keysOf(heading string) func([]line) []entry {
	return func(lines []line) (out []entry) {
		inside := false
		for i, l := range lines {
			if l.code || !strings.HasPrefix(l.text, "|") {
				inside = false
				continue
			}
			key := strings.TrimSpace(strings.Split(l.text, "|")[1])
			switch {
			case i+1 < len(lines) && strings.HasPrefix(lines[i+1].text, "|--"):
				inside = strings.Trim(key, "`") == heading
			case !inside || strings.HasPrefix(key, "--"):
			case inCode.MatchString(key):
				for _, m := range inCode.FindAllStringSubmatch(key, -1) {
					out = append(out, entry{m[1], l.n})
				}
			default:
				out = append(out, entry{strings.Trim(key, "*"), l.n})
			}
		}
		return out
	}
}

var messageHeading = regexp.MustCompile("^#{2,6} `([^`]+)`$")

func messageHeadings(lines []line) (out []entry) {
	for _, l := range lines {
		if m := messageHeading.FindStringSubmatch(l.text); m != nil && !l.code {
			out = append(out, entry{m[1], l.n})
		}
	}
	return out
}

// ---- What the code has ----

// code reads Go files. Whatever is not found where it should be is an error, so
// that nothing goes unnoticed after something has been renamed.
type code struct {
	repo  fs.FS
	files token.FileSet
	err   error
}

func (c *code) fail(format string, args ...any) {
	if c.err == nil {
		c.err = fmt.Errorf(format, args...)
	}
}

func (c *code) parse(name string) *ast.File {
	text, err := fs.ReadFile(c.repo, name)
	if err == nil {
		var file *ast.File
		if file, err = parser.ParseFile(&c.files, name, text, parser.SkipObjectResolution); err == nil {
			return file
		}
	}
	c.fail("cannot read %s: %v", name, err)
	return &ast.File{}
}

func (c *code) function(file, name string) ast.Node {
	for _, d := range c.parse(file).Decls {
		if f, ok := d.(*ast.FuncDecl); ok && f.Name.Name == name {
			return f
		}
	}
	c.fail("%s has no function %s", file, name)
	return &ast.Ident{}
}

func (c *code) meet(at ast.Node, file, from, text string) meeting {
	return meeting{text, file, c.files.Position(at.Pos()).Line, from}
}

// someOf reports it if there is nothing at all.
func (c *code) someOf(all []meeting, file, from string) []meeting {
	if len(all) == 0 {
		c.fail("%s has nothing for the documentation in %s", file, from)
	}
	return all
}

// textsIn finds the texts for people in a function. What it logs and how it writes
// the time are none.
func textsIn(file, function string) func(*code) []meeting {
	return func(c *code) (out []meeting) {
		ast.Inspect(c.function(file, function), func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				if s, ok := n.Fun.(*ast.SelectorExpr); ok {
					if x, ok := s.X.(*ast.Ident); s.Sel.Name == "Format" || ok && x.Name == "slog" {
						return false
					}
				}
			case *ast.BinaryExpr, *ast.BasicLit:
				if s := phrase(n.(ast.Expr)); strings.Trim(s, "… ") != "" {
					out = append(out, c.meet(n, file, function, s))
				}
				return false
			}
			return true
		})
		return c.someOf(out, file, function)
	}
}

// argumentsOf finds the texts that a function gives to another one.
func argumentsOf(file, function, called string) func(*code) []meeting {
	return func(c *code) (out []meeting) {
		ast.Inspect(c.function(file, function), func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && len(call.Args) == 1 {
				if f, ok := call.Fun.(*ast.Ident); ok && f.Name == called {
					out = append(out, c.meet(call, file, function, phrase(call.Args[0])))
				}
			}
			return true
		})
		return c.someOf(out, file, function)
	}
}

var verb = regexp.MustCompile(`%[a-z]`)

// phrase puts … for everything that is not written in the code. It is empty for
// what is not a text, such as a comparison.
func phrase(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.BasicLit:
		if s, err := strconv.Unquote(e.Value); err == nil && e.Kind == token.STRING {
			return verb.ReplaceAllString(s, "…")
		}
		return ""
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return ""
		}
		return strings.ReplaceAll(phrase(e.X)+phrase(e.Y), "……", "…")
	}
	return "…"
}

// flagsIn finds the settings that a function defines, in both of the ways that they
// can be given.
func flagsIn(file, function string) func(*code) []meeting {
	return func(c *code) (out []meeting) {
		ast.Inspect(c.function(file, function), func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 3 {
				return true
			}
			on, ok := call.Fun.(*ast.SelectorExpr)
			if x, isName := on.X.(*ast.Ident); !ok || !isName || x.Name != "fs" {
				return true
			}
			name := phrase(call.Args[0])
			out = append(out, c.meet(call, file, function, "--"+name),
				c.meet(call, file, function, "HOP_"+strings.ToUpper(strings.ReplaceAll(name, "-", "_"))))
			return true
		})
		return c.someOf(out, file, function)
	}
}

// constants finds the values of the constants whose names begin with prefix.
func constants(file, prefix string) func(*code) []meeting {
	return func(c *code) (out []meeting) {
		for _, d := range c.parse(file).Decls {
			d, ok := d.(*ast.GenDecl)
			if !ok || d.Tok != token.CONST {
				continue
			}
			for _, s := range d.Specs {
				if s := s.(*ast.ValueSpec); len(s.Values) == 1 && strings.HasPrefix(s.Names[0].Name, prefix) {
					out = append(out, c.meet(s, file, prefix+"…", phrase(s.Values[0])))
				}
			}
		}
		return c.someOf(out, file, prefix+"…")
	}
}

// ---- Tests ----

func TestCoverage(t *testing.T) {
	for _, c := range coverage {
		t.Run(c.what, func(t *testing.T) {
			problems, err := c.check(os.DirFS("../.."))
			if err != nil {
				t.Fatalf("cannot compare %s with the code: %v", c.page, err)
			}
			for _, p := range problems {
				t.Error(p)
			}
		})
	}
}

// Everything that a page explains is taken out once, to see that this is noticed.
func TestWhatIsNotExplainedIsFound(t *testing.T) {
	for _, c := range coverage {
		t.Run(c.what, func(t *testing.T) {
			repo := copyFor(t, c)
			whole := string(repo[c.page].Data)
			entries := c.find((&pageCheck{name: c.page}).split(whole))
			if len(entries) < 6 {
				t.Fatalf("the page lists only %d", len(entries))
			}
			for _, e := range entries {
				lines := strings.Split(whole, "\n")
				repo[c.page] = &fstest.MapFile{Data: []byte(strings.Join(slices.Delete(lines, e.n-1, e.n), "\n"))}
				if !slices.ContainsFunc(must(c.check(repo)), func(p problem) bool {
					return p.file == c.page && strings.Contains(p.what, "does not explain") && strings.Contains(p.what, ".go:")
				}) {
					t.Errorf("nobody notices that %s does not explain %q any more", c.page, e.text)
				}
			}
		})
	}
}

// Everything that is read is renamed once. Then it is either not found, or the page
// explains something that is not there.
func TestWhatIsRenamedIsFound(t *testing.T) {
	for _, r := range []struct{ what, file, old, new, says string }{
		{"states", "internal/text/text.go", "func State(", "func Status(", "internal/text/text.go has no function State"},
		{"refusals", "internal/sshd/person.go", ") unknown(", ") notThere(", "internal/sshd/person.go has no function unknown"},
		{"refusals", "internal/sshd/person.go", ") whyNotActive(", ") inactive(", "has no function whyNotActive"},
		{"refusals", "internal/sshd/person.go", ") explain(", ") tell(", "has no function explain"},
		{"refusals", "internal/sshd/person.go", ") explainOffline(", ") offline(", "has no function explainOffline"},
		{"refusals", "internal/sshd/person.go", ") connect(", ") patch(", "has no function connect"},
		{"settings", "cmd/hop/datadir.go", "func dataDirFlag(", "func dirFlag(", "cmd/hop/datadir.go has no function dataDirFlag"},
		{"settings", "cmd/hop/serve.go", "func runServe(", "func serveAll(", "has no function runServe"},
		{"settings", "cmd/hop/serve.go", "func notifyFlags(", "func alertFlags(", "has no function notifyFlags"},
		{"alerts", "internal/store/alerts.go", "AlertLogin ", "NoticeLogin ", "docs/deploy/alerts.md:0: explains “login”, but it is not in internal/store/alerts.go (Alert…) any more"},
		{"records", "internal/store/events.go", "EventKicked ", "RecordKicked ", "docs/reference/json.md:0: explains “kicked”, but it is not in internal/store/events.go (Event…) any more"},
	} {
		t.Run(r.what+" "+r.old, func(t *testing.T) {
			c := coverage[slices.IndexFunc(coverage, func(c covered) bool { return c.what == r.what })]
			repo := copyFor(t, c)
			text := string(repo[r.file].Data)
			if !strings.Contains(text, r.old) {
				t.Fatalf("%s has no %q", r.file, r.old)
			}
			repo[r.file] = &fstest.MapFile{Data: []byte(strings.Replace(text, r.old, r.new, 1))}
			problems, err := c.check(repo)
			said := fmt.Sprint(err)
			for _, p := range problems {
				p.line = min(p.line, 0) // it moves with the text of the page
				said += "\n" + fmt.Sprintf("%s:%d: %s", p.file, p.line, p.what)
			}
			if !strings.Contains(said, r.says) {
				t.Errorf("got %s\nwant %s", said, r.says)
			}
		})
	}
}

// copyFor has the files that one check reads.
func copyFor(t *testing.T, c covered) fstest.MapFS {
	repo, out := os.DirFS("../.."), fstest.MapFS{}
	for _, name := range []string{c.page, "internal/text/text.go", "internal/sshd/person.go", "cmd/hop/datadir.go", "cmd/hop/serve.go", "internal/store/alerts.go", "internal/store/events.go"} {
		out[name] = &fstest.MapFile{Data: must(fs.ReadFile(repo, name))}
	}
	if problems := must(c.check(out)); len(problems) > 0 {
		t.Skipf("first put right what TestCoverage says, such as %s", problems[0])
	}
	return out
}
