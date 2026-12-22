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

// A mistake in what to tell people about has to show before something happens.
func TestServeRefusesWrongNotifySettings(t *testing.T) {
	const all = "offline（离线，或登录服务没响应）、pending（有新机器等你确认）、host-key（主机密钥变了）、key-reused（有人在别处使用机器的密钥）、expiring（3 天后到期）、login（有人登录）"
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"--notify", "offline,logins"}, "--notify 里的 \"logins\" 不认识。可以写的有：" + all},
		{[]string{"--notify", "offline pending"}, "--notify 里的 \"offline pending\" 不认识。可以写的有：" + all},
		{[]string{"--notify", ""}, "--notify 至少要写一种。可以写的有：" + all},
		{[]string{"--notify", " , "}, "--notify 至少要写一种。可以写的有：" + all},
		{[]string{"--offline-after", "10"}, "--offline-after 要写断开多久才通知，如 10m、1h、12h，现在是 \"10\""},
		{[]string{"--offline-after", "十分钟"}, "--offline-after 要写断开多久才通知，如 10m、1h、12h，现在是 \"十分钟\""},
		{[]string{"--offline-after", "0"}, "不想收到离线的通知，就在 --notify 里去掉 offline"},
		{[]string{"--offline-after", "-5m"}, "不想收到离线的通知，就在 --notify 里去掉 offline"},
		{[]string{"--offline-after", "never"}, "不想收到离线的通知，就在 --notify 里去掉 offline"},
		{[]string{"--ntfy-url", "ntfy.example.com/secret"}, "--ntfy-url 要填主题的完整网址，如 https://ntfy.example.com/hop"},
		{[]string{"--ntfy-url", "https://secret.example.com"}, "--ntfy-url 要填主题的完整网址，如 https://ntfy.example.com/hop"},
		{[]string{"--ntfy-url", "https://secret.example.com/"}, "--ntfy-url 要填主题的完整网址，如 https://ntfy.example.com/hop"},
		{[]string{"--webhook-url", "secret"}, "--webhook-url 要填完整的网址，如 https://example.com/hook"},
	} {
		// Also from the environment, where people are more likely to write it.
		for _, env := range []bool{false, true} {
			args := []string{"serve", "--data-dir", "/nonexistent", "--listen", "127.0.0.1:0", "--addr", "hop.example.com:17300", "--public-url", "https://hop.example.com"}
			if env {
				if strings.TrimSpace(c.args[1]) == "" {
					continue // counts as not set
				}
				t.Setenv(envName(strings.TrimPrefix(c.args[0], "--")), c.args[1])
			} else {
				args = append(args, c.args...)
			}
			code, _, errOut := hop(t, args...)
			if code != 2 || !strings.Contains(errOut, c.says) || strings.Contains(errOut, "secret") {
				t.Errorf("%v, environment: %t: exit code %d, error %q", c.args, env, code, errOut)
			}
			if env {
				t.Setenv(envName(strings.TrimPrefix(c.args[0], "--")), "")
			}
		}
	}
	for _, args := range [][]string{
		{"--notify", "offline, login,,login "}, {"--offline-after", "90s"}, {"--offline-after", "1h30m"}, {"--ntfy-url", " https://ntfy.example.com/hop "}, {"--webhook-url", "http://127.0.0.1:9000"},
	} {
		code, _, errOut := hop(t, append([]string{"serve", "--data-dir", "/nonexistent", "--listen", "127.0.0.1:0", "--http", "127.0.0.1:0", "--addr", "hop.example.com:17300", "--public-url", "https://hop.example.com"}, args...)...)
		if code != 1 || !strings.Contains(errOut, "/nonexistent") { // it got as far as the data
			t.Errorf("%v: exit code %d, error %q", args, code, errOut)
		}
	}
}

func TestServeHelpDoesNotShowTheToken(t *testing.T) {
	t.Setenv("HOP_NTFY_TOKEN", "tk_secret")
	t.Setenv("HOP_NTFY_URL", "https://ntfy.example.com/secret")
	code, out, _ := hop(t, "serve", "-h")
	if code != 0 || strings.Contains(out, "secret") || !strings.Contains(out, "HOP_NTFY_TOKEN") || !strings.Contains(out, "默认 offline,pending,host-key,key-reused,expiring") {
		t.Errorf("exit code %d\n%s", code, out)
	}
}
