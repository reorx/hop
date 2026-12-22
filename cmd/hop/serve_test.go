package main

import (
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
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

	taken := must(net.Listen("tcp", "127.0.0.1:0"))
	defer taken.Close()
	for _, c := range []struct {
		name, dir, listen, says string
	}{
		{"no host key", noKey, "127.0.0.1:0", "请从备份恢复"},
		{"unusable host key", badKey, "127.0.0.1:0", "无效"},
		{"no database", noDatabase, "127.0.0.1:0", "hop init"},
		{"nothing at all", filepath.Join(t.TempDir(), "missing"), "127.0.0.1:0", "hop init"},
		{"port in use", complete, taken.Addr().String(), "address already in use"},
	} {
		var before map[string]string
		if _, err := os.Stat(c.dir); err == nil {
			before = tree(t, c.dir)
		}
		code, out, errOut := hop(t, "serve", "--data-dir", c.dir, "--listen", c.listen, "--public-url", "https://hop.example.com")
		if code != 1 || out != "" || !strings.Contains(errOut, c.says) {
			t.Errorf("%s: exit code %d, output %q, error %q", c.name, code, out, errOut)
		}
		if before != nil && !reflect.DeepEqual(before, tree(t, c.dir)) {
			t.Errorf("%s: something in the data directory changed", c.name)
		}
	}
}

func TestServeNeedsAPublicURL(t *testing.T) {
	for _, args := range [][]string{{}, {"--public-url", "hop.example.com"}, {"--public-url", "ftp://hop.example.com"}, {"--public-url", "https://"}} {
		code, _, errOut := hop(t, append([]string{"serve", "--data-dir", "/nonexistent", "--listen", "127.0.0.1:0"}, args...)...)
		if code != 2 || !strings.Contains(errOut, "--public-url") {
			t.Errorf("%v: exit code %d, error %q", args, code, errOut)
		}
	}
}
