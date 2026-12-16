package gtkui

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// entranceReplay alternates animation names so a second show restarts even in the same frame.
func entranceReplay(w gtk.Widgetter) func() {
	widget := gtk.BaseWidget(w)
	again := false
	return func() {
		again = !again
		setClass(widget, "motion-in", again)
		setClass(widget, "motion-again", !again)
	}
}

func repeatEntrance(w gtk.Widgetter) func() {
	replay := entranceReplay(w)
	gtk.BaseWidget(w).ConnectMap(replay)
	return replay
}
