package cmd

import "os"

// envRenderer is GTK's renderer override (ngl, gl, vulkan, cairo).
const envRenderer = "GSK_RENDERER"

// autoRenderer reports whether the UI should pick the renderer itself
// (gtkui.Options.AutoRenderer): only when the user did not choose one
// (GSK_RENDERER unset; set, even to "", it is theirs). The UI then uses
// GTK's software Cairo renderer on scale-1 screens of normal size, which
// draws this flat, text-heavy UI with less than half the resident memory
// (about 147 MB against 322 MB for Vulkan and 360 MB for GL, idle on an
// open chat in fake mode; README "Rendering and memory"), and the GL
// renderer on HiDPI or large screens, where Cairo's CPU cost per frame
// grows with the pixel count.
func autoRenderer(lookup func(string) (string, bool)) bool {
	_, set := lookup(envRenderer)
	return !set
}

// Seam for tests.
var lookupEnv = os.LookupEnv
