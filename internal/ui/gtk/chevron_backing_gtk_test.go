//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// chevronCase is one bubble kind under the message-menu arrow.
type chevronCase struct {
	name  string
	id    string // message
	class string // the arrow's backing class ("" = the bubble-coloured patch)
}

// chevronHover is what a hovered bubble looks like next to its look at
// rest.
type chevronHover struct {
	row         *timelineRow
	rest, hover *painted         // the bubble with its overlays (bubbleWrap)
	box, glyph  image.Rectangle  // the arrow's button and its glyph, in bubbleWrap coordinates
	changed     []image.Point    // pixels that differ between rest and hover
	bounds      image.Rectangle  // of changed
	owner       *image.Rectangle // the card or picture beneath the arrow (over-* classes)
}

// pixelsDiffer reports a visible difference (more than rounding).
func pixelsDiffer(a, b color.NRGBA) bool {
	d := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	return d(a.R, b.R) > 3 || d(a.G, b.G) > 3 || d(a.B, b.B) > 3 || d(a.A, b.A) > 3
}

// stepsChevronHover brings message id of chatID on screen, renders its
// bubble at rest, hovers it (the state a real pointer sets on the bubble
// and its ancestors), renders it again and hands the result to check.
func stepsChevronHover(chatID, id, dir string, check func(u *ui, h *chevronHover)) []uiStep {
	var jumped, found bool
	hv := &chevronHover{}
	return []uiStep{
		{"jump to " + id, func(u *ui) bool {
			u.c.host().JumpToMessage(chatID, id, func(ok bool) { jumped, found = true, ok })
			return true
		}},
		{"row of " + id, func(u *ui) bool {
			if jumped && !found {
				failf("%s: message not found", id)
				return true
			}
			hv.row = boundRowOf(u.c.host(), id)
			if !jumped || hv.row == nil || hv.row.menu == nil || hv.row.bubbleWrap == nil || !hv.row.bubbleWrap.Mapped() {
				return false
			}
			// A pointer resting over the test window may hover the row.
			hv.row.bubbleWrap.UnsetStateFlags(gtk.StateFlagPrelight)
			return true
		}},
		// Pictures and posters load after the row is bound; the jump's
		// highlight ends.
		stepSettle("media of "+id, 800*time.Millisecond),
		{"rest " + id, func(u *ui) bool {
			var err error
			if hv.rest, err = paintedNRGBA(hv.row.bubbleWrap, dir); err != nil {
				failf("%s: render at rest: %v", id, err)
				return true
			}
			hv.row.bubbleWrap.SetStateFlags(gtk.StateFlagPrelight, false)
			return true
		}},
		stepSettle("hover of "+id, 450*time.Millisecond), // the arrow slides in over 120 ms
		{"hovered " + id, func(u *ui) bool {
			w := hv.row
			var err error
			if hv.hover, err = paintedNRGBA(w.bubbleWrap, dir); err != nil {
				failf("%s: render hovered: %v", id, err)
				return true
			}
			hv.box, _ = paintRectIn(w.menu.chevron, w.bubbleWrap)
			hv.glyph, _ = paintRectIn(w.menu.chevron.Child(), w.bubbleWrap)
			hv.changed, hv.bounds = nil, image.Rectangle{}
			for y := 0; y < w.bubbleWrap.Height(); y++ {
				for x := 0; x < w.bubbleWrap.Width(); x++ {
					if pixelsDiffer(hv.rest.at(x, y), hv.hover.at(x, y)) {
						hv.changed = append(hv.changed, image.Pt(x, y))
						hv.bounds = hv.bounds.Union(image.Rect(x, y, x+1, y+1))
					}
				}
			}
			hv.owner = nil
			for _, c := range []string{chevronOverArt, chevronOverQuote, chevronOverLink} {
				if !w.menu.chevron.HasCSSClass(c) {
					continue
				}
				// The button's corner is the owner's corner: find the owner
				// again from the widget beneath the glyph.
				b, _ := w.menu.chevron.ComputeBounds(w.bubble)
				if _, o, _, ok := w.menu.surfaceAt(float64(b.X())+float64(b.Width())*chevronGlyphX,
					float64(b.Y())+float64(b.Height())*chevronGlyphY); ok && o != nil {
					r, _ := paintRectIn(o, w.bubbleWrap)
					hv.owner = &r
				}
			}
			check(u, hv)
			w.bubbleWrap.UnsetStateFlags(gtk.StateFlagPrelight)
			return true
		}},
		stepSettle("leave "+id, 200*time.Millisecond),
	}
}

