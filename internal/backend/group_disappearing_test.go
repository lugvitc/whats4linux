package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

const day = 24 * time.Hour

func TestSetDisappearingTimerDirect(t *testing.T) {
	withBlocker(t, nil)
	b, g, _ := newGroupFake(t)
	ctx := context.Background()
	b.handleEvent(msgEvent("999@s.whatsapp.net", "999@s.whatsapp.net", "m1", false, t0, text("hi")))
	drain(b)
	if err := b.SetDisappearingTimer(ctx, "111:4@lid", 7*day); err != nil { // LID of 999
		t.Fatal(err)
	}
	if got := g.timers(); len(got) != 1 || got[0] != "999@s.whatsapp.net="+(7*day).String() {
		t.Fatalf("sent %v", got)
	}
	if evs := drain(b); len(evs) != 1 || evs[0].Type != model.EventChatUpdate || evs[0].ChatID != "999@s.whatsapp.net" {
		t.Fatalf("events %+v", evs)
	}
	if info, err := b.ContactDetails(ctx, "999@s.whatsapp.net"); err != nil || info.DisappearingTimer != 7*day {
		t.Fatalf("contact %+v %v", info, err)
	}
	if err := b.SetDisappearingTimer(ctx, "999@s.whatsapp.net", 0); err != nil || b.dmTimers().get("999@s.whatsapp.net") != 0 {
		t.Fatalf("off: %v", err)
	}
}

func TestSetDisappearingTimerGroup(t *testing.T) {
	b, g, _ := newGroupFake(t)
	ctx := context.Background()
	b.storeGroup(group, "G", types.EmptyJID, false, false)
	drain(b)
	// Not cached: EventGroupUpdate without Group.
	if err := b.SetDisappearingTimer(ctx, group, 90*day); err != nil {
		t.Fatal(err)
	}
	if evs := drain(b); len(evs) != 1 || evs[0].Type != model.EventGroupUpdate || evs[0].Group != nil {
		t.Fatalf("uncached events %+v", evs)
	}
	// Cached: the new timer is in the event and the cache.
	g.groupInfo = groupWith("G", participant("777@s.whatsapp.net", "", false, false))
	if _, err := b.GroupDetails(ctx, group); err != nil {
		t.Fatal(err)
	}
	if err := b.SetDisappearingTimer(ctx, group, day); err != nil {
		t.Fatal(err)
	}
	evs := drain(b)
	if len(evs) != 1 || evs[0].Group == nil || evs[0].Group.DisappearingTimer != day || !evs[0].Group.SelfIsMember {
		t.Fatalf("cached events %+v", evs)
	}
	if info, _ := b.GroupDetails(ctx, group); info.DisappearingTimer != day || g.count("GetGroupInfo") != 1 {
		t.Fatalf("cache %+v", info)
	}
	if got := g.timers(); len(got) != 2 || got[1] != group+"="+day.String() {
		t.Fatalf("sent %v", got)
	}
}

