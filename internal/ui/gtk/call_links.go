package gtkui

// Call links: https://call.whatsapp.com/voice/… and /video/…. A click on one
// opens a dialog (call_link_join.go) instead of the browser; the Calls tab
// makes new ones (call_link_new.go). A call that was joined by a link is a
// group call without a chat, so some of what the card and the history say about
// it is here. Who asks to be let into it is in call_guests.go.

import (
	"errors"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callLinkTimeout bounds each question about a link.
const callLinkTimeout = 30 * time.Second

func registerCallLinkExtensions() {
	registerEventHandler(model.EventCall, "call-waiting", func(h *Host, ev model.Event) { // after the card
		if ctl := callCtls[h]; ctl != nil && ev.Call != nil {
			ctl.takeCameraWish()
			ctl.updateGuests()
		}
	})
	registerEventHandler(model.EventLoggedOut, "call-links", func(h *Host, _ model.Event) {
		if m := callLinkStateOf(h).modal; m != nil {
			m.close()
		}
	})
}

// callLinkState has the open dialog about a link (nil: none).
type callLinkState struct{ modal *pollModal }

func callLinkStateOf(h *Host) *callLinkState {
	return hostExt(h, "call.links", func() *callLinkState { return &callLinkState{} })
}

// callLinkService is the backend's optional call link capability.
func callLinkService(h *Host) model.CallLinkService {
	ls, _ := h.Backend().(model.CallLinkService)
	return ls
}

// callByLink reports whether we joined c by a link.
func callByLink(c model.Call) bool { return c.Group != nil && c.Group.Link }

// callLinkName names a call that we joined by a link after whoever made it.
// Nobody else is counted: who is in it changes, and the creator may not be.
func callLinkName(c model.Call, chatName string) string {
	c.Group = nil
	_, number := callPhoneDigits(c.PeerJID)
	if strings.TrimSpace(chatName) == "" && strings.TrimSpace(c.Name) == "" && !number {
		return i18n.T("Call link")
	}
	return callDisplayName(c, chatName)
}

// callPeopleUnknown reports whether we do not know yet who is in c: WhatsApp
// says so only once we were let in.
func callPeopleUnknown(c model.Call) bool {
	return callByLink(c) && c.State != model.CallStateActive && len(c.Group.People) == 0
}

// callKnownGroup is c's group part, nil while callPeopleUnknown: whoever is in
// the call when we get to know it did not just join.
func callKnownGroup(c model.Call) *model.CallGroup {
	if callPeopleUnknown(c) {
		return nil
	}
	return c.Group
}

// callGuestName names somebody without an account. The name is theirs to choose,
// so it never stands alone.
func callGuestName(p model.CallPerson) string {
	if name := strings.TrimSpace(p.Name); name != "" {
		return i18n.Tf("%s (guest)", name)
	}
	return i18n.T("Guest")
}

// callNameCut is where a name without enough room is cut: not where it says that
// somebody is a guest.
func callNameCut(p model.CallPerson) pango.EllipsizeMode {
	if p.Guest {
		return pango.EllipsizeMiddle
	}
	return pango.EllipsizeEnd
}

// callLinkPeer reports whether a call in the history is one by a link. It has
// no chat, and nobody to call back.
func callLinkPeer(jid string) bool { return strings.HasSuffix(jid, "@call") }

// callLinkProblem says why something with a link did not work; other is for
// reasons that we do not know.
func callLinkProblem(err error, other string) string {
	switch {
	case errors.Is(err, model.ErrCallLinkInvalid):
		return i18n.T("This call link doesn't work any more. Ask for a new one.")
	case errors.Is(err, model.ErrCallLinkOver):
		return i18n.T("The call is over, or its link doesn't work any more.")
	case errors.Is(err, model.ErrCallFull):
		return i18n.T("This call is full")
	case errors.Is(err, model.ErrCallLinkRefused):
		return i18n.T("WhatsApp refused this. Try again later, or use your phone.")
	case errors.Is(err, model.ErrNotAllowed):
		return i18n.T("A call is already in progress")
	case errors.Is(err, model.ErrUnsupported):
		return i18n.T("Calls aren't available")
	case isOffline(err):
		return i18n.T("You're offline")
	}
	return other
}

// openCallLink opens the dialog of a call link. It reports whether url is one
// that can be followed here; WhatsApp hears of it only now.
func openCallLink(h *Host, url string) bool {
	if callLinkService(h) == nil {
		return false
	}
	if _, err := model.ParseCallLink(url); err != nil {
		return false
	}
	showCallLinkDialog(h, url)
	return true
}

// callCanStart reports whether a call can begin now, and tells the user if not.
func callCanStart(h *Host) bool {
	if ctl := callCtlOf(h); ctl.placing || callInProgress(ctl.call) {
		h.Toast(i18n.T("A call is already in progress"))
		return false
	}
	return true
}

// wishCamera turns our camera on in the call of a link that was just joined:
// the user asked for it in the dialog. The call may not be here yet.
func (ctl *callCtl) wishCamera() {
	ctl.camWish = true
	if callInProgress(ctl.call) {
		ctl.takeCameraWish()
	}
}

// takeCameraWish fulfils the wish in the call it was meant for, once. Anything
// else ends it: no later call may start with the camera on.
func (ctl *callCtl) takeCameraWish() {
	wish := ctl.camWish
	ctl.camWish = false
	if wish && callByLink(ctl.call) && callInProgress(ctl.call) {
		ctl.cameraOn()
	}
}
