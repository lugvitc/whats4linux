package backend

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
)

func TestCallStatusReachesTheUI(t *testing.T) {
	b := groupCallBackend(t)
	c := b.callFrom(voip.Info{ID: "s", Peer: dm, ChatJID: dm, State: model.CallStateActive, Quality: voip.QualityWeak, PeerMuted: true, PeerOnHold: true})
	if c.Quality != model.CallQualityWeak || !c.PeerMuted || !c.PeerOnHold {
		t.Errorf("%+v", c)
	}
	c = b.callFrom(voip.Info{ID: "g", Peer: dm, ChatJID: group, State: model.CallStateActive, Group: &voip.Group{JID: group, People: []voip.Person{
		{JID: dm, State: voip.PersonJoined, Muted: true}, {JID: "1@lid", State: voip.PersonJoined}}}})
	if p := c.Group.People; c.PeerMuted || !p[0].Muted || p[1].Muted {
		t.Errorf("%+v", p)
	}
}

// Both packages name the same things alike.
func TestCallStatusNames(t *testing.T) {
	for got, want := range map[string]string{
		voip.QualityWeak:         model.CallQualityWeak,
		voip.QualityReconnecting: model.CallQualityReconnecting,
		voip.QualitySilent:       model.CallQualitySilent,
		voip.EndMissed:           model.CallEndMissed,
		voip.EndNoConnection:     model.CallEndNoConnection,
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestCallSpeakingWithoutACall(t *testing.T) {
	b := groupCallBackend(t)
	if got := b.CallSpeaking(); got != nil {
		t.Error(got)
	}
	b.Close()
	if got := b.CallSpeaking(); got != nil {
		t.Errorf("closed: %v", got)
	}
}
