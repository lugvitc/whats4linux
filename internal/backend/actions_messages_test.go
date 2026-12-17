package backend

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"github.com/lugvitc/whats4linux/internal/view"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

const (
	actDM    = "555@s.whatsapp.net"
	actOwn   = "777@s.whatsapp.net"
	actPeer  = "999@s.whatsapp.net" // LID 111
	actGroup = rosterGroup
)

// sentMsg is one SendMessage call.
type sentMsg struct {
	to    types.JID
	msg   *waE2E.Message
	extra whatsmeow.SendRequestExtra
}

// sendLog records SendMessage calls; err (when set) fails them. Sends are
// acknowledged at the real current time so pins are not expired.
type sendLog struct {
	mu   sync.Mutex
	sent []sentMsg
	err  error
}

func (l *sendLog) all() []sentMsg {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]sentMsg(nil), l.sent...)
}

func (l *sendLog) last(t *testing.T) sentMsg {
	t.Helper()
	all := l.all()
	if len(all) == 0 {
		t.Fatal("nothing sent")
	}
	return all[len(all)-1]
}

func (l *sendLog) fail(err error) {
	l.mu.Lock()
	l.err = err
	l.mu.Unlock()
}

func recordSends(fk *fakeWA) *sendLog {
	l := &sendLog{}
	fk.send = func(_ context.Context, to types.JID, msg *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.err != nil {
			return whatsmeow.SendResponse{}, l.err
		}
		l.sent = append(l.sent, sentMsg{to, msg, extra})
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: time.Now().Truncate(time.Second)}, nil
	}
	return l
}

// newActionFake is a paired, connected group-capable backend (PN 777,
// LID 778; LID 111 <-> PN 999) with a fake clock at t0 and recorded sends.
func newActionFake(t *testing.T) (*Backend, *groupFakeWA, *fakeClock, *sendLog) {
	t.Helper()
	b, g, clk := newGroupFake(t)
	return b, g, clk, recordSends(g.fakeWA)
}

// seed stores a live text message and drains the events.
func seed(t *testing.T, b *Backend, chat, sender, id string, at time.Time, body string) {
	t.Helper()
	b.handleEvent(msgEvent(chat, sender, id, sender == actOwn, at, text(body)))
	if ok, _ := b.st().HasMessage(b.canon(jid(chat)).String(), id); !ok {
		t.Fatalf("seed %s/%s not stored", chat, id)
	}
	drain(b)
}

// seedRow stores m as is (status, kind, deletion) and touches its chat.
func seedRow(t *testing.T, b *Backend, m model.Message) {
	t.Helper()
	if err := b.st().SaveMessage(m); err != nil {
		t.Fatal(err)
	}
	if err := b.st().TouchChat(m.ChatID, m.ID, m.At, false); err != nil {
		t.Fatal(err)
	}
}

// cacheLIDRoster caches rosterGroup as LID-addressed (we are admin when
// admin).
func cacheLIDRoster(t *testing.T, b *Backend, g *groupFakeWA, admin bool) {
	t.Helper()
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return lidGroupInfo(admin), nil }
	if _, err := b.roster(context.Background(), actGroup, 0); err != nil {
		t.Fatal(err)
	}
}

func TestRevokeWindowMatchesView(t *testing.T) {
	if revokeWindow != view.RevokeWindow {
		t.Fatalf("revokeWindow %v != view.RevokeWindow %v", revokeWindow, view.RevokeWindow)
	}
}

func TestActionChatAndIDs(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	for _, c := range []string{"", "nouser", "@s.whatsapp.net", strings.Repeat("1", maxJIDLen+1)} {
		if _, err := b.actionChat(c); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("actionChat(%q) = %v", c, err)
		}
	}
	if j, err := b.actionChat("111.0:4@lid"); err != nil || j.String() != actPeer {
		t.Fatalf("LID chat canonical: %v %v", j, err)
	}
	for _, id := range []string{"", strings.Repeat("x", maxMessageIDLen+1)} {
		if err := validMessageID(id); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("validMessageID(%d bytes) = %v", len(id), err)
		}
	}
}

