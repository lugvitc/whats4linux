package gtkui

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

//go:embed css/*.css
var cssFS embed.FS

// assetsPlaceholder is replaced in CSS with the file:// URI of the directory
// holding the extracted image assets (see assets.go). GTK's url() does not
// resolve bare absolute paths, so CSS writes url("@ASSETS@/name.png").
const assetsPlaceholder = "@ASSETS@"

// cssReloadDelayMS debounces live reload: reload 100 ms after the last change.
const cssReloadDelayMS = 100

// buildCSS concatenates every regular *.css file at the root of fsys in name
// order and substitutes the assets placeholder.
func buildCSS(fsys fs.FS, assetsDir string) (string, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return "", fmt.Errorf("read css dir: %w", err)
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && path.Ext(e.Name()) == ".css" {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		return "", errors.New("no .css files found")
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return "", fmt.Errorf("read %s: %w", name, err)
		}
		fmt.Fprintf(&b, "/* --- %s --- */\n", name)
		b.Write(data)
		b.WriteString("\n")
	}
	return strings.ReplaceAll(b.String(), assetsPlaceholder, assetsDir), nil
}

// embeddedCSS builds the stylesheet compiled into the binary.
func embeddedCSS(assetsDir string) (string, error) {
	sub, err := fs.Sub(cssFS, "css")
	if err != nil {
		return "", err
	}
	return buildCSS(sub, assetsDir)
}

// cssManager owns the application stylesheet. With a dev dir it watches the
// directory and swaps in a freshly parsed provider; a stylesheet with parse
// errors is rejected so the last good one stays active.
type cssManager struct {
	display    *gdk.Display
	assetsDir  string // file:// URI substituted for @ASSETS@
	devDir     string
	current    *gtk.CSSProvider
	monitor    gio.FileMonitorrer // kept referenced so it is not collected
	pending    glib.SourceHandle
	layers     map[string]*gtk.CSSProvider // SetCSSLayer providers by name
	layerOrder []string                    // layer names, first set first
}

func newCSSManager(display *gdk.Display, assetsDir, devDir string) *cssManager {
	return &cssManager{display: display, assetsDir: dirURI(assetsDir), devDir: devDir}
}

// dirURI returns the escaped file:// URI of an absolute directory path.
func dirURI(dir string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(dir)}).String()
}

// start loads the stylesheet and, in dev mode, begins watching for changes.
func (m *cssManager) start() error {
	if m.devDir == "" {
		css, err := embeddedCSS(m.assetsDir)
		if err != nil {
			return err
		}
		m.apply(css, true)
		return nil
	}
	if err := m.reload(true); err != nil {
		return err
	}
	return m.watch()
}

func (m *cssManager) reload(force bool) error {
	css, err := buildCSS(os.DirFS(m.devDir), m.assetsDir)
	if err != nil {
		return err
	}
	if m.apply(css, force) {
		log.Printf("css: loaded %s", m.devDir)
	}
	return nil
}

// apply parses css into a new provider and installs it unless it produced
// errors (warnings are logged but accepted). force installs even on errors,
// used for the very first load so the window is never unstyled.
func (m *cssManager) apply(css string, force bool) bool {
	p := gtk.NewCSSProvider()
	errs, warns := loadCSSChecked(p, css)
	for _, w := range warns {
		log.Printf("css warning: %s", w)
	}
	for _, e := range errs {
		log.Printf("css error: %s", e)
	}
	if len(errs) > 0 && !force {
		log.Printf("css: keeping previous stylesheet")
		return false
	}
	if m.current != nil {
		gtk.StyleContextRemoveProviderForDisplay(m.display, m.current)
	}
	gtk.StyleContextAddProviderForDisplay(m.display, p, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
	m.current = p
	return true
}

// stop removes every provider the manager installed on the display and
// ends dev-mode watching. The display outlives the window, so a provider
// left behind keeps styling (and slowing) every later window.
func (m *cssManager) stop() {
	if m.pending != 0 {
		glib.SourceRemove(m.pending)
		m.pending = 0
	}
	if m.monitor != nil {
		gio.BaseFileMonitor(m.monitor).Cancel()
		m.monitor = nil
	}
	if m.current != nil {
		gtk.StyleContextRemoveProviderForDisplay(m.display, m.current)
		m.current = nil
	}
	for _, n := range m.layerOrder {
		gtk.StyleContextRemoveProviderForDisplay(m.display, m.layers[n])
	}
	m.layers, m.layerOrder = nil, nil
}

func (m *cssManager) watch() error {
	dir := gio.NewFileForPath(m.devDir)
	mon, err := dir.MonitorDirectory(context.Background(), gio.FileMonitorNone)
	if err != nil {
		return fmt.Errorf("watch %s: %w", m.devDir, err)
	}
	gio.BaseFileMonitor(mon).ConnectChanged(func(file, _ gio.Filer, _ gio.FileMonitorEvent) {
		if file == nil || path.Ext(file.Basename()) != ".css" {
			return
		}
		m.schedule()
	})
	m.monitor = mon
	return nil
}

// schedule (re)starts the debounce timer.
func (m *cssManager) schedule() {
	if m.pending != 0 {
		glib.SourceRemove(m.pending)
	}
	m.pending = glib.TimeoutAdd(cssReloadDelayMS, func() {
		m.pending = 0
		if err := m.reload(false); err != nil {
			log.Printf("css: reload failed, keeping previous stylesheet: %v", err)
		}
	})
}

// setLayer installs css as the named user layer, above the application
// stylesheet. Layers keep the order in which they were first set (a later
// layer wins over an earlier one): replacing a layer re-adds the layers
// after it so the order is preserved. "" removes the layer. CSS with
// parse errors is rejected and the old layer kept.
func (m *cssManager) setLayer(name, css string) error {
	if m.layers == nil {
		m.layers = map[string]*gtk.CSSProvider{}
	}
	idx := slices.Index(m.layerOrder, name)
	if css == "" {
		if idx >= 0 {
			gtk.StyleContextRemoveProviderForDisplay(m.display, m.layers[name])
			delete(m.layers, name)
			m.layerOrder = slices.Delete(m.layerOrder, idx, idx+1)
		}
		return nil
	}
	p := gtk.NewCSSProvider()
	if errs, _ := loadCSSChecked(p, css); len(errs) > 0 {
		return fmt.Errorf("css layer %q: %s", name, strings.Join(errs, "; "))
	}
	if idx < 0 {
		m.layerOrder = append(m.layerOrder, name)
		m.layers[name] = p
		gtk.StyleContextAddProviderForDisplay(m.display, p, gtk.STYLE_PROVIDER_PRIORITY_USER)
		return nil
	}
	// GTK orders providers of one priority by insertion: remove this layer
	// and the ones after it, then add them back in order.
	for _, n := range m.layerOrder[idx:] {
		gtk.StyleContextRemoveProviderForDisplay(m.display, m.layers[n])
	}
	m.layers[name] = p
	for _, n := range m.layerOrder[idx:] {
		gtk.StyleContextAddProviderForDisplay(m.display, m.layers[n], gtk.STYLE_PROVIDER_PRIORITY_USER)
	}
	return nil
}
