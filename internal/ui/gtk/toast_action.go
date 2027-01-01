package gtkui

import (
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// toastActionStays is longer than a plain toast: there is something to decide.
const toastActionStays = 10 * time.Second

// actionToast is an in-app notice with a button. One is shown at a time, never
// beside a plain toast (ui.toast). Main thread only.
type actionToast struct {
	root *gtk.Revealer
	text *gtk.Label
	btn  *gtk.Button
	rise func()
	do   func()
	stop func() // the timer that hides it
}

func newActionToast(over *gtk.Overlay) *actionToast {
	t := &actionToast{text: gtk.NewLabel(""), btn: gtk.NewButton(), root: gtk.NewRevealer()}
	t.text.SetWrap(true)
	t.text.SetXAlign(0)
	t.btn.AddCSSClass("voice-join")
	t.btn.SetVAlign(gtk.AlignCenter)
	t.btn.SetFocusOnClick(false)
	t.btn.ConnectClicked(func() {
		do := t.do
		t.hide()
		if do != nil {
			do()
		}
	})
	box := gtk.NewBox(gtk.OrientationHorizontal, 14)
	box.AddCSSClass("toast")
	box.Append(t.text)
	box.Append(t.btn)
	t.rise = entranceReplay(box)
	t.root.SetTransitionType(gtk.RevealerTransitionTypeCrossfade)
	t.root.SetTransitionDuration(motionBase)
	t.root.SetHAlign(gtk.AlignCenter)
	t.root.SetVAlign(gtk.AlignEnd)
	t.root.SetCanTarget(false)
	t.root.SetChild(box)
	over.AddOverlay(t.root)
	return t
}

func (t *actionToast) show(text, label string, do func()) {
	t.hide()
	t.text.SetText(text)
	t.btn.SetLabel(label)
	t.do = do
	t.rise()
	t.root.SetCanTarget(true)
	t.root.SetRevealChild(true)
	t.stop = callAfter(toastActionStays, t.hide)
}

// hide is safe without one and when it is hidden.
func (t *actionToast) hide() {
	if t == nil {
		return
	}
	if t.stop != nil {
		t.stop()
	}
	t.stop, t.do = nil, nil
	t.root.SetCanTarget(false) // a faded out revealer still takes clicks
	t.root.SetRevealChild(false)
}

// toastAction shows text with a button that runs do, where Toast shows a plain
// one. It reports whether there is a button.
func (h *Host) toastAction(text, label string, do func()) bool {
	if h == nil || h.u == nil || h.u.surface == nil {
		h.Toast(text)
		return false
	}
	u := h.u
	if u.loggingOut.busy || u.pages.VisibleChildName() != PageMain { // as chatToast
		return false
	}
	if u.toastBtn == nil {
		u.toastBtn = newActionToast(u.surface)
	}
	u.toastBox.SetRevealChild(false)
	u.toastBtn.show(text, label, do)
	return true
}