func TestSendTextWithQuote(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	ctx := context.Background()
	seed(t, b, actDM, actDM, "q1", t0, "hello")

	m, err := b.SendTextWith(ctx, actDM, "reply *bold*", model.SendOptions{QuotedID: "q1"})
	if err != nil {
		t.Fatal(err)
	}
	ci := sends.last(t).msg.GetExtendedTextMessage().GetContextInfo()
	if ci.GetStanzaID() != "q1" || ci.GetParticipant() != actDM || ci.GetQuotedMessage().GetConversation() != "hello" {
		t.Fatalf("context info %v", ci)
	}
	if m.ReplyToID != "q1" || m.ReplyToSender != actDM || m.Quote == nil || m.Quote.Text != "hello" ||
		m.Quote.MessageID != "q1" || m.Quote.FromMe || m.Status != model.StatusSent {
		t.Fatalf("result %+v quote %+v", m, m.Quote)
	}
	stored := mustMsg(t, b, actDM, m.ID)
	if stored.ReplyToID != "q1" || stored.Text != "reply bold" {
		t.Fatalf("stored %+v", stored)
	}
	// Our own message quoted; a LID chat ID is canonicalised.
	seed(t, b, actPeer, actOwn, "own1", t0, "mine")
	m, err = b.SendTextWith(ctx, "111@lid", "re", model.SendOptions{QuotedID: "own1"})
	if err != nil || m.ChatID != actPeer || m.Quote == nil || !m.Quote.FromMe {
		t.Fatalf("own quote: %+v %v", m, err)
	}
	// No options: a plain text.
	if m, err = b.SendTextWith(ctx, actDM, "plain", model.SendOptions{}); err != nil || m.Quote != nil ||
		sends.last(t).msg.GetConversation() != "plain" {
		t.Fatalf("plain: %+v %v", m, err)
	}
	n := len(sends.all())
	// Errors send nothing.
	seedRow(t, b, model.Message{ID: "del", ChatID: actDM, SenderID: actDM, At: t0, Deleted: true, Status: model.StatusSent})
	seedRow(t, b, model.Message{ID: "pn", ChatID: actDM, SenderID: actDM, At: t0, Kind: model.KindPinNotice, Status: model.StatusSent})
	for _, tc := range []struct {
		chat, text, quoted string
		want               error
	}{
		{actDM, "x", "missing", model.ErrNotFound},
		{actDM, "x", strings.Repeat("q", maxMessageIDLen+1), model.ErrInvalid},
		{actDM, "x", "del", model.ErrNotAllowed},
		{actDM, "x", "pn", model.ErrNotAllowed},
		{"bad", "x", "", model.ErrInvalid},
	} {
		if _, err := b.SendTextWith(ctx, tc.chat, tc.text, model.SendOptions{QuotedID: tc.quoted}); !errors.Is(err, tc.want) {
			t.Errorf("SendTextWith(%q, %q) = %v, want %v", tc.chat, tc.quoted, err, tc.want)
		}
	}
	if _, err := b.SendTextWith(ctx, actDM, "   ", model.SendOptions{QuotedID: "q1"}); err == nil {
		t.Error("empty markup sent")
	}
	if len(sends.all()) != n {
		t.Fatalf("errors sent %d messages", len(sends.all())-n)
	}
	// A failed send returns the failed message with its quote.
	sends.fail(errors.New("offline"))
	if m, err := b.SendTextWith(ctx, actDM, "x", model.SendOptions{QuotedID: "q1"}); err == nil ||
		m.Status != model.StatusFailed || m.Quote == nil {
		t.Fatalf("failed send %+v %v", m, err)
	}
}

