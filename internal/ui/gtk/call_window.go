package gtkui

// The window of a video call: its pictures as large as the user wants them. It
// is a second place to show the call that the card shows, with the same
// controller behind the same buttons. While it is open the card has no pictures
// (callInWindow) and the backend decodes more of a group's (call_pictures.go).
// Closing it ends nothing; it closes when the call ends.

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Sizes at 100 %.
const (
	callWindowWidth     = 960
	callWindowHeight    = 640
	callWindowMinWidth  = 300 // of the pictures' area: nine people still fit
	callWindowMinHeight = 290
	callWindowAvatar    = 64
)

// iconCallWindow is Material's open_in_new.
var iconCallWindow = iconDef{24, "M19 19H5V5h7V3H5c-1.11 0-2 .9-2 2v14c0 1.1.89 2 2 2h14c1.1 0 2-.9 2-2v-7h-2v7zM14 3v2h3.59l-9.83 9.83 1.41 1.41L19 6.41V10h2V3h-7z"}

func registerCallWindow() {
	registerCallAction(CallAction{
		ID: "call.window", Order: 50, Icon: iconCallWindow, Label: "Open in window",
		Visible:  func(h *Host, c model.Call) bool { return callHasVideo(c) && callVideoService(h) != nil },
		On:       callInWindow,
		Activate: func(h *Host, c model.Call, _ *gtk.Button) { callCtlOf(h).openWindow(c) },
	})
}

// callInWindow reports whether c has a window of its own.
func callInWindow(h *Host, c model.Call) bool {
	ctl := callCtls[h]
	return ctl != nil && ctl.win != nil && ctl.win.call.ID == c.ID
}

// openWindow opens c's window, or raises it.
func (ctl *callCtl) openWindow(c model.Call) {
	app := callApp(ctl.h)
	if ctl.down || app == nil || c.ID != ctl.shown.ID {
		return
	}
	if ctl.win == nil {
		ctl.win = newCallWindow(ctl, app, c)
		ctl.render()
	}
	if ctl.win != nil { // else the call was over
		ctl.win.win.Present()
	}
}

// closeWindow gives the pictures back to the card.
func (ctl *callCtl) closeWindow() {
	if ctl.win == nil {
		return
	}
	seq := ctl.win.oldPicture()
	ctl.win.close()
	ctl.win = nil
	if ctl.overlay != nil {
		ctl.overlay.frameSeq = seq
	}
	ctl.render()
}

// updateWindow shows the call's state in its window, and closes that of a call
// that is over.
func (ctl *callCtl) updateWindow() {
	if w, c := ctl.win, ctl.shown; w != nil {
		if c.ID == w.call.ID && callInProgress(c) {
			w.apply(c)
		} else {
			ctl.win = nil
			w.close()
		}
	}
	ctl.syncPictures()
}

// callWindow is one open window. Main thread only.
type callWindow struct {
	h    *Host
	ctl  *callCtl
	call model.Call

	win    *gtk.ApplicationWindow
	grid   *gtk.Box
	tiles  []*callWindowTile
	more   *gtk.Label // "+3"
	status *gtk.Label
	own    *gtk.Label // what we do
	us     *callOwn   // our picture in a call between two; in a group it is a tile
	mute   *callToggle
	camera *callToggle
	hangUp *gtk.Button

	surface   *notifyHandle // follows whether it is minimised
	tick      func()        // stops the duration timer (nil: none)
	videoTick func()        // stops the video polling timer (nil: none)
	closed    bool
}

