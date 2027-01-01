// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// sbSenderPicture is the avatar of a group message's sender that is inside
// the visible part of the timeline (rows scrolled out stay mapped under the
// header).
func sbSenderPicture(u *ui) *senderAvatar {
	for _, w := range u.chatView.bound {
		if a := w.avatar; a != nil && a.image == nil && a.root.Mapped() && sbInside(u, a.root, u.chatView.scroll) {
			return a
		}
	}
	return nil
}

// TestSenderPictureContrast: the initials next to a group message, and the
// figure of a sender without a name, are readable in both themes.
func TestSenderPictureContrast(t *testing.T) {
	dir := t.TempDir()
	for _, theme := range []string{"light", "dark"} {
		var pic *senderAvatar
		r := &sbReadings{dir: dir, run: theme}
		runUISteps(t, newM5(t), Options{Theme: theme}, steps(
			patient(stepLoaded, 3), sbStepNoPointer,
			stepOpenSlow(fake.M5GroupID),
			uiStep{"sender picture shown", func(u *ui) bool { pic = sbSenderPicture(u); return pic != nil }},
			sbStepPainted(3),
			uiStep{"measure initials", func(u *ui) bool {
				if !r.shoot(u) {
					return false
				}
				r.read(u, "group chat: sender's initials", pic.root, 4.5, false, 0)
				return r.settled()
			}},
			uiStep{"no name", func(u *ui) bool { pic.UpdateName(""); return true }},
			sbStepPainted(3),
			uiStep{"measure figure", func(u *ui) bool {
				if !r.shoot(u) {
					return false
				}
				r.read(u, "group chat: sender without a name", pic.root, 3, false, 0)
				return r.settled()
			}},
		)...)
		r.report(t)
	}
}
