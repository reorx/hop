package hub

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/reorx/hop/internal/store"
)

// login is a session of a person on a machine. It ends when it is no longer in
// connection.logins.
type login struct {
	conn      *connection
	person    *PersonConn
	sessionID int64
	startedAt time.Time
	near      io.ReadWriteCloser // to the person, nil until accepted
	far       io.ReadWriteCloser // to the machine's sshd
	up, down  atomic.Int64       // bytes
}

// Open patches a person through to a machine and returns when the session is
// over. Only once the machine's sshd has answered does it call accept, for the
// person's side of the connection. Before that, a failure can still be explained
// to the person: ErrOffline, ErrNoAnswer, ErrUnreachable, ErrSSHD, a *RefusedError,
// ErrNoAccess, ErrNotAllowed.
func (h *Hub) Open(ctx context.Context, p *PersonConn, machineID int64, accept func() (io.ReadWriteCloser, error)) error {
	c := h.connection(machineID)
	if c == nil && h.checkDirect(ctx, machineID) { // it may be there again
		c = h.connection(machineID)
	}
	if c == nil && h.Status(machineID).State == StateConnecting {
		return ErrUnreachable
	}
	if c == nil {
		return ErrOffline
	}
	far, err := openSSHD(ctx, c.link, openTimeout, p.peer.RemoteIP())
	if err != nil {
		if c.ctx.Err() != nil {
			return ErrOffline
		}
		if isRefusal(err) || errors.Is(err, ErrUnreachable) {
			h.mu.Lock()
			h.askForCheck(c)
			h.mu.Unlock()
		}
		return err
	}
	l, err := h.startLogin(p, c, far)
	if err != nil {
		go far.Close()
		return err
	}
	defer h.drop(func() []io.Closer { return h.endLogin(l, store.ReasonClosed) })
	near, err := accept()
	if err != nil {
		return err
	}
	if h.join(l, near) {
		l.copy()
	}
	return nil
}

func (h *Hub) startLogin(p *PersonConn, c *connection, far io.ReadWriteCloser) (*login, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.people[p]; !ok {
		return nil, ErrNotAllowed
	}
	if may, err := h.store.MayLogin(context.Background(), p.ID, c.machine.id); err != nil {
		return nil, err
	} else if !may {
		return nil, ErrNoAccess
	}
	if c.machine.conn != c {
		return nil, ErrOffline
	}
	if c.state == StateUnresponsive { // not any more
		h.askForCheck(c)
	}
	now := time.Now()
	id, err := h.store.StartSession(context.Background(), p.ID, c.machine.id, p.peer.RemoteIP(), now)
	if err != nil {
		return nil, err
	}
	l := &login{conn: c, person: p, sessionID: id, startedAt: now, far: far}
	c.logins[l], p.logins[l] = struct{}{}, struct{}{}
	return l, nil
}

// join adds the person's side, unless the session was ended in the meantime.
func (h *Hub) join(l *login, near io.ReadWriteCloser) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := l.conn.logins[l]; !ok {
		go near.Close()
		return false
	}
	l.near = near
	return true
}

func (h *Hub) endLogins(logins map[*login]struct{}, reason string) (closing []io.Closer) {
	for l := range logins {
		closing = append(closing, h.endLogin(l, reason)...)
	}
	return closing
}

// endLogin works like endConnection.
func (h *Hub) endLogin(l *login, reason string) []io.Closer {
	if _, ok := l.conn.logins[l]; !ok {
		return nil
	}
	delete(l.conn.logins, l)
	delete(l.person.logins, l)
	record(h.store.EndSession(context.Background(), l.sessionID, store.SessionEnd{
		At: time.Now(), Reason: reason, BytesUp: l.up.Load(), BytesDown: l.down.Load(),
	}))
	if l.near == nil {
		return []io.Closer{l.far}
	}
	return []io.Closer{l.near, l.far}
}

// copy moves bytes until both sides have finished. When one has, the other is
// told, and may go on in its direction.
func (l *login) copy() {
	var both sync.WaitGroup
	both.Go(func() {
		io.Copy(counter{l.far, &l.up}, l.near)
		closeWrite(l.far)
	})
	both.Go(func() {
		io.Copy(counter{l.near, &l.down}, l.far)
		closeWrite(l.near)
	})
	both.Wait()
}

func closeWrite(c io.ReadWriteCloser) {
	if half, ok := c.(interface{ CloseWrite() error }); ok {
		half.CloseWrite()
	}
}

type counter struct {
	io.Writer
	n *atomic.Int64
}

func (c counter) Write(b []byte) (int, error) {
	n, err := c.Writer.Write(b)
	c.n.Add(int64(n))
	return n, err
}

// openSSHD connects to the machine's sshd and waits for it to say that it is one.
func openSSHD(ctx context.Context, link Link, timeout time.Duration, origin string) (io.ReadWriteCloser, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	channel, err := link.Open(ctx, origin)
	if errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, ErrUnreachable) {
		return nil, ErrNoAnswer
	}
	if err != nil {
		return nil, err
	}
	return awaitGreeting(ctx, channel)
}

// isRefusal tells the errors that are the sshd's from those of the connection.
func isRefusal(err error) bool {
	var refused *RefusedError
	return errors.Is(err, ErrSSHD) || errors.As(err, &refused)
}