// backingClassOf is the backing class on the arrow now ("" = none).
func backingClassOf(w *timelineRow) string {
	got := ""
	for _, c := range chevronBackingClasses {
		if w.menu.chevron.HasCSSClass(c) {
			got += c
		}
	}
	return got
}

// checkChevronCase checks one hovered bubble against its case: the
// backing class, and what the hover changed on screen.
func checkChevronCase(theme string, tc chevronCase, h *chevronHover) {
	w := h.row
	fail := func(format string, args ...any) {
		failf("%s/%s: %s", theme, tc.name, fmt.Sprintf(format, args...))
	}
	if got := backingClassOf(w); got != tc.class {
		fail("backing class %q, want %q", got, tc.class)
		return
	}
	if len(h.changed) == 0 {
		fail("hover shows no arrow")
		return
	}
	if !h.bounds.In(h.box) {
		fail("hover changed pixels outside the arrow's button: %v, button %v", h.bounds, h.box)
	}
	arrow := textColorOf(w.menu.chevron.Child())
	switch tc.class {
	case chevronBare:
		// No backing: only the glyph itself appears.
		if !h.bounds.In(h.glyph) {
			fail("a patch shows around the arrow: changed %v, glyph %v", h.bounds, h.glyph)
		}
	case chevronOverQuote, chevronOverLink:
		// The backing has the card's colour: around the glyph the card's
		// bare surface stays as it was; only text under it fades.
		if h.owner == nil {
			break
		}
		card := h.rest.at(h.owner.Max.X-12, h.owner.Max.Y-2)
		for _, p := range h.changed {
			if !p.In(h.glyph) && !pixelsDiffer(h.rest.at(p.X, p.Y), card) {
				fail("a patch shows on the card at %v: %v became %v", p, card, h.hover.at(p.X, p.Y))
				break
			}
		}
	case chevronOverArt:
		if arrow != (color.NRGBA{0xff, 0xff, 0xff, 0xff}) {
			fail("arrow on a picture is %v, want white", arrow)
		}
		// A shade: beside the glyph the picture got darker.
		p := image.Pt(h.glyph.Min.X+h.glyph.Dx()/5, h.glyph.Min.Y+h.glyph.Dy()/2) // left of the strokes
		a, b := h.rest.at(p.X, p.Y), h.hover.at(p.X, p.Y)
		if int(b.R)+int(b.G)+int(b.B) > (int(a.R)+int(a.G)+int(a.B))*85/100 {
			fail("no shade beside the arrow: %v at rest, %v hovered", a, b)
		}
		// The shade fades out inside the button: no edge on any side.
		mx, my := h.box.Min.X+h.box.Dx()/2, h.box.Min.Y+h.box.Dy()/2
		for _, q := range []image.Point{{h.box.Min.X, my}, {h.box.Max.X - 1, my}, {mx, h.box.Min.Y}, {mx, h.box.Max.Y - 1}} {
			if pixelsDiffer(h.rest.at(q.X, q.Y), h.hover.at(q.X, q.Y)) {
				fail("the shade has an edge at %v", q)
			}
		}
	}
	if tc.class == chevronOverArt || tc.class == chevronOverQuote || tc.class == chevronOverLink {
		if h.owner == nil {
			fail("no card or picture beneath the arrow")
			return
		}
		// (Within a pixel: at other UI scales the layout has half pixels.)
		if dx, dy := h.box.Max.X-h.owner.Max.X, h.box.Min.Y-h.owner.Min.Y; !h.box.In(*h.owner) || dx < -1 || dy > 1 {
			cb, _ := w.menu.chevron.ComputeBounds(w.bubble)
			fail("the arrow's button %v is not in the top right corner of %v (bounds %.2f,%.2f %.2fx%.2f, margins %d %d)", h.box, *h.owner,
				cb.X(), cb.Y(), cb.Width(), cb.Height(), w.menu.chevron.MarginTop(), w.menu.chevron.MarginEnd())
		}
	} else if w.menu.chevron.MarginTop() != 0 || w.menu.chevron.MarginEnd() != 0 {
		fail("the arrow is offset by %d, %d", w.menu.chevron.MarginTop(), w.menu.chevron.MarginEnd())
	}
}

