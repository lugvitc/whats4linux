package gtkui

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// /* Sets the no-emoji hint on win's focus widget if that is a text field.
//    In C: the focus is mostly on a list's row, and a Go wrapper of a row
//    delays its dispose until the Go GC runs (cursor.go, list_headings.go). */
// static void w4l_drop_stock_emoji(uintptr_t win) {
// 	GtkWidget *f = gtk_window_get_focus(GTK_WINDOW((gpointer)win));
// 	if (GTK_IS_TEXT(f)) {
// 		GtkInputHints h = gtk_text_get_input_hints(GTK_TEXT(f));
// 		if (!(h & GTK_INPUT_HINT_NO_EMOJI)) gtk_text_set_input_hints(GTK_TEXT(f), h | GTK_INPUT_HINT_NO_EMOJI);
// 	} else if (GTK_IS_TEXT_VIEW(f)) {
// 		GtkInputHints h = gtk_text_view_get_input_hints(GTK_TEXT_VIEW(f));
// 		if (!(h & GTK_INPUT_HINT_NO_EMOJI)) gtk_text_view_set_input_hints(GTK_TEXT_VIEW(f), h | GTK_INPUT_HINT_NO_EMOJI);
// 	}
// }
import "C"

import (
	"runtime"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// GTK gives every text field (GtkText, also inside an entry or a search
// entry, and GtkTextView) an "Insert Emoji" context-menu entry and the
// shortcuts Ctrl+. and Ctrl+; that open GTK's own emoji chooser: a stock
// popover beside the app's picker. A field with the no-emoji input hint
// has neither (GTK disables the misc.insert-emoji action behind all
// three). The fields are created all over the app, so the hint is set
// when a field takes the keyboard focus: that is before any key reaches
// it and before a right click opens its menu (the click focuses first).

func init() {
	registerStartup("textfield.no-stock-emoji", func(h *Host) { noStockEmoji(h.Window()) })
}

// noStockEmoji keeps GTK's emoji chooser out of the text fields of win.
func noStockEmoji(win *gtk.Window) {
	if win == nil {
		return
	}
	// The handler takes the instance: a closure over win would keep it alive.
	win.Connect("notify::focus-widget", focusedTextField)
	dropStockEmoji(win)
}

// focusedTextField handles a focus change of the window w.
func focusedTextField(w gtk.Widgetter) {
	if win := windowOf(w); win != nil {
		dropStockEmoji(win)
	}
}

// dropStockEmoji sets the no-emoji hint on the text field with the focus
// of win (nothing if the focus is on something else).
func dropStockEmoji(win *gtk.Window) {
	C.w4l_drop_stock_emoji(C.uintptr_t(nativeOf(win)))
	runtime.KeepAlive(win)
}
