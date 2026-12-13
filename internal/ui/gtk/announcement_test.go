package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// TestAnnouncementLockText: a community's announcement group says only
// community admins send; other locks keep their text.
func TestAnnouncementLockText(t *testing.T) {
	ann := model.Chat{ID: "a@g.us", Kind: model.ChatGroup, IsDefaultSub: true}
	grp := model.Chat{ID: "g@g.us", Kind: model.ChatGroup}
	cases := []struct {
		r    sendLockReason
		chat model.Chat
		want string
	}{
		{lockAdminsOnly, ann, "Only community admins can send messages."},
		{lockAdminsOnly, grp, sendLockText(lockAdminsOnly)},
		{lockLeft, ann, sendLockText(lockLeft)},
		{lockNone, ann, ""},
		{lockBlocked, model.Chat{ID: "x@s.whatsapp.net"}, sendLockText(lockBlocked)},
	}
	for _, c := range cases {
		if got := sendLockTextFor(c.r, c.chat); got != c.want {
			t.Errorf("sendLockTextFor(%d, sub=%v) = %q, want %q", c.r, c.chat.IsDefaultSub, got, c.want)
		}
	}
}
