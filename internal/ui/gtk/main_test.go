package gtkui

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain draws the display tests with the Cairo renderer unless the
// caller chose one: GL and Vulkan drivers crash or stall under heavy load,
// which made unrelated tests flaky. GTK reads GSK_RENDERER once, when it
// creates its first renderer, so it is set before any test runs.
func TestMain(m *testing.M) {
	if _, ok := os.LookupEnv(envGSKRenderer); !ok {
		os.Setenv(envGSKRenderer, rendererCairo)
	}
	os.Setenv("LANGUAGE", "en") // the tests read the English texts
	// Tests play sounds: what soundMemory knows about the user's sound
	// server must not change with them.
	dir, err := os.MkdirTemp("", "w4l-sound")
	if err != nil {
		panic(err)
	}
	appSound.file = func() (string, error) { return filepath.Join(dir, soundMemoryFile), nil }
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
