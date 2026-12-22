package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/reorx/hop/internal/ops"
)

const (
	sendTimeout = 10 * time.Second
	firstRetry  = time.Minute
	lastRetry   = 10 * time.Minute
)

// target is one place to send to, and how it has been going.
type target struct {
	name  string // ntfy or webhook, as it is stored with what has arrived there
	label string // for people
	send  func(ctx context.Context, m Message, urgent bool) error

	mu       sync.Mutex
	failures int // in a row
	since    time.Time
	reason   string
	retryAt  time.Time
}

func (t *target) nextTry() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.retryAt
}

// deliver sends a message and notes how that went.
func (t *target) deliver(ctx context.Context, m Message, urgent bool) error {
	began := time.Now()
	err := t.send(ctx, m, urgent)
	if err != nil && ctx.Err() != nil { // nobody waited for it, which says nothing about the target
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if err == nil {
		t.failures, t.since, t.reason, t.retryAt = 0, time.Time{}, "", time.Time{}
		return nil
	}
	if t.failures == 0 {
		t.since = began
	}
	t.reason = err.Error()
	t.retryAt = time.Now().Add(min(firstRetry<<min(t.failures, 10), lastRetry))
	t.failures++
	return err
}

// sendError is why a message did not arrive. It never has the address, which may be
// a secret, nor what the errors of net/http say, because that has the address.
type sendError struct {
	message  string
	noAnswer bool
}

func (e *sendError) Error() string { return e.message }

func noAnswer(err error) bool {
	var e *sendError
	return errors.As(err, &e) && e.noAnswer
}

// Test sends a test to every target at the same time.
func (n *Notifier) Test(ctx context.Context) error {
	errs := make([]error, len(n.targets))
	var all sync.WaitGroup
	for i, t := range n.targets {
		all.Go(func() { errs[i] = t.deliver(ctx, n.testMessage(time.Now()), false) })
	}
	all.Wait()
	var failed, fine []string
	for i, t := range n.targets {
		if errs[i] == nil {
			fine = append(fine, t.name)
		} else {
			failed = append(failed, errs[i].Error())
		}
	}
	if len(failed) == 0 {
		return nil
	}
	return errors.New(reasons(failed, fine))
}

// Failing is about what failed again when it was tried again. A single failure is
// not worth a warning.
func (n *Notifier) Failing() (trouble ops.AlertTrouble) {
	var failed, fine []string
	for _, t := range n.targets {
		t.mu.Lock()
		switch {
		case t.failures > 1:
			failed = append(failed, t.reason)
			if trouble.Since.IsZero() || t.since.Before(trouble.Since) {
				trouble.Since = t.since
			}
		case t.failures == 0:
			fine = append(fine, t.name)
		}
		t.mu.Unlock()
	}
	if len(failed) == 0 {
		return ops.AlertTrouble{}
	}
	trouble.Reason, trouble.Partly = reasons(failed, fine), len(fine) > 0
	return trouble
}

func reasons(failed, fine []string) string {
	reason := strings.Join(failed, "，")
	if len(fine) > 0 {
		reason += "（" + strings.Join(fine, "、") + " 正常）"
	}
	return reason
}

func newNtfy(url, token string) *target {
	t := &target{name: "ntfy", label: "ntfy 服务器"}
	client := newClient()
	t.send = func(ctx context.Context, m Message, urgent bool) error {
		// The X- names, because proxies may add a Priority of their own, see RFC 9218.
		header := http.Header{"Content-Type": {"text/plain; charset=utf-8"}, "X-Title": {mime.BEncoding.Encode("utf-8", m.Title)}, "X-Click": {m.URL}, "X-Priority": {"default"}}
		if urgent {
			header.Set("X-Priority", "high")
		}
		if token != "" {
			header.Set("Authorization", "Bearer "+token)
		}
		return post(ctx, client, t.label, url, header, []byte(m.Text))
	}
	return t
}

func newWebhook(url string) *target {
	t := &target{name: "webhook", label: "webhook 的服务器"}
	client := newClient()
	t.send = func(ctx context.Context, m Message, _ bool) error {
		var body bytes.Buffer
		e := json.NewEncoder(&body)
		e.SetEscapeHTML(false)
		if err := e.Encode(m); err != nil {
			return err
		}
		return post(ctx, client, t.label, url, http.Header{"Content-Type": {"application/json"}}, body.Bytes())
	}
	return t
}

// newClient does not follow redirects: these turn a POST into a GET, which would
// look as if it had arrived.
func newClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func post(ctx context.Context, client *http.Client, label, url string, header http.Header, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return &sendError{message: label + "的地址写错了"}
	}
	r.Header = header
	r.Header.Set("User-Agent", "hop")
	response, err := client.Do(r)
	if err != nil {
		return &sendError{unreachable(ctx, label, err), true}
	}
	defer response.Body.Close()
	if _, err := io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10)); err != nil {
		return &sendError{unreachable(ctx, label, err), true}
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return &sendError{message: fmt.Sprintf("%s（HTTP %d）", refusal(label, response.StatusCode), response.StatusCode)}
	}
	return nil
}

func unreachable(ctx context.Context, label string, err error) string {
	var dns *net.DNSError
	var certificate *tls.CertificateVerificationError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Sprintf("%s %d 秒内没有回应", label, sendTimeout/time.Second)
	case errors.As(err, &dns):
		return "找不到 " + label + "，检查地址里的域名"
	case errors.As(err, &certificate):
		return label + "的 HTTPS 证书无效"
	}
	return "连不上 " + label
}

func refusal(label string, status int) string {
	switch {
	case status >= 300 && status < 400:
		return label + "要求转到另一个地址，要直接写最终的地址"
	case slices.Contains([]int{http.StatusUnauthorized, http.StatusForbidden}, status):
		return label + "拒绝了，检查令牌和它的权限"
	case status == http.StatusNotFound:
		return label + "上没有这个地址"
	case status == http.StatusTooManyRequests:
		return label + "拒绝了，因为发得太多"
	case status >= 500:
		return label + "自己出错了"
	}
	return label + "没有接受"
}
