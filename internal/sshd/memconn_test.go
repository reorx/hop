package sshd

import (
	"io"
	"net"
	"os"
	"sync"
	"time"
)

// memConn is one end of a connection in memory. Unlike net.Pipe it buffers what
// is written, which SSH needs, and unlike a real one it works on synctest's fake
// clock and can come from any address.
type memConn struct {
	in, out *memBuffer
	remote  net.Addr
}

type memBuffer struct {
	mu       sync.Mutex
	changed  *sync.Cond
	data     []byte
	closed   bool
	frozen   bool
	deadline time.Time
}

func newMemBuffer() *memBuffer {
	b := &memBuffer{}
	b.changed = sync.NewCond(&b.mu)
	return b
}

// newMemConn returns the server's end, which sees a client at ip, and the client's.
func newMemConn(ip string) (server, client *memConn) {
	up, down := newMemBuffer(), newMemBuffer()
	return &memConn{up, down, &net.TCPAddr{IP: net.ParseIP(ip), Port: 50000}},
		&memConn{down, up, &net.TCPAddr{IP: net.IPv4(203, 0, 113, 1), Port: 17300}}
}

func (b *memBuffer) read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for {
		switch {
		case !b.deadline.IsZero() && !time.Now().Before(b.deadline):
			return 0, os.ErrDeadlineExceeded
		case len(b.data) > 0:
			n := copy(p, b.data)
			b.data = b.data[n:]
			return n, nil
		case b.closed:
			return 0, io.EOF
		}
		b.changed.Wait()
	}
}

func (b *memBuffer) write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return 0, io.ErrClosedPipe
	}
	if b.frozen {
		return len(p), nil
	}
	b.data = append(b.data, p...)
	b.changed.Broadcast()
	return len(p), nil
}

// freeze loses everything written from now on, without telling anybody.
func (b *memBuffer) freeze() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.frozen = true
}

func (b *memBuffer) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.changed.Broadcast()
}

func (b *memBuffer) setDeadline(t time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.deadline = t
	b.changed.Broadcast()
	if !t.IsZero() {
		time.AfterFunc(time.Until(t), b.changed.Broadcast)
	}
}

func (c *memConn) Read(p []byte) (int, error)        { return c.in.read(p) }
func (c *memConn) Write(p []byte) (int, error)       { return c.out.write(p) }
func (c *memConn) Close() error                      { c.in.close(); c.out.close(); return nil }
func (c *memConn) LocalAddr() net.Addr               { return &net.TCPAddr{} }
func (c *memConn) RemoteAddr() net.Addr              { return c.remote }
func (c *memConn) SetDeadline(t time.Time) error     { c.in.setDeadline(t); return nil }
func (c *memConn) SetReadDeadline(t time.Time) error { c.in.setDeadline(t); return nil }
func (c *memConn) SetWriteDeadline(time.Time) error  { return nil }

func (c *memConn) isClosed() bool {
	c.in.mu.Lock()
	defer c.in.mu.Unlock()
	return c.in.closed
}

// memListener accepts what connect puts in.
type memListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newMemListener() *memListener {
	return &memListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *memListener) connect(ip string) *memConn {
	server, client := newMemConn(ip)
	select {
	case l.conns <- server:
	case <-l.closed:
		server.Close()
	}
	return client
}

func (l *memListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *memListener) Close() error   { l.once.Do(func() { close(l.closed) }); return nil }
func (l *memListener) Addr() net.Addr { return &net.TCPAddr{} }
