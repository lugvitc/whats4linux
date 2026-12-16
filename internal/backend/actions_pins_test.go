package backend

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

// notices returns the pin notice rows of chat, oldest first.
func notices(t *testing.T, b *Backend, chat string) []model.Message {
	t.Helper()
	msgs, err := b.st().Messages(chat, 200, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []model.Message
	for _, m := range msgs {
		if m.Kind == model.KindPinNotice {
			out = append(out, m)
		}
	}
	return out
}

func pinEvent(target string, pin bool) *waE2E.Message {
	typ := waE2E.PinInChatMessage_UNPIN_FOR_ALL
	if pin {
		typ = waE2E.PinInChatMessage_PIN_FOR_ALL
	}
	week := uint32(PinDuration / time.Second)
	return &waE2E.Message{
		PinInChatMessage:   &waE2E.PinInChatMessage{Key: mkey(target), Type: typ.Enum()},
		MessageContextInfo: &waE2E.MessageContextInfo{MessageAddOnDurationInSecs: &week},
	}
}

func TestPinMessage(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	ctx := context.Background()
	seed(t, b, actDM, actDM, "m1", time.Now().Add(-time.Hour), "pin me")
	if err := b.st().ClearUnread(actDM); err != nil {
		t.Fatal(err)
	}
	drain(b)
	rec := &notifyRecorder{}
	b.notify = rec.notify

	if err := b.PinMessage(ctx, actDM, "m1", true); err != nil {
		t.Fatal(err)
	}
	sent := sends.last(t)
	p := sent.msg.GetPinInChatMessage()
	if p.GetType() != waE2E.PinInChatMessage_PIN_FOR_ALL || p.GetKey().GetID() != "m1" || p.GetKey().GetFromMe() ||
		p.GetKey().Participant != nil || p.GetKey().GetRemoteJID() != actDM || p.GetSenderTimestampMS() != t0.UnixMilli() ||
		sent.msg.GetMessageContextInfo().GetMessageAddOnDurationInSecs() != 604800 || sent.extra.ID == "" {
		t.Fatalf("pin message %v extra %+v", sent.msg, sent.extra)
	}
	ns := notices(t, b, actDM)
	if len(ns) != 1 || ns[0].ID != sent.extra.ID || !ns[0].FromMe || ns[0].SenderID != actOwn ||
		ns[0].ReplyToID != "m1" || ns[0].ReplyToSender != actDM || ns[0].Text != "" {
		t.Fatalf("notices %+v", ns)
	}
	evs := drain(b)
	if len(evs) != 2 || evs[0].Type != model.EventNewMessage || evs[0].Message.ID != sent.extra.ID ||
		evs[0].Message.Kind != model.KindPinNotice || evs[1].Type != model.EventPinsChanged || evs[1].ChatID != actDM {
		t.Fatalf("events %+v", evs)
	}
	c := mustChat(t, b, actDM)
	if c.Unread != 0 || c.LastKind != model.KindPinNotice || rec.count() != 0 {
		t.Fatalf("chat after pin %+v (notifications %d)", c, rec.count())
	}
	pins, err := b.ListPinned(ctx, actDM)
	if err != nil || len(pins) != 1 || pins[0].MessageID != "m1" || pins[0].SenderID != actOwn ||
		!pins[0].ExpiresAt.Equal(pins[0].PinnedAt.Add(PinDuration)) || pins[0].Text != "pin me" {
		t.Fatalf("ListPinned %+v %v", pins, err)
	}

	// Unpin has no duration and adds a timeline row, not another pin.
	if err := b.PinMessage(ctx, actDM, "m1", false); err != nil {
		t.Fatal(err)
	}
	sent = sends.last(t)
	if sent.msg.GetPinInChatMessage().GetType() != waE2E.PinInChatMessage_UNPIN_FOR_ALL || sent.msg.MessageContextInfo != nil {
		t.Fatalf("unpin message %v", sent.msg)
	}
	if evs := drain(b); len(evs) != 2 || evs[0].Type != model.EventNewMessage ||
		evs[0].Message.Kind != model.KindGroupNotice || evs[0].Message.Text != "You unpinned a message" ||
		evs[1].Type != model.EventPinsChanged {
		t.Fatalf("unpin events %+v", evs)
	}
	if len(notices(t, b, actDM)) != 1 {
		t.Fatal("unpin stored a notice")
	}
	if pins, _ := b.ListPinned(ctx, actDM); len(pins) != 0 {
		t.Fatalf("still pinned %+v", pins)
	}
}

func TestPinMessageGroupKey(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	ctx := context.Background()
	seed(t, b, actGroup, actPeer, "g1", time.Now(), "theirs")
	seed(t, b, actGroup, actOwn, "o1", time.Now(), "mine")
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return pnGroupInfo(), nil }
	if err := b.PinMessage(ctx, actGroup, "g1", true); err != nil {
		t.Fatal(err)
	}
	if k := sends.last(t).msg.GetPinInChatMessage().GetKey(); k.GetParticipant() != actPeer || k.GetFromMe() {
		t.Fatalf("PN key %v", k)
	}
	cacheLIDRoster(t, b, g, false)
	if err := b.PinMessage(ctx, actGroup, "g1", true); err != nil {
		t.Fatal(err)
	}
	if k := sends.last(t).msg.GetPinInChatMessage().GetKey(); k.GetParticipant() != "111@lid" {
		t.Fatalf("LID key %v", k)
	}
	if err := b.PinMessage(ctx, actGroup, "o1", true); err != nil {
		t.Fatal(err)
	}
	if k := sends.last(t).msg.GetPinInChatMessage().GetKey(); k.Participant != nil || !k.GetFromMe() {
		t.Fatalf("own key %v", k)
	}
	// Each pin action is its own notice.
	if n := len(notices(t, b, actGroup)); n != 3 {
		t.Fatalf("%d notices", n)
	}
	// Without a server timestamp the local clock dates the pin.
	g.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, ex whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{ID: ex.ID}, nil
	}
	if err := b.PinMessage(ctx, actGroup, "g1", true); err != nil {
		t.Fatal(err)
	}
	ns := notices(t, b, actGroup)
	if !ns[0].At.Equal(t0) {
		t.Fatalf("clock-dated notice %+v", ns[0])
	}
}

