package gtkui

import (
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestRowAccessibleName(t *testing.T) {
	cases := []struct {
		name, preview, when string
		chat                model.Chat
		want                string
	}{
		{"Bob", "see you", "10:02", model.Chat{}, "Bob, see you, 10:02"},
		{"Bob", "hi", "Yesterday", model.Chat{Unread: 1}, "Bob, hi, Yesterday, 1 unread message"},
		{"Bob", "hi", "10:02", model.Chat{Unread: 100}, "Bob, hi, 10:02, 100 unread messages"},
		{"Bob", "hi", "10:02", model.Chat{MarkedUnread: true}, "Bob, hi, 10:02, Marked as unread"},
		{"Bob", "hi", "10:02", model.Chat{Unread: 2, MarkedUnread: true}, "Bob, hi, 10:02, 2 unread messages"},
		{"Bob", "", "", model.Chat{}, "Bob"},
		{"", "", "", model.Chat{}, ""},
		{"", "draft", "", model.Chat{Unread: 3}, "draft, 3 unread messages"},
	}
	for _, c := range cases {
		if got := rowAccessibleName(c.name, c.preview, c.when, c.chat); got != c.want {
			t.Errorf("rowAccessibleName(%q,%q,%q,%+v) = %q, want %q", c.name, c.preview, c.when, c.chat, got, c.want)
		}
	}
	long := strings.Repeat("x", 100000)
	if got := rowAccessibleName(long, "", "", model.Chat{}); got != long {
		t.Error("long name altered")
	}
}
