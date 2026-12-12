package fake

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestReact(t *testing.T) {
	b := newMB(t, "m3")
	old := msgOf(t, b, M3GroupID, M3MsgReacted).Reactions
	oldItems := append([]model.Reaction(nil), old.Items...)
	pos := 2 // our 🎉 in the fixture

	if err := b.React(bg, M3GroupID, M3MsgReacted, "\U0001F525"); err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, b, isType(model.EventReaction))
	if ev.ChatID != M3GroupID || ev.MessageIDs[0] != M3MsgReacted || ev.SenderID != selfJID || ev.Emoji != "\U0001F525" {
		t.Fatalf("event %+v", ev)
	}
	now := msgOf(t, b, M3GroupID, M3MsgReacted).Reactions
	if now == old || len(now.Items) != 5 || now.Items[pos].Emoji != "\U0001F525" || !now.Items[pos].FromMe {
		t.Fatalf("replace: %+v", now)
	}
	for i := range oldItems {
		if old.Items[i] != oldItems[i] {
			t.Fatal("old ReactionSet mutated")
		}
	}
	// remove ours, then remove again (no-op still announced)
	for i := 0; i < 2; i++ {
		if err := b.React(bg, M3GroupID, M3MsgReacted, ""); err != nil {
			t.Fatal(err)
		}
		if ev := waitFor(t, b, isType(model.EventReaction)); ev.Emoji != "" {
			t.Fatalf("remove event %+v", ev)
		}
		if r := msgOf(t, b, M3GroupID, M3MsgReacted).Reactions; len(r.Items) != 4 {
			t.Fatalf("after remove %d: %+v", i, r)
		}
	}
	// add on a message without reactions
	if err := b.React(bg, M3DirectID, M3MsgQuoteTarget, "\U0001F44D"); err != nil {
		t.Fatal(err)
	}
	r := msgOf(t, b, M3DirectID, M3MsgQuoteTarget).Reactions
	if len(r.Items) != 1 || r.Items[0].SenderID != selfJID {
		t.Fatalf("add: %+v", r)
	}
	// errors
	for _, e := range []string{" \U0001F44D", strings.Repeat("a", maxEmojiBytes+1), "\xff"} {
		wantErr(t, b.React(bg, M3GroupID, M3MsgReacted, e), model.ErrInvalid)
	}
	wantErr(t, b.React(bg, "nope@g.us", M3MsgReacted, "x"), model.ErrNotFound)
	wantErr(t, b.React(bg, M3GroupID, "nope", "x"), model.ErrNotFound)
	if err := b.Revoke(bg, M3DirectID, M3MsgOwnRecent); err != nil {
		t.Fatal(err)
	}
	wantErr(t, b.React(bg, M3DirectID, M3MsgOwnRecent, "x"), model.ErrNotAllowed)
}

func TestReactConcurrent(t *testing.T) {
	b := newMB(t, "m3")
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_ = b.React(bg, M3GroupID, M3MsgReactedMany, []string{"\U0001F44D", ""}[i%2])
			_, _ = b.FetchMessages(bg, M3GroupID, 50, nil)
			_, _ = b.ListPinned(bg, M3GroupID)
		}(i)
	}
	wg.Wait()
	if n := len(msgOf(t, b, M3GroupID, M3MsgReactedMany).Reactions.Items); n != 19 && n != 20 {
		t.Fatalf("reactors = %d", n)
	}
}

