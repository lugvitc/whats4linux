package backend

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
)

// blockLoaded installs a loaded blocklist holding the given PN JIDs.
func blockLoaded(t *testing.T, b *Backend, pns ...string) {
	t.Helper()
	pairs := make([]string, 0, 2*len(pns))
	for _, pn := range pns {
		pairs = append(pairs, "", pn)
	}
	set, dhash := blockSet(blockList("h", pairs...), b.canon)
	blocksOf(b.cur()).replace(set, dhash)
}

// seedCard stores a business card message (a reply button "yes") in chat.
func seedCard(t *testing.T, b *Backend, chat, id string) {
	t.Helper()
	seedRow(t, b, model.Message{ID: id, ChatID: chat, SenderID: actPeer, At: t0, Kind: model.KindText, Text: "card", Status: model.StatusRead})
	card := model.BusinessCard{Format: model.CardButtons, Actions: []model.CardAction{{Kind: model.ActionReply, Label: "Yes", ID: "yes"}}}
	if err := b.st().SaveBusinessCard(chat, id, card); err != nil {
		t.Fatal(err)
	}
	drain(b)
}

// TestBusinessReplyChatKinds pins M2: replies go only to direct chats
// (phone number or LID) and groups; never to channels, status, broadcast
// lists or a community's parent group.
func TestBusinessReplyChatKinds(t *testing.T) {
	b, _, sends, _ := newBizFake(t)
	ctx := context.Background()
	const parent = "120363000000000099@g.us"
	b.storeGroup(parent, "Community", types.EmptyJID, true, false)
	for _, chat := range []string{"123456@newsletter", "status@broadcast", "1700000000@broadcast", parent, "1@bot"} {
		seedCard(t, b, chat, "m1")
		if _, err := b.SendBusinessReply(ctx, chat, "m1", 0, "yes"); !errors.Is(err, model.ErrNotAllowed) {
			t.Errorf("%s: %v, want ErrNotAllowed", chat, err)
		}
	}
	if n := len(sends.all()); n != 0 {
		t.Fatalf("refused replies sent %d messages", n)
	}
	// Groups (plan §6), direct and LID chats still take replies.
	seedCard(t, b, actGroup, "g1")
	if _, err := b.SendBusinessReply(ctx, actGroup, "g1", 0, "yes"); err != nil {
		t.Fatalf("group reply: %v", err)
	}
	seedCard(t, b, "4242@lid", "l1")
	if _, err := b.SendBusinessReply(ctx, "4242@lid", "l1", 0, "yes"); err != nil {
		t.Fatalf("LID reply: %v", err)
	}
	if _, err := b.SendBusinessReply(ctx, fake.BusinessChatID, fake.BizMsgButtons, 0, "yes"); err != nil {
		t.Fatalf("direct reply: %v", err)
	}
}

