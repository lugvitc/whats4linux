package gtkui

// The call overlay (React CallOverlay.tsx): a card at the bottom of the
// sidebar for any call that is not idle: avatar, name, status (and the
// duration while active), a chevron that slides the audio device lists
// open, and Answer/Reject or Hang up. The duration is the only timer and
// runs only while an active call's card is on screen.

import (
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// iconCallChevron is React's ChevronIcon (points up; rotated when open).
var iconCallChevron = iconDef{24, "M7.4 15.4 6 14l6-6 6 6-1.4 1.4L12 10.8z"}

// callOverlay is the sidebar footer. Main thread only.
type callOverlay struct {
	h   *Host
	ctl *callCtl

	root     *gtk.Box
	revealer *gtk.Revealer
	devices  *callDevicePanel
	avatar   *Avatar
	name     *gtk.Label
	status   *gtk.Label
	duration *gtk.Label
	chevron  *gtk.Button
	answer   *gtk.Button
	reject   *gtk.Button
	hangUp   *gtk.Button

	call      model.Call // shown
	open      bool       // device lists revealed
	tick      func()     // stops the duration timer (nil: none)
	announced string     // the incoming call already announced
}

// newCallOverlay builds the overlay (hidden until a call shows) and
// attaches it to h's call controller.
func newCallOverlay(h *Host) gtk.Widgetter {
	o := &callOverlay{h: h, ctl: callCtlOf(h)}
	o.build()
	o.ctl.overlay = o
	o.apply(o.ctl.shown)
	return o.root
}

func (o *callOverlay) build() {
	o.root = callNewGroupBox()
	o.root.AddCSSClass("call-overlay")
	o.root.SetVisible(false)

	o.devices = newCallDevicePanel(o)
	o.revealer = gtk.NewRevealer()
	o.revealer.SetTransitionType(gtk.RevealerTransitionTypeSlideDown)
	o.revealer.SetTransitionDuration(300) // React gsap 0.3 s
	o.revealer.SetChild(o.devices.root)
	o.root.Append(o.revealer)

	row := gtk.NewBox(gtk.OrientationHorizontal, 12)
	row.AddCSSClass("call-row")
	o.avatar = NewAvatar(o.h.Context(), "", "", 40)
	row.Append(o.avatar.Root)
	text := gtk.NewBox(gtk.OrientationVertical, 0)
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	o.name = gtk.NewLabel("")
	o.name.AddCSSClass("call-name")
	o.name.SetXAlign(0)
	o.name.SetEllipsize(pango.EllipsizeEnd)
	statusRow := gtk.NewBox(gtk.OrientationHorizontal, 6)
	o.status = gtk.NewLabel("")
	o.status.AddCSSClass("call-status")
	o.status.SetXAlign(0)
	o.duration = gtk.NewLabel("")
	o.duration.AddCSSClass("call-duration")
	o.duration.SetVisible(false)
	statusRow.Append(o.status)
	statusRow.Append(o.duration)
	text.Append(o.name)
	text.Append(statusRow)
	row.Append(text)
	o.chevron = gtk.NewButton()
	o.chevron.AddCSSClass("call-chevron")
	o.chevron.SetVAlign(gtk.AlignCenter)
	o.chevron.SetChild(newIcon(iconCallChevron, 16, "call-chevron-icon"))
	o.chevron.SetTooltipText(i18n.T("Audio devices"))
	setAccessibleLabel(o.chevron, i18n.T("Audio devices"))
	callA11yExpanded(o.chevron, false)
	o.chevron.ConnectClicked(func() { o.setDevicesOpen(!o.open) })
	row.Append(o.chevron)
	o.root.Append(row)

	buttons := gtk.NewBox(gtk.OrientationHorizontal, 8)
	buttons.AddCSSClass("call-buttons")
	buttons.SetHomogeneous(true)
	mk := func(label, class string, b callButton) *gtk.Button {
		btn := gtk.NewButtonWithLabel(label)
		btn.AddCSSClass("call-button")
		btn.AddCSSClass(class)
		btn.SetHExpand(true)
		btn.ConnectClicked(func() { o.ctl.act(b) })
		buttons.Append(btn)
		return btn
	}
	o.answer = mk(i18n.T("Answer"), "call-answer", callAnswer)
	o.reject = mk(i18n.T("Reject"), "call-reject", callReject)
	o.hangUp = mk(i18n.T("Hang up"), "call-hangup", callHangUp)
	o.root.Append(buttons)

	// The duration timer runs only while the card is on screen.
	o.root.ConnectMap(func() { o.updateTimer() })
	o.root.ConnectUnmap(func() { o.stopTimer() })
	setAccessibleLabel(o.root, i18n.T("Call"))
}

// apply shows c (hidden when not visible). Main thread.
func (o *callOverlay) apply(c model.Call) {
	prev := o.call
	o.call = c
	if !callVisible(c) {
		hadFocus := o.hasFocus(&o.root.Widget)
		o.setDevicesOpen(false)
		o.root.SetVisible(false)
		o.stopTimer()
		if hadFocus && !o.ctl.down {
			o.h.ComposerFocus() // focus must not vanish with the card
		}
		return
	}
	name := callDisplayName(c, callChatName(o.h, c))
	peer := c.ChatJID
	if peer == "" {
		peer = c.PeerJID
	}
	if peer != prev.ChatJID && peer != prev.PeerJID || name != o.name.Text() {
		o.avatar.Update(peer, name)
	}
	o.name.SetText(name)
	o.status.SetText(callStatusText(c))
	setAccessibleLabel(o.root, i18n.Tf("Call with %s", name))
	shown := callButtons(c)
	has := func(b callButton) bool {
		for _, x := range shown {
			if x == b {
				return true
			}
		}
		return false
	}
	sensitive := !o.ctl.busy
	btns := []*gtk.Button{o.hangUp, o.answer, o.reject}
	var focused *gtk.Button
	for _, w := range btns {
		if o.hasFocus(&w.Widget) {
			focused = w
		}
	}
	for b, w := range map[callButton]*gtk.Button{callAnswer: o.answer, callReject: o.reject, callHangUp: o.hangUp} {
		w.SetVisible(has(b))
		w.SetSensitive(sensitive)
	}
	if focused != nil && !(focused.Visible() && focused.Sensitive()) {
		// The focused button went away (Answer became Hang up) or is
		// locked: keep the focus in the card.
		target := &o.chevron.Widget
		for _, w := range btns {
			if w.Visible() && w.Sensitive() {
				target = &w.Widget
				break
			}
		}
		target.GrabFocus()
	}
	o.root.SetVisible(true)
	if callRinging(c) && o.announced != c.ID {
		o.announced = c.ID
		callA11yAnnounce(o.root, i18n.Tf("Incoming call from %s", name))
	}
	if o.open && (c.InputID != o.devices.sel[0] || c.OutputID != o.devices.sel[1]) {
		o.devices.sel = [2]string{c.InputID, c.OutputID}
		o.devices.load()
	}
	o.updateTimer()
}

// callChatName is the chat list's (or the contact cache's) name of c's
// peer ("" when unknown).
func callChatName(h *Host, c model.Call) string {
	for _, jid := range []string{c.ChatJID, c.PeerJID} {
		if jid == "" {
			continue
		}
		if h != nil && h.sidebar != nil {
			if chat, ok := h.sidebar.list.chat(jid); ok && chat.Name != "" {
				return chat.Name
			}
		}
		if n, ok := h.Name(jid); ok && n != "" {
			return n
		}
	}
	return ""
}

// setDevicesOpen slides the device lists open (listing them) or shut.
func (o *callOverlay) setDevicesOpen(open bool) {
	if open && !callVisible(o.call) {
		open = false
	}
	if open == o.open {
		return
	}
	if !open && o.hasFocus(&o.revealer.Widget) {
		o.chevron.GrabFocus() // a device row is about to slide away
	}
	o.open = open
	setClass(&o.chevron.Widget, "open", open)
	callA11yExpanded(o.chevron, open)
	o.revealer.SetRevealChild(open)
	if open {
		o.devices.sel = [2]string{o.call.InputID, o.call.OutputID}
		o.devices.load()
	}
}

// hasFocus reports whether the window's focus is w or inside it.
func (o *callOverlay) hasFocus(w *gtk.Widget) bool {
	win := o.h.Window()
	if win == nil {
		return false
	}
	f := win.Focus()
	if f == nil {
		return false
	}
	fw := gtk.BaseWidget(f)
	return fw.IsAncestor(w) || coreglib.InternObject(fw).Native() == coreglib.InternObject(w).Native()
}

// updateTimer runs the duration timer while an active call is on
// screen, and stops it otherwise.
func (o *callOverlay) updateTimer() {
	active := o.call.State == model.CallStateActive && o.ctl.activeID == o.call.ID
	o.duration.SetVisible(active)
	if !active || !o.root.Mapped() {
		o.stopTimer()
		if active {
			o.showDuration()
		}
		return
	}
	o.showDuration()
	if o.tick == nil {
		o.tick = callEvery(time.Second, o.showDuration)
	}
}

func (o *callOverlay) showDuration() {
	o.duration.SetText(callDurationText(callNow().Sub(o.ctl.activeAt)))
}

func (o *callOverlay) stopTimer() {
	if o.tick != nil {
		o.tick()
		o.tick = nil
	}
}

// reset closes the device lists and forgets them (logout).
func (o *callOverlay) reset() {
	o.setDevicesOpen(false)
	o.devices.reset()
	o.stopTimer()
}
