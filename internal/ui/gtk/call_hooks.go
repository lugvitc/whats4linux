package gtkui

// Voice call registrations (plan M6 Appendix A) and the per-UI call
// controller: it follows EventCall, decides what the overlay shows (an
// ended call stays for callEndedHold), rings for an incoming call, keeps
// the desktop notification in step, and runs Answer/Reject/Hang up off
// the main thread. Logout and shutdown silence everything.

import (
	"errors"
	"log"
	"reflect"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	callEndedHold   = 2 * time.Second  // "Ended" stays this long
	callRingMax     = 90 * time.Second // the ringtone never outlives this
	headerVideoCall = "video-call"
	headerVoiceChat = "voice-chat"
)

func init() { registerCallExtensions() }

// registerCallExtensions registers every call extension (init; tests
// call it after isolateExtensions).
func registerCallExtensions() {
	registerHeaderAction(HeaderAction{
		ID: headerCall, Order: 10, Icon: iconChatPhone, Tooltip: "Voice call",
		Visible:  func(h *Host, chat model.Chat) bool { return callHeaderVisible(h, chat) && !callGroupChat(chat) },
		Activate: placeCall,
	})
	registerHeaderAction(HeaderAction{ // in its place in a group
		ID: headerVoiceChat, Order: 10, Icon: iconVoiceChat, Tooltip: "Voice chat",
		Visible:  func(h *Host, chat model.Chat) bool { return callHeaderVisible(h, chat) && callGroupChat(chat) },
		Activate: startVoiceChat,
	})
	registerHeaderAction(HeaderAction{
		ID: headerVideoCall, Order: 11, Icon: callVideoIcon, Tooltip: "Video call",
		Visible:  func(h *Host, chat model.Chat) bool { return callHeaderVisible(h, chat) && callVideoService(h) != nil },
		Activate: placeVideoCall,
	})
	registerSidebarTab(SidebarTabSpec{ID: callsTabID, Label: "Calls", Order: 5, SearchPlaceholder: "Search name, number or @username",
		New: newCallsTab})
	registerEventHandler(model.EventChatFolders, "calls-favorites", func(h *Host, _ model.Event) {
		if t := visibleCalls(h); t != nil {
			t.refresh()
		}
	})
	registerSidebarFooter(SidebarFooterSpec{ID: "call-overlay", New: newCallOverlay})
	// Events never create a controller: the overlay and the startup hook
	// do, and a closed window's controller must stay gone.
	registerEventHandler(model.EventCall, "call-overlay", func(h *Host, ev model.Event) {
		if ctl := callCtls[h]; ctl != nil && ev.Call != nil {
			ctl.apply(*ev.Call)
			if t := visibleCalls(h); t != nil {
				t.loadLog()
			}
		}
	})
	registerEventHandler(model.EventCall, "call-notify", func(h *Host, ev model.Event) {
		if ctl := callCtls[h]; ctl != nil && ev.Call != nil {
			ctl.updateNotification(*ev.Call)
		}
	})
	// It also stands for events that were too many, an EventCall among them.
	registerEventHandler(model.EventChatListRefresh, "call-state", func(h *Host, _ model.Event) {
		if ctl := callCtls[h]; ctl != nil {
			ctl.catchUp()
		}
	})
	registerMissedCalls()
	registerCallWaiting()
	registerCallStatus()
	registerEventHandler(model.EventCallNotice, "call-notice", func(h *Host, ev model.Event) {
		if ctl := callCtls[h]; ctl != nil && ev.CallNotice != nil {
			ctl.notice(*ev.CallNotice)
		}
	})
	registerEventHandler(model.EventLoggedOut, "call-reset", func(h *Host, _ model.Event) {
		if d := groupCallStateOf(h).dialog; d != nil {
			d.close()
		}
		if ctl := callCtls[h]; ctl != nil {
			ctl.reset()
		}
	})
	registerChatBanner(ChatBannerSpec{ID: "voice-chat", Order: 5, New: newVoiceChatBar})
	registerStartup("call-state", callStartup)
	registerCallWindow()
	registerScreenshotAction("call-devices", callShotDevices)
	registerScreenshotAction("call-active", callShotActive)
	registerCallPeople()
	registerCallGestures()
	registerCallLinkExtensions()
}

