package sshd

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

const (
	maxReport     = 16 << 10
	enrollTimeout = 20 * time.Second
	enrollEvery   = time.Minute
	enrollAtMost  = 10 // per source and enrollEvery
	commandKeys   = "keys"
)

// Exit codes of enroll. The install script tells them apart: only 1, or no
// answer at all, leaves open whether the machine is registered now.
const (
	enrolled          = 0
	enrollFailed      = 1
	enrollMalformed   = 2
	enrollInvalidCode = 3
	enrollKeyInUse    = 4
	enrollTooOften    = 5
	enrollOtherUser   = 6 // the answer has the name and the user of the invitation
)

// Enroller is what machines can ask for before anybody has let them in; *ops.Ops.
type Enroller interface {
	Enroll(ctx context.Context, r ops.EnrollRequest) (ops.EnrollResult, error)
	LoginKeys(ctx context.Context, key ssh.PublicKey, startup string) (ops.EnrollResult, error)
}

// serveEnroll answers one command: an invite code with a report as its input, or
// keys. The key of the connection says which machine it is.
func (s *Server) serveEnroll(ctx context.Context, conn *ssh.ServerConn, chans <-chan ssh.NewChannel, reqs <-chan *ssh.Request, key ssh.PublicKey) {
	go refuseRequests(reqs)
	allowed := s.enrolling.allow(sourceOf(conn.RemoteAddr()), time.Now())
	served := false
	for c := range chans { // ends when the machine hangs up, or in time
		if served || c.ChannelType() != "session" {
			reject(c, ssh.Prohibited, "enroll takes one command and nothing else")
			continue
		}
		served = true
		s.handlers.Go(func() { s.enrollSession(ctx, conn, c, key, allowed) })
	}
}

func (s *Server) enrollSession(ctx context.Context, conn *ssh.ServerConn, c ssh.NewChannel, key ssh.PublicKey, allowed bool) {
	channel, reqs, err := c.Accept()
	if err != nil {
		return
	}
	defer channel.Close()
	command, _, ok := awaitCommand(reqs)
	if !ok {
		return
	}
	go refuseRequests(reqs)
	ip := remoteIP(conn.RemoteAddr())
	code := contain(channel.Stderr(), "enroll from "+ip, func() int {
		if !allowed {
			fmt.Fprintln(channel.Stderr(), "这个地址一分钟内问了太多次，请等一分钟再试")
			return enrollTooOften
		}
		return s.enroll(ctx, channel, command, key, ip)
	})
	slog.Info("enroll", "ip", ip, "key", ssh.FingerprintSHA256(key), "exit_code", code)
	exit(channel, code)
}

func (s *Server) enroll(ctx context.Context, channel ssh.Channel, command string, key ssh.PublicKey, ip string) int {
	result, err := s.register(ctx, channel, command, key, ip)
	var inUse *ops.KeyInUseError
	var otherUser *store.OtherUserError
	var malformed malformedReport
	switch {
	case err == nil:
		io.WriteString(channel, enrollAnswer(result))
		return enrolled
	case errors.Is(err, ops.ErrInvalidCode):
		fmt.Fprintln(channel.Stderr(), "the code or the key is not valid")
		return enrollInvalidCode
	case errors.As(err, &inUse):
		fmt.Fprintln(channel.Stderr(), "this key belongs to somebody else")
		return enrollKeyInUse
	case errors.As(err, &otherUser):
		io.WriteString(channel, enrollAnswer(ops.EnrollResult{Name: otherUser.Name, User: otherUser.User}))
		fmt.Fprintln(channel.Stderr(), err)
		return enrollOtherUser
	case errors.As(err, &malformed), errors.Is(err, ops.ErrHostKeys), errors.Is(err, ops.ErrOwnUser), errors.Is(err, ops.ErrStartup):
		fmt.Fprintln(channel.Stderr(), err)
		return enrollMalformed
	}
	slog.Error("cannot enroll a machine", "ip", ip, "error", err)
	fmt.Fprintln(channel.Stderr(), "hop 内部出错，详情见 hop 的日志")
	return enrollFailed
}