func TestSendTextWithClosedAndUnpaired(t *testing.T) {
	b, _ := newTestBackend(t) // unpaired
	if _, err := b.SendTextWith(context.Background(), actDM, "x", model.SendOptions{}); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired: %v", err)
	}
	b2, _, _, _ := newActionFake(t)
	_ = b2.Close()
	if _, err := b2.SendTextWith(context.Background(), actDM, "x", model.SendOptions{}); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b3, _, _, _ := newActionFake(t)
	if _, err := b3.SendTextWith(ctx, actDM, "x", model.SendOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestReactRules(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	ctx := context.Background()
	seed(t, b, actGroup, actOwn, "o1", t0, "mine")
	seed(t, b, actGroup, actPeer, "g1", t0, "theirs")
	seed(t, b, actDM, actDM, "d1", t0, "direct")

	// Own message: FromMe key without participant.
	if err := b.React(ctx, actGroup, "o1", "👍"); err != nil {
		t.Fatal(err)
	}
	key := sends.last(t).msg.GetReactionMessage().GetKey()
	if !key.GetFromMe() || key.Participant != nil || key.GetID() != "o1" || sends.last(t).msg.GetReactionMessage().GetText() != "👍" {
		t.Fatalf("own key %v", key)
	}
	evs := drain(b)
	if len(evs) != 1 || evs[0].Type != model.EventReaction || evs[0].ChatID != actGroup || evs[0].SenderID != actOwn ||
		evs[0].Emoji != "👍" || len(evs[0].MessageIDs) != 1 || evs[0].MessageIDs[0] != "o1" {
		t.Fatalf("events %+v", evs)
	}
	rs, _ := b.Reactions(actGroup, []string{"o1"})
	if len(rs["o1"]) != 1 || rs["o1"][0].SenderJID != actOwn || rs["o1"][0].Emoji != "👍" {
		t.Fatalf("stored %+v", rs)
	}
	// Someone else's message in a PN group: the roster is fetched first
	// (none cached); participant = sender.
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return pnGroupInfo(), nil }
	if err := b.React(ctx, actGroup, "g1", "❤️"); err != nil {
		t.Fatal(err)
	}
	if key := sends.last(t).msg.GetReactionMessage().GetKey(); key.GetFromMe() || key.GetParticipant() != actPeer {
		t.Fatalf("PN group key %v", key)
	}
	// LID-addressed group: participant = sender's LID.
	cacheLIDRoster(t, b, g, false)
	if err := b.React(ctx, actGroup, "g1", "😂"); err != nil {
		t.Fatal(err)
	}
	if key := sends.last(t).msg.GetReactionMessage().GetKey(); key.GetParticipant() != "111@lid" {
		t.Fatalf("LID group key %v", key)
	}
	// Direct chat: no participant (no roster involved).
	if err := b.React(ctx, actDM, "d1", "👍"); err != nil {
		t.Fatal(err)
	}
	if key := sends.last(t).msg.GetReactionMessage().GetKey(); key.GetFromMe() || key.Participant != nil {
		t.Fatalf("direct key %v", key)
	}
	// Removal.
	drain(b)
	if err := b.React(ctx, actGroup, "o1", ""); err != nil {
		t.Fatal(err)
	}
	if evs := drain(b); len(evs) != 1 || evs[0].Emoji != "" {
		t.Fatalf("removal events %+v", evs)
	}
	if rs, _ := b.Reactions(actGroup, []string{"o1"}); len(rs["o1"]) != 0 {
		t.Fatalf("removal kept %+v", rs)
	}
	// The longest RGI emoji (35 bytes) is accepted.
	kiss := "👩🏻‍❤️‍💋‍👨🏼"
	if err := b.React(ctx, actDM, "d1", kiss); err != nil || len(kiss) != 35 {
		t.Fatalf("kiss (%d bytes): %v", len(kiss), err)
	}
}

