package gtkui

// The confirmation card is a GtkBox with the "alert-dialog" accessible
// role. The role is construct-only and gotk4 has no g_object_new with
// properties for a built-in type, so the box is created here.

// #cgo pkg-config: gtk4
// #include <gtk/gtk.h>
//
// static gpointer w4l_alert_dialog_box(void) {
// 	return g_object_new(GTK_TYPE_BOX,
// 		"orientation", GTK_ORIENTATION_VERTICAL,
// 		"spacing", 12,
// 		"accessible-role", GTK_ACCESSIBLE_ROLE_ALERT_DIALOG,
// 		NULL);
// }
import "C"

import (
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// confirmPageID is the full page that hosts the confirmation dialog.
const confirmPageID = "chatinfo-confirm"

// confirmDialog is an open confirmation dialog or notice. It is drawn
// inside the window (a full page with a dimmed backdrop, like React's
// in-page modals) so screenshots capture it; nothing under it can be
// clicked or reached with Tab while it is open.
type confirmDialog struct {
	h        *Host
	spec     confirmSpec
	root     *gtk.Box
	card     *gtk.Box
	check    *gtk.CheckButton // nil without spec.Check
	confirm  *gtk.Button      // nil for a notice (no spec.Confirm)
	cancel   *gtk.Button
	layer    *gtk.Widget   // the full-page layer while shown
	blocked  []*gtk.Widget // overlay siblings made unfocusable while shown
	finished bool
	done     func(ok, checked bool)
}

// showConfirm asks s and calls done once: ok when the confirm button (or
// Enter, unless SafeDefault) was used, checked with the checkbox state.
// Escape, Cancel and a click on the backdrop cancel. Without a window
// done(false, false) runs at once. Main thread only.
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
	h.ShowPage(FullPage{ID: confirmPageID, Body: d.root, Fade: true, OnClose: func() {
		d.release()
		if hub.confirm == d {
			hub.confirm = nil
		}
		d.finish(false)
	}})
	d.defaultButton().GrabFocus()
}

// newAlertCard is a vertical box with the alert-dialog accessible role.
func newAlertCard() *gtk.Box {
	obj := coreglib.Take(unsafe.Pointer(C.w4l_alert_dialog_box()))
	if box, ok := obj.Cast().(*gtk.Box); ok {
		return box
	}
	return gtk.NewBox(gtk.OrientationVertical, 12) // not reached: the type is a GtkBox
}

func (d *confirmDialog) build() {
	title := gtk.NewLabel(d.spec.Title)
	title.AddCSSClass("info-dialog-title")
	title.SetXAlign(0)
	title.SetWrap(true)
	title.SetMaxWidthChars(40)

	d.card = newAlertCard()
	d.card.AddCSSClass("info-dialog")
	d.card.SetHAlign(gtk.AlignCenter)
	d.card.SetVAlign(gtk.AlignCenter)
	d.card.SetSizeRequest(360, -1)
	d.card.Append(title)
	props := []gtk.AccessibleProperty{gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyModal}
	values := []coreglib.Value{*coreglib.NewValue(d.spec.Title), *coreglib.NewValue(true)}
	if d.spec.Body != "" {
		body := gtk.NewLabel(d.spec.Body)
		body.AddCSSClass("info-dialog-body")
		body.SetXAlign(0)
		body.SetWrap(true)
		body.SetMaxWidthChars(40)
		d.card.Append(body)
		props = append(props, gtk.AccessiblePropertyDescription)
		values = append(values, *coreglib.NewValue(d.spec.Body))
	}
	d.card.UpdateProperty(props, values)
	if d.spec.Check != "" {
		d.check = gtk.NewCheckButtonWithLabel(d.spec.Check)
		d.check.AddCSSClass("info-dialog-check")
		d.card.Append(d.check)
	}

	cancel := d.spec.Cancel
	if cancel == "" {
		cancel = i18n.T("Cancel")
	}
	d.cancel = gtk.NewButtonWithLabel(cancel)
	d.cancel.AddCSSClass("info-dialog-cancel")
	d.cancel.ConnectClicked(func() { d.close(false) })
	buttons := gtk.NewBox(gtk.OrientationHorizontal, 8)
	buttons.AddCSSClass("info-dialog-buttons")
	buttons.SetHAlign(gtk.AlignEnd)
	buttons.Append(d.cancel)
	if d.spec.Confirm != "" {
		d.confirm = gtk.NewButtonWithLabel(d.spec.Confirm)
		d.confirm.AddCSSClass("info-dialog-confirm")
		if d.spec.Danger {
			d.confirm.AddCSSClass("danger")
		}
		d.confirm.ConnectClicked(func() { d.close(true) })
		buttons.Append(d.confirm)
	}
	if d.confirm == nil || d.spec.SafeDefault {
		d.cancel.AddCSSClass("info-dialog-default")
	}
	d.card.Append(buttons)
	d.card.AddController(newShortcuts("Return|KP_Enter", func() bool {
		d.close(d.confirm != nil && !d.spec.SafeDefault)
		return true
	}))

	d.root = newDialogBackdrop(d.card, func() { d.close(false) })
	d.root.ConnectMap(func() {
		d.trap()
		d.defaultButton().GrabFocus() // focus can only move once mapped
	})
}

// newDialogBackdrop leaves gestures on the card to its buttons and checkboxes.
// Claiming a press on the card cancels the button's own click sequence.
func newDialogBackdrop(card *gtk.Box, dismiss func()) *gtk.Box {
	root := gtk.NewBox(gtk.OrientationVertical, 0)
	root.AddCSSClass("info-dialog-backdrop")
	root.SetHExpand(true)
	root.SetVExpand(true)
	card.SetVExpand(true)
	root.Append(card)

	outside := func(x, y float64) bool {
		cx, cy, ok := pointIn(root, card, x, y)
		return ok && root.Contains(x, y) && !card.Contains(cx, cy)
	}
	click := gtk.NewGestureClick()
	var startedOutside bool
	click.ConnectPressed(func(_ int, x, y float64) {
		startedOutside = outside(x, y)
	})
	click.ConnectReleased(func(_ int, x, y float64) {
		if startedOutside && outside(x, y) {
			dismiss()
		}
	})
	root.AddController(click)
	return root
}

// defaultButton is the button Enter activates and that starts focused.
func (d *confirmDialog) defaultButton() *gtk.Button {
	if d.confirm == nil || d.spec.SafeDefault {
		return d.cancel
	}
	return d.confirm
}

// trap makes the full-page layer transparent (the backdrop dims the
// window) and every other overlay child unfocusable, so Tab stays in the
// dialog.
func (d *confirmDialog) trap() {
	p := gtk.BaseWidget(d.root).Parent()
	if p == nil || d.layer != nil {
		return
	}
	d.layer = gtk.BaseWidget(p)
	d.layer.AddCSSClass("info-dialog-layer")
	ov := d.layer.Parent()
	if ov == nil {
		return
	}
	for c := gtk.BaseWidget(ov).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		w := gtk.BaseWidget(c)
		if coreglib.InternObject(w).Native() == coreglib.InternObject(d.layer).Native() || !w.CanFocus() {
			continue
		}
		w.SetCanFocus(false)
		d.blocked = append(d.blocked, w)
	}
}

// release undoes trap.
func (d *confirmDialog) release() {
	if d.layer != nil {
		d.layer.RemoveCSSClass("info-dialog-layer")
	}
	for _, w := range d.blocked {
		w.SetCanFocus(true)
	}
	d.blocked = nil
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
