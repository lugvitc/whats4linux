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
		// A channel has no disappearing messages and is neither blocked nor
		// exited, also when its chat record does not say "channel" (yet).
		{model.Chat{ID: fake.M5ChannelIDs[0], Kind: model.ChatNewsletter}, []string{"Channel info", "Search", "Mute notifications"}},
		{model.Chat{ID: "1@newsletter", Kind: model.ChatDirect}, []string{"Channel info", "Search", "Mute notifications"}},
		{model.Chat{ID: "1@newsletter", Kind: model.ChatGroup}, []string{"Channel info", "Search", "Mute notifications"}},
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

// The call button is for direct chats with someone else: never a group, a
// community or a channel, whatever kind a channel's chat record has.
func TestCallHeaderVisible(t *testing.T) {
	for _, c := range []struct {
		chat model.Chat
		want bool
	}{
		{model.Chat{ID: "1@s.whatsapp.net", Kind: model.ChatDirect}, true},
		{model.Chat{ID: "1@lid", Kind: model.ChatDirect}, true},
		{model.Chat{ID: "g@g.us", Kind: model.ChatGroup}, false},
		{model.Chat{ID: "ann@g.us", Kind: model.ChatGroup, ParentJID: "c@g.us", IsDefaultSub: true}, false},
		{model.Chat{ID: "c@g.us", Kind: model.ChatCommunity}, false},
		{model.Chat{ID: "status@broadcast", Kind: model.ChatBroadcast}, false},
		{model.Chat{ID: fake.M5ChannelIDs[0], Kind: model.ChatNewsletter}, false},
		{model.Chat{ID: "1@newsletter", Kind: model.ChatDirect}, false},
		{model.Chat{ID: "1@newsletter"}, false},
	} {
		if got := callHeaderVisible(nil, c.chat); got != c.want {
			t.Errorf("callHeaderVisible(%+v) = %v, want %v", c.chat, got, c.want)
		}
	}
}
