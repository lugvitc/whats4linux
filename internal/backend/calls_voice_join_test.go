package backend

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
	"go.mau.fi/whatsmeow/types"
)

func TestJoinVoiceChat(t *testing.T) {
	var fail error
	asked := 0
	old := joinVoiceChat
	joinVoiceChat = func(_ *voip.Manager, _ context.Context, g, id string) error {
		if asked++; g != rosterGroup || id != "wave" {
			t.Errorf("%q in %q", id, g)
		}
		return fail
	}
	t.Cleanup(func() { joinVoiceChat = old })
	b, _, _ := newGroupFake(t)
	b.cur().voip = &voip.Manager{}
	if err := b.JoinVoiceChat(t.Context(), rosterGroup, "wave"); err != nil || asked != 1 {
		t.Fatalf("%v, asked %d times", err, asked)
	}
	for _, c := range []struct{ from, want error }{
		{fmt.Errorf("%w (%s)", voip.ErrVoiceChatRefused, "403"), model.ErrVoiceChatRefused},
		{voip.ErrVoiceChatOver, model.ErrVoiceChatOver},
		{fmt.Errorf("join: %w", context.DeadlineExceeded), context.DeadlineExceeded},
	} {
		fail = c.from
		if err := b.JoinVoiceChat(t.Context(), rosterGroup, "wave"); !errors.Is(err, c.want) {
			t.Errorf("%v: %v", c.from, err)
		}
	}
}

func TestJoinVoiceChatChecks(t *testing.T) {
	ctx := context.Background()
	b, _ := newFakeBackend(t, newFakeWA()) // unpaired
	m6fixOffline(t, "JoinVoiceChat", b.JoinVoiceChat(ctx, group, "wave"))
	b.cur().voip = &voip.Manager{}
	m6fixOffline(t, "JoinVoiceChat with a call manager", b.JoinVoiceChat(ctx, group, "wave"))
	for _, id := range []string{"", dm, "x", "status@broadcast"} {
		if err := b.JoinVoiceChat(ctx, id, "wave"); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%q: %v", id, err)
		}
	}
	if err := b.JoinVoiceChat(ctx, group, ""); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("no ID: %v", err)
	}
	_ = b.Close()
	if err := b.JoinVoiceChat(ctx, group, "wave"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

// A large group's voice chat needs every member's LID, from a new list.
func TestStartVoiceChatInALargeGroup(t *testing.T) {
	var got []string
	old := placeVoiceChat
	placeVoiceChat = func(_ *voip.Manager, _ context.Context, _ string, members []string) error {
		got = slices.Clone(members)
		return nil
	}
	t.Cleanup(func() { placeVoiceChat = old })
	b, g, clk := newGroupFake(t)
	b.cur().voip = &voip.Manager{}
	members, fetches := 40, 0
	var broken error
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		fetches++
		gi := &types.GroupInfo{JID: jid(rosterGroup), Participants: []types.GroupParticipant{{JID: jid("777@s.whatsapp.net"), LID: jid("778@lid")}}}
		for i := range members {
			p := types.GroupParticipant{JID: jid(fmt.Sprintf("%d@s.whatsapp.net", 1000+i)), LID: jid(fmt.Sprintf("%d@lid", 5000+i))}
			if i == 7 {
				p.LID = types.JID{} // the library finds out
			}
			gi.Participants = append(gi.Participants, p)
		}
		return gi, broken
	}
	want := func() (out []string) {
		for i := range members {
			if i == 7 {
				out = append(out, "1007@s.whatsapp.net")
			} else {
				out = append(out, fmt.Sprintf("%d@lid", 5000+i))
			}
		}
		slices.Sort(out)
		return out
	}
	start := func() {
		t.Helper()
		if err := b.StartVoiceChat(t.Context(), rosterGroup); err != nil {
			t.Fatal(err)
		}
		slices.Sort(got)
		if !slices.Equal(got, want()) {
			t.Fatalf("%d told: %q", len(got), got)
		}
	}
	start()
	if fetches != 1 {
		t.Fatalf("a list just fetched: %d fetches", fetches)
	}
	// Good enough to show, too old for this.
	members = 41
	clk.add(rosterMaxAge / 2)
	start()
	if fetches != 2 {
		t.Fatalf("an older list: %d fetches", fetches)
	}
	got, broken = nil, errors.New("boom")
	clk.add(rosterMaxAge / 2)
	if err := b.StartVoiceChat(t.Context(), rosterGroup); err == nil || got != nil {
		t.Fatalf("%v, told %q", err, got)
	}
}

func TestVoiceChatJoinReason(t *testing.T) {
	if voip.EndJoinRefused != model.CallEndJoinRefused {
		t.Fatal(voip.EndJoinRefused)
	}
	b := groupCallBackend(t)
	h := callHistory{b: b, s: b.st(), log: b.log}
	h.MarkVoiceChat("j")
	h.CallStarted("j", dm, group, model.CallIncoming, model.CallStateRinging, t0.Unix(), false)
	h.CallEnded("j", "ended", "server:403", 0, t0.Unix()+2)
	if m, err := b.st().Message(group, "call-log:j"); err != nil || m.Text != "Voice chat\nFailed" {
		t.Fatalf("%q, %v", m.Text, err)
	}
}