// TestChevronBackingFollowsWhatIsBeneath hovers one bubble of each kind
// in both themes: the arrow gets a dark shade only on a picture, takes
// the colour of a quote or link card, and gets nothing over a document,
// an audio player or beside a voice note's avatar.
func TestChevronBackingFollowsWhatIsBeneath(t *testing.T) {
	m3 := []chevronCase{
		{"quoted text, sent", fake.M3MsgReply, chevronOverQuote},
		{"quoted text, received", fake.M3MsgReplyMissing, chevronOverQuote},
		{"link preview without a picture", fake.M3MsgLinkNoThumb, chevronOverLink},
		{"link preview with a picture", fake.M3MsgLink, chevronOverArt},
	}
	m4 := []chevronCase{
		{"photo", fake.M4MsgImage, chevronOverArt},
		{"sticker", fake.M4MsgSticker, chevronOverArt},
		{"document", fake.M4MsgDoc, chevronBare},
		{"voice note", fake.M4MsgVoice, chevronBare},
		{"audio file", fake.M4MsgAudio, chevronBare},
		{"quote with a thumbnail", "m4-reply-image", chevronOverArt},
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme+"/m3", func(t *testing.T) {
			dir := t.TempDir()
			all := []any{stepLoaded, stepOpen(fake.M3DirectID)}
			for _, tc := range m3 {
				all = append(all, stepsChevronHover(fake.M3DirectID, tc.id, dir, func(_ *ui, h *chevronHover) {
					checkChevronCase(theme, tc, h)
				}))
			}
			runUISteps(t, newM3(t), Options{Theme: theme}, steps(all...)...)
		})
		t.Run(theme+"/m4", func(t *testing.T) {
			withCacheDir(t)
			dir := t.TempDir()
			all := []any{stepLoaded, stepOpen(fake.M4ChatID)}
			for _, tc := range m4 {
				all = append(all, stepsChevronHover(fake.M4ChatID, tc.id, dir, func(_ *ui, h *chevronHover) {
					checkChevronCase(theme, tc, h)
				}))
			}
			runUISteps(t, m4Fake(t, 20*time.Millisecond), Options{Theme: theme}, steps(all...)...)
		})
	}
}

// TestChevronPatchOnPlainBubbles: over the bubble's own surface the
// arrow keeps its patch in the bubble's colour, sent and received, in
// both themes: the timestamp beneath it is hidden, nothing else changes.
func TestChevronPatchOnPlainBubbles(t *testing.T) {
	bubble := map[string]map[bool]string{ // theme, sent
		"dark":  {true: "#144d37", false: "#242626"},
		"light": {true: "#d9fdd3", false: "#ffffff"},
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			dir := t.TempDir()
			all := []any{stepLoaded, stepOpen(fake.M3DirectID)}
			for id, sent := range map[string]bool{fake.M3MsgOwnRecent: true, fake.M3MsgQuoteTarget: false} {
				all = append(all, stepsChevronHover(fake.M3DirectID, id, dir, func(_ *ui, h *chevronHover) {
					if got := backingClassOf(h.row); got != "" {
						failf("%s: backing class %q on a text bubble", id, got)
						return
					}
					if len(h.changed) == 0 || !h.bounds.In(h.box) {
						failf("%s: hover changed %v, button %v", id, h.bounds, h.box)
					}
					// The patch hides the time and ticks beneath the arrow:
					// their pixels turn into the bubble's colour.
					hidden := 0
					for _, p := range h.changed {
						if rgbNear(h.hover.at(p.X, p.Y), rgbHex(bubble[theme][sent]), 2) {
							hidden++
						}
					}
					if hidden < 10 {
						failf("%s: no patch in the bubble colour %s: %d pixels of the time hidden", id, bubble[theme][sent], hidden)
					}
				}))
			}
			runUISteps(t, newM3(t), Options{Theme: theme}, steps(all...)...)
		})
	}
}

