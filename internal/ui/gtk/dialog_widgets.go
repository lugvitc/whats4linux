package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	"github.com/lugvitc/whats4linux/internal/i18n"
)

// Keep the focus trap, Escape handling and backdrop in pollShowModal. All
// composer dialogs expose the same visible way to dismiss the card.
func composerDialogHeader(title string, dismiss func()) *gtk.Box {
	box := gtk.NewBox(gtk.OrientationHorizontal, 12)
	box.AddCSSClass("dialog-header")
	l := gtk.NewLabel(title)
	l.SetXAlign(0)
	l.SetEllipsize(pango.EllipsizeEnd)
	l.SetHExpand(true)
	box.Append(l)
	closeButton := gtk.NewButton()
	closeButton.SetChild(newIcon(iconSidePanelClose, 22, ""))
	closeButton.AddCSSClass("header-button")
	closeButton.SetTooltipText(i18n.T("Close"))
	setAccessibleLabel(closeButton, i18n.T("Close"))
	closeButton.ConnectClicked(dismiss)
	box.Append(closeButton)
	return box
}

// Both GtkEntry (contacts) and GtkText (forwarding) sit in the chat search pill.
func dialogSearch(field gtk.Widgetter) *gtk.Box {
	bar := gtk.NewBox(gtk.OrientationHorizontal, 12)
	bar.AddCSSClass("search-pill")
	bar.AddCSSClass("dialog-search")
	bar.Append(newIcon(iconSearch, searchIconSize, "search-icon"))
	widget := gtk.BaseWidget(field)
	widget.SetHExpand(true)
	widget.SetVAlign(gtk.AlignCenter)
	bar.Append(field)
	click := gtk.NewGestureClick()
	click.ConnectPressed(func(int, float64, float64) { widget.GrabFocus() })
	bar.AddController(click)
	return bar
}
