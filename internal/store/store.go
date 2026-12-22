// Package store keeps machines, people and their history in one SQLite file.
//
// Every method that changes a machine or a person records the matching event in
// the same transaction, so callers do not. In the same transaction, those that
// take by, the ID of the person who asks, make sure that it is an administrator
// or 0, which is hop itself; or else they return ErrNotAllowed. There is a single connection: never
// call into the store while holding something that a store caller waits for.
//
// Times are stored in UTC with millisecond precision.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/ssh"
	_ "modernc.org/sqlite"
)

var (
	ErrNotFound    = errors.New("not found")
	ErrWrongStatus = errors.New("the machine's status does not allow this")
	ErrNameTaken   = errors.New("a machine with this name already exists")
	ErrInvalidCode = errors.New("the invite code is unknown, expired or already used")
	ErrCertificate = errors.New("certificates are not supported, use a plain public key")
)

// ErrNewerDatabase is shown as it is to whoever runs hop on the server.
var ErrNewerDatabase = errors.New("数据库是更新版本的 hop 写的，这个程序打不开。换回新版本的程序，或者连同升级前的备份一起换回")

// KeyInUseError says who already has a public key. Exactly one field is set. A
// revoked machine keeps its key forever.
type KeyInUseError struct {
	Machine string
	Person  string
}

func (e *KeyInUseError) Error() string {
	if e.Person != "" {
		return "the key already belongs to person " + e.Person
	}
	return "the key already belongs to machine " + e.Machine
}

type Store struct {
	db *sql.DB
}

// Create makes a new database at path, readable by its owner only. It fails if
// the file exists.
func Create(path string) (*Store, error) {
	if err := emptyFile(path); err != nil {
		return nil, err
	}
	return Open(path)
}

// Open opens an existing database and applies the migrations it lacks.
func Open(path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := connect(path, "synchronous(FULL)", "foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	if err := prepare(context.Background(), db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// prepare migrates first, so that a database of a newer version is refused
// before anything in it changes. WAL mode stays with the file.
func prepare(ctx context.Context, db *sql.DB) error {
	if err := migrate(ctx, db, migrations); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, "PRAGMA journal_mode = WAL")
	return err
}

func (s *Store) Close() error { return s.db.Close() }

// Ping tells whether the database can be read.
func (s *Store) Ping(ctx context.Context) error {
	var n int
	return s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM meta").Scan(&n)
}

// Backup copies the database at src into the new file dst. It works while
// another process uses src, and does not migrate it: the copy taken before an
// upgrade has to open with the old program, whichever program makes it.
func Backup(ctx context.Context, src, dst string) error {
	if _, err := os.Stat(src); err != nil {
		return err
	}
	if err := emptyFile(dst); err != nil {
		return err
	}
	if err := vacuumInto(ctx, src, dst); err != nil {
		os.Remove(dst)
		return err
	}
	return nil
}

func vacuumInto(ctx context.Context, src, dst string) error {
	db, err := connect(src)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", dst); err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// emptyFile creates path for SQLite to fill. SQLite gives its -wal and -shm
// files the permissions of the database file, so setting them here covers all three.
func emptyFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

// connect opens an existing file. Transactions take the write lock when they
// begin, because one that starts by reading fails at once, without waiting, when
// another process writes before it does.
func connect(path string, pragmas ...string) (*sql.DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	query := url.Values{"mode": {"rw"}, "_txlock": {"immediate"}, "_pragma": append([]string{"busy_timeout(5000)"}, pragmas...)}
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: query.Encode()}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// migrate brings the database to version len(steps).
func migrate(ctx context.Context, db *sql.DB, steps []string) error {
	for {
		version, err := schemaVersion(ctx, db)
		if err != nil {
			return err
		}
		if version > len(steps) {
			return fmt.Errorf("%w（数据库格式是第 %d 版，这个程序只认识到第 %d 版）", ErrNewerDatabase, version, len(steps))
		}
		if version == len(steps) {
			return nil
		}
		if err := inTx(ctx, db, func(tx *sql.Tx) error { return migrateOnce(ctx, tx, steps, version) }); err != nil {
			return fmt.Errorf("migration %d: %w", version+1, err)
		}
	}
}

// migrateOnce applies the step after version together with its version number,
// so an interruption can never leave one without the other.
func migrateOnce(ctx context.Context, tx *sql.Tx, steps []string, version int) error {
	current, err := schemaVersion(ctx, tx)
	if err != nil || current != version { // another process was faster
		return err
	}
	if _, err := tx.ExecContext(ctx, steps[version]); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version+1))
	return err
}

func schemaVersion(ctx context.Context, q querier) (version int, err error) {
	err = q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version)
	return version, err
}

// querier is a database or a transaction.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func inTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// collect reads all rows of a query. The rows are closed before it returns, so
// the single connection is free for the next one.
func collect[T any](ctx context.Context, q querier, scan func(*sql.Rows) (T, error), query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// first is the only row of a query that finds at most one, or ErrNotFound.
func first[T any](found []T, err error) (T, error) {
	if err == nil && len(found) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		var none T
		return none, err
	}
	return found[0], nil
}

func insertedID(r sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

func changed(r sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n > 0, err
}

// timeLayout is RFC 3339 with a fixed width, so that stored times sort as text.
const timeLayout = "2006-01-02T15:04:05.000Z"

func formatTime(t time.Time) string { return t.UTC().Format(timeLayout) }

func parseTime(s string) (time.Time, error) { return time.Parse(timeLayout, s) }

// formatTimePtr stores nil as NULL.
func formatTimePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return formatTime(*t)
}

// timeColumn scans a stored time, and leaves the destination alone for NULL.
type timeColumn struct{ set func(time.Time) }

func (c timeColumn) Scan(v any) error {
	if v == nil {
		return nil
	}
	s, ok := v.(string)
	if !ok {
		return fmt.Errorf("stored time is a %T", v)
	}
	t, err := parseTime(s)
	if err != nil {
		return err
	}
	c.set(t)
	return nil
}

func into(dst *time.Time) timeColumn { return timeColumn{func(t time.Time) { *dst = t }} }

func intoPtr(dst **time.Time) timeColumn { return timeColumn{func(t time.Time) { *dst = &t }} }

// keyText is the "type base64" form in which public keys are stored.
func keyText(key ssh.PublicKey) string {
	text := ssh.MarshalAuthorizedKey(key)
	return string(text[:len(text)-1])
}

// claimKey makes sure that key is nobody's yet: a key that was both a machine's
// and a person's would let the machine act as that person.
func claimKey(ctx context.Context, tx *sql.Tx, key ssh.PublicKey) (text, fingerprint string, err error) {
	if _, ok := key.(*ssh.Certificate); ok {
		return "", "", ErrCertificate
	}
	fingerprint = ssh.FingerprintSHA256(key)
	var used KeyInUseError
	err = tx.QueryRowContext(ctx, `
SELECT name, '' FROM machines WHERE fingerprint = ?1
UNION ALL
SELECT '', p.name FROM person_keys k JOIN people p ON p.id = k.person_id WHERE k.fingerprint = ?1`, fingerprint).
		Scan(&used.Machine, &used.Person)
	if errors.Is(err, sql.ErrNoRows) {
		return keyText(key), fingerprint, nil
	}
	if err != nil {
		return "", "", err
	}
	return "", "", &used
}