func TestReactErrors(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	ctx := context.Background()
	seed(t, b, actDM, actDM, "d1", t0, "direct")
	seedRow(t, b, model.Message{ID: "del", ChatID: actDM, SenderID: actDM, At: t0, Deleted: true, Status: model.StatusSent})
	seedRow(t, b, model.Message{ID: "pn", ChatID: actDM, SenderID: actOwn, FromMe: true, At: t0, Kind: model.KindPinNotice, Status: model.StatusSent})
	seedRow(t, b, model.Message{ID: "pend", ChatID: actDM, SenderID: actOwn, FromMe: true, At: t0, Status: model.StatusPending})
	seedRow(t, b, model.Message{ID: "fail", ChatID: actDM, SenderID: actOwn, FromMe: true, At: t0, Status: model.StatusFailed})
	drain(b)
	for _, tc := range []struct {
		chat, id, emoji string
		want            error
	}{
		{actDM, "d1", strings.Repeat("😀", 17), model.ErrInvalid}, // 68 bytes
		{actDM, "d1", "a b", model.ErrInvalid},
		{actDM, "d1", "\n", model.ErrInvalid},
		{actDM, "d1", "👍\t", model.ErrInvalid},
		{actDM, "d1", "\x00", model.ErrInvalid},
		{actDM, "d1", "\xff\xfe", model.ErrInvalid},
		{actDM, "missing", "👍", model.ErrNotFound},
		{actDM, "", "👍", model.ErrInvalid},
		{actDM, "del", "👍", model.ErrNotAllowed},
		{actDM, "pn", "👍", model.ErrNotAllowed},
		{actDM, "pend", "👍", model.ErrNotAllowed},
		{actDM, "fail", "👍", model.ErrNotAllowed},
		{"123@newsletter", "d1", "👍", model.ErrUnsupported},
		{"x", "d1", "👍", model.ErrInvalid},
	} {
		if err := b.React(ctx, tc.chat, tc.id, tc.emoji); !errors.Is(err, tc.want) {
			t.Errorf("React(%q, %q, %q) = %v, want %v", tc.chat, tc.id, tc.emoji, err, tc.want)
		}
	}
	if len(sends.all()) != 0 || len(drain(b)) != 0 {
		t.Fatal("rejected reactions sent or published")
	}
	// A failed send stores and publishes nothing.
	sends.fail(errors.New("offline"))
	if err := b.React(ctx, actDM, "d1", "👍"); err == nil {
		t.Fatal("failed send returned nil")
	}
	if rs, _ := b.Reactions(actDM, []string{"d1"}); len(rs["d1"]) != 0 || len(drain(b)) != 0 {
		t.Fatalf("failed send stored %+v", rs)
	}
	// Closed and unpaired.
	ub, _ := newTestBackend(t)
	if err := ub.React(ctx, actDM, "d1", "👍"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired: %v", err)
	}
	_ = b.Close()
	if err := b.React(ctx, actDM, "d1", "👍"); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestValidReaction(t *testing.T) {
	for _, ok := range []string{"", "👍", "❤️", "👨‍👩‍👧‍👦", "🏳️‍🌈", strings.Repeat("a", maxReactionBytes)} {
		if err := validReaction(ok); err != nil {
			t.Errorf("validReaction(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{strings.Repeat("a", maxReactionBytes+1), " ", " ", " ", "\x7f", "\xc3"} {
		if err := validReaction(bad); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("validReaction(%q) = %v", bad, err)
		}
	}
}

func TestRevokeRules(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	type setup func(t *testing.T, b *Backend, g *groupFakeWA)
	adminRoster := func(t *testing.T, b *Backend, g *groupFakeWA) { cacheLIDRoster(t, b, g, true) }
	memberRoster := func(t *testing.T, b *Backend, g *groupFakeWA) { cacheLIDRoster(t, b, g, false) }
	for _, tc := range []struct {
		name        string
		chat        string
		msg         model.Message
		setup       setup
		want        error
		participant string // "" = none expected
		sent        bool
	}{
		{name: "own 59h59m", chat: actDM, msg: model.Message{FromMe: true, SenderID: actOwn, At: t0.Add(-revokeWindow + time.Minute)}, sent: true},
		{name: "own 60h01m", chat: actDM, msg: model.Message{FromMe: true, SenderID: actOwn, At: t0.Add(-revokeWindow - time.Minute)}, want: model.ErrExpired},
		{name: "own exactly 60h", chat: actDM, msg: model.Message{FromMe: true, SenderID: actOwn, At: t0.Add(-revokeWindow)}, want: model.ErrExpired},
		{name: "own in group", chat: actGroup, msg: model.Message{FromMe: true, SenderID: actOwn, At: t0}, sent: true},
		{name: "others direct", chat: actDM, msg: model.Message{SenderID: actDM, At: t0}, want: model.ErrNotAllowed},
		{name: "others non-admin", chat: actGroup, msg: model.Message{SenderID: actPeer, At: t0}, setup: memberRoster, want: model.ErrNotAllowed},
		{name: "others admin LID", chat: actGroup, msg: model.Message{SenderID: actPeer, At: t0}, setup: adminRoster, participant: "111@lid", sent: true},
		{name: "others admin PN group", chat: actGroup, msg: model.Message{SenderID: actPeer, At: t0}, setup: func(t *testing.T, b *Backend, g *groupFakeWA) {
			g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
				gi := pnGroupInfo()
				gi.Participants[0].IsAdmin = true
				return gi, nil
			}
		}, participant: actPeer, sent: true},
		{name: "others admin cache LID", chat: actGroup, msg: model.Message{SenderID: actPeer, At: t0}, setup: func(t *testing.T, b *Backend, g *groupFakeWA) {
			// Admin per the cache; the roster (fetched for the key) says
			// otherwise, so the decision is the cache's, the LID the roster's.
			b.admins().setFromInfo(actGroup, model.GroupInfo{JID: actGroup, SelfIsMember: true, SelfIsAdmin: true}, t0)
			g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return lidGroupInfo(false), nil }
		}, participant: "111@lid", sent: true},
		{name: "others admin cache offline", chat: actGroup, msg: model.Message{SenderID: "555@s.whatsapp.net", At: t0}, setup: func(t *testing.T, b *Backend, g *groupFakeWA) {
			// No roster at all: the LID store decides; 555 has no LID.
			b.admins().setFromInfo(actGroup, model.GroupInfo{JID: actGroup, SelfIsMember: true, SelfIsAdmin: true}, t0)
			g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, boom }
		}, participant: "555@s.whatsapp.net", sent: true},
		{name: "others admin cache LID store", chat: actGroup, msg: model.Message{SenderID: actPeer, At: t0}, setup: func(t *testing.T, b *Backend, g *groupFakeWA) {
			b.admins().setFromInfo(actGroup, model.GroupInfo{JID: actGroup, SelfIsMember: true, SelfIsAdmin: true}, t0)
			g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, boom }
		}, participant: "111@lid", sent: true},
		{name: "roster error", chat: actGroup, msg: model.Message{SenderID: actPeer, At: t0}, setup: func(t *testing.T, b *Backend, g *groupFakeWA) {
			g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, boom }
		}, want: model.ErrNotAllowed},
		{name: "others expired admin", chat: actGroup, msg: model.Message{SenderID: actPeer, At: t0.Add(-revokeWindow)}, setup: adminRoster, want: model.ErrExpired},
		{name: "already deleted", chat: actDM, msg: model.Message{FromMe: true, SenderID: actOwn, At: t0, Deleted: true}},
		{name: "old deleted", chat: actDM, msg: model.Message{SenderID: actDM, At: t0.Add(-1000 * time.Hour), Deleted: true}},
		{name: "notice", chat: actDM, msg: model.Message{FromMe: true, SenderID: actOwn, At: t0, Kind: model.KindPinNotice}, want: model.ErrNotAllowed},
		{name: "pending", chat: actDM, msg: model.Message{FromMe: true, SenderID: actOwn, At: t0, Status: model.StatusPending}, want: model.ErrNotAllowed},
		{name: "failed", chat: actDM, msg: model.Message{FromMe: true, SenderID: actOwn, At: t0, Status: model.StatusFailed}, want: model.ErrNotAllowed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, g, _, sends := newActionFake(t)
			m := tc.msg
			m.ID, m.ChatID = "m1", tc.chat
			if tc.name != "pending" && m.Status == model.StatusPending { // StatusPending is the zero value
				m.Status = model.StatusSent
			}
			m.Text = "body"
			if m.Deleted {
				m.Text = ""
			}
			seedRow(t, b, m)
			if tc.setup != nil {
				tc.setup(t, b, g)
			}
			drain(b)
			err := b.Revoke(ctx, tc.chat, "m1")
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("Revoke = %v, want %v", err, tc.want)
			}
			if got := len(sends.all()); (got == 1) != tc.sent {
				t.Fatalf("sent %d messages, want sent=%v", got, tc.sent)
			}
			stored := mustMsg(t, b, tc.chat, "m1")
			if !tc.sent {
				if stored.Deleted != m.Deleted {
					t.Fatalf("deleted flag changed: %+v", stored)
				}
				if evs := drain(b); len(evs) != 0 {
					t.Fatalf("events %+v", evs)
				}
				return
			}
			p := sends.last(t).msg.GetProtocolMessage()
			key := p.GetKey()
			if p.GetType() != waE2E.ProtocolMessage_REVOKE || key.GetID() != "m1" || key.GetRemoteJID() != tc.chat ||
				key.GetFromMe() != m.FromMe || key.GetParticipant() != tc.participant {
				t.Fatalf("revoke message %v", p)
			}
			if !stored.Deleted || stored.Text != "" {
				t.Fatalf("not deleted: %+v", stored)
			}
			evs := drain(b)
			if len(evs) != 2 || evs[0].Type != model.EventMessageDeleted || evs[0].MessageIDs[0] != "m1" ||
				evs[1].Type != model.EventChatUpdate || evs[1].Chat == nil || evs[1].Chat.LastKind != model.KindDeleted {
				t.Fatalf("events %+v", evs)
			}
		})
	}
}