func TestPins(t *testing.T) {
	b := newMB(t, "m3")
	pins, err := b.ListPinned(bg, M3GroupID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pins) != 2 || pins[0].MessageID != M3MsgPinnedA || pins[1].MessageID != M3MsgPinnedB {
		t.Fatalf("fixture pins %+v", pins)
	}
	if !pins[1].ExpiresAt.Equal(pins[1].PinnedAt.Add(pinDuration)) || pins[1].SenderID != selfJID || pins[1].Text == "" {
		t.Fatalf("pin B %+v", pins[1])
	}
	if p, _ := b.ListPinned(bg, M3DirectID); len(p) != 0 {
		t.Fatalf("direct pins %+v", p)
	}
	// pin a third and a fourth: the oldest (A) is replaced
	for _, id := range []string{M3MsgReacted, M3MsgReceipts} {
		if err := b.PinMessage(bg, M3GroupID, id, true); err != nil {
			t.Fatal(err)
		}
		if ev := waitFor(t, b, isType(model.EventPinsChanged)); ev.ChatID != M3GroupID {
			t.Fatalf("event %+v", ev)
		}
	}
	pins, _ = b.ListPinned(bg, M3GroupID)
	if len(pins) != maxPins || pins[0].MessageID != M3MsgPinnedB || pins[2].MessageID != M3MsgReceipts {
		t.Fatalf("after 4 pins %+v", pins)
	}
	if !pins[2].PinnedAt.Equal(fixedNow) || !pins[2].ExpiresAt.Equal(fixedNow.Add(7*24*time.Hour)) {
		t.Fatalf("new pin times %+v", pins[2])
	}
	// re-pin B moves it to the end; unpin; unpin again is a no-op
	_ = b.PinMessage(bg, M3GroupID, M3MsgPinnedB, true)
	pins, _ = b.ListPinned(bg, M3GroupID)
	if pins[len(pins)-1].MessageID != M3MsgPinnedB || len(pins) != 3 {
		t.Fatalf("re-pin %+v", pins)
	}
	for i := 0; i < 2; i++ {
		if err := b.PinMessage(bg, M3GroupID, M3MsgPinnedB, false); err != nil {
			t.Fatal(err)
		}
	}
	if pins, _ = b.ListPinned(bg, M3GroupID); len(pins) != 2 {
		t.Fatalf("unpin %+v", pins)
	}
	wantErr(t, b.PinMessage(bg, M3GroupID, "nope", true), model.ErrNotFound)
	if _, err := b.ListPinned(bg, "nope"); err == nil {
		t.Fatal("unknown chat")
	}
	_ = b.Revoke(bg, M3DirectID, M3MsgOwnRecent)
	wantErr(t, b.PinMessage(bg, M3DirectID, M3MsgOwnRecent, true), model.ErrNotAllowed)
	if err := b.PinMessage(bg, M3DirectID, M3MsgOwnRecent, false); err != nil {
		t.Fatalf("unpin of a deleted message: %v", err)
	}
}

func TestDeleteForMe(t *testing.T) {
	b := newMB(t, "m3")
	before := allMessages(t, b, M3GroupID)
	// unknown ID: nothing removed
	wantErr(t, b.DeleteForMe(bg, M3GroupID, []string{M3MsgReacted, "nope"}), model.ErrNotFound)
	if len(allMessages(t, b, M3GroupID)) != len(before) {
		t.Fatal("partial delete")
	}
	if err := b.DeleteForMe(bg, M3GroupID, nil); err != nil {
		t.Fatal(err)
	}
	noEvent(t, b)
	if err := b.DeleteForMe(bg, M3GroupID, []string{M3MsgPinnedA, M3MsgReceipts, M3MsgPinnedA}); err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, b, isType(model.EventMessageRemoved))
	if fmt.Sprint(ev.MessageIDs) != fmt.Sprint([]string{M3MsgPinnedA, M3MsgReceipts}) || ev.ChatID != M3GroupID {
		t.Fatalf("event %+v", ev)
	}
	noEvent(t, b) // the newest message is unchanged: no chat update
	if got := allMessages(t, b, M3GroupID); len(got) != len(before)-2 {
		t.Fatalf("left %d", len(got))
	}
	if pins, _ := b.ListPinned(bg, M3GroupID); len(pins) != 1 {
		t.Fatalf("pins %+v", pins)
	}
	if _, err := b.MessageInfoOf(bg, M3GroupID, M3MsgReceipts); err == nil {
		t.Fatal("info of a removed message")
	}
	// removing the newest updates the summary
	last := before[len(before)-1]
	if err := b.DeleteForMe(bg, M3GroupID, []string{last.ID}); err != nil {
		t.Fatal(err)
	}
	cu := waitFor(t, b, isType(model.EventChatUpdate))
	if cu.Chat == nil || cu.Chat.LastMessage != before[len(before)-2].Text {
		t.Fatalf("summary %+v", cu.Chat)
	}
	// delete everything in the direct chat: empty summary
	var ids []string
	for _, m := range allMessages(t, b, M3DirectID) {
		ids = append(ids, m.ID)
	}
	if err := b.DeleteForMe(bg, M3DirectID, ids); err != nil {
		t.Fatal(err)
	}
	cu = waitFor(t, b, isType(model.EventChatUpdate))
	if cu.Chat.LastMessage != "" || cu.Chat.LastFromMe {
		t.Fatalf("empty summary %+v", cu.Chat)
	}
	if err := b.DeleteForMe(bg, "nope", []string{"x"}); err == nil {
		t.Fatal("unknown chat")
	}
	// channels are not listed: no summary event
	if err := b.DeleteForMe(bg, M3GroupID, nil); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.refreshSummaryLocked("not-listed")
	b.mu.Unlock()
}

