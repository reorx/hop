// Package httpd is hop's HTTP side: the install script, the health check and the
// web pages. A reverse proxy in front of it adds HTTPS.
//
// gate.go lets people in, everything else is behind it. look.go and the files
// next to it put what ops knows into the templates in views, act.go does what the
// forms on the pages ask for, always through ops.
package httpd

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/install"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/version"
)

const (
	healthTimeout = 5 * time.Second
	stopTimeout   = 3 * time.Second
)

type Config struct {
	Script []byte                          // the install script
	Ping   func(ctx context.Context) error // whether the database works
	Ops    *ops.Ops

	PublicURL string // where people open the pages, such as https://hop.example.com
	// For the login page, which tells how to configure ssh.
	Address install.Address
	HostKey ssh.PublicKey
}

// Handler answers all requests.
func Handler(c Config) (http.Handler, error) {
	s, err := newSite(c)
	if err != nil {
		return nil, err
	}
	return s.handler(), nil
}

// script is GET /install.sh.
func (s *site) script(w http.ResponseWriter, _ *http.Request) {
	// As plain text, a browser shows it to those who want to read it first.
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store") // it changes with hop's address and key
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(s.Script)
}

// health is GET /healthz.
func (s *site) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), healthTimeout)
	defer cancel()
	health := map[string]string{"status": "ok", "version": version.Version}
	code := http.StatusOK
	if err := s.Ping(ctx); err != nil {
		slog.Error("the database does not work", "error", err)
		health["status"], code = "database unavailable", http.StatusServiceUnavailable
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(health)
}

// Serve answers on ln until ctx ends.
func Serve(ctx context.Context, ln net.Listener, handler http.Handler) error {
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    32 << 10,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelInfo),
	}
	stopped := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() {
		ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
		defer cancel()
		stopped <- server.Shutdown(ctx)
	})
	err := server.Serve(ln)
	if stop() || !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	if err := <-stopped; err != nil {
		return server.Close()
	}
	return nil
}
