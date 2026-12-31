package backend

import (
	"errors"
	"fmt"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/screencast"
	"github.com/lugvitc/whats4linux/internal/voip"
)

func TestCallScreenWithoutACall(t *testing.T) {
	b, _ := newFakeBackend(t, newFakeWA())
	for _, op := range []func() error{func() error { return b.SetCallScreen("", true) }, func() error { return b.SetCallScreen("", false) }, func() error { return b.ShareWholeScreen("") }} {
		b.cur().voip = nil
		if err := op(); !errors.Is(err, ErrNotReady) {
			t.Errorf("without a session: %v", err)
		}
		b.cur().voip = &voip.Manager{}
		if err := op(); !errors.Is(err, model.ErrNotAllowed) || errors.Is(err, model.ErrScreenCancelled) {
			t.Errorf("without a call: %v", err)
		}
	}
	if b.CanShareScreen() != screencast.Possible {
		t.Error("says otherwise than the system")
	}
	b.cur().end()
	if b.SetCallScreen("", true) == nil || b.ShareWholeScreen("") == nil {
		t.Error("shares after the session ended")
	}
}

func TestScreenErrors(t *testing.T) {
	all := []error{model.ErrScreenCancelled, model.ErrScreenPlugin, model.ErrAskForScreen, model.ErrNotAllowed, model.ErrUnsupported}
	other := errors.New("no more memory")
	for _, tc := range []struct {
		err  error
		want []error
	}{
		{screencast.ErrDeclined, []error{model.ErrScreenCancelled, model.ErrNotAllowed}},
		{voip.ErrShareStopped, []error{model.ErrScreenCancelled, model.ErrNotAllowed}},
		{screencast.ErrNoPlugin, []error{model.ErrScreenPlugin, model.ErrUnsupported}},
		{screencast.ErrUnsupported, []error{model.ErrUnsupported}},
		{screencast.ErrAskUser, []error{model.ErrAskForScreen}},
		{voip.ErrGroupVoice, []error{model.ErrUnsupported}},
		{voip.ErrVideoDeclined, []error{model.ErrNotAllowed}},
		{voip.ErrNoActiveCall, []error{model.ErrNotAllowed}},
		{screencast.ErrEnded, nil},
		{other, nil},
	} {
		got := screenError(fmt.Errorf("start: %w", tc.err))
		for _, e := range all {
			want := false
			for _, w := range tc.want {
				want = want || w == e
			}
			if errors.Is(got, e) != want {
				t.Errorf("%v became %v, which is %v: %v", tc.err, got, e, !want)
			}
		}
	}
	if screenError(nil) != nil {
		t.Error("nil became an error")
	}
}

func TestCallFromSharing(t *testing.T) {
	b, _ := newTestBackend(t)
	if c := b.callFrom(voip.Info{Peer: dm, ChatJID: dm, Sharing: true}); !c.Sharing || c.PeerSharing {
		t.Errorf("ours: %+v", c)
	}
	if c := b.callFrom(voip.Info{Peer: dm, ChatJID: dm, PeerSharing: true}); c.Sharing || !c.PeerSharing {
		t.Errorf("theirs: %+v", c)
	}
	c := b.callFrom(voip.Info{Peer: dm, ChatJID: group, Group: &voip.Group{JID: group, People: []voip.Person{{JID: "1@lid"}, {JID: "2@lid", Sharing: true}}}})
	if p := c.Group.People; p[0].Sharing || !p[1].Sharing {
		t.Errorf("in a group call: %+v", p)
	}
}
