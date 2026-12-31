package backend

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
	"go.mau.fi/whatsmeow/types"
)

// Everybody in the group is told of a voice chat, except ourselves.
func TestStartVoiceChat(t *testing.T) {
	var got []string
	var fail error
	old := placeVoiceChat
	placeVoiceChat = func(_ *voip.Manager, _ context.Context, g string, members []string) error {
		if g != rosterGroup {
			t.Errorf("in %q", g)
		}
		got = members
		return fail
	}
	t.Cleanup(func() { placeVoiceChat = old })
	b, g, _ := newGroupFake(t)
	g.groupInfo = threeGroup()
	b.cur().voip = &voip.Manager{}
	if err := b.StartVoiceChat(t.Context(), rosterGroup); err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"1001@s.whatsapp.net", "1002@s.whatsapp.net"}) {
		t.Fatalf("told %q", got)
	}
	fail = voip.ErrTooFewPeople
	if err := b.StartVoiceChat(t.Context(), rosterGroup); !errors.Is(err, model.ErrTooFewReachable) {
		t.Fatal(err)
	}
	// Members that cannot be listed are an error, not an empty voice chat.
	got = nil
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, errors.New("boom") }
	if err := b.StartVoiceChat(t.Context(), "120363999@g.us"); err == nil || got != nil {
		t.Fatalf("%v, told %q", err, got)
	}
}

func TestStartVoiceChatChecks(t *testing.T) {
	ctx := context.Background()
	b, _ := newFakeBackend(t, newFakeWA()) // unpaired
	m6fixOffline(t, "StartVoiceChat", b.StartVoiceChat(ctx, group))
	b.cur().voip = &voip.Manager{}
	m6fixOffline(t, "StartVoiceChat with a call manager", b.StartVoiceChat(ctx, group))
	for _, id := range []string{"", dm, "x", "status@broadcast"} {
		if err := b.StartVoiceChat(ctx, id); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%q: %v", id, err)
		}
	}
	_ = b.Close()
	if err := b.StartVoiceChat(ctx, group); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestOthers(t *testing.T) {
	in := []model.Member{{JID: "1@s.whatsapp.net"}, {JID: "me@lid"}, {}, {JID: "a@@b"}, {JID: "2@lid"}, {JID: "9@g.us"}, {JID: "@lid"}}
	if got := others(in, map[string]bool{"me@lid": true}); !slices.Equal(got, []string{"1@s.whatsapp.net", "2@lid"}) {
		t.Fatalf("%q", got)
	}
	if got := others(nil, nil); len(got) != 0 {
		t.Fatalf("%q", got)
	}
}

// What the user has to know about a voice chat reaches the UI.
func TestVoiceChatFrom(t *testing.T) {
	b := groupCallBackend(t)
	c := b.callFrom(voip.Info{Peer: dm, ChatJID: group, Direction: model.CallIncoming, MicError: true, EndReason: voip.EndGroupTooLarge,
		Group: &voip.Group{JID: group, VoiceChat: true}})
	if !c.Group.VoiceChat || !c.MicError || c.EndReason != model.CallEndGroupTooLarge {
		t.Fatalf("%+v %+v", c, c.Group)
	}
	// The two packages spell the reasons the same way.
	for v, m := range map[string]string{voip.EndRefused: model.CallEndRefused, voip.EndGroupTooLarge: model.CallEndGroupTooLarge, voip.EndNoSpeaker: model.CallEndNoSpeaker, voip.EndNoReply: model.CallEndNoReply} {
		if v != m {
			t.Errorf("%q, %q", v, m)
		}
	}
	b.now = func() time.Time { return t0 }
	drain(b)
	b.emitCallNotice(voip.Notice{CallID: "v", GroupJID: group, Caller: dm, At: t0, VoiceChat: true})
	if evs := ofType(drain(b), model.EventCallNotice); len(evs) != 1 || !evs[0].CallNotice.VoiceChat || evs[0].CallNotice.Name != "Hiking" {
		t.Fatalf("%+v", evs)
	}
}

