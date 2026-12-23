package gtkui

import (
	"math"
	"slices"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The backing of the message-menu arrow (msgactions.go; the looks are in
// css/extensions.css).
//
// The arrow overlays the top right corner of a bubble (the top left one
// in a right-to-left layout). What it needs behind it depends on what
// lies there:
//
//   - the bubble's own surface, text and timestamp included: a patch in
//     the bubble's colour that hides the text (the default, no class);
//   - a quote or a link card with nothing but text in that corner: the
//     same in the card's colour, inside the card (over-quote, over-link;
//     card-hover and card-pressed while the pointer is on the card or
//     presses it, which darkens it);
//   - a picture: a soft dark shade and a white arrow, inside the picture
//     (over-art), where the picture is opaque there;
//   - anything else (a button, an icon, an avatar, a seek bar, two
//     different surfaces at once, or the clear corner of a sticker):
//     nothing, so that the patch never cuts a piece out of a neighbour
//     and no shade lands on the wallpaper (bare).
//
// CSS cannot tell these apart: a link preview with and without a poster,
// a document and a photo carry the same bubble class, and a sender name
// or "Forwarded" above moves everything down. So the row looks at the
// widgets beneath the arrow whenever the arrow is about to show.

// The arrow's backing classes (at most one at a time; none = the patch
// in the bubble's colour).
const (
	chevronOverArt   = "over-art"
	chevronOverQuote = "over-quote"
	chevronOverLink  = "over-link"
	chevronBare      = "bare"

	// Beside over-quote / over-link: the card is hovered, pressed.
	chevronCardHover   = "card-hover"
	chevronCardPressed = "card-pressed"
)

var chevronBackingClasses = []string{chevronOverArt, chevronOverQuote, chevronOverLink, chevronBare}

// surfaceKind is what a bubble shows at one point.
type surfaceKind int

const (
	surfaceBubble surfaceKind = iota // the bubble itself, or text on it
	surfaceCard                      // a text card (quote, link preview), or text on it
	surfaceArt                       // a picture
	surfaceOther                     // a control, an icon, an avatar: never covered
)

// nodeRole is what kind of widget a surfaceNode is.
type nodeRole int

const (
	roleBox     nodeRole = iota // lays out children; paints a background at most
	roleText                    // a label
	rolePicture                 // a picture
	roleControl                 // everything else: buttons, drawn icons, scales...
)

// surfaceNode is one widget on the way from the widget at a point up to
// the bubble.
type surfaceNode struct {
	role    nodeRole
	classes []string
}

func (n surfaceNode) has(class string) bool { return slices.Contains(n.classes, class) }

// textCardClasses are the cards that show only text and a picture: the
// arrow's backing can take their colour (css/extensions.css has it).
var textCardClasses = map[string]string{
	"quote":        chevronOverQuote, // button.quote
	"link-preview": chevronOverLink,  // button.link-preview
}

// classifySurface tells what the bubble shows at a point from path: the
// widget there first, then its ancestors up to the bubble's own child.
// owner is the index of the card or of the picture's frame in path (-1
// for the other kinds) and class the arrow's backing class for it.
func classifySurface(path []surfaceNode) (kind surfaceKind, owner int, class string) {
	frame := -1
	for i, n := range path {
		switch {
		case n.has("sender-avatar"), n.has("doc-card"), n.has("audio-player") && !n.has("voice"):
			// An avatar is no artwork; a document or audio card is full of
			// controls and has no backing colour of its own.
			return surfaceOther, -1, ""
		case n.role == rolePicture, n.has("media-frame"):
			frame = i // the outermost: a frame's buttons lie over its picture
		}
	}
	if frame >= 0 {
		return surfaceArt, frame, chevronOverArt
	}
	card := len(path)
	for i, n := range path {
		if n.has("bubble-footer") {
			return surfaceBubble, -1, "" // time and ticks: the patch covers them, as it covers text
		}
		for c, cls := range textCardClasses {
			if n.has(c) {
				card, class = i, cls
			}
		}
		if card < len(path) {
			break
		}
	}
	for _, n := range path[:card] {
		if n.role == roleControl {
			return surfaceOther, -1, ""
		}
	}
	if card < len(path) {
		return surfaceCard, card, class
	}
	return surfaceBubble, -1, ""
}

// nodeRoleOf is w's role. A widget type GTK or the app adds later counts
// as a box when it has children and as a control when it has none.
func nodeRoleOf(w gtk.Widgetter) nodeRole {
	switch w.(type) {
	case *gtk.Label:
		return roleText
	case *gtk.Picture:
		return rolePicture
	case *gtk.Button, *gtk.ToggleButton, *gtk.CheckButton, *gtk.MenuButton, *gtk.LinkButton,
		*gtk.Scale, *gtk.Switch, *gtk.Entry, *gtk.Text, *gtk.TextView, *gtk.ProgressBar,
		*gtk.LevelBar, *gtk.Spinner, *gtk.DrawingArea, *gtk.Image, *gtk.Video:
		return roleControl
	}
	if gtk.BaseWidget(w).FirstChild() != nil {
		return roleBox
	}
	return roleControl
}

// The arrow glyph's centre inside the button, as fractions of its size
// (a 24 px glyph in padding 5 2 1 8). In a right-to-left layout the
// button is painted mirrored (css/extensions.css): the glyph is as far
// from the left edge there.
const (
	chevronGlyphX = 20.0 / 34
	chevronGlyphY = 17.0 / 30
)

// chevronBox is the arrow's button in the coordinates of the bubble's
// wrapper (the overlay that carries bubble and button); rtl: it hangs on
// the wrapper's left edge, not on the right one.
type chevronBox struct {
	x, y, w, h float64
	rtl        bool
}

// glyphX is the x of the glyph's centre.
func (b chevronBox) glyphX() float64 {
	if b.rtl {
		return b.x + b.w*(1-chevronGlyphX)
	}
	return b.x + b.w*chevronGlyphX
}

// inward is b moved d away from the edge it hangs on.
func (b chevronBox) inward(d float64) chevronBox {
	if b.rtl {
		b.x += d
	} else {
		b.x -= d
	}
	return b
}

// chevronBackingState is what a row remembers about its arrow's backing.
type chevronBackingState struct {
	card    *gtk.Widget           // the card whose colour the backing has
	cardSig coreglib.SignalHandle // its state-flags-changed handler

	// Where the button was at the last look (its distance from the
	// wrapper's edges), and the offset that position includes: see restBox.
	seen               bool
	seenInset, seenTop float64
	laidTop, laidEnd   int

	tick uint // the look pending after a rebind (0 = none)
}

// restBox is where the button sits without an offset of its own: the
// place the backing is decided for, however often and whenever that is
// asked.
//
// The button's bounds are those of the last layout, so they include the
// offset that layout applied, which need not be the one set now: a look
// may set a new offset, and until the next layout the bounds still show
// the old one. The offset set at one look is the laid-out one at the next
// look exactly when the button has moved in between; while it has not,
// the bounds still include the offset known before.
func (m *rowMenu) restBox(wrap *gtk.Widget) (chevronBox, bool) {
	b, ok := m.chevron.ComputeBounds(wrap)
	if !ok || b.Width() <= 0 || b.Height() <= 0 || wrap.Width() <= 0 {
		return chevronBox{}, false // not laid out yet
	}
	box := chevronBox{float64(b.X()), float64(b.Y()), float64(b.Width()), float64(b.Height()),
		m.chevron.Direction() == gtk.TextDirRTL}
	inset := float64(wrap.Width()) - (box.x + box.w) // from the edge it hangs on
	if box.rtl {
		inset = box.x
	}
	st := &m.backing
	if !st.seen || math.Abs(inset-st.seenInset) > 0.01 || math.Abs(box.y-st.seenTop) > 0.01 {
		st.laidTop, st.laidEnd = m.chevron.MarginTop(), m.chevron.MarginEnd()
	}
	st.seen, st.seenInset, st.seenTop = true, inset, box.y
	box = box.inward(-float64(st.laidEnd))
	box.y -= float64(st.laidTop)
	return box, true
}

// surfaceAt is what the bubble shows at (x, y) in the wrapper's
// coordinates; ok is false outside the bubble (its rounded corner).
func (m *rowMenu) surfaceAt(wrap *gtk.Widget, x, y float64) (kind surfaceKind, owner *gtk.Widget, class string, ok bool) {
	p, ok := wrap.ComputePoint(m.bubble, graphene.NewPointAlloc().Init(float32(x), float32(y)))
	if !ok {
		return surfaceBubble, nil, "", false
	}
	hit := m.bubble.Pick(float64(p.X()), float64(p.Y()), gtk.PickInsensitive|gtk.PickNonTargetable)
	if hit == nil {
		return surfaceBubble, nil, "", false
	}
	var path []surfaceNode
	var widgets []*gtk.Widget
	for w := hit; w != nil && !widgetIs(gtk.BaseWidget(w), &m.bubble.Widget); w = gtk.BaseWidget(w).Parent() {
		bw := gtk.BaseWidget(w)
		path = append(path, surfaceNode{role: nodeRoleOf(w), classes: bw.CSSClasses()})
		widgets = append(widgets, bw)
	}
	kind, i, class := classifySurface(path)
	if i >= 0 {
		owner = widgets[i]
	}
	return kind, owner, class, true
}

// backingFor decides the arrow's backing for the button resting at rest:
// the class, the offset from the bubble's top and edge that puts the
// button into the corner of the card or picture beneath it, and that
// card.
func (m *rowMenu) backingFor(wrap *gtk.Widget, rest chevronBox) (class string, top, end int, card *gtk.Widget) {
	// every reports whether all of the button's area at b shows what same
	// accepts: nine points, a little inside its edges (clear of a rounded
	// corner above) and down to its last row, where the next thing below
	// a sender name begins.
	every := func(b chevronBox, same func(surfaceKind, *gtk.Widget) bool) bool {
		for _, fy := range []float64{0.1, 0.5, 0.97} {
			for _, fx := range []float64{0.1, 0.5, 0.9} {
				if k, o, _, ok := m.surfaceAt(wrap, b.x+fx*b.w, b.y+fy*b.h); ok && !same(k, o) {
					return false
				}
			}
		}
		return true
	}
	kind, owner, class, ok := m.surfaceAt(wrap, rest.glyphX(), rest.y+rest.h*chevronGlyphY)
	switch {
	case !ok:
		return "", 0, 0, nil
	case kind == surfaceBubble:
		if !every(rest, func(k surfaceKind, _ *gtk.Widget) bool { return k == surfaceBubble }) {
			return chevronBare, 0, 0, nil
		}
		return "", 0, 0, nil
	case kind == surfaceOther:
		return chevronBare, 0, 0, nil
	}
	// A card or a picture: the button moves into it, as far as it sticks
	// out at the top and at the edge, so that the backing ends where the
	// card or picture ends. One that cannot hold the button, or that is
	// not near the bubble's corner, gets no backing.
	ob, ok := owner.ComputeBounds(wrap)
	if !ok {
		return chevronBare, 0, 0, nil
	}
	dy := max(float64(ob.Y())-rest.y, 0)
	dx := rest.x + rest.w - float64(ob.X()+ob.Width())
	if rest.rtl {
		dx = float64(ob.X()) - rest.x
	}
	if dx = max(dx, 0); dx > rest.h/2 || dy > rest.h/2 {
		return chevronBare, 0, 0, nil
	}
	// Rounded up, so that half a pixel (a UI scale with half-pixel
	// paddings) lands inside the owner.
	top, end = int(math.Ceil(dy-0.01)), int(math.Ceil(dx-0.01))
	at := rest.inward(float64(end))
	at.y += float64(top)
	if at.x < float64(ob.X())-0.5 || at.x+at.w > float64(ob.X()+ob.Width())+0.5 || at.y+at.h > float64(ob.Y()+ob.Height())+0.5 {
		return chevronBare, 0, 0, nil
	}
	if kind == surfaceArt {
		// The shade is for a picture. Where the frame shows nothing there
		// (a sticker's clear corner, a picture that does not fill its
		// frame) it would darken the wallpaper.
		if !m.pictureBeneath(owner, float64(ob.X()), float64(ob.Y()), at) {
			return chevronBare, 0, 0, nil
		}
		return class, top, end, nil
	}
	if !every(at, func(k surfaceKind, o *gtk.Widget) bool { return k == surfaceCard && widgetIs(o, owner) }) {
		return chevronBare, 0, 0, nil
	}
	return class, top, end, owner
}

// chevronArtOpaque is the share of opaque pixels beneath the shade, in
// percent, from which it counts as lying on a picture (a rounded corner
// takes a few away).
const chevronArtOpaque = 90

// pictureBeneath reports whether owner (a picture or its frame, at (ox,
// oy) in the wrapper's coordinates) paints opaque pixels where the shade
// of the button at b falls: the box around the shade's ellipse, 39 % ×
// 41 % of the button around the glyph (css/extensions.css). When that
// cannot be told now it counts as a picture.
func (m *rowMenu) pictureBeneath(owner *gtk.Widget, ox, oy float64, b chevronBox) bool {
	const rx, ry = 0.39, 0.41
	p := widgetOpaquePercent(owner, b.glyphX()-rx*b.w-ox, b.y+(chevronGlyphY-ry)*b.h-oy, 2*rx*b.w, 2*ry*b.h)
	return p < 0 || p >= chevronArtOpaque
}

// syncBacking looks at what lies beneath the arrow and sets its backing.
// The answer depends only on what the last layout placed where: asking
// again before the next layout changes nothing.
func (m *rowMenu) syncBacking() {
	if m == nil || m.chevron == nil || m.bubble == nil {
		return // detached
	}
	parent := m.chevron.Parent()
	if parent == nil {
		return
	}
	wrap := gtk.BaseWidget(parent)
	rest, ok := m.restBox(wrap)
	if !ok {
		return
	}
	class, top, end, card := m.backingFor(wrap, rest)
	for _, c := range chevronBackingClasses {
		setClass(&m.chevron.Widget, c, c == class)
	}
	if m.chevron.MarginTop() != top {
		m.chevron.SetMarginTop(top)
	}
	if m.chevron.MarginEnd() != end {
		m.chevron.SetMarginEnd(end)
	}
	m.watchCard(card)
}

// watchCard makes card the one whose look the backing follows (nil:
// none, as after a rebind, when the card belongs to another message).
func (m *rowMenu) watchCard(card *gtk.Widget) {
	st := &m.backing
	if st.card != card && !widgetIs(st.card, card) {
		if st.card != nil {
			st.card.HandlerDisconnect(st.cardSig)
		}
		st.card, st.cardSig = card, 0
		if card != nil {
			st.cardSig = card.ConnectStateFlagsChanged(func(gtk.StateFlags) { m.syncCardLook() })
		}
	}
	m.syncCardLook()
}

// syncCardLook follows the look of the card beneath the arrow: a hovered
// quote or link card is darker, a pressed quote card darker still, and
// so is the backing then.
func (m *rowMenu) syncCardLook() {
	if m == nil || m.chevron == nil {
		return
	}
	var flags gtk.StateFlags
	if m.backing.card != nil {
		flags = m.backing.card.StateFlags()
	}
	for class, flag := range map[string]gtk.StateFlags{
		chevronCardHover: gtk.StateFlagPrelight, chevronCardPressed: gtk.StateFlagActive,
	} {
		if on := flags&flag != 0; on != m.chevron.HasCSSClass(class) {
			setClass(&m.chevron.Widget, class, on)
		}
	}
}

// chevronShows are the states of the bubble's wrapper in which the arrow
// shows: the pointer is in the bubble, or the keyboard focus is on the
// arrow (css/extensions.css).
const chevronShows = gtk.StateFlagPrelight | gtk.StateFlagFocusWithin

// watchBacking decides the backing whenever the arrow is about to show:
// when the pointer enters the bubble or the keyboard focus reaches the
// arrow (open decides it for a menu opened another way).
func (m *rowMenu) watchBacking(wrap *gtk.Overlay) {
	wrap.ConnectStateFlagsChanged(func(prev gtk.StateFlags) {
		if now := wrap.StateFlags() & chevronShows; now&^prev != 0 {
			m.syncBacking()
		}
	})
}

// reboundBacking decides the backing again when the row shows another
// message while its arrow is showing (the list scrolled beneath a
// resting pointer), once the new content is laid out: the coming frame
// lays it out after its own tick, so the look waits for the tick of the
// frame after.
func (m *rowMenu) reboundBacking() {
	m.watchCard(nil) // the card of the message shown before
	if m.chevron == nil || m.backing.tick != 0 {
		return
	}
	wrap := m.chevron.Parent()
	if wrap == nil || gtk.BaseWidget(wrap).StateFlags()&chevronShows == 0 {
		return
	}
	ticks := 0
	m.backing.tick = m.chevron.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		if ticks++; ticks < 2 {
			return true
		}
		m.backing.tick = 0
		m.syncBacking()
		return false
	})
}

// dropBacking ends what the backing has pending or remembers when the
// row is torn down.
func (m *rowMenu) dropBacking() {
	m.watchCard(nil)
	if m.backing.tick != 0 && m.chevron != nil {
		m.chevron.RemoveTickCallback(m.backing.tick)
	}
	m.backing = chevronBackingState{}
}
