package cli

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/reorx/hop/internal/ops"
)

// parsed is a command line taken apart, before anybody looks at the command.
type parsed struct {
	args  []string
	flags map[string][]string // without the dashes, with every value; "" for those without one
}

func (p parsed) has(flag string) bool { _, ok := p.flags[flag]; return ok }

// value is nil if the flag was not given.
func (p parsed) value(flag string) *string {
	if v := p.flags[flag]; len(v) > 0 {
		return &v[0]
	}
	return nil
}

type flagKind int

const (
	alone   flagKind = iota + 1
	oneWord          // takes the next word
	allRest          // takes the rest of the line as it is
)

// Every flag takes the same kind of value in all commands that have it, so a line
// can be taken apart without knowing the command. Which flags can be repeated is up
// to the command.
var flagKinds = map[string]flagKind{
	"all": alone, "json": alone, "qr": alone, "help": alone, "admin": alone, "member": alone,
	"group": oneWord, "until": oneWord, "user": oneWord, "since": oneWord, "machine": oneWord,
	"address": oneWord, "alert-after": oneWord,
	"note": allRest,
}

// usageError is a mistake in the command line.
type usageError struct{ message string }

func (e *usageError) Error() string { return e.message }

func misuse(format string, args ...any) error { return &usageError{fmt.Sprintf(format, args...)} }

// parse splits a line at white space. ssh has already lost the quotes, so they
// have no meaning here. After a mistake it goes on, because --json may still
// follow, and returns the first one.
func parse(line string) (parsed, error) {
	p := parsed{flags: map[string][]string{}}
	var first error
	for {
		line = strings.TrimLeftFunc(line, unicode.IsSpace)
		if line == "" {
			return p, first
		}
		var word string
		word, line = cutWord(line)
		var err error
		if strings.HasPrefix(word, "-") {
			line, err = p.flag(word, line)
		} else {
			err = checkDash(word)
			p.args = append(p.args, word)
		}
		if first == nil {
			first = err
		}
	}
}

// flag records one flag and returns what is left of the line after its value.
func (p parsed) flag(word, rest string) (string, error) {
	name, value, joined := strings.Cut(strings.TrimPrefix(word, "--"), "=")
	kind := flagKinds[name]
	if word == "-h" {
		name, kind = "help", alone
	} else if !strings.HasPrefix(word, "--") {
		kind = 0
	}
	var err error
	switch {
	case kind == 0:
		return rest, misuse("没有 %s 这个选项", quote(word))
	case kind == alone && joined:
		err = misuse("--%s 后面不能带值", name)
	case kind == allRest && joined:
		value, rest = value+rest, ""
	case kind == allRest:
		_, size := utf8.DecodeRuneInString(rest) // the one space that ends "--note"
		value, rest = rest[size:], ""
	case kind == oneWord && !joined:
		value, rest = nextValue(rest)
	}
	if kind == oneWord && value == "" {
		return rest, misuse("--%s 后面要写%s", name, flagValues[name])
	}
	p.flags[name] = append(p.flags[name], value)
	return rest, err
}

// nextValue is "" if the next word is another flag. A single dash is a value: it
// removes a group.
func nextValue(line string) (value, rest string) {
	value, rest = cutWord(strings.TrimLeftFunc(line, unicode.IsSpace))
	if strings.HasPrefix(value, "--") {
		return "", line
	}
	return value, rest
}

func cutWord(line string) (word, rest string) {
	if i := strings.IndexFunc(line, unicode.IsSpace); i >= 0 {
		return line[:i], line[i:]
	}
	return line, ""
}

// checkDash catches flags with a dash that a chat program or an input method has
// made longer.
func checkDash(word string) error {
	if c, _ := utf8.DecodeRuneInString(word); unicode.Is(unicode.Dash, c) {
		return misuse("%s 开头的不是减号。选项以两个英文减号开头，例如 --json", quote(word))
	}
	return nil
}

// quote shortens what the user wrote for a message. Making it safe to show is up
// to explain, for every message.
func quote(words string) string {
	const limit = 40
	if short := ops.Shorten(words, limit); short != words {
		return short + "…"
	}
	return words
}
