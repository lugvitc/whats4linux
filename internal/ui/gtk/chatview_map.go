package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The chat view is unmapped while something covers it (the side panel at
// a narrow width, sidepanel_layout.go) and mapped again when it shows.
// Nothing scrolls and the window focus does not change then, so messages
// that arrived meanwhile would stay unread: the map reports the rows on
// screen once they are laid out. Closing a covering panel also leaves the
// keyboard focus on nothing (it was in the chat, or in the panel that
// went away): it goes back to the composer.

// mapReportFrames is how many frames after a map the rows on screen are
// reported: the first frame lays the list out.
const mapReportFrames = 2

// mapped follows the window's focus, reports the rows on screen after the
// first layout and, after an unmap, gives a lost keyboard focus back to
// the composer.
func (v *ChatView) mapped() {
	v.watchFocus()
	v.reportAfterLayout()
	if v.remapped {
		v.remapped = false
		v.restoreFocus()
	}
}

// unmapped drops a pending report and notes whether the keyboard focus
// was in the chat (GTK moves it away right after).
func (v *ChatView) unmapped() {
	v.remapped = true
	v.focusWasIn = false
	if win := v.window(); win != nil {
		if f := win.Focus(); f != nil {
			fw := gtk.BaseWidget(f)
			v.focusWasIn = fw.IsAncestor(v.Root) || coreglib.InternObject(f).Native() == coreglib.InternObject(v.Root).Native()
		}
	}
	v.stopMapReport()
}

// window is the window holding the view (nil when it has none).
func (v *ChatView) window() *gtk.Window {
	root := gtk.BaseWidget(v.Root).Root()
	if root == nil {
		return nil
	}
	win, _ := root.Cast().(*gtk.Window)
	return win
}

// reportAfterLayout runs reportVisible once the list was laid out
// (a tick callback for mapReportFrames frames; idle CPU stays ~0).
func (v *ChatView) reportAfterLayout() {
	if v.mapTick != 0 {
		return
	}
	frames := 0
	v.mapTick = v.list.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		if frames++; frames < mapReportFrames {
			return true
		}
		v.mapTick = 0
		v.reportVisible()
		return false
	})
}

func (v *ChatView) stopMapReport() {
	if v.mapTick != 0 {
		v.list.RemoveTickCallback(v.mapTick)
		v.mapTick = 0
	}
}

// restoreFocus focuses the composer when the focus was in the chat when
// it was covered (GTK moved it elsewhere meanwhile), or is now on nothing
// or on a widget no longer shown (the panel that closed). Focus that was
// elsewhere before and still is stays.
func (v *ChatView) restoreFocus() {
	win := v.window()
	if v.input == nil || win == nil {
		return
	}
	f := win.Focus()
	if v.focusWasIn || f == nil || !gtk.BaseWidget(f).Mapped() {
		v.input.view.GrabFocus()
	}
}
