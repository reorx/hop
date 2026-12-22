package httpd

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
	"github.com/reorx/hop/internal/text"
)

// line is a recorded event as people read it.
type line struct {
	Time    string
	Machine string
	Text    string
}

// records is the page of everything that is recorded.
type records struct {
	Since, Machines, Kinds []option
	Days                   []recordedDay
	Older                  string // the address of what comes before, or ""
}

type option struct {
	Value, Label string
	Chosen       bool
}

type recordedDay struct {
	Name  string
	Lines []line
}

const recordsPerPage = 200

type kindOfEvents struct {
	key, label string
	kinds      []string
}

var kindsOfEvents = []kindOfEvents{
	{"", "全部", nil},
	{"login", "登录", []string{store.EventLogin, store.EventLogout, store.EventKicked, store.EventWebLogin}},
	{"link", "上下线", []string{store.EventOnline, store.EventOffline, store.EventSSHDDown, store.EventSSHDUp, store.EventHostKeyChanged, store.EventKeyReused}},
	{"enroll", "接入和吊销", []string{store.EventInvited, store.EventEnrolled, store.EventCodeMismatch, store.EventConfirmed, store.EventRefused, store.EventAdded, store.EventUpdated, store.EventRevoked, store.EventExpired}},
	{"people", "人员和权限", []string{store.EventPersonAdded, store.EventPersonKeyAdded, store.EventRoleChanged, store.EventGranted, store.EventUngranted, store.EventPersonRemoved}},
	{"hop", "hop 启动和停止", []string{store.EventStarted, store.EventStopped}},
}

// sinceDays is how many days each choice covers, today included. 0 is all.
var sinceDays = []struct {
	key, label string
	days       int
}{{"1", "今天", 1}, {"7", "最近 7 天", 7}, {"30", "最近 30 天", 30}, {"all", "全部", 0}}

const defaultSince = "7"

func (s *site) log(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	now := time.Now().In(time.Local)
	q := r.URL.Query()
	var page records
	f := store.EventFilter{Machine: q.Get("machine"), Before: placeIn(q.Get("before")), Limit: recordsPerPage + 1}

	since := q.Get("since")
	if !slices.ContainsFunc(page.sinceOptions(since), func(o option) bool { return o.Chosen }) {
		since = defaultSince
	}
	page.Since = page.sinceOptions(since)
	for _, one := range sinceDays {
		if one.key == since && one.days > 0 {
			f.Since = ops.StartOfDay(now.Year(), now.Month(), now.Day()-one.days+1, time.Local)
		}
	}
	kind := ""
	for _, one := range kindsOfEvents {
		chosen := one.key == q.Get("kind")
		if chosen {
			f.Kinds, kind = one.kinds, one.key
		}
		page.Kinds = append(page.Kinds, option{one.key, one.label, chosen})
	}
	var err error
	if page.Machines, err = s.machineOptions(r.Context(), who, f.Machine); err != nil {
		s.fail(w, r, err)
		return
	}
	events, err := s.Ops.Events(r.Context(), who.PersonID, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	here := func(since string, before store.EventPlace) string {
		return "/log?" + url.Values{"machine": {f.Machine}, "since": {since}, "kind": {kind}, "before": {placeText(before)}}.Encode()
	}
	if len(events) > recordsPerPage {
		events = events[:recordsPerPage]
		page.Older = here(since, events[len(events)-1].Place())
	} else if !f.Since.IsZero() { // go on beyond the chosen time, if there is anything
		f.Before = store.EventPlace{At: f.Since}
		f.Since, f.Limit = time.Time{}, 1
		older, err := s.Ops.Events(r.Context(), who.PersonID, f)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if len(older) > 0 {
			page.Older = here("all", f.Before)
		}
	}
	page.Days = recordedDays(events, now)
	s.show(w, r, http.StatusOK, "log", frame{Title: "记录", Address: r.URL.RequestURI(), Who: who, Section: "log"}, page)
}

func (records) sinceOptions(chosen string) []option {
	var out []option
	for _, one := range sinceDays {
		out = append(out, option{one.key, one.label, one.key == chosen})
	}
	return out
}

// machineOptions has each name once, however many machines had it.
func (s *site) machineOptions(ctx context.Context, by ops.WebSession, chosen string) ([]option, error) {
	machines, err := s.Ops.Machines(ctx, by.PersonID, true)
	if err != nil {
		return nil, err
	}
	out := []option{{"", "全部", chosen == ""}}
	for _, m := range machines {
		if o := (option{m.Name, m.Name, m.Name == chosen}); o != out[len(out)-1] {
			out = append(out, o)
		}
	}
	if !slices.ContainsFunc(out, func(o option) bool { return o.Chosen }) {
		out = append(out, option{chosen, chosen, true})
	}
	return out, nil
}

func recordedDays(events []store.Event, now time.Time) []recordedDay {
	var out []recordedDay
	for _, e := range events {
		at := e.At.In(time.Local)
		name, _, _ := strings.Cut(text.When(e.At, now), " ")
		if n := len(out); n == 0 || out[n-1].Name != name {
			out = append(out, recordedDay{Name: name})
		}
		day := &out[len(out)-1]
		day.Lines = append(day.Lines, line{Time: at.Format("15:04"), Machine: e.Machine, Text: text.Event(e)})
	}
	return out
}

// An event is found again by when it was and its ID.
func placeText(p store.EventPlace) string { return fmt.Sprintf("%d-%d", p.At.UnixMilli(), p.ID) }

func placeIn(s string) store.EventPlace {
	at, id, _ := strings.Cut(s, "-")
	ms, err1 := strconv.ParseInt(at, 10, 64)
	n, err2 := strconv.ParseInt(id, 10, 64)
	if cmp.Or(err1, err2) != nil || ms < 0 {
		return store.EventPlace{}
	}
	return store.EventPlace{At: time.UnixMilli(ms), ID: n}
}
