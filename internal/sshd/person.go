package sshd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/names"
	"github.com/reorx/hop/internal/store"
)

// servePerson connects a person to machines and runs their commands, any number
// of each at the same time.
func (s *Server) servePerson(ctx context.Context, conn *ssh.ServerConn, chans <-chan ssh.NewChannel, reqs <-chan *ssh.Request, who identity) {
	p, err := s.Hub.AttachPerson(ctx, who.id, who.fingerprint, peer{conn})
	if err != nil {
		slog.Info("person turned away", "person", who.id, "ip", remoteIP(conn.RemoteAddr()), "error", err)
		return
	}
	defer p.Detach()
	if err := s.Store.TouchKey(ctx, who.fingerprint, time.Now()); err != nil {
		slog.Error("cannot record the use of a key", "error", err)
	}
	go refuseRequests(reqs)
	for c := range chans {
		switch c.ChannelType() {
		case "direct-tcpip":
			s.handlers.Go(func() { s.connect(ctx, p, c) })
		case "session":
			s.handlers.Go(func() { s.session(ctx, p, c) })
		default:
			reject(c, ssh.UnknownChannelType, "hop does not offer this")
		}
	}
}

// connect patches a person through to the machine that ssh -J or ssh -W named.
func (s *Server) connect(ctx context.Context, p *hub.PersonConn, c ssh.NewChannel) {
	var to connectionTo
	if err := ssh.Unmarshal(c.ExtraData(), &to); err != nil {
		reject(c, ssh.ConnectionFailed, "malformed request")
		return
	}
	m, err := s.lookUp(ctx, to.Host)
	if err == nil && to.Port != sshPort {
		err = notReachable("only port 22 is available, use ssh -L for other ports")
	}
	if err == nil {
		err = s.whyNotActive(m)
	}
	if err == nil {
		err = s.Hub.Open(ctx, p, m.ID, func() (io.ReadWriteCloser, error) {
			channel, reqs, err := c.Accept()
			if err != nil {
				return nil, errPersonLeft
			}
			go ssh.DiscardRequests(reqs)
			return channel, nil
		})
	}
	if err != nil && !errors.Is(err, errPersonLeft) {
		reject(c, ssh.ConnectionFailed, s.explain(ctx, m, err))
	}
}

// errPersonLeft means that there is nobody left to explain anything to.
var errPersonLeft = errors.New("the person has left")

// notReachable is a reason that is shown as it is.
type notReachable string

func (r notReachable) Error() string { return string(r) }

func (s *Server) lookUp(ctx context.Context, host string) (store.Machine, error) {
	name, err := names.ParseHost(host)
	if err != nil {
		if name = printable(host); name == "" || len(name) != len(host) || len(name) > 100 {
			name = "that"
		}
		return store.Machine{}, notReachable(name + " is not a known machine")
	}
	m, err := s.Store.MachineByName(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return m, notReachable(name + " is not a known machine")
	}
	return m, err
}

func (s *Server) whyNotActive(m store.Machine) error {
	switch {
	case m.CanDialIn(time.Now()):
		return nil
	case m.Status == store.StatusInvited:
		return notReachable(m.Name + " has not been enrolled yet")
	case m.Status == store.StatusPending:
		return notReachable(m.Name + " is waiting for confirmation")
	}
	return notReachable(m.Name + " has been revoked")
}

// explain turns an error into what ssh shows to the person. ssh garbles anything
// but ASCII there, so these are in English.
func (s *Server) explain(ctx context.Context, m store.Machine, err error) string {
	var reason notReachable
	var refused *hub.RefusedError
	switch {
	case errors.As(err, &reason):
		return string(reason)
	case errors.As(err, &refused):
		return fmt.Sprintf("%s's sshd refused the connection: %s", m.Name, refused.Line)
	case errors.Is(err, hub.ErrSSHD):
		return m.Name + " is connected but its sshd is not responding"
	case errors.Is(err, hub.ErrNoAnswer):
		return m.Name + " did not answer in time"
	case errors.Is(err, hub.ErrOffline):
		return s.explainOffline(ctx, m)
	case errors.Is(err, hub.ErrStopped):
		return "hop is restarting, try again in a moment"
	case errors.Is(err, hub.ErrNotAllowed):
		return "you are no longer allowed to use hop"
	}
	slog.Error("cannot connect a person", "machine", m.Name, "error", err)
	return "hop has an internal error, see its log"
}

func (s *Server) explainOffline(ctx context.Context, m store.Machine) string {
	// It may be offline because it was revoked a moment ago.
	if now, err := s.Store.MachineByID(ctx, m.ID); err == nil && s.whyNotActive(now) != nil {
		return s.whyNotActive(now).Error()
	}
	last, err := s.Store.LastOffline(ctx)
	since, ok := last[m.ID]
	if err != nil {
		slog.Error("cannot look up when a machine was online", "machine", m.Name, "error", err)
	}
	if !ok && m.ConfirmedAt != nil {
		since = *m.ConfirmedAt
	}
	return m.Name + " is offline since " + since.Local().Format("2006-01-02 15:04")
}

// reject refuses a channel. message is for ssh to show.
func reject(c ssh.NewChannel, reason ssh.RejectionReason, message string) {
	c.Reject(reason, printable(message))
}

// printable drops everything but printable ASCII.
func printable(s string) string {
	return strings.Map(func(c rune) rune {
		if c < ' ' || c > '~' {
			return -1
		}
		return c
	}, s)
}
