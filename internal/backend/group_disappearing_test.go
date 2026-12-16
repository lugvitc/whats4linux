package backend

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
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
	if evs := drain(b); len(evs) != 2 || evs[0].Type != model.EventNewMessage ||
		evs[0].Message.Kind != model.KindGroupNotice || evs[0].Message.Text != "You set disappearing messages to 7 days" ||
		evs[1].Type != model.EventChatUpdate || evs[1].ChatID != "999@s.whatsapp.net" {
		t.Fatalf("events %+v", evs)
	}
	if info, err := b.ContactDetails(ctx, "999@s.whatsapp.net"); err != nil || info.DisappearingTimer != 7*day {
		t.Fatalf("contact %+v %v", info, err)
	}
	if err := b.SetDisappearingTimer(ctx, "999@s.whatsapp.net", 0); err != nil || b.storedTimer("999@s.whatsapp.net") != 0 {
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

func ephemeralAt(secs uint32, at int64) *waE2E.Message {
	m := ephemeralSetting(secs)
	m.ProtocolMessage.EphemeralSettingTimestamp = proto.Int64(at)
	return m
}

func timerOf(t *testing.T, b *Backend, chat string) (uint32, int64) {
	t.Helper()
	secs, since, err := b.st().ChatEphemeral(chat)
	if err != nil {
		t.Fatal(err)
	}
	return secs, since
}

func TestTrackDisappearing(t *testing.T) {
	b, _, _ := newGroupFake(t)
	at := time.Unix(1000, 0)
	if b.trackDisappearing(jid(group), ephemeralSetting(86400), at) || b.trackDisappearing(jid(dm), nil, at) ||
		b.trackDisappearing(jid(dm), revokeOf("x"), at) || b.trackDisappearing(jid(dm), text("plain"), at) {
		t.Fatal("tracked something that is not a timer")
	}
	// A setting without its own timestamp counts from the message time.
	if !b.trackDisappearing(jid(dm), ephemeralSetting(604800), at) {
		t.Fatal("setting")
	}
	if secs, since := timerOf(t, b, dm); secs != 604800 || since != 1000 {
		t.Fatalf("stored %d %d", secs, since)
	}
	if b.trackDisappearing(jid(dm), ephemeralSetting(604800), at.Add(time.Second)) {
		t.Fatal("unchanged reported as change")
	}
	// An older setting (delayed delivery) never overwrites a newer one.
	if b.trackDisappearing(jid(dm), ephemeralAt(0, 500), at.Add(time.Hour)) {
		t.Fatal("older setting applied")
	}
	if !b.trackDisappearing(jid(dm), ephemeralAt(0, 2000), at) {
		t.Fatal("newer off")
	}
	if secs, since := timerOf(t, b, dm); secs != 0 || since != 2000 {
		t.Fatalf("off stored %d %d", secs, since)
	}
	// Content messages: the expiration as of their setting timestamp.
	for i, m := range withExpiration(86400) {
		chat := fmt.Sprintf("%d@s.whatsapp.net", 100+i)
		if !b.trackDisappearing(jid(chat), m, at) {
			t.Errorf("content %d", i)
		}
		if secs, since := timerOf(t, b, chat); secs != 86400 || since != 0 {
			t.Errorf("content %d stored %d %d", i, secs, since)
		}
	}
	withTS := withExpiration(0)[0]
	withTS.ExtendedTextMessage.ContextInfo.EphemeralSettingTimestamp = proto.Int64(3000)
	if !b.trackDisappearing(jid("100@s.whatsapp.net"), withTS, at) {
		t.Fatal("content turning the timer off with a setting time")
	}
	// An expiration without a setting time never overrides a known one.
	if b.trackDisappearing(jid("100@s.whatsapp.net"), withExpiration(604800)[0], at) {
		t.Fatal("untimed expiration overrode a timed setting")
	}
	if anyContextInfo(nil) != nil || anyContextInfo(text("x")) != nil {
		t.Fatal("context info of plain messages")
	}
	if b.trackDisappearing(jid("200@lid"), withExpiration(0)[0], at) {
		t.Fatal("zero expiration without a time recorded")
	}
}

func TestDisappearingFromEvents(t *testing.T) {
	b, _, _ := newGroupFake(t)
	b.handleEvent(msgEvent("111@lid", "111@lid", "e1", false, t0, ephemeralSetting(7776000)))
	if secs, since := timerOf(t, b, "999@s.whatsapp.net"); secs != 7776000 || since != t0.Unix() {
		t.Fatalf("live setting %d %d", secs, since)
	}
	b.handleEvent(msgEvent(dm, dm, "m1", false, t0, text("hi")))
	drain(b)
	b.handleEvent(msgEvent(dm, "777@s.whatsapp.net", "e2", true, t0, ephemeralSetting(86400))) // our other device
	if evs := ofType(drain(b), model.EventChatUpdate); len(evs) != 1 || evs[0].ChatID != dm {
		t.Fatalf("chat update %+v", evs)
	}
	hist := &events.HistorySync{Data: &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{
		{ID: proto.String("444@s.whatsapp.net"), EphemeralExpiration: proto.Uint32(604800), EphemeralSettingTimestamp: proto.Int64(50)},
		{ID: proto.String("445@s.whatsapp.net")},
		{ID: proto.String(group), EphemeralExpiration: proto.Uint32(86400), EphemeralSettingTimestamp: proto.Int64(60)},
		{ID: proto.String("1:x@s.whatsapp.net"), EphemeralExpiration: proto.Uint32(86400)},
		{ID: proto.String("1@newsletter"), EphemeralExpiration: proto.Uint32(86400)},
		{ID: proto.String("111@lid"), EphemeralExpiration: proto.Uint32(0), EphemeralSettingTimestamp: proto.Int64(1)}, // older than live
		nil,
	}}}
	b.handleEvent(hist)
	for chat, want := range map[string]uint32{"444@s.whatsapp.net": 604800, "445@s.whatsapp.net": 0, group: 86400,
		"999@s.whatsapp.net": 7776000, "1@newsletter": 0} {
		if secs, _ := timerOf(t, b, chat); secs != want {
			t.Errorf("history timer %s = %d, want %d", chat, secs, want)
		}
	}
	if _, err := b.st().Chat("445@s.whatsapp.net"); err == nil {
		t.Fatal("conversation without a setting created a chat")
	}
	// A group notification with the new setting and its time.
	b.handleEvent(&events.GroupInfo{JID: jid(group), Timestamp: time.Unix(70, 0),
		Ephemeral: &types.GroupEphemeral{IsEphemeral: true, DisappearingTimer: 604800}})
	if secs, since := timerOf(t, b, group); secs != 604800 || since != 70 {
		t.Fatalf("group notification %d %d", secs, since)
	}
	b.handleEvent(&events.GroupInfo{JID: jid(group), Timestamp: time.Unix(65, 0),
		Ephemeral: &types.GroupEphemeral{IsEphemeral: false}})
	if secs, _ := timerOf(t, b, group); secs != 604800 {
		t.Fatal("older group notification applied")
	}
	b.handleEvent(&events.GroupInfo{JID: jid(group), Timestamp: time.Unix(80, 0),
		Ephemeral: &types.GroupEphemeral{IsEphemeral: false, DisappearingTimer: 86400}})
	if secs, _ := timerOf(t, b, group); secs != 0 {
		t.Fatal("group turned off")
	}
}

