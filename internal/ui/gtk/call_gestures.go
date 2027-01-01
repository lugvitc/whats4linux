package gtkui

// Gestures in a call: emoji reactions, which float above the call card for a
// moment (call_floats.go), and the raised hand, which marks a person until they
// lower it.

import (
	"fmt"
	"log"
	"slices"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	callHandEmoji   = "✋"
	callGestureKey  = "call.gestures"
	callActionReact = "react"
	callActionHand  = "raise-hand"
)

var iconCallHand = iconDef{24, "M23 5.5V20c0 2.2-1.8 4-4 4h-7.3c-1.08 0-2.1-.43-2.85-1.19L1 14.83s1.26-1.23 1.3-1.25c.22-.19.49-.29.79-.29.22 0 .42.06.6.16.04.01 4.31 2.46 4.31 2.46V4c0-.83.67-1.5 1.5-1.5S11 3.17 11 4v7h1V1.5c0-.83.67-1.5 1.5-1.5S15 .67 15 1.5V11h1V2.5c0-.83.67-1.5 1.5-1.5s1.5.67 1.5 1.5V11h1V5.5c0-.83.67-1.5 1.5-1.5s1.5.67 1.5 1.5z"}

// callGestures is one UI's state of them. Main thread only.
type callGestures struct {
	picker  *reactionPicker
	raising bool // RaiseCallHand in flight
	hands   callHands
}

func callGesturesOf(h *Host) *callGestures {
	return hostExt(h, callGestureKey, func() *callGestures { return &callGestures{} })
}

func callGestureService(h *Host) model.CallGestureService {
	gs, _ := h.Backend().(model.CallGestureService)
	return gs
}

func registerCallGestures() {
	registerCallAction(CallAction{ID: callActionReact, Order: 20, Icon: iconReactFace, Label: "Send a reaction",
		Visible: func(h *Host, c model.Call) bool {
			return callGestureService(h) != nil && c.State == model.CallStateActive
		},
		Activate: openCallReactions})
	registerCallAction(CallAction{ID: callActionHand, Order: 30, Icon: iconCallHand, Label: "Raise hand", OnLabel: "Lower hand",
		// WhatsApp has it among several people only.
		Visible: func(h *Host, c model.Call) bool {
			return callGestureService(h) != nil && c.State == model.CallStateActive && c.Group != nil
		},
		On:       func(_ *Host, c model.Call) bool { return c.HandRaised },
		Activate: func(h *Host, c model.Call, _ *gtk.Button) { raiseCallHand(h, c) }})
	registerEventHandler(model.EventCallReaction, callGestureKey, func(h *Host, ev model.Event) {
		if ev.CallReaction != nil {
			showCallReaction(h, *ev.CallReaction)
		}
	})
	registerEventHandler(model.EventCall, callGestureKey, func(h *Host, ev model.Event) {
		switch {
		case ev.Call == nil:
		case ev.Call.State == model.CallStateActive:
			if callGesturesOf(h).hands.call != ev.Call.ID {
				dropCallGestures(h)
			}
			showRaisedHands(h, *ev.Call)
		default:
			dropCallGestures(h)
		}
	})
	registerEventHandler(model.EventLoggedOut, callGestureKey, func(h *Host, _ model.Event) { dropCallGestures(h) })
}

// dropCallGestures takes away what belongs to a call that is over.
func dropCallGestures(h *Host) {
	st := callGesturesOf(h)
	st.hands = callHands{}
	if p := st.picker; p != nil {
		p.detach()
		p.focus.drop()
	}
	if ctl := callCtls[h]; ctl != nil && ctl.overlay != nil {
		ctl.overlay.floats.clear()
	}
}

// openCallReactions opens the reactions' quick bar at the button, or closes it.
func openCallReactions(h *Host, _ model.Call, at *gtk.Button) {
	st := callGesturesOf(h)
	if st.picker == nil {
		st.picker = newReactionPicker(h)
		st.picker.pick = func(seq string) { sendCallReaction(h, seq) }
	}
	if st.picker.isOpen() {
		st.picker.close()
		return
	}
	st.picker.open(at, "", model.Message{})
}

// sendCallReaction sends an emoji off the main thread. Ours shows at once: the
// backend only tells of the others'.
func sendCallReaction(h *Host, emoji string) {
	gs, ctl := callGestureService(h), callCtls[h]
	if gs == nil || ctl == nil || ctl.call.State != model.CallStateActive {
		return
	}
	if ctl.overlay != nil {
		ctl.overlay.floats.react("", i18n.T("You"), emoji)
	}
	callGesture(ctl, ctl.call.ID, i18n.T("Couldn't send reaction"), func(id string) error { return gs.SendCallReaction(id, emoji) }, nil)
}

