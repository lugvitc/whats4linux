package gtkui

import (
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
	dropStockEmoji(win.Focus())
}

// focusedTextField handles a focus change of the window w.
func focusedTextField(w gtk.Widgetter) {
	if win := windowOf(w); win != nil {
		dropStockEmoji(win.Focus())
	}
}

// dropStockEmoji sets the no-emoji hint on w if it is a text field.
func dropStockEmoji(w gtk.Widgetter) {
	switch f := w.(type) {
	case *gtk.Text:
		if hints := f.InputHints(); hints&gtk.InputHintNoEmoji == 0 {
			f.SetInputHints(hints | gtk.InputHintNoEmoji)
		}
	case *gtk.TextView:
		if hints := f.InputHints(); hints&gtk.InputHintNoEmoji == 0 {
			f.SetInputHints(hints | gtk.InputHintNoEmoji)
		}
	}
}
