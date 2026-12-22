package sshd

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/reorx/hop/internal/cli"
	"github.com/reorx/hop/internal/ops"
	"github.com/reorx/hop/internal/store"
)

// member connects somebody who may log in to these machines.
func (w *world) member(name string, machines ...store.Machine) *ssh.Client {
	w.Helper()
	key := newSigner()
	var e store.AccessEdit
	for _, m := range machines {
		e.AddMachines = append(e.AddMachines, m.ID)
	}
	made(w.store.AddPerson(context.Background(), name, key.PublicKey(), "", e, 0, time.Now()))
	c, _, err := w.dial("198.51.100.8", "whoever", key)
	check(w.T, err)
	return c
}

func (w *world) edit(name string, e store.AccessEdit) {
	w.Helper()
	ctx := context.Background()
	must(w.store.EditAccess(ctx, must(w.store.PersonByName(ctx, name)).ID, e, 0, time.Now()))
}

// Whatever a machine is doing, and whichever port is asked for, somebody who may
// not log in to it gets the answer that they get for one that does not exist.
func TestMembersCannotTellWhatThereIs(t *testing.T) {
	inWorld(t, func(w *world) {
		ctx, now := context.Background(), time.Now()
		mine := w.online("mine")
		made(w.store.Invite(ctx, store.Invitation{Name: "invited", LoginUser: "root", CodeHash: "i", CodeExpiresAt: now.Add(time.Hour)}, 0, now))
		made(w.store.Invite(ctx, store.Invitation{Name: "pending", LoginUser: "root", CodeHash: "p", CodeExpiresAt: now.Add(time.Hour)}, 0, now))
		must(w.store.Enroll(ctx, store.Enrollment{CodeHash: "p", Key: newSigner().PublicKey()}, now))
		revoked, _ := w.newMachine("revoked")
		before := w.member("before", revoked) // it was theirs once
		must(w.store.Revoke(ctx, revoked.ID, 0, now))
		w.newMachine("offline")
		w.online("silent").setSSHD(nil)
		w.online("busy").setSSHD(func(c net.Conn) { io.WriteString(c, "Not allowed at this time\r\n"); c.Close() })
		w.online("working")
		admin, _ := w.newPerson("alice")
		bob := w.member("bob", mine.Machine)

		for _, client := range []*ssh.Client{bob, before} {
			for _, host := range []string{"nowhere", "invited", "pending", "revoked", "offline", "silent", "busy", "working", "Working.HOP"} {
				for _, port := range []uint32{22, 80, 0} {
					name := strings.ToLower(strings.TrimSuffix(host, ".HOP"))
					_, err := open(client, host, port)
					if got, want := reason(t, err), name+" is not a known machine, or you have no access to it"; got != want {
						t.Errorf("%s:%d: %q, want %q", host, port, got, want)
					}
				}
			}
		}
		if _, err := open(bob, "张三", 22); reason(t, err) != "that is not a known machine, or you have no access to it" {
			t.Errorf("a name that cannot be: %s", reason(t, err))
		}
		// What they may log in to is explained like to everybody.
		if _, err := open(bob, "mine", 80); reason(t, err) != "only port 22 is available, use ssh -L for other ports" {
			t.Errorf("another port: %s", reason(t, err))
		}
		must(open(bob, "mine", 22)).Close()
		if _, err := open(admin, "nowhere", 22); reason(t, err) != "nowhere is not a known machine" {
			t.Errorf("an administrator: %s", reason(t, err))
		}
		must(open(admin, "working", 22)).Close()
		mine.client.Close()
		synctest.Wait()
		if _, err := open(bob, "mine", 22); !strings.HasPrefix(reason(t, err), "mine is offline since ") {
			t.Errorf("offline: %s", reason(t, err))
		}
	})
}

// Access that is taken away while the machine has not answered yet: the login is
// refused, and like any other. The same if the machine turns out not to answer.
func TestAccessEndsBeforeTheMachineAnswers(t *testing.T) {
	const want = "mine is not a known machine, or you have no access to it"
	inWorld(t, func(w *world) {
		mine := w.online("mine")
		bob := w.member("bob", mine.Machine)
		for _, answer := range []string{greeting, "Not allowed at this time\r\n"} {
			w.edit("bob", store.AccessEdit{AddMachines: []int64{mine.ID}})
			answers, result := make(chan string), make(chan error, 1)
			synctest.Wait()
			mine.setSSHD(func(c net.Conn) { io.WriteString(c, <-answers); c.Close() })
			go func() {
				_, err := open(bob, "mine", 22)
				result <- err
			}()
			synctest.Wait()
			mine.setSSHD(echo) // for the checks that follow
			w.edit("bob", store.AccessEdit{DropAll: true})
			must(w.hub.DropNotAllowed())
			answers <- answer
			if got := reason(t, <-result); got != want {
				t.Errorf("sshd says %q: %q", answer, got)
			}
			if logins := w.hub.Status(mine.ID).Logins; len(logins) != 0 {
				t.Errorf("logins: %+v", logins)
			}
		}
	})
}

// ssh with ControlMaster keeps one connection for everything. What an
// administrator may do ends with the next command, not with the connection.
func TestRoleChangesOnAnOpenConnection(t *testing.T) {
	inWorld(t, func(w *world) {
		o := ops.New(w.store, w.hub, "https://hop.example.com")
		w.command = cli.New(o).Run
		mine, other := w.online("mine"), w.online("other")
		alice, _ := w.newPerson("alice")
		bob, _ := w.newPerson("bob")
		if _, errOut, code := run(t, bob, "person ls", "", false); code != 0 {
			t.Fatal(errOut)
		}
		inMine, inOther := must(open(bob, "mine", 22)), must(open(bob, "other", 22))
		if _, errOut, code := run(t, alice, "person set bob --member --machine mine", "", false); code != 0 {
			t.Fatal(errOut)
		}
		start := time.Now()
		if io.ReadAll(inOther); time.Since(start) != 0 {
			t.Errorf("the login that is not allowed ended after %s", time.Since(start))
		}
		io.WriteString(inMine, "x")
		if got := must(io.ReadAll(io.LimitReader(inMine, int64(len(greeting)+1)))); string(got) != greeting+"x" {
			t.Errorf("the login that is allowed: %q", got)
		}
		for _, line := range []string{"person ls", "invite new", "kick mine", "revoke mine", "grant bob --machine other"} {
			if _, errOut, code := run(t, bob, line, "", false); code != 1 || !strings.Contains(errOut, "只有管理员能用") {
				t.Errorf("%s: %d, %s", line, code, errOut)
			}
		}
		if out, _, code := run(t, bob, "ls", "", false); code != 0 || !strings.Contains(out, "mine") || strings.Contains(out, "other") {
			t.Errorf("ls: %d, %s", code, out)
		}
		if _, err := open(bob, "other", 22); reason(t, err) != "other is not a known machine, or you have no access to it" {
			t.Errorf("other: %s", reason(t, err))
		}
		if len(w.hub.Status(mine.ID).Logins) != 1 || len(w.hub.Status(other.ID).Logins) != 0 {
			t.Error("the wrong logins are left")
		}
	})
}
