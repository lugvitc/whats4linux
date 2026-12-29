package gtkui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

type conversationProbe struct {
	*fake.Backend
	err error
}

func (*conversationProbe) ChatFolders() model.ChatFolders {
	return model.ChatFolders{Custom: []model.ChatFolder{{ID: "list", Name: "Books"}}}
}
func (*conversationProbe) SetChatFavorite(context.Context, string, bool) error     { return nil }
func (*conversationProbe) SetChatList(context.Context, string, string, bool) error { return nil }
func (*conversationProbe) ChatTheme(string) string                                 { return "" }
func (*conversationProbe) SetChatTheme(context.Context, string, string) error      { return nil }
func (*conversationProbe) ClearLocalChat(context.Context, string, bool) error      { return nil }
func (f *conversationProbe) WalkLocalChat(ctx context.Context, id string, visit func(model.Message) error) error {
	for _, m := range []model.Message{{Text: "first", FromMe: true}, {Deleted: true, Text: "hidden"}, {ViewOnce: true, Text: "private"}} {
		if err := visit(m); err != nil {
			return err
		}
	}
	return f.err
}

func TestConversationMenu(t *testing.T) {
	fb, err := fake.New(fake.Options{Scenario: "m5", AvatarDir: t.TempDir(), MediaDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()
	h := (&Context{Backend: &conversationProbe{Backend: fb}}).host()
	h.chat = &ChatView{}
	items := chatHeaderMenuItems(h, model.Chat{ID: "book@g.us", Kind: model.ChatGroup})
	var labels []string
	for _, item := range items {
		labels = append(labels, item.label)
		if _, err := parseSVGPath(item.icon.d); err != nil {
			t.Fatalf("%s: %v", item.label, err)
		}
	}
	want := []string{"Group info", "Search", "Select messages", "Mute notifications", "Disappearing messages", "Lock chat", "Chat theme", "Add to favourites", "Add to list", "Export chat", "Close chat", "Clear chat", "Exit group"}
	if _, ok := h.Backend().(model.GroupManager); ok {
		want = append([]string{"Add member"}, want...)
	}
	if !slices.Equal(labels, want) || !items[len(items)-2].breakBefore {
		t.Fatal(labels)
	}
}

func TestConversationExport(t *testing.T) {
	p := filepath.Join(t.TempDir(), "chat.txt")
	if err := os.WriteFile(p, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	f := &conversationProbe{err: context.Canceled}
	if err := writeConversation(context.Background(), f, model.Chat{}, p); err == nil {
		t.Fatal("ignored error")
	}
	b, _ := os.ReadFile(p)
	if string(b) != "original" {
		t.Fatal("replaced file on failure")
	}
	f.err = nil
	if err := writeConversation(context.Background(), f, model.Chat{}, p); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(p)
	s := string(b)
	if !strings.Contains(s, "You: first") || strings.Contains(s, "hidden") || strings.Contains(s, "private") {
		t.Fatal(s)
	}
}
