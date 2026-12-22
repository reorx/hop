package sshd

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/hub"
)

// ReadHostKey is a hub.HostKeyReader. It sends nothing secret and does not log
// in, so it accepts algorithms that are no longer considered safe: an old system
// is not a silent one.
func ReadHostKey(ctx context.Context, conn io.ReadWriteCloser, registered []string) (hub.HostKey, error) {
	type result struct {
		key ssh.PublicKey
		err error
	}
	done := make(chan result, 1)
	go func() {
		var r result
		_, _, _, r.err = ssh.NewClientConn(streamConn{conn}, "", &ssh.ClientConfig{
			Config:            everyAlgorithm(),
			HostKeyAlgorithms: hostKeyAlgorithms(registered),
			HostKeyCallback:   func(_ string, _ net.Addr, key ssh.PublicKey) error { r.key = key; return errSeenEnough },
			ClientVersion:     "SSH-2.0-hop",
			User:              "hop-check",
		})
		done <- r
	}()
	var r result
	select {
	case r = <-done:
	case <-ctx.Done():
		return hub.HostKey{}, ctx.Err()
	}
	var mismatch *ssh.AlgorithmNegotiationError
	switch {
	case r.key != nil:
		text := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(r.key)))
		// Without registered keys there is nothing to differ from.
		return hub.HostKey{Fingerprint: ssh.FingerprintSHA256(r.key), Registered: len(registered) == 0 || slices.Contains(registered, text)}, nil
	case errors.As(r.err, &mismatch): // it answers, only not in a way that says more
		slog.Warn("cannot compare the host key of a machine", "error", r.err)
		return hub.HostKey{Registered: true}, nil
	}
	return hub.HostKey{}, r.err
}

var errSeenEnough = errors.New("seen enough")

func everyAlgorithm() ssh.Config {
	safe, old := ssh.SupportedAlgorithms(), ssh.InsecureAlgorithms()
	return ssh.Config{
		KeyExchanges: append(safe.KeyExchanges, old.KeyExchanges...),
		Ciphers:      append(safe.Ciphers, old.Ciphers...),
		MACs:         append(safe.MACs, old.MACs...),
	}
}

// hostKeyAlgorithms puts those of the registered keys first. The server uses the
// first one that it has a key for, so another key only turns up if none of the
// registered types is left.
func hostKeyAlgorithms(registered []string) []string {
	known := slices.DeleteFunc(append(ssh.SupportedAlgorithms().HostKeys, ssh.InsecureAlgorithms().HostKeys...),
		func(a string) bool { return strings.Contains(a, "-cert") })
	var out []string
	add := func(algorithms ...string) {
		for _, a := range algorithms {
			if slices.Contains(known, a) && !slices.Contains(out, a) {
				out = append(out, a)
			}
		}
	}
	for _, key := range registered {
		kind, _, _ := strings.Cut(key, " ")
		if kind == ssh.KeyAlgoRSA {
			add(ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSASHA512)
		}
		add(kind)
	}
	add(known...)
	return out
}

// streamConn is as much of a net.Conn as the SSH library needs.
type streamConn struct{ io.ReadWriteCloser }

func (streamConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (streamConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (streamConn) SetDeadline(time.Time) error      { return nil }
func (streamConn) SetReadDeadline(time.Time) error  { return nil }
func (streamConn) SetWriteDeadline(time.Time) error { return nil }
