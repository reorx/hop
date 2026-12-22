// Package serve puts the parts of a running hop together. hop serve uses it, and
// so do the end-to-end tests, which also reach into the parts.
package serve

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/cli"
	"github.com/reorx/hop/internal/httpd"
	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/install"
	"github.com/reorx/hop/internal/notify"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/sshd"
	"github.com/reorx/hop/internal/store"
	"github.com/reorx/hop/internal/version"
)

const (
	markEvery   = 30 * time.Second
	stopTimeout = 5 * time.Second
)

type Config struct {
	Database  string          // path
	HostKey   string          // path
	Address   install.Address // where machines and people reach hop by SSH
	PublicURL string          // see ops.New
	Notify    notify.Config   // where to send notifications. Open fills in the address of the pages and the times
}

type Server struct {
	Store *store.Store
	Hub   *hub.Hub
	Ops   *ops.Ops

	sshd     *sshd.Server
	http     http.Handler
	on       Listeners
	notifier *notify.Notifier // nil if notifications are off
}

type Listeners struct{ SSH, HTTP net.Listener }

func (l Listeners) close() { l.SSH.Close(); l.HTTP.Close() }

// Open gets everything ready to serve on the listeners, and closes them if it
// fails. It takes them because of what Open does to the history: whoever holds
// the ports is the only hop that is running, see store.Recover.
func Open(c Config, on Listeners) (_ *Server, err error) {
	defer func() {
		if err != nil {
			on.close()
		}
	}()
	hostKey, err := readHostKey(c.HostKey)
	if err != nil {
		return nil, err
	}
	url := strings.TrimRight(c.PublicURL, "/")
	script, err := install.Script(install.Config{Address: c.Address, HostKey: hostKey.PublicKey(), URL: url})
	if err != nil {
		return nil, err
	}
	st, err := store.Open(c.Database)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("找不到数据库 %s。第一次部署请先执行 hop init", c.Database)
	}
	if err != nil {
		return nil, fmt.Errorf("打不开数据库 %s：%w", c.Database, err)
	}
	c.Notify.PublicURL, c.Notify.StartedAt = url, time.Now()
	if c.Notify.StoppedAt, err = st.LastAlive(context.Background()); err != nil { // before the next line changes it
		st.Close()
		return nil, err
	}
	if err := startHistory(st, c.Notify.StartedAt); err != nil {
		st.Close()
		return nil, err
	}
	h := hub.New(st, sshd.ReadHostKey)
	o := ops.New(st, h, url)
	notifier, err := startNotifier(c.Notify, st, o)
	if err != nil {
		st.Close()
		return nil, err
	}
	web, err := httpd.Handler(httpd.Config{Script: script, Ping: st.Ping, Ops: o, PublicURL: url, Address: c.Address, HostKey: hostKey.PublicKey()})
	if err != nil {
		st.Close()
		return nil, err
	}
	return &Server{
		Store: st, Hub: h, Ops: o, on: on, notifier: notifier,
		sshd: sshd.New(sshd.Config{HostKey: hostKey, Store: st, Hub: h, RunCommand: cli.New(o).Run, Enroller: o}),
		http: web,
	}, nil
}

func readHostKey(path string) (ssh.Signer, error) {
	pem, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("找不到主机密钥 %s。hop 不会自己生成新的，因为换了密钥，所有机器都要重新接入。请从备份恢复；第一次部署请先执行 hop init", path)
	}
	if err != nil {
		return nil, fmt.Errorf("读不了主机密钥：%w", err)
	}
	key, err := ssh.ParsePrivateKey(pem)
	if err != nil {
		return nil, fmt.Errorf("主机密钥 %s 无效：%w", path, err)
	}
	return key, nil
}

// startNotifier is nil without anywhere to send to.
func startNotifier(c notify.Config, st *store.Store, o *ops.Ops) (*notify.Notifier, error) {
	if !c.On() {
		return nil, st.ForgetAlerts(context.Background())
	}
	n := notify.New(c, st, o)
	o.UseAlerts(n)
	return n, nil
}

func startHistory(st *store.Store, now time.Time) error {
	ctx := context.Background()
	return errors.Join(
		st.Recover(ctx),
		st.MarkAlive(ctx, now),
		st.AddEvent(ctx, store.NewEvent{At: now, Kind: store.EventStarted, Detail: map[string]any{"version": version.Version}}),
	)
}

// Addr is where hop listens for SSH.
func (s *Server) Addr() net.Addr { return s.on.SSH.Addr() }

// HTTPAddr is where hop listens for HTTP.
func (s *Server) HTTPAddr() net.Addr { return s.on.HTTP.Addr() }

// Run serves until ctx ends or a part of hop fails. Before it disconnects
// anybody, it records when everything ended.
func (s *Server) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	parts := map[string]func(context.Context) error{
		"SSH server":  func(ctx context.Context) error { return s.sshd.Serve(ctx, s.on.SSH) },
		"HTTP server": func(ctx context.Context) error { return httpd.Serve(ctx, s.on.HTTP, s.http) },
		"upkeep":      s.Ops.Run,
		"last_alive":  s.keepMarking,
	}
	if s.notifier != nil {
		parts["notifications"] = s.notifier.Run
	}
	stopped := make(chan error, len(parts))
	for name, run := range parts {
		go func() {
			err := run(ctx)
			if ctx.Err() != nil {
				stopped <- nil
				return
			}
			stopped <- fmt.Errorf("%s stopped although nobody asked it to: %v", name, err)
		}()
	}
	slog.Info("hop is running", "version", version.Version, "address", s.Addr().String(), "http", s.HTTPAddr().String())
	err := <-stopped
	cancel()
	for range len(parts) - 1 {
		<-stopped
	}
	return errors.Join(err, s.stop())
}

func (s *Server) stop() error {
	s.Hub.Stop()
	closed := make(chan struct{})
	go func() { s.sshd.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(stopTimeout):
		slog.Warn("some connections did not end in time")
	}
	ctx, now := context.Background(), time.Now()
	return errors.Join(
		s.Store.AddEvent(ctx, store.NewEvent{At: now, Kind: store.EventStopped}),
		s.Store.MarkAlive(ctx, now),
		s.Store.Close(),
	)
}

// keepMarking tells the next run how long this one lasted, should it crash.
func (s *Server) keepMarking(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(markEvery):
		}
		if err := s.Store.MarkAlive(ctx, time.Now()); err != nil && ctx.Err() == nil {
			slog.Error("cannot update last_alive", "error", err)
		}
	}
}