// A voice chat is a row of its own kind in the chat, whatever became of it.
func TestVoiceChatHistory(t *testing.T) {
	b := groupCallBackend(t)
	h := callHistory{b: b, s: b.st(), log: b.log}
	text := func(id string) string {
		t.Helper()
		m, err := b.st().Message(group, "call-log:"+id)
		if err != nil {
			t.Fatal(err)
		}
		return m.Text
	}
	out, in := model.CallOutgoing, model.CallIncoming
	for id, c := range map[string]struct {
		dir, state, reason string
		connected          int64
		want               string
	}{
		"talked":   {out, "ended", "hangup", t0.Unix() + 5, "Voice chat\n1 minute"},
		"alone":    {out, "ended", "hangup", 0, "Voice chat\nNobody joined"},
		"refused":  {out, "ended", "server:412", 0, "Voice chat\nFailed"},
		"unheard":  {out, "ended", voip.EndNoReply, 0, "Voice chat\nFailed"},
		"no sound": {out, "ended", voip.EndNoSpeaker, 0, "Voice chat\nFailed"},
		"nobody":   {out, "ended", "remote", 0, "Voice chat\nNobody joined"},
		"invited":  {in, "missed", "timeout", 0, "Missed voice chat\nNot joined"},
	} {
		h.MarkVoiceChat(id)
		h.CallStarted(id, dm, group, c.dir, model.CallStateRinging, t0.Unix(), false)
		if got := text(id); got != "Voice chat\nIn progress" {
			t.Errorf("%s starts as %q", id, got)
		}
		h.SetCallVideo(id, true) // somebody shows something
		h.CallEnded(id, c.state, c.reason, c.connected, t0.Unix()+70)
		if got := text(id); got != c.want {
			t.Errorf("%s: %q, want %q", id, got, c.want)
		}
	}
	h.CallStarted("next", dm, group, out, model.CallStateCalling, t0.Unix(), false)
	if got := text("next"); got != "Voice call\nCalling" {
		t.Errorf("an ordinary call: %q", got)
	}
}

// The voice chat that we left goes on, however long it has run: that is never
// late, and it has no beginning if it is our own.
func TestVoiceChatWeLeftNotice(t *testing.T) {
	b := groupCallBackend(t)
	for _, at := range []time.Time{{}, t0, t0.Add(-3 * time.Hour)} {
		b.now = func() time.Time { return t0.Add(time.Minute) }
		drain(b)
		b.emitCallNotice(voip.Notice{CallID: "v", GroupJID: group, At: at, VoiceChat: true, Left: true})
		evs := ofType(drain(b), model.EventCallNotice)
		if len(evs) != 1 {
			t.Fatalf("%v: %+v", at, evs)
		}
		if n := evs[0].CallNotice; !n.Left || n.Late || n.Over || !n.VoiceChat || !n.Group || n.ChatJID != group || n.CallID != "v" || n.Caller != "" {
			t.Errorf("%v: %+v", at, n)
		}
	}
}

// A voice chat goes on after its announcement: who connects later can still
// join it.
func TestLateVoiceChatNotice(t *testing.T) {
	b := groupCallBackend(t)
	for _, c := range []struct {
		age        time.Duration
		over       bool
		sent, late bool
	}{
		{callNoticeMaxAge, false, true, false},
		{2 * callNoticeMaxAge, false, true, true},
		{voiceChatNoticeMaxAge, false, true, true},
		{voiceChatNoticeMaxAge + time.Second, false, false, false},
		{voiceChatNoticeMaxAge + time.Second, true, true, false},
	} {
		b.now = func() time.Time { return t0.Add(c.age) }
		drain(b)
		b.emitCallNotice(voip.Notice{CallID: "v", GroupJID: group, Caller: dm, At: t0, VoiceChat: true, Over: c.over})
		evs := ofType(drain(b), model.EventCallNotice)
		if len(evs) == 1 != c.sent || c.sent && evs[0].CallNotice.Late != c.late {
			t.Errorf("%+v: %+v", c, evs)
		}
	}
}
