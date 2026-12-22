package names

import (
	"crypto/ed25519"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
	"unicode"

	"golang.org/x/crypto/ssh"
)

// Every property test draws from its own generator with this seed, so a failure
// repeats on the next run.
const seed = 20261222

const rounds = 20000

func newRand() *rand.Rand { return rand.New(rand.NewPCG(seed, seed)) }

// oddRunes are the inputs that break naive case folding, trimming or matching.
var oddRunes = []rune{
	0, '\n', '\r', '\t', 0x1b, 0x7f, 0x85, 0xa0, 0x2028, 0x3000, 0x200b, 0x202e, 0xfeff,
	0x212a, // KELVIN SIGN, lower case is "k"
	0x17f,  // LONG S, upper case is "S"
	0x130, 0x131, 0x3164, 0xfffd, '张', 'é', '３', '.', '-', '_', '/', ':', '@', '"', ' ',
}

func randomString(r *rand.Rand) string {
	const plain = "abcxyzABCXYZ0189-.hopHOP"
	var b strings.Builder
	for range r.IntN(40) {
		switch r.IntN(12) {
		case 0:
			b.WriteRune(oddRunes[r.IntN(len(oddRunes))])
		case 1:
			b.WriteByte(byte(r.IntN(256)))
		default:
			b.WriteByte(plain[r.IntN(len(plain))])
		}
	}
	if r.IntN(3) == 0 {
		b.WriteString(".hop")
	}
	return b.String()
}

func randomCase(r *rand.Rand, s string) string {
	b := []byte(s)
	for i, c := range b {
		if r.IntN(2) == 0 {
			continue
		}
		switch {
		case 'a' <= c && c <= 'z':
			b[i] = c - 'a' + 'A'
		case 'A' <= c && c <= 'Z':
			b[i] = c - 'A' + 'a'
		}
	}
	return string(b)
}

func randomMachineName(r *rand.Rand) string {
	const first = "abcdefghijklmnopqrstuvwxyz0123456789"
	const rest = first + "-"
	b := []byte{first[r.IntN(len(first))]}
	for range r.IntN(31) {
		b = append(b, rest[r.IntN(len(rest))])
	}
	return string(b)
}

