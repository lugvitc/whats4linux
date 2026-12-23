// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// stepFramesThen runs the actions in order, each once the two frames after
// the one before have been painted (a restyle or a new selection is on
// screen by then). An action that returns false runs again two frames
// later.
func stepFramesThen(name string, actions ...func(u *ui) bool) uiStep {
	i, frames, at := 0, 0, -2
	hooked := false
	return uiStep{name, func(u *ui) bool {
		fc := gdk.BaseFrameClock(u.window.FrameClock())
		if !hooked {
			hooked = true
			fc.ConnectAfterPaint(func() { frames++ })
		}
		fc.RequestPhase(gdk.FrameClockPhaseAfterPaint)
		if frames < at+2 {
			return false
		}
		if i == len(actions) {
			return true
		}
		if actions[i](u) {
			i++
		}
		at = frames
		return false
	}}
}

// selTarget is a text widget and how to select its text.
type selTarget struct {
	name   string
	widget func(u *ui) gtk.Widgetter // the widget to render (nil result = not on screen)
	sel    func(u *ui, on bool)      // selects all its text, or nothing
}

// textEditable is the part of GtkEditable the test uses (GtkText,
// GtkEntry).
type textEditable interface {
	SelectRegion(startPos, endPos int)
	SetText(text string)
	Text() string
}

// editableTarget is a GtkText or GtkEntry found by find, filled with a
// text.
func editableTarget(name string, find func(u *ui) gtk.Widgetter) selTarget {
	edit := func(u *ui) textEditable {
		w := find(u)
		if w == nil {
			return nil
		}
		e, _ := gtk.BaseWidget(w).Cast().(textEditable)
		return e
	}
	return selTarget{name: name, widget: find, sel: func(u *ui, on bool) {
		e := edit(u)
		if e == nil {
			return
		}
		if e.Text() == "" {
			e.SetText("Selected words")
		}
		if on {
			e.SelectRegion(0, -1)
		} else {
			e.SelectRegion(0, 0)
		}
	}}
}

// labelTarget is a selectable label found by find.
func labelTarget(name string, find func(u *ui) gtk.Widgetter) selTarget {
	return selTarget{name: name, widget: find, sel: func(u *ui, on bool) {
		w := find(u)
		if w == nil {
			return
		}
		l, _ := gtk.BaseWidget(w).Cast().(*gtk.Label)
		if l == nil {
			return
		}
		if on {
			l.SelectRegion(0, -1)
		} else {
			l.SelectRegion(0, 0)
		}
	}}
}

// textViewTarget is a GtkTextView found by find, filled with text.
func textViewTarget(name, text string, find func(u *ui) *gtk.TextView) selTarget {
	return selTarget{name: name,
		widget: func(u *ui) gtk.Widgetter {
			if v := find(u); v != nil {
				return v
			}
			return nil
		},
		sel: func(u *ui, on bool) {
			v := find(u)
			if v == nil {
				return
			}
			buf := v.Buffer()
			if s, e := buf.Bounds(); buf.Text(s, e, false) == "" {
				buf.SetText(text)
			}
			s, e := buf.Bounds()
			if on {
				buf.SelectRange(s, e)
			} else {
				buf.PlaceCursor(s)
			}
		}}
}

// selCase is one UI state and the text widgets checked in it.
type selCase struct {
	show    string
	prepare func(u *ui) bool
	targets []selTarget
}

// focusFlags are the state flags of a widget holding the keyboard focus
// (the theme styles a selection differently with and without them).
const focusFlags = gtk.StateFlagFocused | gtk.StateFlagFocusWithin

