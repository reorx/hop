package docs

import (
	"cmp"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// problem is something to put right in a file of the site.
type problem struct {
	file string
	line int // 0 is the whole file
	what string
}

func (p problem) String() string {
	if p.line == 0 {
		return p.file + ": " + p.what
	}
	return fmt.Sprintf("%s:%d: %s", p.file, p.line, p.what)
}

// check looks at the whole site. repo is the root of the repository.
func check(repo fs.FS) ([]problem, error) {
	var pages []string
	pics := newPictures()
	err := fs.WalkDir(repo, "docs", func(name string, d fs.DirEntry, err error) error {
		switch {
		case err != nil || d.IsDir():
		case path.Ext(name) == ".md":
			pages = append(pages, name)
		case !strings.HasPrefix(name, "docs/style/") && isPicture(name):
			pics.files[name] = true
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	config, err := fs.ReadFile(repo, "zensical.toml")
	if err != nil {
		return nil, err
	}
	out := checkNav(string(config), pages)
	for _, name := range pages {
		text, err := fs.ReadFile(repo, name)
		if err != nil {
			return nil, err
		}
		out = append(out, checkPage(name, string(text), pics)...)
	}
	out = append(out, pics.check()...)
	readme, err := fs.ReadFile(repo, "README.md")
	if err != nil {
		return nil, err
	}
	return append(out, pics.checkReadme(string(readme))...), nil
}

var navPage = regexp.MustCompile(`"[^"]+"\s*=\s*"([^"]+\.md)"`)

// checkNav compares the navigation with the files. Zensical says nothing about
// either difference: a page that is not in the navigation is published all the same.
func checkNav(config string, pages []string) (out []problem) {
	const file = "zensical.toml"
	at := map[string]int{} // the line of every page
	inside := false
	for i, line := range strings.Split(config, "\n") {
		n := i + 1
		inside = inside || strings.HasPrefix(line, "nav = [")
		if !inside || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		for _, m := range navPage.FindAllStringSubmatch(line, -1) {
			switch name := m[1]; {
			case at[name] != 0:
				out = append(out, problem{file, n, fmt.Sprintf("%s is already in line %d. Every page is in the navigation once", name, at[name])})
			case !slices.Contains(pages, "docs/"+name):
				out = append(out, problem{file, n, "docs/" + name + " does not exist. Write it, or take this line out of nav"})
				fallthrough
			default:
				at[name] = n
			}
		}
		if strings.HasPrefix(line, "]") {
			break
		}
	}
	if len(at) == 0 {
		return []problem{{file, 0, "has no pages in nav = [ … ], so nothing can be compared with docs/"}}
	}
	for _, page := range pages {
		if name := strings.TrimPrefix(page, "docs/"); at[name] == 0 {
			out = append(out, problem{page, 0, fmt.Sprintf(`is not in the navigation. Add { "…" = "%s" } to nav in zensical.toml. A draft does not belong in docs/, because every .md file there is published`, name)})
		}
	}
	return out
}

// pictures are the files in docs/ that are pictures, and those of them that a page
// shows.
type pictures struct{ files, shown map[string]bool }

func newPictures() *pictures { return &pictures{map[string]bool{}, map[string]bool{}} }

func isPicture(name string) bool {
	return slices.Contains([]string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".svg"}, strings.ToLower(path.Ext(name)))
}

const pictureDir = "docs/images/"

// other is the name of the same picture in the other color, and what a page writes
// after the name of this one. It is empty if the name does not say the color.
func other(name string) (twin, fragment string) {
	ext := path.Ext(name)
	if stem, ok := strings.CutSuffix(name, "-light"+ext); ok {
		return stem + "-dark" + ext, "#gh-light-mode-only"
	}
	if stem, ok := strings.CutSuffix(name, "-dark"+ext); ok {
		return stem + "-light" + ext, "#gh-dark-mode-only"
	}
	return "", ""
}

// check comes after all pages.
func (p *pictures) check() (out []problem) {
	add := func(name, what string) { out = append(out, problem{name, 0, what}) }
	for _, name := range slices.Sorted(maps.Keys(p.files)) {
		if !strings.HasPrefix(name, pictureDir) {
			add(name, "pictures belong in "+pictureDir)
			continue
		}
		switch twin, _ := other(name); {
		case twin == "":
			add(name, "the name must end with -light or -dark, and there must be one of each")
		case !p.files[twin]:
			add(name, fmt.Sprintf("has no %s. Every picture is there for light and for dark; make docs-shots takes the screenshots again", twin))
		case !p.shown[name]:
			add(name, "no page shows it. Show it, or delete the file")
		}
	}
	return out
}

var inReadme = regexp.MustCompile(`docs/images/[\w.-]+`)

// checkReadme is needed because Zensical does not read README.md.
func (p *pictures) checkReadme(text string) (out []problem) {
	for i, line := range strings.Split(text, "\n") {
		for _, name := range inReadme.FindAllString(line, -1) {
			if !p.files[name] {
				out = append(out, problem{"README.md", i + 1, name + " does not exist"})
			}
		}
	}
	return out
}

// pageCheck goes through one page.
type pageCheck struct {
	name  string
	pics  *pictures
	lines []line
	out   []problem
}

func checkPage(name, text string, pics *pictures) []problem {
	p := &pageCheck{name: name, pics: pics}
	p.lines = p.split(text)
	for i, l := range p.lines {
		if l.code {
			continue
		}
		p.indentation(l)
		p.emptyLineBefore(i)
		p.callout(l)
		p.zensicalOnly(l)
		p.bold(l)
		p.links(l)
		p.shows(i)
	}
	slices.SortStableFunc(p.out, func(a, b problem) int { return cmp.Compare(a.line, b.line) })
	return p.out
}

func (p *pageCheck) add(l line, format string, args ...any) {
	p.out = append(p.out, problem{p.name, l.n, fmt.Sprintf(format, args...)})
}

// line is one line of a page, without the > of quotes.
type line struct {
	n      int
	indent int    // of the line, or of the innermost quote in it
	before int    // the indent of the quote
	quoted bool   // the line begins with >
	text   string // what comes after the indent
	bare   string // text without what is in inline code, just as long
	code   bool   // inside of a code block, or the end of one
}

func (l line) empty() bool { return !l.code && l.text == "" }

func indented(s string) (int, string) {
	rest := strings.TrimLeft(s, " ")
	return len(s) - len(rest), strings.TrimRight(rest, " \r")
}

func newLine(n int, raw string) line {
	l := line{n: n}
	l.indent, l.text = indented(strings.ReplaceAll(raw, "\t", "    "))
	for strings.HasPrefix(l.text, ">") {
		if !l.quoted {
			l.before = l.indent
		}
		l.quoted = true
		l.indent, l.text = indented(strings.TrimPrefix(l.text[1:], " "))
	}
	l.bare = withoutCode(l.text)
	return l
}

var (
	fence     = regexp.MustCompile("^(`{3,}|~{3,})\\s*([^`]*)$")
	otherName = []string{"bash", "shell", "zsh", "console"}
)

// split finds out which lines are code, and checks the code blocks on the way.
func (p *pageCheck) split(text string) (lines []line) {
	var open *line // the first line of the code block
	var marks, lang string
	for i, raw := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		l := newLine(i+1, raw)
		if open != nil {
			l.code = true
			if rest := strings.TrimLeft(l.text, marks[:1]); rest == "" && len(l.text) >= len(marks) {
				open = nil
			} else if lang == "sh" && strings.HasPrefix(l.text, "$ ") {
				p.add(l, "has a $ before the command. Leave it out, or the copy button copies it too. What a command prints goes into a block of its own, without sh")
			}
		} else if m := fence.FindStringSubmatch(l.text); m != nil {
			open, marks, lang = &l, m[1], strings.TrimSpace(m[2])
			if slices.Contains(otherName, lang) {
				p.add(l, "write sh instead of %s, as on all pages", lang)
			}
		}
		lines = append(lines, l)
	}
	if open != nil {
		p.add(*open, "this code block does not end. It needs a line with %s", marks)
	}
	return lines
}

// indentation: Zensical wants 4 spaces for what belongs to a list item. With 2 or
// 3 the list falls apart, although GitHub shows it well.
func (p *pageCheck) indentation(l line) {
	for _, n := range []int{l.before, l.indent} {
		if n%4 == 0 || l.text == "" {
			continue
		}
		use := "4"
		if n > 4 {
			use = fmt.Sprintf("%d or %d", n/4*4, n/4*4+4)
		}
		p.add(l, "is indented by %d spaces. Use %s for what belongs to a list item, or the list falls apart on the site", n, use)
	}
}

var (
	listItem = regexp.MustCompile(`^([-*+]|\d+[.)])( |$)`)
	heading  = regexp.MustCompile(`^#{1,6} `)
)

// emptyLineBefore: without an empty line, Zensical takes a list or a table for a
// part of the text above it.
func (p *pageCheck) emptyLineBefore(i int) {
	l := p.lines[i]
	table := strings.HasPrefix(l.text, "|")
	if i == 0 || !table && !listItem.MatchString(l.text) {
		return
	}
	above := p.lines[i-1]
	begins := above.empty() || !above.code && (heading.MatchString(above.text) || callout.MatchString(above.text)) || l.quoted && !above.quoted
	if begins || table && strings.HasPrefix(above.text, "|") || !table && p.inList(i-1) {
		return
	}
	what := "list"
	if table {
		what = "table"
	}
	p.add(l, "needs an empty line before it, or the site shows this %s as plain text", what)
}

// inList says whether a line is a list item or goes on with the text of one.
func (p *pageCheck) inList(i int) bool {
	for _, l := range slices.Backward(p.lines[:i+1]) {
		if l.empty() || l.code {
			return false
		}
		if listItem.MatchString(l.text) {
			return true
		}
	}
	return false
}

var (
	callout  = regexp.MustCompile(`^\[!(\w+)\](.*)$`)
	callouts = []string{"NOTE", "TIP", "IMPORTANT", "WARNING", "CAUTION"}
)

func (p *pageCheck) callout(l line) {
	m := callout.FindStringSubmatch(l.text)
	if !l.quoted || m == nil {
		return
	}
	switch {
	case !slices.Contains(callouts, m[1]):
		p.add(l, "[!%s] is not one of NOTE, TIP, IMPORTANT, WARNING and CAUTION, in capitals", m[1])
	case m[2] != "":
		p.add(l, "nothing can follow [!%s] in its line, or GitHub shows a plain quote. Put the text on the next line, after >", m[1])
	case l.before > 0:
		p.add(l, "GitHub does not show a callout inside a list. Put it after the list, or write a plain sentence")
	}
}

func (p *pageCheck) zensicalOnly(l line) {
	for _, mark := range []string{"!!!", "???", "==="} {
		if strings.HasPrefix(l.text, mark+" ") || strings.HasPrefix(l.text, mark+"+ ") {
			p.add(l, "GitHub does not know %s. Use > [!NOTE] for a callout, and headings instead of tabs", mark)
		}
	}
}

// withoutCode replaces what is between backticks, and characters after a backslash,
// by letters. The rest stays where it is.
func withoutCode(s string) string {
	b := []byte(s)
	blank := func(from, to int) {
		for i := from; i < to; i++ {
			b[i] = 'x'
		}
	}
	for i := 0; i < len(b); {
		switch {
		case b[i] == '\\' && i+1 < len(b) && b[i+1] < 0x80:
			blank(i, i+2)
			i += 2
		case b[i] == '`':
			n := run(b[i:], '`')
			from := i + n
			i = from
			for end := from; end < len(b); {
				m := run(b[end:], '`')
				if m == n {
					blank(from, end)
					i = end + n
					break
				}
				end += max(m, 1)
			}
		default:
			i++
		}
	}
	return string(b)
}

// run is how often s begins with c.
func run(s []byte, c byte) (n int) {
	for n < len(s) && s[n] == c {
		n++
	}
	return n
}

var stars = regexp.MustCompile(`\*{2,}`)

// bold finds the ** that GitHub shows as they are. Between a letter and a
// punctuation mark they mean nothing if the mark is on the inner side.
func (p *pageCheck) bold(l line) {
	marks := stars.FindAllStringIndex(l.bare, -1)
	for ; len(marks) >= 2; marks = marks[2:] {
		open, end := marks[0], marks[1]
		first, last := firstRune(l.bare[open[1]:]), lastRune(l.bare[:end[0]])
		before, after := lastRune(l.bare[:open[0]]), firstRune(l.bare[end[1]:])
		whole := l.text[open[0]:end[1]]
		if isMark(first) && isWord(before) {
			p.add(l, "GitHub does not make %s bold, because it begins with %c and %c is before it. Move %c out of the bold text, or put a space or a punctuation mark before it", whole, first, before, first)
		}
		if isMark(last) && isWord(after) {
			p.add(l, "GitHub does not make %s bold, because it ends with %c and %c follows. Move %c out of the bold text, or put a space or a punctuation mark after it", whole, last, after, last)
		}
	}
	if len(marks) == 1 {
		p.add(l, "has a ** without a second one in the same line")
	}
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return ' '
}

func lastRune(s string) (last rune) {
	last = ' '
	for _, r := range s {
		last = r
	}
	return last
}

// isMark is what GitHub takes for punctuation: with ASCII, the symbols too.
func isMark(r rune) bool { return unicode.IsPunct(r) || r < 0x80 && unicode.IsSymbol(r) }
func isWord(r rune) bool { return !isMark(r) && !unicode.IsSpace(r) }

const published = "https://reorx.github.io/hop"

var (
	link     = regexp.MustCompile(`(!?)\[[^\]]*\]\(([^)\s]+)[^)]*\)`)
	elsewhere = regexp.MustCompile(`^[a-z]+:`)
)

// links finds those that Zensical does not complain about, although they are
// broken on GitHub or on the site.
func (p *pageCheck) links(l line) {
	for _, m := range link.FindAllStringSubmatch(l.bare, -1) {
		target, _, _ := strings.Cut(m[2], "#")
		switch {
		case m[1] != "", target == "", path.Ext(target) == ".md" && target[0] != '/' && !elsewhere.MatchString(target):
		case elsewhere.MatchString(target) && !strings.HasPrefix(target, published):
		default:
			p.add(l, "link to the .md file instead of %s, such as ../login/setup.md", m[2])
		}
	}
}

// shows checks the pictures of a line. Every one is written twice, in light and in
// dark, in two lines.
func (p *pageCheck) shows(i int) {
	l := p.lines[i]
	for _, m := range link.FindAllStringSubmatchIndex(l.bare, -1) {
		if m[2] == m[3] { // not a picture
			continue
		}
		whole := l.text[m[0]:m[1]]
		target, fragment, _ := strings.Cut(l.text[m[4]:m[5]], "#")
		name := path.Join(path.Dir(p.name), target)
		twin, want := other(target)
		switch {
		case elsewhere.MatchString(target) || !strings.HasPrefix(name, pictureDir):
			p.add(l, "pictures must be in %s, not %s", pictureDir, target)
			continue
		case !p.pics.files[name]:
			p.add(l, "%s does not exist. make docs-shots takes the screenshots", name)
			continue
		case twin == "": // the file has the same problem
			continue
		case "#"+fragment != want:
			p.add(l, "write %s%s, or both pictures are shown at once", target, want)
			p.pics.shown[name] = true
			continue
		}
		p.pics.shown[name] = true
		_, twinWant := other(twin)
		pair := strings.Replace(whole, target+want, twin+twinWant, 1)
		if strings.Contains(target, "-light.") {
			if i+1 == len(p.lines) || !strings.Contains(p.lines[i+1].text, pair) {
				p.add(l, "the next line must be %s", pair)
			}
		} else if i == 0 || !strings.Contains(p.lines[i-1].text, pair) {
			p.add(l, "the line before must be %s", pair)
		}
	}
}
