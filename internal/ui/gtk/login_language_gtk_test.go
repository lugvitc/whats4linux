package gtkui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// The first screen and the last question follow the app's language: no text
// in them stays English, in any state.
func TestLoginAndLogoutInTheAppsLanguage(t *testing.T) {
	testUI(t)
	catalog := map[string]string{}
	for _, id := range []string{
		"Link %s", "Open WhatsApp on your phone", "Tap <b>Menu</b> or <b>Settings</b>",
		"Select <b>Linked devices</b> and tap <b>Link a device</b>", "Point your phone at this screen",
		"Loading QR…", "Scan this QR code with your phone", "Logged in",
		loginWaitingScan, loginExpired, loginFailed, loginQRFailed, loginRetryLabel,
		logoutConfirmTitle, logoutConfirmDetail, logoutConfirmCancel, logoutConfirmOK,
	} {
		catalog[id] = "»" + id
	}
	useTestLanguage(t, "x-login", catalog)

	l := NewLoginView(&Context{})
	step := regexp.MustCompile(`^[1-4]\.$`)
	check := func(state, status string) {
		t.Helper()
		if got := l.status.Text(); got != status {
			t.Errorf("%s: status %q, want %q", state, got, status)
		}
		var walk func(w gtk.Widgetter)
		walk = func(w gtk.Widgetter) {
			if label, ok := w.(*gtk.Label); ok {
				if s := label.Text(); s != "" && !step.MatchString(s) && !strings.HasPrefix(s, "»") {
					t.Errorf("%s: %q is not translated", state, s)
				}
			}
			for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				walk(c)
			}
		}
		walk(l.Root)
	}
	check("start", "")
	l.qrFailed()
	check("no code", "»"+loginQRFailed)
	l.SetQR("2@code")
	check("code", "»"+loginWaitingScan)
	for _, c := range []struct {
		status model.LoginStatus
		want   string
	}{
		{model.LoginTimeout, "»" + loginExpired},
		{model.LoginError, "»" + loginFailed},
		{model.LoginLoggedOut, ""},
		{model.LoginQR, "»" + loginWaitingScan},
		{model.LoginLoggedIn, "»Logged in"},
	} {
		l.SetStatus(c.status)
		check(string(c.status), c.want)
	}

	d := newLogoutDialog()
	for _, s := range append(d.Buttons(), d.Message(), d.Detail()) {
		if !strings.HasPrefix(s, "»") {
			t.Errorf("logout: %q is not translated", s)
		}
	}
}
