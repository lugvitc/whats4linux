package fake

import (
	"context"
	"testing"
)

func TestContactName(t *testing.T) {
	b, err := New(Options{Scenario: "default", Seed: 1, AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for jid, want := range map[string]string{
		AliceChatID:                "Alice Johnson", // direct chat
		direct(100000 + 1*100 + 0): "Dad",           // family group member
		GroupChatID:                "",              // groups are not contacts
		selfJID:                    "",              // never ourselves
		"":                         "",
		"404@s.whatsapp.net":       "",
	} {
		if got, err := b.ContactName(ctx, jid); err != nil || got != want {
			t.Errorf("ContactName(%q) = %q, %v; want %q", jid, got, err, want)
		}
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.ContactName(cctx, AliceChatID); err == nil {
		t.Error("cancelled context accepted")
	}
	b.Close()
	if _, err := b.ContactName(ctx, AliceChatID); err != ErrClosed {
		t.Errorf("closed: %v", err)
	}
}
