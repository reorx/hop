package ops

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/store"
)

// Settings are what people decide about a machine. Fields that are nil keep
// their value.
type Settings struct {
	Group *string // "" for none
	Until *string // the last day, such as 2027-03-31, or "" for no expiry
	Note  *string

	// Only for Update.
	Address    *string // host or host:port, of a machine that hop connects to
	AlertAfter *string // how long it may be away before people are told, such as 12h, "never" or "default"
}

const (
	maxGroup = 31
	maxNote  = 500
	maxYear  = 2999 // stored times sort as text, which ends with year 9999
)

// update checks the settings. A zero ExpiresAt removes the expiry.
func (s Settings) update(now time.Time) (u store.MachineUpdate, err error) {
	if s.Group != nil {
		if err := checkGroup(*s.Group); err != nil {
			return u, err
		}
	}
	if s.Note != nil {
		if err := checkNote(*s.Note); err != nil {
			return u, err
		}
	}
	if s.Until != nil {
		var at time.Time
		if *s.Until != "" {
			if at, err = endOfDay(*s.Until, now); err != nil {
				return u, err
			}
		}
		u.ExpiresAt = &at
	}
	if s.Address != nil {
		address, err := parseAddress(*s.Address)
		if err != nil {
			return u, err
		}
		u.Address = &address
	}
	if s.AlertAfter != nil {
		after, err := parseAlertAfter(*s.AlertAfter)
		if err != nil {
			return u, err
		}
		u.AlertAfter = &after
	}
	u.Group, u.Note = s.Group, s.Note
	return u, nil
}

// maxAlertAfter keeps a slip from turning into never.
const maxAlertAfter = 30 * 24 * time.Hour

var alertAfter = regexp.MustCompile(`^([0-9]{1,5})([mhd])$`)

// parseAlertAfter returns what goes into a store.MachineUpdate.
func parseAlertAfter(s string) (time.Duration, error) {
	switch s {
	case "never":
		return 0, nil
	case "default":
		return -1, nil
	}
	match := alertAfter.FindStringSubmatch(s)
	if match == nil {
		return 0, badInput(FieldAlertAfter, "断开多久才通知，要写成 30m、12h 或 2d 这样，分别是分钟、小时、天。never 是不通知，default 是改回默认")
	}
	n, _ := strconv.Atoi(match[1])
	after := time.Duration(n) * map[string]time.Duration{"m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}[match[2]]
	switch {
	case after == 0:
		return 0, badInput(FieldAlertAfter, "断开多久才通知，最短 1 分钟。不想收到通知就写 never")
	case after > maxAlertAfter:
		return 0, badInput(FieldAlertAfter, "断开多久才通知，最长 30 天。不想收到通知就写 never")
	}
	return after, nil
}

// Mistakes finds all that is wrong with the settings, by field. Update and Invite
// stop at the first.
func (s Settings) Mistakes() map[string]error {
	out := map[string]error{}
	for _, one := range []Settings{{Group: s.Group}, {Until: s.Until}, {Note: s.Note}, {Address: s.Address}, {AlertAfter: s.AlertAfter}} {
		var bad *InputError
		if _, err := one.update(time.Now()); errors.As(err, &bad) {
			out[bad.Field] = bad
		}
	}
	return out
}

// Mistakes is like that of Settings, with the name and the user.
func (o InviteOptions) Mistakes(name string) map[string]error {
	out := o.Settings.Mistakes()
	if _, err := names.ParseHost(name); err != nil {
		out[FieldName] = err
	}
	if o.User != nil {
		if err := checkUser(*o.User); err != nil {
			out[FieldUser] = err
		}
	}
	return out
}

func checkGroup(group string) error {
	for _, c := range group {
		if !unicode.IsPrint(c) || c == ' ' || c == utf8.RuneError {
			return badInput(FieldGroup, "分组名里不能有空格和看不见的字符")
		}
	}
	if strings.HasPrefix(group, "-") { // the command line takes "-" for no group
		return badInput(FieldGroup, "分组名不能以 - 开头")
	}
	if utf8.RuneCountInString(group) > maxGroup {
		return badInput(FieldGroup, "分组名最长 %d 个字符", maxGroup)
	}
	return nil
}

func checkNote(note string) error {
	if !utf8.ValidString(note) {
		return badInput(FieldNote, "备注里有乱码，请用 UTF-8 编码")
	}
	if utf8.RuneCountInString(note) > maxNote {
		return badInput(FieldNote, "备注最长 %d 个字符", maxNote)
	}
	return nil
}

var userName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,31}$`)

// checkUser is strict because a script on the machine gets the name, and it may run
// as root there. $ in a Go regexp does not match before a final line break.
func checkUser(user string) error {
	if !userName.MatchString(user) {
		return badInput(FieldUser, "登录用户应是机器上的用户名，例如 root 或 ubuntu")
	}
	return nil
}

// endOfDay is the first moment after a day such as 2027-03-31, in the time zone
// of now. Days that are over before now are refused.
func endOfDay(date string, now time.Time) (time.Time, error) {
	day, err := time.Parse("2006-1-2", date)
	if err != nil || day.Year() > maxYear {
		return time.Time{}, badInput(FieldUntil, "到期日要写成 %s 这样的日期", now.AddDate(0, 3, 0).Format(time.DateOnly))
	}
	end := StartOfDay(day.Year(), day.Month(), day.Day()+1, now.Location())
	if !end.After(now) {
		return time.Time{}, badInput(FieldUntil, "到期日不能早于今天")
	}
	return end, nil
}

// StartOfDay differs from midnight where the clocks change at midnight. Then
// midnight is skipped, so the day starts when they change, or it comes twice.
func StartOfDay(year int, month time.Month, day int, loc *time.Location) time.Time {
	midnight := time.Date(year, month, day, 0, 0, 0, 0, loc)
	noon := time.Date(year, month, day, 12, 0, 0, 0, loc)
	since, until := midnight.ZoneBounds()
	if !sameDay(midnight, noon) { // skipped, and time.Date chose the hour before
		return until
	}
	if before := since.Add(-time.Nanosecond); !since.IsZero() && sameDay(before, noon) {
		_, offset := before.Zone()
		return time.Date(year, month, day, 0, 0, 0, 0, time.FixedZone("", offset)).In(loc)
	}
	return midnight
}

func sameDay(a, b time.Time) bool { return a.Format(time.DateOnly) == b.Format(time.DateOnly) }

// LastDay is the day at whose end something expires, as people entered it.
func LastDay(expiresAt time.Time) string {
	return expiresAt.Add(-time.Nanosecond).In(time.Local).Format(time.DateOnly)
}

// OneLine makes any text fit on one line of a terminal: no line breaks, and
// nothing that could move the cursor or reverse the direction of writing.
func OneLine(s string) string {
	return strings.Map(func(c rune) rune {
		switch {
		case unicode.IsSpace(c):
			return ' '
		case !unicode.IsPrint(c):
			return -1
		}
		return c
	}, strings.ToValidUTF8(s, string(utf8.RuneError)))
}

// Shorten cuts s after limit characters.
func Shorten(s string, limit int) string {
	if runes := []rune(s); len(runes) > limit {
		return string(runes[:limit])
	}
	return s
}
