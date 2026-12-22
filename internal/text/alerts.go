package text

import "time"

// WhenAfter puts a moment after a word. There is a space only before digits.
func WhenAfter(word string, t, now time.Time) string {
	when := When(t, now)
	if when[0] >= '0' && when[0] <= '9' {
		return word + " " + when
	}
	return word + when
}

// AlertsFailing warns that nobody is told any more when a machine needs them.
func AlertsFailing(since time.Time, reason string, now time.Time) string {
	return WhenAfter("通知从", since, now) + " 起一直发不出去：" + reason + "。"
}