// callHeaderVisible: the header's call buttons are for direct chats with
// someone else and for groups people talk in; a channel is never called,
// whatever kind its chat record has (one learnt by JID only may still say
// direct).
func callHeaderVisible(h *Host, chat model.Chat) bool {
	if callGroupChat(chat) {
		return callGroupService(h) != nil && !chat.IsParent && !chat.IsDefaultSub
	}
	return chat.Kind == model.ChatDirect && !isChannelID(chat.ID) && !callSameUser(h.SelfJID(), chat.ID)
}

// callGroupChat reports whether chat is a group.
func callGroupChat(chat model.Chat) bool {
	return chat.Kind == model.ChatGroup && strings.HasSuffix(chat.ID, "@g.us")
}

// Seams (tests replace them).
var (
	callNow          = time.Now
	callRingLoop     = loopSound
	callRingLoopFile = loopSoundFile
	// callAfter runs f once after d on the main loop; cancel (idempotent)
	// stops it if it has not run.
	callAfter = func(d time.Duration, f func()) (cancel func()) {
		fired := false
		id := coreglib.TimeoutAdd(uint(d/time.Millisecond), func() bool {
			fired = true
			f()
			return false
		})
		return func() {
			if !fired {
				fired = true
				coreglib.SourceRemove(id)
			}
		}
	}
	// callEvery runs f every d on the main loop until cancel. Whole
	// seconds use GLib's aligned timer, which wakes the process together
	// with its other timers of that kind.
	callEvery = func(d time.Duration, f func()) (cancel func()) {
		stopped := false
		tick := func() bool {
			f()
			return true
		}
		var id coreglib.SourceHandle
		if d >= time.Second && d%time.Second == 0 {
			id = coreglib.TimeoutSecondsAdd(uint(d/time.Second), tick)
		} else {
			id = coreglib.TimeoutAdd(uint(max(d/time.Millisecond, 1)), tick)
		}
		return func() {
			if !stopped {
				stopped = true
				coreglib.SourceRemove(id)
			}
		}
	}
)

// callService is the backend's call capability (nil without one).
func callService(h *Host) model.CallService {
	cs, _ := h.Backend().(model.CallService)
	return cs
}

// callVideoService is the backend's optional video and mute capability.
func callVideoService(h *Host) model.CallVideoService {
	vs, _ := h.Backend().(model.CallVideoService)
	return vs
}

// callGroupService is the backend's optional group call capability.
func callGroupService(h *Host) model.CallGroupService {
	gs, _ := h.Backend().(model.CallGroupService)
	return gs
}

