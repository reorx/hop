package cli

import (
	"context"
	"strings"

	"rsc.io/qr"
)

func (c *CLI) web(_ context.Context, in call) (result, error) {
	if in.has("qr") && in.has("json") {
		return result{}, misuse("--qr 和 --json 不能一起用")
	}
	url, expiresAt, err := c.ops.NewWebLink(in.PersonID)
	if err != nil {
		return result{}, err
	}
	out := result{text: url + "\n", json: jsonWebLink{url, jsonTime(expiresAt)}}
	if in.has("json") {
		return out, nil
	}
	// On stderr, so that open "$(ssh hop web)" only gets the link.
	out.note = "在浏览器里打开上面的链接就登录了。5 分钟内有效，只能用一次，不要发给别人。\n"
	if in.has("qr") {
		code, err := qr.Encode(url, qr.L)
		if err != nil {
			return result{}, err
		}
		out.text = drawQR(code) + "\n" + out.text
		out.note = "用手机扫上面的二维码，或者打开链接，就登录了。5 分钟内有效，只能用一次，不要发给别人。\n"
	}
	return out, nil
}

const (
	quietZone = 2 // blank modules around the code
	// Colors 16 and 231 are black and white in every terminal, whatever its theme
	// makes of the first sixteen.
	blackOnWhite = "\x1b[38;5;16;48;5;231m"
	resetColors  = "\x1b[0m"
)

// drawQR puts two rows of the code into one line of text, because characters are
// about twice as high as they are wide.
func drawQR(code *qr.Code) string {
	halves := map[[2]bool]string{{false, false}: " ", {true, false}: "▀", {false, true}: "▄", {true, true}: "█"}
	var b strings.Builder
	for y := -quietZone; y < code.Size+quietZone; y += 2 {
		b.WriteString(blackOnWhite)
		for x := -quietZone; x < code.Size+quietZone; x++ {
			b.WriteString(halves[[2]bool{code.Black(x, y), code.Black(x, y+1)}])
		}
		b.WriteString(resetColors + "\n")
	}
	return b.String()
}
