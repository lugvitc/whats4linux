package main

import (
	"os"
	"path/filepath"
)

// Resolve the portable GTK runtime relative to the executable, including
// when launched from Explorer with an unrelated working directory.
func init() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	root := filepath.Dir(filepath.Dir(exe))
	share := filepath.Join(root, "share")
	schemas := filepath.Join(share, "glib-2.0", "schemas")
	if _, err := os.Stat(filepath.Join(schemas, "gschemas.compiled")); err != nil {
		return // developer build using the installed GTK runtime
	}
	// FFmpeg and the GStreamer plugin scanner also need the bundled DLLs.
	os.Setenv("PATH", filepath.Dir(exe)+";"+os.Getenv("PATH"))
	os.Setenv("XDG_DATA_DIRS", share)
	os.Setenv("GSETTINGS_SCHEMA_DIR", schemas)
}