func TestRevokeErrors(t *testing.T) {
	ctx := context.Background()
	b, g, _, sends := newActionFake(t)
	seedRow(t, b, model.Message{ID: "m1", ChatID: actDM, SenderID: actOwn, FromMe: true, At: t0, Status: model.StatusSent, Text: "x"})
	if err := b.Revoke(ctx, actDM, "nope"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if err := b.Revoke(ctx, "bad", "m1"); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("bad chat: %v", err)
	}
	// A failed send leaves the message alone.
	sends.fail(errors.New("offline"))
	if err := b.Revoke(ctx, actDM, "m1"); err == nil || mustMsg(t, b, actDM, "m1").Deleted {
		t.Fatalf("failed send: %v", err)
	}
	sends.fail(nil)
	// A pinned message revoked: the banner refreshes.
	if err := b.st().ApplyMessagePin(actDM, "m1", actOwn, true, time.Now(), 0); err != nil {
		t.Fatal(err)
	}
	drain(b)
	if err := b.Revoke(ctx, actDM, "m1"); err != nil {
		t.Fatal(err)
	}
	if evs := ofType(drain(b), model.EventPinsChanged); len(evs) != 1 {
		t.Fatalf("pins events %+v", evs)
	}
	if pins, _ := b.ListPinned(ctx, actDM); len(pins) != 0 {
		t.Fatalf("revoked message still pinned: %+v", pins)
	}
	// The caller's ctx ending while the roster is fetched wins over ErrNotAllowed.
	seedRow(t, b, model.Message{ID: "g1", ChatID: actGroup, SenderID: actPeer, At: t0, Status: model.StatusSent, Text: "x"})
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	g.groupInfo = func(ctx context.Context, _ types.JID) (*types.GroupInfo, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil, boomErr
	}
	tctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := b.Revoke(tctx, actGroup, "g1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ctx deadline: %v", err)
	}
	// Unpaired and closed.
	ub, _ := newTestBackend(t)
	if err := ub.Revoke(ctx, actDM, "m1"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired: %v", err)
	}
	_ = b.Close()
	if err := b.Revoke(ctx, actDM, "m1"); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

