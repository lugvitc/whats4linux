package gtkui

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// watchEmpty calls f now and whenever view begins or stops to look empty,
// for the hints we draw over text views (entries have their own). Text that
// an input method is still composing is not in the buffer, but is shown.
func watchEmpty(view *gtk.TextView, f func(empty bool)) {
	buf := view.Buffer()
	composing := false
	empty := buf.CharCount() == 0
	update := func() {
		if now := !composing && buf.CharCount() == 0; now != empty {
			empty = now
			f(empty)
		}
	}
	buf.ConnectChanged(update)
	view.ConnectPreeditChanged(func(preedit string) {
		composing = preedit != ""
		update()
	})
	f(empty)
}