func TestPinMessageErrors(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	ctx := context.Background()
	now := time.Now()
	seed(t, b, actDM, actDM, "m1", now, "x")
	seedRow(t, b, model.Message{ID: "del", ChatID: actDM, SenderID: actDM, At: now, Deleted: true, Status: model.StatusSent})
	seedRow(t, b, model.Message{ID: "pn", ChatID: actDM, SenderID: actOwn, FromMe: true, At: now, Kind: model.KindPinNotice, Status: model.StatusSent})
	seedRow(t, b, model.Message{ID: "pend", ChatID: actDM, SenderID: actOwn, FromMe: true, At: now, Status: model.StatusPending})
	drain(b)
	for _, tc := range []struct {
		chat, id string
		pin      bool
		want     error
	}{
		{actDM, "missing", true, model.ErrNotFound},
		{actDM, "", true, model.ErrInvalid},
		{actDM, "del", true, model.ErrNotAllowed},
		{actDM, "pn", true, model.ErrNotAllowed},
		{actDM, "pn", false, model.ErrNotAllowed},
		{actDM, "pend", true, model.ErrNotAllowed},
		{"status@broadcast", "m1", true, model.ErrUnsupported},
		{"1@newsletter", "m1", true, model.ErrUnsupported},
		{"bad", "m1", true, model.ErrInvalid},
	} {
		if err := b.PinMessage(ctx, tc.chat, tc.id, tc.pin); !errors.Is(err, tc.want) {
			t.Errorf("PinMessage(%q, %q, %v) = %v, want %v", tc.chat, tc.id, tc.pin, err, tc.want)
		}
	}
	if len(sends.all()) != 0 || len(drain(b)) != 0 {
		t.Fatal("rejected pins sent or published")
	}
	// Unpinning a deleted message is allowed (clean-up).
	if err := b.PinMessage(ctx, actDM, "del", false); err != nil {
		t.Fatalf("unpin deleted: %v", err)
	}
	// A failed send stores nothing.
	sends.fail(errors.New("offline"))
	if err := b.PinMessage(ctx, actDM, "m1", true); err == nil {
		t.Fatal("failed send returned nil")
	}
	if pins, _ := b.ListPinned(ctx, actDM); len(pins) != 0 || len(notices(t, b, actDM)) != 1 {
		t.Fatalf("failed pin stored: %+v", pins)
	}
	ub, _ := newTestBackend(t)
	if err := ub.PinMessage(ctx, actDM, "m1", true); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired: %v", err)
	}
	_ = b.Close()
	if err := b.PinMessage(ctx, actDM, "m1", true); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestPinNoticeOpHook(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	now := time.Now().Truncate(time.Second)
	seed(t, b, actGroup, actPeer, "m1", now.Add(-time.Hour), "target")
	if err := b.st().ClearUnread(actGroup); err != nil {
		t.Fatal(err)
	}
	unreadBefore := mustChat(t, b, actGroup).Unread
	drain(b)
	rec := &notifyRecorder{}
	b.notify = rec.notify

	// Live pin by another member (sent as LID): notice first, then the pin.
	b.handleEvent(msgEvent(actGroup, "111@lid", "p1", false, now, pinEvent("m1", true)))
	evs := drain(b)
	if len(evs) != 2 || evs[0].Type != model.EventNewMessage || evs[0].Message.Kind != model.KindPinNotice ||
		evs[0].Message.SenderID != actPeer || evs[0].Message.SenderName == "" || evs[1].Type != model.EventPinsChanged {
		t.Fatalf("live events %+v", evs)
	}
	ns := notices(t, b, actGroup)
	if len(ns) != 1 || ns[0].ID != "p1" || ns[0].FromMe || ns[0].ReplyToID != "m1" || ns[0].ReplyToSender != actPeer || !ns[0].At.Equal(now) {
		t.Fatalf("notices %+v", ns)
	}
	if c := mustChat(t, b, actGroup); c.Unread != unreadBefore || c.LastKind != model.KindPinNotice || rec.count() != 0 {
		t.Fatalf("chat %+v notifications %d", c, rec.count())
	}
	// Duplicate delivery: no second notice or EventNewMessage.
	b.handleEvent(msgEvent(actGroup, "111@lid", "p1", false, now, pinEvent("m1", true)))
	if evs := ofType(drain(b), model.EventNewMessage); len(evs) != 0 || len(notices(t, b, actGroup)) != 1 {
		t.Fatalf("duplicate notice %+v", evs)
	}
	// Unpin adds a timeline row while leaving the original pin notice intact.
	b.handleEvent(msgEvent(actGroup, actPeer, "u1", false, now, pinEvent("m1", false)))
	if evs := ofType(drain(b), model.EventNewMessage); len(evs) != 1 ||
		evs[0].Message.Kind != model.KindGroupNotice || !strings.HasSuffix(evs[0].Message.Text, " unpinned a message") ||
		len(notices(t, b, actGroup)) != 1 {
		t.Fatalf("unpin notice %+v", evs)
	}
	// Unstored target: nothing.
	b.handleEvent(msgEvent(actGroup, actPeer, "p2", false, now, pinEvent("nope", true)))
	if evs := drain(b); len(evs) != 0 || len(notices(t, b, actGroup)) != 1 {
		t.Fatalf("unstored target %+v", evs)
	}
	// Our own pin from the phone.
	b.handleEvent(msgEvent(actGroup, actOwn, "p3", true, now, pinEvent("m1", true)))
	if ns := notices(t, b, actGroup); len(ns) != 2 || !ns[1].FromMe || ns[1].SenderID != actOwn {
		t.Fatalf("own notice %+v", ns)
	}
	drain(b)
	// History (quiet): stored, no event.
	info := msgEvent(actGroup, actPeer, "h1", false, now.Add(-time.Minute), pinEvent("m1", true))
	c := convert(info.Info, info.Message, b.canon)
	c.raw = info
	if !b.apply(c, false) {
		t.Fatal("history pin not applied")
	}
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("history events %+v", evs)
	}
	if ns := notices(t, b, actGroup); len(ns) != 3 || ns[0].ID != "h1" {
		t.Fatalf("history notice %+v", ns)
	}
}