// raiseCallHand raises our hand, or lowers it; the button follows with the next
// state of the call.
func raiseCallHand(h *Host, c model.Call) {
	gs, ctl, st := callGestureService(h), callCtls[h], callGesturesOf(h)
	if gs == nil || ctl == nil || st.raising {
		return
	}
	st.raising = true
	failed := i18n.T("Couldn't raise your hand")
	if c.HandRaised {
		failed = i18n.T("Couldn't lower your hand")
	}
	callGesture(ctl, c.ID, failed, func(id string) error { return gs.RaiseCallHand(id, !c.HandRaised) }, func() { st.raising = false })
}

// callGesture runs do for the call id off the main thread and then done on it. An
// error becomes the toast failed while that call goes on.
func callGesture(ctl *callCtl, id, failed string, do func(id string) error, done func()) {
	gen := ctl.gen
	go func() {
		err := do(id)
		hostPost(ctl.h)(func() {
			if done != nil {
				done()
			}
			if err == nil {
				return
			}
			log.Printf("call: gesture: %v", err)
			if gen != ctl.gen || ctl.call.ID != id || !callInProgress(ctl.call) {
				return
			}
			if isOffline(err) {
				failed = i18n.T("You're offline")
			}
			ctl.h.Toast(failed)
		})
	}()
}

// showCallReaction floats what somebody else sent above the card.
func showCallReaction(h *Host, r model.CallReaction) {
	ctl := callCtls[h]
	if ctl == nil || ctl.overlay == nil || r.CallID != ctl.call.ID || ctl.call.State != model.CallStateActive || r.Emoji == "" {
		return
	}
	name := r.Name
	if g := ctl.call.Group; name == "" && g == nil {
		name = ctl.overlay.name.Text()
	} else if name == "" {
		if i := slices.IndexFunc(g.People, func(p model.CallPerson) bool { return p.ID == r.PersonID }); i >= 0 {
			name = callPersonName(g.People[i])
		}
	}
	if name == "" {
		name = i18n.T("Someone")
	}
	ctl.overlay.floats.react("from "+r.PersonID, name, r.Emoji)
}

// callHands knows whose hand is up, to say once who raised theirs. The mark
// beside the name stays.
type callHands struct {
	call string
	up   []string // CallPerson.IDs
}

// news is who raised their hand since the last state of the call.
func (s *callHands) news(c model.Call) []model.CallPerson {
	if s.call != c.ID {
		*s = callHands{call: c.ID}
	}
	was := s.up
	s.up = nil
	var out []model.CallPerson
	for _, p := range callPeopleSorted(c.Group) {
		if !p.HandRaised || p.State != model.CallPersonJoined {
			continue
		}
		s.up = append(s.up, p.ID)
		if !slices.Contains(was, p.ID) {
			out = append(out, p)
		}
	}
	return out
}

// showRaisedHands floats who raised their hand above the card, like a reaction:
// a small window has no room for one more line.
func showRaisedHands(h *Host, c model.Call) {
	news := callGesturesOf(h).hands.news(c)
	ctl := callCtls[h]
	if len(news) == 0 || ctl == nil || ctl.overlay == nil {
		return
	}
	who, names := "hand", []string{}
	for _, p := range news {
		who, names = who+" "+p.ID, append(names, callPersonName(p))
	}
	text := fmt.Sprintf(i18n.N("%s raised their hand", "%s raised their hands", len(names)), callNameAndOthers(names))
	if ctl.overlay.floats.add(who, text, callHandEmoji) {
		callA11yAnnounce(ctl.overlay.root, text)
	}
}

// callNameAndOthers is "Ana", or "Ana and 2 others".
func callNameAndOthers(names []string) string {
	n := len(names) - 1
	if n < 1 {
		return names[0]
	}
	return fmt.Sprintf(i18n.N("%s and %d other", "%s and %d others", n), names[0], n)
}

// callHandMark stands before the name of somebody with a raised hand.
func callHandMark(p model.CallPerson) string {
	if p.HandRaised {
		return callHandEmoji + " "
	}
	return ""
}

// newCallHand is the mark in the list of people.
func newCallHand() *gtk.Label {
	l := gtk.NewLabel(callHandEmoji)
	l.AddCSSClass("call-hand")
	l.SetTooltipText(i18n.T("Raised hand"))
	setAccessibleLabel(l, i18n.T("Raised hand"))
	l.SetVisible(false)
	return l
}

// newCallTileHand is the mark in a corner of somebody's picture.
func newCallTileHand(tile *gtk.Overlay) *gtk.Label {
	l := newCallHand()
	l.AddCSSClass("call-tile-hand")
	l.SetHAlign(gtk.AlignStart)
	l.SetVAlign(gtk.AlignStart)
	tile.AddOverlay(l)
	return l
}
