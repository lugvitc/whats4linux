package gtkui

import (
	"os"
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
	// What the tests export, unpack or remember must not get into the cache
	// folder of whoever runs them.
	dir, err := os.MkdirTemp("", "w4l-cache")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_CACHE_HOME", dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
