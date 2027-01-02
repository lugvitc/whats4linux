package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The chat view is unmapped while something covers it (the side panel at
// a narrow width, sidepanel_layout.go) and mapped again when it shows.
// Nothing scrolls and the window focus does not change then, so messages
// that arrived meanwhile would stay unread: the map reports the rows on
// screen once they are laid out. A covering panel takes the keyboard
// focus that was in the chat (sidepanel_layout.go); when it closes the
// focus is left on its hidden widgets (or on nothing) and goes back to the
// composer. A visible focus (the sidebar search, the panel still shown
// beside the chat, a dialog) is never taken.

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

// unmapped drops a pending report.
func (v *ChatView) unmapped() {
	v.remapped = true
	v.stopMapReport()
	v.stopVisibleReport()
}

// window is the window holding the view (nil when it has none).
func (v *ChatView) window() *gtk.Window { return windowOf(v.Root) }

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

// focusAfterPanel takes the keyboard focus a side panel beside the chat
// had when it closed: the composer, or the chat's first focusable widget
// (its header) when the composer cannot take it. Nothing happens while the
// chat is not shown.
func (v *ChatView) focusAfterPanel() {
	win := v.window()
	if win == nil || !gtk.BaseWidget(v.Root).Mapped() {
		return
	}
	v.restoreFocus()
	if f := win.Focus(); f == nil || !gtk.BaseWidget(f).Mapped() {
		gtk.BaseWidget(v.Root).ChildFocus(gtk.DirTabForward)
	}
}

// restoreFocus focuses the composer when the window's focus is on nothing
// or on a widget no longer shown (the panel that closed); a visible focus
// stays.
func (v *ChatView) restoreFocus() {
	win := v.window()
	if v.input == nil || win == nil {
		return
	}
	if f := win.Focus(); f == nil || !gtk.BaseWidget(f).Mapped() {
		v.input.view.GrabFocus()
	}
}