func TestChatExpiration(t *testing.T) {
	b, g, _ := newGroupFake(t)
	b.recordTimer("999@s.whatsapp.net", 604800, 1)
	b.recordTimer(group, 86400, 1)
	for chat, want := range map[string]uint32{"999@s.whatsapp.net": 604800, "111:3@lid": 604800, group: 86400,
		dm: 0, "": 0, "garbage@@": 0, "1@newsletter": 0, "status@broadcast": 0} {
		if got := b.chatExpiration(chat); got != want {
			t.Errorf("chatExpiration(%q) = %d, want %d", chat, got, want)
		}
	}
	// A fetch stores the group's timer, so the next send carries it.
	g.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
		return &types.GroupInfo{JID: j, GroupEphemeral: types.GroupEphemeral{IsEphemeral: true, DisappearingTimer: 7776000}}, nil
	}
	if _, err := b.GroupDetails(context.Background(), group); err != nil {
		t.Fatal(err)
	}
	if got := b.chatExpiration(group); got != 7776000 {
		t.Fatalf("cached group %d", got)
	}
	if secs, _ := timerOf(t, b, group); secs != 7776000 {
		t.Fatalf("fetched group timer not stored: %d", secs)
	}
	// A newer notification from another member turning the timer off wins
	// over the (now outdated) cached group details.
	b.handleEvent(&events.GroupInfo{JID: jid(group), Timestamp: time.Now().Add(time.Hour),
		Ephemeral: &types.GroupEphemeral{IsEphemeral: false}})
	if got := b.chatExpiration(group); got != 0 {
		t.Fatalf("stale cached timer used after notification: %d", got)
	}
}

