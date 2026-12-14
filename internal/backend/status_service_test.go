package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

const statusChatJID = model.StatusBroadcastJID

func statusMsg(id, sender string, at time.Time) model.Message {
	return model.Message{ID: id, ChatID: statusChatJID, SenderID: sender, At: at, Kind: model.KindText, Text: id}
}

func statusSummary(gs []model.StatusGroup) string {
	var parts []string
	for _, g := range gs {
		parts = append(parts, g.SenderID+"("+g.Name+"):"+galleryIDList(g.Updates))
	}
	return strings.Join(parts, " ")
}

func TestGroupStatuses(t *testing.T) {
	now := t0
	name := func(j string) string { return "N" + strings.Split(j, "@")[0] }
	a, b, c := "1@s.whatsapp.net", "2@s.whatsapp.net", "3@lid"
	with := func(m model.Message, f func(*model.Message)) model.Message { f(&m); return m }
	msgs := []model.Message{
		statusMsg("a2", a, now.Add(-time.Hour)),
		statusMsg("a1", a, now.Add(-2*time.Hour)),
		statusMsg("edge", a, now.Add(-statusWindow)), // exactly 24 h old: gone
		statusMsg("in", a, now.Add(-statusWindow+time.Second)),
		statusMsg("b1", b, now.Add(-30*time.Minute)),
		with(statusMsg("own", "777@s.whatsapp.net", now), func(m *model.Message) { m.FromMe = true }),
		with(statusMsg("del", b, now), func(m *model.Message) { m.Deleted = true }),
		with(statusMsg("uns", b, now), func(m *model.Message) { m.Kind = model.KindUnsupported }),
		with(statusMsg("kdel", b, now), func(m *model.Message) { m.Kind = model.KindDeleted }),
		with(statusMsg("pin", b, now), func(m *model.Message) { m.Kind = model.KindPinNotice }),
		statusMsg("nosender", "", now),
		with(statusMsg("c1", c, now.Add(-time.Hour)), func(m *model.Message) { m.SenderName, m.Seq = "Push", 2 }),
		with(statusMsg("c0", c, now.Add(-time.Hour)), func(m *model.Message) { m.Seq = 1 }),
		with(statusMsg("cz", c, now.Add(-time.Hour)), func(m *model.Message) { m.Seq = 3 }),
	}
	in := append([]model.Message(nil), msgs...)
	got := groupStatuses(msgs, now, name)
	want := "2@s.whatsapp.net(N2):b1 1@s.whatsapp.net(N1):in,a1,a2 3@lid(N3):c0,c1,cz"
	if s := statusSummary(got); s != want {
		t.Fatalf("got  %s\nwant %s", s, want)
	}
	if !got[0].LastAt.Equal(now.Add(-30*time.Minute)) || !got[1].LastAt.Equal(now.Add(-time.Hour)) {
		t.Fatalf("LastAt %v %v", got[0].LastAt, got[1].LastAt)
	}
	if got[2].Updates[1].SenderName != "Push" || got[2].Updates[0].SenderName != "N3" {
		t.Fatalf("sender names %+v", got[2].Updates)
	}
	for i := range msgs {
		if msgs[i].SenderName != in[i].SenderName {
			t.Fatal("input modified")
		}
	}
	if g := groupStatuses(nil, now, name); len(g) != 0 {
		t.Fatalf("empty %+v", g)
	}
	// Equal LastAt: by sender.
	tie := groupStatuses([]model.Message{statusMsg("y", b, now), statusMsg("x", a, now)}, now.Add(time.Minute), name)
	if statusSummary(tie) != "1@s.whatsapp.net(N1):x 2@s.whatsapp.net(N2):y" {
		t.Fatalf("tie %s", statusSummary(tie))
	}
	// Multibyte names pass through.
	uni := groupStatuses([]model.Message{statusMsg("u", a, now)}, now, func(string) string { return "İsmail 😀 हिन्दी" })
	if uni[0].Name != "İsmail 😀 हिन्दी" {
		t.Fatalf("name %q", uni[0].Name)
	}
}