func newCallWindow(ctl *callCtl, app *gtk.Application, c model.Call) *callWindow {
	w := &callWindow{h: ctl.h, ctl: ctl, call: c, win: gtk.NewApplicationWindow(app)}
	w.win.AddCSSClass("main-window") // the app's own look
	w.win.AddCSSClass("call-window")
	w.win.AddCSSClass(darkClass) // pictures stand on dark in both themes
	if linuxDesktop {
		w.win.SetIconName(AppID)
	}
	pc := uiScalePercent
	w.win.SetDefaultSize(fitToMonitors(scaleSize(callWindowWidth, pc), scaleSize(callWindowHeight, pc), displayMonitors()))
	w.win.SetChild(w.build())
	quietPointerPopovers(&w.win.Window)
	w.h.u.takeThemeKeys(&w.win.Window)

	w.win.ConnectCloseRequest(func() bool {
		ctl.closeWindow()
		return true
	})
	w.win.ConnectRealize(func() {
		if setNativeTitleBarTheme != nil {
			setNativeTitleBarTheme(w.win, true)
		}
		s := gdk.BaseSurface(w.win.Surface())
		w.surface = &notifyHandle{s.Object, s.NotifyProperty("state", w.run)}
	})
	w.win.NotifyProperty("suspended", w.run)
	w.win.ConnectMap(w.run)
	w.win.ConnectUnmap(w.run)
	return w
}

func (w *callWindow) build() gtk.Widgetter {
	grid := newCallGrid() // the scaler must not hold on to w (keepWithWidget)
	followUIScale(grid, func(percent int) {
		grid.SetSizeRequest(scaleSize(callWindowMinWidth, percent), scaleSize(callWindowMinHeight, percent))
	})
	w.grid = grid
	w.more = gtk.NewLabel("")
	w.more.AddCSSClass("call-window-more")
	w.more.SetHAlign(gtk.AlignEnd)
	w.more.SetVAlign(gtk.AlignStart) // over a picture, not over a name
	w.more.SetVisible(false)
	pictures := gtk.NewOverlay()
	pictures.SetVExpand(true)
	pictures.SetChild(w.grid)
	pictures.AddOverlay(w.more)
	double := gtk.NewGestureClick()
	double.ConnectPressed(func(n int, _, _ float64) {
		if n == 2 {
			w.setFullscreen(!w.win.IsFullscreen())
		}
	})
	pictures.AddController(double)

	line := func() *gtk.Label {
		l := gtk.NewLabel("")
		l.SetWrap(true)
		l.SetWrapMode(pango.WrapWordChar)
		l.SetJustify(gtk.JustifyCenter)
		return l
	}
	w.status, w.own = line(), line()
	w.status.AddCSSClass("call-window-status")
	w.own.AddCSSClass("call-window-own")

	w.mute = newCallToggle(iconMic, iconMicOff, "call-mute", w.ctl.toggleMute)
	w.camera = newCallToggle(iconCamera, iconCameraOff, "call-camera", w.ctl.toggleCamera)
	w.hangUp = gtk.NewButton()
	w.hangUp.AddCSSClass("call-button")
	w.hangUp.AddCSSClass("call-hangup")
	w.hangUp.ConnectClicked(func() { w.ctl.act(callHangUp) })
	buttons := gtk.NewBox(gtk.OrientationHorizontal, 12)
	buttons.AddCSSClass("call-window-buttons")
	buttons.SetHAlign(gtk.AlignCenter)
	for _, b := range []*gtk.Button{w.mute.btn, w.camera.btn, w.hangUp} {
		b.SetHExpand(false)
		buttons.Append(b)
	}

	w.us = newCallOwn(w.h, pictures, callWindowOwnHeight, func() gtk.Widgetter {
		if len(w.tiles) == 0 {
			return nil
		}
		return w.tiles[0].root // without the name under it
	})
	root := gtk.NewBox(gtk.OrientationVertical, 0)
	root.AddCSSClass("call-window-content")
	for _, c := range []gtk.Widgetter{w.us.root, w.status, w.own, buttons} {
		root.Append(c)
	}
	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(key, _ uint, state gdk.ModifierType) bool { return w.key(key, state) })
	w.win.AddController(keys)
	return root
}

