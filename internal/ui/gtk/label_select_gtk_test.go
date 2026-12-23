// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"os/exec"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// A label made selectable for the pointer is skipped by Tab both ways,
// takes the focus for a pointer press (as GtkLabel does to select and to
// copy with Ctrl+C), keeps its selection, and is out of the Tab ring
// again once the focus has left it.
func TestMouseSelectableLabel(t *testing.T) {
	testUI(t)
	a, b := gtk.NewButtonWithLabel("before"), gtk.NewButtonWithLabel("after")
	l := gtk.NewLabel("+91 98000 50100")
	p := mouseSelectable(l)
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.Append(a)
	box.Append(l)
	box.Append(b)
	win := showLaidOut(t, box)

	if !l.Selectable() {
		t.Fatal("the label is not selectable")
	}
	focusTo(t, win, a)
	tabTo(t, win, false, b) // not the label
	tabTo(t, win, true, a)
	if s, e, ok := l.SelectionBounds(); ok {
		t.Fatalf("Tab selected the label's text (%d-%d)", s, e)
	}

	// A pointer press: GtkLabel grabs the focus, a drag selects.
	p.pressed()
	if !l.GrabFocus() {
		t.Fatal("the label did not take the focus for a pointer press")
	}
	pumpFor(20 * time.Millisecond)
	wantFocus(t, win, l)
	l.SelectRegion(0, 3)
	if s, e, ok := l.SelectionBounds(); !ok || s != 0 || e != 3 {
		t.Fatalf("selection %d-%d %v, want 0-3", s, e, ok)
	}
	// Tab goes on from the label; nothing brings it back.
	tabTo(t, win, false, b)
	if l.CanFocus() {
		t.Fatal("the label can still take the focus after the focus left it")
	}
	if s, e, ok := l.SelectionBounds(); !ok || s != 0 || e != 3 {
		t.Fatalf("the selection did not survive the focus leaving: %d-%d %v", s, e, ok)
	}
	tabTo(t, win, true, a)
	tabTo(t, win, false, b)

	// A press that gives the label no focus (GTK shows only its context
	// menu on the secondary button) leaves no Tab stop behind either.
	p.pressed()
	if !l.CanFocus() {
		t.Fatal("a press does not let the label take the focus")
	}
	pumpFor(50 * time.Millisecond)
	if l.CanFocus() {
		t.Fatal("the label stayed in the Tab ring after a press that did not focus it")
	}
	tabTo(t, win, true, a)
	tabTo(t, win, false, b)
}

// No text label of the info panels, of Settings or of Message info is a
// Tab stop: contact info had 7 consecutive stops on its name, number,
// About, phone and business lines, each selecting the whole text.
func TestTextLabelsAreNoTabStops(t *testing.T) {
	for _, c := range []struct {
		scenario, state string
		prepare         func(u *ui) // after the state is shown (nil = nothing)
	}{
		{"m5", "m5-info-contact", nil},
		{"m5", "m5-info-group", nil},
		{"m5", "m5-info-channel", nil},
		{"m5", "m5-community-home", nil},
		{"m5", "settings-help", nil},
		// The custom CSS editor's status line, with a text.
		{"m5", advancedShotScreen, func(u *ui) { customCSSStateOf(u.c.host()).editor.setStatus("Saved", false) }},
		{"m3", "m3-msginfo", nil},
	} {
		t.Run(c.state, func(t *testing.T) {
			testUI(t)
			noAnimations(t)
			w := &focusWalk{}
			runUISteps(t, newFakeScenario(t, c.scenario), Options{}, steps(
				patient(stepLoaded, 3),
				stepShow(c.state),
				uiStep{"prepare", func(u *ui) bool {
					if c.prepare != nil {
						c.prepare(u)
					}
					return true
				}},
				w.step(t, c.state),
				uiStep{"no label among the stops", func(u *ui) bool {
					for i, s := range w.stops {
						if s == nil {
							continue
						}
						if _, ok := s.Cast().(*gtk.Label); ok {
							failf("%s: Tab stop %d is a text label: %s\nall stops:%s", c.state, i+1, w.descs[i], w.names())
							break
						}
					}
					if len(w.stops) == 0 || w.loop < 0 {
						failf("%s: %d stops, no round:%s", c.state, len(w.stops), w.names())
					}
					return true
				}},
				uiStep{"nothing selected", func(u *ui) bool {
					var bad string
					var walk func(w *gtk.Widget)
					walk = func(w *gtk.Widget) {
						if l, ok := w.Cast().(*gtk.Label); ok && l.Mapped() {
							if s, e, sel := l.SelectionBounds(); sel && s != e {
								bad = l.Text()
							}
						}
						for ch := w.FirstChild(); ch != nil; ch = gtk.BaseWidget(ch).NextSibling() {
							walk(gtk.BaseWidget(ch))
						}
					}
					walk(gtk.BaseWidget(u.surface))
					if bad != "" {
						failf("%s: the Tab round selected the text %q", c.state, bad)
					}
					return true
				}},
			)...)
		})
	}
}