func TestRevoke(t *testing.T) {
	b := newMB(t, "m3")
	wantErr(t, b.Revoke(bg, M3DirectID, M3MsgOwnOld), model.ErrExpired)
	wantErr(t, b.Revoke(bg, M3DirectID, M3MsgQuoteTarget), model.ErrNotAllowed)
	wantErr(t, b.Revoke(bg, M3DirectID, "nope"), model.ErrNotFound)
	if err := b.Revoke(bg, M3DirectID, M3MsgOwnRecent); err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, b, isType(model.EventMessageDeleted))
	if ev.MessageIDs[0] != M3MsgOwnRecent {
		t.Fatalf("event %+v", ev)
	}
	if cu := waitFor(t, b, isType(model.EventChatUpdate)); cu.Chat.LastKind != model.KindDeleted {
		t.Fatalf("summary %+v", cu.Chat)
	}
	m := msgOf(t, b, M3DirectID, M3MsgOwnRecent)
	if !m.Deleted || m.Kind != model.KindDeleted || m.Text != "" || m.Entities != nil {
		t.Fatalf("revoked %+v", m)
	}
	if err := b.Revoke(bg, M3DirectID, M3MsgOwnRecent); err != nil {
		t.Fatalf("second revoke: %v", err)
	}
	noEvent(t, b)
	// admin revokes someone else's message in a group; pin and aux are dropped
	if err := b.Revoke(bg, M3GroupID, M3MsgReacted); err != nil {
		t.Fatal(err)
	}
	if m := msgOf(t, b, M3GroupID, M3MsgReacted); m.Reactions != nil {
		t.Fatal("aux kept")
	}
	if err := b.Revoke(bg, M3GroupID, M3MsgPinnedA); err != nil { // 23 h old, Kavya's: admin may
		t.Fatal(err)
	}
	if pins, _ := b.ListPinned(bg, M3GroupID); len(pins) != 1 || pins[0].MessageID != M3MsgPinnedB {
		t.Fatalf("pins after revoke %+v", pins)
	}
	wantErr(t, b.Revoke(bg, M3GroupID, "m3-g-01"), model.ErrExpired)
	// not admin: Photo Club in m4
	b4 := newMB(t, "m4")
	wantErr(t, b4.Revoke(bg, M4GroupID, "m4-g-02"), model.ErrNotAllowed)
}

