package gtkui

// The call overlay (React CallOverlay.tsx): a card at the bottom of the
// sidebar for any call that is not idle: avatar, name, status (and the
// duration while active), a chevron that slides the audio device lists
// open, and Answer/Reject or Hang up. The duration is the only timer and
// runs only while an active call's card is on screen.

import (
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	glib "github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callVideoPoll is how often an active video call asks the backend for a
// new decoded frame (30 fps).
const callVideoPoll = 33 * time.Millisecond

// iconCallChevron is React's ChevronIcon (points up; rotated when open).
var iconCallChevron = iconDef{24, "M7.4 15.4 6 14l6-6 6 6-1.4 1.4L12 10.8z"}

// callOverlay is the sidebar footer. Main thread only.
type callOverlay struct {
	h   *Host
	ctl *callCtl

	root       *gtk.Box
	revealer   *gtk.Revealer
	devices    *callDevicePanel
	videoBox   *gtk.Box
	videoPic   *gtk.Picture
	videoHint  *gtk.Label
	videoBadge *gtk.DrawingArea
	avatar     *Avatar
	name       *gtk.Label
	status     *gtk.Label
	duration   *gtk.Label
	chevron    *gtk.Button
	answer     *gtk.Button
	reject     *gtk.Button
	mute       *gtk.Button
	hangUp     *gtk.Button

	call      model.Call // shown
	open      bool       // device lists revealed
	tick      func()     // stops the duration timer (nil: none)
	videoTick func()     // stops the video polling timer (nil: none)
	announced string     // the incoming call already announced
	videoFor  string     // call the current video frame belongs to
	frameSeq  uint64     // last backend video frame sequence drawn
	frame     gdk.Paintabler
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

	o.videoBox = gtk.NewBox(gtk.OrientationVertical, 4)
	o.videoBox.AddCSSClass("call-video")
	o.videoBox.SetVisible(false)
	o.videoBox.SetSizeRequest(-1, 160)
	o.videoPic = gtk.NewPicture()
	o.videoPic.AddCSSClass("call-video-picture")
	o.videoPic.SetContentFit(gtk.ContentFitContain)
	o.videoPic.SetCanShrink(true)
	o.videoPic.SetHExpand(true)
	o.videoPic.SetVExpand(true)
	o.videoPic.SetVisible(false)
	o.videoHint = gtk.NewLabel("")
	o.videoHint.AddCSSClass("call-video-hint")
	o.videoHint.SetVisible(false)
	o.videoBox.Append(o.videoPic)
	o.videoBox.Append(o.videoHint)
	o.root.Append(o.videoBox)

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
	o.videoBadge = newIcon(callVideoIcon, 16, "call-video-badge")
	setAccessibleLabel(o.videoBadge, i18n.T("Video call"))
	setAccessibleDescription(o.videoBadge, i18n.T("Video call"))
	o.videoBadge.SetVisible(false)
	o.status = gtk.NewLabel("")
	o.status.AddCSSClass("call-status")
	o.status.SetXAlign(0)
	o.duration = gtk.NewLabel("")
	o.duration.AddCSSClass("call-duration")
	o.duration.SetVisible(false)
	statusRow.Append(o.videoBadge)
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
	o.mute = gtk.NewButtonWithLabel(i18n.T("Mute"))
	o.mute.AddCSSClass("call-button")
	o.mute.AddCSSClass("call-mute")
	o.mute.SetHExpand(true)
	o.mute.ConnectClicked(func() { o.ctl.toggleMute() })
	buttons.Append(o.mute)
	o.hangUp = mk(i18n.T("Hang up"), "call-hangup", callHangUp)
	o.root.Append(buttons)

	// The timers run only while the card is on screen.
	o.root.ConnectMap(func() {
		o.updateTimer()
		o.updateVideoTimer()
	})
	o.root.ConnectUnmap(func() {
		o.stopTimer()
		o.stopVideoTimer()
	})
	setAccessibleLabel(o.root, i18n.T("Call"))
}

// apply shows c (hidden when not visible). Main thread.
func (o *callOverlay) apply(c model.Call) {
	prev := o.call
	o.call = c
	if c.ID != o.videoFor {
		o.resetVideo()
		o.videoFor = c.ID
	}
	if !callVisible(c) {
		hadFocus := o.hasFocus(&o.root.Widget)
		o.setDevicesOpen(false)
		// Drop retained frames/badge/mute even when the hidden call has the
		// same ID as the one previously shown.
		o.resetVideo()
		o.videoFor = ""
		o.announced = ""
		o.videoBadge.SetVisible(false)
		o.mute.SetVisible(false)
		o.root.SetVisible(false)
		o.stopTimer()
		o.stopVideoTimer()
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
	o.videoBadge.SetVisible(c.Video && callVideoService(o.h) != nil)
	setAccessibleLabel(o.root, i18n.Tf("Call with %s", name))
	o.updateVideoView(c)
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
	btns := []*gtk.Button{o.hangUp, o.mute, o.answer, o.reject}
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
	muteVisible := callMuteVisible(c) && callVideoService(o.h) != nil
	o.mute.SetVisible(muteVisible)
	o.mute.SetLabel(callMuteLabel(c))
	setAccessibleLabel(o.mute, callMuteLabel(c))
	// Keep Mute sensitive while its operation is in flight so focus stays
	// on it instead of jumping to Hang up; toggleMute guards re-entry.
	o.mute.SetSensitive(muteVisible && sensitive)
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
		if c.Video {
			callA11yAnnounce(o.root, i18n.Tf("Incoming video call from %s", name))
		} else {
			callA11yAnnounce(o.root, i18n.Tf("Incoming call from %s", name))
		}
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

// updateVideoView shows or hides the video area for c and sets its
// placeholder while no frame is available.
func (o *callOverlay) updateVideoView(c model.Call) {
	show := callHasVideo(c) && callVideoService(o.h) != nil
	o.videoBox.SetVisible(show)
	if !show {
		o.stopVideoTimer()
		return
	}
	hasFrame := o.frame != nil
	o.videoPic.SetVisible(hasFrame)
	hint := ""
	switch {
	case !c.VideoActive:
		hint = i18n.T("Camera off")
	case !hasFrame:
		hint = i18n.T("Starting video…")
	}
	o.videoHint.SetText(hint)
	o.videoHint.SetVisible(hint != "")
	o.updateVideoTimer()
	if o.videoWanted() {
		o.pollVideo()
	}
}

// videoWanted reports whether inbound video should be polled now.
func (o *callOverlay) videoWanted() bool {
	c := o.call
	return callVideoService(o.h) != nil && c.Video && c.VideoActive &&
		(c.State == model.CallStateConnecting || c.State == model.CallStateActive) &&
		o.root.Mapped()
}

// updateVideoTimer starts or stops the video frame polling timer.
func (o *callOverlay) updateVideoTimer() {
	if !o.videoWanted() {
		o.stopVideoTimer()
		return
	}
	if o.videoTick == nil {
		o.videoTick = callEvery(callVideoPoll, o.pollVideo)
	}
}

func (o *callOverlay) stopVideoTimer() {
	if o.videoTick != nil {
		o.videoTick()
		o.videoTick = nil
	}
}

// pollVideo fetches the backend's newest decoded frame and shows it.
func (o *callOverlay) pollVideo() {
	if o.call.ID == "" {
		return
	}
	vs := callVideoService(o.h)
	if vs == nil {
		return
	}
	f, seq := vs.CallVideo()
	if seq == 0 || seq == o.frameSeq || f.Width <= 0 || f.Height <= 0 {
		return
	}
	if len(f.Data) < f.Width*f.Height*4 {
		return
	}
	o.frameSeq = seq
	tex := gdk.NewMemoryTexture(f.Width, f.Height, gdk.MemoryR8G8B8A8,
		glib.NewBytesWithGo(f.Data), uint(f.Width*4))
	o.frame = tex
	o.videoPic.SetPaintable(tex)
	o.videoPic.SetVisible(true)
	o.videoHint.SetVisible(o.call.VideoActive == false)
}

// resetVideo drops the current frame and clears the video area.
func (o *callOverlay) resetVideo() {
	o.stopVideoTimer()
	o.frame = nil
	o.frameSeq = 0
	o.videoPic.SetPaintable(nil)
	o.videoPic.SetVisible(false)
	o.videoHint.SetVisible(false)
	o.videoHint.SetText("")
	o.videoBox.SetVisible(false)
}

// reset closes the device lists and forgets them (logout).
func (o *callOverlay) reset() {
	o.setDevicesOpen(false)
	o.devices.reset()
	o.stopTimer()
	o.resetVideo()
	o.videoFor = ""
}
