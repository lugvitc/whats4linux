// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// tabRound is what a Tab round with a full page open must show.
type tabRound struct {
	every   bool // every control of the page is a stop (tabTargets)
	keepTab int  // text views that keep Tab for themselves (left with Ctrl+Tab)
}

// stepsTabStaysInPage walks Tab and Shift+Tab a full round with a full
// page open and fails when the round is not a closed cycle inside the
// page: a stop outside the page layer (a control of the window the page
// covers, where Space and Enter would act unseen), a key that did not
// move the focus, a round that does not come back to its first stop, a
// control of the page it never reached.
func stepsTabStaysInPage(t *testing.T, state, pageID string, want tabRound) []uiStep {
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
				if w.stuck != "" {
					failf("%s: Tab did not move the focus from %s:%s", what, w.stuck, w.names())
				}
				if w.loop != 0 {
					failf("%s: the round came back to stop %d, not to its first stop (-1: never):%s", what, w.loop+1, w.names())
				}
				if len(w.swallowed) != want.keepTab {
					failf("%s: %d text views kept the Tab key, want %d:%s", what, len(w.swallowed), want.keepTab, w.names())
				}
				if want.every {
					for _, c := range tabTargets(u.fullPages.layer) {
						if !w.reached(c) {
							failf("%s: Tab never reached %s\nall stops:%s", what, stopName(c), w.names())
							break
						}
					}
				}
				return true
			}})
	}
	return out
}

var stepClosePages = uiStep{"close the pages", func(u *ui) bool { u.fullPages.closeAll(); return true }}

// Tab stays inside the Settings page, on every screen, and its round
// reaches every control of the page: it used to go on through the 15 to
// 23 controls of the main window under it. The custom CSS editor keeps
// Tab for itself (it types a tab; Ctrl+Tab moves on), which the round
// goes through.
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
		parts = append(parts, stepShow(state), stepsTabStaysInPage(t, state, settingsPageID, tabRound{every: true}), stepClosePages)
	}
	parts = append(parts, stepShow(advancedShotScreen),
		stepsTabStaysInPage(t, advancedShotScreen, settingsPageID, tabRound{every: true, keepTab: 1}),
		uiStep{"the editor got the tabs", func(u *ui) bool {
			e := customCSSStateOf(u.c.host()).editor
			if got := e.Text(); !strings.Contains(got, "\t") {
				failf("Tab in the custom CSS editor typed no tab: %q", got)
			}
			return true
		}})
	runUISteps(t, newM5(t), Options{}, steps(parts...)...)
}

