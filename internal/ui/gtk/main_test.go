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
	os.Exit(m.Run())
}
