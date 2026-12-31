package gtkui

// call_camera.go: our camera in a call. It is on only because the user
// asked for it: with the camera button, or by placing or answering a video
// call (the backend then opens it by itself once the call connects). It also
// comes back by itself after our screen was shared in its place. The
// card always says what the camera does, before it opens, while it opens
// and while it is on, and one click turns it off or calls off its start.
//
// SetCallCamera(true) returns once the outcome is known, which can take as
// long as the call takes to connect and the other side to agree; it runs
// on a goroutine nothing waits for. SetCallCamera(false) is sent at once,
// also while an on is running: off wins, and the on's result is ignored.

import (
	"errors"
	"log"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callDoubleClick is the time in which a second click on the camera button
// is part of a double click: it must not undo the first.
const callDoubleClick = 400 * time.Millisecond

// callCamera is what the UI knows about our camera in one call beyond the
// backend's model.Call.
type callCamera struct {
	id       string         // the call
	auto     bool           // the backend opens the camera by itself: a video call placed or answered
	run      uint64         // the SetCallCamera(true) whose result counts (0: none)
	stopping bool           // SetCallCamera(false) runs
	again    bool           // turn it on once it is off
	why      callCameraView // why the last request did not turn it on: cameraFailed, cameraDeclined
	clicked  time.Time      // the last click on the button
}

// callCameraView is what the card says about our camera.
type callCameraView int

const (
	cameraNone     callCameraView = iota // nothing to say: a voice call
	cameraAsks                           // a video call rings: answering turns it on
	cameraWaits                          // it opens when the call connects
	cameraStarts                         // it is opening (or the other side is asked)
	cameraLive                           // it is on
	cameraStops                          // it is being turned off
	cameraOff                            // off in a video call
	cameraFailed                         // asked for, but it does not work
	cameraDeclined                       // the other side did not switch to video
)

// track follows the backend's new state c of the call.
func (cam callCamera) track(c model.Call) callCamera {
	if c.ID != cam.id {
		cam = callCamera{id: c.ID, auto: c.Video && c.State != model.CallStateActive && !callByLink(c)}
	}
	switch {
	case callRinging(c):
		cam.auto = c.Video // as it rings now, so it is answered
	case !callInProgress(c):
		cam = callCamera{id: c.ID}
	case c.CameraOn || c.CameraError || !c.Video:
		cam.auto = false // it opened, or never will
	}
	if c.CameraOn {
		cam.why = cameraNone
	}
	return cam
}

// view is what to say about our camera in call c.
func (cam callCamera) view(c model.Call) callCameraView {
	switch {
	case !callInProgress(c):
		return cameraNone
	case callRinging(c):
		if c.Video {
			return cameraAsks
		}
		return cameraNone
	case cam.stopping:
		return cameraStops
	case c.CameraOn:
		return cameraLive
	case cam.auto || cam.run != 0 || c.CameraStarting:
		if c.State == model.CallStateCalling || c.State == model.CallStateRinging || c.State == model.CallStateWaitingRoom {
			return cameraWaits
		}
		return cameraStarts
	case c.CameraError:
		return cameraFailed
	case cam.why != cameraNone:
		return cam.why
	case c.Video:
		return cameraOff
	}
	return cameraNone
}

// wanted reports whether the camera is on or about to be: the button then
// turns it off.
func (v callCameraView) wanted() bool {
	return v == cameraWaits || v == cameraStarts || v == cameraLive
}

// live reports whether the camera is, or may be, open.
func (v callCameraView) live() bool { return v == cameraStarts || v == cameraLive || v == cameraStops }

func (v callCameraView) text() string {
	switch v {
	case cameraAsks:
		return i18n.T("Answering turns your camera on")
	case cameraWaits:
		return i18n.T("Your camera turns on when the call connects")
	case cameraStarts:
		return i18n.T("Turning your camera on…")
	case cameraLive:
		return i18n.T("Your camera is on")
	case cameraStops:
		return i18n.T("Turning your camera off…")
	case cameraOff:
		return i18n.T("Your camera is off. You can turn it on.")
	case cameraFailed:
		return i18n.T("Couldn't use your camera")
	case cameraDeclined:
		return i18n.T("They didn't switch to video")
	}
	return ""
}

// button is the camera button's label: what a click does.
func (v callCameraView) button() string {
	if v.wanted() {
		return i18n.T("Turn camera off")
	}
	return i18n.T("Turn camera on")
}

// cameraView is what the card says about our camera now (cameraNone
// without a backend that has one).
func (ctl *callCtl) cameraView() callCameraView {
	if ctl.cam.id != ctl.shown.ID || callVideoService(ctl.h) == nil || ctl.shown.Sharing { // the screen has its place
		return cameraNone
	}
	return ctl.cam.view(ctl.shown)
}

// toggleCamera is a click on the camera button.
func (ctl *callCtl) toggleCamera() {
	if ctl.down || !callMuteVisible(ctl.call) || ctl.cam.id != ctl.call.ID || ctl.call.Sharing {
		return
	}
	now := callNow()
	if d := now.Sub(ctl.cam.clicked); d >= 0 && d < callDoubleClick {
		return
	}
	ctl.cam.clicked = now
	if ctl.cam.view(ctl.call).wanted() {
		ctl.cameraOff()
	} else {
		ctl.cameraOn()
	}
}

// cameraOn asks for our camera; one that is being turned off first is.
func (ctl *callCtl) cameraOn() {
	vs := callVideoService(ctl.h)
	if vs == nil || ctl.busy {
		return
	}
	ctl.cam.auto, ctl.cam.why = false, cameraNone
	if ctl.cam.stopping {
		ctl.cam.again = true
		ctl.render()
		return
	}
	ctl.camRuns++
	id, gen, run := ctl.call.ID, ctl.gen, ctl.camRuns
	ctl.cam.run = run
	ctl.call.CameraError, ctl.shown.CameraError = false, false // of the last try
	ctl.render()
	go func() {
		err := vs.SetCallCamera(id, true)
		hostPost(ctl.h)(func() {
			if gen != ctl.gen || ctl.cam.id != id || ctl.cam.run != run {
				return // another call, or turned off meanwhile
			}
			ctl.cam.run = 0
			switch {
			case err == nil:
				// The event that says so may still be on its way, or it broke since.
				ctl.cam.auto = !ctl.call.CameraOn && !ctl.call.CameraError
			case ctl.sharesScreen(ctl.call): // the screen took its place
			case errors.Is(err, model.ErrUnsupported):
				ctl.h.Toast(i18n.T("Calls aren't available"))
			case isOffline(err):
				ctl.h.Toast(i18n.T("You're offline"))
			case errors.Is(err, model.ErrNotAllowed):
				ctl.cam.why = cameraDeclined
			default:
				log.Printf("call: camera: %v", err)
				ctl.cam.why = cameraFailed
			}
			ctl.render()
		})
	}()
}

// cameraOff turns our camera off, or calls off its start. It never waits
// for a running cameraOn, whose result no longer counts.
func (ctl *callCtl) cameraOff() {
	vs := callVideoService(ctl.h)
	if vs == nil || ctl.down {
		return
	}
	ctl.cam.auto, ctl.cam.run, ctl.cam.again, ctl.cam.why = false, 0, false, cameraNone
	if ctl.cam.stopping {
		ctl.render()
		return
	}
	ctl.cam.stopping = true
	id, gen := ctl.call.ID, ctl.gen
	ctl.render()
	go func() {
		err := vs.SetCallCamera(id, false)
		hostPost(ctl.h)(func() {
			if gen != ctl.gen || ctl.cam.id != id || !ctl.cam.stopping {
				return
			}
			again := ctl.cam.again
			ctl.cam.stopping, ctl.cam.again = false, false
			if err != nil {
				log.Printf("call: camera off: %v", err)
				if callInProgress(ctl.call) {
					ctl.h.Toast(i18n.T("Couldn't turn your camera off"))
				}
			} else {
				// It is off; the event that says so may still be on its way.
				ctl.call.CameraOn, ctl.shown.CameraOn = false, false
				ctl.call.CameraStarting, ctl.shown.CameraStarting = false, false
				if again {
					ctl.cameraOn()
					return
				}
			}
			ctl.render()
		})
	}()
}

// callToggle is a round button of the card with one icon for each of its
// two states; its label says what a click does.
type callToggle struct {
	btn     *gtk.Button
	on, off *gtk.DrawingArea
}

func newCallToggle(on, off iconDef, class string, run func()) *callToggle {
	t := &callToggle{btn: gtk.NewButton(), on: newIcon(on, 20, ""), off: newIcon(off, 20, "")}
	icons := gtk.NewBox(gtk.OrientationHorizontal, 0)
	icons.SetHAlign(gtk.AlignCenter)
	icons.Append(t.on)
	icons.Append(t.off)
	t.btn.SetChild(icons)
	t.btn.AddCSSClass("call-button")
	t.btn.AddCSSClass("call-toggle")
	t.btn.AddCSSClass(class)
	t.btn.SetHExpand(true)
	t.btn.ConnectClicked(run)
	return t
}

// set shows the icon for on, and label as tooltip and accessible name.
func (t *callToggle) set(on bool, label string) {
	t.on.SetVisible(on)
	t.off.SetVisible(!on)
	if t.btn.TooltipText() != label {
		t.btn.SetTooltipText(label)
		setAccessibleLabel(t.btn, label)
	}
}

// Icons of the card's toggles (Material mic and videocam, on and off).
var (
	iconMicOff    = iconDef{24, "M19 11h-1.7c0 .74-.16 1.43-.43 2.05l1.23 1.23c.56-.98.9-2.09.9-3.28zm-4.02.17c0-.06.02-.11.02-.17V5c0-1.66-1.34-3-3-3S9 3.34 9 5v.18l5.98 5.99zM4.27 3L3 4.27l6.01 6.01V11c0 1.66 1.33 3 2.99 3 .22 0 .44-.03.65-.08l1.66 1.66c-.71.33-1.5.52-2.31.52-2.76 0-5.3-2.1-5.3-5.1H5c0 3.41 2.72 6.23 6 6.72V21h2v-3.28c.91-.13 1.77-.45 2.54-.9L19.73 21 21 19.73 4.27 3z"}
	iconCamera    = iconDef{24, "M17 10.5V7c0-.55-.45-1-1-1H4c-.55 0-1 .45-1 1v10c0 .55.45 1 1 1h12c.55 0 1-.45 1-1v-3.5l4 4v-11l-4 4z"}
	iconCameraOff = iconDef{24, "M21 6.5l-4 4V7c0-.55-.45-1-1-1H9.82L21 17.18V6.5zM3.27 2L2 3.27 4.73 6H4c-.55 0-1 .45-1 1v10c0 .55.45 1 1 1h12c.21 0 .39-.08.54-.18L19.73 21 21 19.73 3.27 2z"}
)

// callCameraLine is the card's line about our camera, marked while the
// camera is or may be open.
type callCameraLine struct {
	root *gtk.Box
	text *gtk.Label
	view callCameraView
}

func newCallCameraLine() *callCameraLine {
	l := &callCameraLine{root: gtk.NewBox(gtk.OrientationHorizontal, 6), text: gtk.NewLabel("")}
	l.root.AddCSSClass("call-camera-line")
	icon := newIcon(iconCamera, 16, "call-camera-icon")
	icon.SetVAlign(gtk.AlignCenter)
	l.root.Append(icon)
	l.text.SetXAlign(0)
	l.text.SetWrap(true)
	l.text.SetHExpand(true)
	l.root.Append(l.text)
	l.root.SetVisible(false)
	return l
}

// set shows v; it reports whether that is news.
func (l *callCameraLine) set(v callCameraView) bool {
	news := v != l.view
	l.view = v
	l.root.SetVisible(v != cameraNone)
	if v != cameraNone {
		l.text.SetText(v.text())
	}
	setClass(&l.root.Widget, "live", v.live())
	return news
}

// callMicLine is the card's line about a call in which nobody hears us.
type callMicLine struct {
	root *gtk.Box
	text *gtk.Label
	on   bool
}

func newCallMicLine() *callMicLine {
	l := &callMicLine{root: gtk.NewBox(gtk.OrientationHorizontal, 6), text: gtk.NewLabel("")}
	l.root.SetTooltipText(i18n.T("No microphone works: others can't hear you"))
	l.root.AddCSSClass("call-camera-line")
	l.root.AddCSSClass("call-mic-line")
	icon := newIcon(iconMicOff, 16, "")
	icon.SetVAlign(gtk.AlignCenter)
	l.root.Append(icon)
	l.text.SetXAlign(0)
	l.root.Append(l.text)
	l.root.SetVisible(false)
	return l
}

// set shows the line, in short beside the one about our camera, or hides it; it
// reports whether it is news.
func (l *callMicLine) set(on, short bool) bool {
	news := on && !l.on
	l.on = on
	if short {
		l.text.SetText(i18n.T("No mic"))
	} else {
		l.text.SetText(l.root.TooltipText())
	}
	l.text.SetWrap(!short)
	l.text.SetHExpand(!short)
	l.root.SetVisible(on)
	return news
}

// callCameraPill stands in for the card while a full page (Settings, the
// media viewer, a dialog) covers the window: the user still sees that the
// camera is on and can turn it off with one click. It lies in the window's
// overlay above the pages, in the corner the card is in.
type callCameraPill struct {
	root *gtk.Box
	text *gtk.Label
}

func newCallCameraPill(run func()) *callCameraPill {
	return newCallPill(iconCamera, i18n.T("Turn off"), cameraLive.button(), run)
}

// newCallPill is such a note with one button: its text, and what it does.
func newCallPill(icon iconDef, button, does string, run func()) *callCameraPill {
	p := &callCameraPill{root: gtk.NewBox(gtk.OrientationHorizontal, 10), text: gtk.NewLabel("")}
	p.root.AddCSSClass("call-camera-pill")
	p.root.SetHAlign(gtk.AlignStart)
	p.root.SetVAlign(gtk.AlignEnd)
	p.root.SetVisible(false)
	p.root.Append(newIcon(icon, 16, "call-camera-icon"))
	p.root.Append(p.text)
	off := gtk.NewButtonWithLabel(button)
	off.AddCSSClass("call-button")
	off.AddCSSClass("call-toggle")
	off.SetTooltipText(does)
	setAccessibleLabel(off, does)
	off.ConnectClicked(run)
	p.root.Append(off)
	return p
}

// updatePill shows the pill while the camera is, or may be, open and a
// full page covers the card.
func (ctl *callCtl) updatePill() {
	ctl.updateScreenPill()
	if ctl.pill == nil {
		return
	}
	v := ctl.cameraView()
	show := v.live() && pageCovers(ctl.h, ctl.overlay.root)
	if show {
		ctl.pill.text.SetText(v.text())
		ctl.pill.root.SetCanFocus(true) // a page bars the focus from everything beside it (pages_focus.go)
	}
	ctl.pill.root.SetVisible(show)
}

// followCover installs the pill and keeps it and the video poll in step
// with what covers the card.
func (ctl *callCtl) followCover() {
	if ctl.h.u == nil || ctl.h.u.surface == nil || ctl.overlay == nil {
		return
	}
	ctl.pill = newCallCameraPill(ctl.cameraOff)
	ctl.h.u.surface.AddOverlay(ctl.pill.root)
	ctl.addScreenPill()
	for _, src := range coverSources(ctl.h) {
		ctl.cover = append(ctl.cover, notifyHandle{src.obj, src.obj.NotifyProperty(src.prop, func() {
			if ctl.overlay != nil {
				ctl.overlay.updateVideoTimer()
				ctl.overlay.voices.update()
				ctl.updatePill()
			}
		})})
	}
}

// dropCover undoes followCover (the window closes).
func (ctl *callCtl) dropCover() {
	for _, c := range ctl.cover {
		c.obj.HandlerDisconnect(c.h)
	}
	ctl.cover, ctl.pill, ctl.screenPill = nil, nil, nil
}
