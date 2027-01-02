// GTK display tests that dropped Status rows are freed (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"sync/atomic"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// TestStatusRowsReleased: the Status list builds its rows again on every
// change (a new update, a viewed one, the prune timer). The rows it drops
// are freed with everything in them, and the widgets in them that follow
// the UI scale (ring, avatar, preview) leave no scaler behind: the number
// of live scalers is the same after any number of renders.
//
// Before, the ring's draw func held the ring box it sits in: draw funcs are
// roots of gotk4's registry, so the row's widgets from the ring box down
// were never freed and their scalers piled up with every render.
func TestStatusRowsReleased(t *testing.T) {
	sc := chatScene{"m5", "", 1280, 800, 100, true}
	var freed atomic.Int32
	watched, rows := 0, 0
	var before, after int
	gone := func() bool { return int(freed.Load()) == watched }
	runChatScene(t, sc, steps(
		stepTab(statusTabID),
		uiStep{"rows shown", func(u *ui) bool {
			tab := statusTabIn(u)
			return tab != nil && len(tab.rings) > 1 && tab.rings[0].Mapped()
		}},
		stepSettled(5),
		uiStep{"watch the rows, render again, then drop them", func(u *ui) bool {
			tab := statusTabIn(u)
			collectGarbage(func() bool { return false })
			sweepUIScalers()
			before = liveUIScalers()
			rows = len(tab.rows)
			prev := append([]*gtk.ListBoxRow(nil), tab.rows...)
			for _, r := range tab.rows {
				watched += watchTree(r, &freed)
			}
			for range 5 {
				tab.render()
			}
			if len(tab.rows) != rows {
				failf("%d rows after rendering again, %d before", len(tab.rows), rows)
			}
			for i := range prev {
				if prev[i].Object.Native() != tab.rows[i].Object.Native() {
					failf("row %d was rebuilt instead of reused", i)
				}
			}
			tab.groups = nil
			tab.render()
			return true
		}},
		stepSettled(10),
		uiStep{"collect", func(u *ui) bool {
			collectGarbage(gone)
			return true
		}},
		stepSettled(5),
		uiStep{"collect again", func(u *ui) bool {
			collectGarbage(gone)
			sweepUIScalers()
			after = liveUIScalers()
			return true
		}},
	)...)
	t.Logf("%d of %d widgets of the first %d rows freed; live scalers %d before, %d after five more renders",
		freed.Load(), watched, rows, before, after)
	if got := int(freed.Load()); got < watched*95/100 {
		t.Errorf("dropped status rows leak: %d of %d widgets freed", got, watched)
	}
	if after > before {
		t.Errorf("%d live scalers after five more renders of the same rows, %d before", after, before)
	}
}

// TestStatusRowsAddNoScalers: a status row follows the UI scale without a
// scaler of its own besides its avatar's. The ring, the preview over the
// avatar and the preview's picture are sized when the row is built, and the
// tab builds its rows again when the scale changes: rows come and go with
// every status event, and each scaler of a row is one more entry to keep.
func TestStatusRowsAddNoScalers(t *testing.T) {
	sc := chatScene{"m5", "", 1280, 800, 100, true}
	var perRow []int
	previews := 0
	runChatScene(t, sc, steps(
		stepTab(statusTabID),
		uiStep{"rows shown", func(u *ui) bool {
			tab := statusTabIn(u)
			return tab != nil && len(tab.rings) > 1 && tab.rings[0].Mapped()
		}},
		uiStep{"build each row once more", func(u *ui) bool {
			tab := statusTabIn(u)
			for _, g := range tab.display {
				before := liveUIScalers()
				row, ring, _ := tab.newRow(g, false)
				perRow = append(perRow, liveUIScalers()-before)
				// What lies over the drawn ring: the avatar and a preview.
				if layer, ok := ring.FirstChild().(*gtk.Overlay); ok {
					n := 0
					for c := gtk.BaseWidget(layer).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
						n++
					}
					if n > 2 {
						previews++
					}
				}
				releaseGoHandlers(row)
			}
			return true
		}},
	)...)
	if len(perRow) < 2 || previews == 0 {
		t.Fatalf("%d status rows built, %d with a preview", len(perRow), previews)
	}
	for i, n := range perRow {
		if n != 1 {
			t.Errorf("status row %d registered %d scalers, want 1 (its avatar's)", i, n)
		}
	}
}

// TestStatusListRescales: a scale change while the Status list shows builds
// the rows again for the new scale. Ring, avatar and preview have the
// scaled sizes, and a preview's picture is decoded for its new size (it
// used to keep the 40 px texture of the scale it was built at until the
// next status event, stretched to 60 px at 150%).
func TestStatusListRescales(t *testing.T) {
	sc := chatScene{"m5", "", 1280, 800, 100, true}
	type shape struct {
		ring, avatar, preview, texture int
	}
	read := func(u *ui) (shape, bool) {
		tab := statusTabIn(u)
		if tab == nil {
			return shape{}, false
		}
		for _, ring := range tab.rings {
			layer, ok := ring.FirstChild().(*gtk.Overlay)
			if !ok || !ring.Mapped() {
				return shape{}, false
			}
			s := shape{ring: ring.Width()}
			for c := gtk.BaseWidget(layer).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				w := gtk.BaseWidget(c)
				clip, isClip := w.Cast().(*gtk.Overlay)
				switch {
				case sameObject(w, layer.Child()):
				case !isClip:
					s.avatar = w.Width()
				default:
					s.preview = w.Width()
					for p := gtk.BaseWidget(clip).FirstChild(); p != nil; p = gtk.BaseWidget(p).NextSibling() {
						if pic, ok := p.(*gtk.Picture); ok && pic.Paintable() != nil {
							// Decoded to fit the preview: its longer side.
							s.texture = max(pic.Paintable().IntrinsicWidth(), pic.Paintable().IntrinsicHeight())
						}
					}
				}
			}
			if s.preview > 0 {
				return s, s.texture > 0 // the row with a photo preview, once its picture is loaded
			}
		}
		return shape{}, false
	}
	var at100, at150 shape
	factor := 1
	runChatScene(t, sc, steps(
		stepTab(statusTabID),
		uiStep{"preview loaded at 100%", func(u *ui) bool {
			var ok bool
			at100, ok = read(u)
			factor = max(statusTabIn(u).root.ScaleFactor(), 1)
			return ok
		}},
		uiStep{"scale to 150%", func(u *ui) bool { applyFontScale(u.c.host(), 150); return true }},
		stepSettled(10),
		uiStep{"preview loaded at 150%", func(u *ui) bool {
			var ok bool
			at150, ok = read(u)
			return ok && at150.ring != at100.ring
		}},
	)...)
	if want := (shape{48, 40, 40, 40 * factor}); at100 != want {
		t.Errorf("at 100%%: %+v, want %+v", at100, want)
	}
	if want := (shape{72, 60, 60, 60 * factor}); at150 != want {
		t.Errorf("after the change to 150%%: %+v, want %+v", at150, want)
	}
}