// TestActionsRefuseBlockedChat pins M4: with the contact blocked, a
// business reply, a reaction, an edit, a pin and a plain send are refused
// locally (ErrNotAllowed) and nothing is sent; unblocked, they go out.
func TestActionsRefuseBlockedChat(t *testing.T) {
	b, g, sends, _ := newBizFake(t)
	ctx := context.Background()
	seed(t, b, actDM, actDM, "d1", time.Now().Add(-time.Hour), "theirs")
	seedRow(t, b, ownRow(actDM, "o1", t0.Add(-time.Minute), "mine"))
	drain(b)
	blockLoaded(t, b, actDM, fake.BusinessChatID)
	doc := upFile(t, t.TempDir(), "a.pdf", []byte("%PDF-1.4\n"))
	try := func() map[string]error {
		_, reply := b.SendBusinessReply(ctx, fake.BusinessChatID, fake.BizMsgButtons, 0, "yes")
		_, edit := b.EditMessage(ctx, actDM, "o1", "edited")
		_, send := b.SendText(ctx, actDM, "hi")
		_, with := b.SendTextWith(ctx, actDM, "hi", model.SendOptions{QuotedID: "d1"})
		_, fwd := b.ForwardMessage(ctx, actDM, "d1", []string{actDM})
		_, media := b.SendMedia(ctx, actDM, model.Attachment{Kind: model.KindDocument, Path: doc}, model.SendOptions{})
		_, card := b.SendContactCard(ctx, actDM, model.Contact{JID: "15550100@s.whatsapp.net", FullName: "Bob"})
		_, contact := b.SendContact(ctx, actDM, "Bob", "+15550100")
		return map[string]error{
			"reply": reply, "react": b.React(ctx, actDM, "d1", "👍"), "edit": edit,
			"pin": b.PinMessage(ctx, actDM, "d1", true), "send": send, "send with": with,
			"forward": fwd, "media": media, "contact card": card, "contact": contact,
		}
	}
	for name, err := range try() {
		if !errors.Is(err, model.ErrNotAllowed) {
			t.Errorf("blocked %s: %v", name, err)
		}
	}
	if n := len(sends.all()); n != 0 {
		t.Fatalf("blocked chat got %d sends", n)
	}
	if n := g.count("Upload"); n != 0 {
		t.Fatalf("blocked chat uploaded %d files", n)
	}
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("refusals published %+v", evs)
	}
	// The LID form of a blocked contact is refused too.
	lid, ok := lidForPN(b.ctx, b.lidMap(), jid(actPeer))
	if !ok {
		t.Fatal("no LID mapping for the peer")
	}
	blockLoaded(t, b, actPeer)
	if err := b.React(ctx, lid.String(), "x", "👍"); !errors.Is(err, model.ErrNotAllowed) {
		t.Errorf("blocked LID chat: %v", err)
	}
	blockLoaded(t, b)
	for name, err := range try() {
		if err != nil {
			t.Errorf("unblocked %s: %v", name, err)
		}
	}
}

// TestForwardSkipsRefusedTargets: a forward to a blocked contact and a
// left group among other targets sends to the others; the refused ones
// are named in the error (ErrNotAllowed) and nothing is stored for them.
func TestForwardSkipsRefusedTargets(t *testing.T) {
	b, _, sends, _ := newBizFake(t)
	ctx := context.Background()
	seed(t, b, actDM, actDM, "d1", time.Now().Add(-time.Hour), "theirs")
	blockLoaded(t, b, fwdB)
	joinedOf(b.cur()).set(actGroup, false)
	out, err := b.ForwardMessage(ctx, actDM, "d1", []string{fwdB, actGroup, fwdC})
	if !errors.Is(err, model.ErrNotAllowed) || !strings.Contains(err.Error(), fwdB) || !strings.Contains(err.Error(), actGroup) {
		t.Fatalf("err = %v", err)
	}
	all := sends.all()
	if len(out) != 1 || out[0].ChatID != fwdC || len(all) != 1 || all[0].to.String() != fwdC {
		t.Fatalf("out %+v sends %+v", out, all)
	}
	for _, chat := range []string{fwdB, actGroup} {
		if msgs, err := b.st().Messages(chat, 10, nil); err != nil || len(msgs) != 0 {
			t.Fatalf("%s stored %d (%v)", chat, len(msgs), err)
		}
	}
}

