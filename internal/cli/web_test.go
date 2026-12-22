package cli

import (
	"encoding/json"
	"math/rand/v2"
	"net/url"
	"strings"
	"testing"
	"time"

	"rsc.io/qr"

	"github.com/reorx/hop/internal/ops"
)

func TestGoldenWeb(t *testing.T) {
	inScene(t, func(s *scene) {
		s.at(present)
		s.say("web")
		s.say("web --json")
		s.say("web --qr --json")
		s.say("web alice")
		s.golden("web")
	})
}

// open "$(ssh hop web)" has to work.
func TestWebLinkIsAloneOnStdout(t *testing.T) {
	inScene(t, func(s *scene) {
		code, out, note := s.run("web", "")
		link, err := url.Parse(strings.TrimSuffix(out, "\n"))
		if code != ExitOK || err != nil || strings.Count(out, "\n") != 1 || !strings.Contains(note, "5 分钟") {
			t.Fatalf("exit code %d, stdout %q, stderr %q", code, out, note)
		}
		if _, who, err := s.ops.OpenWebSession(s.ctx, link.Fragment, "", ""); err != nil || who.Person != "alice" {
			t.Errorf("the link: %+v, %v", who, err)
		}

		_, out, _ = s.run("web --json", "")
		var got struct {
			URL       string    `json:"url"`
			ExpiresAt time.Time `json:"expires_at"`
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil || !got.ExpiresAt.Equal(time.Now().Add(5*time.Minute).Truncate(time.Second)) {
			t.Errorf("%s: %v", out, err)
		}
		if link, err = url.Parse(got.URL); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.ops.OpenWebSession(s.ctx, link.Fragment, "", ""); err != nil {
			t.Errorf("the link in JSON: %v", err)
		}
	})
}

func TestQRCodeInTheTerminal(t *testing.T) {
	inScene(t, func(s *scene) {
		_, out, _ := s.run("web --qr", "")
		drawn, link, ok := strings.Cut(out, "\n\n")
		if !ok || !strings.HasPrefix(link, "https://hop.example.com/login#") {
			t.Fatalf("%q", out)
		}
		if want := strings.TrimSuffix(drawQR(must(qr.Encode(strings.TrimSpace(link), qr.L))), "\n"); drawn != want {
			t.Errorf("the code is not that of the link:\n%s\n%s", drawn, want)
		}
	})
}

// Whatever is encoded, every module is in its place, with the quiet zone around.
func TestDrawQR(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for range 50 {
		text := ops.Shorten(strings.Repeat("https://hop.example.com/", 9), 1+random.IntN(200))
		code := must(qr.Encode(text, qr.L))
		lines := strings.Split(strings.TrimSuffix(drawQR(code), "\n"), "\n")
		if len(lines) != (code.Size+2*quietZone+1)/2 {
			t.Fatalf("%d lines for a size of %d", len(lines), code.Size)
		}
		for i, line := range lines {
			line = strings.TrimSuffix(strings.TrimPrefix(line, blackOnWhite), resetColors)
			cells := []rune(line)
			if len(cells) != code.Size+2*quietZone {
				t.Fatalf("line %d has %d characters", i, len(cells))
			}
			for j, c := range cells {
				x, y := j-quietZone, 2*i-quietZone
				if top := c == '▀' || c == '█'; top != code.Black(x, y) {
					t.Fatalf("module %d,%d is wrong", x, y)
				}
				if bottom := c == '▄' || c == '█'; bottom != code.Black(x, y+1) {
					t.Fatalf("module %d,%d is wrong", x, y+1)
				}
			}
		}
	}
}