func randomKey(t *testing.T, r *rand.Rand) ssh.PublicKey {
	t.Helper()
	raw := make([]byte, ed25519.SeedSize)
	for i := range raw {
		raw[i] = byte(r.IntN(256))
	}
	key, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed(raw).Public())
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestParseHost(t *testing.T) {
	long := strings.Repeat("a", 31)
	for in, want := range map[string]string{
		"vendor-a":            "vendor-a",
		"vendor-a.hop":        "vendor-a",
		"Vendor-A.HOP":        "vendor-a",
		"0":                   "0",
		"1-2":                 "1-2",
		"a-":                  "a-",
		"hop":                 "hop",
		"hop.hop":             "hop",
		long:                  long,
		long + ".hop":         long,
		"":                    "",
		".hop":                "",
		"-a":                  "",
		"a.b":                 "",
		"a.hop.hop":           "",
		"a.hop.":              "",
		"a_b":                 "",
		"a b":                 "",
		" a":                  "",
		"a\n":                 "",
		"张三":                  "",
		"vendor-\u212a":       "", // KELVIN SIGN must not fold into "k"
		long + "a":            "",
		long + "a.hop":        "",
		"vendora.hop\x00.hop": "",
	} {
		got, err := ParseHost(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("ParseHost(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestParseHostIgnoresCaseAndSuffix(t *testing.T) {
	r := newRand()
	for range rounds {
		name := randomMachineName(r)
		for _, in := range []string{name, name + ".hop"} {
			in = randomCase(r, in)
			if got, err := ParseHost(in); got != name || err != nil {
				t.Fatalf("ParseHost(%q) = %q, %v; want %q", in, got, err, name)
			}
		}
	}
}

func TestParseHostAcceptsExactlyTheRule(t *testing.T) {
	rule := regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,30}(\.[hH][oO][pP])?$`)
	r := newRand()
	accepted := 0
	for range rounds {
		in := randomString(r)
		got, err := ParseHost(in)
		if want := rule.MatchString(in); (err == nil) != want {
			t.Fatalf("ParseHost(%q) = %q, %v; rule says valid=%v", in, got, err, want)
		}
		if err == nil {
			accepted++
		} else if got != "" {
			t.Fatalf("ParseHost(%q) returned %q along with an error", in, got)
		}
	}
	if accepted == 0 {
		t.Fatal("the generator never produced a valid name")
	}
}

func TestCheckPerson(t *testing.T) {
	for _, ok := range []string{"alice", "Alice", "张三", "王_小明.2", "José", "a", "7", "３", strings.Repeat("张", 31)} {
		if err := CheckPerson(ok); err != nil {
			t.Errorf("CheckPerson(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", " ", " alice", "alice ", "alice\n", "a\nssh-ed25519 AAAA", "a\rb", "a\tb", "a\x00b", "a\x1b[0m",
		"a\u00a0b", "a\u3000b", "a\u2028b", "a\u200bb", "a\u202eb", "a\u3164b", "\u3164", "a\ufeff",
		"a\xffb", "a\ufffdb", "a:b", "a/b", "a,b", `a"b`, "a@b", "a#b", "a😀",
		"-a", ".a", "_a", strings.Repeat("张", 32), strings.Repeat("a", 32),
	} {
		if err := CheckPerson(bad); err == nil {
			t.Errorf("CheckPerson(%q) accepted", bad)
		}
	}
}

func TestCheckPersonRefusesEveryInvisibleCharacter(t *testing.T) {
	for c := rune(0); c <= unicode.MaxRune; c++ {
		invisible := unicode.IsSpace(c) || unicode.IsControl(c) || unicode.In(c, unicode.Z, unicode.C, unicode.Other_Default_Ignorable_Code_Point)
		if !invisible {
			continue
		}
		for _, name := range []string{"a" + string(c), "a" + string(c) + "b", string(c) + "b"} {
			if CheckPerson(name) == nil {
				t.Fatalf("CheckPerson(%q) accepted U+%04X", name, c)
			}
		}
	}
}

func TestCheckPersonNeverPanicsAndOnlyAcceptsTheRule(t *testing.T) {
	r := newRand()
	accepted := 0
	for range rounds {
		in := randomString(r)
		if CheckPerson(in) != nil {
			continue
		}
		accepted++
		if n := len([]rune(in)); n == 0 || n > 31 {
			t.Fatalf("CheckPerson accepted %q, %d characters", in, n)
		}
		for i, c := range in {
			letter := unicode.IsLetter(c) || unicode.IsDigit(c)
			if !letter && (i == 0 || !strings.ContainsRune("-_.", c)) {
				t.Fatalf("CheckPerson accepted %q with %q at %d", in, c, i)
			}
		}
	}
	if accepted == 0 {
		t.Fatal("the generator never produced a valid name")
	}
}

// The expected code was computed outside Go from the same public key.
func TestCheckCodeGolden(t *testing.T) {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINj5N7MvF+fBs/9a2He/g5o5TyfTSAFYErXqBMWJBtZQ golden"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := CheckCode(key), "G6BP-5FKZ-Q3VY-HX97"; got != want {
		t.Fatalf("CheckCode = %s, want %s", got, want)
	}
}

var checkCodeShape = regexp.MustCompile(`^[A-HJ-NP-Z2-9]{4}(-[A-HJ-NP-Z2-9]{4}){3}$`)
var inviteCodeShape = regexp.MustCompile(`^[A-HJ-NP-Z2-9]{4}-[A-HJ-NP-Z2-9]{4}$`)

