package httpd

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/text"
)

// bell is what every page tells administrators about alerts: that they do not
// arrive, or what came of a test.
type bell struct {
	State       string // changes with what is wrong, but not with a test
	Title, Text string
	Bad         bool
	Again       bool // offer another test
	Dismiss     bool
}

// tested is what came of a test. err is nil if it was sent.
type tested struct{ err error }

func (s *site) bell(ctx context.Context, who ops.WebSession, test *tested, now time.Time) (on bool, b *bell, err error) {
	if !s.Ops.AlertsOn() {
		return false, nil, nil
	}
	trouble, err := s.Ops.AlertsFailing(ctx, who.PersonID)
	if err != nil {
		return true, nil, err
	}
	b = &bell{}
	if trouble.Reason != "" {
		b.State = trouble.Since.UTC().Format(time.RFC3339) + " " + trouble.Reason
	}
	switch {
	case test != nil && test.err == nil:
		b.Title, b.Text, b.Dismiss = "测试通知已经发出，", "看看手机收到没有。", true
	case trouble.Reason != "":
		why, until := "原因：", "修好之前，机器出了问题你收不到通知。"
		if test != nil {
			why = "刚才又试了一次，还是不行："
		}
		if trouble.Partly {
			until = "修好之前，机器出了问题，只有正常的那一个会收到通知。"
		}
		b.Title, b.Text, b.Bad, b.Again = text.AlertsFailingSince(trouble, now)+"。", why+trouble.Reason+"。"+until, true, true
	case test != nil:
		b.Title, b.Text, b.Bad, b.Again, b.Dismiss = "测试通知没有送到。", "原因："+test.err.Error()+"。", true, true, true
	}
	return true, b, nil
}

// testAlert answers with a whole page, of which the script only takes the bell: a
// form on the page that it was sent from stays as it is.
func (s *site) testAlert(w http.ResponseWriter, r *http.Request, who ops.WebSession) {
	err := s.Ops.TestAlert(r.Context(), who.PersonID)
	var failed *ops.AlertError
	title, code, test := "测试通知已经发出", http.StatusOK, &tested{}
	switch {
	case errors.Is(err, ops.ErrAlertsOff):
		title, code = err.Error()+"。", http.StatusUnprocessableEntity
	case errors.As(err, &failed):
		title, code, test.err = "测试通知没有送到", http.StatusUnprocessableEntity, failed.Err
	case err != nil:
		s.fail(w, r, err)
		return
	}
	s.show(w, r, code, "missing", frame{Title: title, Who: who, Tested: test}, missing{Name: title})
}
