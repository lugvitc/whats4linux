// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// sbSenderPicture is the default picture (a figure on a disc) of a group
// message's sender that is inside the visible part of the timeline (rows
// scrolled out stay mapped under the header).
func sbSenderPicture(u *ui) *gtk.Widget {
	view, ok := sbRectIn(u.chatView.scroll, u.window)
	if !ok {
		return nil
	}
	return sbFirst(u.chatView.Root, func(w *gtk.Widget) bool {
		if !w.HasCSSClass("sender-avatar-icon") {
			return false
		}
		r, ok := sbRectIn(w, u.window)
		return ok && r.y >= view.y && r.bottom() <= view.bottom()
	})
}

// TestSenderPictureContrast: the default picture next to a group message
// (a figure on a grey disc) is readable in both themes. In the light theme
// it was a white figure on light grey: 1.5:1 from the painted pixels.
func TestSenderPictureContrast(t *testing.T) {
	dir := t.TempDir()
	for _, theme := range []string{"light", "dark"} {
		r := &sbReadings{dir: dir, run: theme}
		runUISteps(t, newM5(t), Options{Theme: theme}, steps(
			patient(stepLoaded, 3),
			stepOpenSlow(fake.M5GroupID),
			uiStep{"sender picture shown", func(u *ui) bool { return sbSenderPicture(u) != nil }},
			sbStepPainted(3),
			uiStep{"measure", func(u *ui) bool {
				if !r.shoot(u) {
					return false
				}
				r.read(u, "group chat: sender's default picture", sbSenderPicture(u), 3, false, 0)
				return true
			}},
		)...)
		r.report(t)
	}
}
