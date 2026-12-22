package sshd

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/hub"
	"github.com/reorx/hop/internal/store"
)

// What ssh shows about a machine that hop connects to does not say that the
// machine is connected, which nobody can know between two checks.
func TestReasonsForNotReachingADirectMachine(t *testing.T) {
	inWorld(t, func(w *world) {
		ctx := context.Background()
		alice := made(w.store.AddPerson(ctx, "alice", newSigner().PublicKey(), "", anAdmin, 0, time.Now()))
		add := func(name string) store.Machine {
			return made(w.store.AddDirect(ctx, store.Direct{Name: name, LoginUser: "root", Address: name + ".example.com:22", HostKeys: []ssh.PublicKey{newSigner().PublicKey()}}, 0, time.Now()))
		}
		m := add("web-1")
		for _, c := range []struct {
			err  error
			want string
		}{
			{hub.ErrUnreachable, "hop cannot reach web-1"},
			{fmt.Errorf("%w: %w", hub.ErrUnreachable, errors.New("no route to web-1.example.com")), "hop cannot reach web-1"},
			{hub.ErrSSHD, "web-1 can be reached but its sshd is not responding"},
			{hub.ErrNotListening, "web-1 can be reached but its sshd is not responding"},
			{&hub.RefusedError{Line: "Not allowed at this time"}, "web-1's sshd refused the connection: Not allowed at this time"},
			{hub.ErrOffline, "web-1 is offline since " + time.Now().Local().Format("2006-01-02 15:04")},
		} {
			if got := w.server.explain(ctx, alice.ID, m, c.err); got != c.want {
				t.Errorf("%v: %q, want %q", c.err, got, c.want)
			}
		}

		// Whoever may not log in to it does not learn anything from this.
		member := made(w.store.AddPerson(ctx, "carol", newSigner().PublicKey(), "", store.AccessEdit{Role: store.RoleMember}, 0, time.Now()))
		for _, err := range []error{hub.ErrUnreachable, hub.ErrNotListening, hub.ErrOffline} {
			if got, want := w.server.explain(ctx, member.ID, m, err), "web-1 is not a known machine, or you have no access to it"; got != want {
				t.Errorf("a member, %v: %q", err, got)
			}
		}
	})
}
