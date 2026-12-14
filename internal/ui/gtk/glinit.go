package gtkui

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/misc"
)

// GPU APIs off under Cairo. Playing media (GIF autoplay, voice notes,
// videos, the viewer) makes GTK create a GL context even when the Cairo
// renderer draws the window, which loads the GL drivers (Mesa's
// libgallium and libLLVM, vendor libraries): ~290 MB resident for
// nothing, since Cairo downloads every frame to the CPU anyway. With only
// GL off, GDK turns to Vulkan instead (for dmabuf video frames), which
// loads the vendor's Vulkan driver (NVIDIA: libGLX_nvidia, glcore,
// ~150 MB), so both go: GDK_DISABLE=gl,vulkan. GTK reads it only when it
// initializes (GtkApplication startup), and a display cannot be opened
// before that (gdk_display_open aborts), so the choice must be known from
// the environment and the files alone:
//   - GSK_RENDERER=cairo, the user's or put there from the saved
//     preference (cmd), means Cairo;
//   - with the UI picking (Options.AutoRenderer), the pick depends on the
//     monitors, known only after startup: the last pick is remembered in
//     Options.RendererHint and used as the guess. When the guess is wrong
//     (Cairo guessed, the screens now want GL) this run stays on Cairo
//     and the next one gets GL.
//
// Frames then reach the sink in system memory (or as dmabufs GDK maps
// directly), which is what Cairo draws from.
//
// GDK_DISABLE is set for GTK only (Options.InitEnv) and unset once GTK has
// initialized, before anything is launched, so programs we start (the
// tray helper, link handlers) get the user's environment. A GDK_DISABLE
// the user set is never touched.
const (
	EnvGDKDisable  = "GDK_DISABLE"
	GDKDisableGPU  = "gl,vulkan" // GDK_DISABLE under Cairo
	rendererHintMx = 64          // largest hint file read
)

// WillUseCairo reports whether the Cairo renderer is known, before GTK
// starts, to draw this run (see the GL-off notes above): GSK_RENDERER is
// "cairo" (any case), or it is unset, the UI picks, the window size does not
// rule Cairo out and the last pick (hint, ReadRendererHint) was Cairo.
// GSK_RENDERER set to anything else (even "") is the user's GPU or
// default choice. Pure.
func (o Options) WillUseCairo(lookup func(string) (string, bool), hint string) bool {
	if r, set := lookup(envGSKRenderer); set {
		return strings.EqualFold(r, rendererCairo) // GSK matches names ignoring case
	}
	if !o.AutoRenderer || o.Width > autoMaxWidth || o.Height > autoMaxHeight {
		return false
	}
	return hint == rendererCairo
}

// ReadRendererHint reads the last automatic renderer pick from path:
// "cairo" or "gl", "" when missing, unreadable, a symlink or other
// non-regular file, too large, or anything else. Disk I/O.
func ReadRendererHint(path string) string {
	if path == "" {
		return ""
	}
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > rendererHintMx {
		return ""
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, rendererHintMx+1))
	if err != nil || len(data) > rendererHintMx {
		return ""
	}
	switch r := strings.TrimSpace(string(data)); r {
	case rendererCairo, rendererGL:
		return r
	}
	return ""
}

// writeRendererHint stores r at path atomically (a private temp file
// renamed over it), creating the directory privately if needed.
func writeRendererHint(path, r string) error {
	dir := filepath.Dir(path)
	if err := misc.EnsurePrivateDir(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	_, werr := tmp.WriteString(r + "\n")
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), path)
	}
	if werr != nil {
		os.Remove(tmp.Name())
	}
	return werr
}

// rememberRenderer records the automatic pick r for the next start's
// guess (Options.RendererHint; no-op without one or when unchanged).
func (o *Options) rememberRenderer(r string) {
	if o.RendererHint == "" || ReadRendererHint(o.RendererHint) == r {
		return
	}
	if err := writeRendererHint(o.RendererHint, r); err != nil {
		log.Printf("renderer: remember %s: %v", r, err)
	}
}

// unsetInitEnv unsets keys (Options.InitEnv) once GTK has read them.
func unsetInitEnv(keys []string, unsetenv func(string) error) {
	for _, k := range keys {
		if err := unsetenv(k); err != nil {
			log.Printf("env: unset %s: %v", k, err)
		}
	}
}

// scrubInitEnvOnStartup unsets keys when app starts up: GtkApplication's
// own startup handler (which initializes GTK) runs before ours.
func scrubInitEnvOnStartup(app *gtk.Application, keys []string) {
	if len(keys) == 0 {
		return
	}
	keys = append([]string(nil), keys...)
	app.ConnectStartup(func() { unsetInitEnv(keys, os.Unsetenv) })
}
