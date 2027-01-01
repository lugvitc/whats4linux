package gtkui

// The call overlay (React CallOverlay.tsx): a card at the bottom of the
// sidebar for any call that is not idle: avatar, name, status (and the
// duration while active), a chevron that slides the audio device lists
// open, the other side's video (call_video.go) or, in a group call, who is in
// it with their pictures (call_people.go), what our camera does
// (call_camera.go), and Answer/Reject or Mute, camera and Hang up. Its
// timers (the duration; the video poll while the other camera is on) run
// only while the card is on screen.

import (
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callVideoPoll is how often an active video call asks the backend for a
// new decoded frame (30 fps).
const callVideoPoll = 33 * time.Millisecond

// callVideoLate is how long the other side's video may take to appear
// before the card says that it cannot be shown. The backend says so itself
// when it knows (model.Call.VideoError); this is for a peer whose pictures
// never arrive.
const callVideoLate = 20 * time.Second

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
	own        *callOwn // over videoBox
	avatar     *Avatar
	name       *gtk.Label
	status     *gtk.Label
	duration   *gtk.Label
	chevron    *gtk.Button
	answer     *gtk.Button
	reject     *gtk.Button
	mute       *callToggle
	camera     *callToggle
	hangUp     *gtk.Button
	cameraLine *callCameraLine
	micLine    *callMicLine
	people     *callPeople
	waiting    *callWaitingBox
	voices     *callVoices
	guests     *callGuests
	guestsBox  *gtk.Box
	extras     *callExtras
	actions    *gtk.Box // around those of extras
	left       *gtk.Box // Answer, Mute, camera

	call      model.Call // shown
	open      bool       // device lists revealed
	tick      func()     // stops the duration timer (nil: none)
	videoTick func()     // stops the video polling timer (nil: none)
	announced string     // the incoming call already announced
	videoFor  string     // call the current video frame belongs to
	frameSeq  uint64     // last backend video frame sequence drawn
	hasFrame  bool       // the picture shows a frame of the peer's camera
	late      func()     // cancels the wait for the first frame (nil: none)
	tooLate   bool       // it ran out

	floats *callFloats // reactions above the card (call_floats.go)
}

// newCallOverlay builds the overlay (hidden until a call shows) and
// attaches it to h's call controller.
func newCallOverlay(h *Host) gtk.Widgetter {
	o := &callOverlay{h: h, ctl: callCtlOf(h)}
	o.build()
	o.ctl.overlay = o
	o.apply(o.ctl.shown)
	o.floats = newCallFloats(o.root)
	return o.floats.root
}

