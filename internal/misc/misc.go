package misc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const APP_NAME = "whats4linux"
const APP_ID = "net.lugvitc.whats4linux"

// ConfigDir is $XDG_CONFIG_HOME/whats4linux. It is only a path: whoever
// writes into it creates it with EnsurePrivateDir (0700).
var ConfigDir = defaultConfigDir()

var sqlitePathEscaper = strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23")

func GetSQLiteAddress(dbName string) string {
	path := filepath.Join(ConfigDir, dbName)
	return "file:" + sqlitePathEscaper.Replace(path) + "?_foreign_keys=on"
}

func defaultConfigDir() string {
	cdr, err := os.UserConfigDir()
	if err != nil {
		panic(err)
	}
	return filepath.Join(cdr, APP_NAME)
}

// PrivateDirMode and PrivateFileMode are the modes of the app's own
// directories and database files: they hold the WhatsApp session keys and
// message history.
const (
	PrivateDirMode  os.FileMode = 0o700
	PrivateFileMode os.FileMode = 0o600
)

// EnsurePrivateDir creates dir (and missing parents) and makes sure dir
// itself is not accessible to other users, tightening a broader mode left
// by an older version.
func EnsurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, PrivateDirMode); err != nil {
		return err
	}
	return tighten(dir, PrivateDirMode)
}

// EnsurePrivateFile creates path (0600) if it does not exist and tightens
// it and its SQLite companions (-wal, -shm, -journal) to 0600 if they are
// broader. Symlinks and other non-regular files are left alone.
func EnsurePrivateFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, PrivateFileMode)
	switch {
	case err == nil:
		if err := f.Close(); err != nil {
			return err
		}
	case !errors.Is(err, fs.ErrExist):
		return err
	}
	for _, p := range []string{path, path + "-wal", path + "-shm", path + "-journal"} {
		if err := tighten(p, PrivateFileMode); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// tighten chmods p to mode when p is a directory or regular file whose
// permission bits are not already a subset of mode.
func tighten(p string, mode os.FileMode) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if !fi.IsDir() && !fi.Mode().IsRegular() {
		return nil
	}
	if fi.Mode().Perm()&^mode == 0 {
		return nil
	}
	return os.Chmod(p, mode)
}
