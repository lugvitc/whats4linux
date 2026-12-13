package backend

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// seedPoll stores a poll from actPeer in actGroup with its secret, so a
// vote can be built and sent.
func seedPoll(t *testing.T, b *Backend, fk *fakeWA, id string) {
	t.Helper()
	poll := &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{Name: proto.String("Q"),
		Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("a")}, {OptionName: proto.String("b")}}}}
	b.handleEvent(msgEvent(actGroup, actPeer, id, false, t0, poll))
	drain(b)
	secrets := fk.dev.MsgSecrets.(*fakeSecrets)
	if err := secrets.PutMessageSecret(context.Background(), jid(actGroup), jid(actPeer), id, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
}

// Every send asks whatsmeow to check the group's send permissions
// (announcement groups, community announcement groups): texts, replies,
// reactions, poll votes, pins, revokes, edits and polls; the message ID
// a caller chose is kept.
func TestSendSetsCheckPermissions(t *testing.T) {
	b, g, clk, sends := newActionFake(t)
	ctx := context.Background()
	now := clk.now()
	seed(t, b, actGroup, actOwn, "own", now.Add(-time.Minute), "mine")
	seed(t, b, actGroup, actPeer, "peer", now.Add(-time.Minute), "theirs")
	seedPoll(t, b, g.fakeWA, "P1")
	steps := []struct {
		name string
		run  func() error
	}{
		{"text DM", func() error { _, err := b.SendText(ctx, actDM, "hi"); return err }},
		{"text group", func() error { _, err := b.SendText(ctx, actGroup, "hi"); return err }},
		{"reply", func() error {
			_, err := b.SendTextWith(ctx, actGroup, "re", model.SendOptions{QuotedID: "peer"})
			return err
		}},
		{"reaction", func() error { return b.React(ctx, actGroup, "peer", "👍") }},
		{"poll vote", func() error { return b.SendPollVote(ctx, actGroup, "P1", []string{"a"}) }},
		{"poll", func() error {
			_, err := b.SendPoll(ctx, actGroup, model.NewPoll{Question: "Q", Options: []string{"x", "y"}})
			return err
		}},
		{"pin", func() error { return b.PinMessage(ctx, actGroup, "peer", true) }},
		{"edit", func() error { _, err := b.EditMessage(ctx, actGroup, "own", "changed"); return err }},
		{"revoke", func() error { return b.Revoke(ctx, actGroup, "own") }},
	}
	for _, s := range steps {
		before := len(sends.all())
		if err := s.run(); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		all := sends.all()
		if len(all) <= before {
			t.Fatalf("%s: nothing sent", s.name)
		}
		for _, sent := range all[before:] {
			if !sent.extra.CheckPermissions {
				t.Errorf("%s: extra %+v without CheckPermissions", s.name, sent.extra)
			}
		}
		if s.name == "text group" && all[len(all)-1].extra.ID == "" {
			t.Errorf("text: the pending message ID was dropped")
		}
	}
}

// sendMutated sets the flag itself, so a caller's extra cannot forget it,
// and keeps the caller's other fields.
func TestSendMutatedForcesCheckPermissions(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	if _, err := b.sendMutated(context.Background(), jid(actGroup), text("x"), whatsmeow.SendRequestExtra{ID: "fixed"}); err != nil {
		t.Fatal(err)
	}
	if ex := sends.last(t).extra; !ex.CheckPermissions || ex.ID != "fixed" {
		t.Fatalf("extra %+v", ex)
	}
}

