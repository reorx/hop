// demo serves the real web pages with made-up machines and people. The screenshots
// of the documentation are taken from it, see scripts/docs-shots.sh. It is not a
// part of hop.
//
//	go run ./internal/demo
//
// Then open http://127.0.0.1:7398/demo/login, or /demo/login?me=王工 for a member.
// It is always 15:00 when it starts, so that the pages look the same every time,
// except for the dates.
package main

import (
	"context"
	"crypto/ed25519"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/httpd"
	"github.com/reorx/hop/internal/install"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

const publicURL = "https://hop.example.com" // what the pages say, not where the demo is

func main() {
	listen := flag.String("listen", "127.0.0.1:7398", "where to serve the pages")
	alertsFail := flag.Bool("alerts-fail", false, "alerts do not arrive")
	withoutRoot := flag.Bool("without-root", false, "deploy has set up vendor-b and ctrl-1, without root. Nothing starts ctrl-1 after a restart")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	time.Local = afternoon(time.Now())
	dir := must(os.MkdirTemp("", "hop-demo"))
	defer os.RemoveAll(dir)
	st := must(store.Create(filepath.Join(dir, "hop.db")))
	pages := newDemo(ctx, st, time.Now(), *alertsFail, *withoutRoot)
	go func() { check(http.ListenAndServe(*listen, pages)) }()
	fmt.Printf("http://%s/demo/login\n", *listen)
	<-ctx.Done()
}

// must and check are for a program that only runs to be looked at.
func must[T any](v T, err error) T {
	check(err)
	return v
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}

// afternoon is the time zone in which it is 15:00 now.
func afternoon(now time.Time) *time.Location {
	utc := now.UTC()
	return time.FixedZone("", 15*3600-(utc.Hour()*3600+utc.Minute()*60+utc.Second()))
}

// newDemo fills an empty database and serves the pages.
func newDemo(ctx context.Context, st *store.Store, now time.Time, alertsFail, withoutRoot bool) http.Handler {
	live := newLive(st)
	seed(ctx, st, live, now, withoutRoot)
	o := ops.New(st, live, publicURL)
	o.UseAlerts(alerts{fail: alertsFail, now: now})

	mux := http.NewServeMux()
	mux.Handle("/", must(httpd.Handler(httpd.Config{
		Script: []byte("#!/bin/bash\n"), Ping: st.Ping, Ops: o,
		PublicURL: publicURL, Address: install.Address{Host: "hop.example.com", Port: 17300}, HostKey: key(250),
	})))
	mux.HandleFunc("GET /demo/login", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("me")
		if name == "" {
			name = "alice"
		}
		who, err := st.PersonByName(r.Context(), name)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		link, _, err := o.NewWebLink(who.ID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, strings.TrimPrefix(link, publicURL), http.StatusSeeOther)
	})
	return mux
}

// key makes a key that is always the same for the same number.
func key(n byte) ssh.PublicKey {
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = n
	return must(ssh.NewPublicKey(ed25519.NewKeyFromSeed(seed).Public()))
}