func TestMessageInfoOf(t *testing.T) {
	b := newMB(t, "m3")
	info, err := b.MessageInfoOf(bg, M3GroupID, M3MsgReceipts)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[model.MessageStatus]int{}
	for _, r := range info.Recipients {
		counts[r.Status]++
		if r.Name == "" || r.JID == "" {
			t.Errorf("recipient %+v", r)
		}
		if r.Status == model.StatusPlayed && (r.PlayedAt.IsZero() || r.ReadAt.IsZero()) {
			t.Errorf("played %+v", r)
		}
		if r.Status == model.StatusSent && !r.DeliveredAt.IsZero() {
			t.Errorf("sent %+v", r)
		}
	}
	if len(info.Recipients) != 6 || counts[model.StatusRead] != 2 || counts[model.StatusPlayed] != 1 || counts[model.StatusDelivered] != 2 || counts[model.StatusSent] != 1 {
		t.Fatalf("recipients %+v", info.Recipients)
	}
	if info.Status != model.StatusSent || !info.SentAt.Equal(msgOf(t, b, M3GroupID, M3MsgReceipts).At) {
		t.Fatalf("info %+v", info)
	}
	info.Recipients[0].Name = "mutated"
	again, _ := b.MessageInfoOf(bg, M3GroupID, M3MsgReceipts)
	if again.Recipients[0].Name == "mutated" {
		t.Fatal("receipts shared")
	}
	// derived from the aggregate status
	info, err = b.MessageInfoOf(bg, M3GroupID, M3MsgPinnedB)
	if err != nil || len(info.Recipients) != 6 || info.Recipients[0].ReadAt.IsZero() {
		t.Fatalf("derived %+v %v", info, err)
	}
	b.mu.Lock()
	i, _ := b.msgIndexLocked(M3GroupID, M3MsgPinnedB)
	b.msgs[M3GroupID][i].Status = model.StatusFailed
	b.mu.Unlock()
	info, _ = b.MessageInfoOf(bg, M3GroupID, M3MsgPinnedB)
	if !info.Recipients[0].DeliveredAt.IsZero() {
		t.Fatalf("failed %+v", info.Recipients[0])
	}
	// direct: nil recipients
	info, err = b.MessageInfoOf(bg, M3DirectID, M3MsgReply)
	if err != nil || info.Recipients != nil {
		t.Fatalf("direct %+v %v", info, err)
	}
	_, err = b.MessageInfoOf(bg, M3DirectID, M3MsgQuoteTarget)
	wantErr(t, err, model.ErrNotAllowed)
	_, err = b.MessageInfoOf(bg, M3DirectID, "nope")
	wantErr(t, err, model.ErrNotFound)
}

func TestSendTextWith(t *testing.T) {
	b := newMB(t, "m3")
	m, err := b.SendTextWith(bg, M3DirectID, "on *it*", model.SendOptions{QuotedID: M3MsgQuoteTarget})
	if err != nil {
		t.Fatal(err)
	}
	if m.ReplyToID != M3MsgQuoteTarget || m.ReplyToSender != M3DirectID || m.Quote == nil || m.Quote.Text == "" || m.Quote.FromMe || m.Text != "on it" {
		t.Fatalf("reply %+v", m)
	}
	ev := waitFor(t, b, isType(model.EventNewMessage))
	if ev.Message.ID != m.ID || ev.Message.Quote != m.Quote || ev.Message.Status != model.StatusPending {
		t.Fatalf("echo %+v", ev.Message)
	}
	waitFor(t, b, isType(model.EventMessageStatus))
	// quote of an own media message carries its thumbnail
	b4 := newMB(t, "m4")
	m, err = b4.SendTextWith(bg, M4ChatID, "nice", model.SendOptions{QuotedID: M4MsgDoc})
	if err != nil || m.Quote.FileName != "Quarterly_Report_Q3_2026.pdf" {
		t.Fatalf("doc quote %+v %v", m.Quote, err)
	}
	m, _ = b4.SendTextWith(bg, M4ChatID, "nice", model.SendOptions{QuotedID: M4MsgImage})
	if m.Quote.ThumbPath == "" {
		t.Fatal("image quote without thumbnail")
	}
	// plain send
	m, err = b.SendTextWith(bg, M3DirectID, "plain", model.SendOptions{})
	if err != nil || m.Quote != nil || m.ReplyToID != "" {
		t.Fatalf("plain %+v %v", m, err)
	}
	_, err = b.SendTextWith(bg, M3DirectID, "x", model.SendOptions{QuotedID: "nope"})
	wantErr(t, err, model.ErrNotFound)
	_, err = b.SendTextWith(bg, "nope", "x", model.SendOptions{})
	wantErr(t, err, model.ErrNotFound)
	for _, bad := range []string{"", "   ", strings.Repeat("a", maxTextBytes+1)} {
		if _, err := b.SendTextWith(bg, M3DirectID, bad, model.SendOptions{}); err == nil {
			t.Errorf("accepted %q", bad[:min(len(bad), 8)])
		}
	}
}

