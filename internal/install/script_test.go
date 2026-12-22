package install

import (
	"bytes"
	"crypto/ed25519"
	"fmt"
	"math/rand/v2"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

var hostKey = must(ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))).PublicKey()

func render(address, url string) string {
	return string(must(Script(Config{Address: must(ParseAddress(address)), HostKey: hostKey, URL: url})))
}

func TestParseAddress(t *testing.T) {
	for in, want := range map[string]Address{
		"hop.example.com:17300":   {"hop.example.com", 17300},
		"HOP.example.com:22":      {"hop.example.com", 22}, // ssh looks known hosts up in lower case
		"203.0.113.1:17300":       {"203.0.113.1", 17300},
		"[2001:db8::1]:17300":     {"2001:db8::1", 17300},
		"localhost:1":             {"localhost", 1},
		"host.lima.internal:5000": {"host.lima.internal", 5000},
	} {
		if got, err := ParseAddress(in); err != nil || got != want {
			t.Errorf("%q: %+v, %v", in, got, err)
		}
	}
	for _, in := range []string{
		"", "hop.example.com", ":17300", "hop.example.com:", "hop.example.com:0", "hop.example.com:65536", "hop.example.com:ssh",
		"https://hop.example.com:17300", "0.0.0.0:17300", "[::]:17300", "[fe80::1%eth0]:17300", "2001:db8::1:17300",
		"-oProxyCommand=id:22", "a b:22", "a$(id):22", "a'b:22", "a\nb:22", "名字.example.com:22", "%h:22", "a..b:22", "hop.example.com.:22",
	} {
		if got, err := ParseAddress(in); err == nil {
			t.Errorf("%q: %+v, want an error", in, got)
		}
	}
}

// Whatever is put into the script arrives in its variables as it is.
func TestValuesAreQuoted(t *testing.T) {
	r := rand.New(rand.NewPCG(20261223, 1))
	pieces := []string{"'", `"`, `\`, "$", "$(touch /tmp/hop-quoting-failed)", "`id`", "&", ";", "|", "<", ">", "*", "!", "#", " ", "a", "%", "{{.URL}}", "''", "$'\\n'", "名"}
	for range 40 {
		url := "https://hop.example.com/"
		for range r.IntN(12) {
			url += pieces[r.IntN(len(pieces))]
		}
		settings := ""
		for line := range strings.Lines(render("hop.example.com:17300", url)) {
			if strings.HasPrefix(line, "hop_") || strings.HasPrefix(line, "site=") {
				settings += line
			}
		}
		out, err := exec.Command("bash", "-c", settings+`printf '%s\n' "$hop_host" "$hop_port" "$hop_known_host" "$site"`).CombinedOutput()
		want := fmt.Sprintf("hop.example.com\n17300\n[hop.example.com]:17300 %s%s\n", ssh.MarshalAuthorizedKey(hostKey), url)
		if err != nil || string(out) != want {
			t.Fatalf("%q: %v\n%s\nwant\n%s\nscript:\n%s", url, err, out, want, settings)
		}
	}
}

func TestKnownHostLine(t *testing.T) {
	key := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hostKey)))
	for address, want := range map[string]string{
		"hop.example.com:17300": "hop_known_host='[hop.example.com]:17300 " + key + "'\n",
		"hop.example.com:22":    "hop_known_host='hop.example.com " + key + "'\n",
		"[2001:db8::1]:17300":   "hop_known_host='[2001:db8::1]:17300 " + key + "'\n",
		"[2001:db8::1]:22":      "hop_known_host='2001:db8::1 " + key + "'\n",
	} {
		if s := render(address, "https://hop.example.com"); !strings.Contains(s, want) {
			t.Errorf("%s: no %q", address, want)
		}
	}
}

func TestServiceRunsTheTestedCommand(t *testing.T) {
	want := strings.Join(Dial{KeyFile: "$key", KnownHosts: "$known_hosts", Host: "$hop_host", Port: 17300, SSHD: "$sshd_target"}.Command(), " ")
	if s := render("hop.example.com:17300", "https://hop.example.com"); !strings.Contains(s, "\nExecStart="+want+"\n") {
		t.Errorf("no line ExecStart=%s", want)
	}
}

// A script that arrives in part must not run in part. The one that is tested says
// so and leaves if anything in it runs at all, so nothing is installed here.
func TestTruncatedScriptDoesNothing(t *testing.T) {
	const ran = "it ran\n"
	script := strings.Replace(render("hop.example.com:17300", "https://hop.example.com"), "\n{\n", "\n{\necho it ran; exit\n", 1)
	if out := runBash(script); out != ran {
		t.Fatalf("the whole script: %s", out)
	}
	begins := strings.Index(script, "\n{\n") + len("\n{")
	for line := range strings.Lines(script[:begins-1]) {
		if !strings.HasPrefix(line, "#") {
			t.Fatalf("this is outside the braces: %s", line)
		}
	}
	end := strings.LastIndex(script, "}")
	if strings.TrimSpace(script[end:]) != "}" {
		t.Fatalf("the script goes on after the braces: %q", script[end:])
	}
	r := rand.New(rand.NewPCG(20261223, 2))
	var lengths []int
	for i := begins; i < end; i++ {
		if script[i] == '\n' && r.IntN(4) == 0 || i > end-60 || r.IntN(200) == 0 {
			lengths = append(lengths, i)
		}
	}
	var wait sync.WaitGroup
	slots := make(chan struct{}, runtime.NumCPU())
	for _, n := range lengths {
		slots <- struct{}{}
		wait.Go(func() {
			defer func() { <-slots }()
			if out := runBash(script[:n]); strings.Contains(out, ran) {
				t.Errorf("the first %d bytes run: …%s", n, script[max(0, n-100):n])
			}
		})
	}
	wait.Wait()
}

func runBash(script string) string {
	c := exec.Command("bash")
	c.Stdin = strings.NewReader(script)
	out, _ := c.CombinedOutput()
	return string(out)
}

func TestShellcheck(t *testing.T) {
	path, err := exec.LookPath("shellcheck")
	if err != nil {
		t.Skip("shellcheck is not installed")
	}
	c := exec.Command(path, "--shell=bash", "-")
	c.Stdin = bytes.NewReader([]byte(render("hop.example.com:17300", "https://hop.example.com")))
	if out, err := c.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
