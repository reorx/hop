package text

import (
	"time"

	"github.com/reorx/hop/internal/ops"
)

// WhenAfter puts a moment after a word. There is a space only before digits.
func WhenAfter(word string, t, now time.Time) string {
	when := When(t, now)
	if when[0] >= '0' && when[0] <= '9' {
		return word + " " + when
	}
	return word + when
}

// AlertsFailing warns that nobody is told any more when a machine needs them.
func AlertsFailing(trouble ops.AlertTrouble, now time.Time) string {
	return AlertsFailingSince(trouble, now) + "：" + trouble.Reason + "。"
}

// AlertsFailingSince is the same without the reason.
func AlertsFailingSince(trouble ops.AlertTrouble, now time.Time) string {
	since := WhenAfter("通知从", trouble.Since, now) + " 起"
	if trouble.Partly {
		since += "有一处"
	}
	return since + "一直发不出去"
}