// respell rewrites a code the way people retype or paste it: any case, with
// separators added, dropped or turned into the dashes chat programs substitute.
func respell(r *rand.Rand, code string) string {
	separators := []string{"-", " ", "\t", "\n", "\u3000", "\u2013", "\u2014", "\uff0d"}
	var b strings.Builder
	for _, c := range strings.ReplaceAll(randomCase(r, code), "-", "") {
		if r.IntN(3) == 0 {
			b.WriteString(separators[r.IntN(len(separators))])
		}
		b.WriteRune(c)
	}
	if r.IntN(3) == 0 {
		b.WriteString(separators[r.IntN(len(separators))])
	}
	return b.String()
}

// corrupt changes exactly one character of a code, and returns every way to do
// it at a random position.
func corrupt(r *rand.Rand, code string) []string {
	at := r.IntN(len(code))
	for code[at] == '-' {
		at = r.IntN(len(code))
	}
	var out []string
	for _, c := range alphabet + "IO01!.é张\u017f\u212a" {
		if c != rune(code[at]) {
			out = append(out, code[:at]+string(c)+code[at+1:])
		}
	}
	return append(out, code[:at]+code[at+1:], code[:at]+"A"+code[at:])
}

func TestMatchCheckCode(t *testing.T) {
	r := newRand()
	seen := map[string]bool{}
	for range 500 {
		key := randomKey(t, r)
		code := CheckCode(key)
		if !checkCodeShape.MatchString(code) {
			t.Fatalf("CheckCode = %q", code)
		}
		if seen[code] {
			t.Fatalf("two keys share the code %s", code)
		}
		seen[code] = true
		if in := respell(r, code); !MatchCheckCode(key, in) {
			t.Fatalf("MatchCheckCode(%s) refused %q", code, in)
		}
		for _, in := range corrupt(r, code) {
			if MatchCheckCode(key, in) {
				t.Fatalf("MatchCheckCode(%s) accepted %q", code, in)
			}
		}
		if in := randomString(r); MatchCheckCode(key, in) {
			t.Fatalf("MatchCheckCode(%s) accepted %q", code, in)
		}
	}
}

func TestHashInviteCodeGolden(t *testing.T) {
	const want = "6dfc12ff6ee63ca8035ef57080da103634e0e7834f69c24a9c820073f3bcd928" // sha256 of 7F3K92QD
	for _, in := range []string{"7F3K-92QD", "7f3k92qd", " 7F3K 92QD\n"} {
		if got, err := HashInviteCode(in); got != want || err != nil {
			t.Errorf("HashInviteCode(%q) = %s, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "-", "7F3K-92Q", "7F3K-92QDA", "7F3K-92Q0", "7F3K-92QI", "7F3K-92Q张"} {
		if got, err := HashInviteCode(in); got != "" || err == nil {
			t.Errorf("HashInviteCode(%q) = %s, %v; want an error", in, got, err)
		}
	}
}

func TestInviteCodes(t *testing.T) {
	r := newRand()
	seen := map[string]bool{}
	for range 500 {
		code := NewInviteCode()
		if !inviteCodeShape.MatchString(code) {
			t.Fatalf("NewInviteCode = %q", code)
		}
		hash, err := HashInviteCode(code)
		if err != nil || seen[hash] {
			t.Fatalf("HashInviteCode(%s) = %s, %v, repeated=%v", code, hash, err, seen[hash])
		}
		seen[hash] = true
		if got, err := HashInviteCode(respell(r, code)); got != hash || err != nil {
			t.Fatalf("respelling %s changed the hash: %s, %v", code, got, err)
		}
		for _, in := range corrupt(r, code) {
			if got, _ := HashInviteCode(in); got == hash {
				t.Fatalf("%q hashes like %s", in, code)
			}
		}
	}
}

func TestHashInviteCodeNeverPanics(t *testing.T) {
	r := newRand()
	for range rounds {
		in := randomString(r)
		if hash, err := HashInviteCode(in); (hash == "") != (err != nil) {
			t.Fatalf("HashInviteCode(%q) = %q, %v", in, hash, err)
		}
	}
}