func TestSetDisappearingTimerErrors(t *testing.T) {
	b, g, clk := newGroupFake(t)
	ctx := context.Background()
	b.storeGroup(group, "G", types.EmptyJID, false, false)
	b.handleEvent(msgEvent(dm, dm, "m1", false, t0, text("hi")))
	for _, d := range []time.Duration{-day, time.Hour, 2 * day, 365 * day} {
		if err := b.SetDisappearingTimer(ctx, dm, d); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("timer %v: %v", d, err)
		}
	}
	for _, bad := range []string{"", "garbage", "x@@", "@g.us", strings.Repeat("1", 10*1024) + "@g.us"} {
		if err := b.SetDisappearingTimer(ctx, bad, 0); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("chat %.30q: %v", bad, err)
		}
	}
	for _, unsup := range []string{"1@newsletter", "status@broadcast", "1@broadcast", "1@bot"} {
		if err := b.SetDisappearingTimer(ctx, unsup, 0); !errors.Is(err, model.ErrUnsupported) {
			t.Errorf("chat %s: %v", unsup, err)
		}
	}
	if err := b.SetDisappearingTimer(ctx, "404@s.whatsapp.net", 0); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown chat: %v", err)
	}
	if len(g.timers()) != 0 {
		t.Fatal("network used for rejected input")
	}
	// Server errors map to the sentinels.
	for _, c := range []struct {
		err  error
		want error
	}{
		{whatsmeow.ErrIQForbidden, model.ErrNotAllowed},
		{whatsmeow.ErrIQNotAuthorized, model.ErrNotAllowed},
		{whatsmeow.ErrNotInGroup, model.ErrNotAllowed},
		{whatsmeow.ErrIQNotFound, model.ErrNotFound},
		{whatsmeow.ErrGroupNotFound, model.ErrNotFound},
		{whatsmeow.ErrIQBadRequest, model.ErrInvalid},
		{fmt.Errorf("x: %w", whatsmeow.ErrInvalidDisappearingTimer), model.ErrInvalid},
	} {
		g.disappearing = func(context.Context, types.JID, time.Duration, time.Time) error { return c.err }
		err := b.SetDisappearingTimer(ctx, group, day)
		if !errors.Is(err, c.want) || !errors.Is(err, c.err) {
			t.Errorf("%v -> %v", c.err, err)
		}
	}
	boom := errors.New("timeout")
	g.disappearing = func(context.Context, types.JID, time.Duration, time.Time) error { return boom }
	if err := b.SetDisappearingTimer(ctx, dm, day); err != boom {
		t.Fatalf("other error: %v", err)
	}
	if evs := ofType(drain(b), model.EventGroupUpdate); len(evs) != 0 {
		t.Fatalf("events after failures %+v", evs)
	}
	g.disappearing = nil
	// Cached details rule a change out.
	n := len(g.timers())
	b.admins().setFromInfo(group, model.GroupInfo{JID: group, SelfIsMember: false}, clk.now())
	if err := b.SetDisappearingTimer(ctx, group, day); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("not a member: %v", err)
	}
	b.admins().setFromInfo(group, model.GroupInfo{JID: group, SelfIsMember: true, Locked: true}, clk.now())
	if err := b.SetDisappearingTimer(ctx, group, day); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("locked: %v", err)
	}
	if len(g.timers()) != n {
		t.Fatal("network used for refused changes")
	}
	b.admins().setFromInfo(group, model.GroupInfo{JID: group, SelfIsMember: true, SelfIsAdmin: true, Locked: true}, clk.now())
	if err := b.SetDisappearingTimer(ctx, group, day); err != nil {
		t.Fatalf("admin of locked group: %v", err)
	}
	// Client, session and context failures.
	setClient(b, g.fakeWA)
	if err := b.SetDisappearingTimer(ctx, dm, day); !errors.Is(err, model.ErrUnsupported) {
		t.Fatalf("plain client: %v", err)
	}
	u, _ := newTestBackend(t)
	u.handleEvent(msgEvent(dm, dm, "m1", false, t0, text("hi")))
	if err := u.SetDisappearingTimer(ctx, dm, day); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := b.SetDisappearingTimer(cancelled, dm, day); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	_ = u.st().Close() // a broken store
	if err := u.SetDisappearingTimer(ctx, dm, day); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Fatalf("store failure: %v", err)
	}
	_ = b.Close()
	if err := b.SetDisappearingTimer(ctx, dm, day); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func ephemeralSetting(secs uint32) *waE2E.Message {
	return &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_EPHEMERAL_SETTING.Enum(),
		EphemeralExpiration: proto.Uint32(secs)}}
}

