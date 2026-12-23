// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// Helpers that walk the keyboard focus around the real UI with Tab, as a
// keyboard user does, for the focus tests (traps, tab stops, rings).

// realTabKeys reports whether the walks send real key events through
// Hyprland (W4L_REAL_KEYS=1 on a Hyprland session with hyprctl) instead
// of asking GTK for the move a Tab key makes.
func realTabKeys() bool {
	if os.Getenv("W4L_REAL_KEYS") != "1" || os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		return false
	}
	_, err := exec.LookPath("hyprctl")
	return err == nil
}

// focusNative is the native (window or popover) holding win's focus
// widget when that is not win itself (nil otherwise).
func focusNative(win *gtk.Window) *gtk.Widget {
	f := win.Focus()
	if f == nil {
		return nil
	}
	n := gtk.BaseWidget(f).Native()
	if n == nil || coreglib.InternObject(n).Native() == nativeOf(win) {
		return nil
	}
	return &n.Widget
}

// tabSwallower is the focused text view when it keeps the Tab key for
// itself (GtkTextView's accepts-tab: Tab types a tab, Ctrl+Tab moves the
// focus), else nil.
func tabSwallower(win *gtk.Window) *gtk.TextView {
	f := win.Focus()
	if f == nil {
		return nil
	}
	if v, ok := gtk.BaseWidget(f).Cast().(*gtk.TextView); ok && v.AcceptsTab() && v.Editable() {
		return v
	}
	return nil
}

// tabKey is one Tab (back: Shift+Tab) on u's window. Without real keys
// it does what GTK does for the key: a text view that accepts tabs gets
// a tab character, else the focus moves (the tab stops' handler, else
// the focus move of the popover holding the focus, else the window's).
func tabKey(t *testing.T, u *ui, back bool) {
	win := &u.window.Window
	if realTabKeys() {
		mods := ""
		if back {
			mods = "SHIFT"
		}
		hyprKeyMods(t.Context(), u.app.ApplicationID(), mods, "Tab")
		return
	}
	if v := tabSwallower(win); v != nil {
		v.Buffer().InsertAtCursor("\t") // Shift+Tab types one too
		return
	}
	moveFocusKey(u, back)
}

// ctrlTabKey is Ctrl+Tab (back: Ctrl+Shift+Tab): the key that moves the
// focus on from a text view that keeps Tab.
func ctrlTabKey(t *testing.T, u *ui, back bool) {
	if realTabKeys() {
		mods := "CTRL"
		if back {
			mods = "CTRL SHIFT"
		}
		hyprKeyMods(t.Context(), u.app.ApplicationID(), mods, "Tab")
		return
	}
	moveFocusKey(u, back)
}

// moveFocusKey is the focus move of a Tab key without real keys.
func moveFocusKey(u *ui, back bool) {
	win := &u.window.Window
	if pop := focusNative(win); pop != nil {
		dir := gtk.DirTabForward
		if back {
			dir = gtk.DirTabBackward
		}
		pop.ChildFocus(dir)
		return
	}
	pressTab(win, back)
}

// focusWalk presses Tab until the focus is back on a widget it already
// stopped on (a full round of the Tab ring) or max presses were made.
type focusWalk struct {
	back bool // Shift+Tab
	max  int  // presses at most (0 = 150)

	stops []*gtk.Widget // where each press landed, in order (nil = on nothing)
	descs []string      // stopName of each stop when the focus was on it
	loop  int           // index of the stop the walk came back to (-1 = none in max presses)

	// swallowed are the stops (indexes; -1 = the widget the walk started
	// on) that kept the Tab key: text views that accept tabs. The walk
	// left them with Ctrl+Tab. stuck names a widget that kept the focus
	// on a Tab without being one ("" = none): the walk ended there.
	swallowed []int
	stuck     string

	// check (optional) judges a stop while the focus is on it: later the
	// widget may be gone (a list rebinds its rows). bad lists the indexes
	// of the stops it rejected.
	check func(u *ui, w *gtk.Widget) bool
	bad   []int

	pending bool
	ctrl    bool // the pending key is Ctrl+Tab, out of a text view
	from    uintptr
	seen    uintptr // the focus at the last poll
	settled bool    // it was the same at two polls
	sentAt  time.Time
}

// step is the walk as a UI step.
func (w *focusWalk) step(t *testing.T, name string) uiStep {
	w.loop = -1
	return uiStep{"tab round " + name, func(u *ui) bool { return w.advance(t, u) }}
}