// TestChevronBackingFollowsCardHover: a hovered quote card is darker,
// and the arrow's backing with it, so no lighter patch shows in the
// card's corner. The backing is opaque there: the test compares it with
// the card beside it.
func TestChevronBackingFollowsCardHover(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			dir := t.TempDir()
			var w *timelineRow
			same := func(state string) {
				img, err := paintedNRGBA(w.bubbleWrap, dir)
				if err != nil {
					failf("%s: render: %v", state, err)
					return
				}
				box, _ := paintRectIn(w.menu.chevron, w.bubbleWrap)
				card, _ := paintRectIn(w.menu.backingCard, w.bubbleWrap)
				// Inside the backing's opaque middle, clear of the glyph's
				// strokes; and the card's own colour at its bottom edge.
				in := img.at(box.Min.X+box.Dx()*20/34, box.Min.Y+box.Dy()*8/30)
				ref := img.at(card.Max.X-12, card.Max.Y-2)
				if !rgbNear(in, ref, 2) {
					failf("%s: backing %v, card %v", state, in, ref)
				}
			}
			hoverCard := func(id string) []uiStep {
				return steps(
					stepsChevronHover(fake.M3DirectID, id, dir, func(u *ui, h *chevronHover) { w = h.row }),
					uiStep{"hover the bubble " + id, func(u *ui) bool {
						w.bubbleWrap.SetStateFlags(gtk.StateFlagPrelight, false)
						return true
					}},
					stepSettle("hover", 450*time.Millisecond),
					uiStep{"at rest", func(u *ui) bool {
						if w.menu.backingCard == nil || w.menu.chevron.HasCSSClass(chevronCardHover) {
							failf("no card beneath the arrow, or hovered already")
							return true
						}
						same("card at rest")
						// The pointer moves onto the card.
						w.menu.backingCard.SetStateFlags(gtk.StateFlagPrelight, false)
						w.menu.syncCardHover()
						return true
					}},
					stepSettle("card hover", 450*time.Millisecond),
					uiStep{"card hovered", func(u *ui) bool {
						if !w.menu.chevron.HasCSSClass(chevronCardHover) {
							failf("the backing did not follow the card's hover")
						}
						same("card hovered")
						w.menu.backingCard.UnsetStateFlags(gtk.StateFlagPrelight)
						w.menu.syncCardHover()
						if w.menu.chevron.HasCSSClass(chevronCardHover) {
							failf("the backing kept the hover look")
						}
						w.bubbleWrap.UnsetStateFlags(gtk.StateFlagPrelight)
						return true
					}},
				)
			}
			all := []any{stepLoaded, stepOpen(fake.M3DirectID)}
			for _, id := range []string{fake.M3MsgReply, fake.M3MsgLinkNoThumb} {
				all = append(all, hoverCard(id))
			}
			runUISteps(t, newM3(t), Options{Theme: theme}, steps(all...)...)
		})
	}
}

