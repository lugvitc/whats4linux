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