// TestActionsRefuseLeftGroup pins M4 for groups: a group the joined set
// knows we left refuses replies, reactions, edits, pins and sends.
func TestActionsRefuseLeftGroup(t *testing.T) {
	b, g, sends, _ := newBizFake(t)
	ctx := context.Background()
	seedCard(t, b, actGroup, "g1")
	seedRow(t, b, ownRow(actGroup, "o1", t0.Add(-time.Minute), "mine"))
	drain(b)
	joinedOf(b.cur()).set(actGroup, false)
	doc := upFile(t, t.TempDir(), "a.pdf", []byte("%PDF-1.4\n"))
	_, reply := b.SendBusinessReply(ctx, actGroup, "g1", 0, "yes")
	_, edit := b.EditMessage(ctx, actGroup, "o1", "edited")
	_, send := b.SendText(ctx, actGroup, "hi")
	_, fwd := b.ForwardMessage(ctx, actGroup, "g1", []string{actGroup})
	_, media := b.SendMedia(ctx, actGroup, model.Attachment{Kind: model.KindDocument, Path: doc}, model.SendOptions{})
	_, card := b.SendContactCard(ctx, actGroup, model.Contact{JID: "15550100@s.whatsapp.net", FullName: "Bob"})
	_, contact := b.SendContact(ctx, actGroup, "Bob", "+15550100")
	for name, err := range map[string]error{
		"reply": reply, "react": b.React(ctx, actGroup, "g1", "👍"), "edit": edit,
		"pin": b.PinMessage(ctx, actGroup, "g1", true), "send": send,
		"forward": fwd, "media": media, "contact card": card, "contact": contact,
	} {
		if !errors.Is(err, model.ErrNotAllowed) {
			t.Errorf("left group %s: %v", name, err)
		}
	}
	if n := len(sends.all()); n != 0 {
		t.Fatalf("left group got %d sends", n)
	}
	if n := g.count("Upload"); n != 0 {
		t.Fatalf("left group uploaded %d files", n)
	}
	// Back in the group: allowed again.
	joinedOf(b.cur()).set(actGroup, true)
	if err := b.React(ctx, actGroup, "o1", "👍"); err != nil {
		t.Fatalf("rejoined: %v", err)
	}
}

func TestGroupLeft(t *testing.T) {
	b, _, _, _ := newBizFake(t)
	s := b.cur()
	const (
		parent = "120363000000000099@g.us"
		ann    = "120363000000000098@g.us"
		other  = "120363000000000097@g.us"
	)
	if b.groupLeft(s, other) {
		t.Fatal("unknown group (no sync yet) counts as left")
	}
	joinedOf(s).replace([]*types.GroupInfo{{JID: jid(actGroup)}}, joinedOf(s).snapshot())
	if b.groupLeft(s, actGroup) || !b.groupLeft(s, other) {
		t.Fatal("after a sync: listed = joined, absent = left")
	}
	// A community's announcement group may be missing from the list
	// (L3): joined while the community row exists.
	b.storeGroup(parent, "Community", types.EmptyJID, true, false)
	b.storeGroup(ann, "Announcements", jid(parent), false, true)
	if b.groupLeft(s, ann) {
		t.Fatal("announcement group of a stored community counts as left")
	}
	joinedOf(s).set(ann, false) // we left it (event)
	if !b.groupLeft(s, ann) {
		t.Fatal("an explicit leave is ignored")
	}
	// An announcement group of a community we have no row for.
	const orphan = "120363000000000096@g.us"
	b.storeGroup(orphan, "Ann", jid("120363000000000095@g.us"), false, true)
	if !b.groupLeft(s, orphan) {
		t.Fatal("announcement group without its community row counts as joined")
	}
	if b.groupLeft(noSession, actGroup) {
		t.Fatal("no session: left")
	}
}

// TestBlockedSendLoadsList: a send before the blocklist was loaded loads
// it first (the UI's lookup may still run); a load failure lets the send
// through (the server decides).
func TestBlockedSendLoadsList(t *testing.T) {
	b, bf := newBlockFake(t, blockList("h", "", actDM))
	sends := recordSends(bf.fakeWA)
	ctx := context.Background()
	if _, err := b.SendText(ctx, actDM, "hi"); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("send before load: %v", err)
	}
	if !b.blocks().isLoaded() || len(sends.all()) != 0 {
		t.Fatal("list not loaded or message sent")
	}
	// A failing load: allowed.
	b2, bf2 := newBlockFake(t, nil)
	bf2.setGet(func(context.Context, string) (*types.Blocklist, error) { return nil, errors.New("boom") })
	sends2 := recordSends(bf2.fakeWA)
	if _, err := b2.SendText(ctx, actDM, "hi"); err != nil || len(sends2.all()) != 1 {
		t.Fatalf("send after failed load: %v (%d sends)", err, len(sends2.all()))
	}
	// A client without blocklist support: allowed.
	b3, _, _, sends3 := newActionFake(t)
	if _, err := b3.SendText(ctx, actDM, "hi"); err != nil || len(sends3.all()) != 1 {
		t.Fatalf("send without blocklist support: %v", err)
	}
}

