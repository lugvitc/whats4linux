package backend

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// M3 integration (T12): fixes found while integrating the message features.

// A reply's ContextInfo names the quoted sender in the form the group
// addresses members by: the LID in LID-addressed groups, like the keys of
// reactions, pins and revokes.
func TestQuotedContextLIDParticipant(t *testing.T) {
	ctx := context.Background()
	b, g, _, sends := newActionFake(t)
	seed(t, b, actGroup, actPeer, "g1", time.Now(), "theirs")
	seed(t, b, actGroup, actOwn, "g2", time.Now(), "mine")
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return lidGroupInfo(false), nil }

	if _, err := b.SendTextWith(ctx, actGroup, "re", model.SendOptions{QuotedID: "g1"}); err != nil {
		t.Fatal(err)
	}
	ci := sends.last(t).msg.GetExtendedTextMessage().GetContextInfo()
	if ci.GetParticipant() != "111@lid" || ci.GetStanzaID() != "g1" {
		t.Fatalf("reply to theirs: %v", ci)
	}
	// Our own message is named by our LID in the same group.
	if _, err := b.SendTextWith(ctx, actGroup, "re", model.SendOptions{QuotedID: "g2"}); err != nil {
		t.Fatal(err)
	}
	if ci := sends.last(t).msg.GetExtendedTextMessage().GetContextInfo(); ci.GetParticipant() != "778@lid" {
		t.Fatalf("reply to own: %v", ci)
	}
	if n := g.count("GetGroupInfo"); n != 1 {
		t.Fatalf("roster fetched %d times, want once (cached)", n)
	}

	// A PN-addressed group keeps the phone number.
	b2, g2, _, sends2 := newActionFake(t)
	seed(t, b2, actGroup, actPeer, "g1", time.Now(), "theirs")
	g2.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return pnGroupInfo(), nil }
	if _, err := b2.SendTextWith(ctx, actGroup, "re", model.SendOptions{QuotedID: "g1"}); err != nil {
		t.Fatal(err)
	}
	if ci := sends2.last(t).msg.GetExtendedTextMessage().GetContextInfo(); ci.GetParticipant() != actPeer {
		t.Fatalf("PN group reply: %v", ci)
	}
}

// reactMsg is a live reaction to target (ms = SenderTimestampMS, 0 = none).
func reactMsg(target, emoji string, ms int64) *waE2E.Message {
	r := &waE2E.ReactionMessage{Key: mkey(target), Text: proto.String(emoji)}
	if ms != 0 {
		r.SenderTimestampMS = proto.Int64(ms)
	}
	return &waE2E.Message{ReactionMessage: r}
}

// histReactions is a history conversation of group listing rs on message g1.
func histReactions(rs ...*waWeb.Reaction) *waHistorySync.Conversation {
	g := webMsgFrom("g1", group, "999@s.whatsapp.net", t0.Unix()-100, text("group msg"))
	g.Message.Reactions = rs
	return &waHistorySync.Conversation{ID: proto.String(group), Messages: []*waHistorySync.HistorySyncMsg{g}}
}