// key handles F11 and Escape. Tab does not move the focus in this app.
func (w *callWindow) key(key uint, state gdk.ModifierType) bool {
	switch key {
	case gdk.KEY_F11:
		w.setFullscreen(!w.win.IsFullscreen())
		return true
	case gdk.KEY_Escape:
		full := w.win.IsFullscreen()
		w.setFullscreen(false)
		return full
	}
	_, tab := tabDirection(key, state)
	return tab
}

func (w *callWindow) setFullscreen(on bool) {
	if on {
		w.win.Fullscreen()
	} else {
		w.win.Unfullscreen()
	}
}

// close takes the window down for good.
func (w *callWindow) close() {
	w.closed = true
	w.run()
	if w.surface != nil {
		w.surface.obj.HandlerDisconnect(w.surface.h)
	}
	w.showPeople(nil)
	w.us.poll(false)
	releaseGoHandlers(w.win)
	w.win.Destroy()
}

// apply shows c's state.
func (w *callWindow) apply(c model.Call) {
	w.call = c
	name := callDisplayName(c, callChatName(w.h, c))
	if w.win.Title() != name {
		w.win.SetTitle(name)
	}
	shown := make([]string, len(w.tiles))
	for i, t := range w.tiles {
		shown[i] = t.id
	}
	people, more := callWindowPeople(shown, c, name, callSelf(w.h, c)...)
	w.showPeople(people)
	w.more.SetText(fmt.Sprintf("+%d", more))
	tip := fmt.Sprintf(i18n.N("%d more person has their camera on", "%d more people have their camera on", more), more)
	w.more.SetTooltipText(tip)
	setAccessibleLabel(w.more, tip)
	w.more.SetVisible(more > 0)
	w.showControls(c)
	if !w.showsOwn() {
		w.us.poll(false)
	}
	w.run()
}

// showsOwn reports whether our picture is in the corner.
func (w *callWindow) showsOwn() bool { return w.call.Group == nil && callShowsOwn(w.h, w.call) }

// showControls keeps the buttons as the card's, and says what they stand for.
func (w *callWindow) showControls(c model.Call) {
	free := !w.ctl.busy
	w.mute.set(!c.Muted && !c.MicError, callMuteLabel(c))
	w.mute.btn.SetSensitive(free)
	view := w.ctl.cameraView()
	w.camera.btn.SetVisible(c.Group == nil || c.Video)
	w.camera.btn.SetSensitive((free || view.wanted()) && !c.Sharing) // off works at any time
	w.camera.set(view.wanted(), view.button())
	setClass(&w.camera.btn.Widget, "on", view.wanted())
	if callVoiceChat(c) || callByLink(c) { // the others go on
		w.hangUp.SetLabel(i18n.T("Leave"))
	} else {
		w.hangUp.SetLabel(i18n.T("Hang up"))
	}
	w.hangUp.SetSensitive(free)
	mic := ""
	switch {
	case c.MicError:
		mic = i18n.T("No microphone works: others can't hear you")
	case c.Muted:
		mic = i18n.T("You're muted")
	}
	screen, _ := callScreenText(w.h, c)
	own := joinNonEmpty(" · ", mic, screen, view.text())
	w.own.SetText(own)
	w.own.SetVisible(own != "")
	w.showStatus()
}

// showStatus is the line with the call's state and how long it has run.
func (w *callWindow) showStatus() {
	long := ""
	if w.active() {
		long = callDurationText(callNow().Sub(w.ctl.activeAt))
	}
	w.status.SetText(joinNonEmpty(" · ", callStatusText(w.call), long))
}

func (w *callWindow) active() bool {
	return w.call.State == model.CallStateActive && w.ctl.activeID == w.call.ID
}

// seen reports whether the user can see the window.
func (w *callWindow) seen() bool {
	if w.closed || !w.win.Mapped() || w.win.IsSuspended() {
		return false
	}
	state, _ := gdk.BaseSurface(w.win.Surface()).ObjectProperty("state").(gdk.ToplevelState)
	return !state.Has(gdk.ToplevelStateMinimized)
}

