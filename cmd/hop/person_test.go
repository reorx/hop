package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/pem"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/store"
)

// keyPair writes a key and its .pub file, as ssh-keygen would.
func keyPair(t *testing.T, comment string) (public ssh.PublicKey, privateFile, publicFile string) {
	t.Helper()
	pub, private, err := ed25519.GenerateKey(nil)
	check(t, err)
	public = must(ssh.NewPublicKey(pub))
	privateFile = filepath.Join(t.TempDir(), "id_ed25519")
	publicFile = privateFile + ".pub"
	check(t, os.WriteFile(privateFile, pem.EncodeToMemory(must(ssh.MarshalPrivateKey(private, comment))), 0o600))
	check(t, os.WriteFile(publicFile, []byte(strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public)))+" "+comment+"\n"), 0o644))
	return public, privateFile, publicFile
}

func peopleIn(t *testing.T, dir string) []store.Person {
	t.Helper()
	s := must(store.Open(filepath.Join(dir, "hop.db")))
	defer s.Close()
	return must(s.ListPeople(t.Context()))
}

func TestPersonAdd(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hop")
	mustHop(t, "init", "--data-dir", dir)
	first, _, firstFile := keyPair(t, "alice@laptop")
	out := mustHop(t, "person", "add", "alice", "--key-file", firstFile, "--data-dir", dir)
	if !strings.Contains(out, "已加入管理员 alice") || !strings.Contains(out, ssh.FingerprintSHA256(first)) {
		t.Errorf("the output does not say who was added with which key:\n%s", out)
	}
	_, _, secondFile := keyPair(t, "")
	mustHop(t, "person", "add", "--data-dir", dir, "--key-file", secondFile, "alice")

	people := peopleIn(t, dir)
	if len(people) != 1 || people[0].Name != "alice" || people[0].Role != store.RoleAdmin || len(people[0].Keys) != 2 || people[0].Keys[0].Comment != "alice@laptop" {
		t.Errorf("people: %+v", people)
	}
	s := must(store.Open(filepath.Join(dir, "hop.db")))
	defer s.Close()
	for _, e := range must(s.Events(t.Context(), store.EventFilter{})) {
		if e.Person != "" || e.Detail["name"] != "alice" {
			t.Errorf("event %+v", e)
		}
	}
}

// Another key does not make a member an administrator, also not here.
func TestPersonAddLeavesMembersAlone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hop")
	mustHop(t, "init", "--data-dir", dir)
	key, _, _ := keyPair(t, "bob")
	s := must(store.Open(filepath.Join(dir, "hop.db")))
	made(s.AddPerson(t.Context(), "bob", key, "", store.AccessEdit{}, 0, time.Now()))
	check(t, s.Close())
	_, _, file := keyPair(t, "bob@new")
	out := mustHop(t, "person", "add", "bob", "--key-file", file, "--data-dir", dir)
	if !strings.Contains(out, "已给 bob 加上一把公钥") {
		t.Errorf("%s", out)
	}
	if people := peopleIn(t, dir); len(people) != 1 || people[0].Role != store.RoleMember || len(people[0].Keys) != 2 {
		t.Errorf("people: %+v", people)
	}
}

func TestPersonAddRefuses(t *testing.T) {
	var log bytes.Buffer
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	dir := filepath.Join(t.TempDir(), "hop")
	mustHop(t, "init", "--data-dir", dir)
	public, privateFile, publicFile := keyPair(t, "alice")
	machineKey, _, machineFile := keyPair(t, "")
	enrollMachine(t, dir, machineKey)
	secret := strings.Split(string(must(os.ReadFile(privateFile))), "\n")[2]

	for name, c := range map[string]struct {
		args []string
		code int
		says string
	}{
		"private key":       {[]string{"alice", "--key-file", privateFile}, 1, "私钥"},
		"key of a machine":  {[]string{"alice", "--key-file", machineFile}, 1, "vendor-a"},
		"missing file":      {[]string{"alice", "--key-file", publicFile + ".not"}, 1, publicFile + ".not"},
		"not a key":         {[]string{"alice", "--key-file", "person.go"}, 1, "公钥"},
		"no file":           {[]string{"alice"}, 2, "--key-file"},
		"no name":           {[]string{"--key-file", publicFile}, 2, "名字"},
		"malformed name":    {[]string{"alice smith", "--key-file", publicFile}, 2, "人名"},
		"no data directory": {[]string{"alice", "--key-file", publicFile, "--data-dir", dir + "-not"}, 1, "hop init"},
	} {
		args := append([]string{"person", "add", "--data-dir", dir}, c.args...)
		code, out, errOut := hop(t, args...)
		if code != c.code || out != "" || !strings.Contains(errOut, c.says) {
			t.Errorf("%s: exit code %d, want %d; stdout %q, stderr %q", name, code, c.code, out, errOut)
		}
		if strings.Contains(out+errOut+log.String(), secret) {
			t.Errorf("%s: a part of the private key was shown", name)
		}
	}
	if people := peopleIn(t, dir); len(people) != 0 {
		t.Errorf("added anyway: %+v (key %s)", people, ssh.FingerprintSHA256(public))
	}
	check(t, filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && bytes.Contains(must(os.ReadFile(path)), []byte(secret)) {
			t.Errorf("%s contains a part of the private key", path)
		}
		return err
	}))
}

// Whoever has lost all their keys adds one here. By then there are machines, and
// this process does not know which of them are online.
func TestPersonAddWithMachines(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hop")
	mustHop(t, "init", "--data-dir", dir)
	machineKey, _, _ := keyPair(t, "")
	enrollMachine(t, dir, machineKey)
	s := must(store.Open(filepath.Join(dir, "hop.db")))
	m := must(s.MachineByName(t.Context(), "vendor-a"))
	must(s.Confirm(t.Context(), m.ID, 0, time.Now()))
	check(t, s.Close())
	_, _, file := keyPair(t, "alice@new")
	out := mustHop(t, "person", "add", "alice", "--key-file", file, "--data-dir", dir)
	if !strings.Contains(out, "for m in root@vendor-a.hop;") || strings.Contains(out, "登录不了，等能登录") {
		t.Errorf("%s", out)
	}
}

func enrollMachine(t *testing.T, dir string, key ssh.PublicKey) {
	t.Helper()
	s := must(store.Open(filepath.Join(dir, "hop.db")))
	defer s.Close()
	code := names.NewInviteCode()
	in := store.Invitation{Name: "vendor-a", LoginUser: "root", CodeHash: must(names.HashInviteCode(code)), CodeExpiresAt: time.Now().Add(time.Hour)}
	made(s.Invite(t.Context(), in, 0, time.Now()))
	must(s.Enroll(t.Context(), store.Enrollment{CodeHash: in.CodeHash, Key: key}, time.Now()))
}

func TestPersonUsage(t *testing.T) {
	for _, args := range [][]string{{"person"}, {"person", "rm"}, {"person", "rm", "alice"}, {"person", "add"}} {
		if code, out, errOut := hop(t, args...); code != 2 || out != "" || errOut == "" {
			t.Errorf("hop %v: exit code %d, output %q, error %q", args, code, out, errOut)
		}
	}
	if out := mustHop(t, "person", "add", "-h"); out != mustHop(t, "person", "-h") || !strings.HasPrefix(out, "用法：hop person add 名字") {
		t.Errorf("help: %s", out)
	}
}
