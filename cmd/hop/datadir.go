package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const defaultDataDir = "/var/lib/hop"

// dataDir holds everything hop keeps. A backup has the same layout.
type dataDir string

func (d dataDir) database() string      { return filepath.Join(string(d), "hop.db") }
func (d dataDir) hostKey() string       { return filepath.Join(string(d), "host_ed25519") }
func (d dataDir) hostPublicKey() string { return filepath.Join(string(d), "host_ed25519.pub") }

func dataDirFlag(fs *flag.FlagSet) *string {
	return fs.String("data-dir", defaultDataDir, "`目录`，存放数据库和主机密钥")
}

// fill creates the directory, or takes over an empty one, makes it accessible to
// its owner only and calls write to put the files in. If that fails, it removes
// what was written, so that the same command can be run again.
func (d dataDir) fill(write func() error) error {
	created, err := d.claim()
	if err != nil {
		return err
	}
	if err := write(); err != nil {
		for _, path := range []string{d.database(), d.hostKey(), d.hostPublicKey()} {
			os.Remove(path)
		}
		if created {
			os.Remove(string(d))
		}
		return err
	}
	return nil
}

func (d dataDir) claim() (created bool, err error) {
	entries, err := os.ReadDir(string(d))
	if errors.Is(err, fs.ErrNotExist) {
		return true, os.MkdirAll(string(d), 0o700)
	}
	if err != nil {
		return false, err
	}
	if len(entries) > 0 {
		return false, fmt.Errorf("%s 里已经有 %s，没有做任何改动。请换一个空目录或不存在的目录", d, entries[0].Name())
	}
	return false, os.Chmod(string(d), 0o700)
}

// writePrivate creates a file that only its owner can read, and makes sure that
// it has reached the disk.
func writePrivate(path string, content []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	return errors.Join(err, f.Sync(), f.Close())
}
