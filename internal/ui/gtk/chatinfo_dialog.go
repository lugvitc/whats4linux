package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// confirmPageID is the full page that hosts the confirmation dialog.
const confirmPageID = "chatinfo-confirm"

// confirmDialog is an open confirmation dialog. It is drawn inside the
// window (a full page with a dimmed backdrop, like React's in-page
// modals), so screenshots capture it and nothing else can be clicked
// while it is open.
type confirmDialog struct {
	h        *Host
	spec     confirmSpec
	root     *gtk.Box
	card     *gtk.Box
	check    *gtk.CheckButton // nil without spec.Check
	confirm  *gtk.Button
	cancel   *gtk.Button
	layer    *gtk.Widget // the full-page layer while shown
	finished bool
	done     func(ok, checked bool)
}

// showConfirm asks s and calls done once: ok when the confirm button (or
// Enter) was used, checked with the checkbox state. Escape, Cancel and a
// click on the backdrop cancel. Without a window done(false, false) runs
// at once. Main thread only.
func showConfirm(h *Host, s confirmSpec, done func(ok, checked bool)) {
	if done == nil {
		done = func(bool, bool) {}
	}
	if h == nil || h.u == nil {
		done(false, false)
		return
	}
	d := &confirmDialog{h: h, spec: s, done: done}
	d.build()
	hub := hubOf(h)
	hub.confirm = d
	h.ShowPage(FullPage{ID: confirmPageID, Body: d.root, OnClose: func() {
		if d.layer != nil {
			d.layer.RemoveCSSClass("info-dialog-layer")
		}
		if hub.confirm == d {
			hub.confirm = nil
		}
		d.finish(false)
	}})
	d.confirm.GrabFocus()
}

func (d *confirmDialog) build() {
	title := gtk.NewLabel(d.spec.Title)
	title.AddCSSClass("info-dialog-title")
	title.SetXAlign(0)
	title.SetWrap(true)
	title.SetMaxWidthChars(40)

	d.card = gtk.NewBox(gtk.OrientationVertical, 12)
	d.card.AddCSSClass("info-dialog")
	d.card.SetHAlign(gtk.AlignCenter)
	d.card.SetVAlign(gtk.AlignCenter)
	d.card.SetSizeRequest(360, -1)
	d.card.Append(title)
	if d.spec.Body != "" {
		body := gtk.NewLabel(d.spec.Body)
		body.AddCSSClass("info-dialog-body")
		body.SetXAlign(0)
		body.SetWrap(true)
		body.SetMaxWidthChars(40)
		d.card.Append(body)
	}
	if d.spec.Check != "" {
		d.check = gtk.NewCheckButtonWithLabel(d.spec.Check)
		d.check.AddCSSClass("info-dialog-check")
		d.card.Append(d.check)
	}

	d.cancel = gtk.NewButtonWithLabel(i18n.T("Cancel"))
	d.cancel.AddCSSClass("info-dialog-cancel")
	d.cancel.ConnectClicked(func() { d.close(false) })
	d.confirm = gtk.NewButtonWithLabel(d.spec.Confirm)
	d.confirm.AddCSSClass("info-dialog-confirm")
	if d.spec.Danger {
		d.confirm.AddCSSClass("danger")
	}
	d.confirm.ConnectClicked(func() { d.close(true) })
	buttons := gtk.NewBox(gtk.OrientationHorizontal, 8)
	buttons.AddCSSClass("info-dialog-buttons")
	buttons.SetHAlign(gtk.AlignEnd)
	buttons.Append(d.cancel)
	buttons.Append(d.confirm)
	d.card.Append(buttons)
	d.card.AddController(newShortcuts("Return|KP_Enter", func() bool {
		d.close(true)
		return true
	}))
	// Clicks on the card must not reach the backdrop.
	cardClick := gtk.NewGestureClick()
	cardClick.ConnectPressed(func(int, float64, float64) { cardClick.SetState(gtk.EventSequenceClaimed) })
	d.card.AddController(cardClick)

	d.root = gtk.NewBox(gtk.OrientationVertical, 0)
	d.root.AddCSSClass("info-dialog-backdrop")
	d.root.SetHExpand(true)
	d.root.SetVExpand(true)
	d.root.Append(d.card)
	gtk.BaseWidget(d.card).SetVExpand(true)
	backdrop := gtk.NewGestureClick()
	backdrop.ConnectReleased(func(int, float64, float64) { d.close(false) })
	d.root.AddController(backdrop)
	d.root.ConnectMap(func() {
		if p := gtk.BaseWidget(d.root).Parent(); p != nil {
			d.layer = gtk.BaseWidget(p)
			d.layer.AddCSSClass("info-dialog-layer")
		}
	})
}

// close ends the dialog with ok and closes its page.
func (d *confirmDialog) close(ok bool) {
	if d.finished {
		return
	}
	checked := d.check != nil && d.check.Active()
	d.finished = true
	d.h.ClosePage(confirmPageID)
	d.done(ok, checked)
}

// finish ends a dialog closed from outside (Escape, logout) as cancelled.
func (d *confirmDialog) finish(ok bool) {
	if d.finished {
		return
	}
	d.finished = true
	d.done(ok, false)
}