// callCtl is one UI's call state. It outlives logouts (the overlay keeps
// its pointer), so it is kept here rather than in Host.Ext, which a
// logout drops. Main thread only.
type callCtl struct {
	h       *Host
	overlay *callOverlay

	call  model.Call // the backend's latest state
	shown model.Call // what the overlay shows (an ended call is held)
	seq   uint64     // bumps per applied state: a stale CurrentCall read is dropped
	gen   uint64     // bumps on logout/shutdown: in-flight results are dropped
	down  bool       // the app shut down

	busy       bool   // Answer/Reject/Hang up in flight
	busyID     string // ... for this call
	busySecond bool   // ... which waited beside another: it is not over with that one
	secondID   string // the last call that waited beside another
	freshID    string // the last call that took another one's place on the card
	// secondAt and freshAt: since when their buttons are there (noteFresh).
	secondAt time.Time
	freshAt  time.Time
	handled  string // the ringing call answered or rejected (no ring, no notification until its state moves on)
	muteBusy bool   // SetCallMuted in flight
	muteID   string // ... for this call
	cam      callCamera
	camRuns  uint64 // numbers SetCallCamera(true) requests across calls
	pill     *callCameraPill
	cover    []notifyHandle // followCover's handlers

	// Device picks made while pendID rang: applied once it is answered
	// (nothing opens a microphone or speaker before that).
	pendID          string
	pendIn, pendOut *string
	placing         bool // PlaceCall in flight

	ringStop     func() // stops the ringtone (nil: silent)
	ringID       string // the call the ringtone is for
	ringSound    soundKind
	ringPath     string
	ringCap      func() // cancels the ring safety cap
	ringOver     string // the call whose ring hit callRingMax
	hold         func() // cancels the ended hold
	heldID       string
	notified     string            // the call with a shown notification
	notifiedEnds string            // ... and its callNotice.Ends
	notices      map[string]func() // calls elsewhere with a shown notification; cancels its end (call_notice.go)
	voice        callVoiceJoin     // others' voice chats (call_voice_join.go)
	reasonFor    string            // the call whose end was explained (sayEndReason)
	pausedFor    string            // the call that paused media playback
	win          *callWindow       // the call's own window (nil: not open)
	pics         callPictures
	activeID     string
	activeAt     time.Time // when activeID became active (UI clock)

	missed   map[string]callMissedNote // by chat: the shown notifications about missed calls (call_missed.go)
	missedID string                    // the last missed call

	screen     callScreen      // our shared screen (call_screen.go)
	screenPill *callCameraPill // says so over a page that covers the card

	camWish bool          // our camera goes on in the call of a link being joined (call_links.go)
	guests  callGuestNews // who waits to be let in (call_guests.go)
}

var callCtls = map[*Host]*callCtl{}

// callCtlOf returns h's call controller, creating it on first use.
func callCtlOf(h *Host) *callCtl {
	ctl := callCtls[h]
	if ctl == nil {
		ctl = &callCtl{h: h, call: model.Call{State: model.CallStateIdle}, shown: model.Call{State: model.CallStateIdle}}
		callCtls[h] = ctl
	}
	return ctl
}

// apply takes the backend's call state c.
func (ctl *callCtl) apply(c model.Call) {
	if ctl.down {
		return
	}
	ctl.seq++
	ctl.dropNotice(c.ID) // it rings here after all
	ctl.noteFresh(c)
	if c.ID != ctl.call.ID {
		if !ctl.busySecond {
			ctl.busy, ctl.busyID = false, ""
		}
		ctl.muteBusy, ctl.muteID = false, ""
	}
	if ctl.pendID != "" && ctl.pendID != c.ID {
		ctl.clearPending()
	}
	ctl.call = c
	ctl.cam = ctl.cam.track(c)
	ctl.followScreen(c)
	if ctl.pendID == c.ID && !callInProgress(c) {
		ctl.clearPending() // ended before the picks were used
	}
	switch {
	case c.State == model.CallStateEnded:
		ctl.sayEndReason(c)
		if ctl.heldID != c.ID || ctl.hold == nil {
			ctl.cancelHold()
			ctl.heldID = c.ID
			ctl.hold = callAfter(callEndedHold, ctl.endHold)
		}
		ctl.shown = c
	case !callVisible(c):
		if ctl.hold == nil || c.ID != "" && c.ID != ctl.heldID {
			ctl.cancelHold()
			ctl.shown = c
		}
	default:
		ctl.cancelHold()
		ctl.shown = c
	}
	ctl.forgetEnded(c)
	if callInProgress(c) && ctl.pausedFor != c.ID {
		ctl.pausedFor = c.ID
		pauseActivePlayback() // a call silences voice notes and videos
	}
	if c.State == model.CallStateActive && ctl.activeID != c.ID {
		ctl.activeID, ctl.activeAt = c.ID, callNow()
	}
	if !callInProgress(c) && ctl.muteBusy {
		ctl.muteBusy, ctl.muteID = false, ""
	}
	ctl.maybeApplyPending()
	ctl.updateRing()
	ctl.render()
}