// hyprDispatch runs one Hyprland dispatcher (real pointer and keys for
// the tests that ask for them, realTabKeys) and waits for it.
func hyprDispatch(t *testing.T, arg string) {
	if err := exec.CommandContext(t.Context(), "hyprctl", "dispatch", arg).Run(); err != nil {
		t.Logf("hyprctl dispatch %s: %v", arg, err)
	}
}

// With the real pointer (W4L_REAL_KEYS=1 on Hyprland, the window tiled at
// the output's origin): a double click on the contact's About text
// selects a word and gives the label the focus, so Ctrl+C copies; Tab
// then leaves the label and Shift+Tab does not come back to it.
func TestMouseSelectableLabelRealPointer(t *testing.T) {
	if !realTabKeys() {
		t.Skip("set W4L_REAL_KEYS=1 on Hyprland to use the real pointer")
	}
	var about *gtk.Label
	var sent time.Time
	click := func(u *ui) {
		b, _ := about.ComputeBounds(u.window)
		x, y := int(b.X())+30, int(b.Y()+b.Height()/2)
		hyprDispatch(t, fmt.Sprintf("hl.dsp.cursor.move({x=%d,y=%d})", x-3, y-2))
		hyprDispatch(t, fmt.Sprintf("hl.dsp.cursor.move({x=%d,y=%d})", x, y))
		hyprDispatch(t, `hl.dsp.send_shortcut({mods="", key="mouse:275"})`)
		hyprDispatch(t, `hl.dsp.send_shortcut({mods="", key="mouse:272"})`)
		hyprDispatch(t, `hl.dsp.send_shortcut({mods="", key="mouse:272"})`)
		hyprDispatch(t, fmt.Sprintf("hl.dsp.cursor.move({x=%d,y=%d})", x+1, y))
		sent = time.Now()
	}
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepShow("m5-info-contact"),
		uiStep{"the About text", func(u *ui) bool {
			if w := findClass(u.surface, "info-text"); w != nil {
				about, _ = gtk.BaseWidget(w).Cast().(*gtk.Label)
			}
			return about != nil && about.Mapped() && about.Width() > 0
		}},
		uiStep{"double click", func(u *ui) bool { click(u); return true }},
		uiStep{"a word is selected", func(u *ui) bool {
			s, e, ok := about.SelectionBounds()
			if ok && s != e && isFocus(&u.window.Window, about) {
				return true
			}
			if time.Since(sent) > 3*time.Second {
				failf("double click: selection %d-%d %v, focus on %s", s, e, ok, focusName(&u.window.Window))
			}
			return false
		}},
		uiStep{"Tab", func(u *ui) bool { tabKey(t, u, false); sent = time.Now(); return true }},
		uiStep{"the focus left the label", func(u *ui) bool {
			if !isFocus(&u.window.Window, about) && !about.CanFocus() {
				return true
			}
			if time.Since(sent) > 3*time.Second {
				failf("Tab did not leave the label: focus on %s", focusName(&u.window.Window))
			}
			return false
		}},
		uiStep{"Shift+Tab", func(u *ui) bool { tabKey(t, u, true); sent = time.Now(); return true }},
		uiStep{"not back on the label", func(u *ui) bool {
			if time.Since(sent) < 600*time.Millisecond {
				return false
			}
			if isFocus(&u.window.Window, about) {
				failf("Shift+Tab went back to the text label")
			}
			if s, e, ok := about.SelectionBounds(); !ok || s == e {
				failf("the selection is gone after the focus left")
			}
			return true
		}},
	)...)
}
