package backend

import (
	"context"
	"errors"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestQuickReplySaveDeleteCanonical(t *testing.T) {
	b, client := newPairedFake(t)
	client.sendAppState = func(_ context.Context, p appstate.PatchInfo) error {
		if len(p.Mutations) != 1 || len(p.Mutations[0].Index) != 2 || p.Mutations[0].Index[0] != "quick_reply" {
			t.Fatalf("bad patch: %+v", p.Mutations)
		}
		return nil
	}
	// Save under one case, delete under another: canonical key must match.
	if err := b.SaveQuickReply(context.Background(), model.QuickReply{Shortcut: "Hi", Message: "Hello!"}); err != nil {
		t.Fatalf("save: %v", err)
	}
	got := b.QuickReplies()
	if len(got) != 1 || got[0].Shortcut != "Hi" || got[0].Message != "Hello!" {
		t.Fatalf("quick replies = %+v", got)
	}
	if err := b.SaveQuickReply(context.Background(), model.QuickReply{Shortcut: "hi", Message: "Again"}); err != nil {
		t.Fatalf("re-save: %v", err)
	}
	if got := b.QuickReplies(); len(got) != 1 || got[0].Message != "Again" {
		t.Fatalf("case-collision: %+v", got)
	}
	if err := b.DeleteQuickReply(context.Background(), "/HI"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got := b.QuickReplies(); len(got) != 0 {
		t.Fatalf("after delete: %+v", got)
	}
}

func TestQuickReplySaveValidation(t *testing.T) {
	b, _ := newPairedFake(t)
	for _, qr := range []model.QuickReply{
		{Shortcut: "", Message: "x"},
		{Shortcut: "ok", Message: "  "},
		{Shortcut: "two words", Message: "x"},
		{Shortcut: "a/b", Message: "x"},
	} {
		if err := b.SaveQuickReply(context.Background(), qr); !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("SaveQuickReply(%+v) err = %v, want ErrInvalid", qr, err)
		}
	}
	if err := b.DeleteQuickReply(context.Background(), "  "); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("DeleteQuickReply err = %v, want ErrInvalid", err)
	}
}

func TestQuickReplyActionSync(t *testing.T) {
	b, _ := newPairedFake(t)
	b.quickReplyAction(&events.AppState{SyncActionValue: &waSyncAction.SyncActionValue{
		QuickReplyAction: &waSyncAction.QuickReplyAction{
			Shortcut: proto.String("/Greet"), Message: proto.String("Hey"), Keywords: []string{"hi"},
		},
	}})
	got := b.QuickReplies()
	if len(got) != 1 || got[0].Shortcut != "Greet" || got[0].Message != "Hey" {
		t.Fatalf("synced = %+v", got)
	}
	// A deletion for a different case must still remove it.
	b.quickReplyAction(&events.AppState{SyncActionValue: &waSyncAction.SyncActionValue{
		QuickReplyAction: &waSyncAction.QuickReplyAction{Shortcut: proto.String("greet"), Deleted: proto.Bool(true)},
	}})
	if got := b.QuickReplies(); len(got) != 0 {
		t.Fatalf("after synced delete: %+v", got)
	}
}

func TestChatFolderMutationGuards(t *testing.T) {
	b, client := newPairedFake(t)
	client.sendAppState = func(_ context.Context, _ appstate.PatchInfo) error { return nil }
	created, err := b.CreateChatFolder(context.Background(), "Travel")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// Duplicate name, case-insensitive.
	if _, err := b.CreateChatFolder(context.Background(), " travel "); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("dup create err = %v, want ErrInvalid", err)
	}
	// Rename to itself is a no-op; to a duplicate is rejected.
	if err := b.RenameChatFolder(context.Background(), created.ID, "TRAVEL"); err != nil {
		t.Fatalf("self rename: %v", err)
	}
	if _, err := b.CreateChatFolder(context.Background(), "Other"); err != nil {
		t.Fatalf("second create: %v", err)
	}
	if err := b.RenameChatFolder(context.Background(), created.ID, "other"); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("dup rename err = %v, want ErrInvalid", err)
	}
	// Unknown ids.
	if err := b.RenameChatFolder(context.Background(), "999", "X"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("rename unknown err = %v, want ErrNotFound", err)
	}
	if err := b.DeleteChatFolder(context.Background(), "999"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("delete unknown err = %v, want ErrNotFound", err)
	}
	if err := b.DeleteChatFolder(context.Background(), created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got := b.ChatFolders().Custom; len(got) != 1 {
		t.Fatalf("custom after delete = %+v", got)
	}
}
