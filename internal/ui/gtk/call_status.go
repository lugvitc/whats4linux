package gtkui

// How the call is going, on the call card: a line when we receive the others
// badly, an icon beside whoever is muted, and a ring around whoever speaks, also
// in the call's own window.

import (
	"slices"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callVoicePoll is how often the card asks who speaks.
const callVoicePoll = 200 * time.Millisecond

func registerCallStatus() {
	registerCallLine(CallLine{ID: "quality", Order: 10, Text: func(_ *Host, c model.Call) (string, bool) { return callQualityText(c), true }})
	registerCallLine(CallLine{ID: "hold", Order: 11, Text: func(h *Host, c model.Call) (string, bool) {
		if !c.PeerOnHold || c.State != model.CallStateActive {
			return "", false
		}
		return i18n.Tf("%s is on hold", callDisplayName(c, callChatName(h, c))), false
	}})
}

// callQualityText says what is wrong with what we receive, "" for nothing.
func callQualityText(c model.Call) string {
	if c.State != model.CallStateActive {
		return ""
	}
	switch c.Quality {
	case model.CallQualityReconnecting:
		return i18n.T("Reconnecting…")
	case model.CallQualityWeak:
		return i18n.T("Weak connection")
	case model.CallQualitySilent:
		if c.Group == nil {
			return i18n.T("No sound arrives from the other side")
		}
		return i18n.T("No sound arrives from the others")
	}
	return ""
}

// callSpeaker is the part of model.CallPeopleService that says who speaks.
type callSpeaker interface{ CallSpeaking() []string }

func callSpeakerOf(h *Host) callSpeaker {
	s, _ := h.Backend().(callSpeaker)
	return s
}

// callVoice shows the voice of one person: a ring on their avatar or tile while
// they speak, or an icon when they are muted.
type callVoice struct {
	id   string
	ring *gtk.Widget
	icon *gtk.DrawingArea // to be placed by the owner
}

func newCallVoice(ring gtk.Widgetter) *callVoice {
	v := &callVoice{ring: gtk.BaseWidget(ring), icon: newIcon(iconMicOff, 14, "call-muted")}
	v.ring.AddCSSClass("call-voice")
	v.icon.SetObjectProperty("accessible-role", gtk.AccessibleRoleImg)
	v.icon.SetCanTarget(true) // for the tooltip
	v.icon.SetTooltipText(i18n.T("Their microphone is off"))
	setAccessibleLabel(v.icon, i18n.T("Their microphone is off"))
	v.icon.SetVisible(false)
	return v
}

// newTileVoice is newCallVoice for a tile, which gets the icon in a corner.
func newTileVoice(tile *gtk.Overlay) *callVoice {
	v := newCallVoice(tile)
	v.icon.AddCSSClass("call-tile-muted")
	v.icon.SetHAlign(gtk.AlignEnd)
	v.icon.SetVAlign(gtk.AlignStart)
	tile.AddOverlay(v.icon)
	return v
}

func (v *callVoice) bind(p model.CallPerson) {
	v.id = p.ID
	v.icon.SetVisible(p.Muted && p.State == model.CallPersonJoined)
}

func (v *callVoice) speaks(on bool) { setClass(v.ring, "speaking", on && !v.icon.Visible()) }

// markSpeaking rings those of ids who are shown.
func (p *callPeople) markSpeaking(ids []string) {
	p.speaking = ids
	for _, t := range p.tiles {
		t.voice.speaks(slices.Contains(ids, t.voice.id))
	}
	for _, r := range p.rows {
		r.voice.speaks(slices.Contains(ids, r.voice.id))
	}
}

// callVoices follows who speaks for one card and the window of its call, while
// either can be seen. Main thread only.
type callVoices struct {
	o        *callOverlay
	card     *callVoice // the card's own avatar and name: the other side, or a group
	stopPoll func()     // nil: nobody asks
	speaking []string
}

func newCallVoices(o *callOverlay) *callVoices {
	return &callVoices{o: o, card: newCallVoice(o.avatar.Root)}
}

// nameRow is the card's name with the icon of a muted other side.
func (s *callVoices) nameRow(name *gtk.Label) gtk.Widgetter {
	row := gtk.NewBox(gtk.OrientationHorizontal, 4)
	row.Append(name)
	row.Append(s.card.icon)
	return row
}

// apply shows the card's call.
func (s *callVoices) apply() {
	c := s.o.call
	if c.ID != s.card.id {
		s.show(nil) // that was another call
	}
	s.card.id = c.ID
	s.card.icon.SetVisible(c.PeerMuted && c.Group == nil && c.State == model.CallStateActive)
	s.show(s.speaking)
	s.update()
}

// seen reports whether the user can see who speaks: on the card or in the
// call's own window.
func (s *callVoices) seen() bool {
	o := s.o
	if w := o.ctl.win; w != nil && w.seen() {
		return true
	}
	return o.root.Mapped() && !pageCovers(o.h, o.root) && !windowSuspended(o.h)
}

// update asks who speaks while that shows.
func (s *callVoices) update() {
	o := s.o
	if o.call.State != model.CallStateActive || callSpeakerOf(o.h) == nil || !s.seen() {
		s.stop()
		return
	}
	if s.stopPoll == nil {
		s.stopPoll = callEvery(callVoicePoll, s.poll)
	}
}

func (s *callVoices) poll() {
	if ids := callSpeakerOf(s.o.h).CallSpeaking(); !slices.Equal(ids, s.speaking) {
		s.show(ids)
	}
}

func (s *callVoices) show(ids []string) {
	s.speaking = ids
	s.card.speaks(len(ids) > 0)
	s.o.people.markSpeaking(ids)
	if w := s.o.ctl.win; w != nil {
		w.markSpeaking(ids)
	}
}

func (s *callVoices) stop() {
	if s.stopPoll != nil {
		s.stopPoll()
		s.stopPoll = nil
	}
	s.show(nil)
}