func withExpiration(secs uint32) []*waE2E.Message {
	ci := func() *waE2E.ContextInfo { return &waE2E.ContextInfo{Expiration: proto.Uint32(secs)} }
	return []*waE2E.Message{
		{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("x"), ContextInfo: ci()}},
		{ImageMessage: &waE2E.ImageMessage{ContextInfo: ci()}},
		{VideoMessage: &waE2E.VideoMessage{ContextInfo: ci()}},
		{AudioMessage: &waE2E.AudioMessage{ContextInfo: ci()}},
		{DocumentMessage: &waE2E.DocumentMessage{ContextInfo: ci()}},
		{StickerMessage: &waE2E.StickerMessage{ContextInfo: ci()}},
	}
}

func TestTrackDisappearing(t *testing.T) {
	tm := dmTimersOf(&session{})
	if trackDisappearing(tm, jid(group), ephemeralSetting(86400)) || trackDisappearing(tm, jid(dm), nil) ||
		trackDisappearing(tm, jid(dm), revokeOf("x")) || trackDisappearing(tm, jid(dm), text("plain")) {
		t.Fatal("tracked something that is not a timer")
	}
	if !trackDisappearing(tm, jid(dm), ephemeralSetting(604800)) || tm.get(dm) != 7*day {
		t.Fatal("setting")
	}
	if trackDisappearing(tm, jid(dm), ephemeralSetting(604800)) {
		t.Fatal("unchanged reported as change")
	}
	if !trackDisappearing(tm, jid(dm), ephemeralSetting(0)) || tm.get(dm) != 0 {
		t.Fatal("off")
	}
	for i, m := range withExpiration(86400) {
		chat := fmt.Sprintf("%d@s.whatsapp.net", 100+i)
		if !trackDisappearing(tm, jid(chat), m) || tm.get(chat) != day {
			t.Errorf("content %d", i)
		}
	}
	if contextInfoOf(nil) != nil || contextInfoOf(text("x")) != nil {
		t.Fatal("context info of plain messages")
	}
	if trackDisappearing(tm, jid("200@lid"), withExpiration(0)[0]) {
		t.Fatal("zero expiration turned the timer on")
	}
}

func TestDisappearingFromEvents(t *testing.T) {
	b, _, _ := newGroupFake(t)
	b.handleEvent(msgEvent("111@lid", "111@lid", "e1", false, t0, ephemeralSetting(7776000)))
	if b.dmTimers().get("999@s.whatsapp.net") != 90*day {
		t.Fatal("live setting not tracked")
	}
	b.handleEvent(msgEvent(dm, dm, "m1", false, t0, text("hi")))
	drain(b)
	b.handleEvent(msgEvent(dm, "777@s.whatsapp.net", "e2", true, t0, ephemeralSetting(86400))) // our other device
	if evs := ofType(drain(b), model.EventChatUpdate); len(evs) != 1 || evs[0].ChatID != dm {
		t.Fatalf("chat update %+v", evs)
	}
	hist := &events.HistorySync{Data: &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{
		{ID: proto.String("444@s.whatsapp.net"), EphemeralExpiration: proto.Uint32(604800)},
		{ID: proto.String("445@s.whatsapp.net")},                                           // no setting
		{ID: proto.String(group), EphemeralExpiration: proto.Uint32(86400)},                // groups: from GroupDetails
		{ID: proto.String("1:x@s.whatsapp.net"), EphemeralExpiration: proto.Uint32(86400)}, // garbage
		{ID: proto.String("111@lid"), EphemeralExpiration: proto.Uint32(0)},                // turned off
		nil,
	}}}
	b.disappearingFromHistory(b.cur(), nil)
	b.handleEvent(hist)
	tm := b.dmTimers()
	if tm.get("444@s.whatsapp.net") != 7*day || tm.get("445@s.whatsapp.net") != 0 || tm.get(group) != 0 || tm.get("999@s.whatsapp.net") != 0 {
		t.Fatalf("history timers %+v", tm.m)
	}
	if _, ok := tm.m["445@s.whatsapp.net"]; ok {
		t.Fatal("conversation without a setting recorded")
	}
}