// Reaction events carry the reaction's time; history sync never overwrites
// a newer live reaction of the same sender; our own reactions are keyed by
// our canonical JID whatever form the echo carries.
func TestReactionTimesAndOwnKey(t *testing.T) {
	b, _ := newPairedFake(t)
	b.handleEvent(msgEvent(group, "999@s.whatsapp.net", "g1", false, t0, text("group msg")))
	drain(b)

	// Live reaction at 5 000 ms: stored, the event says when.
	b.handleEvent(msgEvent(group, dm, "r1", false, t0, reactMsg("g1", "👍", 5000)))
	evs := ofType(drain(b), model.EventReaction)
	if len(evs) != 1 || !evs[0].At.Equal(time.UnixMilli(5000)) || evs[0].SenderID != dm || evs[0].Emoji != "👍" {
		t.Fatalf("live event %+v", evs)
	}
	// History lists an older one (3 000) of the same sender: ignored.
	b.handleEvent(histSync(histReactions(reaction("😂", dm, false, 3000))))
	if got := reactionsOf(t, b, group, "g1"); got[dm] != "👍" {
		t.Fatalf("older history reaction overwrote the live one: %v", got)
	}
	// Same time: the live one stays.
	b.handleEvent(histSync(histReactions(reaction("😮", dm, false, 5000))))
	if got := reactionsOf(t, b, group, "g1"); got[dm] != "👍" {
		t.Fatalf("history reaction of the same time won: %v", got)
	}
	// A newer one (6 000) applies.
	b.handleEvent(histSync(histReactions(reaction("🔥", dm, false, 6000))))
	if got := reactionsOf(t, b, group, "g1"); got[dm] != "🔥" {
		t.Fatalf("newer history reaction lost: %v", got)
	}
	// A late live reaction older than the history one: ignored, no event.
	b.handleEvent(msgEvent(group, dm, "r2", false, t0, reactMsg("g1", "😢", 5500)))
	if got := reactionsOf(t, b, group, "g1"); got[dm] != "🔥" {
		t.Fatalf("older live reaction applied: %v", got)
	}
	if evs := ofType(drain(b), model.EventReaction); len(evs) != 0 {
		t.Fatalf("ignored reaction published %+v", evs)
	}
	// Without SenderTimestampMS the message time decides.
	b.handleEvent(msgEvent(group, "555@s.whatsapp.net", "r3", false, time.UnixMilli(7000), reactMsg("g1", "🎉", 0)))
	if evs := ofType(drain(b), model.EventReaction); len(evs) != 1 || !evs[0].At.Equal(time.UnixMilli(7000)) {
		t.Fatalf("untimed reaction event %+v", evs)
	}

	// Our phone reacts under our (unmapped) LID: stored and published under
	// our canonical JID, so the pill shows one entry for us.
	b.handleEvent(msgEvent(group, "778@lid", "r4", true, t0, reactMsg("g1", "❤️", 8000)))
	evs = ofType(drain(b), model.EventReaction)
	if len(evs) != 1 || evs[0].SenderID != ownPN {
		t.Fatalf("own echo event %+v", evs)
	}
	if got := reactionsOf(t, b, group, "g1"); !reflect.DeepEqual(got, map[string]string{dm: "🎉", ownPN: "❤️"}) {
		t.Fatalf("own echo stored %v", got)
	}
	// History lists our older reaction (keyed FromMe): ignored.
	b.handleEvent(histSync(histReactions(reaction("👎", "", true, 7999))))
	if got := reactionsOf(t, b, group, "g1"); got[ownPN] != "❤️" {
		t.Fatalf("older own history reaction applied: %v", got)
	}
}

// Our own React records its time too, and its event carries it.
func TestOwnReactRecordsTime(t *testing.T) {
	ctx := context.Background()
	b, _, _, sends := newActionFake(t)
	seed(t, b, actGroup, actPeer, "g1", time.Now(), "theirs")
	if err := b.React(ctx, actGroup, "g1", "👍"); err != nil {
		t.Fatal(err)
	}
	evs := ofType(drain(b), model.EventReaction)
	sentAt := time.UnixMilli(sends.last(t).msg.GetReactionMessage().GetSenderTimestampMS())
	if len(evs) != 1 || !evs[0].At.Equal(sentAt) || evs[0].SenderID != actOwn {
		t.Fatalf("own react event %+v (sent at %v)", evs, sentAt)
	}
	// A history listing older than our reaction does not undo it.
	conv := &waHistorySync.Conversation{ID: proto.String(actGroup), Messages: []*waHistorySync.HistorySyncMsg{
		webMsgFrom("g1", actGroup, actPeer, t0.Unix(), text("theirs"))}}
	conv.Messages[0].Message.Reactions = []*waWeb.Reaction{reaction("", "", true, sentAt.UnixMilli()-1)}
	b.handleEvent(histSync(conv))
	if got := reactionsOf(t, b, actGroup, "g1"); got[actOwn] != "👍" {
		t.Fatalf("history removed our newer reaction: %v", got)
	}
}

