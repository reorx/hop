package sshd

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/hub"
)

const sshPort = 22

// serveMachine waits for the machine to offer its port 22, which is what makes
// it online, and turns down everything else.
func (s *Server) serveMachine(ctx context.Context, conn *ssh.ServerConn, chans <-chan ssh.NewChannel, reqs <-chan *ssh.Request, who identity) {
	go func() {
		for c := range chans {
			reject(c, ssh.Prohibited, "machines cannot open connections through hop")
		}
	}()
	idle := time.AfterFunc(forwardTimeout, func() { conn.Close() })
	defer idle.Stop()

	var detach func()
	for r := range reqs {
		address, ok := offersSSH(r)
		if !ok || detach != nil {
			refuse(r)
			continue
		}
		var err error
		if detach, err = s.Hub.Attach(ctx, who.id, link{peer{conn}, address}); err != nil {
			slog.Info("machine turned away", "machine", who.id, "ip", remoteIP(conn.RemoteAddr()), "error", err)
			refuse(r)
			conn.Close()
			return
		}
		defer detach()
		idle.Stop()
		r.Reply(true, nil)
	}
}

// offersSSH tells whether r is ssh -R 22:…, and for which address.
func offersSSH(r *ssh.Request) (address string, ok bool) {
	var forward struct {
		Address string
		Port    uint32
	}
	if r.Type != "tcpip-forward" || ssh.Unmarshal(r.Payload, &forward) != nil {
		return "", false
	}
	return forward.Address, forward.Port == sshPort
}

// link reaches a machine through the connection it made.
type link struct {
	peer
	// address is what the machine asked hop to listen on. Its ssh only takes
	// connections that name exactly the same.
	address string
}

// connectionTo is the payload of forwarded-tcpip and direct-tcpip.
type connectionTo struct {
	Host       string
	Port       uint32
	OriginHost string
	OriginPort uint32
}

func (l link) Open(ctx context.Context, origin string) (io.ReadWriteCloser, error) {
	type result struct {
		channel ssh.Channel
		err     error
	}
	done := make(chan result)
	go func() {
		c, reqs, err := l.conn.OpenChannel("forwarded-tcpip", ssh.Marshal(connectionTo{l.address, sshPort, origin, 0}))
		if err == nil {
			go ssh.DiscardRequests(reqs)
		}
		select {
		case done <- result{c, err}:
		case <-ctx.Done():
			if err == nil {
				c.Close()
			}
		}
	}()
	select {
	case r := <-done:
		var refused *ssh.OpenChannelError
		if errors.As(r.err, &refused) {
			return nil, hub.ErrSSHD
		}
		if r.err != nil { // the connection broke off
			return nil, hub.ErrOffline
		}
		return r.channel, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
