// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// sbSenderAvatar is a group message sender's WhatsApp-style initials avatar
// inside the visible part of the timeline (rows scrolled out stay mapped
// under the header).
func sbSenderAvatar(u *ui) *gtk.Widget {
	return sbFirst(u.chatView.Root, func(w *gtk.Widget) bool {
		return w.HasCSSClass("sender-avatar") && w.HasCSSClass("avatar-wa") && sbInside(u, w, u.chatView.scroll)
	})
}

// TestSenderAvatarContrast: the initials next to a group message are
// readable on the WhatsApp green palette in both themes (dark green circle
// with bright green initials in the dark theme, pale green circle with
// dark green initials in the light theme).
func TestSenderAvatarContrast(t *testing.T) {
	dir := t.TempDir()
	for _, theme := range []string{"light", "dark"} {
		r := &sbReadings{dir: dir, run: theme}
		runUISteps(t, newM5(t), Options{Theme: theme}, steps(
			patient(stepLoaded, 3), sbStepNoPointer,
			stepOpenSlow(fake.M5GroupID),
			uiStep{"sender avatar shown", func(u *ui) bool { return sbSenderAvatar(u) != nil }},
			sbStepPainted(3),
			uiStep{"measure", func(u *ui) bool {
				pic := sbSenderAvatar(u)
				if pic == nil || !r.shoot(u) {
					return false
				}
				r.read(u, "group chat: sender's initials avatar", pic, 4.5, false, 0)
				return r.settled()
			}},
		)...)
		r.report(t)
	}
}
