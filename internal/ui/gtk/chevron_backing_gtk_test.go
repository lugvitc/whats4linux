//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"image/color"
	"math"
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
	// onWallpaper: nothing opaque lies beneath the arrow (a sticker's
	// clear corner): the glyph must read on the chat wallpaper.
	onWallpaper bool
	// moving: the bubble animates, so its renders at rest and hovered
	// differ anyway and are not compared.
	moving bool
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
	rtl         bool             // the arrow hangs on the bubble's left edge
}

// chevronOwnerRect is the card or picture the backing class stands for:
// the outermost one of its kind beneath the glyph, in bubbleWrap
// coordinates (nil = none there).
func chevronOwnerRect(w *timelineRow, class string, glyph image.Rectangle) *image.Rectangle {
	var cands []gtk.Widgetter
	switch class {
	case chevronOverQuote:
		for _, c := range setTestFind(w.bubble, "quote") {
			cands = append(cands, c)
		}
	case chevronOverLink:
		for _, c := range setTestFind(w.bubble, "link-preview") {
			cands = append(cands, c)
		}
	case chevronOverArt:
		for _, c := range setTestFind(w.bubble, "media-frame") {
			cands = append(cands, c)
		}
		var walk func(p gtk.Widgetter)
		walk = func(p gtk.Widgetter) {
			if _, ok := p.(*gtk.Picture); ok {
				cands = append(cands, p)
			}
			for c := gtk.BaseWidget(p).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				walk(c)
			}
		}
		walk(w.bubble)
	}
	at := glyph.Min.Add(glyph.Size().Div(2))
	var best *image.Rectangle
	for _, c := range cands {
		if !gtk.BaseWidget(c).Mapped() {
			continue
		}
		r, ok := paintRectIn(c, w.bubbleWrap)
		if ok && at.In(r) && (best == nil || r.Dx()*r.Dy() > best.Dx()*best.Dy()) {
			best = &r
		}
	}
	return best
}

// contrastRatio is the WCAG contrast of two opaque colours.
func contrastRatio(a, b color.NRGBA) float64 {
	lum := func(c color.NRGBA) float64 {
		ch := func(v uint8) float64 {
			x := float64(v) / 255
			if x <= 0.03928 {
				return x / 12.92
			}
			return math.Pow((x+0.055)/1.055, 2.4)
		}
		return 0.2126*ch(c.R) + 0.7152*ch(c.G) + 0.0722*ch(c.B)
	}
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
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
	var since time.Time // of the bubble's present hover state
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
			return jumped && hv.row != nil && hv.row.menu != nil && hv.row.bubbleWrap != nil && hv.row.bubbleWrap.Mapped()
		}},
		// Pictures and posters load after the row is bound; the jump's
		// scrolling and highlight end.
		stepSettle("media of "+id, 800*time.Millisecond),
		// The compositor's pointer may rest on this very row, and GTK looks
		// again at what is beneath the pointer after some layouts: the
		// bubble must stay without hover for a while before the render at
		// rest, and hovered for a while before the other.
		{"rest " + id, func(u *ui) bool {
			if hv.row.bubbleWrap.StateFlags()&gtk.StateFlagPrelight != 0 || since.IsZero() {
				chevronUnhover(hv.row)
				since = time.Now()
				return false
			}
			if time.Since(since) < 300*time.Millisecond { // the arrow slides out over 120 ms
				return false
			}
			var err error
			if hv.rest, err = paintedNRGBA(hv.row.bubbleWrap, dir); err != nil {
				failf("%s: render at rest: %v", id, err)
				return true
			}
			hv.row.bubbleWrap.SetStateFlags(gtk.StateFlagPrelight, false)
			since = time.Now()
			return true
		}},
		{"hovered " + id, func(u *ui) bool {
			w := hv.row
			if w.bubbleWrap.StateFlags()&gtk.StateFlagPrelight == 0 {
				w.bubbleWrap.SetStateFlags(gtk.StateFlagPrelight, false)
				since = time.Now()
				return false
			}
			if time.Since(since) < 450*time.Millisecond { // slid in, moved into its corner
				return false
			}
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
			hv.rtl = w.menu.chevron.Direction() == gtk.TextDirRTL
			hv.owner = chevronOwnerRect(w, backingClassOf(w), hv.glyph)
			check(u, hv)
			w.bubbleWrap.UnsetStateFlags(gtk.StateFlagPrelight)
			return true
		}},
		stepSettle("leave "+id, 200*time.Millisecond),
	}
}

