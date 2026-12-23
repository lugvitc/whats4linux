package gtkui

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// panedCoveredClass marks the split pane while the side panel covers the
// content.
const panedCoveredClass = "end-covered"

// markCover keeps panedCoveredClass on the split pane (the parent of the
// content area) for as long as the panel covers content. A covering panel
// starts at the pane's own 1 px divider, so its 1 px left border made that
// line 2 px wide (seen at 150% UI scale, where a 1280 px window has no
// room for chat and panel): the app CSS gives the divider of a covered
// pane the sidebar's colour, which leaves the panel's border as the one
// line, as beside the chat. Neither line changes size, so the widths that
// decide whether the panel covers stay as they are.
//
// The layout hides the content (unmaps it) when the panel covers it and
// shows it again when the two fit side by side or the panel is gone.
func (p *sidePanelHost) markCover(content gtk.Widgetter) {
	mark := func(on bool) {
		if paned := gtk.BaseWidget(p.area).Parent(); paned != nil {
			setClass(gtk.BaseWidget(paned), panedCoveredClass, on)
		}
	}
	w := gtk.BaseWidget(content)
	w.ConnectUnmap(func() { mark(p.overlaid()) })
	w.ConnectMap(func() { mark(false) })
}
