// Package names holds the rules for what machines and people are called, and for
// the two codes that are read aloud or retyped: the check code of a machine's
// key and the one-time invite code.
package names

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
)

// Suffix is what people append to a machine name so that ssh picks hop as the jump host.
const Suffix = ".hop"

const maxLength = 31

var (
	ErrMachineName = errors.New("机器名只能用字母、数字和连字符，以字母或数字开头，最长 31 个字符")
	ErrPersonName  = errors.New("人名只能用字母、数字和 - _ .，以字母或数字开头，最长 31 个字符，不能有空格")
	ErrInviteCode  = errors.New("接入码应为 8 个字母和数字，例如 7F3K-92QD")
)

// ParseHost returns the machine name in a host name as the user typed it, with
// or without Suffix, in any case. Folding is ASCII only: strings.ToLower would
// turn some other letters into ASCII ones.
func ParseHost(host string) (string, error) {
	name := strings.TrimSuffix(strings.Map(lowerASCII, host), Suffix)
	if name == "" || len(name) > maxLength || name[0] == '-' {
		return "", ErrMachineName
	}
	for i := range len(name) {
		c := name[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return "", ErrMachineName
		}
	}
	return name, nil
}

// CheckPerson tells whether name may be given to a person. The name ends up in
// the authorized_keys of machines, where a line break would add a key of the
// attacker's choice. A leading punctuation mark is refused because "-x" would
// read as an option.
func CheckPerson(name string) error {
	if name == "" || utf8.RuneCountInString(name) > maxLength {
		return ErrPersonName
	}
	for i, c := range name {
		switch {
		case unicode.Is(unicode.Other_Default_Ignorable_Code_Point, c): // blank letters such as U+3164
			return ErrPersonName
		case unicode.IsLetter(c), unicode.IsDigit(c):
		case i > 0 && (c == '-' || c == '_' || c == '.'):
		default: // includes invalid UTF-8, which ranges as U+FFFD
			return ErrPersonName
		}
	}
	return nil
}

// alphabet leaves out I, O, 0 and 1, which are easy to misread.
const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

var encoding = base32.NewEncoding(alphabet).WithPadding(base32.NoPadding)

const (
	checkCodeBytes  = 10 // 80 bits, 16 characters
	inviteCodeBytes = 5  // 40 bits, 8 characters
)

// CheckCode is what the person at the machine reads aloud, such as
// K7QF-2MXA-9DTE-T4VN: the first 80 bits of the SHA-256 of its public key.
func CheckCode(key ssh.PublicKey) string {
	return group(checkCode(key))
}

// MatchCheckCode compares input with the check code of key, ignoring case,
// dashes and white space.
func MatchCheckCode(key ssh.PublicKey, input string) bool {
	return subtle.ConstantTimeCompare([]byte(checkCode(key)), []byte(normalize(input))) == 1
}

func checkCode(key ssh.PublicKey) string {
	sum := sha256.Sum256(key.Marshal())
	return encoding.EncodeToString(sum[:checkCodeBytes])
}

// NewInviteCode returns a random code such as 7F3K-92QD.
func NewInviteCode() string {
	var b [inviteCodeBytes]byte
	rand.Read(b[:]) // never fails since Go 1.24
	return group(encoding.EncodeToString(b[:]))
}

// HashInviteCode is the form in which an invite code is stored and looked up:
// the hex SHA-256 of its 8 characters, whatever the case and separators of input.
func HashInviteCode(input string) (string, error) {
	code := normalize(input)
	// The length is checked here because DecodeString ignores a stray last character.
	if _, err := encoding.DecodeString(code); err != nil || len(code) != encoding.EncodedLen(inviteCodeBytes) {
		return "", ErrInviteCode
	}
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:]), nil
}

// normalize undoes the ways people respell a code. Chat programs may turn "-"
// into a longer dash, so every kind of dash is dropped.
func normalize(code string) string {
	return strings.Map(func(c rune) rune {
		if unicode.IsSpace(c) || unicode.Is(unicode.Dash, c) {
			return -1
		}
		return upperASCII(c)
	}, code)
}

func group(code string) string {
	var b strings.Builder
	for i := 0; i < len(code); i += 4 {
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(code[i : i+4])
	}
	return b.String()
}

func lowerASCII(c rune) rune {
	if 'A' <= c && c <= 'Z' {
		return c - 'A' + 'a'
	}
	return c
}

func upperASCII(c rune) rune {
	if 'a' <= c && c <= 'z' {
		return c - 'a' + 'A'
	}
	return c
}
