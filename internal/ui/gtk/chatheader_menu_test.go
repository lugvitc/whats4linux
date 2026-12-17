package gtkui

import (
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

func TestChatHeaderMenuItems(t *testing.T) {
	b, err := fake.New(fake.Options{Scenario: "m5", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	h := (&Context{Backend: b}).host()
	for _, tc := range []struct {
		chat model.Chat
		want []string
	}{
		{model.Chat{ID: "a@s.whatsapp.net", Kind: model.ChatDirect}, []string{"Contact info", "Search", "Mute notifications", "Disappearing messages", "Report", "Block"}},
		{model.Chat{ID: "g@g.us", Kind: model.ChatGroup}, []string{"Group info", "Search", "Mute notifications", "Disappearing messages", "Exit group"}},
		{model.Chat{ID: "ann@g.us", Kind: model.ChatGroup, IsDefaultSub: true, ParentJID: "p@g.us", ParentName: "Community"}, []string{"Announcements info", "Search", "Mute notifications", "Disappearing messages", "Exit community"}},
	} {
		items := chatHeaderMenuItems(h, tc.chat)
		labels := make([]string, len(items))
		for i, item := range items {
			labels[i] = item.label
			if _, err := parseSVGPath(item.icon.d); err != nil {
				t.Fatalf("%s icon: %v", item.label, err)
			}
		}
		if !slices.Equal(labels, tc.want) {
			t.Errorf("%s: %v, want %v", tc.chat.ID, labels, tc.want)
		}
	}
}
