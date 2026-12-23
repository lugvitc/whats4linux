// GTK display test of the in-window dialogs in short windows (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// TestModalDialogsFitShortWindows: a dialog taller than the window (the
// window's minimum is 308 px high; a tiled one is often under 500) can be
// scrolled to its last row instead of being cut off at the window's edge;
// in a window with room for it nothing scrolls and it stays centred. A
// click beside the card still closes it.
func TestModalDialogsFitShortWindows(t *testing.T) {
	for _, shot := range []string{"poll-dialog", "contact-share"} {
		for _, size := range []string{settingsLayoutMin, "1280x800"} {
			t.Run(shot+" in "+size, func(t *testing.T) {
				t.Setenv("W4L_TEST_WINDOW", size)
				fb, err := fake.New(fake.Options{Scenario: "m6", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: time.Hour})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { fb.Close() })
				var finished bool
				var shotErr error
				var m *pollModal
				runUISteps(t, fb, Options{}, steps(patient(stepLoaded, 3),
					uiStep{"open the dialog", func(u *ui) bool {
						extensions.shots[shot](u.c.Host(), func(err error) { finished, shotErr = true, err })
						return true
					}},
					uiStep{"shown", func(u *ui) bool { return finished }},
					stepFrames(3),
					uiStep{"all of it can be reached", func(u *ui) bool {
						if shotErr != nil {
							failf("%s: %v", shot, shotErr)
							return true
						}
						m = pollStateOf(u.c.Host()).modal
						if m == nil {
							failf("no dialog")
							return true
						}
						if got := unreachable(u, m.scrim); len(got) > 0 {
							failf("window %dx%d: cut off: %s", u.window.Width(), u.window.Height(), strings.Join(got, "; "))
						}
						card, _ := boxIn(m.card, u.window)
						fits := card.h <= float64(u.window.Height())
						if size != settingsLayoutMin {
							mid := card.y + card.h/2
							if !fits || mid < float64(u.window.Height())/2-1 || mid > float64(u.window.Height())/2+1 {
								failf("window %dx%d: the card at y %.0f..%.0f is not in the middle", u.window.Width(), u.window.Height(), card.y, card.bottom())
							}
						} else if shot == "poll-dialog" && fits {
							failf("the %0.f px card fits the %d px window: nothing to check", card.h, u.window.Height())
						}
						return true
					}},
					uiStep{"a click beside the card closes it", func(u *ui) bool {
						if picked := m.scrim.Pick(4, 4, gtk.PickDefault); picked == nil || gtk.BaseWidget(picked).IsAncestor(m.card) {
							failf("nothing beside the card to click")
							return true
						}
						m.pressed(4, 4)
						if !m.closed {
							failf("the dialog stayed open")
						}
						return true
					}},
				)...)
			})
		}
	}
}
