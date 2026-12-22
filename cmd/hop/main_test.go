package main

import (
	"bufio"
	"bytes"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/store"
	"github.com/reorx/hop/internal/version"
)

// With this variable set, the test binary is the other process of
// TestBackupWhileAnotherProcessIsWriting.
const lockVariable = "HOP_TEST_LOCK_DATABASE"

func TestMain(m *testing.M) {
	if path := os.Getenv(lockVariable); path != "" {
		if err := holdWriteLock(path); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

// holdWriteLock leaves a row uncommitted until standard input is closed.
func holdWriteLock(path string) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("BEGIN IMMEDIATE; INSERT INTO meta VALUES ('uncommitted', 'x')"); err != nil {
		return err
	}
	fmt.Println("locked")
	_, err = io.Copy(io.Discard, os.Stdin)
	return err
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// anAdmin is what tests add people as when it is not about access.
var anAdmin = store.AccessEdit{Role: store.RoleAdmin}

// made is must for what also tells how the change affected who may log in where.
func made[T any](v T, _ store.AccessChange, err error) T { return must(v, err) }

func hop(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(t.Context(), args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func mustHop(t *testing.T, args ...string) string {
	t.Helper()
	code, out, errOut := hop(t, args...)
	if code != 0 || errOut != "" {
		t.Fatalf("hop %v: exit code %d\n%s%s", args, code, out, errOut)
	}
	return out
}

// tree maps every path under dir to its mode, modification time and content.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	check(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() { // SQLite makes files in it that are gone again afterwards
			found[path] = info.Mode().String()
			return nil
		}
		found[path] = fmt.Sprintf("%v %v %q", info.Mode(), info.ModTime(), must(os.ReadFile(path)))
		return nil
	}))
	return found
}

func wantPrivate(t *testing.T, dir string, files ...string) {
	t.Helper()
	if mode := must(os.Stat(dir)).Mode().Perm(); mode != 0o700 {
		t.Errorf("%s has mode %o", dir, mode)
	}
	var names []string
	for _, e := range must(os.ReadDir(dir)) {
		names = append(names, e.Name())
		if mode := must(e.Info()).Mode().Perm(); mode != 0o600 {
			t.Errorf("%s has mode %o", e.Name(), mode)
		}
	}
	if !reflect.DeepEqual(names, files) {
		t.Errorf("%s contains %v, want %v", dir, names, files)
	}
}

func TestInit(t *testing.T) {
	existing := t.TempDir()
	check(t, os.Chmod(existing, 0o755))
	for name, dir := range map[string]string{
		"new directory":            filepath.Join(t.TempDir(), "var", "hop"),
		"existing empty directory": existing,
	} {
		t.Run(name, func(t *testing.T) {
			out := mustHop(t, "init", "--data-dir", dir)
			wantPrivate(t, dir, "hop.db", "host_ed25519", "host_ed25519.pub")

			signer := must(ssh.ParsePrivateKey(must(os.ReadFile(filepath.Join(dir, "host_ed25519")))))
			public, _, _, _, err := ssh.ParseAuthorizedKey(must(os.ReadFile(filepath.Join(dir, "host_ed25519.pub"))))
			check(t, err)
			if !bytes.Equal(signer.PublicKey().Marshal(), public.Marshal()) || public.Type() != ssh.KeyAlgoED25519 {
				t.Error("the two host key files do not match")
			}
			if !strings.Contains(out, ssh.FingerprintSHA256(public)) {
				t.Errorf("the output lacks the fingerprint:\n%s", out)
			}
			check(t, must(store.Open(filepath.Join(dir, "hop.db"))).Close())
		})
	}
}

func TestInitKeepsWhatIsThere(t *testing.T) {
	complete := filepath.Join(t.TempDir(), "hop")
	mustHop(t, "init", "--data-dir", complete)
	onlyKey := t.TempDir()
	check(t, os.WriteFile(filepath.Join(onlyKey, "host_ed25519"), []byte("precious"), 0o600))
	unrelated := t.TempDir()
	check(t, os.Chmod(unrelated, 0o755))
	check(t, os.WriteFile(filepath.Join(unrelated, "notes.txt"), []byte("mine"), 0o644))

	for name, dir := range map[string]string{"complete": complete, "only the host key": onlyKey, "other files": unrelated} {
		before := tree(t, dir)
		code, out, errOut := hop(t, "init", "--data-dir", dir)
		if code != 1 || out != "" || !strings.Contains(errOut, dir) {
			t.Errorf("%s: exit code %d, output %q, error %q", name, code, out, errOut)
		}
		if after := tree(t, dir); !reflect.DeepEqual(before, after) {
			t.Errorf("%s: something changed:\n%v\n%v", name, before, after)
		}
	}
}

