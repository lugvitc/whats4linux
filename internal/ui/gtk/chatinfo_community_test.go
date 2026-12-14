package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestCommunityNameIn(t *testing.T) {
	list := []model.Community{{JID: "a@g.us", Name: " Alpha "}, {JID: "b@g.us"}}
	for jid, want := range map[string]string{"a@g.us": "Alpha", "b@g.us": "", "c@g.us": ""} {
		if got := communityNameIn(list, jid); got != want {
			t.Errorf("communityNameIn(%q) = %q, want %q", jid, got, want)
		}
	}
	if got := communityNameIn(nil, "a@g.us"); got != "" {
		t.Errorf("nil list: %q", got)
	}
}
