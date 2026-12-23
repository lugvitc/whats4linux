// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// stepsTabStaysInPage walks Tab and Shift+Tab a full round with a full
// page open and fails when a stop is outside the page layer: on a
// control of the window the page covers, where Space and Enter would act
// unseen.
func stepsTabStaysInPage(t *testing.T, state, pageID string) []uiStep {
	var out []uiStep
	for _, back := range []bool{false, true} {
		w := &focusWalk{back: back}
		what := state + " forward"
		if back {
			what = state + " backward"
		}
		out = append(out,
			uiStep{"page up " + what, func(u *ui) bool { return u.fullPages.top() == pageID }},
			w.step(t, what),
			uiStep{"stops of " + what, func(u *ui) bool {
				if len(w.stops) == 0 {
					failf("%s: Tab reached nothing", what)
				}
				for i, s := range w.stops {
					if !within(s, u.fullPages.layer) {
						failf("%s: Tab stop %d is outside the page: %s\nall stops:%s", what, i+1, stopName(s), w.names())
						break
					}
				}
				if w.loop < 0 {
					failf("%s: Tab never came round in %d presses:%s", what, len(w.stops), w.names())
				}
				return true
			}})
	}
	return out
}

var stepClosePages = uiStep{"close the pages", func(u *ui) bool { u.fullPages.closeAll(); return true }}

// Tab stays inside the Settings page, on every screen: it used to go on
// through the 15 to 23 controls of the main window under it.
func TestSettingsPageKeepsTabInside(t *testing.T) {
	var parts []any
	parts = append(parts, patient(stepLoaded, 3), stepOpen(fake.M5GroupID))
	states := []string{"settings", "settings-security"}
	for _, s := range settingsBuiltinScreens {
		if s.ID != "logout" {
			states = append(states, "settings-"+s.ID)
		}
	}
	for _, state := range states {
		parts = append(parts, stepShow(state), stepsTabStaysInPage(t, state, settingsPageID), stepClosePages)
	}
	runUISteps(t, newM5(t), Options{}, steps(parts...)...)
}

// Tab stays inside the dialogs and viewers shown as full pages: the
// "Delete message?" dialog let it out to the dimmed window (23 stops
// before its own three buttons).
func TestDialogsKeepTabInside(t *testing.T) {
	for _, c := range []struct{ scenario, state, pageID string }{
		{"m3", "m3-delete", deletePageID},
		{"m5", "m5-info-exit-dialog", confirmPageID},
		{"m5", "m5-info-report-dialog", confirmPageID},
		{"m5", "m5-status-text", storyViewerID},
		{"m4", "lightbox", lightboxPageID},
	} {
		t.Run(c.state, func(t *testing.T) {
			runUISteps(t, newFakeScenario(t, c.scenario), Options{}, steps(
				patient(stepLoaded, 3),
				stepShow(c.state),
				stepsTabStaysInPage(t, c.state, c.pageID),
			)...)
		})
	}
}

// The delete dialog's Tab ring is its three buttons.
func TestDeleteDialogTabStops(t *testing.T) {
	w := &focusWalk{}
	runUISteps(t, newM3(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepShow("m3-delete"),
		w.step(t, "delete dialog"),
		uiStep{"three buttons", func(u *ui) bool {
			d := dialogOf(u)
			want := []gtk.Widgetter{d.everyone, d.forMe, d.cancel}
			if len(w.stops) != len(want) {
				failf("%d Tab stops, want %d:%s", len(w.stops), len(want), w.names())
				return true
			}
			for _, b := range want {
				found := false
				for _, s := range w.stops {
					found = found || sameObject(s, b)
				}
				if !found {
					failf("Tab never reached %s:%s", stopName(gtk.BaseWidget(b)), w.names())
				}
			}
			return true
		}},
	)...)
}

// The status editor (a full page) keeps Tab inside too.
func TestStatusEditorKeepsTabInside(t *testing.T) {
	setupStatus(t)
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(statusTabID),
		uiStep{"compose a text status", func(u *ui) bool {
			tab := statusTabIn(u)
			if !tab.loaded {
				return false
			}
			tab.compose(nil)
			return true
		}},
		stepsTabStaysInPage(t, "status editor", statusEditorID),
	)...)
}

// Closing a full page gives the focus back to the widget that had it
// when the page opened (it was left on nothing), so the next Tab goes on
// from there.
func TestFullPageGivesFocusBack(t *testing.T) {
	var rail gtk.Widgetter
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepOpen(fake.M5GroupID),
		uiStep{"focus in the composer", func(u *ui) bool {
			u.chatView.input.view.GrabFocus()
			return isFocus(&u.window.Window, u.chatView.input.view)
		}},
		stepShow("settings"),
		uiStep{"focus in the page", func(u *ui) bool { return within(gtk.BaseWidget(u.window.Focus()), u.fullPages.layer) }},
		stepClosePages,
		uiStep{"back in the composer", func(u *ui) bool {
			if !isFocus(&u.window.Window, u.chatView.input.view) {
				failf("after Settings closed the focus is on %s, want the composer", focusName(&u.window.Window))
			}
			return true
		}},

		// From a button: the same button again.
		uiStep{"focus a sidebar tab", func(u *ui) bool {
			for _, tab := range u.sidebar.tabs {
				if tab.spec.ID == callsTabID {
					rail = tab.button
				}
			}
			if rail == nil {
				failf("no Calls tab")
				return true
			}
			gtk.BaseWidget(rail).GrabFocus()
			return isFocus(&u.window.Window, rail)
		}},
		stepShow("settings"),
		stepClosePages,
		uiStep{"back on the tab", func(u *ui) bool {
			if !isFocus(&u.window.Window, rail) {
				failf("after Settings closed the focus is on %s, want the sidebar tab", focusName(&u.window.Window))
			}
			return true
		}},

		// A page over a page: closing the upper one returns the focus to
		// the lower one, closing that to the window.
		stepShow("settings"),
		uiStep{"a dialog over Settings", func(u *ui) bool {
			showConfirm(u.c.host(), confirmSpec{Title: "t", Body: "b", Confirm: "OK"}, func(bool, bool) {})
			return u.fullPages.top() == confirmPageID
		}},
		uiStep{"close the dialog", func(u *ui) bool { u.fullPages.close(""); return true }},
		uiStep{"focus in Settings again", func(u *ui) bool {
			f := gtk.BaseWidget(u.window.Focus())
			if u.fullPages.top() != settingsPageID || !within(f, u.fullPages.layer) {
				failf("after the dialog closed: page %q, focus on %s", u.fullPages.top(), stopName(f))
			}
			return true
		}},
		stepClosePages,
		uiStep{"back on the tab again", func(u *ui) bool {
			if !isFocus(&u.window.Window, rail) {
				failf("after both pages closed the focus is on %s", focusName(&u.window.Window))
			}
			return true
		}},
	)...)
}
