package cmd

import "os"

// envRenderer is GTK's renderer override (ngl, gl, vulkan, cairo).
const envRenderer = "GSK_RENDERER"

// defaultRenderer is the GSK renderer used when GSK_RENDERER is unset.
// GTK would pick Vulkan (or GL); the software Cairo renderer draws this
// flat, text-heavy UI identically with less than half the resident memory
// (no GPU driver mappings or GPU-side caches): about 147 MB against 322 MB
// for Vulkan and 360 MB for GL, idle on an open chat in fake mode (README
// "Rendering and memory"). It costs more CPU while redrawing; set
// GSK_RENDERER=vulkan or gl to trade memory for that.
const defaultRenderer = "cairo"

// applyDefaultRenderer sets defaultRenderer unless the user chose a
// renderer (GSK_RENDERER set, even to ""). It must run before GTK creates
// its first window.
func applyDefaultRenderer(lookup func(string) (string, bool), set func(key, value string) error) error {
	if _, ok := lookup(envRenderer); ok {
		return nil
	}
	return set(envRenderer, defaultRenderer)
}

// Seams for tests.
var (
	lookupEnv = os.LookupEnv
	setEnv    = os.Setenv
)