func TestLinkPreviewImagePath(t *testing.T) {
	b := newMB(t, "m3")
	p, err := b.LinkPreviewImagePath(bg, M3DirectID, M3MsgLink)
	if err != nil || !strings.HasSuffix(p, "m3-link-thumb.png") {
		t.Fatalf("%q %v", p, err)
	}
	if p, err := b.LinkPreviewImagePath(bg, M3DirectID, M3MsgLinkNoThumb); p != "" || err != nil {
		t.Fatalf("no thumb %q %v", p, err)
	}
	_, err = b.LinkPreviewImagePath(bg, M3DirectID, M3MsgReply)
	wantErr(t, err, model.ErrNotFound)
	_, err = b.LinkPreviewImagePath(bg, M3DirectID, "nope")
	wantErr(t, err, model.ErrNotFound)
}

func TestM3Fixtures(t *testing.T) {
	b := newMB(t, "m3")
	q := msgOf(t, b, M3DirectID, M3MsgReplyMissing).Quote
	if q == nil || !q.Missing || q.Text == "" || !q.FromMe {
		t.Fatalf("missing quote %+v", q)
	}
	r := msgOf(t, b, M3DirectID, M3MsgReply)
	if r.Quote == nil || r.Quote.MessageID != M3MsgQuoteTarget || r.ReplyToID != M3MsgQuoteTarget {
		t.Fatalf("reply %+v", r)
	}
	set := msgOf(t, b, M3GroupID, M3MsgReacted).Reactions
	emojis, ours := map[string]bool{}, 0
	for _, it := range set.Items {
		emojis[it.Emoji] = true
		if it.FromMe {
			ours++
		}
	}
	if len(set.Items) != 5 || len(emojis) != 3 || ours != 1 {
		t.Fatalf("reacted %+v", set)
	}
	many := msgOf(t, b, M3GroupID, M3MsgReactedMany).Reactions
	seen := map[string]bool{}
	for _, it := range many.Items {
		seen[it.SenderID] = true
		if n, _ := b.ContactName(bg, it.SenderID); n == "" && it.SenderID != selfJID {
			t.Errorf("reactor %s without a name", it.SenderID)
		}
	}
	if len(many.Items) != 20 || len(seen) != 20 {
		t.Fatalf("reacted many %d", len(many.Items))
	}
	if lp := msgOf(t, b, M3DirectID, M3MsgLink).LinkPreview; lp == nil || lp.Title == "" || lp.ThumbPath == "" {
		t.Fatalf("link %+v", lp)
	}
	chats, _ := b.ListChats(bg)
	if len(chats) != 27 {
		t.Fatalf("chats %d", len(chats))
	}
	// the milestone chats are the newest unpinned ones
	var unpinned []model.Chat
	for _, c := range chats {
		if !c.Pinned {
			unpinned = append(unpinned, c)
		}
	}
	if unpinned[0].ID != M3DirectID || unpinned[1].ID != M3GroupID {
		t.Fatalf("order %s %s", unpinned[0].ID, unpinned[1].ID)
	}
}
