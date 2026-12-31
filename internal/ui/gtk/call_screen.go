package gtkui

// call_screen.go: sharing our screen in a call, and who else shares theirs.
// Only a click on the button starts it, and every time the user is asked what
// the others may see: by the system or, where that asks nobody, by us. While it
// is on the card says so, and so does a note above any page that covers it.

import (
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

const callScreenID = "share-screen"

// iconScreen is a screen with an arrow out of it (Material screen_share).
var iconScreen = iconDef{24, "M20 18c1.1 0 1.99-.9 1.99-2L22 6c0-1.11-.9-2-2-2H4c-1.11 0-2 .89-2 2v10c0 1.1.89 2 2 2H0v2h24v-2h-4zm-7-3.53v-2.19c-2.78 0-4.61.85-6 2.72.56-2.67 2.11-5.33 6-5.87V7l4 3.73-4 3.74z"}

func init() { registerCallScreen() }

// registerCallScreen registers the button and the lines (init; tests call it
// after isolateExtensions).
func registerCallScreen() {
	registerCallAction(CallAction{
		ID: callScreenID, Order: 40, Icon: iconScreen, Label: "Share screen", OnLabel: "Stop sharing your screen",
		Visible:  func(h *Host, c model.Call) bool { return c.Sharing || callCanShare(h, c) },
		On:       func(h *Host, c model.Call) bool { return callCtlOf(h).sharesScreen(c) },
		Activate: func(h *Host, _ model.Call, _ *gtk.Button) { callCtlOf(h).toggleScreen() },
	})
	registerCallLine(CallLine{ID: callScreenID, Order: 10, Text: callScreenText})
	registerCallLine(CallLine{ID: "their-screens", Order: 11, Text: func(h *Host, c model.Call) (string, bool) {
		return callTheirScreens(c, callChatName(h, c)), false
	}})
}

// callScreenService is the backend's optional screen sharing capability.
func callScreenService(h *Host) model.CallScreenService {
	ss, _ := h.Backend().(model.CallScreenService)
	return ss
}

// callCanShare reports whether our screen can be shared in c. A group voice
// call never has pictures.
func callCanShare(h *Host, c model.Call) bool {
	if callScreenService(h) == nil || c.State != model.CallStateActive || c.Group != nil && !c.Video {
		return false
	}
	ws, ok := h.Backend().(model.CallWholeScreenService)
	return !ok || ws.CanShareScreen()
}

// callScreen is what the UI knows about our shared screen in one call beyond
// the backend's model.Call.
type callScreen struct {
	id      string         // the call
	on      bool           // its Sharing, when last seen
	runs    uint64         // requests to share so far
	run     uint64         // the one whose result counts (0: none)
	done    bool           // it worked; the event that says so may still be on its way
	stopped bool           // the user stopped it here
	clicked time.Time      // the last click on the button
	ask     *confirmDialog // our own question whether to share (nil: not open)
}

// followScreen takes the backend's new state c of the call.
func (ctl *callCtl) followScreen(c model.Call) {
	s := &ctl.screen
	if c.ID != s.id || !callInProgress(c) {
		ctl.resetScreen()
		s.id = c.ID
	}
	if s.on && !c.Sharing && !s.stopped && s.run == 0 {
		ctl.h.Toast(i18n.T("Your screen is no longer shared"))
	}
	s.on = c.Sharing
	if s.done {
		s.run, s.done = 0, false
	}
}

// resetScreen forgets the call's shared screen and closes our question.
func (ctl *callCtl) resetScreen() {
	ask := ctl.screen.ask
	ctl.screen = callScreen{}
	if ask != nil && !ctl.down {
		ask.close(false)
	}
}

// sharesScreen reports whether our screen is shared in c or about to be: the
// button then stops it.
func (ctl *callCtl) sharesScreen(c model.Call) bool {
	return c.Sharing || ctl.screen.run != 0 && ctl.screen.id == c.ID
}

// toggleScreen is a click on the button.
func (ctl *callCtl) toggleScreen() {
	now := callNow()
	if d := now.Sub(ctl.screen.clicked); d >= 0 && d < callDoubleClick {
		return
	}
	ctl.screen.clicked = now
	switch {
	case ctl.sharesScreen(ctl.call): // stopping works at any time
		ctl.stopScreen()
	case !ctl.down && !ctl.busy && callCanShare(ctl.h, ctl.call):
		ctl.startScreen(func() error { return callScreenService(ctl.h).SetCallScreen(true) })
	}
}

// startScreen shares our screen with share, which returns once the others see
// it: that takes as long as the user looks for what to show.
func (ctl *callCtl) startScreen(share func() error) {
	s := &ctl.screen
	s.runs++
	s.run, s.done, s.stopped = s.runs, false, false
	id, gen, run := s.id, ctl.gen, s.run
	ctl.render()
	go func() {
		err := share()
		hostPost(ctl.h)(func() {
			if gen != ctl.gen || s.id != id || s.run != run {
				return // another call, or stopped meanwhile
			}
			if err == nil && !ctl.call.Sharing {
				s.done = true
				return
			}
			s.run = 0
			if err != nil {
				ctl.screenFailed(err)
			}
			ctl.render()
		})
	}()
}

// screenFailed says why our screen is not shared, if that is news to the user.
func (ctl *callCtl) screenFailed(err error) {
	switch {
	case errors.Is(err, model.ErrScreenCancelled):
	case errors.Is(err, model.ErrAskForScreen):
		ctl.askForScreen()
	case errors.Is(err, model.ErrScreenPlugin):
		ctl.h.Toast(i18n.T("To share your screen, install the PipeWire plugin for GStreamer"))
	case errors.Is(err, model.ErrUnsupported):
		ctl.h.Toast(i18n.T("Your screen can't be shared on this system"))
	case isOffline(err):
		ctl.h.Toast(i18n.T("You're offline"))
	case errors.Is(err, model.ErrNotAllowed) && !ctl.call.Video:
		ctl.h.Toast(i18n.T("They didn't switch to video"))
	default:
		log.Printf("call: share the screen: %v", err)
		ctl.h.Toast(i18n.T("Couldn't share your screen"))
	}
}

// askForScreen is the question of a system that asks nobody itself.
func (ctl *callCtl) askForScreen() {
	ws, ok := ctl.h.Backend().(model.CallWholeScreenService)
	if !ok {
		return
	}
	id := ctl.screen.id
	showConfirm(ctl.h, confirmSpec{
		Title:       i18n.T("Share your whole screen?"),
		Body:        i18n.T("Others in the call will see everything on it, also notifications, until you stop sharing."),
		Confirm:     i18n.T("Share screen"),
		Danger:      true,
		SafeDefault: true,
	}, func(yes, _ bool) {
		ctl.screen.ask = nil
		if yes && !ctl.down && ctl.screen.id == id && callCanShare(ctl.h, ctl.call) {
			ctl.startScreen(ws.ShareWholeScreen)
		}
	})
	ctl.screen.ask = hubOf(ctl.h).confirm
}

// stopScreen stops sharing, or calls off its start. It never waits for the
// start, whose result no longer counts. The card goes on saying that the screen
// is shared until the backend says that it is not.
func (ctl *callCtl) stopScreen() {
	ss := callScreenService(ctl.h)
	if ss == nil || ctl.down {
		return
	}
	s := &ctl.screen
	s.run, s.done, s.stopped = 0, false, true
	id, gen := s.id, ctl.gen
	ctl.render()
	go func() {
		err := ss.SetCallScreen(false)
		hostPost(ctl.h)(func() {
			if err == nil || gen != ctl.gen || s.id != id || !callInProgress(ctl.call) {
				return
			}
			log.Printf("call: stop sharing the screen: %v", err)
			ctl.h.Toast(i18n.T("Couldn't stop sharing your screen"))
		})
	}()
}

// callScreenText is the card's line about our own screen.
func callScreenText(h *Host, c model.Call) (text string, warn bool) {
	switch {
	case c.Sharing:
		return i18n.T("Others in the call can see your screen"), true
	case callCtlOf(h).sharesScreen(c):
		return i18n.T("Starting to share your screen…"), false
	}
	return "", false
}

// callTheirScreens is the card's line about who else shares; chatName is the
// name of c's chat.
func callTheirScreens(c model.Call, chatName string) string {
	if c.Group == nil {
		if !c.PeerSharing {
			return ""
		}
		return i18n.Tf("%s shares their screen", callDisplayName(c, chatName))
	}
	first, others := "", 0
	for _, p := range c.Group.People {
		switch {
		case !p.Sharing:
		case first == "":
			first = callPersonName(p)
		default:
			others++
		}
	}
	switch {
	case first == "":
		return ""
	case others == 0:
		return i18n.Tf("%s shares their screen", first)
	}
	return i18n.Tf("%s share their screens", fmt.Sprintf(i18n.N("%s and %d other", "%s and %d others", others), first, others))
}

// keepScreenButton: the row of small buttons gives way in a low window, but not
// while it has the one that stops sharing, unless the user looks at the devices.
func (o *callOverlay) keepScreenButton() {
	height := -1
	if o.call.Sharing && !o.open {
		_, height, _, _ = o.extras.actions.Measure(gtk.OrientationVertical, -1)
	}
	gtk.BaseWidget(o.extras.actions.Parent()).SetSizeRequest(-1, height)
}

// addScreenPill installs the note that stands in for the card while a page
// covers it.
func (ctl *callCtl) addScreenPill() {
	ctl.screenPill = newCallPill(iconScreen, i18n.T("Stop sharing"), i18n.T("Stop sharing your screen"), ctl.stopScreen)
	ctl.h.u.surface.AddOverlay(ctl.screenPill.root)
}

// updateScreenPill shows the note when it is needed.
func (ctl *callCtl) updateScreenPill() {
	if ctl.screenPill == nil || ctl.overlay == nil {
		return
	}
	show := ctl.shown.Sharing && pageCovers(ctl.h, ctl.overlay.root)
	if show {
		text, _ := callScreenText(ctl.h, ctl.shown)
		ctl.screenPill.text.SetText(text)
		ctl.screenPill.root.SetCanFocus(true) // see updatePill
	}
	ctl.screenPill.root.SetVisible(show)
}