// TestChevronBackingOnKeyboardFocusAndMenu: the backing is also decided
// when the arrow shows without a pointer: with the keyboard focus on it
// and when the menu opens.
func TestChevronBackingOnKeyboardFocusAndMenu(t *testing.T) {
	var w *timelineRow
	runUISteps(t, newM3(t), Options{Theme: "dark"}, steps(
		stepLoaded, stepOpen(fake.M3DirectID),
		stepSettle("layout", 300*time.Millisecond),
		uiStep{"focus the arrow", func(u *ui) bool {
			w = boundRowOf(u.c.host(), fake.M3MsgReply)
			if w == nil || w.menu == nil {
				failf("no row")
				return true
			}
			if got := backingClassOf(w); got != "" {
				failf("backing class %q before the arrow ever showed", got)
			}
			w.menu.chevron.GrabFocus()
			return true
		}},
		stepSettle("focus", 100*time.Millisecond),
		uiStep{"focused", func(u *ui) bool {
			if got := backingClassOf(w); got != chevronOverQuote {
				failf("backing class %q with the focus on the arrow, want %q", got, chevronOverQuote)
			}
			// Another message in the same row widget: the menu decides anew.
			for _, c := range chevronBackingClasses {
				w.menu.chevron.RemoveCSSClass(c)
			}
			if !w.menu.open(nil) {
				failf("menu did not open")
			}
			if got := backingClassOf(w); got != chevronOverQuote {
				failf("backing class %q with the menu open, want %q", got, chevronOverQuote)
			}
			w.menu.close()
			return true
		}},
	)...)
}

// TestChevronPatchStaysOffAPhotoUnderASenderName: in a group the sender's
// name lies above a received photo. Whatever backing the arrow gets
// there, it cuts nothing out of the photo below the name.
func TestChevronPatchStaysOffAPhotoUnderASenderName(t *testing.T) {
	withCacheDir(t)
	dir := t.TempDir()
	runUISteps(t, m4Fake(t, 20*time.Millisecond), Options{Theme: "dark"}, steps(
		stepLoaded, stepOpen(fake.M4GroupID),
		stepsChevronHover(fake.M4GroupID, fake.M4MsgFailed, dir, func(_ *ui, h *chevronHover) {
			w := h.row
			if !w.sender.Visible() {
				failf("the fixture shows no sender name")
				return
			}
			if got := backingClassOf(w); got != "" && got != chevronBare {
				failf("backing class %q over a sender name", got)
			}
			frames := setTestFind(w.bubble, "media-frame")
			if len(frames) == 0 {
				failf("no picture in the bubble")
				return
			}
			frame, _ := paintRectIn(frames[0], w.bubbleWrap)
			if len(h.changed) == 0 || !h.bounds.In(h.box) {
				failf("hover changed %v, button %v", h.bounds, h.box)
			}
			for _, p := range h.changed {
				if p.In(frame) && !p.In(h.glyph) {
					failf("the arrow's backing covers the photo at %v (photo %v)", p, frame)
					break
				}
			}
		}),
	)...)
}

// TestChevronBackingAtUIScales: at 80 % and 150 % the arrow's button
// still lands in the corner of the card or picture beneath it, with the
// same looks.
func TestChevronBackingAtUIScales(t *testing.T) {
	cases := []chevronCase{
		{"quoted text", fake.M3MsgReply, chevronOverQuote},
		{"link preview without a picture", fake.M3MsgLinkNoThumb, chevronOverLink},
		{"link preview with a picture", fake.M3MsgLink, chevronOverArt},
	}
	for _, percent := range []int{80, 150} {
		t.Run(fmt.Sprint(percent), func(t *testing.T) {
			dir := t.TempDir()
			all := []any{stepLoaded, stepOpen(fake.M3DirectID),
				uiStep{"scale", func(u *ui) bool { applyFontScale(u.c.host(), percent); return true }},
				stepSettle("restyle", 800*time.Millisecond)}
			for _, tc := range cases {
				all = append(all, stepsChevronHover(fake.M3DirectID, tc.id, dir, func(_ *ui, h *chevronHover) {
					checkChevronCase(fmt.Sprintf("%d%%", percent), tc, h)
				}))
			}
			all = append(all, uiStep{"unscale", func(u *ui) bool { applyFontScale(u.c.host(), 100); return true }})
			runUISteps(t, newM3(t), Options{Theme: "dark"}, steps(all...)...)
		})
	}
}
