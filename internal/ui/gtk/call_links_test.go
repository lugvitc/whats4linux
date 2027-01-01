package gtkui

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestCallLinkNames(t *testing.T) {
	named := func(name, peer string, people ...model.CallPerson) model.Call {
		return model.Call{Name: name, PeerJID: peer, Group: &model.CallGroup{Link: true, People: people}}
	}
	for _, c := range []struct {
		what     string
		call     model.Call
		chatName string
		want     string
	}{
		{"nobody known", named("", ""), "", "Call link"},
		{"blank", named("  ", ""), " ", "Call link"},
		{"a hidden number", named("", "12@lid"), "", "Call link"},
		{"the creator", named("Nora", "12@lid"), "", "Nora"},
		{"a contact", named("nora_l", "4915112345678@s.whatsapp.net"), "Nora Lind", "Nora Lind"},
		{"their number", named("", "4915112345678@s.whatsapp.net"), "", "+4915112345678"},
		{"others are not counted", named("Nora", "", model.CallPerson{ID: "a", State: model.CallPersonJoined}), "", "Nora"},
	} {
		if got := callDisplayName(c.call, c.chatName); got != c.want {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
		if c.call.Group == nil {
			t.Errorf("%s: the call was changed", c.what)
		}
	}
	if callByLink(model.Call{}) || callByLink(model.Call{Group: &model.CallGroup{}}) || !callByLink(named("", "")) {
		t.Error("callByLink")
	}
	for jid, want := range map[string]bool{"": false, "ABC@call": true, "1@s.whatsapp.net": false, "g@g.us": false, "call": false} {
		if callLinkPeer(jid) != want {
			t.Errorf("callLinkPeer(%q) = %v", jid, !want)
		}
	}
}

func TestCallLinkPeopleUnknown(t *testing.T) {
	g := &model.CallGroup{Link: true}
	full := &model.CallGroup{Link: true, People: []model.CallPerson{{ID: "a"}}}
	for _, c := range []struct {
		call model.Call
		want bool
	}{
		{model.Call{State: model.CallStateWaitingRoom, Group: g}, true},
		{model.Call{State: model.CallStateConnecting, Group: g}, true},
		{model.Call{State: model.CallStateConnecting, Group: full}, false},
		{model.Call{State: model.CallStateActive, Group: g}, false},
		{model.Call{State: model.CallStateConnecting, Group: &model.CallGroup{}}, false},
		{model.Call{State: model.CallStateConnecting}, false},
	} {
		if callPeopleUnknown(c.call) != c.want {
			t.Errorf("%s %+v: want %v", c.call.State, c.call.Group, c.want)
		}
		if known := callKnownGroup(c.call); (known == nil) != (c.want || c.call.Group == nil) {
			t.Errorf("%s %+v: known %+v", c.call.State, c.call.Group, known)
		}
	}
}

func TestCallLinkProblem(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{model.ErrCallLinkInvalid, "This call link doesn't work any more. Ask for a new one."},
		{model.ErrCallLinkOver, "The call is over, or its link doesn't work any more."},
		{model.ErrCallFull, "This call is full"},
		{model.ErrCallLinkRefused, "WhatsApp refused this. Try again later, or use your phone."},
		{model.ErrNotAllowed, "A call is already in progress"},
		{model.ErrUnsupported, "Calls aren't available"},
		{model.ErrOffline, "You're offline"},
		{context.DeadlineExceeded, "You're offline"},
		{errors.New("no idea"), "other"},
	} {
		if got := callLinkProblem(fmt.Errorf("x: %w", c.err), "other"); got != c.want {
			t.Errorf("%v: %q, want %q", c.err, got, c.want)
		}
	}
	if callLinkKind(true) != "Video call" || callLinkKind(false) != "Voice call" {
		t.Error("kind")
	}
	if callEndReason(model.CallEndNotLetIn) != "You weren't let into the call" {
		t.Error("end reason")
	}
}

// The backend does not open the camera in the call of a link, so nothing says
// that it will.
func TestCallLinkCameraStaysOff(t *testing.T) {
	c := model.Call{ID: "l", Video: true, State: model.CallStateWaitingRoom, Group: &model.CallGroup{Link: true}}
	for _, state := range []string{model.CallStateWaitingRoom, model.CallStateConnecting, model.CallStateActive} {
		c.State = state
		if v := (callCamera{}).track(c).view(c); v != cameraOff {
			t.Errorf("%s: %q", state, v.text())
		}
	}
	c.Group = &model.CallGroup{}
	c.State = model.CallStateConnecting
	if v := (callCamera{}).track(c).view(c); v != cameraStarts {
		t.Errorf("a group call that we placed: %q", v.text())
	}
}

func TestCallGuestsText(t *testing.T) {
	nora, ben := model.CallPerson{ID: "1", Name: "Nora"}, model.CallPerson{ID: "2", JID: "4915112345678@s.whatsapp.net"}
	if title, names := callGuestsText([]model.CallPerson{nora}); title != "Nora wants to join the call" || names != "" {
		t.Errorf("one: %q, %q", title, names)
	}
	if title, names := callGuestsText([]model.CallPerson{nora, ben}); title != "2 people want to join the call" || names != "Nora, +4915112345678" {
		t.Errorf("two: %q, %q", title, names)
	}
	wait := []model.CallPerson{nora}
	for state, want := range map[string]int{model.CallStateActive: 1, model.CallStateConnecting: 1, model.CallStateEnded: 0, model.CallStateIdle: 0, "": 0} {
		if got := callGuestsOf(model.Call{State: state, Waiting: wait}); len(got) != want {
			t.Errorf("%q: %d wait", state, len(got))
		}
	}
	offline, other := fmt.Errorf("x: %w", model.ErrOffline), errors.New("no idea")
	unclear := fmt.Errorf("%w: %w", model.ErrCallUnclear, context.DeadlineExceeded) // not "offline"
	for _, c := range []struct {
		err   error
		admit bool
		want  string
	}{
		{offline, true, "You're offline"}, {offline, false, "You're offline"},
		{other, true, "Couldn't let Nora in"}, {other, false, "Couldn't decline Nora"},
		{unclear, true, "It isn't clear whether Nora was let in. See who is still waiting."},
		{unclear, false, "It isn't clear whether Nora was declined. See who is still waiting."},
	} {
		if got := callGuestProblem(c.err, "Nora", c.admit); got != c.want {
			t.Errorf("%v %v: %q", c.err, c.admit, got)
		}
	}
}

func TestCallGuestName(t *testing.T) {
	for _, c := range []struct {
		person model.CallPerson
		want   string
		cut    pango.EllipsizeMode
	}{
		{model.CallPerson{Guest: true, Name: "Elin"}, "Elin (guest)", pango.EllipsizeMiddle},
		{model.CallPerson{Guest: true, Name: "  "}, "Guest", pango.EllipsizeMiddle},
		{model.CallPerson{Guest: true}, "Guest", pango.EllipsizeMiddle},
		{model.CallPerson{Name: "Nora"}, "Nora", pango.EllipsizeEnd},
	} {
		if got := callPersonName(c.person); got != c.want {
			t.Errorf("%+v: %q, want %q", c.person, got, c.want)
		}
		if callNameCut(c.person) != c.cut {
			t.Errorf("%+v is cut in the wrong place", c.person)
		}
	}
}