// whatsmeow's ErrNoPermissionInGroup (bare or wrapped) becomes
// model.ErrNotAllowed and keeps matching the original; other errors are
// untouched.
func TestNoPermissionMapsToNotAllowed(t *testing.T) {
	wrapped := fmt.Errorf("send: %w", whatsmeow.ErrNoPermissionInGroup)
	for _, err := range []error{whatsmeow.ErrNoPermissionInGroup, wrapped} {
		got := markNotAllowed(err)
		if !errors.Is(got, model.ErrNotAllowed) || !errors.Is(got, whatsmeow.ErrNoPermissionInGroup) {
			t.Fatalf("%v -> %v", err, got)
		}
		if got.Error() != err.Error() {
			t.Fatalf("text changed: %q -> %q", err, got)
		}
		if markNotAllowed(got) != got {
			t.Fatal("marked twice")
		}
	}
	if markNotAllowed(nil) != nil {
		t.Fatal("nil marked")
	}
	other := errors.New("boom")
	if markNotAllowed(other) != other {
		t.Fatal("unrelated error marked")
	}
	if got := markNotAllowed(whatsmeow.ErrNotConnected); errors.Is(got, model.ErrNotAllowed) {
		t.Fatal("offline error marked not allowed")
	}

	b, _, clk, sends := newActionFake(t)
	ctx := context.Background()
	seed(t, b, actGroup, actPeer, "peer", clk.now().Add(-time.Minute), "theirs")
	sends.fail(whatsmeow.ErrNoPermissionInGroup)
	m, err := b.SendText(ctx, actGroup, "nope")
	if !errors.Is(err, model.ErrNotAllowed) || errors.Is(err, model.ErrOffline) {
		t.Fatalf("SendText: %v", err)
	}
	if st := mustMsg(t, b, actGroup, m.ID).Status; st != model.StatusFailed {
		t.Fatalf("refused send stored as %v", st)
	}
	if err := b.React(ctx, actGroup, "peer", "👍"); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("React: %v", err)
	}
	if rs, _ := b.Reactions(actGroup, []string{"peer"}); len(rs["peer"]) != 0 {
		t.Fatalf("refused reaction stored: %+v", rs)
	}
	if err := b.PinMessage(ctx, actGroup, "peer", true); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("PinMessage: %v", err)
	}
	// Offline errors stay offline errors.
	sends.fail(whatsmeow.ErrNotConnected)
	if _, err := b.SendText(ctx, actGroup, "x"); !errors.Is(err, model.ErrOffline) || errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("offline: %v", err)
	}
}

// readOnlyGroup mimics whatsmeow's permission check (groupMetaCache.CanSend)
// for an announcement group where we are not an admin: with
// CheckPermissions only reactions, poll votes and comments pass.
func readOnlyGroup(fk *fakeWA) {
	inner := fk.send
	fk.send = func(ctx context.Context, to types.JID, m *waE2E.Message, ex whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		allowed := m.PollUpdateMessage != nil || m.ReactionMessage != nil || m.EncReactionMessage != nil ||
			m.EncEventResponseMessage != nil || m.QuestionResponseMessage != nil || m.CommentMessage != nil ||
			m.EncCommentMessage != nil
		if to.Server == types.GroupServer && ex.CheckPermissions && !allowed {
			return whatsmeow.SendResponse{}, whatsmeow.ErrNoPermissionInGroup
		}
		return inner(ctx, to, m, ex)
	}
}

// In an admins-only group the send mutators keep reactions and poll votes
// in the shape whatsmeow lets through, so they are still sent (and
// stored); a text is refused as not allowed.
func TestReactionAndVoteStillSent(t *testing.T) {
	for _, timer := range []uint32{0, 604800} { // the expiration mutator must not wrap them
		t.Run(fmt.Sprint(timer), func(t *testing.T) {
			b, g, clk, _ := newActionFake(t)
			ctx := context.Background()
			if timer > 0 {
				b.recordTimer(actGroup, timer, 1)
			}
			seed(t, b, actGroup, actPeer, "peer", clk.now().Add(-time.Minute), "theirs")
			seedPoll(t, b, g.fakeWA, "P1")
			readOnlyGroup(g.fakeWA)
			if err := b.React(ctx, actGroup, "peer", "👍"); err != nil {
				t.Fatalf("React: %v", err)
			}
			if rs, _ := b.Reactions(actGroup, []string{"peer"}); len(rs["peer"]) != 1 {
				t.Fatalf("reaction not stored: %+v", rs)
			}
			if err := b.SendPollVote(ctx, actGroup, "P1", []string{"b"}); err != nil {
				t.Fatalf("SendPollVote: %v", err)
			}
			if _, err := b.SendText(ctx, actGroup, "blocked"); !errors.Is(err, model.ErrNotAllowed) {
				t.Fatalf("SendText: %v", err)
			}
			// Direct chats are never restricted.
			if _, err := b.SendText(ctx, actDM, "dm"); err != nil {
				t.Fatalf("DM: %v", err)
			}
		})
	}
}