func TestReactionClockBounded(t *testing.T) {
	c := newReactionTimes(4)
	for i := range 6 {
		c.record(fmt.Sprint("k", i), int64(100+i))
	}
	if n := c.len(); n != 4 {
		t.Fatalf("len %d, want 4", n)
	}
	// The oldest keys were evicted: nothing newer is remembered for them.
	if c.newer("k0", 1) || c.newer("k1", 1) {
		t.Fatal("evicted key still remembered")
	}
	// k5 (105) is remembered: an older live time is refused, equal and
	// newer pass; unknown (0) is never refused.
	if !c.newer("k5", 104) || c.newer("k5", 105) || c.newer("k5", 106) || c.newer("k5", 0) {
		t.Fatal("k5 ordering")
	}
	// covers (history): the recorded reaction is as new or newer.
	if !c.covers("k5", 105) || !c.covers("k5", 0) || c.covers("k5", 106) || c.covers("nope", 1) {
		t.Fatal("covers")
	}
	c.record("k5", 50) // never lowers
	c.record("k5", 0)  // records nothing
	if !c.covers("k5", 105) {
		t.Fatal("record lowered the time")
	}
	// A touched key (newer) is kept over untouched ones.
	c.newer("k2", 1)
	c.record("k9", 200)
	if !c.covers("k2", 102) {
		t.Fatal("recently used key evicted")
	}
	// Concurrent use under -race.
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				c.record(fmt.Sprint("c", g, "-", i), int64(i+1))
				c.newer(fmt.Sprint("c", g, "-", i), int64(i))
				c.covers(fmt.Sprint("c", g, "-", i), int64(i))
			}
		}()
	}
	wg.Wait()
	if n := c.len(); n > 4 {
		t.Fatalf("len %d over bound", n)
	}
	if newReactionTimes(0).cap <= 0 {
		t.Fatal("zero bound not defaulted")
	}
}

// A live reaction to a message we do not have yet records nothing, so the
// history copy (same time) is stored when it arrives.
func TestLiveReactionToUnstoredThenHistory(t *testing.T) {
	b, _ := newPairedFake(t)
	b.handleEvent(msgEvent(group, dm, "r1", false, t0, reactMsg("g1", "👍", 5000))) // g1 not stored
	if evs := ofType(drain(b), model.EventReaction); len(evs) != 0 {
		t.Fatalf("reaction to an unstored message published %+v", evs)
	}
	b.handleEvent(histSync(histReactions(reaction("👍", dm, false, 5000))))
	if got := reactionsOf(t, b, group, "g1"); got[dm] != "👍" {
		t.Fatalf("history copy skipped: %v", got)
	}
	// A later live reaction at the same time still applies (and is
	// published); the history times live apart from the live ones.
	b.handleEvent(msgEvent(group, "555@s.whatsapp.net", "r2", false, t0, reactMsg("g1", "🔥", 5000)))
	if evs := ofType(drain(b), model.EventReaction); len(evs) != 1 {
		t.Fatalf("live after history %+v", evs)
	}
	if b.reactTimes() == b.historyReactTimes() || b.historyReactTimes().len() == 0 {
		t.Fatal("history times not kept apart")
	}
}

// Sends that fail because there is no connection report model.ErrOffline:
// react, pin and delete for everyone (also when the admin check cannot
// reach the server).
func TestActionsOfflineErrors(t *testing.T) {
	ctx := context.Background()
	for _, cause := range []error{whatsmeow.ErrNotConnected, whatsmeow.ErrMessageTimedOut, whatsmeow.ErrIQTimedOut} {
		b, g, _, sends := newActionFake(t)
		seed(t, b, actGroup, actPeer, "g1", time.Now(), "theirs")
		seed(t, b, actGroup, actOwn, "g2", time.Now(), "mine")
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, cause }
		sends.fail(cause)
		for name, err := range map[string]error{
			"react":  b.React(ctx, actGroup, "g1", "👍"),
			"pin":    b.PinMessage(ctx, actGroup, "g2", true),
			"revoke": b.Revoke(ctx, actGroup, "g2"),
			"admin":  b.Revoke(ctx, actGroup, "g1"), // someone else's: roster fetch fails
		} {
			if !errors.Is(err, model.ErrOffline) || !errors.Is(err, cause) {
				t.Errorf("%v %s: %v", cause, name, err)
			}
		}
	}
	// Other send errors stay as they are.
	b, _, _, sends := newActionFake(t)
	seed(t, b, actGroup, actOwn, "g2", time.Now(), "mine")
	sends.fail(errors.New("server said no"))
	if err := b.React(ctx, actGroup, "g2", "👍"); err == nil || errors.Is(err, model.ErrOffline) {
		t.Fatalf("other error: %v", err)
	}
}

// The disappearing timer is read from any content's ContextInfo (a
// location, a poll …), not only text and media.
func TestDisappearingTimerFromAnyContent(t *testing.T) {
	b, _ := newPairedFake(t)
	loc := &waE2E.Message{LocationMessage: &waE2E.LocationMessage{DegreesLatitude: proto.Float64(1),
		ContextInfo: &waE2E.ContextInfo{Expiration: proto.Uint32(86400), EphemeralSettingTimestamp: proto.Int64(100)}}}
	if !b.trackDisappearing(jid("100@s.whatsapp.net"), loc, t0) {
		t.Fatal("location's ContextInfo ignored")
	}
}
