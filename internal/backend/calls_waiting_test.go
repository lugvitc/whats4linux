package backend

import (
	"errors"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
)

func TestSecondCallOfACall(t *testing.T) {
	b := groupCallBackend(t)
	c := b.callFrom(voip.Info{ID: "a", Peer: "900@s.whatsapp.net", State: model.CallStateActive, Second: &voip.Second{ID: "b", Peer: dm, Video: true}})
	if c.Second == nil || *c.Second != (model.SecondCall{ID: "b", PeerJID: dm, ChatJID: dm, Name: "Ana", Video: true}) {
		t.Fatalf("%+v", c.Second)
	}
	if c := b.callFrom(voip.Info{ID: "a", Peer: dm, State: model.CallStateActive}); c.Second != nil {
		t.Fatalf("%+v", c.Second)
	}
}

func TestMissedSecondCall(t *testing.T) {
	b := groupCallBackend(t)
	drain(b)
	info := voip.Info{ID: "b", Peer: dm, ChatJID: dm, State: model.CallStateEnded, Direction: model.CallIncoming, EndReason: voip.EndMissed, EndedAt: b.serverNow()}
	b.emitMissedCall(info)
	evs := ofType(drain(b), model.EventCallMissed)
	if len(evs) != 1 || evs[0].Call.ID != "b" || evs[0].Call.Name != "Ana" || evs[0].Call.EndReason != model.CallEndMissed {
		t.Fatalf("%+v", evs)
	}
	info.EndedAt = b.serverNow().Add(-2 * callNoticeMaxAge) // rang while we were offline
	b.emitMissedCall(info)
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("%+v", evs)
	}
}

func TestSecondCallOps(t *testing.T) {
	b := groupCallBackend(t)
	pAnswer, pReject := answerSecond, rejectSecond
	t.Cleanup(func() { answerSecond, rejectSecond = pAnswer, pReject })
	for name, op := range map[string]struct {
		run  func(string) error
		seam *func(*voip.Manager, string) error
	}{"answer": {b.AnswerSecondCall, &answerSecond}, "reject": {b.RejectSecondCall, &rejectSecond}} {
		ran := 0
		var ret error
		*op.seam = func(_ *voip.Manager, id string) error {
			if id != "b" {
				t.Errorf("%s: call %q", name, id)
			}
			ran++
			return ret
		}
		if err := op.run("b"); !errors.Is(err, model.ErrOffline) || ran != 0 {
			t.Errorf("%s without a connection: %v, ran %d", name, err, ran)
		}
		online := secondOnline
		secondOnline = func(*Backend) error { return nil }
		for _, tc := range []struct{ ret, want error }{{nil, nil}, {voip.ErrNoActiveCall, model.ErrNotAllowed}, {errTestCall, errTestCall}} {
			ret = tc.ret
			if err := op.run("b"); !errors.Is(err, tc.want) {
				t.Errorf("%s: %v, want %v", name, err, tc.want)
			}
		}
		secondOnline = online
		if ran != 3 {
			t.Errorf("%s ran %d times", name, ran)
		}
	}
	_ = b.Close()
	if err := b.AnswerSecondCall("b"); err == nil {
		t.Error("answered after closing")
	}
}

var errTestCall = errors.New("test")