// forgetEnded drops what belongs to a call that is over: a voice chat can ring
// here or be joined again, and has the same ID then.
func (ctl *callCtl) forgetEnded(c model.Call) {
	if callInProgress(c) {
		ctl.reasonFor = ""
		return
	}
	for _, id := range []*string{&ctl.handled, &ctl.ringOver, &ctl.activeID, &ctl.pausedFor} {
		if *id == c.ID {
			*id = ""
		}
	}
}

// goesOn reports whether id is the current call, and not over.
func (ctl *callCtl) goesOn(id string) bool { return ctl.call.ID == id && callInProgress(ctl.call) }

// endHold hides the held ended call.
func (ctl *callCtl) endHold() {
	ctl.hold, ctl.heldID = nil, ""
	if !callInProgress(ctl.call) {
		ctl.shown = model.Call{State: model.CallStateIdle}
	}
	ctl.render()
}

func (ctl *callCtl) cancelHold() {
	if ctl.hold != nil {
		ctl.hold()
	}
	ctl.hold, ctl.heldID = nil, ""
}

// render shows ctl.shown in the overlay.
func (ctl *callCtl) render() {
	ctl.updateWindow() // first: the card has no pictures while the window has them
	if ctl.overlay != nil {
		ctl.overlay.apply(ctl.shown)
		ctl.updatePill()
	}
	ctl.renderVoice()
}

// updateRing starts or stops the ringtone for the current call, or the tone for
// one that waits beside it.
func (ctl *callCtl) updateRing() {
	c, kind := ctl.call, soundKind(soundRing)
	path := ""
	if s, ok := callSecond(c); ok && !callRinging(c) {
		c, kind = s, soundWaiting
	} else {
		kind, path = selectedSound(ctl.h, soundRing)
	}
	want := !ctl.down && callShouldRing(c, ctl.h.Prefs()) && ctl.ringOver != c.ID && !ctl.quiet(c.ID)
	if ctl.ringStop != nil && (!want || ctl.ringID != c.ID || ctl.ringSound != kind || ctl.ringPath != path) {
		ctl.stopRing()
	}
	if want && ctl.ringStop == nil {
		id := c.ID
		ctl.ringID, ctl.ringSound, ctl.ringPath = id, kind, path
		if path != "" {
			ctl.ringStop = callRingLoopFile(ctl.h, kind, path)
		} else {
			ctl.ringStop = callRingLoop(ctl.h, kind)
		}
		ctl.ringCap = callAfter(callRingMax, func() {
			ctl.ringCap = nil
			ctl.ringOver = id
			ctl.stopRing()
		})
	}
}

// quiet reports whether call id must neither ring nor notify: the user
// is answering, rejecting or joining it, or did.
func (ctl *callCtl) quiet(id string) bool {
	return ctl.busy && ctl.busyID == id || (ctl.handled == id || ctl.voice.asking == id) && id != ""
}

func (ctl *callCtl) stopRing() {
	if ctl.ringCap != nil {
		ctl.ringCap()
		ctl.ringCap = nil
	}
	if ctl.ringStop != nil {
		ctl.ringStop()
		ctl.ringStop = nil
	}
	ctl.ringID, ctl.ringSound, ctl.ringPath = "", soundRing, ""
}

// reconsider re-checks the ring and the notification (preferences or
// window focus changed).
func (ctl *callCtl) reconsider() {
	if callWindowActive(ctl.h) || !ctl.h.Prefs().CallNotifications {
		ctl.dropNotices()
		ctl.takeGuestNotice()
	}
	ctl.reconsiderMissed()
	ctl.updateRing()
	ctl.updateNotification(ctl.call)
}