// Tab stays inside the dialogs and viewers shown as full pages: the
// "Delete message?" dialog let it out to the dimmed window (23 stops
// before its own three buttons). A dialog's round reaches each of its
// controls.
func TestDialogsKeepTabInside(t *testing.T) {
	for _, c := range []struct {
		scenario, state, pageID string
		want                    tabRound
	}{
		{"m3", "m3-delete", deletePageID, tabRound{every: true}},
		{"m5", "m5-info-exit-dialog", confirmPageID, tabRound{every: true}},
		{"m5", "m5-info-report-dialog", confirmPageID, tabRound{every: true}},
		{"m5", "m5-status-text", storyViewerID, tabRound{}},
		{"m4", "lightbox", lightboxPageID, tabRound{}},
	} {
		t.Run(c.state, func(t *testing.T) {
			runUISteps(t, newFakeScenario(t, c.scenario), Options{}, steps(
				patient(stepLoaded, 3),
				stepShow(c.state),
				stepsTabStaysInPage(t, c.state, c.pageID, c.want),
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
		// Its text view lets Tab move on: a status has no use for tabs.
		stepsTabStaysInPage(t, "status editor", statusEditorID, tabRound{every: true}),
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

// stepsTabWhileLeaving presses Tab on every poll while leaving() holds
// (a page or panel is sliding out) and fails when the focus lands inside
// gone(), the widget that is going away. At least two presses must fall
// into the slide for the test to count: the second one, from the last
// control before it in the Tab order, is the one that went in.
func stepsTabWhileLeaving(t *testing.T, name string, leaving func(u *ui) bool, gone func(u *ui) gtk.Widgetter) []uiStep {
	presses := 0
	var at time.Time
	check := func(u *ui) {
		if f := u.window.Focus(); f != nil && within(gtk.BaseWidget(f), gone(u)) {
			failf("%s: Tab press %d went into what is sliding out: %s", name, presses, focusName(&u.window.Window))
		}
	}
	return []uiStep{
		{name + ": Tab while it slides out", func(u *ui) bool {
			if presses > 0 {
				if realTabKeys() && time.Since(at) < 60*time.Millisecond {
					return false
				}
				check(u)
			}
			if !leaving(u) {
				if presses < 2 {
					failf("%s: only %d Tab presses fell into the slide: the test proves nothing", name, presses)
				}
				return true
			}
			tabKey(t, u, false)
			presses++
			at = time.Now()
			return false
		}},
		{name + ": the focus is somewhere", func(u *ui) bool {
			if time.Since(at) < 200*time.Millisecond {
				return false
			}
			check(u)
			if f := u.window.Focus(); f == nil || !gtk.BaseWidget(f).Mapped() {
				failf("%s: once it was gone the focus is on %s", name, focusName(&u.window.Window))
			}
			return true
		}},
	}
}

// Tab cannot walk into a page or a side panel that is sliding out: the
// second Tab after closing Settings landed on its Back button, search
// field and list, and the focus ended on nothing when the page was
// removed.
func TestTabSkipsWhatSlidesOut(t *testing.T) {
	testUI(t)
	withAnimations(t)
	var body gtk.Widgetter
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepOpen(fake.M5GroupID),
		uiStep{"focus in the composer", func(u *ui) bool {
			u.chatView.input.view.GrabFocus()
			return isFocus(&u.window.Window, u.chatView.input.view)
		}},
		stepShow("settings"),
		uiStep{"Settings slid in", func(u *ui) bool {
			return u.fullPages.top() == settingsPageID && !u.fullPages.layer.TransitionRunning()
		}},
		uiStep{"close Settings", func(u *ui) bool {
			body = openSettingsPage(u.c.host()).root
			u.fullPages.close("")
			return true
		}},
		stepsTabWhileLeaving(t, "Settings",
			func(u *ui) bool { return u.fullPages.layer.TransitionRunning() },
			func(u *ui) gtk.Widgetter { return body }),

		stepInfo(fake.M5GroupID),
		uiStep{"the panel slid in", func(u *ui) bool { return u.panel.revealer.ChildRevealed() }},
		uiStep{"close the panel", func(u *ui) bool {
			u.chatView.input.view.GrabFocus()
			u.c.host().CloseSidePanel("")
			return true
		}},
		stepsTabWhileLeaving(t, "the info panel",
			func(u *ui) bool { return u.panel.closing != nil },
			func(u *ui) gtk.Widgetter { return u.panel.root }),
	)...)
}

// The Settings back button is a round 40x40 button, clear of the top of
// the window: it was 40x64 (the bar's height), so its hover disc and
// focus ring were ovals that touched the window's edge.
func TestSettingsBackButtonIsRound(t *testing.T) {
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepShow("settings"),
		uiStep{"the back button's box", func(u *ui) bool {
			w := nthMapped("button.settings-back", 0)(u)
			if w == nil {
				return false
			}
			b := gtk.BaseWidget(w)
			if b.Width() == 0 {
				return false
			}
			bounds, _ := b.ComputeBounds(u.fullPages.layer)
			if b.Width() != b.Height() {
				failf("the Settings back button is %dx%d, want a square box for a round button", b.Width(), b.Height())
			}
			if bounds.Y() < 4 {
				failf("the Settings back button starts %.0f px from the top of the window: no room for its ring", bounds.Y())
			}
			return true
		}},
	)...)
}
