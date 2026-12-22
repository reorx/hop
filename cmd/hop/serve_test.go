package main

import (
	"database/sql"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestServeRefusesToStart(t *testing.T) {
	complete := filepath.Join(t.TempDir(), "hop")
	mustHop(t, "init", "--data-dir", complete)
	noKey := filepath.Join(t.TempDir(), "hop")
	mustHop(t, "init", "--data-dir", noKey)
	check(t, os.Remove(filepath.Join(noKey, "host_ed25519")))
	badKey := filepath.Join(t.TempDir(), "hop")
	mustHop(t, "init", "--data-dir", badKey)
	check(t, os.WriteFile(filepath.Join(badKey, "host_ed25519"), []byte("garbage"), 0o600))
	noDatabase := filepath.Join(t.TempDir(), "hop")
	mustHop(t, "init", "--data-dir", noDatabase)
	check(t, os.Remove(filepath.Join(noDatabase, "hop.db")))
	newer := filepath.Join(t.TempDir(), "hop")
	mustHop(t, "init", "--data-dir", newer)
	db := must(sql.Open("sqlite", filepath.Join(newer, "hop.db")))
	must(db.Exec("PRAGMA user_version = 1000"))
	check(t, db.Close())

	taken := must(net.Listen("tcp", "127.0.0.1:0"))
	defer taken.Close()
	const free = "127.0.0.1:0"
	for _, c := range []struct {
		name, dir, listen, http, says string
	}{
		{"no host key", noKey, free, free, "请从备份恢复"},
		{"unusable host key", badKey, free, free, "无效"},
		{"no database", noDatabase, free, free, "hop init"},
		{"nothing at all", filepath.Join(t.TempDir(), "missing"), free, free, "hop init"},
		{"database of a newer version", newer, free, free, "连同升级前的备份"},
		{"port in use", complete, taken.Addr().String(), free, "address already in use"},
		{"HTTP port in use", complete, free, taken.Addr().String(), "address already in use"},
	} {
		var before map[string]string
		if _, err := os.Stat(c.dir); err == nil {
			before = tree(t, c.dir)
		}
		code, out, errOut := hop(t, "serve", "--data-dir", c.dir, "--listen", c.listen, "--http", c.http,
			"--addr", "hop.example.com:17300", "--public-url", "https://hop.example.com")
		if code != 1 || out != "" || !strings.Contains(errOut, c.says) {
			t.Errorf("%s: exit code %d, output %q, error %q", c.name, code, out, errOut)
		}
		if before != nil && !reflect.DeepEqual(before, tree(t, c.dir)) {
			t.Errorf("%s: something in the data directory changed", c.name)
		}
	}
}

func TestServeNeedsAPublicURL(t *testing.T) {
	for _, args := range [][]string{{}, {"--public-url", "hop.example.com"}, {"--public-url", "ftp://hop.example.com"}, {"--public-url", "https://"},
		{"--public-url", "https://example.com/hop"}, {"--public-url", "https://hop.example.com/?x"}} {
		code, _, errOut := hop(t, append([]string{"serve", "--data-dir", "/nonexistent", "--listen", "127.0.0.1:0", "--addr", "hop.example.com:17300"}, args...)...)
		if code != 2 || !strings.Contains(errOut, "--public-url") {
			t.Errorf("%v: exit code %d, error %q", args, code, errOut)
		}
	}
}

// Machines would be told to connect to nowhere.
func TestServeNeedsAnAddress(t *testing.T) {
	for _, args := range [][]string{{}, {"--addr", ":17300"}, {"--addr", "0.0.0.0:17300"}, {"--addr", "hop.example.com"}} {
		code, _, errOut := hop(t, append([]string{"serve", "--data-dir", "/nonexistent", "--listen", "127.0.0.1:0", "--public-url", "https://hop.example.com"}, args...)...)
		if code != 2 || !strings.Contains(errOut, "--addr") {
			t.Errorf("%v: exit code %d, error %q", args, code, errOut)
		}
	}
}