// runSelectionCases selects the text of every target, with and without
// the focus state, and checks the colour the selection paints.
func runSelectionCases(t *testing.T, scenario, theme string, cases []selCase) {
	testUI(t)
	noAnimations(t)
	dir := t.TempDir()
	sheets := os.Getenv("W4L_STATE_SHEETS")
	var bad []string
	parts := []any{patient(stepLoaded, 3)}
	for _, c := range cases {
		if c.show != "" {
			parts = append(parts, stepShow(c.show))
		}
		if c.prepare != nil {
			parts = append(parts, uiStep{"prepare", c.prepare})
		}
		for _, tg := range c.targets {
			for _, focused := range []bool{true, false} {
				what := fmt.Sprintf("%s (%s, %s)", tg.name, theme, map[bool]string{true: "focused", false: "not focused"}[focused])
				var plain, selected *image.NRGBA
				tries := 0
				// render is the widget's picture; ok false = not painted
				// yet (a page still settling), try again.
				render := func(u *ui) (img *image.NRGBA, ok bool) {
					w := tg.widget(u)
					if w != nil {
						var err error
						if img, _, err = renderAround(gtk.BaseWidget(w), filepath.Join(dir, "sel.png")); err == nil {
							return img, true
						}
					}
					if tries++; tries < 40 {
						return nil, false
					}
					bad = append(bad, what+": not on screen")
					return nil, true
				}
				parts = append(parts, stepFramesThen("selection of "+what,
					func(u *ui) bool {
						w := tg.widget(u)
						if w == nil {
							return true // reported by render
						}
						if focused {
							gtk.BaseWidget(w).SetStateFlags(focusFlags, false)
						} else {
							gtk.BaseWidget(w).UnsetStateFlags(focusFlags)
						}
						tg.sel(u, false)
						return true
					},
					func(u *ui) bool {
						var ok bool
						if plain, ok = render(u); ok {
							tg.sel(u, true)
						}
						return ok
					},
					func(u *ui) bool {
						var ok bool
						if selected, ok = render(u); !ok {
							return false
						}
						tg.sel(u, false)
						if w := tg.widget(u); w != nil {
							gtk.BaseWidget(w).UnsetStateFlags(focusFlags)
						}
						if plain == nil || selected == nil {
							return true
						}
						if sheets != "" {
							savePNG(filepath.Join(sheets, fmt.Sprintf("selection__%s-%s__%s-%v.png", scenario, theme, tg.name, focused)), selected)
						}
						diff := changed(plain, selected)
						accent, blue := 0, 0
						for _, p := range diff {
							r, g, b := pixel(selected, p.X, p.Y)
							if isAccent(r, g, b) {
								accent++
							}
							if isStockBlue(r, g, b) {
								blue++
							}
						}
						switch {
						case len(diff) < 60:
							bad = append(bad, fmt.Sprintf("%s: selecting changes %d pixels: no selection painted", what, len(diff)))
						case blue > 3:
							bad = append(bad, fmt.Sprintf("%s: the selection paints %d of %d pixels in the theme's blue", what, blue, len(diff)))
						case accent*2 < len(diff):
							bad = append(bad, fmt.Sprintf("%s: %d of %d selection pixels are the accent tint (grey or another colour)", what, accent, len(diff)))
						}
						return true
					}))
			}
		}
		parts = append(parts, stepClosePages)
	}
	runUISteps(t, newFakeScenario(t, scenario), Options{Theme: theme, CSSDevDir: os.Getenv("W4L_CSS_DEV")}, steps(parts...)...)
	if len(bad) > 0 {
		t.Errorf("%d problems:\n  %s", len(bad), strings.Join(bad, "\n  "))
	}
}

// Selected text has the accent tint in every text widget and selectable
// label, with and without the keyboard focus: the composer, the custom
// CSS editor, the caption entry of an attachment, the phone number of a
// contact card and the info panel's labels painted the theme's blue (grey
// without the focus), the search fields and dialog entries already green.
func TestSelectionIsAccentEverywhere(t *testing.T) {
	composer := func(u *ui) *gtk.TextView {
		if u.chatView.input == nil || !u.chatView.input.view.Mapped() {
			return nil
		}
		return u.chatView.input.view
	}
	open := func(chatID string) func(u *ui) bool {
		return func(u *ui) bool {
			if u.chatView.ChatID() != chatID || !u.chatView.Loaded() {
				u.sidebar.Select(chatID)
				return false
			}
			return true
		}
	}
	m5 := []selCase{
		{prepare: open(fake.M5GroupID), targets: []selTarget{
			textViewTarget("composer", "Selected words", composer),
			editableTarget("sidebar search", nthMapped("text.search-text", 0)),
		}},
		{show: "m5-info-contact", targets: []selTarget{
			labelTarget("info About text", nthMapped("label.info-text", 0)),
			labelTarget("info name", nthMapped("label.info-name", 0)),
		}},
		{show: advancedShotScreen, targets: []selTarget{
			// Valid CSS: an error would add a status line under the editor.
			textViewTarget("custom CSS editor", "/* selected words */", func(u *ui) *gtk.TextView {
				if e := customCSSStateOf(u.c.host()).editor; e != nil && e.view.Mapped() {
					return e.view
				}
				return nil
			}),
		}},
	}
	m4 := []selCase{
		{show: "attach-image", targets: []selTarget{
			editableTarget("attachment caption", nthMapped("attach-batch-caption", 0)),
		}},
	}
	m6 := []selCase{
		{prepare: open(fake.M6GroupID), targets: []selTarget{
			labelTarget("contact card phone", nthMapped("label.contact-card-phone", 0)),
		}},
		{show: "poll-dialog", targets: []selTarget{
			editableTarget("poll question", nthMapped("poll-dialog-entry", 0)),
		}},
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme+"/m5", func(t *testing.T) { runSelectionCases(t, "m5", theme, m5) })
		t.Run(theme+"/m4", func(t *testing.T) { runSelectionCases(t, "m4", theme, m4) })
		t.Run(theme+"/m6", func(t *testing.T) { runSelectionCases(t, "m6", theme, m6) })
	}
}
