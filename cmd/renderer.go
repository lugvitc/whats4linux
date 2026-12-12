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
// renderer (GSK_RENDERER set, even to ""), and reports whether it set it.
// It must run before GTK creates its first window. GTK reads the variable
// once, when it creates its first renderer, so the UI unsets it again after
// the first window is realized (gtkui.Options.TransientEnv): apps launched
// from ours (link handlers) must not inherit a renderer we picked.
func applyDefaultRenderer(lookup func(string) (string, bool), set func(key, value string) error) (bool, error) {
	if _, ok := lookup(envRenderer); ok {
		return false, nil
	}
	if err := set(envRenderer, defaultRenderer); err != nil {
		return false, err
	}
	return true, nil
}

// Seams for tests.
var (
	lookupEnv = os.LookupEnv
	setEnv    = os.Setenv
)