// TestSendChecksLocalFirst: a message that is too long is refused before
// the blocklist is loaded (a load may wait up to blockLoadTimeout).
func TestSendChecksLocalFirst(t *testing.T) {
	b, bf := newBlockFake(t, blockList("h"))
	if _, err := b.SendText(context.Background(), actDM, strings.Repeat("x", maxTextBytes+1)); err == nil {
		t.Fatal("a too long message was accepted")
	}
	if n := bf.count("GetBlocklist"); n != 0 || b.blocks().isLoaded() {
		t.Fatalf("too long message loaded the blocklist (%d calls)", n)
	}
}

// TestBlocklistLoadBackoff: after a failed blocklist load, sends within
// blockRetryAfter go ahead without trying again (each try may wait up to
// blockLoadTimeout); later a send tries again. Offline does not back off
// (nothing was waited for), and a caller's cancelled context neither.
func TestBlocklistLoadBackoff(t *testing.T) {
	b, bf := newBlockFake(t, nil)
	clk := &fakeClock{t: t0}
	b.now = clk.now
	fail := true
	bf.setGet(func(context.Context, string) (*types.Blocklist, error) {
		if fail {
			return nil, errors.New("boom")
		}
		return blockList("h", "", actDM), nil
	})
	ctx := context.Background()
	if _, err := b.SendText(ctx, actDM, "one"); err != nil {
		t.Fatal(err)
	}
	if n := bf.count("GetBlocklist"); n != 1 {
		t.Fatalf("first send: %d loads", n)
	}
	clk.add(blockRetryAfter - time.Second)
	if _, err := b.SendText(ctx, actDM, "two"); err != nil {
		t.Fatal(err)
	}
	if n := bf.count("GetBlocklist"); n != 1 {
		t.Fatalf("send within the backoff loaded again (%d loads)", n)
	}
	clk.add(2 * time.Second)
	fail = false
	if _, err := b.SendText(ctx, actDM, "three"); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("send after the backoff: %v", err)
	}
	if n := bf.count("GetBlocklist"); n != 2 {
		t.Fatalf("after the backoff: %d loads", n)
	}
}

func TestBlocklistLoadNoBackoff(t *testing.T) {
	ctx := context.Background()
	t.Run("offline", func(t *testing.T) {
		b, bf := newBlockFake(t, blockList("h", "", actDM))
		bf.setConnected(false)
		if err := b.writeRefused(ctx, bf, jid(actDM)); err != nil {
			t.Fatal(err)
		}
		bf.setConnected(true)
		if err := b.writeRefused(ctx, bf, jid(actDM)); !errors.Is(err, model.ErrNotAllowed) {
			t.Fatalf("online again: %v", err)
		}
	})
	t.Run("caller cancelled", func(t *testing.T) {
		b, bf := newBlockFake(t, blockList("h", "", actDM))
		cctx, cancel := context.WithCancel(ctx)
		bf.setGet(func(c context.Context, _ string) (*types.Blocklist, error) {
			cancel()
			<-c.Done()
			return nil, c.Err()
		})
		if err := b.writeRefused(cctx, bf, jid(actDM)); err != nil {
			t.Fatal(err)
		}
		bf.setGet(func(context.Context, string) (*types.Blocklist, error) { return blockList("h", "", actDM), nil })
		if err := b.writeRefused(ctx, bf, jid(actDM)); !errors.Is(err, model.ErrNotAllowed) {
			t.Fatalf("after a cancelled load: %v", err)
		}
	})
}

func TestBlockCacheMayRetryLoad(t *testing.T) {
	c := newBlockCache()
	if !c.mayRetryLoad(t0) {
		t.Fatal("no failure yet")
	}
	c.loadFailed(t0)
	for _, tc := range []struct {
		at   time.Time
		want bool
	}{
		{t0, false}, {t0.Add(blockRetryAfter - time.Nanosecond), false},
		{t0.Add(blockRetryAfter), true}, {t0.Add(-time.Second), true}, // the clock went back
	} {
		if got := c.mayRetryLoad(tc.at); got != tc.want {
			t.Errorf("at %v: %v, want %v", tc.at.Sub(t0), got, tc.want)
		}
	}
}