func (o *callOverlay) build() {
	o.root = callNewGroupBox()
	o.root.AddCSSClass("call-overlay")
	o.root.SetVisible(false)

	o.waiting = newCallWaitingBox(o.ctl)
	o.root.Append(o.waiting.root)

	o.devices = newCallDevicePanel(o)
	o.revealer = gtk.NewRevealer()
	o.revealer.SetTransitionType(gtk.RevealerTransitionTypeSlideDown)
	o.revealer.SetTransitionDuration(motionPage)
	o.revealer.SetChild(o.devices.root)
	o.root.Append(o.revealer)

	o.videoPic = gtk.NewPicture()
	o.videoPic.AddCSSClass("call-video-picture")
	o.videoPic.SetContentFit(gtk.ContentFitCover) // its area has the frame's shape
	o.videoPic.SetOverflow(gtk.OverflowHidden)    // round corners
	o.videoPic.SetVisible(false)
	setAccessibleLabel(o.videoPic, i18n.T("Video of the other person"))
	o.videoHint = gtk.NewLabel("")
	o.videoHint.AddCSSClass("call-video-hint")
	o.videoHint.SetXAlign(0)
	o.videoHint.SetWrap(true)
	o.videoHint.SetVisible(false)
	o.videoBox = newCallVideoBox(o.videoPic, o.videoHint)
	o.own = newCallOwn(o.h, o.videoBox, callOwnHeight, func() gtk.Widgetter {
		if !o.videoPic.Visible() {
			return nil
		}
		return o.videoPic
	})
	o.own.root.AddCSSClass("call-video")
	o.showVideoBox(false)
	o.root.Append(o.own.root)

	o.people = newCallPeople(o.h)
	o.people.opened = func() { o.setDevicesOpen(false) } // a small window has room for one list
	o.root.Append(o.people.tileBox)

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
	o.status.SetWrap(true) // "Incoming video call" in a narrow card
	o.duration = gtk.NewLabel("")
	o.duration.AddCSSClass("call-duration")
	o.duration.SetVisible(false)
	statusRow.Append(o.status)
	statusRow.Append(o.duration)
	o.voices = newCallVoices(o)
	text.Append(o.voices.nameRow(o.name))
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
	o.guests = newCallGuests(o)
	o.guestsBox = newWholeOrNothing(o.guests.root)
	o.root.Append(o.guestsBox)
	o.root.Append(o.people.root)

	o.cameraLine = newCallCameraLine()
	o.micLine = newCallMicLine()
	lines := gtk.NewBox(gtk.OrientationHorizontal, 8) // side by side: a small window has no height for both
	lines.Append(o.cameraLine.root)
	lines.Append(o.micLine.root)
	o.root.Append(lines)
	o.extras = newCallExtras(o.h)
	o.root.Append(newWholeLines(o.extras.lines))
	o.actions = newWholeOrNothing(o.extras.actions)
	o.root.Append(o.actions)

	// Two halves side by side, one under the other in a card too narrow for
	// that (150 % text in a small window).
	group := func() *gtk.Box {
		g := gtk.NewBox(gtk.OrientationHorizontal, 8)
		g.SetHomogeneous(true)
		return g
	}
	o.left = group()
	right := group()
	buttons := newReflowColumns(4, o.left, right)
	buttons.AddCSSClass("call-buttons")
	mk := func(in *gtk.Box, label, class string, b callButton) *gtk.Button {
		btn := gtk.NewButtonWithLabel(label)
		btn.AddCSSClass("call-button")
		btn.AddCSSClass(class)
		btn.SetHExpand(true)
		btn.ConnectClicked(func() { o.ctl.click(b) })
		in.Append(btn)
		return btn
	}
	o.answer = mk(o.left, i18n.T("Answer"), "call-answer", callAnswer)
	o.reject = mk(right, i18n.T("Reject"), "call-reject", callReject)
	o.mute = newCallToggle(iconMic, iconMicOff, "call-mute", func() { o.ctl.toggleMute() })
	o.left.Append(o.mute.btn)
	o.camera = newCallToggle(iconCamera, iconCameraOff, "call-camera", func() { o.ctl.toggleCamera() })
	o.left.Append(o.camera.btn)
	o.hangUp = mk(right, i18n.T("Hang up"), "call-hangup", callHangUp)
	o.root.Append(buttons)

	// The timers run only while the card is on screen.
	o.root.ConnectMap(func() {
		o.updateTimer()
		o.updateVideoTimer()
		o.voices.update()
	})
	o.root.ConnectUnmap(func() {
		o.stopTimer()
		o.stopVideoTimer()
		o.voices.update()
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
	if s := o.h.sidebar; s != nil {
		s.makeRoom(callVisible(c))
	}
	if !callVisible(c) {
		hadFocus := o.hasFocus(&o.root.Widget)
		o.setDevicesOpen(false)
		// Drop retained frames and buttons even when the hidden call has the
		// same ID as the one previously shown.
		o.resetVideo()
		o.videoFor = ""
		o.announced = ""
		o.mute.btn.SetVisible(false)
		o.camera.btn.SetVisible(false)
		o.cameraLine.set(cameraNone)
		o.micLine.set(false, false)
		o.extras.apply(c)
		o.waiting.apply(c, false)
		o.guests.show(c)
		o.root.SetVisible(false)
		o.stopTimer()
		o.stopVideoTimer()
		o.voices.apply()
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
	if callVoiceChat(c) {
		setAccessibleLabel(o.root, i18n.Tf("Voice chat: %s", name))
	} else if c.Group != nil {
		setAccessibleLabel(o.root, i18n.Tf("Group call: %s", name))
	} else {
		setAccessibleLabel(o.root, i18n.Tf("Call with %s", name))
	}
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
	if callVoiceChat(c) {
		o.answer.SetLabel(i18n.T("Join"))
		o.hangUp.SetLabel(i18n.T("Leave"))
	} else {
		o.answer.SetLabel(i18n.T("Answer"))
		o.hangUp.SetLabel(i18n.T("Hang up"))
	}
	if callByLink(c) { // the others go on
		o.hangUp.SetLabel(i18n.T("Leave"))
	}
	sensitive := !o.ctl.busy
	btns := []*gtk.Button{o.hangUp, o.mute.btn, o.camera.btn, o.answer, o.reject, o.waiting.reject, o.waiting.answer}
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
	toggles := callMuteVisible(c) && callVideoService(o.h) != nil
	o.mute.btn.SetVisible(toggles)
	o.mute.set(!c.Muted && !c.MicError, callMuteLabel(c))
	// Keep Mute sensitive while its operation is in flight so focus stays
	// on it instead of jumping to Hang up; toggleMute guards re-entry.
	o.mute.btn.SetSensitive(toggles && sensitive)
	view := o.ctl.cameraView()
	o.camera.btn.SetVisible(toggles && (c.Group == nil || c.Video)) // WhatsApp has no video in a group voice call
	// Off works at any time; while the screen is shared it has the camera's place.
	o.camera.btn.SetSensitive((sensitive || view.wanted()) && !c.Sharing)
	o.camera.set(view.wanted(), view.button())
	setClass(&o.camera.btn.Widget, "on", view.wanted())
	news := o.cameraLine.set(view)
	micNews := o.micLine.set(c.MicError && callMuteVisible(c), view != cameraNone)
	asks := ""
	if view == cameraAsks {
		asks = view.text()
	}
	setAccessibleDescription(o.answer, asks)
	o.left.SetVisible(toggles || has(callAnswer))
	if o.ctl.busySecond && callRinging(c) && c.ID == o.ctl.busyID {
		// It is being answered already: no choice for that moment.
		o.answer.SetVisible(false)
		o.reject.SetVisible(false)
		o.left.SetVisible(false)
	}
	second := o.waiting.apply(c, o.ctl.busy)
	if focused != nil && !(focused.Visible() && focused.Sensitive()) {
		// The focused button went away (Answer became Hang up) or is
		// locked: keep the focus in the card, but never on the camera
		// button: the next key press must not turn the camera on.
		// Nor on one that does something to another call than the user thinks.
		target := &o.chevron.Widget
		for _, w := range btns {
			if focused == o.waiting.answer || focused == o.waiting.reject || c.ID != prev.ID {
				break
			}
			if w != o.camera.btn && w != o.waiting.answer && w != o.waiting.reject && w.Visible() && w.Sensitive() {
				target = &w.Widget
				break
			}
		}
		target.GrabFocus()
	}
	o.root.SetVisible(true)
	if callRinging(c) && o.announced != c.ID {
		o.announced = c.ID
		if c.Group != nil {
			callA11yAnnounce(o.root, joinNonEmpty(", ", name, o.status.Text()))
		} else if c.Video {
			callA11yAnnounce(o.root, i18n.Tf("Incoming video call from %s", name))
		} else {
			callA11yAnnounce(o.root, i18n.Tf("Incoming call from %s", name))
		}
	}
	if c.State == model.CallStateActive && c.ID == prev.ID {
		if c.Group != nil {
			for _, s := range callPeopleNews(callKnownGroup(prev), c.Group) {
				callA11yAnnounce(o.root, s)
			}
		} else if c.VideoActive && !prev.VideoActive {
			callA11yAnnounce(o.root, i18n.Tf("%s turned their camera on", name))
		}
	}
	if news && view != cameraNone {
		callA11yAnnounce(o.root, view.text())
	}
	if second != "" {
		callA11yAnnounce(o.root, second)
	}
	if micNews {
		callA11yAnnounce(o.root, o.micLine.root.TooltipText())
	}
	for _, s := range o.extras.apply(c) {
		callA11yAnnounce(o.root, s)
	}
	o.keepScreenButton()
	setGivesWay(o.guestsBox, o.waiting.root.Visible()) // who calls cannot wait, a guest can
	for _, s := range o.guests.show(c) {
		callA11yAnnounce(o.root, s)
	}
	if o.open && (c.InputID != o.devices.sel[0] || c.OutputID != o.devices.sel[1]) {
		o.devices.sel = [2]string{c.InputID, c.OutputID}
		o.devices.load()
	}
	o.updateTimer()
	o.voices.apply()
}

// callChatName is the chat list's (or the contact cache's) name of c's
// peer ("" when unknown).
func callChatName(h *Host, c model.Call) string {
	return callNameOf(c, func(jid string) string {
		if h != nil && h.sidebar != nil {
			if chat, ok := h.sidebar.list.chat(jid); ok && chat.Name != "" {
				return chat.Name
			}
		}
		n, _ := h.Name(jid)
		return n
	})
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
	o.keepScreenButton()
	if open {
		o.people.setOpen(false)
	}
	setClass(&o.chevron.Widget, "open", open)
	callA11yExpanded(o.chevron, open)
	o.revealer.SetRevealChild(open)
	if callHasVideo(o.call) && o.call.Group == nil && callVideoService(o.h) != nil {
		o.updateVideoHint()
	}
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

// updateVideoView shows the other side's video for c, or in its place why
// there is none.
func (o *callOverlay) updateVideoView(c model.Call) {
	o.people.show(c)
	if !callHasVideo(c) || callVideoService(o.h) == nil || c.Group != nil || callInWindow(o.h, c) {
		o.showVideoBox(false)
		o.updateVideoTimer() // a group call has pictures of its own
		o.stopVideoWait()
		o.dropFrame()
		o.own.poll(false)
		if o.videoTick != nil {
			o.pollVideo()
		}
		return
	}
	if !callShowsOwn(o.h, c) {
		o.own.poll(false)
	}
	if !c.VideoActive || c.VideoError {
		o.dropFrame() // the last picture must not stand there like a live one
	}
	o.updateVideoTimer()
	if o.videoTick != nil {
		o.pollVideo()
	}
	o.updateVideoHint()
}

// updateVideoHint says why no picture shows (nothing while one does), and
// keeps the wait for the first one.
func (o *callOverlay) updateVideoHint() {
	c := o.call
	if callInWindow(o.h, c) {
		return // the window says it
	}
	waiting := c.VideoActive && !c.VideoError && !o.hasFrame && c.State == model.CallStateActive
	switch {
	case !waiting:
		o.stopVideoWait()
	case o.late == nil && !o.tooLate:
		o.late = callAfter(callVideoLate, func() {
			o.late, o.tooLate = nil, true
			o.updateVideoHint()
		})
	}
	hint := ""
	switch {
	case o.hasFrame:
	case !c.VideoActive:
		hint = i18n.T("Their camera is off")
	case c.VideoError || o.tooLate:
		hint = i18n.T("Can't show their video")
	default:
		hint = i18n.T("Starting video…")
	}
	o.videoHint.SetText(hint)
	o.videoHint.SetVisible(hint != "" && !o.open) // a low window needs its height for the device lists
	o.videoPic.SetVisible(o.hasFrame)
	room, beside := 0, 0
	if o.own.pic.Visible() {
		room = scaleSize(callOwnHeight, uiScalePercent)
		beside = o.own.w*room/o.own.h + 8
	}
	setCallVideoOwn(o.videoBox, room)
	o.videoHint.SetMarginEnd(beside) // not under it
	o.showVideoBox(o.hasFrame || o.videoHint.Visible() || room > 0)
}

// showVideoBox shows or hides the area of the pictures, with the room around it.
func (o *callOverlay) showVideoBox(on bool) {
	o.videoBox.SetVisible(on)
	o.own.root.SetVisible(on)
}

func (o *callOverlay) stopVideoWait() {
	if o.late != nil {
		o.late()
	}
	o.late, o.tooLate = nil, false
}

// videoWanted reports whether pictures should be polled now: a camera is on,
// and the card can be seen.
func (o *callOverlay) videoWanted() bool {
	c := o.call
	return callVideoService(o.h) != nil && callHasVideo(c) && (c.VideoActive || callShowsOwn(o.h, c)) && o.root.Mapped() && !callInWindow(o.h, c) &&
		!pageCovers(o.h, o.root) && !windowSuspended(o.h)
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

// pollVideo fetches the backend's newest pictures and shows them.
func (o *callOverlay) pollVideo() {
	if o.call.ID == "" {
		return
	}
	if o.call.Group != nil {
		o.people.poll()
		return
	}
	vs := callVideoService(o.h)
	if vs == nil {
		return
	}
	if o.own.poll(callShowsOwn(o.h, o.call)) {
		o.updateVideoHint()
	}
	if !o.call.VideoActive {
		return // the last picture of their camera stays away
	}
	f, seq := vs.CallVideo()
	if seq == 0 || seq == o.frameSeq || !callFrameValid(f) {
		return
	}
	o.frameSeq = seq
	showCallFrame(o.videoBox, o.videoPic, f)
	if !o.hasFrame {
		o.hasFrame = true
		o.updateVideoHint()
	}
}

// dropFrame takes the picture down; the backend's current frame does not
// come back (its number is kept).
func (o *callOverlay) dropFrame() {
	o.hasFrame = false
	o.videoPic.SetPaintable(nil)
	o.videoPic.SetVisible(false)
}

// resetVideo drops the current frame and clears the video area.
func (o *callOverlay) resetVideo() {
	o.people.hide()
	o.stopVideoTimer()
	o.stopVideoWait()
	o.dropFrame()
	o.own.poll(false)
	o.frameSeq = 0
	o.videoHint.SetVisible(false)
	o.videoHint.SetText("")
	o.showVideoBox(false)
}

// reset closes the device lists and forgets them (logout).
func (o *callOverlay) reset() {
	o.setDevicesOpen(false)
	o.devices.reset()
	o.stopTimer()
	o.resetVideo()
	o.videoFor = ""
}