// filledDataDir has something in every place a backup must cover.
func filledDataDir(t *testing.T) (dir string, machine store.Machine, people []store.Person) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "hop")
	mustHop(t, "init", "--data-dir", dir)
	s := must(store.Open(filepath.Join(dir, "hop.db")))
	defer s.Close()
	signer := must(ssh.ParsePrivateKey(must(os.ReadFile(filepath.Join(dir, "host_ed25519")))))
	made(s.AddPerson(t.Context(), "alice", signer.PublicKey(), "laptop", anAdmin, 0, time.Now()))
	machine = made(s.Invite(t.Context(), store.Invitation{Name: "vendor-a", LoginUser: "root", CodeHash: "x"}, 0, time.Now()))
	return dir, machine, must(s.ListPeople(t.Context()))
}

func wantBackup(t *testing.T, dir, backup string, machine store.Machine, people []store.Person) {
	t.Helper()
	wantPrivate(t, backup, "hop.db", "host_ed25519", "host_ed25519.pub")
	for _, name := range []string{"host_ed25519", "host_ed25519.pub"} {
		if !bytes.Equal(must(os.ReadFile(filepath.Join(dir, name))), must(os.ReadFile(filepath.Join(backup, name)))) {
			t.Errorf("%s differs from the original", name)
		}
	}
	// Moved away from the original, it must still open.
	moved := filepath.Join(t.TempDir(), "moved")
	check(t, os.Rename(backup, moved))
	s := must(store.Open(filepath.Join(moved, "hop.db")))
	defer s.Close()
	if got := must(s.ListMachines(t.Context(), true)); !reflect.DeepEqual(got, []store.Machine{machine}) {
		t.Errorf("machines in the backup: %+v", got)
	}
	if got := must(s.ListPeople(t.Context())); !reflect.DeepEqual(got, people) {
		t.Errorf("people in the backup: %+v", got)
	}
}

func TestBackup(t *testing.T) {
	dir, machine, people := filledDataDir(t)
	backup := filepath.Join(t.TempDir(), "2026", "03-01")
	if out := mustHop(t, "backup", backup, "--data-dir", dir); !strings.Contains(out, backup) {
		t.Errorf("the output does not say where the backup is: %q", out)
	}
	wantBackup(t, dir, backup, machine, people)

	existing := t.TempDir()
	check(t, os.Chmod(existing, 0o755))
	mustHop(t, "backup", "--data-dir", dir, existing)
	wantBackup(t, dir, existing, machine, people)
}

func TestBackupWhileAnotherProcessIsWriting(t *testing.T) {
	dir, machine, people := filledDataDir(t)
	other := exec.CommandContext(t.Context(), os.Args[0])
	other.Env = append(os.Environ(), lockVariable+"="+filepath.Join(dir, "hop.db"))
	other.Stderr = os.Stderr
	stdin, stdout := must(other.StdinPipe()), must(other.StdoutPipe())
	check(t, other.Start())
	if line, err := bufio.NewReader(stdout).ReadString('\n'); line != "locked\n" {
		t.Fatalf("the other process said %q, %v", line, err)
	}

	backup := filepath.Join(t.TempDir(), "backup")
	mustHop(t, "backup", backup, "--data-dir", dir)
	db := must(sql.Open("sqlite", filepath.Join(backup, "hop.db")))
	var uncommitted int
	check(t, db.QueryRow("SELECT COUNT(*) FROM meta WHERE key = 'uncommitted'").Scan(&uncommitted))
	check(t, db.Close())
	if uncommitted != 0 {
		t.Error("the backup contains what the other process has not committed")
	}
	wantBackup(t, dir, backup, machine, people)

	check(t, stdin.Close())
	check(t, other.Wait())
}

func TestBackupKeepsWhatIsThere(t *testing.T) {
	dir, _, _ := filledDataDir(t)
	backup := filepath.Join(t.TempDir(), "backup")
	mustHop(t, "backup", backup, "--data-dir", dir)
	before := tree(t, backup)
	if code, _, errOut := hop(t, "backup", backup, "--data-dir", dir); code != 1 || !strings.Contains(errOut, backup) {
		t.Errorf("exit code %d, error %q", code, errOut)
	}
	if after := tree(t, backup); !reflect.DeepEqual(before, after) {
		t.Errorf("the first backup changed:\n%v\n%v", before, after)
	}
}

