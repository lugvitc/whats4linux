package backend

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types"
)

func TestSetProfileName(t *testing.T) {
	b, f := newPairedFake(t)
	var sent appstate.PatchInfo
	f.sendAppState = func(_ context.Context, patch appstate.PatchInfo) error {
		sent = patch
		return nil
	}
	if err := b.SetProfileName(context.Background(), "New Name"); err != nil {
		t.Fatal(err)
	}
	if f.count("SendAppState") != 1 || len(sent.Mutations) != 1 {
		t.Fatalf("calls=%d patch=%+v", f.count("SendAppState"), sent)
	}
	if got := sent.Mutations[0].Value.GetPushNameSetting().GetName(); got != "New Name" {
		t.Fatalf("push name = %q", got)
	}

	boom := errors.New("boom")
	f.sendAppState = func(context.Context, appstate.PatchInfo) error { return boom }
	if err := b.SetProfileName(context.Background(), "Other"); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	before := f.count("SendAppState")
	if err := b.SetProfileName(ctx, "x"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled err = %v", err)
	}
	if f.count("SendAppState") != before {
		t.Fatal("sent with a cancelled context")
	}

	unpaired, _ := newFakeBackend(t, newFakeWA())
	if err := unpaired.SetProfileName(context.Background(), "x"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired err = %v", err)
	}

	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.SetProfileName(context.Background(), "x"); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed err = %v", err)
	}
}

func TestSetStatusMessage(t *testing.T) {
	b, f := newPairedFake(t)
	var sent types.SetStatusInput
	f.setStatusMessage = func(_ context.Context, status types.SetStatusInput) error {
		sent = status
		return nil
	}
	if err := b.SetProfileAbout(context.Background(), "Designing calm, useful things."); err != nil {
		t.Fatal(err)
	}
	if f.count("SetStatusMessage") != 1 || sent.Text == nil || *sent.Text != "Designing calm, useful things." {
		t.Fatalf("calls=%d input=%+v", f.count("SetStatusMessage"), sent)
	}
	if sent.Emoji != nil || sent.Duration.Duration != 0 {
		t.Fatalf("unexpected extra status fields: %+v", sent)
	}

	boom := errors.New("boom")
	f.setStatusMessage = func(context.Context, types.SetStatusInput) error { return boom }
	if err := b.SetProfileAbout(context.Background(), "x"); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	before := f.count("SetStatusMessage")
	if err := b.SetProfileAbout(ctx, "x"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled err = %v", err)
	}
	if f.count("SetStatusMessage") != before {
		t.Fatal("sent with a cancelled context")
	}

	unpaired, _ := newFakeBackend(t, newFakeWA())
	if err := unpaired.SetProfileAbout(context.Background(), "x"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired err = %v", err)
	}

	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.SetProfileAbout(context.Background(), "x"); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed err = %v", err)
	}
}

func TestTimedAbout(t *testing.T) {
	b, f := newPairedFake(t)
	var sent types.SetStatusInput
	f.setStatusMessage = func(_ context.Context, s types.SetStatusInput) error { sent = s; return nil }
	if err := b.SetTimedAbout(t.Context(), "  Working  ", "🙂", 8*time.Hour); err != nil {
		t.Fatal(err)
	}
	if sent.Duration.Duration != 8*time.Hour || sent.Emoji == nil || sent.Emoji.Content != "🙂" || sent.Text == nil || *sent.Text != "Working" {
		t.Fatalf("unexpected update %+v", sent)
	}
	if b.SetTimedAbout(t.Context(), "x", "", -1) == nil || f.count("SetStatusMessage") != 1 {
		t.Fatal("invalid duration reached transport")
	}
}

func TestProfileAboutSaveDuringRead(t *testing.T) {
	b, f, clock := newGroupFake(t)
	started, release := make(chan struct{}), make(chan struct{})
	f.userInfo = func(ctx context.Context, ids []types.JID) (map[types.JID]types.UserInfo, error) {
		close(started)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
		}
		return map[types.JID]types.UserInfo{ids[0]: {Status: "Old"}}, nil
	}
	result := make(chan string, 1)
	go func() { v, _ := b.ProfileAbout(t.Context()); result <- v.Text }()
	<-started
	err := b.SetTimedAbout(t.Context(), "Working", "🙂", time.Hour)
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	if got := <-result; got != "🙂 Working" {
		t.Fatalf("slow read overwrote save: %q", got)
	}
	v, err := b.ProfileAbout(t.Context())
	if err != nil || !v.ExpiresAt.Equal(clock.now().Add(time.Hour)) || f.count("GetUserInfo") != 1 {
		t.Fatalf("expiry missing or redundant lookup: %+v %v", v, err)
	}
	f.userInfo = func(ctx context.Context, ids []types.JID) (map[types.JID]types.UserInfo, error) {
		return map[types.JID]types.UserInfo{jid("778@lid"): {Status: "Working"}}, nil
	}
	clock.add(time.Minute)
	if got, err := b.ProfileAbout(t.Context()); err != nil || got != v {
		t.Fatalf("metadata lost after refresh: %+v %v", got, err)
	}
	clock.add(time.Hour)
	f.userInfo = func(ctx context.Context, ids []types.JID) (map[types.JID]types.UserInfo, error) {
		return map[types.JID]types.UserInfo{ids[0]: {}}, nil
	}
	if got, err := b.ProfileAbout(t.Context()); err != nil || !got.ExpiresAt.IsZero() || got.Text != "" {
		t.Fatalf("expired About survived refresh: %+v %v", got, err)
	}
}