func (w *focusWalk) advance(t *testing.T, u *ui) bool {
	win := &u.window.Window
	limit := w.max
	if limit == 0 {
		limit = 150
	}
	if w.pending {
		cur := nativeOf(win.Focus())
		if realTabKeys() && cur == w.from && time.Since(w.sentAt) < 1500*time.Millisecond {
			return false // the key has not arrived yet
		}
		// The app may move the focus on once the key is handled (a tab
		// stop returns to its row, a heading passes the focus on): read
		// it when it has stayed put from one poll to the next.
		if !w.settled || cur != w.seen {
			w.seen, w.settled = cur, true
			return false
		}
		w.pending = false
		if cur == w.from && cur != 0 {
			// The key did not move the focus.
			if !w.ctrl && tabSwallower(win) != nil {
				w.swallowed = append(w.swallowed, len(w.stops)-1)
				w.settled = false
				ctrlTabKey(t, u, w.back)
				win.SetFocusVisible(true)
				w.pending, w.ctrl, w.sentAt = true, true, time.Now()
				return false
			}
			w.stuck = stopName(gtk.BaseWidget(win.Focus()))
			return true
		}
		w.ctrl = false
		var stop *gtk.Widget
		if f := win.Focus(); f != nil {
			stop = gtk.BaseWidget(f)
			for i, s := range w.stops {
				if s != nil && sameObject(s, stop) {
					w.loop = i
					return true
				}
			}
		}
		if w.check != nil && !w.check(u, stop) {
			w.bad = append(w.bad, len(w.stops))
		}
		w.stops = append(w.stops, stop)
		w.descs = append(w.descs, stopName(stop))
		if len(w.stops) >= limit {
			return true
		}
	}
	w.from, w.settled, w.ctrl = nativeOf(win.Focus()), false, false
	tabKey(t, u, w.back)
	win.SetFocusVisible(true) // as a key press does
	w.pending, w.sentAt = true, time.Now()
	return false
}

// names lists the walk's stops for a failure message.
func (w *focusWalk) names() string {
	var b strings.Builder
	for i, d := range w.descs {
		fmt.Fprintf(&b, "\n  %02d %s", i+1, d)
	}
	return b.String()
}

// stopName describes w by type, CSS classes and text.
func stopName(w *gtk.Widget) string {
	if w == nil {
		return "<nothing>"
	}
	name := w.Type().Name()
	if cl := w.CSSClasses(); len(cl) > 0 {
		name += "." + strings.Join(cl, ".")
	}
	text := w.TooltipText()
	switch v := w.Cast().(type) {
	case *gtk.Button:
		if l := v.Label(); l != "" {
			text = l
		}
	case *gtk.Label:
		text = v.Text()
	}
	if text != "" {
		name += fmt.Sprintf(" %q", text)
	}
	if !w.Mapped() {
		name += " (not mapped)"
	}
	if p := w.Parent(); p != nil {
		pw := gtk.BaseWidget(p)
		name += " in " + pw.Type().Name()
		if cl := pw.CSSClasses(); len(cl) > 0 {
			name += "." + strings.Join(cl, ".")
		}
	}
	return name
}

// within reports whether w is root or inside it.
func within(w *gtk.Widget, root gtk.Widgetter) bool {
	return w != nil && (sameObject(w, root) || w.IsAncestor(root))
}

// newFakeScenario is the fake backend of scenario name.
func newFakeScenario(t *testing.T, name string) *fake.Backend {
	t.Helper()
	fb, err := fake.New(fake.Options{Scenario: name, Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fb.Close() })
	return fb
}

// stepShow drives the UI to the registered screenshot state name (the
// states of --show) and waits until it is on screen.
func stepShow(name string) []uiStep {
	var done bool
	var err error
	return []uiStep{
		{"show " + name, func(u *ui) bool {
			fn := extensions.shots[name]
			if fn == nil {
				failf("no state %q", name)
				return true
			}
			done, err = false, nil
			fn(u.c.host(), func(e error) { done, err = true, e })
			return true
		}},
		{"shown " + name, func(u *ui) bool {
			if done && err != nil {
				failf("state %s: %v", name, err)
			}
			return done
		}},
	}
}

// findClass is the first descendant of w with CSS class class.
func findClass(w gtk.Widgetter, class string) gtk.Widgetter {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if gtk.BaseWidget(c).HasCSSClass(class) {
			return c
		}
		if f := findClass(c, class); f != nil {
			return f
		}
	}
	return nil
}

// tabTargets are the controls under root a Tab round must reach: shown,
// sensitive, focusable buttons, switches, check boxes, text fields and
// text views that no ancestor keeps out of the focus chain. Rows of
// lists are left out (a list is one Tab stop) with everything in them.
func tabTargets(root gtk.Widgetter) []*gtk.Widget {
	var out []*gtk.Widget
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		if !w.Mapped() || !w.Sensitive() || !w.CanFocus() {
			return
		}
		switch w.CSSName() {
		case "row", "popover":
			return
		case "button", "switch", "checkbutton", "text", "textview":
			if w.Focusable() {
				out = append(out, w)
			}
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	walk(gtk.BaseWidget(root))
	return out
}

// reached reports whether target is among the walk's stops.
func (w *focusWalk) reached(target gtk.Widgetter) bool {
	for _, s := range w.stops {
		if s != nil && sameObject(s, target) {
			return true
		}
	}
	return false
}
