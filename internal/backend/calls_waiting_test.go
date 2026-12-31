package backend

import (
	"context"
	"errors"
	"fmt"
	"reflect"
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

// Every control reaches the engine with the ID of the call that the user saw,
// and the UI can tell that this call is over.
func TestControlsNameTheirCall(t *testing.T) {
	b := groupCallBackend(t)
	was := []any{answerCall, rejectCall, hangUpCall, setMuted, setCamera, setScreen, setPictures, addToCall, ringAgain, sendReaction, raiseCallHand, admitToCall}
	t.Cleanup(func() {
		for i, seam := range []any{&answerCall, &rejectCall, &hangUpCall, &setMuted, &setCamera, &setScreen, &setPictures, &addToCall, &ringAgain, &sendReaction, &raiseCallHand, &admitToCall} {
			reflect.ValueOf(seam).Elem().Set(reflect.ValueOf(was[i]))
		}
	})
	ctx, ran := t.Context(), ""
	var ret error
	did := func(what, id string, args ...any) error { ran = fmt.Sprint(what, " ", id, " ", args); return ret }
	answerCall = func(_ *voip.Manager, id string) error { return did("answer", id) }
	rejectCall = func(_ *voip.Manager, id string) error { return did("reject", id) }
	hangUpCall = func(_ *voip.Manager, id string) error { return did("hang up", id) }
	setMuted = func(_ *voip.Manager, id string, on bool) error { return did("mute", id, on) }
	setCamera = func(_ *voip.Manager, id string, on bool) error { return did("camera", id, on) }
	setScreen = func(_ *voip.Manager, id string, on, agreed bool) error { return did("screen", id, on, agreed) }
	setPictures = func(_ *voip.Manager, id string, n int) error { return did("pictures", id, n) }
	addToCall = func(_ *voip.Manager, _ context.Context, id string, who []string) error { return did("add", id, who) }
	ringAgain = func(_ *voip.Manager, _ context.Context, id, who string) error { return did("ring", id, who) }
	sendReaction = func(_ *voip.Manager, id, emoji string) error { return did("react", id, emoji) }
	raiseCallHand = func(_ *voip.Manager, id string, up bool) error { return did("hand", id, up) }
	admitToCall = func(_ *voip.Manager, _ context.Context, id, who string, in bool) error {
		return did("admit", id, who, in)
	}

	online := map[string]func() error{ // need a connection
		"answer b []":            func() error { return b.AnswerCall("b") },
		"reject b []":            func() error { return b.RejectCall("b") },
		"answer second []":       func() error { return b.AnswerSecondCall("second") },
		"reject second []":       func() error { return b.RejectSecondCall("second") },
		"add b [[" + dm + "]]":   func() error { return b.AddToCall(ctx, "b", []string{dm}) },
		"ring b [901@lid]":       func() error { return b.RingAgain(ctx, "b", "901@lid") },
		"react b [👍]":            func() error { return b.SendCallReaction("b", "👍") },
		"hand b [true]":          func() error { return b.RaiseCallHand("b", true) },
		"admit b [901@lid true]": func() error { return b.AdmitToCall(ctx, "b", "901@lid", true) },
	}
	for what, do := range online {
		if err := do(); !errors.Is(err, model.ErrOffline) || ran != "" {
			t.Errorf("%s without a connection: %v, ran %q", what, err, ran)
		}
		ran = ""
	}
	pRinging := ringingOnline
	t.Cleanup(func() { ringingOnline = pRinging })
	ringingOnline = func(*Backend) error { return nil }
	all := map[string]func() error{
		"answer b []":            online["answer b []"],
		"reject b []":            online["reject b []"],
		"answer second []":       online["answer second []"],
		"reject second []":       online["reject second []"],
		"hang up b []":           func() error { return b.HangUp("b") },
		"mute b [true]":          func() error { return b.SetCallMuted("b", true) },
		"camera b [true]":        func() error { return b.SetCallCamera("b", true) },
		"screen b [true false]":  func() error { return b.SetCallScreen("b", true) },
		"screen b [false false]": func() error { return b.SetCallScreen("b", false) },
		"screen b [true true]":   func() error { return b.ShareWholeScreen("b") },
		"pictures b [9]":         func() error { return b.SetCallPictures("b", 9) },
	}
	for what, do := range all {
		for _, tc := range []struct{ ret, want error }{{nil, nil}, {voip.ErrNoActiveCall, model.ErrNotAllowed}, {errTestCall, errTestCall}} {
			ran, ret = "", tc.ret
			if err := do(); !errors.Is(err, tc.want) || ran != what {
				t.Errorf("%s: ran %q, %v, want %v", what, ran, err, tc.want)
			}
		}
	}
	ran = ""
	if b.AnswerSecondCall("") == nil || b.RejectSecondCall("") == nil || ran != "" {
		t.Errorf("a second call without an ID: ran %q", ran)
	}
	_ = b.Close()
	for _, what := range []string{"answer b []", "reject second []", "mute b [true]", "camera b [true]", "pictures b [9]"} {
		if err := all[what](); err == nil || ran != "" {
			t.Errorf("%s after closing: %v, ran %q", what, err, ran)
		}
	}
}

var errTestCall = errors.New("test")
