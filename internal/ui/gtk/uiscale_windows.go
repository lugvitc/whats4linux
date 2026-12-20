//go:build windows

package gtkui

import (
	"syscall"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

var (
	user32          = syscall.NewLazyDLL("user32.dll")
	getDpiForWindow = user32.NewProc("GetDpiForWindow")
	getDpiForSystem = user32.NewProc("GetDpiForSystem")
)

// windowsDpi is the effective DPI of w's monitor, or the system DPI before
// the window has a native handle.
func windowsDpi(w *gtk.Window) int {
	if w != nil {
		if hwnd := coreglib.InternObject(w).Native(); hwnd != 0 {
			if dpi, _, _ := getDpiForWindow.Call(hwnd); dpi != 0 {
				return int(dpi)
			}
		}
	}
	dpi, _, _ := getDpiForSystem.Call()
	return int(dpi)
}

// systemUIScalePercent is the display scale Windows applies that GDK did
// not: 150 at 144 dpi when GDK reports scale 1, and 100 once GDK itself
// reports the scale (192 dpi at scale 2). Never below 100, so the layer only
// ever grows the UI.
func systemUIScalePercent(h *Host) int {
	w := h.Window()
	dpi := windowsDpi(w)
	if dpi <= 0 {
		return 100
	}
	scale := 1
	if w != nil {
		scale = max(gtk.BaseWidget(w).ScaleFactor(), 1)
	}
	return max(dpi*100/(96*scale), 100)
}
