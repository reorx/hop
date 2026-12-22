package httpd

import (
	"fmt"
	"html/template"
	"strconv"
	"strings"
	"time"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/text"
)

// A strip shows what a machine did as an SVG. Positions are attributes in
// percent, since the content security policy forbids styles in the page.
//
// First comes the time that anything is known about, then what is connected, and
// on top what must not be missed: it is never narrower than minimum percent.
type strip struct {
	from, to time.Time
	minimum  float64
	tip      func(ops.Segment) string // may be nil
}

func (s strip) draw(segments []ops.Segment, label string) template.HTML {
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="strip" role="img" aria-label="%s">`, template.HTMLEscapeString(label))
	var known, connected, top []bar
	seen := false
	for i, seg := range segments {
		seen = seen || seg.State == ops.StateOnline || seg.State == ops.StateUnresponsive || i == 0 && seg.State == ops.StateOffline
		one, ok := s.place(seg)
		if !ok || seg.State == ops.StateUnknown {
			continue
		}
		known = append(known, bar{x: one.x, w: one.w})
		switch {
		case seg.State == ops.StateOnline:
			connected = append(connected, one)
		case seen: // until it first connects, it has not been away
			if s.tip == nil { // will be covered, and is one bar less
				connected = append(connected, bar{x: one.x, w: one.w})
			}
			top = append(top, one.widened(s.minimum))
		}
	}
	for _, one := range touching(known) {
		one.draw(&b, "gone", "")
	}
	for _, one := range touching(connected) {
		one.draw(&b, "on", "")
	}
	for _, one := range touching(top) {
		one.draw(&b, "gone", "")
		if one.bad {
			one.draw(&b, "bad", ` y="45%" height="55%"`)
		}
	}
	b.WriteString("</svg>")
	return template.HTML(b.String())
}

// bar is a part of the strip, in percent of its width.
type bar struct {
	x, w float64
	bad  bool
	tip  string
}

func (s strip) place(seg ops.Segment) (bar, bool) {
	from, to := seg.From, seg.To
	if from.Before(s.from) {
		from = s.from
	}
	if to.After(s.to) {
		to = s.to
	}
	if !to.After(from) {
		return bar{}, false
	}
	percent := func(d time.Duration) float64 { return 100 * float64(d) / float64(s.to.Sub(s.from)) }
	one := bar{x: percent(from.Sub(s.from)), w: percent(to.Sub(from)), bad: seg.State == ops.StateUnresponsive}
	if s.tip != nil {
		one.tip = s.tip(seg)
	}
	return one, true
}

func (b bar) widened(minimum float64) bar {
	b.w = max(b.w, minimum)
	b.x = max(0, min(b.x, 100-b.w))
	return b
}

// touching makes one bar of those that look like one. With tips they stay apart:
// each has its own.
func touching(bars []bar) []bar {
	var out []bar
	for _, one := range bars {
		if n := len(out); n > 0 && one.tip == "" && one.bad == out[n-1].bad && one.x <= out[n-1].x+out[n-1].w+0.005 {
			out[n-1].w = max(out[n-1].w, one.x+one.w-out[n-1].x)
			continue
		}
		out = append(out, one)
	}
	return out
}

func (b bar) draw(out *strings.Builder, class, rest string) {
	if rest == "" {
		rest = ` height="100%"`
		if b.tip != "" {
			rest += ` data-tip="` + template.HTMLEscapeString(b.tip) + `"`
		}
	}
	fmt.Fprintf(out, `<rect class="%s" x="%s%%" width="%s%%"%s/>`, class, number(b.x), number(b.w), rest)
}

func number(v float64) string {
	s := strconv.FormatFloat(v, 'f', 2, 64)
	return strings.TrimRight(strings.TrimRight(s, "0"), ".")
}

// week is the last seven days, today included.
type week struct {
	from, now time.Time
	days      []time.Time // when they begin, and when today ends
}

func lastWeek(now time.Time) week {
	now = now.In(time.Local)
	w := week{now: now}
	for i := -6; i <= 1; i++ {
		w.days = append(w.days, ops.StartOfDay(now.Year(), now.Month(), now.Day()+i, time.Local))
	}
	w.from = w.days[0]
	return w
}

// day is how the days of the week are called.
func (w week) day(i int) string {
	if i == 6 {
		return "今天"
	}
	return fmt.Sprintf("%d 日 周%s", w.days[i].Day(), []string{"日", "一", "二", "三", "四", "五", "六"}[w.days[i].Weekday()])
}

// mark is a label on an axis.
type mark struct{ X, Label, Anchor string }

// axis marks every other day above the strips of the list.
func (w week) axis() []mark {
	var out []mark
	for i := 0; i <= 6; i += 2 {
		label := "今天"
		if i < 6 {
			label = fmt.Sprintf("%d 日", w.days[i].Day())
		}
		out = append(out, mark{X: number(100 * float64(w.days[i].Sub(w.from)) / float64(w.now.Sub(w.from))), Label: label})
	}
	return out
}

// hours are below the days. Where the clocks change on one of the days, they are
// right for the others.
var hours = []mark{{"0", "0 点", "start"}, {"25", "6 点", "middle"}, {"50", "12 点", "middle"}, {"75", "18 点", "middle"}, {"100", "24 点", "end"}}

// story is what a timeline comes down to in words.
type story struct {
	Text string
	List []string // the newest first
	Bad  bool     // it was connected at times without letting anyone in
}

var stateNames = map[ops.State]string{
	ops.StateOnline: "连着", ops.StateOffline: "离线", ops.StateUnresponsive: "连着，但登录不了",
}

// tell counts how often the machine was away. That it was before it connected
// for the first time does not count.
func (w week) tell(segments []ops.Segment) story {
	var s story
	gone, bad, longest, seen, more := 0, 0, time.Duration(0), false, false
	for i, seg := range segments {
		switch seg.State {
		case ops.StateOnline:
			seen = true
			continue
		case ops.StateUnknown:
			continue
		case ops.StateUnresponsive:
			seen = true
			bad++
		case ops.StateOffline:
			if !seen && (i > 0 || !w.beforehand(seg)) {
				continue
			}
			gone++
			if d := seg.To.Sub(seg.From); d > longest {
				longest, more = d, w.beforehand(seg)
			}
		}
		line := w.during(seg) + "，" + stateNames[seg.State]
		if !w.beforehand(seg) {
			line += " " + text.Span(seg.To.Sub(seg.From))
		}
		s.List = append([]string{line}, s.List...)
	}
	s.Text, s.Bad = "没有断开过", bad > 0
	if gone > 0 {
		s.Text = fmt.Sprintf("断开过 %d 次，最长 %s", gone, text.Span(longest))
		if more {
			s.Text = fmt.Sprintf("断开过 %d 次，最长超过 %s", gone, text.Span(longest))
		}
	}
	if bad > 0 {
		s.Text += fmt.Sprintf("；连着但登录不了 %d 次", bad)
	}
	return s
}

// beforehand tells whether it had been like this since before the week.
func (w week) beforehand(seg ops.Segment) bool { return !seg.From.After(w.from) }

func (w week) during(seg ops.Segment) string {
	from, to := text.When(seg.From, w.now), text.When(seg.To, w.now)
	if w.beforehand(seg) {
		from = "更早"
	}
	if !seg.To.Before(w.now) {
		to = "现在"
	}
	return from + " 到 " + to
}

func (w week) tip(seg ops.Segment) string {
	tip := stateNames[seg.State] + "|" + w.during(seg)
	if !w.beforehand(seg) {
		tip += "，" + text.Span(seg.To.Sub(seg.From))
	}
	return tip
}

// row is one day in the detail of a machine.
type row struct {
	Day   string
	Strip template.HTML
}

// rows leaves out the days on which the machine was not there yet.
func (w week) rows(segments []ops.Segment, since time.Time, label string) []row {
	var out []row
	for i, from := range w.days[:7] {
		if to := w.days[i+1]; to.After(since) {
			out = append(out, row{w.day(i), strip{from: from, to: to, minimum: 0.4, tip: w.tip}.draw(segments, label)})
		}
	}
	return out
}

// whole is the strip in the list.
func (w week) whole(segments []ops.Segment, label string) template.HTML {
	return strip{from: w.from, to: w.now, minimum: 0.7}.draw(segments, label)
}
