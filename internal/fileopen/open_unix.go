//go:build !windows

// Package fileopen opens application files without following a final symlink.
package fileopen

import (
	"os"
	"syscall"
)

// NoFollow also avoids blocking on a FIFO swapped in before the open.
func NoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

// Lock opens a regular lock file exclusively until the caller closes it.
// Leave the file in place so every instance contends on the same inode.
func Lock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, &os.PathError{Op: "lock", Path: path, Err: err}
	}
	return f, nil
}
