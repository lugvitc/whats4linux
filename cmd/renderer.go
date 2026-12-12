package cmd

import (
	"os"

	gtkui "github.com/lugvitc/whats4linux/internal/ui/gtk"
)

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

// applyDefaultRenderer applies the saved renderer preference (Settings.
// Renderer, read at boot) to opts: a GSK_RENDERER the user set wins, as
// in autoRenderer; "cairo", "gl" or "vulkan" is put into GSK_RENDERER for
// GTK and listed in opts.TransientEnv (unset again once GTK read it, so
// programs we launch get the user's environment); "auto", "" or anything
// else leaves the choice to the UI (opts.AutoRenderer). A failing setenv
// falls back to the UI's choice too.
func applyDefaultRenderer(opts *gtkui.Options, preferred string, lookup func(string) (string, bool), setenv func(k, v string) error) {
	if _, set := lookup(envRenderer); set {
		opts.AutoRenderer = false
		return
	}
	switch preferred {
	case "cairo", "gl", "vulkan":
		if setenv(envRenderer, preferred) == nil {
			opts.AutoRenderer = false
			opts.TransientEnv = append(opts.TransientEnv, envRenderer)
			return
		}
	}
	opts.AutoRenderer = true
}

// Seams for tests.
var (
	lookupEnv = os.LookupEnv
	setEnv    = os.Setenv
)
