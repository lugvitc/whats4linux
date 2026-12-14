package fake

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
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
	waitFor(t, b, isType(model.EventChatUpdate)) // the real backend always refreshes the chat
	noEvent(t, b)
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
		if (r.Name == "" && r.JID != M3LIDMemberJID) || r.JID == "" {
			t.Errorf("recipient %+v", r)
		}
		if r.Status == model.StatusPlayed && (r.PlayedAt.IsZero() || r.ReadAt.IsZero()) {
			t.Errorf("played %+v", r)
		}
		if r.Status == model.StatusSent && !r.DeliveredAt.IsZero() {
			t.Errorf("sent %+v", r)
		}
	}
	if len(info.Recipients) != 7 || counts[model.StatusRead] != 2 || counts[model.StatusPlayed] != 1 || counts[model.StatusDelivered] != 2 || counts[model.StatusSent] != 2 {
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
	if err != nil || len(info.Recipients) != 7 || info.Recipients[0].ReadAt.IsZero() {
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
	// direct: exactly one entry, the peer
	info, err = b.MessageInfoOf(bg, M3DirectID, M3MsgReply)
	if err != nil || len(info.Recipients) != 1 || info.Recipients[0].JID != M3DirectID {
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
	if len(chats) != 28 {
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

// clockBackend is an m3 backend whose clock the test moves.
func clockBackend(t *testing.T, scenario string) (*Backend, *time.Time) {
	t.Helper()
	now := fixedNow
	b := newTB(t, Options{Scenario: scenario, Seed: 1, MediaDir: t.TempDir(), StatusStep: 5 * time.Millisecond,
		Now: func() time.Time { return now }})
	return b, &now
}

func TestFakeRevokeRules(t *testing.T) {
	b := newMB(t, "m3")
	// window boundary: our message is 4 min old; move the clock instead
	b2, clock := clockBackend(t, "m3")
	at := msgOf(t, b2, M3DirectID, M3MsgOwnRecent).At
	*clock = at.Add(revokeWindow - time.Minute) // 59 h 59 m
	if err := b2.Revoke(bg, M3DirectID, M3MsgOwnRecent); err != nil {
		t.Fatalf("59h59m: %v", err)
	}
	b3, clock3 := clockBackend(t, "m3")
	*clock3 = at.Add(revokeWindow + time.Minute) // 60 h 1 m
	wantErr(t, b3.Revoke(bg, M3DirectID, M3MsgOwnRecent), model.ErrExpired)
	*clock3 = at.Add(revokeWindow) // exactly 60 h: closed, like the real backend
	wantErr(t, b3.Revoke(bg, M3DirectID, M3MsgOwnRecent), model.ErrExpired)
	// others': non-admin refused, admin allowed
	wantErr(t, b.Revoke(bg, M3DirectID, M3MsgQuoteTarget), model.ErrNotAllowed)
	if err := b.Revoke(bg, M3GroupID, M3MsgOwnOtherGroup); err != nil {
		t.Fatalf("admin revoke: %v", err)
	}
	if m := msgOf(t, b, M3GroupID, M3MsgOwnOtherGroup); !m.Deleted || m.SenderID == selfJID {
		t.Fatalf("revoked %+v", m)
	}
	// a notice and an unsent message are refused; the notice stays intact
	wantErr(t, b.Revoke(bg, M3GroupID, M3MsgPinNotice), model.ErrNotAllowed)
	if m := msgOf(t, b, M3GroupID, M3MsgPinNotice); m.Kind != model.KindPinNotice || m.Deleted {
		t.Fatalf("notice %+v", m)
	}
	pending, _ := b.SendText(bg, M3DirectID, "wait")
	wantErr(t, b.Revoke(bg, M3DirectID, pending.ID), model.ErrNotAllowed)
	b.mu.Lock()
	i, _ := b.msgIndexLocked(M3DirectID, pending.ID)
	b.msgs[M3DirectID][i].Status = model.StatusFailed
	b.mu.Unlock()
	wantErr(t, b.Revoke(bg, M3DirectID, pending.ID), model.ErrNotAllowed)
	// deleted twice: nil; context and closed backend
	if err := b.Revoke(bg, M3GroupID, M3MsgOwnOtherGroup); err != nil {
		t.Fatalf("repeat: %v", err)
	}
	wantErr(t, b.Revoke(cancelled(), M3DirectID, M3MsgOwnRecent), context.Canceled)
	wantErr(t, b.Revoke(bg, "nope", "x"), model.ErrNotFound)
	_ = b.Close()
	wantErr(t, b.Revoke(bg, M3DirectID, M3MsgOwnRecent), ErrClosed)
}

func TestFakePinNotice(t *testing.T) {
	b := newMB(t, "m3")
	chats, _ := b.ListChats(bg)
	before := chatByID(t, chats, M3GroupID)
	if err := b.PinMessage(bg, M3GroupID, M3MsgReacted, true); err != nil {
		t.Fatal(err)
	}
	nm := waitFor(t, b, isType(model.EventNewMessage))
	n := nm.Message
	if n == nil || n.Kind != model.KindPinNotice || n.ReplyToID != M3MsgReacted || n.SenderID != selfJID || !n.FromMe || n.Text != "" || n.ReplyToSender == "" {
		t.Fatalf("notice %+v", n)
	}
	waitFor(t, b, isType(model.EventPinsChanged))
	if got := msgOf(t, b, M3GroupID, n.ID); got.Kind != model.KindPinNotice {
		t.Fatalf("stored %+v", got)
	}
	chats, _ = b.ListChats(bg)
	after := chatByID(t, chats, M3GroupID)
	if after.Unread != before.Unread || after.LastKind != model.KindPinNotice {
		t.Fatalf("unread %d->%d kind %v", before.Unread, after.Unread, after.LastKind)
	}
	// notices sort last; a repeated pin adds another notice, unpin none
	if err := b.PinMessage(bg, M3GroupID, M3MsgReacted, true); err != nil {
		t.Fatal(err)
	}
	if n2 := waitFor(t, b, isType(model.EventNewMessage)).Message; n2.ID == n.ID || !n2.At.After(n.At) {
		t.Fatalf("second notice %+v", n2)
	}
	waitFor(t, b, isType(model.EventPinsChanged))
	drain(b)
	if err := b.PinMessage(bg, M3GroupID, M3MsgReacted, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, b, isType(model.EventPinsChanged))
	noEvent(t, b)
	// a notice can neither be pinned nor unpinned, and has no message info
	wantErr(t, b.PinMessage(bg, M3GroupID, n.ID, true), model.ErrNotAllowed)
	wantErr(t, b.PinMessage(bg, M3GroupID, n.ID, false), model.ErrNotAllowed)
	_, err := b.MessageInfoOf(bg, M3GroupID, n.ID)
	wantErr(t, err, model.ErrNotAllowed)
	// deleted-for-me notices work like any message
	if err := b.DeleteForMe(bg, M3GroupID, []string{n.ID}); err != nil {
		t.Fatal(err)
	}
	// context, closed
	wantErr(t, b.PinMessage(cancelled(), M3GroupID, M3MsgReacted, true), context.Canceled)
	_ = b.Close()
	wantErr(t, b.PinMessage(bg, M3GroupID, M3MsgReacted, true), ErrClosed)
}

func TestFakeDeleteForMePreview(t *testing.T) {
	b := newMB(t, "m3")
	msgs := allMessages(t, b, M3MarkedUnreadID)
	last, prev := msgs[len(msgs)-1], msgs[len(msgs)-2]
	if err := b.DeleteForMe(bg, M3MarkedUnreadID, []string{last.ID}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, b, isType(model.EventMessageRemoved))
	cu := waitFor(t, b, isType(model.EventChatUpdate))
	if cu.Chat == nil || cu.Chat.LastMessage != prev.Text || cu.Chat.LastFromMe != prev.FromMe || !cu.Chat.LastAt.Equal(prev.At) {
		t.Fatalf("preview %+v, want %q", cu.Chat, prev.Text)
	}
	// deleting everything empties the preview
	var ids []string
	for _, m := range allMessages(t, b, M3MarkedUnreadID) {
		ids = append(ids, m.ID)
	}
	if err := b.DeleteForMe(bg, M3MarkedUnreadID, ids); err != nil {
		t.Fatal(err)
	}
	waitFor(t, b, isType(model.EventMessageRemoved))
	if cu := waitFor(t, b, isType(model.EventChatUpdate)); cu.Chat.LastMessage != "" || cu.Chat.LastKind != model.KindText {
		t.Fatalf("empty preview %+v", cu.Chat)
	}
	// deleting a middle message still announces a chat update
	if err := b.DeleteForMe(bg, M3DirectID, []string{M3MsgOwnOld}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, b, isType(model.EventChatUpdate))
	wantErr(t, b.DeleteForMe(cancelled(), M3DirectID, []string{M3MsgLink}), context.Canceled)
	wantErr(t, b.DeleteForMe(bg, "nope", []string{"x"}), model.ErrNotFound)
	_ = b.Close()
	wantErr(t, b.DeleteForMe(bg, M3DirectID, []string{M3MsgLink}), ErrClosed)
}

func TestFakeMessageInfoDirect(t *testing.T) {
	b := newMB(t, "m3")
	info, err := b.MessageInfoOf(bg, M3DirectID, M3MsgReceiptsDirect)
	if err != nil || len(info.Recipients) != 1 {
		t.Fatalf("info %+v %v", info, err)
	}
	r := info.Recipients[0]
	if r.JID != M3DirectID || r.Name != "Nadia Rahman" || r.Status != model.StatusRead || r.DeliveredAt.IsZero() || !r.ReadAt.After(r.DeliveredAt) {
		t.Fatalf("peer %+v", r)
	}
	// derived for a delivered, unread message: delivered time only
	info, err = b.MessageInfoOf(bg, M3DirectID, M3MsgOwnRecent)
	if err != nil || len(info.Recipients) != 1 || info.Recipients[0].Status != model.StatusDelivered ||
		info.Recipients[0].DeliveredAt.IsZero() || !info.Recipients[0].ReadAt.IsZero() {
		t.Fatalf("derived %+v %v", info, err)
	}
	info.Recipients[0].Name = "mutated"
	if again, _ := b.MessageInfoOf(bg, M3DirectID, M3MsgOwnRecent); again.Recipients[0].Name == "mutated" {
		t.Fatal("shared slice")
	}
	_, err = b.MessageInfoOf(bg, M3DirectID, M3MsgQuoteTarget)
	wantErr(t, err, model.ErrNotAllowed)
	_, err = b.MessageInfoOf(bg, M3DirectID, "nope")
	wantErr(t, err, model.ErrNotFound)
	_, err = b.MessageInfoOf(cancelled(), M3DirectID, M3MsgOwnRecent)
	wantErr(t, err, context.Canceled)
	_ = b.Close()
	_, err = b.MessageInfoOf(bg, M3DirectID, M3MsgOwnRecent)
	wantErr(t, err, ErrClosed)
}

func TestFakeMessageInfoSorted(t *testing.T) {
	b := newMB(t, "m3")
	info, _ := b.MessageInfoOf(bg, M3GroupID, M3MsgReceipts)
	for i := 1; i < len(info.Recipients); i++ {
		a, c := info.Recipients[i-1], info.Recipients[i]
		if a.Status < c.Status || (a.Status == c.Status && latest(c).After(latest(a))) {
			t.Fatalf("unsorted %d: %+v / %+v", i, a, c)
		}
	}
}

func TestAggregateCounts(t *testing.T) {
	for _, c := range []struct {
		d, r, p, exp int
		voice        bool
		want         model.MessageStatus
	}{
		{0, 0, 0, 0, false, model.StatusSent},
		{1, 0, 0, 0, false, model.StatusDelivered}, // roster unknown: any delivered
		{0, 0, 0, -1, false, model.StatusSent},
		{0, 0, 0, 5, false, model.StatusSent},
		{4, 0, 0, 5, false, model.StatusSent},
		{5, 0, 0, 5, false, model.StatusDelivered},
		{5, 4, 0, 5, false, model.StatusDelivered},
		{5, 5, 0, 5, false, model.StatusRead},
		{5, 5, 5, 5, false, model.StatusRead}, // only voice notes are played
		{5, 5, 4, 5, true, model.StatusRead},
		{5, 5, 5, 5, true, model.StatusPlayed},
		{1, 1, 1, 1, true, model.StatusPlayed},
		{1, 1, 0, 1, true, model.StatusRead},
		{9, 9, 0, 5, false, model.StatusRead}, // more rows than members (someone left)
	} {
		if got := aggregateCounts(c.d, c.r, c.p, c.exp, c.voice); got != c.want {
			t.Errorf("%+v = %v, want %v", c, got, c.want)
		}
	}
}

func TestSimulateReceiptAggregate(t *testing.T) {
	b := newMB(t, "m3")
	id := M3MsgReceipts // aggregate Sent; 2 read, 1 played, 2 delivered, 2 sent of 7
	statusOf := func() model.MessageStatus { return msgOf(t, b, M3GroupID, id).Status }
	mem := func(i int) string { return m3Member(i) }
	// Owen and Fatima are delivered; Hiroshi and the LID member are not
	b.SimulateReceipt(M3GroupID, id, mem(5), model.StatusDelivered)
	ev := waitFor(t, b, isType(model.EventReceipt))
	if ev.ChatID != M3GroupID || ev.MessageIDs[0] != id || ev.SenderID != mem(5) || ev.NewStatus != model.StatusDelivered || ev.At.IsZero() {
		t.Fatalf("receipt %+v", ev)
	}
	noEvent(t, b) // 6 of 7 delivered: still Sent, no status event
	if statusOf() != model.StatusSent {
		t.Fatalf("status %v", statusOf())
	}
	// duplicates are silent
	b.SimulateReceipt(M3GroupID, id, mem(5), model.StatusDelivered)
	noEvent(t, b)
	// the last recipient reads before it is delivered: one row, status read
	b.SimulateReceipt(M3GroupID, id, M3LIDMemberJID, model.StatusRead)
	waitFor(t, b, isType(model.EventReceipt))
	ms := waitFor(t, b, isType(model.EventMessageStatus))
	if ms.NewStatus != model.StatusDelivered || ms.MessageIDs[0] != id {
		t.Fatalf("status event %+v", ms)
	}
	// the ticks never go backwards
	b.SimulateReceipt(M3GroupID, id, M3LIDMemberJID, model.StatusDelivered)
	waitFor(t, b, isType(model.EventReceipt)) // the missing delivered time is recorded
	noEvent(t, b)
	if statusOf() != model.StatusDelivered {
		t.Fatalf("status %v", statusOf())
	}
	// blue only when everyone has read: Owen, Fatima, Hiroshi remain
	for i, jid := range []string{mem(3), mem(4)} {
		b.SimulateReceipt(M3GroupID, id, jid, model.StatusRead)
		waitFor(t, b, isType(model.EventReceipt))
		noEvent(t, b)
		_ = i
	}
	b.SimulateReceipt(M3GroupID, id, mem(5), model.StatusRead)
	waitFor(t, b, isType(model.EventReceipt))
	if ms := waitFor(t, b, isType(model.EventMessageStatus)); ms.NewStatus != model.StatusRead {
		t.Fatalf("all read: %+v", ms)
	}
	// a played receipt on a text message counts as read only
	b.SimulateReceipt(M3GroupID, id, mem(3), model.StatusPlayed)
	noEvent(t, b)
	// info reflects the recorded receipts, first times kept
	info, _ := b.MessageInfoOf(bg, M3GroupID, id)
	for _, r := range info.Recipients {
		if r.JID == mem(5) && (r.ReadAt.IsZero() || r.DeliveredAt.IsZero()) {
			t.Errorf("recipient %+v", r)
		}
		if r.JID == M3LIDMemberJID && !r.DeliveredAt.IsZero() && r.DeliveredAt.Before(r.ReadAt) {
			t.Errorf("late delivered stamped %+v", r)
		}
	}
	// a recipient who left the group still counts as a row, never as a member
	b.SimulateReceipt(M3GroupID, id, m3Reactor(0), model.StatusRead)
	waitFor(t, b, isType(model.EventReceipt))
	if info, _ = b.MessageInfoOf(bg, M3GroupID, id); len(info.Recipients) != 8 {
		t.Fatalf("recipients %d", len(info.Recipients))
	}
}

func TestSimulateReceiptIgnored(t *testing.T) {
	b := newMB(t, "m3")
	for _, c := range []struct {
		chat, id, jid string
		st            model.MessageStatus
	}{
		{M3GroupID, M3MsgReceipts, m3Member(0), model.StatusSent},                          // not a receipt status
		{M3GroupID, M3MsgReceipts, m3Member(0), model.StatusFailed},                        //
		{M3GroupID, M3MsgReceipts, selfJID, model.StatusRead},                              // we are no recipient
		{M3GroupID, "nope", m3Member(0), model.StatusRead},                                 // unknown message
		{"nope@g.us", M3MsgReceipts, m3Member(0), model.StatusRead},                        // unknown chat
		{M3GroupID, M3MsgReacted, m3Member(0), model.StatusRead},                           // not ours
		{M3GroupID, M3MsgPinNotice, m3Member(0), model.StatusRead},                         // notice
		{M3DirectID, M3MsgReceiptsDirect, "919800077777@s.whatsapp.net", model.StatusRead}, // stranger
	} {
		b.SimulateReceipt(c.chat, c.id, c.jid, c.st)
		noEvent(t, b)
	}
	// a deleted message takes no receipts
	if err := b.Revoke(bg, M3GroupID, M3MsgPinnedB); err != nil {
		t.Fatal(err)
	}
	drain(b)
	b.SimulateReceipt(M3GroupID, M3MsgPinnedB, m3Member(0), model.StatusRead)
	noEvent(t, b)
	_ = b.Close()
	b.SimulateReceipt(M3GroupID, M3MsgReceipts, m3Member(0), model.StatusRead) // must not panic
}

func TestSimulateReceiptDirect(t *testing.T) {
	b := newMB(t, "m3")
	id := M3MsgOwnRecent // delivered
	b.SimulateReceipt(M3DirectID, id, M3DirectID, model.StatusRead)
	ev := waitFor(t, b, isType(model.EventReceipt))
	if ev.SenderID != M3DirectID || ev.NewStatus != model.StatusRead {
		t.Fatalf("receipt %+v", ev)
	}
	if ms := waitFor(t, b, isType(model.EventMessageStatus)); ms.NewStatus != model.StatusRead {
		t.Fatalf("status %+v", ms)
	}
	chats, _ := b.ListChats(bg)
	if chatByID(t, chats, M3DirectID).LastStatus != model.StatusRead {
		t.Fatal("summary not updated")
	}
	info, _ := b.MessageInfoOf(bg, M3DirectID, id)
	if len(info.Recipients) != 1 || info.Recipients[0].Status != model.StatusRead || info.Recipients[0].ReadAt.IsZero() {
		t.Fatalf("info %+v", info)
	}
	// played on a text message stays read; a voice note is played
	b.SimulateReceipt(M3DirectID, id, M3DirectID, model.StatusPlayed)
	noEvent(t, b)
	b4 := newMB(t, "m4")
	var voice string
	for _, m := range allMessages(t, b4, M4ChatID) {
		if m.FromMe && m.Media != nil && m.Media.Voice {
			voice = m.ID
		}
	}
	if voice == "" {
		t.Skip("no own voice note in m4")
	}
	b4.SimulateReceipt(M4ChatID, voice, M4ChatID, model.StatusPlayed)
	waitFor(t, b4, isType(model.EventReceipt))
	if m := msgOf(t, b4, M4ChatID, voice); m.Status != model.StatusPlayed {
		t.Fatalf("voice %v", m.Status)
	}
}

func TestGroupSendFollowsReceipts(t *testing.T) {
	b := newMB(t, "m3")
	m, err := b.SendTextWith(bg, M3GroupID, "hello team", model.SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var recv, status int
	var last model.MessageStatus
	for last != model.StatusRead {
		ev := waitFor(t, b, func(e model.Event) bool {
			return (e.Type == model.EventReceipt || e.Type == model.EventMessageStatus) && e.MessageIDs[0] == m.ID
		})
		if ev.Type == model.EventReceipt {
			recv++
			continue
		}
		status++
		last = ev.NewStatus
	}
	if recv != 14 { // 7 recipients x (delivered, read)
		t.Fatalf("receipts %d", recv)
	}
	if status != 3 { // sent, delivered (after everyone), read (after everyone)
		t.Fatalf("status events %d", status)
	}
	info, _ := b.MessageInfoOf(bg, M3GroupID, m.ID)
	if len(info.Recipients) != 7 || info.Status != model.StatusRead {
		t.Fatalf("info %+v", info)
	}
}

func TestGroupSendWithoutOtherMembers(t *testing.T) {
	b := newMB(t, "m3")
	b.mu.Lock()
	b.members[M3GroupID] = []model.Member{selfMember(true)}
	b.mu.Unlock()
	m, _ := b.SendText(bg, M3GroupID, "alone")
	for last := model.StatusPending; last != model.StatusRead; {
		last = waitFor(t, b, func(e model.Event) bool {
			return e.Type == model.EventMessageStatus && e.MessageIDs[0] == m.ID
		}).NewStatus
	}
}

func TestFakeLIDMention(t *testing.T) {
	b := newMB(t, "m3")
	lid := "237128834596345"
	m, err := b.SendTextWith(bg, M3GroupID, "ping @"+lid+" and @919800030100", model.SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range m.Entities {
		if e.Type == textfmt.Mention {
			got = append(got, e.Data)
		}
	}
	if fmt.Sprint(got) != fmt.Sprint([]string{M3LIDMemberJID, "919800030100@s.whatsapp.net"}) {
		t.Fatalf("mentions %v in %+v", got, m.Entities)
	}
	// the same digits outside that group stay a phone number
	m, err = b.SendText(bg, M3DirectID, "@"+lid)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Entities) != 1 || m.Entities[0].Data != lid+"@s.whatsapp.net" {
		t.Fatalf("direct mention %+v", m.Entities)
	}
	// the plain SendText path in the group also resolves it
	m, _ = b.SendText(bg, M3GroupID, "@"+lid)
	if len(m.Entities) != 1 || m.Entities[0].Data != M3LIDMemberJID {
		t.Fatalf("SendText mention %+v", m.Entities)
	}
	mem, _ := b.GroupMembers(bg, M3GroupID)
	found := false
	for _, mb := range mem {
		found = found || mb.JID == M3LIDMemberJID
	}
	if !found {
		t.Fatal("GroupMembers lacks the LID member")
	}
	// unknown chat, cancelled, closed
	_, err = b.SendTextWith(bg, "nope@g.us", "@"+lid, model.SendOptions{})
	wantErr(t, err, model.ErrNotFound)
	_, err = b.SendTextWith(cancelled(), M3GroupID, "x", model.SendOptions{})
	wantErr(t, err, context.Canceled)
	_ = b.Close()
	_, err = b.SendTextWith(bg, M3GroupID, "x", model.SendOptions{})
	if err == nil {
		t.Fatal("closed backend sent")
	}
}
