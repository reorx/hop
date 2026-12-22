package store

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"
)

var t0 = time.Date(2026, 3, 1, 8, 30, 0, 0, time.UTC)

func testKey(t *testing.T, n byte) ssh.PublicKey {
	t.Helper()
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = n
	key, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed(seed).Public())
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Create(filepath.Join(t.TempDir(), "hop.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got error %v, want %v", err, want)
	}
}

func emptyDatabase(t *testing.T, path string) *sql.DB {
	t.Helper()
	check(t, emptyFile(path))
	return must(connect(path))
}

// schema lists everything the migrations created, to compare before and after.
func schema(t *testing.T, db *sql.DB) (version int, objects []string) {
	t.Helper()
	check(t, db.QueryRow("PRAGMA user_version").Scan(&version))
	rows := must(db.Query("SELECT type || ' ' || name || ' ' || COALESCE(sql, '') FROM sqlite_master ORDER BY 1"))
	defer rows.Close()
	for rows.Next() {
		var o string
		check(t, rows.Scan(&o))
		objects = append(objects, o)
	}
	check(t, rows.Err())
	return version, objects
}

func TestCreateMigratesAnEmptyDatabase(t *testing.T) {
	s := newStore(t)
	version, _ := schema(t, s.db)
	if version != len(migrations) || version == 0 {
		t.Fatalf("user_version = %d, want %d", version, len(migrations))
	}
	for _, table := range []string{"machines", "people", "person_keys", "presence", "sessions", "events", "meta"} {
		var n int
		if err := s.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d rows, %v", table, n, err)
		}
	}
}

func TestDatabaseFilesArePrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hop.db")
	s := must(Create(path))
	defer s.Close()
	check(t, s.MarkAlive(t.Context(), t0))
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %o", name, info.Mode().Perm())
		}
	}
}

func TestCreateRefusesAnExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hop.db")
	check(t, os.WriteFile(path, []byte("precious"), 0o600))
	_, err := Create(path)
	wantErr(t, err, fs.ErrExist)
	if got := must(os.ReadFile(path)); string(got) != "precious" {
		t.Fatalf("the existing file was changed to %q", got)
	}
}

func TestOpenDoesNotCreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hop.db")
	_, err := Open(path)
	wantErr(t, err, fs.ErrNotExist)
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Open left a file behind: %v", err)
	}
}

func TestReopenKeepsData(t *testing.T) {
	// The name has characters that mean something in a SQLite URI.
	path := filepath.Join(t.TempDir(), "a b?mode=ro#%41&c.db")
	s := must(Create(path))
	m := made(s.Invite(t.Context(), invite("vendor-a"), 0, t0))
	check(t, s.Close())
	s = must(Open(path))
	defer s.Close()
	if got := must(s.MachineByID(t.Context(), m.ID)); !reflect.DeepEqual(got, m) {
		t.Fatalf("got %+v, want %+v", got, m)
	}
}

func TestOpenRefusesANewerDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hop.db")
	s := must(Create(path))
	_, err := s.db.Exec("CREATE TABLE from_the_future (id INTEGER); PRAGMA user_version = 99")
	check(t, err)
	check(t, s.Close())
	// A restored backup is not in WAL mode; opening must not even switch that.
	backup := filepath.Join(t.TempDir(), "hop.db")
	check(t, Backup(t.Context(), path, backup))

	for _, path := range []string{path, backup} {
		before := must(os.ReadFile(path))
		_, err = Open(path)
		wantErr(t, err, ErrNewerDatabase)
		if !bytes.Equal(before, must(os.ReadFile(path))) {
			t.Fatal("the newer database was changed")
		}
	}
}

func TestFailedMigrationChangesNothing(t *testing.T) {
	s := newStore(t)
	version, before := schema(t, s.db)
	for name, broken := range map[string]string{
		"syntax error after a valid statement":  "CREATE TABLE extra (id INTEGER); DROP TABLE meta; CREATE TABLE",
		"runtime error after a valid statement": "CREATE TABLE extra (id INTEGER); INSERT INTO meta VALUES ('a', '1'); INSERT INTO meta VALUES ('a', '2')",
	} {
		if err := migrate(t.Context(), s.db, append(migrations[:len(migrations):len(migrations)], broken)); err == nil {
			t.Fatalf("%s: the broken migration was accepted", name)
		}
		if v, after := schema(t, s.db); v != version || !reflect.DeepEqual(before, after) {
			t.Fatalf("%s: version %d → %d, schema %q", name, version, v, after)
		}
	}
	// The same database still accepts the repaired migration.
	check(t, migrate(t.Context(), s.db, append(migrations[:len(migrations):len(migrations)], "CREATE TABLE extra (id INTEGER)")))
	if v, _ := schema(t, s.db); v != version+1 {
		t.Fatalf("version = %d after the repaired migration", v)
	}
}