// chevronUnhover takes the hover state off w's bubble and off whatever
// lies in it, wherever the compositor's pointer happens to rest: GTK
// sets the state again only when the pointer moves.
func chevronUnhover(w *timelineRow) {
	var walk func(p gtk.Widgetter)
	walk = func(p gtk.Widgetter) {
		gtk.BaseWidget(p).UnsetStateFlags(gtk.StateFlagPrelight | gtk.StateFlagActive)
		for c := gtk.BaseWidget(p).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c)
		}
	}
	walk(w.bubbleWrap)
}

// stepsChevronRow waits for the bound row of message id and takes the
// hover state and any backing off it, wherever the pointer rests.
func stepsChevronRow(id string, row **timelineRow) []uiStep {
	return []uiStep{
		stepSettle("layout of "+id, 400*time.Millisecond),
		{"row of " + id, func(u *ui) bool {
			w := boundRowOf(u.c.host(), id)
			if w == nil || w.menu == nil || w.bubbleWrap == nil || !w.bubbleWrap.Mapped() {
				failf("%s: no row with a menu on screen", id)
				return true
			}
			*row = w
			chevronUnhover(w)
			for _, c := range chevronBackingClasses {
				w.menu.chevron.RemoveCSSClass(c)
			}
			return true
		}},
		stepSettle("unhover of "+id, 200*time.Millisecond),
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
	arrow := textColorOf(w.menu.chevron.Child())
	if tc.onWallpaper {
		wallpaper := rgbHex(map[bool]string{true: "#161717", false: "#efeae2"}[w.dark()])
		if c := contrastRatio(arrow, wallpaper); c < 4.5 {
			fail("arrow %v on the wallpaper %v: contrast %.2f", arrow, wallpaper, c)
		}
	}
	if h.rtl != (h.box.Max.X < w.bubbleWrap.Width()/2) && w.bubbleWrap.Width() > 3*h.box.Dx() {
		fail("the arrow's button %v is on the wrong side of a %d px bubble (right-to-left %v)", h.box, w.bubbleWrap.Width(), h.rtl)
	}
	if tc.moving {
		return
	}
	if len(h.changed) == 0 {
		fail("hover shows no arrow")
		return
	}
	if !h.bounds.In(h.box) {
		fail("hover changed pixels outside the arrow's button: %v, button %v", h.bounds, h.box)
	}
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
		card := h.rest.at(h.owner.Min.X+h.owner.Dx()/2, h.owner.Max.Y-2)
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
		p := image.Pt(h.glyph.Min.X+h.glyph.Dx()/5, h.glyph.Min.Y+h.glyph.Dy()/2) // beside the strokes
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
		// It is in the owner's corner on the arrow's side (within a pixel:
		// at other UI scales the layout has half pixels).
		dx, dy := h.owner.Max.X-h.box.Max.X, h.box.Min.Y-h.owner.Min.Y
		if h.rtl {
			dx = h.box.Min.X - h.owner.Min.X
		}
		if !h.box.In(*h.owner) || dx > 1 || dy > 1 {
			cb, _ := w.menu.chevron.ComputeBounds(w.bubble)
			fail("the arrow's button %v is not in the top corner of %v (bounds %.2f,%.2f %.2fx%.2f, margins %d %d)", h.box, *h.owner,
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
		{name: "quoted text, sent", id: fake.M3MsgReply, class: chevronOverQuote},
		{name: "quoted text, received", id: fake.M3MsgReplyMissing, class: chevronOverQuote},
		{name: "link preview without a picture", id: fake.M3MsgLinkNoThumb, class: chevronOverLink},
		{name: "link preview with a picture", id: fake.M3MsgLink, class: chevronOverArt},
	}
	m4 := []chevronCase{
		{name: "photo", id: fake.M4MsgImage, class: chevronOverArt},
		{name: "portrait photo", id: fake.M4MsgImagePortrait, class: chevronOverArt},
		// A sticker's frame is clear in its corner: no shade on the wallpaper.
		{name: "sticker", id: fake.M4MsgSticker, class: chevronBare, onWallpaper: true},
		{name: "animated sticker", id: fake.M4MsgStickerAnimated, class: chevronBare, onWallpaper: true, moving: true},
		{name: "document", id: fake.M4MsgDoc, class: chevronBare},
		{name: "voice note", id: fake.M4MsgVoice, class: chevronBare},
		{name: "audio file", id: fake.M4MsgAudio, class: chevronBare},
		{name: "quote with a thumbnail", id: "m4-reply-image", class: chevronOverArt},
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

// TestChevronBackingFollowsCardLook: a hovered quote or link card is
// darker, a pressed quote card darker still, and the arrow's backing with
// it, so no lighter patch shows in the card's corner. The backing is
// opaque there: the test compares it with the card beside it.
func TestChevronBackingFollowsCardLook(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			dir := t.TempDir()
			var w *timelineRow
			var card *gtk.Widget
			same := func(state string) {
				img, err := paintedNRGBA(w.bubbleWrap, dir)
				if err != nil {
					failf("%s: render: %v", state, err)
					return
				}
				box, _ := paintRectIn(w.menu.chevron, w.bubbleWrap)
				cr, _ := paintRectIn(card, w.bubbleWrap)
				// Inside the backing's opaque middle, clear of the glyph's
				// strokes; and the card's own colour at its bottom edge.
				in := img.at(box.Min.X+box.Dx()*20/34, box.Min.Y+box.Dy()*8/30)
				ref := img.at(cr.Min.X+cr.Dx()/2, cr.Max.Y-2)
				if !rgbNear(in, ref, 2) {
					failf("%s: backing %v, card %v", state, in, ref)
				}
			}
			look := func(id, class string) []uiStep {
				return steps(
					stepsChevronHover(fake.M3DirectID, id, dir, func(u *ui, h *chevronHover) { w = h.row }),
					uiStep{"hover the bubble " + id, func(u *ui) bool {
						cards := setTestFind(w.bubble, class)
						if len(cards) == 0 {
							failf("%s: no card", id)
							return true
						}
						card = cards[0]
						chevronUnhover(w)
						w.bubbleWrap.SetStateFlags(gtk.StateFlagPrelight, false)
						return true
					}},
					stepSettle("hover", 450*time.Millisecond),
					uiStep{"card at rest", func(u *ui) bool {
						same(id + ", card at rest")
						card.SetStateFlags(gtk.StateFlagPrelight, false) // the pointer moves onto the card
						return true
					}},
					stepSettle("card hover", 450*time.Millisecond),
					uiStep{"card hovered", func(u *ui) bool {
						same(id + ", card hovered")
						card.SetStateFlags(gtk.StateFlagActive, false) // and presses it
						return true
					}},
					stepSettle("card press", 450*time.Millisecond),
					uiStep{"card pressed", func(u *ui) bool {
						same(id + ", card pressed")
						card.UnsetStateFlags(gtk.StateFlagPrelight | gtk.StateFlagActive)
						return true
					}},
					stepSettle("card left", 450*time.Millisecond),
					uiStep{"card left", func(u *ui) bool {
						same(id + ", card left")
						w.bubbleWrap.UnsetStateFlags(gtk.StateFlagPrelight)
						return true
					}},
				)
			}
			runUISteps(t, newM3(t), Options{Theme: theme}, steps(
				stepLoaded, stepOpen(fake.M3DirectID),
				look(fake.M3MsgReply, "quote"),
				look(fake.M3MsgLinkNoThumb, "link-preview"),
			)...)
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
		stepsChevronRow(fake.M3MsgReply, &w),
		uiStep{"focus the arrow", func(u *ui) bool {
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

// TestChevronBackingIsRepeatable: deciding the backing again gives the
// same answer however often and whenever it is asked: right after the
// first decision (its new offset is not laid out yet), after the layout,
// and after the row was bound again.
func TestChevronBackingIsRepeatable(t *testing.T) {
	cases := []chevronCase{
		{name: "quoted text", id: fake.M3MsgReply, class: chevronOverQuote},
		{name: "link preview without a picture", id: fake.M3MsgLinkNoThumb, class: chevronOverLink},
		{name: "link preview with a picture", id: fake.M3MsgLink, class: chevronOverArt},
		{name: "text", id: fake.M3MsgOwnRecent, class: ""},
	}
	again := func(w *timelineRow, tc chevronCase, when string) {
		top, end := w.menu.chevron.MarginTop(), w.menu.chevron.MarginEnd()
		for i := 0; i < 300; i++ {
			w.menu.syncBacking()
			if got := backingClassOf(w); got != tc.class || w.menu.chevron.MarginTop() != top || w.menu.chevron.MarginEnd() != end {
				failf("%s, %s: call %d gave class %q offset %d,%d; want %q %d,%d", tc.name, when, i+1, got,
					w.menu.chevron.MarginTop(), w.menu.chevron.MarginEnd(), tc.class, top, end)
				return
			}
		}
	}
	all := []any{stepLoaded, stepOpen(fake.M3DirectID)}
	for _, tc := range cases {
		var w *timelineRow
		all = append(all,
			stepsChevronRow(tc.id, &w),
			uiStep{"hover " + tc.name, func(u *ui) bool {
				w.bubbleWrap.SetStateFlags(gtk.StateFlagPrelight, false) // decides the backing once
				if got := backingClassOf(w); got != tc.class {
					failf("%s: class %q on hover, want %q", tc.name, got, tc.class)
					return true
				}
				again(w, tc, "before the layout")
				return true
			}},
			stepSettle("layout", 300*time.Millisecond),
			uiStep{"after the layout " + tc.name, func(u *ui) bool {
				again(w, tc, "after the layout")
				// The row is bound again (a receipt, a name) while the arrow shows.
				w.menu.bound(w.text, nil)
				again(w, tc, "after a rebind")
				return true
			}},
			stepSettle("frames", 300*time.Millisecond),
			uiStep{"later " + tc.name, func(u *ui) bool {
				again(w, tc, "some frames after the rebind")
				w.bubbleWrap.UnsetStateFlags(gtk.StateFlagPrelight)
				return true
			}},
		)
	}
	runUISteps(t, newM3(t), Options{Theme: "dark"}, steps(all...)...)
}

// TestChevronBackingForgetsCardOnRebind: the card whose look the backing
// follows belongs to the bound message: binding the row again, or
// releasing it, lets go of the card.
func TestChevronBackingForgetsCardOnRebind(t *testing.T) {
	var w *timelineRow
	runUISteps(t, newM3(t), Options{Theme: "dark"}, steps(
		stepLoaded, stepOpen(fake.M3DirectID),
		stepsChevronRow(fake.M3MsgReply, &w),
		uiStep{"hover", func(u *ui) bool {
			w.bubbleWrap.SetStateFlags(gtk.StateFlagPrelight, false)
			if w.menu.backing.card == nil {
				failf("no card remembered for a quoted bubble")
				return true
			}
			w.menu.bound(w.text, nil)
			if w.menu.backing.card != nil {
				failf("the card is kept across a rebind")
			}
			w.menu.syncBacking()
			if w.menu.backing.card == nil {
				failf("no card after deciding again")
			}
			w.menu.close() // what releasing the row does
			if w.menu.backing.card != nil {
				failf("the card is kept after the row let go of its message")
			}
			w.bubbleWrap.UnsetStateFlags(gtk.StateFlagPrelight)
			return true
		}},
	)...)
}

// TestChevronBackingRightToLeft: in a right-to-left layout the arrow
// hangs on the bubble's left edge, and its backing is decided for that
// corner: the card's colour inside the card, a shade and a white glyph on
// a picture, the bubble's patch on text.
func TestChevronBackingRightToLeft(t *testing.T) {
	cases := []chevronCase{
		{name: "quoted text, sent", id: fake.M3MsgReply, class: chevronOverQuote},
		{name: "quoted text, received", id: fake.M3MsgReplyMissing, class: chevronOverQuote},
		{name: "link preview without a picture", id: fake.M3MsgLinkNoThumb, class: chevronOverLink},
		{name: "link preview with a picture", id: fake.M3MsgLink, class: chevronOverArt},
		{name: "text", id: fake.M3MsgOwnOld, class: ""},
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			testUI(t)
			gtk.WidgetSetDefaultDirection(gtk.TextDirRTL)
			t.Cleanup(func() { gtk.WidgetSetDefaultDirection(gtk.TextDirLTR) })
			dir := t.TempDir()
			all := []any{stepLoaded, stepOpen(fake.M3DirectID)}
			for _, tc := range cases {
				all = append(all, stepsChevronHover(fake.M3DirectID, tc.id, dir, func(_ *ui, h *chevronHover) {
					if !h.rtl {
						failf("the row is not laid out right to left")
						return
					}
					checkChevronCase(theme+"/rtl", tc, h)
				}))
			}
			runUISteps(t, newM3(t), Options{Theme: theme}, steps(all...)...)
		})
	}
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
		{name: "quoted text", id: fake.M3MsgReply, class: chevronOverQuote},
		{name: "link preview without a picture", id: fake.M3MsgLinkNoThumb, class: chevronOverLink},
		{name: "link preview with a picture", id: fake.M3MsgLink, class: chevronOverArt},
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