// reset forgets the call (logout): silence, no notification, overlay
// hidden, in-flight results dropped.
func (ctl *callCtl) reset() {
	ctl.gen++
	ctl.seq++
	ctl.stopRing()
	ctl.cancelHold()
	ctl.withdrawNotification()
	ctl.dropNotices()
	ctl.resetMissed()
	ctl.dropGuestNews()
	ctl.camWish = false
	ctl.busy, ctl.busyID, ctl.muteBusy, ctl.muteID, ctl.placing, ctl.handled = false, "", false, "", false, ""
	ctl.busySecond, ctl.secondID, ctl.freshID = false, "", ""
	ctl.secondAt, ctl.freshAt = time.Time{}, time.Time{}
	ctl.clearPending()
	ctl.cam = callCamera{}
	ctl.forgetVoiceChats()
	ctl.resetScreen()
	ctl.call = model.Call{State: model.CallStateIdle}
	ctl.shown = ctl.call
	ctl.pausedFor, ctl.activeID, ctl.ringOver, ctl.reasonFor = "", "", "", ""
	if ctl.overlay != nil {
		ctl.overlay.reset()
	}
	ctl.render()
}

// shutdown silences everything for good (the application quits, or the
// window closed). Idempotent: the window closing and the application's
// shutdown both call it, in either order.
func (ctl *callCtl) shutdown() {
	if ctl.down {
		return
	}
	ctl.down = true // first: nothing below moves focus or starts anything
	ctl.reset()
	sounds.stopAll()
}

// close detaches the controller from its window, which is being destroyed
// (unrealize): silenced, its widgets never touched again, pruned.
func (ctl *callCtl) close() {
	ctl.shutdown()
	ctl.dropCover()
	ctl.overlay = nil
	if callCtls[ctl.h] == ctl {
		delete(callCtls, ctl.h)
	}
}

// act runs b (Answer, Reject, Hang up) off the main thread; the buttons
// are insensitive meanwhile. Answering or rejecting silences the ring at
// once.
func (ctl *callCtl) act(b callButton) {
	if ctl.down {
		return
	}
	cs := callService(ctl.h)
	if cs == nil {
		ctl.h.Toast(i18n.T("Calls aren't available"))
		return
	}
	if ctl.busy {
		return
	}
	id, gen := ctl.call.ID, ctl.gen
	second := b == callAnswerSecond || b == callRejectSecond
	if second {
		s, ok := callSecond(ctl.call)
		if !ok || callWaitingService(ctl.h) == nil {
			return
		}
		id = s.ID
	}
	if id == "" {
		return // no call is shown, and nobody means one that they do not see
	}
	ctl.busy, ctl.busyID, ctl.busySecond = true, id, second
	ctl.updateRing()
	ctl.updateNotification(ctl.call) // answered from the overlay: no notification
	ctl.render()
	op, ws := cs.HangUp, callWaitingService(ctl.h)
	var setIn, setOut *string // picks made while it rang: used from the start
	switch b {
	case callAnswer:
		op = cs.AnswerCall
		if v, ok := ctl.pending(true, id); ok {
			setIn = &v
		}
		if v, ok := ctl.pending(false, id); ok {
			setOut = &v
		}
	case callReject:
		op = cs.RejectCall
	case callAnswerSecond:
		op = ws.AnswerSecondCall
	case callRejectSecond:
		op = ws.RejectSecondCall
	}
	go func() {
		// The picks go first: while the call rings they are only stored,
		// so Answer opens exactly them (and nothing opens earlier).
		var devErr error
		if setIn != nil {
			devErr = cs.SetAudioInput(*setIn)
		}
		if setOut != nil {
			devErr = errors.Join(devErr, cs.SetAudioOutput(*setOut))
		}
		err := op(id) // another call may be the current one by now
		hostPost(ctl.h)(func() {
			if gen != ctl.gen {
				return
			}
			if ctl.busyID == id {
				ctl.busy, ctl.busyID, ctl.busySecond = false, "", false
			}
			switch {
			case b == callHangUp && errors.Is(err, model.ErrNotAllowed): // over already, as they wished
			case err != nil:
				log.Printf("call: %v", err)
				s, waits := callSecond(ctl.call)
				if ctl.call.ID == id && callInProgress(ctl.call) || waits && s.ID == id { // not for a call already gone
					ctl.h.Toast(callActionError(b, err))
				} else if b == callAnswerSecond { // or the user wonders where it went
					ctl.h.Toast(i18n.T("The other call is over"))
				}
			case second:
				ctl.handled = id
			case b == callAnswer:
				if ctl.goesOn(id) {
					ctl.handled = id
				}
				ctl.dropSent(id, setIn, setOut)
				if devErr != nil {
					log.Printf("call: audio device: %v", devErr)
					ctl.h.Toast(i18n.T("Couldn't switch the audio device"))
				}
				if o := ctl.overlay; o != nil && o.open && (setIn != nil || setOut != nil) {
					o.devices.load() // show what the backend uses now
				}
			case b == callReject:
				if ctl.goesOn(id) { // else its end was faster
					ctl.handled = id
				}
				ctl.clearPending()
			}
			ctl.maybeApplyPending()
			ctl.updateRing()
			ctl.updateNotification(ctl.call)
			ctl.render()
		})
	}()
}