// Timers survive a restart: a new backend on the same directories reads
// them from the store.
func TestDisappearingPersistsAcrossRestart(t *testing.T) {
	withBlocker(t, nil)
	dir := t.TempDir()
	open := func() (*Backend, *groupFakeWA) {
		fk := newFakeWA().pair()
		fk.setConnected(true)
		g := &groupFakeWA{fakeWA: fk}
		b, err := newBackendWithClient(Options{ConfigDir: filepath.Join(dir, "config"), CacheDir: filepath.Join(dir, "cache"), Log: waLog.Noop}, g)
		if err != nil {
			t.Fatal(err)
		}
		b.lids = newFakeLIDs("111", "999")
		return b, g
	}
	b, _ := open()
	b.handleEvent(msgEvent(dm, dm, "m1", false, t0, text("hi")))
	if err := b.SetDisappearingTimer(context.Background(), dm, 7*day); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(msgEvent("111@lid", "111@lid", "e1", false, t0, ephemeralSetting(86400)))
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	b2, _ := open()
	defer b2.Close()
	info, err := b2.ContactDetails(context.Background(), dm)
	if err != nil || info.DisappearingTimer != 7*day {
		t.Fatalf("after restart %+v %v", info, err)
	}
	if got := b2.chatExpiration("999@s.whatsapp.net"); got != 86400 {
		t.Fatalf("LID chat after restart %d", got)
	}
}

func TestTimerStoreFailures(t *testing.T) {
	b, _, _ := newGroupFake(t)
	_ = b.st().Close()
	if b.recordTimer(dm, 1, 1) || b.storedTimer(dm) != 0 || b.recordTimer("", 1, 1) || b.storedTimer("") != 0 {
		t.Fatal("closed store")
	}
	b.fillTimer(dm, 1) // logged, no panic
	b.fillTimer("", 1)
}

// M5 integration: an untimed history value (no setting time) never
// overwrites an untimed live one (both since 0); it only fills a chat with
// no known setting.
func TestHistoryUntimedNeverOverridesLive(t *testing.T) {
	b, _, _ := newGroupFake(t)
	at := time.Unix(1000, 0)
	const live, fresh = "300@s.whatsapp.net", "301@s.whatsapp.net"
	if !b.trackDisappearing(jid(live), withExpiration(604800)[0], at) {
		t.Fatal("live untimed expiration")
	}
	hist := func(id string, secs uint32) {
		b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{
			{ID: proto.String(id), EphemeralExpiration: proto.Uint32(secs)},
		}}})
	}
	hist(live, 0)
	hist(live, 86400)
	if secs, since := timerOf(t, b, live); secs != 604800 || since != 0 {
		t.Fatalf("live untimed overwritten by history: %d %d", secs, since)
	}
	hist(fresh, 86400)
	if secs, _ := timerOf(t, b, fresh); secs != 86400 {
		t.Fatalf("history did not fill an unknown chat: %d", secs)
	}
	// A later live untimed value still wins over the filled one.
	if !b.trackDisappearing(jid(fresh), withExpiration(7776000)[0], at) {
		t.Fatal("live after fill")
	}
	if secs, _ := timerOf(t, b, fresh); secs != 7776000 {
		t.Fatalf("live after fill %d", secs)
	}
	// A timed history value still follows since-ordering.
	hist2 := &events.HistorySync{Data: &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{
		{ID: proto.String(fresh), EphemeralExpiration: proto.Uint32(0), EphemeralSettingTimestamp: proto.Int64(5)},
	}}}
	b.handleEvent(hist2)
	if secs, since := timerOf(t, b, fresh); secs != 0 || since != 5 {
		t.Fatalf("timed history %d %d", secs, since)
	}
}
