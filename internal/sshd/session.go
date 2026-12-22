package sshd

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"runtime/debug"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/cli"
	"github.com/reorx/hop/internal/hub"
)

// session runs the one command of a session. The command line is not logged: a
// person may have pasted a private key into it.
func (s *Server) session(ctx context.Context, p *hub.PersonConn, c ssh.NewChannel) {
	channel, reqs, err := c.Accept()
	if err != nil {
		return
	}
	defer channel.Close()
	line, tty, ok := awaitCommand(reqs)
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { refuseRequests(reqs); cancel() }() // ends when the person closes the session

	r := cli.Request{PersonID: p.ID, Person: p.Name, Line: line, TTY: tty, Stdin: channel, Stdout: channel, Stderr: channel.Stderr()}
	if tty {
		r.Stdout, r.Stderr = terminalWriter{r.Stdout}, terminalWriter{r.Stderr}
	}
	exit(channel, contain(r.Stderr, r.Person, func() int { return s.RunCommand(ctx, r) }))
}

func exit(channel ssh.Channel, code int) {
	channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{uint32(code)}))
}

// awaitCommand answers what comes before the command, until ssh asks for a shell
// or for a command.
func awaitCommand(reqs <-chan *ssh.Request) (line string, tty, ok bool) {
	for r := range reqs {
		switch r.Type {
		case "pty-req":
			tty = true
			r.Reply(true, nil)
		case "shell":
			r.Reply(true, nil)
			return "", tty, true
		case "exec":
			var command struct{ Line string }
			if ssh.Unmarshal(r.Payload, &command) == nil {
				r.Reply(true, nil)
				return command.Line, tty, true
			}
			refuse(r)
		default:
			refuse(r)
		}
	}
	return "", false, false
}

// contain runs a command and keeps a bug in it from disconnecting every machine
// and everybody. who is for the log.
func contain(stderr io.Writer, who string, command func() int) (code int) {
	defer func() {
		if p := recover(); p != nil {
			slog.Error("a command panicked", "who", who, "panic", p, "stack", string(debug.Stack()))
			io.WriteString(stderr, "hop 内部出错，详情见 hop 的日志。\n")
			code = cli.ExitFailed
		}
	}()
	return command()
}

// terminalWriter ends lines the way a terminal in raw mode needs it.
type terminalWriter struct{ w io.Writer }

func (t terminalWriter) Write(b []byte) (int, error) {
	if _, err := t.w.Write(bytes.ReplaceAll(b, []byte("\n"), []byte("\r\n"))); err != nil {
		return 0, err
	}
	return len(b), nil
}
