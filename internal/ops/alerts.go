package ops

import (
	"context"
	"errors"
	"time"
)

// Alerts tells people on their phones when a machine needs them. The notifier in
// internal/notify is one. Reasons and errors are for people to read, and never have
// the address or the token to which it sends.
type Alerts interface {
	// Test sends a message that says that it is a test, and returns why it did not arrive.
	Test(ctx context.Context) error
	// Failing is the zero value if there is nothing wrong.
	Failing() AlertTrouble
	// OfflineAfter is how long a machine has to be away before anybody is told,
	// unless it has a setting of its own. It is 0 if nobody is told about that.
	OfflineAfter() time.Duration
}

// AlertTrouble is messages that do not arrive any more.
type AlertTrouble struct {
	Since  time.Time
	Reason string
	Partly bool // they still arrive in another way
}

// ErrAlertsOff is asking for a test when hop has not been told where to send.
var ErrAlertsOff = errors.New("hop 没有开启通知，机器出了问题不会告诉你")

// AlertError is why a test did not arrive.
type AlertError struct{ Err error }

func (e *AlertError) Error() string { return "测试通知没有送到：" + e.Err.Error() }
func (e *AlertError) Unwrap() error { return e.Err }

// UseAlerts is called before anybody uses o, or not at all if alerts are off.
func (o *Ops) UseAlerts(a Alerts) { o.alerts = a }

// TestAlert sends a test and waits until it has arrived.
func (o *Ops) TestAlert(ctx context.Context, by int64) error {
	if err := o.store.RequireAdmin(ctx, by); err != nil {
		return err
	}
	if o.alerts == nil {
		return ErrAlertsOff
	}
	if err := o.alerts.Test(ctx); err != nil {
		return &AlertError{err}
	}
	return nil
}

// AlertsFailing is Alerts.Failing for administrators.
func (o *Ops) AlertsFailing(ctx context.Context, by int64) (AlertTrouble, error) {
	if err := o.store.RequireAdmin(ctx, by); err != nil || o.alerts == nil {
		return AlertTrouble{}, err
	}
	return o.alerts.Failing(), nil
}

// AlertsOn tells whether hop has been told where to send alerts.
func (o *Ops) AlertsOn() bool { return o.alerts != nil }

// OfflineAfter is Alerts.OfflineAfter, and also 0 if alerts are off.
func (o *Ops) OfflineAfter() time.Duration {
	if o.alerts == nil {
		return 0
	}
	return o.alerts.OfflineAfter()
}