// run keeps the timers going only while there is something to do for them.
func (w *callWindow) run() {
	seen := w.seen()
	keep := func(stop *func(), on bool, every time.Duration, f func()) {
		switch {
		case on && *stop == nil:
			f()
			*stop = callEvery(every, f)
		case !on && *stop != nil:
			(*stop)()
			*stop = nil
		}
	}
	keep(&w.tick, seen && w.active(), time.Second, w.showStatus)
	live := slices.ContainsFunc(w.tiles, func(t *callWindowTile) bool { return t.live })
	keep(&w.videoTick, seen && (live || w.showsOwn()), callVideoPoll, w.poll)
	if o := w.ctl.overlay; o != nil {
		o.voices.update()
	}
}

// markSpeaking rings those of ids who are shown. Of a call between two it only
// matters that somebody speaks: we are not among them.
func (w *callWindow) markSpeaking(ids []string) {
	for _, t := range w.tiles {
		t.voice.speaks(slices.Contains(ids, t.id) || t.peer && len(ids) > 0)
	}
}

// poll shows the newest pictures.
func (w *callWindow) poll() {
	now := callNow()
	w.us.poll(w.showsOwn())
	for _, t := range w.tiles {
		if !t.live {
			continue
		}
		f, seq := w.frame(t.id)
		if seq == 0 && t.id == callSelfID && t.pic.Visible() { // another camera opens
			t.since = now
			t.clear()
			t.label()
		}
		if seq != 0 && seq != t.seq && callFrameValid(f) {
			t.seq = seq
			t.show(f)
		} else if t.late = !t.pic.Visible() && now.Sub(t.since) >= callVideoLate; t.late {
			t.label()
		}
	}
}

func (w *callWindow) frame(id string) (model.VideoFrame, uint64) {
	if w.call.Group == nil {
		return callVideoService(w.h).CallVideo()
	}
	return callPicture(w.h, id)
}

// callWindowPeople is who the window shows, callGridMax at most, and how many
// more have their camera on. Those shown before (prev) stay where they are; who
// has a picture goes before who has none. name is the call's. us is who of a group
// always has a place: we, while our camera is on.
func callWindowPeople(prev []string, c model.Call, name string, us ...model.CallPerson) ([]model.CallPerson, int) {
	if c.Group == nil {
		jid := cmp.Or(c.PeerJID, c.ChatJID)
		return []model.CallPerson{{ID: jid, JID: jid, Name: name, State: model.CallPersonJoined, Muted: c.PeerMuted,
			Video: c.VideoActive, VideoError: c.VideoError}}, 0
	}
	var in []model.CallPerson
	for _, p := range callPeopleSorted(c.Group) {
		if p.State == model.CallPersonJoined {
			in = append(in, p)
		}
	}
	in = append(in, us...)
	place := func(p model.CallPerson) int { return slices.Index(prev, p.ID) }
	rank := func(p model.CallPerson) int {
		if p.ID == callSelfID {
			return -1
		}
		r := 0
		if !callPersonLive(p) {
			r = 2
		}
		if place(p) < 0 {
			r++
		}
		return r
	}
	shown := slices.Clone(in)
	slices.SortStableFunc(shown, func(a, b model.CallPerson) int { return cmp.Compare(rank(a), rank(b)) })
	more := 0
	if len(shown) > callGridMax {
		for _, p := range shown[callGridMax:] {
			if p.Video {
				more++
			}
		}
		shown = shown[:callGridMax]
	}
	slices.SortStableFunc(shown, func(a, b model.CallPerson) int { // the old ones in their order, then the new
		i, j := place(a), place(b)
		switch {
		case i >= 0 && j >= 0:
			return cmp.Compare(i, j)
		case i == j && b.ID == callSelfID: // we are the last of the new ones
			return -1
		case i == j && a.ID == callSelfID:
			return 1
		}
		return cmp.Compare(j, i)
	})
	return shown, more
}