var boomErr = errors.New("boom")

func TestQuoteOf(t *testing.T) {
	q := quoteOf(model.Message{ID: "a", SenderID: "s", FromMe: true, Kind: model.KindDocument, Text: "t", FileName: "f.pdf"})
	if q.MessageID != "a" || q.SenderID != "s" || !q.FromMe || q.Kind != model.KindDocument || q.Text != "t" || q.FileName != "f.pdf" || q.Missing {
		t.Fatalf("quote %+v", q)
	}
}

func TestReplyToSelection(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	ctx := context.Background()
	const original = "before 🌿 café and after"
	seed(t, b, actDM, actDM, "source", t0, original)
	var batch []model.Message
	for _, part := range []string{"", "🌿 café", "after", ""} {
		m, err := b.SendTextWith(ctx, actDM, "answer", model.SendOptions{QuotedID: "source", QuoteSelection: part})
		if err != nil {
			t.Fatal(err)
		}
		ci := sends.last(t).msg.GetExtendedTextMessage().GetContextInfo()
		want := original
		if part != "" {
			want = part
		}
		if ci.GetStanzaID() != "source" || ci.GetParticipant() != actDM || ci.GetQuotedMessage().GetConversation() != want ||
			ci.GetPartiallySelectedContent().GetText() != part || (ci.GetPartiallySelectedContent() == nil) != (part == "") {
			t.Fatalf("wire context for %q: %v", part, ci)
		}
		if m.Quote == nil || m.Quote.Partial != (part != "") || (part != "" && m.Quote.Text != part) {
			t.Fatalf("immediate preview: %+v", m.Quote)
		}
		batch = append(batch, mustMsg(t, b, actDM, m.ID))
	}
	enrichQuotes(b, actDM, batch)
	for i, want := range []string{original, "🌿 café", "after", original} {
		if q := batch[i].Quote; q == nil || q.Text != want || q.MessageID != "source" {
			t.Fatalf("reloaded reply %d: %+v", i, q)
		}
	}
	for _, invalid := range []string{"   ", "never said that", "before after"} {
		_, err := b.SendTextWith(ctx, actDM, "invalid", model.SendOptions{QuotedID: "source", QuoteSelection: invalid})
		if !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("selection %q: %v", invalid, err)
		}
	}
	if len(sends.all()) != 4 {
		t.Fatal("sent a quote that did not match its source")
	}
}

