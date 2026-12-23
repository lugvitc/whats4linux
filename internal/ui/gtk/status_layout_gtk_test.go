// GTK display tests of the status viewer's layout in small windows (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// outside lists the mapped widgets under root that reach out of the box
// of frame (root or an ancestor of it), in frame's coordinates.
func outside(frame gtk.Widgetter, root gtk.Widgetter) []string {
	fb, _ := boxIn(frame, frame)
	var out []string
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		if !w.Mapped() || !w.ChildVisible() {
			return
		}
		if _, ok := w.Cast().(*gtk.Popover); ok {
			return
		}
		b, ok := boxIn(w, frame)
		if ok && b.w > 0 && b.h > 0 && (b.x < fb.x-0.5 || b.y < fb.y-0.5 || b.right() > fb.right()+0.5 || b.bottom() > fb.bottom()+0.5) {
			out = append(out, fmt.Sprintf("%s at x %.0f..%.0f y %.0f..%.0f", widgetName(w), b.x, b.right(), b.y, b.bottom()))
			return
		}
		if sw, ok := w.Cast().(*gtk.ScrolledWindow); ok {
			if _, vp := sw.Policy(); vp == gtk.PolicyAutomatic {
				return // what is inside scrolls
			}
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	walk(gtk.BaseWidget(root))
	return out
}

// placeholderOf is the label showing entry's hint (nil: none).
func placeholderOf(entry gtk.Widgetter) *gtk.Label {
	var found *gtk.Label
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		if l, ok := w.Cast().(*gtk.Label); ok && w.CSSName() == "placeholder" && w.Mapped() {
			found = l
		}
		for c := w.FirstChild(); c != nil && found == nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	walk(gtk.BaseWidget(entry))
	return found
}

// TestStatusViewerFitsSmallWindows: from the window's minimum size up,
// the status card holds its header and its reply row whole (the heart
// button inside the card, the reply field's hint not cut short), and a
// text update stays between them instead of running under the reply row.
func TestStatusViewerFitsSmallWindows(t *testing.T) {
	for _, shot := range []string{"m5-status-text", "m5-status-image"} {
		for _, size := range []string{settingsLayoutMin, "714x400", "800x600", "1280x800"} {
			t.Run(shot+" in "+size, func(t *testing.T) {
				t.Setenv("W4L_TEST_WINDOW", size)
				setupStatus(t)
				var finished bool
				var shotErr error
				runUISteps(t, newM5(t), Options{}, steps(patient(stepLoaded, 3),
					uiStep{"open the viewer", func(u *ui) bool {
						extensions.shots[shot](u.c.Host(), func(err error) { finished, shotErr = true, err })
						return true
					}},
					uiStep{"shown", func(u *ui) bool { return finished && !u.fullPages.layer.TransitionRunning() }},
					stepFrames(3),
					uiStep{"inside the card", func(u *ui) bool {
						if shotErr != nil {
							failf("%s: %v", shot, shotErr)
							return true
						}
						v := storyViewerOf(u.c.Host())
						card := setTestFind(v.root, "story-card")[0]
						cb, _ := boxIn(card, u.window)
						var problems []string
						if cb.x < 0 || cb.right() > float64(u.window.Width()) || cb.y < 0 || cb.bottom() > float64(u.window.Height()) {
							problems = append(problems, fmt.Sprintf("the card at x %.0f..%.0f y %.0f..%.0f leaves the %dx%d window",
								cb.x, cb.right(), cb.y, cb.bottom(), u.window.Width(), u.window.Height()))
						}
						for _, w := range outside(card, card) {
							problems = append(problems, "outside the card: "+w)
						}
						if hint := placeholderOf(v.reply); !v.actions.Mapped() || hint == nil {
							problems = append(problems, "no reply row with a hint")
						} else if hint.Layout().IsEllipsized() {
							problems = append(problems, fmt.Sprintf("the hint %q is cut short (%d px)", hint.Text(), hint.Width()))
						}
						if shot == "m5-status-text" {
							tb, _ := boxIn(v.text, card)
							top, _ := boxIn(setTestFind(card, "story-top")[0], card)
							foot, _ := boxIn(v.actions, card)
							if tb.y < top.bottom()-0.5 || tb.bottom() > foot.y+0.5 {
								if a := v.textArea.VAdjustment(); a.Upper()-a.PageSize() < 0.5 {
									problems = append(problems, fmt.Sprintf("the text at y %.0f..%.0f runs under the header (to %.0f) or the reply row (from %.0f)",
										tb.y, tb.bottom(), top.bottom(), foot.y))
								}
							}
							ab, _ := boxIn(v.textArea, card)
							if ab.y < top.bottom()-0.5 || ab.bottom() > foot.y+0.5 {
								problems = append(problems, fmt.Sprintf("the text's area at y %.0f..%.0f is under the header (to %.0f) or the reply row (from %.0f)",
									ab.y, ab.bottom(), top.bottom(), foot.y))
							}
						}
						// A window of the usual sizes keeps the portrait card.
						if size == "800x600" || size == "1280x800" {
							if w, _ := storyCardSize(1<<20, int(cb.h), 0); int(cb.w) != w {
								problems = append(problems, fmt.Sprintf("the card is %.0fx%.0f, want the %d px wide portrait", cb.w, cb.h, w))
							}
						}
						if len(problems) > 0 {
							failf("window %dx%d, card %.0fx%.0f: %s", u.window.Width(), u.window.Height(), cb.w, cb.h, strings.Join(problems, "; "))
						}
						return true
					}},
				)...)
			})
		}
	}
}

// TestStatusCardKeepsWidthWhileTyping: the card is as wide with a reply
// being typed (the quick reactions and the heart give way to the text and
// the send button) as with an empty reply field, at every UI scale, in
// the smallest window and in the default one; the reply field still
// gains the reactions' room while typing.
func TestStatusCardKeepsWidthWhileTyping(t *testing.T) {
	for _, scale := range []int{80, 100, 150} {
		for _, size := range []string{settingsLayoutMin, "1280x800"} {
			t.Run(fmt.Sprintf("%d%% in %s", scale, size), func(t *testing.T) {
				t.Setenv("W4L_TEST_WINDOW", size)
				setupStatus(t)
				var finished bool
				var shotErr error
				var v *storyViewer
				var card gtk.Widgetter
				var idle, idleEntry float64
				width := func(u *ui, w gtk.Widgetter) float64 { b, _ := boxIn(w, u.window); return b.w }
				runUISteps(t, newM5(t), Options{}, steps(patient(stepLoaded, 3),
					uiStep{"scale", func(u *ui) bool { applyFontScale(u.c.Host(), scale); return true }},
					stepFrames(3),
					uiStep{"open the viewer", func(u *ui) bool {
						extensions.shots["m5-status-text"](u.c.Host(), func(err error) { finished, shotErr = true, err })
						return true
					}},
					uiStep{"shown", func(u *ui) bool { return finished && !u.fullPages.layer.TransitionRunning() }},
					stepFrames(3),
					uiStep{"empty reply field", func(u *ui) bool {
						if shotErr != nil {
							failf("viewer: %v", shotErr)
							return true
						}
						v = storyViewerOf(u.c.Host())
						card = setTestFind(v.root, "story-card")[0]
						idle, idleEntry = width(u, card), width(u, v.reply)
						if !v.heart.Mapped() || !v.quick.Mapped() || v.send.Mapped() || idle <= 0 {
							failf("idle: heart %v quick %v send %v, card %.0f px", v.heart.Mapped(), v.quick.Mapped(), v.send.Mapped(), idle)
						}
						v.reply.SetText("x")
						return true
					}},
					stepFrames(3),
					uiStep{"typing", func(u *ui) bool {
						if v.heart.Mapped() || v.quick.Mapped() || !v.send.Mapped() {
							failf("typing: heart %v quick %v send %v", v.heart.Mapped(), v.quick.Mapped(), v.send.Mapped())
						}
						if got := width(u, card); got != idle {
							failf("window %dx%d: the card is %.0f px wide while typing, %.0f px before", u.window.Width(), u.window.Height(), got, idle)
						}
						if got := width(u, v.reply); got <= idleEntry {
							failf("the reply field is %.0f px wide while typing, %.0f px before: it did not take the reactions' room", got, idleEntry)
						}
						if got := outside(card, card); len(got) > 0 {
							failf("outside the card while typing: %s", strings.Join(got, "; "))
						}
						v.reply.SetText("")
						return true
					}},
					stepFrames(3),
					uiStep{"empty again", func(u *ui) bool {
						if !v.heart.Mapped() || !v.quick.Mapped() || v.send.Mapped() {
							failf("emptied: heart %v quick %v send %v", v.heart.Mapped(), v.quick.Mapped(), v.send.Mapped())
						}
						if got := width(u, card); got != idle {
							failf("the card is %.0f px wide after the reply was emptied, %.0f px before", got, idle)
						}
						if got := width(u, v.reply); got != idleEntry {
							failf("the reply field is %.0f px wide after the reply was emptied, %.0f px before", got, idleEntry)
						}
						return true
					}},
				)...)
			})
		}
	}
}
