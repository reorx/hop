package cli

import (
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	flags := func(pairs ...string) map[string][]string {
		m := map[string][]string{}
		for i := 0; i < len(pairs); i += 2 {
			m[pairs[i]] = append(m[pairs[i]], pairs[i+1])
		}
		return m
	}
	for line, want := range map[string]parsed{
		"":                      {nil, flags()},
		"  \t ":                 {nil, flags()},
		"ls":                    {[]string{"ls"}, flags()},
		"ls --all --json":       {[]string{"ls"}, flags("all", "", "json", "")},
		"  show   vendor-a ":    {[]string{"show", "vendor-a"}, flags()},
		"show\u3000vendor-a":    {[]string{"show", "vendor-a"}, flags()},
		"person ls -h":          {[]string{"person", "ls"}, flags("help", "")},
		"set a --group east":    {[]string{"set", "a"}, flags("group", "east")},
		"set a --group=east":    {[]string{"set", "a"}, flags("group", "east")},
		"set a --group -":       {[]string{"set", "a"}, flags("group", "-")},
		"set --until never a":   {[]string{"set", "a"}, flags("until", "never")},
		"set a --note 3 楼  --x": {[]string{"set", "a"}, flags("note", "3 楼  --x")},
		"set a --note":          {[]string{"set", "a"}, flags("note", "")},
		"set a --note ":         {[]string{"set", "a"}, flags("note", "")},
		"set a --note=x --json": {[]string{"set", "a"}, flags("note", "x --json")},
		"set a --note --json":   {[]string{"set", "a"}, flags("note", "--json")},

		"grant a --group x --machine m --group=y": {[]string{"grant", "a"}, flags("group", "x", "group", "y", "machine", "m")},
	} {
		if got, err := parse(line); err != nil || !slices.Equal(got.args, want.args) || !maps.EqualFunc(got.flags, want.flags, slices.Equal) {
			t.Errorf("%q: %+v, %v", line, got, err)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for line, want := range map[string]string{
		"ls --nonsense":              "没有 --nonsense 这个选项",
		"ls -a":                      "没有 -a 这个选项",
		"ls --":                      "没有 -- 这个选项",
		"ls —json":                   "两个英文减号",
		"ls ––json":                  "两个英文减号",
		"ls --all=yes":               "--all 后面不能带值",
		"invite a --until":           "--until 后面要写",
		"invite a --group --until x": "--group 后面要写",
		"invite a --group= b":        "--group 后面要写",
	} {
		if _, err := parse(line); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", line, err, want)
		}
	}
	for line, want := range map[string]string{
		"ls --json --json":                             "--json 写了两次",
		"--json --json":                                "--json 写了两次",
		"invite a --group x --group y --note z":        "--group 写了两次",
		"grant a --group x --group y --all --all":      "grant 没有 --all 这个选项",
		"ungrant a --all --all":                        "--all 写了两次",
		"person set a --member --group x --member":     "--member 写了两次",
		"keys --machine a --machine b":                 "--machine 写了两次",
		"grant a --machine x --machine y b":            "多余的内容：b",
		"person set a --member --group x --group x --": "没有 -- 这个选项",
	} {
		if _, _, err := understand(line, false); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", line, err, want)
		}
	}
	// The mistake does not hide that the answer should be JSON.
	for _, line := range []string{"ls --nonsense --json", "ls --json --since", "ls --group --json"} {
		if got, err := parse(line); err == nil || !got.has("json") {
			t.Errorf("%q: %+v, %v", line, got, err)
		}
	}
}

// What stands after --note is the note, byte by byte.
func TestNotesAreKeptAsTheyAre(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	for range 20000 {
		note := randomLine(random)
		for _, option := range []string{"--note ", "--note="} {
			got, err := parse("set vendor-a --until never " + option + note)
			if err != nil || *got.value("note") != note || *got.value("until") != "never" || !slices.Equal(got.args, []string{"set", "vendor-a"}) {
				t.Fatalf("note %q: %+v, %v", note, got, err)
			}
		}
	}
}

// Options may stand anywhere after, before and between the arguments. Only the
// arguments among themselves keep their order.
func TestOrderDoesNotMatter(t *testing.T) {
	random := rand.New(rand.NewPCG(5, 6))
	for range 5000 {
		args := []string{"invite", "vendor-a", "x", "y"}[:random.IntN(5)]
		var options []string
		for _, o := range []string{"--group 东区", "--until 2027-03-31", "--user=ubuntu", "--json", "--all", "-h", "--since 7d"} {
			if random.IntN(2) == 0 {
				options = append(options, o)
			}
		}
		want, err := parse(strings.Join(slices.Concat(args, options), " "))
		if err != nil {
			t.Fatal(err)
		}
		words := slices.Clone(options)
		random.Shuffle(len(words), func(i, j int) { words[i], words[j] = words[j], words[i] })
		at := 0
		for _, a := range args {
			at += random.IntN(len(words) - at + 1)
			words = slices.Insert(words, at, a)
			at++
		}
		line := strings.Join(words, strings.Repeat(" ", 1+random.IntN(3)))
		if got, err := parse(line); err != nil || !reflect.DeepEqual(got.flags, want.flags) || !slices.Equal(got.args, want.args) {
			t.Fatalf("%q: %+v, %v\nwant %+v", line, got, err, want)
		}
	}
}

// randomLine mixes what commands consist of with arbitrary bytes.
func randomLine(random *rand.Rand) string {
	pieces := []string{
		" ", " ", " ", "  ", "\t", "\n", "\u3000", "=", "-", "--", "—", "'", `"`, "\x00", "\x1b[2J", "\xff", "\u202e", "名字", "a", "vendor-a", "vendor-b.HOP", "nobody", "alice", "bob",
		"ls", "show", "invite", "confirm", "refuse", "set", "kick", "grant", "ungrant", "revoke", "check", "log", "known-hosts", "person", "add", "rm", "keys", "help", "version",
		"--all", "--json", "--group", "--until", "--user", "--note", "--since", "--machine", "--admin", "--member", "--help", "-h", "never", "2027-03-31", "7d", "99999999999d", "K7QF-2MXA-9DTE-T4VN",
	}
	var b strings.Builder
	for range random.IntN(12) {
		if random.IntN(8) == 0 {
			b.WriteByte(byte(random.IntN(256)))
			continue
		}
		b.WriteString(pieces[random.IntN(len(pieces))])
		if random.IntN(2) == 0 {
			b.WriteByte(' ')
		}
	}
	return b.String()
}
