package gtkui

import (
	"log"
	"os"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
)

// Renderer choice when the user did not set GSK_RENDERER (Options.
// AutoRenderer, the default): GTK's software Cairo renderer draws this
// flat, text-heavy UI with less than half the resident memory of the GPU
// renderers (README "Rendering and memory"), but its CPU cost grows with
// the number of pixels it paints. So Cairo is used only where the pixel
// count stays small: every monitor at scale 1 and no larger than
// autoMaxWidth×autoMaxHeight logical pixels (bounding the window even when
// maximized), and the window's own size within that too. HiDPI or large
// screens get the GL renderer.
const (
	envGSKRenderer = "GSK_RENDERER"
	envGSKDebug    = "GSK_DEBUG"
	rendererCairo  = "cairo"
	rendererGL     = "gl"
	autoMaxWidth   = 1920
	autoMaxHeight  = 1200
)

// waylandDisplay is the type name of a GDK display on Wayland.
const waylandDisplay = "GdkWaylandDisplay"

// monitorInfo is what autoRenderer needs of a monitor.
type monitorInfo struct {
	scale         float64 // logical-to-device pixel scale (fractional on some compositors)
	width, height int     // logical size
}

// autoRenderer picks the renderer for monitors and a window of w×h logical
// pixels. With no monitor known it keeps the small-screen choice. Pure.
func autoRenderer(mons []monitorInfo, w, h int) string {
	if w > autoMaxWidth || h > autoMaxHeight {
		return rendererGL
	}
	for _, m := range mons {
		if m.scale != 1 || m.width > autoMaxWidth || m.height > autoMaxHeight {
			return rendererGL
		}
	}
	return rendererCairo
}

// displayMonitors lists the monitors of the default display. Main thread.
func displayMonitors() []monitorInfo {
	d := gdk.DisplayGetDefault()
	if d == nil {
		return nil
	}
	list := d.Monitors()
	var out []monitorInfo
	for i := range list.NItems() {
		obj := list.Item(i)
		if obj == nil {
			continue
		}
		m, ok := obj.Cast().(*gdk.Monitor)
		if !ok {
			continue
		}
		g := m.Geometry()
		out = append(out, monitorInfo{scale: m.Scale(), width: g.Width(), height: g.Height()})
	}
	return out
}

// applyAutoRenderer sets GSK_RENDERER per autoRenderer before the first
// window is realized (GTK reads it once, when it creates its first
// renderer) and marks it transient (unset again once read, so programs we
// launch get the user's environment). The pick is remembered for the next
// start (rememberRenderer); with GL off for this run (GLDisabled, a Cairo
// guess) a GL pick falls back to Cairo until then. A no-op unless
// AutoRenderer is set, or when GSK_RENDERER is set (the user's choice).
// Main thread.
func (o *Options) applyAutoRenderer(monitors func() []monitorInfo, setenv func(k, v string) error) {
	if !o.AutoRenderer {
		return
	}
	if _, ok := os.LookupEnv(envGSKRenderer); ok {
		return
	}
	mons := monitors()
	r := autoRenderer(mons, o.Width, o.Height)
	// Remember what the screens want, not this run's window size: a large
	// --size (screenshots) must not cost the next normal start its Cairo
	// guess; WillUseCairo checks the window size itself.
	o.rememberRenderer(autoRenderer(mons, 0, 0))
	if o.GLDisabled && r != rendererCairo {
		log.Printf("renderer: the screens want %s but GL is off for this run; using %s until the next start", r, rendererCairo)
		r = rendererCairo
	}
	if err := setenv(envGSKRenderer, r); err != nil {
		log.Printf("renderer: %v", err)
		return
	}
	o.TransientEnv = append(o.TransientEnv, envGSKRenderer)
}

// On Wayland, incremental Cairo paints can leave thin fragments of old
// glyphs during text changes. Repaint the surface on each requested frame
// across the app, without a timer or a switch to a GPU renderer. GTK reads
// this flag when it creates its first renderer.
func (o *Options) configureRedraw(displayType string, lookup func(string) (string, bool), setenv func(string, string) error) {
	if displayType != waylandDisplay {
		return
	}
	renderer, _ := lookup(envGSKRenderer)
	if !strings.EqualFold(renderer, rendererCairo) {
		return
	}
	if _, set := lookup(envGSKDebug); set {
		return
	}
	if err := setenv(envGSKDebug, "full-redraw"); err != nil {
		log.Printf("renderer: could not enable full redraw: %v", err)
		return
	}
	o.TransientEnv = append(o.TransientEnv, envGSKDebug)
}