func TestReplyToCaptionSelection(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	const caption = "before 🌿 café after"
	saveMsg(t, b, model.Message{ChatID: actDM, ID: "photo", SenderID: actDM, Kind: model.KindImage, Text: caption})
	saveMediaRow(t, b, actDM, "photo", mtypes.MediaTypeImage, nil)
	_, err := b.SendTextWith(context.Background(), actDM, "answer", model.SendOptions{QuotedID: "photo", QuoteSelection: "🌿 café"})
	if err != nil {
		t.Fatal(err)
	}
	ci := sends.last(t).msg.GetExtendedTextMessage().GetContextInfo()
	image := ci.GetQuotedMessage().GetImageMessage()
	if ci.GetStanzaID() != "photo" || ci.GetParticipant() != actDM || image.GetCaption() != "🌿 café" ||
		image.GetMimetype() != "image/jpeg" || ci.GetPartiallySelectedContent().GetText() != image.GetCaption() {
		t.Fatalf("quoted photo: %v", ci)
	}
	if got := mustMsg(t, b, actDM, "photo").Text; got != caption {
		t.Fatalf("original caption changed to %q", got)
	}
}

func TestRetryReplyToSelection(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	seed(t, b, actDM, actDM, "source", t0, "before selected after")
	ctx := context.Background()
	sends.fail(errors.New("offline"))
	m, err := b.SendTextWith(ctx, actDM, "answer", model.SendOptions{QuotedID: "source", QuoteSelection: "selected"})
	if err == nil || m.Status != model.StatusFailed {
		t.Fatalf("expected failed reply: %v", err)
	}
	sends.fail(nil)
	if err := b.RetryMessage(ctx, actDM, m.ID); err != nil {
		t.Fatal(err)
	}
	ci := sends.last(t).msg.GetExtendedTextMessage().GetContextInfo()
	if ci.GetStanzaID() != "source" || ci.GetPartiallySelectedContent().GetText() != "selected" ||
		ci.GetQuotedMessage().GetConversation() != "selected" {
		t.Fatalf("retried reply: %v", ci)
	}
}