// callOff hangs up the call that a dialog began which was closed as the answer
// came. The answer does not name the call: mine tells it from another one that is
// the current one by now. Main thread.
func callOff(h *Host, mine func(model.Call) bool) {
	cs := callService(h)
	if cs == nil {
		return
	}
	go func() {
		c := cs.CurrentCall()
		if !callInProgress(c) || !mine(c) {
			return
		}
		if err := cs.HangUp(c.ID); err != nil {
			log.Printf("call: call off: %v", err)
		}
	}()
}

// toggleMute mutes or unmutes the current call's microphone off the main
// thread; the backend's EventCall carries the new Muted state.
func (ctl *callCtl) toggleMute() {
	if ctl.down || ctl.busy || ctl.muteBusy || !callMuteVisible(ctl.call) {
		return
	}
	vs := callVideoService(ctl.h)
	if vs == nil {
		ctl.h.Toast(i18n.T("Calls aren't available"))
		return
	}
	id, gen := ctl.call.ID, ctl.gen
	want := !ctl.call.Muted
	ctl.muteBusy, ctl.muteID = true, id
	ctl.render()
	go func() {
		err := vs.SetCallMuted(id, want)
		hostPost(ctl.h)(func() {
			if gen != ctl.gen {
				return
			}
			ctl.finishMute(id)
			if err != nil {
				log.Printf("call: mute: %v", err)
				if ctl.call.ID == id && callInProgress(ctl.call) {
					switch {
					case errors.Is(err, model.ErrUnsupported):
						ctl.h.Toast(i18n.T("Calls aren't available"))
					case isOffline(err):
						ctl.h.Toast(i18n.T("You're offline"))
					default:
						ctl.h.Toast(i18n.T("Couldn't mute the call"))
					}
				}
			}
			ctl.render()
		})
	}()
}

// finishMute clears the mute-in-flight state only if id is still the call
// being muted, so a late result from an earlier call cannot re-enable a
// newer call's mute button.
func (ctl *callCtl) finishMute(id string) {
	if ctl.muteID == id {
		ctl.muteBusy, ctl.muteID = false, ""
	}
}

// pend records a device pick for the ringing call id (applied on answer).
func (ctl *callCtl) pend(input bool, id, callID string) {
	if ctl.pendID != callID {
		ctl.clearPending()
		ctl.pendID = callID
	}
	if input {
		ctl.pendIn = &id
	} else {
		ctl.pendOut = &id
	}
}

// pending is the device picked for the ringing call callID, if any.
func (ctl *callCtl) pending(input bool, callID string) (string, bool) {
	p := ctl.pendOut
	if input {
		p = ctl.pendIn
	}
	if callID == "" || ctl.pendID != callID || p == nil {
		return "", false
	}
	return *p, true
}

func (ctl *callCtl) clearPending() {
	ctl.pendID, ctl.pendIn, ctl.pendOut = "", nil, nil
}

