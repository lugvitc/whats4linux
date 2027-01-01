package updater

import (
	"os"
	"path/filepath"
	"strings"
)

// Method is how an update replaces this installation.
type Method int

const (
	// NoMethod: a package manager, or the user, put the program there and
	// updates it.
	NoMethod Method = iota
	// AppImage: the file is exchanged.
	AppImage
	// Setup: the Windows installer runs again.
	Setup
)

const (
	appImageName = "Whats4Linux-Linux-x86_64.AppImage"
	setupName    = "Whats4Linux-Setup-x64.exe"
)

// asset is the release file for the method ("" = none).
func (m Method) asset() string {
	switch m {
	case AppImage:
		return appImageName
	case Setup:
		return setupName
	}
	return ""
}

// Target is the installation this process runs from.
type Target struct {
	Method Method
	Path   string // the AppImage, or the installed program
}

// Variables for the process that starts after an update. They are removed
// from our own environment at once, so nothing we start inherits them.
const (
	// envUpdated marks the first start of a new version. Its value is the
	// file to create once it is up ("-" = none).
	envUpdated = "W4L_UPDATED"
	// envRestored: the new version did not start, this is the old one.
	envRestored = "W4L_UPDATE_RESTORED"

	// copyPrefix begins the names of the files an update writes beside the
	// AppImage.
	copyPrefix = ".whats4linux-update-"
	// startedPrefix begins the names of the files envUpdated asks for.
	startedPrefix = "started-"
)

// CanGoBack reports whether this is the first start of a new version and the
// old one returns if this one fails. True until Started.
func CanGoBack() bool { v := os.Getenv(envUpdated); return v != "" && v != "-" }

// WentBack reports whether this version returned because the new one failed.
// True until Started.
func WentBack() bool { return os.Getenv(envRestored) != "" }

// Started tells the process that waits for a new version (Restart) that this
// one is up, and tidies up after the update.
func (c *Client) Started() bool {
	updated, restored := os.Getenv(envUpdated), WentBack()
	os.Unsetenv(envUpdated)
	os.Unsetenv(envRestored)
	if c.Target.Method == AppImage {
		// Copies that an interrupted update left behind.
		dir := filepath.Dir(c.Target.Path)
		files, _ := os.ReadDir(dir)
		for _, f := range files {
			if strings.HasPrefix(f.Name(), copyPrefix) {
				_ = os.Remove(filepath.Join(dir, f.Name()))
			}
		}
	}
	if restored {
		c.clean() // that download does not work
		return true
	}
	if c.Target.Method == AppImage {
		_ = os.Remove(previousPath(c.Target.Path))
	}
	if updated == "" {
		// Left behind when the computer went off.
		marks, _ := filepath.Glob(filepath.Join(c.Dir, startedPrefix+"*"))
		for _, m := range marks {
			_ = os.Remove(m)
		}
		return false
	}
	c.clean()
	if updated != "-" {
		if err := os.WriteFile(updated, nil, 0o600); err != nil {
			c.logf("updater: %v", err)
		}
	}
	return false
}

// previousPath is where the old AppImage waits until the new one is up. It is
// hidden and has another extension, so AppImage managers don't pick it up.
func previousPath(appImage string) string {
	dir, name := filepath.Split(appImage)
	return filepath.Join(dir, "."+name+".previous")
}
