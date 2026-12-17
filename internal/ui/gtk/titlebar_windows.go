package gtkui

/*
#cgo pkg-config: gtk4
#cgo LDFLAGS: -ldwmapi -luser32
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <dwmapi.h>
#include <stdint.h>
#include <gtk/gtk.h>
#include <gdk/win32/gdkwin32.h>

static void w4l_titlebar_theme(uintptr_t window, gboolean dark) {
	GdkSurface *surface = gtk_native_get_surface(GTK_NATIVE((gpointer)window));
	if (!surface || !GDK_IS_WIN32_SURFACE(surface)) return;
	HWND hwnd = gdk_win32_surface_get_handle(surface);
	if (!hwnd) return;

	// MinGW headers vary in which DWMWINDOWATTRIBUTE constants they expose.
	enum { immersiveDarkLegacy = 19, immersiveDark = 20, captionColor = 35, textColor = 36 };
	HIGHCONTRASTW hc = { .cbSize = sizeof(hc) };
	if (SystemParametersInfoW(SPI_GETHIGHCONTRAST, sizeof(hc), &hc, 0) &&
	    (hc.dwFlags & HCF_HIGHCONTRASTON)) dark = FALSE;

	BOOL enabled = dark;
	if (FAILED(DwmSetWindowAttribute(hwnd, immersiveDark, &enabled, sizeof(enabled)))) {
		// Earlier Windows 10 builds used attribute 19.
		DwmSetWindowAttribute(hwnd, immersiveDarkLegacy, &enabled, sizeof(enabled));
	}

	// Windows 11 can match the app's panel even on a light desktop.
	// Restore Windows defaults when leaving dark mode. Older DWM versions
	// ignore the unsupported color attributes.
	const COLORREF systemDefault = 0xffffffff;
	COLORREF caption = dark ? RGB(0x16, 0x17, 0x17) : systemDefault;
	COLORREF text = dark ? RGB(0xe9, 0xed, 0xef) : systemDefault;
	DwmSetWindowAttribute(hwnd, captionColor, &caption, sizeof(caption));
	DwmSetWindowAttribute(hwnd, textColor, &text, sizeof(text));
	if (IsWindowVisible(hwnd))
		RedrawWindow(hwnd, NULL, NULL, RDW_INVALIDATE | RDW_FRAME | RDW_NOCHILDREN);
}
*/
import "C"

import (
	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

func init() {
	setNativeTitleBarTheme = func(window *gtk.ApplicationWindow, dark bool) {
		var enabled C.gboolean
		if dark {
			enabled = 1
		}
		C.w4l_titlebar_theme(C.uintptr_t(glib.InternObject(window).Native()), enabled)
	}
}