func (s *Server) register(ctx context.Context, input io.Reader, command string, key ssh.PublicKey, ip string) (ops.EnrollResult, error) {
	if command == commandKeys {
		startup, err := parseStartup(input)
		if err != nil {
			return ops.EnrollResult{}, err
		}
		return s.Enroller.LoginKeys(ctx, key, startup)
	}
	r, err := parseReport(input)
	if err != nil {
		return ops.EnrollResult{}, err
	}
	r.Code, r.Key, r.RemoteIP = command, key, ip
	return s.Enroller.Enroll(ctx, r)
}

type malformedReport string

func (m malformedReport) Error() string { return string(m) }

// parseReport reads what a machine says about itself. Which of the values make sense
// together is up to ops.
func parseReport(input io.Reader) (r ops.EnrollRequest, err error) {
	needed := map[string]*string{"hostname": &r.Hostname, "os": &r.OS, "arch": &r.Arch}
	once := map[string]*string{"user": &r.User, "startup": &r.Startup, "instead-of": &r.InsteadOf}
	maps.Copy(once, needed)
	if err := parseLines(input, once, map[string]*[]string{"host-key": &r.HostKeys}); err != nil {
		return r, err
	}
	for key, value := range needed {
		if *value == "" {
			return r, malformedReport("the report lacks " + key)
		}
	}
	return r, nil
}

// parseStartup reads what may come with the command keys: nothing, or how the machine
// starts now.
func parseStartup(input io.Reader) (startup string, err error) {
	err = parseLines(input, map[string]*string{"startup": &startup}, nil)
	return startup, err
}

// parseLines reads lines of a key, a space and a value. Keys of once come at most once.
func parseLines(input io.Reader, once map[string]*string, often map[string]*[]string) error {
	text, err := io.ReadAll(io.LimitReader(input, maxReport+1))
	if err != nil {
		return err
	}
	if len(text) > maxReport {
		return malformedReport("the report is longer than 16 KB")
	}
	for line := range strings.Lines(string(text)) {
		key, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		value = strings.TrimSpace(value)
		field, list := once[key], often[key]
		switch {
		case field == nil && list == nil:
			return malformedReport(fmt.Sprintf("the report has a line that starts with %.20q", key))
		case value == "":
			return malformedReport("the report has no value for " + key)
		case list != nil:
			*list = append(*list, value)
		case *field != "":
			return malformedReport("the report has " + key + " twice")
		default:
			*field = value
		}
	}
	return nil
}

func enrollAnswer(r ops.EnrollResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "name %s\nuser %s\n", r.Name, r.User)
	if r.CheckCode != "" {
		fmt.Fprintf(&b, "check %s\n", r.CheckCode)
	}
	for _, key := range r.LoginKeys {
		fmt.Fprintf(&b, "key %s\n", key)
	}
	return b.String()
}

// The key of an enrolling machine is not in the database yet, so it travels in
// the permissions itself.
func enrollPermissions(key ssh.PublicKey) *ssh.Permissions {
	return &ssh.Permissions{Extensions: map[string]string{
		"hop-role": string(roleEnroll), "hop-key": base64.StdEncoding.EncodeToString(key.Marshal()),
	}}
}

func enrollKey(p *ssh.Permissions) ssh.PublicKey {
	blob, err := base64.StdEncoding.DecodeString(p.Extensions["hop-key"])
	if err != nil {
		panic("sshd: permissions without a key") // written by enrollPermissions
	}
	key, err := ssh.ParsePublicKey(blob)
	if err != nil {
		panic("sshd: permissions with a broken key")
	}
	return key
}

// rateLimit allows each source enrollAtMost in any enrollEvery. What it turns
// down does not count, or else a script that keeps trying would never get in.
type rateLimit struct {
	mu     sync.Mutex
	past   map[netip.Prefix][]time.Time // oldest first
	purged time.Time
}

func (l *rateLimit) allow(source netip.Prefix, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.past == nil {
		l.past = map[netip.Prefix][]time.Time{}
	}
	if now.Sub(l.purged) >= enrollEvery {
		for s, times := range l.past {
			if now.Sub(times[len(times)-1]) >= enrollEvery {
				delete(l.past, s)
			}
		}
		l.purged = now
	}
	times := l.past[source]
	for len(times) > 0 && now.Sub(times[0]) >= enrollEvery {
		times = times[1:]
	}
	allowed := len(times) < enrollAtMost
	if allowed {
		times = append(times, now)
	}
	if len(times) > 0 {
		l.past[source] = times
	}
	return allowed
}
