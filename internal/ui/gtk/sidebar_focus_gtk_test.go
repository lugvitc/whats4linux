// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// Tab into the chat list returns to the row that had the focus last.
// After the list scrolled away from that row (a chat far down was
// opened) the row is brought back into view: the focus used to rest on
// it out of sight, with nothing on screen to show where it was.
func TestTabIntoChatListRevealsFocusedRow(t *testing.T) {
	testUI(t)
	noAnimations(t)
	var at time.Time
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepOpen(fake.M5ContactID),
		uiStep{"the list scrolled to the open chat", func(u *ui) bool {
			return u.sidebar.inbox.view.VAdjustment().Value() > 100
		}},
		uiStep{"Tab from the Archived row", func(u *ui) bool {
			u.sidebar.archivedEntry.GrabFocus()
			if !isFocus(&u.window.Window, u.sidebar.archivedEntry) {
				return false
			}
			tabKey(t, u, false)
			at = time.Now()
			return true
		}},
		uiStep{"the focused row is on screen", func(u *ui) bool {
			f := u.window.Focus()
			if f == nil || !within(gtk.BaseWidget(f), u.sidebar.inbox.view) || time.Since(at) < 300*time.Millisecond {
				if time.Since(at) > 5*time.Second {
					failf("Tab did not enter the chat list: focus on %s", focusName(&u.window.Window))
				}
				return false
			}
			if w := gtk.BaseWidget(f); !shownAtCentre(u, w) {
				failf("Tab put the focus on a chat row that is not on screen: %s (list scrolled to %.0f)",
					stopName(w), u.sidebar.inbox.view.VAdjustment().Value())
			}
			return true
		}},
	)...)
}
