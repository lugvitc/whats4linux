package fake

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func m6fixOffline(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, model.ErrOffline) {
		t.Errorf("%s: %v does not match model.ErrOffline", what, err)
	}
}

func TestFakeOfflineSentinels(t *testing.T) {
	for _, e := range []error{ErrNotLoggedIn, ErrNotConnected} {
		if !errors.Is(e, model.ErrOffline) {
			t.Errorf("%v must match ErrOffline", e)
		}
		if errors.Is(e, ErrClosed) || errors.Is(ErrClosed, model.ErrOffline) {
			t.Errorf("%v / ErrClosed must stay apart", e)
		}
	}
	if ErrNotLoggedIn.Error() != "fake: not logged in" || ErrNotConnected.Error() != "fake: not connected" {
		t.Fatal("texts")
	}
	if errors.Is(ErrNotLoggedIn, ErrNotConnected) {
		t.Fatal("distinct sentinels")
	}
	if ErrClosed.Error() != "fake: backend closed" {
		t.Fatalf("ErrClosed text = %q", ErrClosed.Error())
	}
	var closedErr error = ErrClosed
	if closedErr != ErrClosed || !errors.Is(closedErr, model.ErrClosed) || errors.Is(closedErr, model.ErrOffline) {
		t.Fatalf("ErrClosed must be comparable and match model.ErrClosed, not offline: %v", closedErr)
	}
	if errors.Is(ErrClosed, ErrNotLoggedIn) || errors.Is(ErrClosed, ErrNotConnected) {
		t.Fatal("ErrClosed must stay distinct from offline sentinels")
	}
}

// m6fixServices runs every M6 service that needs a connection.
func m6fixServices(b *Backend, chatID, pollID string) map[string]error {
	ctx := context.Background()
	_, poll := b.SendPoll(ctx, chatID, model.NewPoll{Question: "q", Options: []string{"a", "b"}})
	_, card := b.SendContactCard(ctx, chatID, model.Contact{JID: "15550100@s.whatsapp.net", FullName: "Bob"})
	s, _ := b.LoadSettings(ctx)
	s.ReadReceipts = !s.ReadReceipts
	return map[string]error{
		"SendPoll":        poll,
		"SendPollVote":    b.SendPollVote(ctx, chatID, pollID, nil),
		"SendContactCard": card,
		"PlaceCall":       b.PlaceCall(ctx, M6CallPeerID),
		"AnswerCall":      b.AnswerCall(""),
		"RejectCall":      b.RejectCall(""),
		"SaveSettings":    b.SaveSettings(ctx, s),
	}
}

func TestFakeOfflineScenarioM6Services(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{Scenario: "offline", LoginDelay: time.Hour})
	before, _ := b.LoadSettings(ctx)
	for name, err := range m6fixServices(b, AliceChatID, "nope") {
		m6fixOffline(t, name, err)
		if !errors.Is(err, ErrNotConnected) {
			t.Errorf("%s: want ErrNotConnected, got %v", name, err)
		}
	}
	if after, _ := b.LoadSettings(ctx); after.ReadReceipts != before.ReadReceipts {
		t.Fatal("privacy saved while offline")
	}
	// Local-only services keep working offline.
	s := before
	s.FontScale = 120
	if err := b.SaveSettings(ctx, s); err != nil {
		t.Fatalf("non-privacy save offline: %v", err)
	}
	if _, err := b.ShareableContacts(ctx); err != nil {
		t.Fatalf("contacts offline: %v", err)
	}
	if _, err := b.ListAudioDevices(ctx); err != nil {
		t.Fatalf("devices offline: %v", err)
	}
	if err := b.Reconnect(ctx); err != nil {
		t.Fatalf("reconnect offline: %v", err)
	}
	// Closed wins.
	_ = b.Close()
	if err := b.PlaceCall(ctx, M6CallPeerID); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestFakeLoggedOutM6Services(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{Scenario: "m6-call"})
	if err := b.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	for name, err := range m6fixServices(b, M6GroupID, M6MsgPollSingle) {
		m6fixOffline(t, name, err)
		if !errors.Is(err, ErrNotLoggedIn) {
			t.Errorf("%s: want ErrNotLoggedIn, got %v", name, err)
		}
	}
	_, err := b.ShareableContacts(ctx)
	m6fixOffline(t, "ShareableContacts", err)
	m6fixOffline(t, "Reconnect", b.Reconnect(ctx))
	// Reading stored polls works without a connection.
	if _, err := b.PollDetails(ctx, M6GroupID, M6MsgPollSingle); err != nil {
		t.Fatalf("poll details logged out: %v", err)
	}
}

func TestFakeOnlineM6ServicesNotOffline(t *testing.T) {
	b := newTB(t, Options{Scenario: "m6-call"})
	for name, err := range m6fixServices(b, M6GroupID, M6MsgPollSingle) {
		if errors.Is(err, model.ErrOffline) {
			t.Errorf("%s online: %v", name, err)
		}
	}
}

func TestFakeSendPollDropsBlankOptions(t *testing.T) {
	b := newTB(t, Options{Scenario: "m6"})
	m, err := b.SendPoll(context.Background(), M6GroupID, model.NewPoll{Question: "q", Options: []string{"", " a ", " ", "b"}})
	if err != nil || len(m.Poll.Options) != 2 || m.Poll.Options[0] != "a" || m.Poll.Options[1] != "b" {
		t.Fatalf("poll %+v %v", m.Poll, err)
	}
	if _, err := b.SendPoll(context.Background(), M6GroupID, model.NewPoll{Question: "q", Options: []string{"a", ""}}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("one option left: %v", err)
	}
}
