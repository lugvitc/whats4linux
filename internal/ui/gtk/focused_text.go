package gtkui

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// static gboolean w4l_focus_is_text(uintptr_t win) {
// 	GtkWidget *f = gtk_window_get_focus(GTK_WINDOW((gpointer)win));
// 	return GTK_IS_TEXT(f) || GTK_IS_TEXT_VIEW(f);
// }
import "C"

import (
	"runtime"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// textInput is a widget one types in: gtk.Text (also inside an entry or a
// search entry) and gtk.TextView.
type textInput interface {
	gtk.Widgetter
	InputHints() gtk.InputHints
	SetInputHints(gtk.InputHints)
	ConnectPreeditChanged(func(preedit string)) coreglib.SignalHandle
}

// focusedText is the text field with the focus of win (nil: none). C looks
// first: the focus is mostly on a list's row, and a Go wrapper of a row
// delays its dispose until the Go GC runs (cursor.go, list_headings.go).
func focusedText(win *gtk.Window) textInput {
	if win == nil || C.w4l_focus_is_text(C.uintptr_t(nativeOf(win))) == 0 {
		return nil
	}
	f, _ := win.Focus().(textInput)
	runtime.KeepAlive(win)
	return f
}
