package hub

import (
	"bytes"
	"context"
	"io"
	"strings"
)

const (
	maxGreeting    = 4096
	maxRefusedLine = 100
)

// greeted is a connection to an sshd of which the beginning was read ahead.
type greeted struct {
	channel io.ReadWriteCloser
	ahead   []byte
}

func (g *greeted) Read(b []byte) (int, error) {
	if len(g.ahead) > 0 {
		n := copy(b, g.ahead)
		g.ahead = g.ahead[n:]
		return n, nil
	}
	return g.channel.Read(b)
}

func (g *greeted) Write(b []byte) (int, error) { return g.channel.Write(b) }
func (g *greeted) Close() error                { return g.channel.Close() }
func (g *greeted) CloseWrite() error           { closeWrite(g.channel); return nil }

// awaitGreeting reads until a line starts with SSH-, which is how an SSH server
// introduces itself. What came before and with it is not lost to the reader of
// the result. An sshd that has reasons to turn the connection away says so
// instead and hangs up, and that becomes a *RefusedError.
func awaitGreeting(ctx context.Context, channel io.ReadWriteCloser) (io.ReadWriteCloser, error) {
	var got []byte
	for len(got) < maxGreeting {
		chunk, err := readContext(ctx, channel, maxGreeting-len(got))
		got = append(got, chunk...)
		if bytes.HasPrefix(got, []byte("SSH-")) || bytes.Contains(got, []byte("\nSSH-")) {
			return &greeted{channel, got}, nil
		}
		if err != nil {
			break
		}
	}
	go channel.Close()
	if line := refusedLine(got); line != "" {
		return nil, &RefusedError{line}
	}
	return nil, ErrSSHD
}

// readContext reads once. If ctx ends first, the read goes on until the channel
// is closed, and its result is lost.
func readContext(ctx context.Context, r io.Reader, limit int) ([]byte, error) {
	type result struct {
		chunk []byte
		err   error
	}
	done := make(chan result, 1)
	go func() {
		b := make([]byte, limit)
		n, err := r.Read(b)
		done <- result{b[:n], err}
	}()
	select {
	case r := <-done:
		return r.chunk, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// refusedLine is the first line with something printable on it. It is shown by
// ssh, which garbles anything but ASCII.
func refusedLine(got []byte) string {
	for line := range strings.Lines(string(got)) {
		line = strings.TrimSpace(strings.Map(func(c rune) rune {
			if c < ' ' || c > '~' {
				return -1
			}
			return c
		}, line))
		if line != "" {
			return line[:min(len(line), maxRefusedLine)]
		}
	}
	return ""
}