func TestSavePinNoticeGuards(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	seed(t, b, actDM, actDM, "m1", t0, "x")
	for _, args := range [][4]string{{"", "n", actDM, "m1"}, {actDM, "", actDM, "m1"}, {actDM, "n", "", "m1"}, {actDM, "n", actDM, ""}} {
		b.savePinNotice(args[0], args[1], args[2], args[3], t0, true)
	}
	if len(notices(t, b, actDM)) != 0 || len(drain(b)) != 0 {
		t.Fatal("guarded notice stored")
	}
	// A save failure (entity check cannot fail here; use a closed store) is logged.
	lg := &recordLog{}
	b.log = lg
	_ = b.st().Close()
	b.savePinNotice(actDM, "n", actDM, "m1", t0, true)
	if len(drain(b)) != 0 {
		t.Fatal("closed store published")
	}
	if j := jidOrEmpty("@@bad@@"); !j.IsEmpty() {
		t.Fatalf("jidOrEmpty %v", j)
	}
}

func TestListPinned(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	bold := []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 4}}
	for i, id := range []string{"a", "b", "c", "d", "e"} {
		m := model.Message{ID: id, ChatID: actGroup, SenderID: actPeer, At: now.Add(time.Duration(i) * time.Second),
			Status: model.StatusSent, Kind: model.KindText, Text: "text " + id}
		if id == "b" {
			m.Kind, m.Text, m.Entities = model.KindImage, "capt", bold
		}
		seedRow(t, b, m)
	}
	pin := func(id string, at time.Time, exp time.Duration) {
		t.Helper()
		if err := b.st().ApplyMessagePin(actGroup, id, actPeer, true, at, exp); err != nil {
			t.Fatal(err)
		}
	}
	pin("c", now.Add(-3*time.Minute), PinDuration)
	pin("a", now.Add(-5*time.Minute), 0) // never expires
	pin("b", now.Add(-4*time.Minute), PinDuration)
	pin("e", now.Add(-48*time.Hour), time.Hour)  // expired
	pin("d", now.Add(-time.Minute), PinDuration) // newest
	got, err := b.ListPinned(ctx, actGroup)
	if err != nil {
		t.Fatal(err)
	}
	// Oldest first, at most three: a (oldest) drops out.
	if len(got) != 3 || got[0].MessageID != "b" || got[1].MessageID != "c" || got[2].MessageID != "d" {
		t.Fatalf("pins %+v", got)
	}
	if got[0].Kind != model.KindImage || got[0].Text != "capt" || len(got[0].Entities) != 1 ||
		!got[0].ExpiresAt.Equal(now.Add(-4*time.Minute).Add(PinDuration)) || got[0].SenderID != actPeer {
		t.Fatalf("pin b %+v", got[0])
	}
	// A revoked pinned message is left out; a pin without end has no ExpiresAt.
	if err := b.st().MarkDeleted(actGroup, "c"); err != nil {
		t.Fatal(err)
	}
	got, _ = b.ListPinned(ctx, actGroup)
	if len(got) != 3 || got[0].MessageID != "a" || !got[0].ExpiresAt.IsZero() {
		t.Fatalf("after revoke %+v", got)
	}
	// Known chat without pins: empty; unknown chat: ErrNotFound; bad JID.
	seed(t, b, actDM, actDM, "x", now, "x")
	if got, err := b.ListPinned(ctx, actDM); err != nil || len(got) != 0 {
		t.Fatalf("no pins: %+v %v", got, err)
	}
	if _, err := b.ListPinned(ctx, "4321@s.whatsapp.net"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown chat: %v", err)
	}
	if _, err := b.ListPinned(ctx, strings.Repeat("9", maxJIDLen+1)); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("bad chat: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.ListPinned(cctx, actGroup); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	// Works unpaired (local data).
	ub, _ := newTestBackend(t)
	if _, err := ub.ListPinned(ctx, actDM); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unpaired unknown chat: %v", err)
	}
	_ = b.Close()
	if _, err := b.ListPinned(ctx, actGroup); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}
