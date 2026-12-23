// GTK display test of the status editor's audience pill (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// TestStatusAudiencePillIsOneLine: the pill naming who sees a new status
// is a single line as wide as its text, whatever the audience, not a
// two-line pill at the start of an empty row.
func TestStatusAudiencePillIsOneLine(t *testing.T) {
	setupStatus(t)
	var tab *statusTab
	texts := []string{
		"Status privacy unavailable",
		"My contacts",
		"No recipients. Select contacts on your phone to share.",
	}
	all := steps(patient(stepLoaded, 3),
		uiStep{"open status", func(u *ui) bool {
			u.sidebar.ShowTab(statusTabID)
			tab = statusTabIn(u)
			return tab != nil
		}},
		uiStep{"open the editor", func(u *ui) bool {
			if !tab.loaded {
				return false
			}
			tab.compose(nil)
			return tab.editor != nil
		}},
		uiStep{"editor shown", func(u *ui) bool {
			return tab.editor.input.Mapped() && !u.fullPages.layer.TransitionRunning() &&
				tab.editor.audienceLabel.Text() != "Checking status privacy…"
		}},
	)
	for _, text := range texts {
		all = append(all,
			uiStep{"say " + text, func(u *ui) bool { tab.editor.audienceLabel.SetText(text); return true }},
			stepFrames(3),
			uiStep{"one line: " + text, func(u *ui) bool {
				l := tab.editor.audienceLabel
				row, _ := boxIn(l.Parent(), u.window)
				pill, _ := boxIn(l, u.window)
				layout := l.Layout()
				if n := layout.LineCount(); n != 1 {
					failf("%q stands on %d lines in a %.0f px pill on a %.0f px row", text, n, pill.w, row.w)
				}
				if layout.IsEllipsized() {
					failf("%q is cut short in a %.0f px pill on a %.0f px row", text, pill.w, row.w)
				}
				// As wide as the text and its padding: it does not fill the row.
				_, nat, _, _ := l.Measure(gtk.OrientationHorizontal, -1)
				if int(pill.w) != nat || pill.right() > row.right() {
					failf("%q: the pill is %.0f px wide, its text needs %d; the row ends at %.0f, the pill at %.0f", text, pill.w, nat, row.right(), pill.right())
				}
				return true
			}},
		)
	}
	all = append(all, uiStep{"close", func(u *ui) bool { tab.editor.close(); return true }})
	runUISteps(t, newM5(t), Options{}, all...)
}
