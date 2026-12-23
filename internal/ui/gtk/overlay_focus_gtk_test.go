// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// shownAtCentre reports whether w is what a click at its centre would
// reach: w itself, a part of it, or a container it fills. A control
// under a page, a dialog's scrim or a panel that slid over it is not.
func shownAtCentre(u *ui, w *gtk.Widget) bool {
	if w == nil || !w.Mapped() {
		return false
	}
	var root gtk.Widgetter = u.surface
	if n := w.Native(); n != nil && coreglib.InternObject(n).Native() != nativeOf(&u.window.Window) {
		root = n // in a popover
	}
	b, ok := w.ComputeBounds(root)
	if !ok {
		return false
	}
	hit := gtk.BaseWidget(root).Pick(float64(b.X()+b.Width()/2), float64(b.Y()+b.Height()/2), gtk.PickDefault)
	if hit == nil {
		return false
	}
	h := gtk.BaseWidget(hit)
	return sameObject(h, w) || h.IsAncestor(w) || w.IsAncestor(h)
}

// stepsTabOnShownControls walks Tab a full round in the state the UI is
// in and fails when a stop is a control that something covers.
func stepsTabOnShownControls(t *testing.T, state string) []uiStep {
	w := &focusWalk{check: shownAtCentre}
	return []uiStep{
		w.step(t, state),
		{"stops of " + state, func(u *ui) bool {
			if len(w.stops) == 0 {
				failf("%s: Tab reached nothing", state)
			}
			if len(w.bad) > 0 {
				failf("%s: Tab stop %d is not on screen (covered or hidden): %s\nall stops:%s", state, w.bad[0]+1, w.descs[w.bad[0]], w.names())
			}
			if w.loop < 0 {
				failf("%s: Tab never came round in %d presses:%s", state, len(w.stops), w.names())
			}
			return true
		}},
	}
}

// Every page, panel and dialog that covers a part of the window keeps
// Tab on controls the user can see: the dialogs on a scrim (poll,
// contact share, forward), the panels beside the chat and their
// sub-pages (members, gallery, message info, search), the Starred page
// and the archive.
func TestOverlaysKeepTabOnShownControls(t *testing.T) {
	type tc struct {
		name, scenario, show string
		open                 func(u *ui) bool // after show ("" = none); polled until true
		narrow               bool             // a window too narrow for chat and panel side by side
	}
	msg := func(u *ui, chatID, id string) (model.Chat, model.Message, bool) {
		h := u.c.host()
		chat, ok := h.OpenChat()
		if !ok || chat.ID != chatID || !u.chatView.Loaded() {
			h.SelectChat(chatID)
			return chat, model.Message{}, false
		}
		m, ok := h.Message(chatID, id)
		return chat, m, ok
	}
	cases := []tc{
		{name: "poll dialog", scenario: "m6", show: "poll-dialog"},
		{name: "contact share dialog", scenario: "m6", show: "contact-share"},
		{name: "forward dialog", scenario: "m3", open: func(u *ui) bool {
			chat, m, ok := msg(u, fake.M3DirectID, fake.M3MsgOwnRecent)
			return ok && openForwardDialog(u.c.host(), chat, m) != nil
		}},
		{name: "message info", scenario: "m3", show: "m3-msginfo"},
		{name: "message info, narrow window", scenario: "m3", show: "m3-msginfo", narrow: true},
		{name: "starred page", scenario: "m3", open: func(u *ui) bool { return openStarredPage(u.c.host()) != nil }},
		{name: "members page", scenario: "m5", show: "m5-info-members"},
		{name: "members page, narrow window", scenario: "m5", show: "m5-info-members", narrow: true},
		{name: "gallery page", scenario: "m5", show: "m5-gallery-media"},
		{name: "gallery page, narrow window", scenario: "m5", show: "m5-gallery-media", narrow: true},
		// The open chat is far down the list: the list has scrolled away
		// from the row Tab returns to (sidebar_focus.go).
		{name: "contact info", scenario: "m5", show: "m5-info-contact"},
		{name: "search panel", scenario: "default", open: func(u *ui) bool {
			if u.chatView.ChatID() != searchChat || !u.chatView.Loaded() {
				u.sidebar.Select(searchChat)
				return false
			}
			return messageSearchShortcut(u.c.host()) && openSearchPanel(u.c.host()) != nil
		}},
		{name: "archive", scenario: "default", open: func(u *ui) bool { u.sidebar.ShowArchived(true); return u.sidebar.Archived() }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.narrow {
				t.Setenv("W4L_TEST_WINDOW", "760x640")
			}
			testUI(t)
			noAnimations(t) // a page still sliding in covers nothing yet
			parts := []any{patient(stepLoaded, 3)}
			if c.show != "" {
				parts = append(parts, stepShow(c.show))
			}
			if c.open != nil {
				parts = append(parts, uiStep{"open " + c.name, c.open})
			}
			parts = append(parts, stepsTabOnShownControls(t, c.name))
			runUISteps(t, newFakeScenario(t, c.scenario), Options{}, steps(parts...)...)
		})
	}
}