// dropSent forgets the picks for call id that were sent with its Answer
// (a pick made while the answer was in flight stays pending).
func (ctl *callCtl) dropSent(id string, in, out *string) {
	if ctl.pendID != id {
		return
	}
	if in != nil && ctl.pendIn != nil && *ctl.pendIn == *in {
		ctl.pendIn = nil
	}
	if out != nil && ctl.pendOut != nil && *ctl.pendOut == *out {
		ctl.pendOut = nil
	}
	if ctl.pendIn == nil && ctl.pendOut == nil {
		ctl.clearPending()
	}
}

// maybeApplyPending switches to the picks made while the current call
// rang, once it no longer rings but runs, however it was answered (the
// notification, another route, a lagging Answer): not while one of our
// own actions on it is in flight (its result calls this again).
func (ctl *callCtl) maybeApplyPending() {
	c := ctl.call
	if ctl.pendID == "" || ctl.pendID != c.ID || callRinging(c) || !callInProgress(c) || ctl.busy && ctl.busyID == c.ID {
		return
	}
	ctl.applyPending(c.ID)
}

// applyPending switches to the devices picked while call id rang, off the
// main thread, now that it is answered (once: the picks are forgotten).
func (ctl *callCtl) applyPending(id string) {
	cs := callService(ctl.h)
	in, inOK := ctl.pending(true, id)
	out, outOK := ctl.pending(false, id)
	ctl.clearPending()
	if cs == nil || !inOK && !outOK {
		return
	}
	gen := ctl.gen
	go func() {
		var err error
		if inOK {
			err = cs.SetAudioInput(in)
		}
		if outOK {
			err = errors.Join(err, cs.SetAudioOutput(out))
		}
		hostPost(ctl.h)(func() {
			if gen != ctl.gen {
				return
			}
			if err != nil {
				log.Printf("call: audio device: %v", err)
				ctl.h.Toast(i18n.T("Couldn't switch the audio device"))
			}
			if o := ctl.overlay; o != nil && o.open {
				o.devices.load() // show what the backend uses now
			}
		})
	}()
}

// callActionError is the toast after a failed call action.
func callActionError(b callButton, err error) string {
	switch {
	case errors.Is(err, model.ErrUnsupported):
		return i18n.T("Calls aren't available")
	case isOffline(err):
		return i18n.T("You're offline")
	}
	switch b {
	case callAnswer, callAnswerSecond:
		return i18n.T("Couldn't answer the call")
	case callReject, callRejectSecond:
		return i18n.T("Couldn't decline the call")
	}
	return i18n.T("Couldn't end the call")
}

// callStartup installs the notification actions, follows preference and
// window focus changes, silences everything at shutdown, and reads the
// current call (a call may ring before the window exists).
func callStartup(h *Host) {
	ctl := callCtlOf(h)
	installCallActions(h)
	installMissedActions(h)
	h.OnPrefsChanged(func(model.Settings) { ctl.reconsider() })
	if w := h.Window(); w != nil {
		w.NotifyProperty("is-active", ctl.reconsider)
		w.NotifyProperty("visible", ctl.reconsider)
		w.ConnectUnrealize(ctl.close) // window closed
	}
	ctl.followCover()
	if app := callApp(h); app != nil {
		app.ConnectShutdown(ctl.shutdown)
	}
	ctl.catchUp()
}

// catchUp asks for the current call and has everything follow it as if an
// EventCall had come. Main thread.
func (ctl *callCtl) catchUp() {
	cs := callService(ctl.h)
	if cs == nil || ctl.down {
		return
	}
	seq, gen := ctl.seq, ctl.gen
	go func() {
		c := cs.CurrentCall()
		hostPost(ctl.h)(func() {
			if ctl.down || ctl.seq != seq || ctl.gen != gen || reflect.DeepEqual(c, ctl.call) {
				return // an event already brought newer state, or nothing is new
			}
			ctl.h.u.handle(model.Event{Type: model.EventCall, Call: &c})
		})
	}()
}