// callPersonLive reports whether p's pictures can be shown.
func callPersonLive(p model.CallPerson) bool { return p.Video && !p.VideoError && !p.VideoWaits }

// oldPicture is the number of a picture of the other side in a call between two
// that must not be shown any more, 0 for none: their camera was off since.
func (w *callWindow) oldPicture() uint64 {
	if len(w.tiles) == 1 && w.tiles[0].peer && !w.tiles[0].pic.Visible() {
		return w.tiles[0].seq
	}
	return 0
}

// showPeople has a tile for each of people, in this order: those that stay
// come first, in the order they have.
func (w *callWindow) showPeople(people []model.CallPerson) {
	peer := w.call.Group == nil
	w.tiles = slices.DeleteFunc(w.tiles, func(t *callWindowTile) bool {
		// The pictures of a group are counted anew.
		gone := t.peer != peer || !slices.ContainsFunc(people, func(p model.CallPerson) bool { return p.ID == t.id })
		if gone {
			w.grid.Remove(t.root)
			w.grid.Remove(t.under)
			t.pic.SetPaintable(nil)
			releaseGoHandlers(t.root)
		}
		return gone
	})
	for i, p := range people {
		if i == len(w.tiles) {
			t := newCallWindowTile(w.h, p.ID)
			t.peer = peer
			if o := w.ctl.overlay; peer && o != nil && o.call.ID == w.call.ID && !o.hasFrame {
				t.seq = o.frameSeq // the card knows which is old
			}
			w.tiles = append(w.tiles, t)
			w.grid.Append(t.root)
			w.grid.Append(t.under)
		}
		w.tiles[i].bind(p)
	}
}

// callWindowTile is a tile of the card, with the name under it and who is in it
// also shown without a picture.
type callWindowTile struct {
	*callTile
	person model.CallPerson
	peer   bool // in a call between two
	under  *gtk.Label
	live   bool      // there are pictures to ask for
	since  time.Time // when they began
	late   bool      // and none came
}

func newCallWindowTile(h *Host, id string) *callWindowTile {
	t := &callWindowTile{callTile: newCallTile(h, id, callWindowAvatar), under: gtk.NewLabel("")}
	t.root.RemoveOverlay(t.name)
	t.under.AddCSSClass("call-window-name")
	t.under.SetEllipsize(pango.EllipsizeEnd)
	return t
}

func (t *callWindowTile) bind(p model.CallPerson) {
	t.callTile.bind(p)
	t.person = p
	live := callPersonLive(p)
	if live && !t.live {
		t.since = callNow()
	}
	if !live {
		// The last picture must not stand there like a live one, nor come back
		// (its number is kept).
		t.late = false
		t.clear()
		setCallGridShape(t.root, 0, 0)
	}
	t.live = live
	t.label()
}

// show shows frame f (valid).
func (t *callWindowTile) show(f model.VideoFrame) {
	setCallGridShape(t.root, f.Width, f.Height)
	showTileFrame(t.root, t.pic, f, t.id == callSelfID)
	if !t.pic.Visible() {
		t.pic.SetVisible(true)
		t.late = false
		t.label()
	}
}

// label writes the name and why there is no picture, and shows the avatar
// instead of one.
func (t *callWindowTile) label() {
	note := ""
	switch {
	case t.pic.Visible():
	case t.late && t.id == callSelfID:
		note = i18n.T("Can't show your video")
	case t.person.VideoError || t.late:
		note = i18n.T("Can't show their video")
	case t.live:
		note = i18n.T("Starting video…")
	case t.peer:
		note = i18n.T("Their camera is off")
	}
	if s := joinNonEmpty(" · ", callPersonName(t.person), note); s != t.under.Text() {
		t.under.SetText(s)
		t.under.SetTooltipText(s) // it may be cut
	}
	gtk.BaseWidget(t.avatar.Root).SetVisible(!t.pic.Visible())
}
