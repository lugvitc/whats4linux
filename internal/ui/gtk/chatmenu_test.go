package gtkui

import (
	"reflect"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestChatMenuItems(t *testing.T) {
	now := chatT0
	labels := func(items []menuItem) []string {
		var out []string
		for _, it := range items {
			out = append(out, it.label+"→"+it.action)
			for _, s := range it.sub {
				out = append(out, "  "+s.label+"→"+s.action)
			}
		}
		return out
	}
	cases := []struct {
		name  string
		chat  model.Chat
		timed bool
		want  []string
	}{
		{"plain chat, timed mutes", model.Chat{}, true, []string{
			"Pin chat→pin", "Archive chat→archive", "Mute notifications→",
			"  8 hours→mute-8h", "  1 week→mute-1w", "  Always→mute-always",
		}},
		{"plain chat, no timed mutes", model.Chat{}, false, []string{
			"Pin chat→pin", "Archive chat→archive", "Mute notifications→mute-always",
		}},
		{"pinned, archived, muted forever", model.Chat{Pinned: true, Archived: true, Muted: true}, true, []string{
			"Unpin chat→pin", "Unarchive chat→archive", "Unmute notifications→unmute",
		}},
		{"timed mute still running", model.Chat{Muted: true, MutedUntil: now.Add(time.Hour)}, false, []string{
			"Pin chat→pin", "Archive chat→archive", "Unmute notifications→unmute",
		}},
		{"expired timed mute offers mute again", model.Chat{Muted: true, MutedUntil: now.Add(-time.Hour)}, false, []string{
			"Pin chat→pin", "Archive chat→archive", "Mute notifications→mute-always",
		}},
	}
	for _, tc := range cases {
		if got := labels(chatMenuItems(tc.chat, now, tc.timed)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}
