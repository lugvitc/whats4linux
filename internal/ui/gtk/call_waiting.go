package gtkui

// Somebody else calls during a call (model.Call.Second): who it is and what to
// do about it, above everything else on the card so that nothing moves under
// the pointer. A short tone every few seconds says so instead of the ringtone,
// and a notification when the window is not in front. Whoever is not answered
// goes on ringing, on the user's phone too; only the Decline button declines.

import (
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

func registerCallWaiting() {
	registerEventHandler(model.EventCallMissed, "call-waiting", func(h *Host, ev model.Event) {
		if ctl := callCtls[h]; ctl != nil && ev.Call != nil {
			ctl.followMissed(*ev.Call)
			if t := visibleCalls(h); t != nil {
				t.loadLog()
			}
		}
	})
}

// callWaitingService is the backend's optional call waiting capability.
func callWaitingService(h *Host) model.CallWaitingService {
	ws, _ := h.Backend().(model.CallWaitingService)
	return ws
}

// callSecond is the call that waits beside c, as the ringing call it is.
func callSecond(c model.Call) (model.Call, bool) {
	s := c.Second
	if s == nil || !callInProgress(c) {
		return model.Call{}, false
	}
	return model.Call{ID: s.ID, PeerJID: s.PeerJID, ChatJID: s.ChatJID, Name: s.Name, Video: s.Video,
		Direction: model.CallIncoming, State: model.CallStateRinging}, true
}

// callSettle is how long the buttons for a call that appears in the place of
// something else do nothing: that click was meant for what was there before.
const callSettle = 700 * time.Millisecond

// click is a click on one of the card's buttons.
func (ctl *callCtl) click(b callButton) {
	since := ctl.freshAt
	if b == callAnswerSecond || b == callRejectSecond {
		since = ctl.secondAt
	} else if b == callHangUp || ctl.call.ID != ctl.freshID {
		since = time.Time{}
	}
	if callNow().Sub(since) < callSettle {
		return
	}
	ctl.act(b)
}

// noteFresh: c replaces what the card shows, or somebody new waits beside it.
func (ctl *callCtl) noteFresh(c model.Call) {
	if callRinging(c) && c.ID != ctl.shown.ID && callVisible(ctl.shown) {
		ctl.freshID, ctl.freshAt = c.ID, callNow()
	}
	if s, ok := callSecond(c); ok && s.ID != ctl.secondID {
		ctl.secondID, ctl.secondAt = s.ID, callNow()
		if ctl.overlay != nil && ctl.covered() {
			ctl.h.Toast(i18n.Tf("%s is calling", callDisplayName(s, callChatName(ctl.h, s))))
		}
	}
}

// covered reports whether something lies over the card: a page, or a dialog that
// dims it and takes the first click.
func (ctl *callCtl) covered() bool {
	return ctl.overlay == nil || pollStateOf(ctl.h).modal != nil || pageCovers(ctl.h, ctl.overlay.root)
}

// callTakesOver is the label of the button that answers another call during c.
func callTakesOver(c model.Call) string {
	switch {
	case callRinging(c): // goes on ringing
		return i18n.T("Answer")
	case c.Group != nil: // goes on without us
		return i18n.T("Leave & answer")
	}
	return i18n.T("End call & answer")
}

// callWaitingBox is that part of the card. Main thread only.
type callWaitingBox struct {
	h              *Host
	root           *gtk.Box
	avatar         *Avatar
	name, status   *gtk.Label
	hint           *gtk.Label // what answering does to the camera
	answer, reject *gtk.Button
	call           model.Call // who waits
}

func newCallWaitingBox(ctl *callCtl) *callWaitingBox {
	w := &callWaitingBox{h: ctl.h, root: callNewGroupBox()}
	w.root.AddCSSClass("call-waiting")
	w.root.SetVisible(false)
	row := gtk.NewBox(gtk.OrientationHorizontal, 12)
	w.avatar = NewAvatar(ctl.h.Context(), "", "", 32)
	row.Append(w.avatar.Root)
	text := gtk.NewBox(gtk.OrientationVertical, 0)
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	label := func(class string) *gtk.Label {
		l := gtk.NewLabel("")
		l.AddCSSClass(class)
		l.SetXAlign(0)
		l.SetWrap(true)
		text.Append(l)
		return l
	}
	w.name = label("call-name")
	w.name.SetWrap(false)
	w.name.SetEllipsize(pango.EllipsizeEnd)
	w.status = label("call-status")
	w.hint = label("call-extra-line")
	w.hint.SetVisible(false)
	row.Append(text)
	w.root.Append(row)
	button := func(class string, b callButton) *gtk.Button {
		btn := gtk.NewButtonWithLabel("")
		btn.AddCSSClass("call-button")
		btn.AddCSSClass(class)
		btn.SetHExpand(true)
		btn.ConnectClicked(func() { ctl.click(b) })
		return btn
	}
	w.reject = button("call-reject", callRejectSecond)
	w.reject.SetLabel(i18n.T("Decline"))
	w.answer = button("call-answer", callAnswerSecond)
	buttons := newReflowColumns(4, w.answer, w.reject)
	buttons.AddCSSClass("call-buttons")
	w.root.Append(buttons)
	return w
}

// apply shows who waits beside c, and returns what a screen reader says when
// that is news.
func (w *callWaitingBox) apply(c model.Call, busy bool) string {
	s, ok := callSecond(c)
	shown := ok && callWaitingService(w.h) != nil
	w.root.SetVisible(shown)
	w.answer.SetVisible(shown) // the card looks for a place for the focus
	w.reject.SetVisible(shown)
	if !shown {
		w.hint.SetVisible(false)
		w.call = model.Call{}
		return ""
	}
	name, news := callDisplayName(s, callChatName(w.h, s)), ""
	if s.ID != w.call.ID || name != w.name.Text() {
		w.avatar.Update(callChatOf(s), name)
	}
	if s.ID != w.call.ID {
		news = joinNonEmpty(", ", name, callIncomingTitle(s))
	}
	w.call = s
	w.name.SetText(name)
	w.status.SetText(callIncomingTitle(s))
	hint := ""
	if s.Video && callVideoService(w.h) != nil {
		hint = cameraAsks.text()
	}
	w.hint.SetText(hint)
	w.hint.SetVisible(hint != "")
	w.answer.SetLabel(callTakesOver(c))
	setAccessibleDescription(w.answer, hint)
	setAccessibleLabel(w.root, i18n.Tf("Call with %s", name))
	w.answer.SetSensitive(!busy)
	w.reject.SetSensitive(!busy)
	return news
}
