package ops

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/reorx/hop/internal/store"
)

func target(user, name string, state State) Machine {
	return Machine{Machine: store.Machine{Name: name, LoginUser: user}, State: state}
}

func TestKeyCommands(t *testing.T) {
	machines := []Machine{target("root", "relay-1", StateOnline), target("ubuntu", "cam-3", StateOffline)}
	if got, want := InstallKeysCommand("bob.li", machines), `pub=$(ssh hop keys bob.li) && for m in root@relay-1.hop ubuntu@cam-3.hop; do
  echo "$pub" | ssh $m 'while read -r t k n; do grep -qs "^[[:blank:]]*[^#[:blank:]].*$k" ~/.ssh/authorized_keys || printf "\n%s\n" "$t $k $n" >> ~/.ssh/authorized_keys; done' && echo "$m 已装好" || echo "$m 没装上"
done`; got != want {
		t.Errorf("install:\n%s\nwant:\n%s", got, want)
	}
	if got, want := RemoveKeysCommand([]string{"bob.li"}, machines), `for m in root@relay-1.hop ubuntu@cam-3.hop; do
  ssh -n $m 'sed -i.hop "/ hop:bob\.li\$/d" ~/.ssh/authorized_keys && rm ~/.ssh/authorized_keys.hop' && echo "$m 已删除" || echo "$m 没删掉"
done`; got != want {
		t.Errorf("remove:\n%s\nwant:\n%s", got, want)
	}
}

// The commands run in real shells, those that people and machines are likely to
// have, with a fake ssh that runs the remote half in a throwaway home.
func TestKeyCommandsInAShell(t *testing.T) {
	var shells []string
	for _, name := range []string{"sh", "bash", "zsh", "dash"} {
		if path, err := exec.LookPath(name); err == nil {
			shells = append(shells, path)
		}
	}
	if len(shells) < 2 {
		t.Fatalf("there are only %v", shells)
	}
	for _, local := range shells {
		for _, remote := range shells {
			t.Run(filepath.Base(local)+" to "+filepath.Base(remote), func(t *testing.T) {
				t.Parallel()
				testKeyCommands(t, local, remote)
			})
		}
	}
}

func testKeyCommands(t *testing.T, local, remote string) {
	dir := t.TempDir()
	write := func(path, content string, mode os.FileMode) {
		t.Helper()
		check(t, os.MkdirAll(filepath.Dir(path), 0o700))
		check(t, os.WriteFile(path, []byte(content), mode))
	}
	const owner, other = "ssh-rsa AAAAowner owner@laptop", "ssh-ed25519 AAAAother hop:bobxli"
	alice, bob, wang := "ssh-ed25519 AAAA+one/xx hop:alice", "ssh-ed25519 AAAA+two//yy hop:bob.li", "ssh-ed25519 AAAA+three hop:王工"
	hopKeys := filepath.Join(dir, "keys")
	write(hopKeys, alice+"\n"+bob+"\n"+wang+"\n", 0o600)
	write(filepath.Join(dir, "bin", "ssh"), `#!/bin/sh
[ "$1" = -n ] && { shift; exec </dev/null; }
[ "$1" = hop ] && exec cat "`+hopKeys+`"
[ -d "`+dir+`/$1" ] || exit 255
HOME="`+dir+`/$1" exec `+remote+` -c "$2"
`, 0o700)
	keyFile := filepath.Join(dir, "root@a.hop", ".ssh", "authorized_keys")
	write(keyFile, owner+"\n"+other, 0o600) // no line break at the end
	machines := []Machine{target("root", "a", StateOnline), target("root", "gone", StateOffline)}

	shell := func(command string) string {
		t.Helper()
		cmd := exec.Command(local, "-c", command)
		cmd.Env = append(os.Environ(), "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"))
		return string(must(cmd.Output()))
	}
	want := func(step string, lines ...string) {
		t.Helper()
		got := strings.FieldsFunc(string(must(os.ReadFile(keyFile))), func(c rune) bool { return c == '\n' })
		if strings.Join(got, "\n") != strings.Join(lines, "\n") {
			t.Errorf("%s: %q", step, got)
		}
	}
	for range 2 { // running it again changes nothing
		if out := shell(InstallKeysCommand(ToMachine("a"), machines)); out != "root@a.hop 已装好\nroot@gone.hop 没装上\n" {
			t.Errorf("install said %q", out)
		}
		want("installed", owner, other, alice, bob, wang)
	}
	for range 2 {
		if out := shell(RemoveKeysCommand([]string{"bob.li", "王工"}, machines)); out != "root@a.hop 已删除\nroot@gone.hop 没删掉\n" {
			t.Errorf("remove said %q", out)
		}
		want("removed", owner, other, alice)
	}
	if left := must(os.ReadDir(filepath.Dir(keyFile))); len(left) != 1 {
		t.Errorf("a backup is left: %v", left)
	}

	// Without the keys, nothing on the machines is touched.
	check(t, os.Rename(hopKeys, hopKeys+".away"))
	shell(InstallKeysCommand(ToMachine("a"), machines) + "; true")
	want("when hop could not be reached", owner, other, alice)
	write(hopKeys, alice+"\n"+bob+"\n", 0o600)

	// sshd goes on to the next line if the first with this key does not let somebody
	// in. A second one without the restriction would undo it.
	limited, own := `from="203.0.113.5",no-pty `+alice, "ssh-ed25519 AAAA+one/xx alice@laptop"
	for _, c := range []struct {
		name   string
		before []string
		after  []string
	}{
		{"restricted by the administrator", []string{limited}, []string{limited, bob}},
		{"there with another comment", []string{"  " + own}, []string{"  " + own, bob}},
		{"disabled by the administrator", []string{"#" + alice, " # " + bob}, []string{"#" + alice, " # " + bob, alice, bob}},
		{"no keys at all", nil, []string{alice, bob}},
	} {
		write(keyFile, strings.Join(c.before, "\n")+"\n", 0o600)
		for range 2 {
			shell(InstallKeysCommand(ToMachine("a"), machines))
			want(c.name, c.after...)
		}
	}
}

func TestOneLine(t *testing.T) {
	for in, want := range map[string]string{
		"机房 3 楼":               "机房 3 楼",
		"a\nb\tc":              "a b c",
		"\x1b[31mred\x07":      "[31mred",
		"\xffx":                "�x",
		"right\u202eto left":   "rightto left",
		"  spaces  are  kept ": "  spaces  are  kept ",
	} {
		if got := OneLine(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
