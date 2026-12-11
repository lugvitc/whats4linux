package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestBannerText(t *testing.T) {
	cases := map[model.LoginStatus]string{
		model.LoginConnecting:   bannerConnecting,
		model.LoginDisconnected: bannerDisconnected,
		model.LoginConnected:    "",
		model.LoginLoggedIn:     "",
		model.LoginLoggedOut:    "",
		model.LoginError:        "",
		"":                      "",
	}
	for s, want := range cases {
		if got := bannerText(s); got != want {
			t.Errorf("bannerText(%q) = %q, want %q", s, got, want)
		}
	}
}