func saveStatuses(t *testing.T, b *Backend, n int, sender string, newest time.Time) {
	t.Helper()
	for i := range n {
		if err := b.st().SaveMessage(statusMsg(fmt.Sprintf("%s-%05d", sender, i), sender, newest.Add(-time.Duration(i)*time.Second))); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStatusUpdatesPaging(t *testing.T) {
	ctx := context.Background()
	b, _ := newTestBackend(t)
	now := t0
	b.now = func() time.Time { return now }
	if gs, err := b.StatusUpdates(ctx); err != nil || len(gs) != 0 {
		t.Fatalf("empty: %+v %v", gs, err)
	}
	// 250 recent from 555, 300 older than the window from 999.
	saveStatuses(t, b, 250, dm, now.Add(-time.Minute))
	saveStatuses(t, b, 300, "999@s.whatsapp.net", now.Add(-25*time.Hour))
	var enriched int
	withEnricher(t, "zz-status-test", func(_ *Backend, chatID string, msgs []model.Message) {
		if chatID != statusChatJID {
			t.Errorf("chat %s", chatID)
		}
		enriched += len(msgs)
		for i := range msgs {
			msgs[i].Media = &model.Media{}
		}
	})
	gs, err := b.StatusUpdates(ctx)
	if err != nil || len(gs) != 1 || gs[0].SenderID != dm || len(gs[0].Updates) != 250 || gs[0].Name != "Five" {
		t.Fatalf("groups %d %v", len(gs), err)
	}
	u := gs[0].Updates
	if u[0].ID != dm+"-00249" || u[249].ID != dm+"-00000" || u[0].Media == nil || enriched != 250 {
		t.Fatalf("order/enrich %s %s %d", u[0].ID, u[249].ID, enriched)
	}
	// Page cap: at most statusMaxPages*statusPage messages are read.
	saveStatuses(t, b, statusMaxPages*statusPage+300, "1@s.whatsapp.net", now)
	gs, err = b.StatusUpdates(ctx)
	total := 0
	for _, g := range gs {
		total += len(g.Updates)
	}
	if err != nil || total != statusMaxPages*statusPage {
		t.Fatalf("capped total %d %v", total, err)
	}
}

func TestStatusUpdatesErrors(t *testing.T) {
	ctx := context.Background()
	b, _ := newTestBackend(t)
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.StatusUpdates(cctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	breakStore(t, b)
	if _, err := b.StatusUpdates(ctx); err == nil {
		t.Fatal("broken store")
	}
	_ = b.Close()
	if _, err := b.StatusUpdates(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func statusEvents(b *Backend) []model.Event { return ofType(drain(b), model.EventStatusUpdate) }

func TestStatusHook(t *testing.T) {
	b, _ := newTestBackend(t)
	now := t0.Add(time.Hour)
	b.now = func() time.Time { return now }
	withEnricher(t, "zz-status-hook", func(_ *Backend, _ string, msgs []model.Message) {
		for i := range msgs {
			msgs[i].Media = &model.Media{}
		}
	})
	b.handleEvent(msgEvent(statusChatJID, dm, "s1", false, t0, text("hello 😀")))
	evs := statusEvents(b)
	if len(evs) != 1 || evs[0].ChatID != statusChatJID || evs[0].Message == nil || evs[0].Message.ID != "s1" ||
		evs[0].Message.SenderName != "Five" || evs[0].Message.Media == nil || evs[0].Message.Text != "hello 😀" {
		t.Fatalf("events %+v", evs)
	}
	// Redelivery: no second announcement.
	b.handleEvent(msgEvent(statusChatJID, dm, "s1", false, t0, text("hello 😀")))
	// Own, revoke, reaction, empty content, other chats, old statuses: nothing.
	b.handleEvent(msgEvent(statusChatJID, "777@s.whatsapp.net", "own", true, t0, text("mine")))
	b.handleEvent(msgEvent(statusChatJID, dm, "rv", false, t0, revokeOf("s1")))
	b.handleEvent(msgEvent(statusChatJID, dm, "re", false, t0, &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: mkey("s1"), Text: proto.String("👍")}}))
	b.handleEvent(msgEvent(statusChatJID, dm, "empty", false, t0, &waE2E.Message{}))
	b.handleEvent(msgEvent(dm, dm, "direct", false, t0, text("not a status")))
	b.handleEvent(msgEvent(group, dm, "grp", false, t0, text("not a status")))
	b.handleEvent(msgEvent(statusChatJID, dm, "old", false, now.Add(-statusWindow), text("expired")))
	b.handleEvent(&events.Connected{})
	if evs := statusEvents(b); len(evs) != 0 {
		t.Fatalf("unexpected %+v", evs)
	}
	// A deleted (revoked) status that is redelivered is not announced.
	b.handleEvent(msgEvent(statusChatJID, dm, "s1", false, t0, text("again")))
	if evs := statusEvents(b); len(evs) != 0 {
		t.Fatalf("deleted announced %+v", evs)
	}
	// Not stored (broken store): nothing; a session without a store: nothing.
	statusHook(b, &session{}, msgEvent(statusChatJID, dm, "x", false, t0, text("x")))
	breakStore(t, b)
	b.handleEvent(msgEvent(statusChatJID, dm, "s2", false, t0, text("lost")))
	if evs := statusEvents(b); len(evs) != 0 {
		t.Fatalf("unstored announced %+v", evs)
	}
}

func TestStatusSeenCap(t *testing.T) {
	s := &statusSeen{ids: map[string]bool{}}
	for i := range statusSeenCap + 1 {
		if !s.first(fmt.Sprint(i)) {
			t.Fatalf("%d not first", i)
		}
	}
	if s.first(fmt.Sprint(statusSeenCap)) {
		t.Fatal("recent ID forgotten")
	}
	if !s.first("0") {
		t.Fatal("oldest ID kept beyond the cap")
	}
	if len(s.ids) != statusSeenCap || len(s.order) != statusSeenCap {
		t.Fatalf("size %d/%d", len(s.ids), len(s.order))
	}
}

func TestStatusBlockedSenders(t *testing.T) {
	ctx := context.Background()
	b, bf := newBlockFake(t, blockList("h1", blkLID, blkPN))
	now := t0.Add(time.Hour)
	b.now = func() time.Time { return now }
	for _, m := range []model.Message{statusMsg("blk", blkPN, t0), statusMsg("blklid", blkLID, t0), statusMsg("ok", dm, t0)} {
		if err := b.st().SaveMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	senders := func() string {
		t.Helper()
		gs, err := b.StatusUpdates(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, g := range gs {
			out = append(out, g.SenderID)
		}
		return strings.Join(out, ",")
	}
	// Blocklist not loaded: no filter and no network.
	if got := senders(); !strings.Contains(got, blkPN) || !strings.Contains(got, blkLID) || !strings.Contains(got, dm) {
		t.Fatalf("unloaded: %s", got)
	}
	b.handleEvent(msgEvent(statusChatJID, blkPN, "live0", false, t0, text("before load")))
	if evs := statusEvents(b); len(evs) != 1 || evs[0].Message.ID != "live0" {
		t.Fatalf("unloaded hook %+v", evs)
	}
	if bf.count("GetBlocklist") != 0 {
		t.Fatal("status read fetched the blocklist")
	}
	loadBlocks(t, b)
	// Loaded: both forms of the blocked user are filtered, from the cache only.
	if got := senders(); got != dm {
		t.Fatalf("loaded: %s", got)
	}
	b.handleEvent(msgEvent(statusChatJID, blkPN, "live1", false, t0, text("blocked")))
	b.handleEvent(msgEvent(statusChatJID, blkLID, "live2", false, t0, text("blocked lid")))
	b.handleEvent(msgEvent(statusChatJID, dm, "live3", false, t0, text("fine")))
	if evs := statusEvents(b); len(evs) != 1 || evs[0].Message.ID != "live3" {
		t.Fatalf("loaded hook %+v", evs)
	}
	if bf.count("GetBlocklist") != 1 {
		t.Fatalf("%d blocklist fetches", bf.count("GetBlocklist"))
	}
	if b.statusSenderBlocked(b.blocks(), "x@@") {
		t.Fatal("unparsable sender blocked")
	}
}