func TestInterruptedMigrationsResumeWhereTheyStopped(t *testing.T) {
	db := emptyDatabase(t, filepath.Join(t.TempDir(), "hop.db"))
	defer db.Close()
	steps := []string{"CREATE TABLE a (id INTEGER)", "CREATE TABLE b (id INTEGER)", "CREATE TABLE"}
	if err := migrate(t.Context(), db, steps); err == nil {
		t.Fatal("the broken third step was accepted")
	}
	if v, objects := schema(t, db); v != 2 || len(objects) != 2 {
		t.Fatalf("version %d, objects %q", v, objects)
	}
	steps[2] = "CREATE TABLE c (id INTEGER)"
	check(t, migrate(t.Context(), db, steps))
	if v, objects := schema(t, db); v != 3 || len(objects) != 3 {
		t.Fatalf("version %d, objects %q", v, objects)
	}
}

func TestBackup(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "hop.db"), filepath.Join(dir, "copy.db")
	s := must(Create(src))
	defer s.Close()
	m := activeMachine(t, s, "vendor-a", 1)
	made(s.AddPerson(t.Context(), "alice", testKey(t, 2), "laptop", anAdmin, 0, t0))

	check(t, Backup(t.Context(), src, dst))
	// Written after the backup, so it must not show up in it.
	made(s.Invite(t.Context(), invite("vendor-b"), 0, t0))

	if mode := must(os.Stat(dst)).Mode().Perm(); mode != 0o600 {
		t.Errorf("backup has mode %o", mode)
	}
	c := must(Open(dst))
	defer c.Close()
	if got := must(c.ListMachines(t.Context(), true)); len(got) != 1 || !reflect.DeepEqual(got[0], m) {
		t.Errorf("machines in the backup: %+v", got)
	}
	if got, want := must(c.ListPeople(t.Context())), must(s.ListPeople(t.Context())); !reflect.DeepEqual(got, want) {
		t.Errorf("people in the backup: %+v, want %+v", got, want)
	}
}

func TestBackupRefusesToOverwrite(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "hop.db"), filepath.Join(dir, "copy.db")
	check(t, must(Create(src)).Close())
	check(t, os.WriteFile(dst, []byte("precious"), 0o600))
	wantErr(t, Backup(t.Context(), src, dst), fs.ErrExist)
	if got := must(os.ReadFile(dst)); string(got) != "precious" {
		t.Fatalf("the existing file was changed to %q", got)
	}
}

func TestFailedBackupLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "copy.db")
	wantErr(t, Backup(t.Context(), filepath.Join(dir, "missing.db"), dst), fs.ErrNotExist)

	src := filepath.Join(dir, "hop.db")
	check(t, os.WriteFile(src, []byte("this is not a database, but long enough to look like a header"), 0o600))
	if err := Backup(t.Context(), src, dst); err == nil {
		t.Fatal("backed up a file that is not a database")
	}
	if _, err := os.Stat(dst); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a failed backup left a file: %v", err)
	}
}

// The backup taken before an upgrade may be made with the new program. It has
// to keep the old version, or there is nothing left to go back to.
func TestBackupDoesNotMigrate(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "hop.db"), filepath.Join(dir, "copy.db")
	for _, version := range []int{0, 99} {
		os.Remove(src)
		os.Remove(dst)
		db := emptyDatabase(t, src)
		_, err := db.Exec(fmt.Sprintf("CREATE TABLE old (id INTEGER); PRAGMA user_version = %d", version))
		check(t, err)
		check(t, db.Close())
		check(t, Backup(t.Context(), src, dst))
		for _, path := range []string{src, dst} {
			db := must(connect(path))
			if v, objects := schema(t, db); v != version || len(objects) != 1 {
				t.Errorf("%s: version %d, objects %q", filepath.Base(path), v, objects)
			}
			db.Close()
		}
	}
}

func TestSecondProcessWaitsForTheWriteLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hop.db")
	a := must(Create(path))
	defer a.Close()
	b := must(Open(path)) // a second connection locks like a second process
	defer b.Close()

	tx := must(a.db.BeginTx(t.Context(), nil))
	done := make(chan error)
	go func() {
		_, _, err := b.AddPerson(context.Background(), "alice", testKey(t, 1), "", anAdmin, 0, t0)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("the second writer did not wait: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	check(t, tx.Commit())
	check(t, <-done)
}

// The hub tests run on synctest's fake clock and need a real store inside it.
func TestStoreWorksOnAFakeClock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hop.db")
	synctest.Test(t, func(t *testing.T) {
		s := must(Create(path))
		defer s.Close()
		m := made(s.Invite(t.Context(), invite("vendor-a"), 0, time.Now()))
		time.Sleep(48 * time.Hour)
		check(t, noChange(s.Revoke(t.Context(), m.ID, 0, time.Now())))
		m = must(s.MachineByID(t.Context(), m.ID))
		if got := m.RevokedAt.Sub(m.CreatedAt); got != 48*time.Hour {
			t.Fatalf("revoked %s after the invitation", got)
		}
	})
}
