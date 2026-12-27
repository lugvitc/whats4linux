package backend

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types"
)

func TestSetPushName(t *testing.T) {
	b, f := newPairedFake(t)
	var sent appstate.PatchInfo
	f.sendAppState = func(_ context.Context, patch appstate.PatchInfo) error {
		sent = patch
		return nil
	}
	if err := b.SetPushName(context.Background(), "New Name"); err != nil {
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
	if err := b.SetPushName(context.Background(), "Other"); !errors.Is(err, boom) || !strings.Contains(err.Error(), "set push name") {
		t.Fatalf("err = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	before := f.count("SendAppState")
	if err := b.SetPushName(ctx, "x"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled err = %v", err)
	}
	if f.count("SendAppState") != before {
		t.Fatal("sent with a cancelled context")
	}

	unpaired, _ := newFakeBackend(t, newFakeWA())
	if err := unpaired.SetPushName(context.Background(), "x"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired err = %v", err)
	}

	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.SetPushName(context.Background(), "x"); !errors.Is(err, ErrClosed) {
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
	if err := b.SetStatusMessage(context.Background(), "Designing calm, useful things."); err != nil {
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
	if err := b.SetStatusMessage(context.Background(), "x"); !errors.Is(err, boom) || !strings.Contains(err.Error(), "set status message") {
		t.Fatalf("err = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	before := f.count("SetStatusMessage")
	if err := b.SetStatusMessage(ctx, "x"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled err = %v", err)
	}
	if f.count("SetStatusMessage") != before {
		t.Fatal("sent with a cancelled context")
	}

	unpaired, _ := newFakeBackend(t, newFakeWA())
	if err := unpaired.SetStatusMessage(context.Background(), "x"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired err = %v", err)
	}

	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStatusMessage(context.Background(), "x"); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed err = %v", err)
	}
}