func TestFailedBackupLeavesNothing(t *testing.T) {
	for _, missing := range []string{"hop.db", "host_ed25519", "host_ed25519.pub"} {
		dir, _, _ := filledDataDir(t)
		check(t, os.Remove(filepath.Join(dir, missing)))
		backup := filepath.Join(t.TempDir(), "backup")
		if code, _, errOut := hop(t, "backup", backup, "--data-dir", dir); code != 1 || !strings.Contains(errOut, missing) {
			t.Errorf("without %s: exit code %d, error %q", missing, code, errOut)
		}
		if _, err := os.Stat(backup); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("without %s: something is left: %v", missing, err)
		}
	}
}

func TestVersion(t *testing.T) {
	defer func(v string) { version.Version = v }(version.Version)
	version.Version = "v1.2.3-test"
	if out := mustHop(t, "version"); out != "v1.2.3-test\n" {
		t.Errorf("got %q", out)
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"nonsense"},
		{"help", "nonsense"},
		{"init", "--nonsense"},
		{"init", "extra"},
		{"init", "--data-dir"},
		{"backup"},
		{"backup", "a", "b"},
		{"version", "extra"},
	} {
		if code, out, errOut := hop(t, args...); code != 2 || out != "" || errOut == "" {
			t.Errorf("hop %v: exit code %d, output %q, error %q", args, code, out, errOut)
		}
	}
}

func TestHelp(t *testing.T) {
	all := mustHop(t, "help")
	if mustHop(t, "-h") != all || mustHop(t, "--help") != all {
		t.Error("help, -h and --help differ")
	}
	for name, c := range commands {
		if !strings.Contains(all, name) || !strings.Contains(all, c.summary) {
			t.Errorf("hop help does not list %s", name)
		}
		out := mustHop(t, name, "-h")
		if !strings.HasPrefix(out, "用法：hop "+name) {
			t.Errorf("hop %s -h: %q", name, out)
		}
		if mustHop(t, "help", name) != out || mustHop(t, name, "--help") != out {
			t.Errorf("hop help %s and hop %s -h differ", name, name)
		}
	}
	out := mustHop(t, "backup", "-h")
	for _, want := range []string{"--data-dir", "/var/lib/hop", "HOP_DATA_DIR"} {
		if !strings.Contains(out, want) {
			t.Errorf("hop backup -h lacks %s:\n%s", want, out)
		}
	}
}

func TestParseFlags(t *testing.T) {
	parse := func(args ...string) (addr string, wait time.Duration, positional []string, err error) {
		fs := flag.NewFlagSet("demo", flag.ContinueOnError)
		fs.StringVar(&addr, "public-url", "built-in", "")
		fs.DurationVar(&wait, "wait", time.Second, "")
		positional, err = parseFlags(fs, args, io.Discard, "", "A", "B")
		return addr, wait, positional, err
	}
	want := func(name, wantURL string, wantWait time.Duration, args ...string) {
		t.Helper()
		url, wait, positional, err := parse(args...)
		if err != nil || url != wantURL || wait != wantWait || !reflect.DeepEqual(positional, []string{"a", "b"}) {
			t.Errorf("%s: %q, %v, %q, %v", name, url, wait, positional, err)
		}
	}
	want("defaults", "built-in", time.Second, "a", "b")
	want("flags anywhere", "x", time.Minute, "--public-url", "x", "a", "--wait=1m", "b")
	t.Setenv("HOP_PUBLIC_URL", "from-env")
	t.Setenv("HOP_WAIT", "")
	want("variable, empty variable", "from-env", time.Second, "a", "b")
	want("command line wins", "x", time.Second, "a", "b", "--public-url", "x")
	if _, _, positional, err := parse("--", "a", "--wait"); err != nil || !reflect.DeepEqual(positional, []string{"a", "--wait"}) {
		t.Errorf("after --: %q, %v", positional, err)
	}
	t.Setenv("HOP_WAIT", "soon")
	if _, _, _, err := parse("a", "b"); err == nil || !strings.Contains(err.Error(), "HOP_WAIT") {
		t.Errorf("malformed variable: %v", err)
	}
}

func TestDataDirFromEnvironment(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hop")
	t.Setenv("HOP_DATA_DIR", dir)
	mustHop(t, "init")
	wantPrivate(t, dir, "hop.db", "host_ed25519", "host_ed25519.pub")
}
