package main

import (
	"os"
	"path/filepath"
)

// Finder doesn't inherit shell startup files. The bundle build records
// the Homebrew prefix used to link GTK so icons, schemas and FFmpeg can
// also be found when the app is launched from Finder.
var brewPrefix string

func init() {
	if brewPrefix == "" {
		return
	}
	if os.Getenv("XDG_DATA_DIRS") == "" {
		os.Setenv("XDG_DATA_DIRS", filepath.Join(brewPrefix, "share")+":/usr/local/share:/usr/share")
	}
	os.Setenv("PATH", filepath.Join(brewPrefix, "bin")+":"+os.Getenv("PATH"))
}
