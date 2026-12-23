package gtkui

import (
	"math"
	"slices"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The backing of the message-menu arrow (msgactions.go; the looks are in
// css/extensions.css).
//
// The arrow overlays the top right corner of a bubble. What it needs
// behind it depends on what lies there:
//
//   - the bubble's own surface, text and timestamp included: a patch in
//     the bubble's colour that hides the text (the default, no class);
//   - a quote or a link card with nothing but text in that corner: the
//     same in the card's colour, inside the card (over-quote, over-link;
//     card-hover while the pointer is on the card, which darkens it);
//   - a picture: a soft dark shade and a white arrow, inside the picture
//     (over-art);
//   - anything else (a button, an icon, an avatar, a seek bar, or two
//     different surfaces at once): nothing, so that the patch never cuts
//     a piece out of a neighbour (bare).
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
	chevronCardHover = "card-hover" // beside over-quote / over-link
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
// (a 24 px glyph in padding 5 2 1 8).
const (
	chevronGlyphX = 20.0 / 34
	chevronGlyphY = 17.0 / 30
)

// surfaceAt is what the bubble shows at (x, y) in bubble coordinates;
// ok is false outside the bubble (its rounded corner).
func (m *rowMenu) surfaceAt(x, y float64) (kind surfaceKind, owner *gtk.Widget, class string, ok bool) {
	hit := m.bubble.Pick(x, y, gtk.PickInsensitive|gtk.PickNonTargetable)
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

// backingFor decides the arrow's backing for a button of w×h at (x, y)
// in bubble coordinates (where it sits without an offset): the class,
// the offset from the bubble's top and right edge that puts the button
// into the corner of the card or picture beneath it, and that card.
func (m *rowMenu) backingFor(x, y, w, h float64) (class string, top, end int, card *gtk.Widget) {
	// every reports whether all of the button's area at (bx, by) shows
	// what same accepts: nine points, a little inside its edges (clear of
	// a rounded corner above) and down to its last row, where the next
	// thing below a sender name begins.
	every := func(bx, by float64, same func(surfaceKind, *gtk.Widget) bool) bool {
		for _, fy := range []float64{0.1, 0.5, 0.97} {
			for _, fx := range []float64{0.1, 0.5, 0.9} {
				if k, o, _, ok := m.surfaceAt(bx+fx*w, by+fy*h); ok && !same(k, o) {
					return false
				}
			}
		}
		return true
	}
	kind, owner, class, ok := m.surfaceAt(x+w*chevronGlyphX, y+h*chevronGlyphY)
	switch {
	case !ok:
		return "", 0, 0, nil
	case kind == surfaceBubble:
		if !every(x, y, func(k surfaceKind, _ *gtk.Widget) bool { return k == surfaceBubble }) {
			return chevronBare, 0, 0, nil
		}
		return "", 0, 0, nil
	case kind == surfaceOther:
		return chevronBare, 0, 0, nil
	}
	// A card or a picture: the button moves into its top right corner, so
	// that the backing ends where the card or picture ends. One that is
	// smaller than the button, or whose corner is not near the bubble's,
	// gets no backing.
	ob, ok := owner.ComputeBounds(m.bubble)
	if !ok {
		return chevronBare, 0, 0, nil
	}
	dy := float64(ob.Y()) - y
	dx := x + w - float64(ob.X()+ob.Width())
	if float64(ob.Width()) < w || float64(ob.Height()) < h || dx < -0.5 || dy < -0.5 || dx > h/2 || dy > h/2 {
		return chevronBare, 0, 0, nil
	}
	// Rounded up, so that half a pixel (a UI scale with half-pixel
	// paddings) lands inside the owner; the slack keeps the result the
	// same when it is worked out again from the moved button.
	top, end = int(math.Ceil(dy-0.01)), int(math.Ceil(dx-0.01))
	if kind == surfaceArt {
		return class, top, end, nil
	}
	if !every(x-float64(end), y+float64(top), func(k surfaceKind, o *gtk.Widget) bool {
		return k == surfaceCard && widgetIs(o, owner)
	}) {
		return chevronBare, 0, 0, nil
	}
	return class, top, end, owner
}

// syncBacking looks at what lies beneath the arrow and sets its backing.
func (m *rowMenu) syncBacking() {
	if m == nil || m.chevron == nil || m.bubble == nil {
		return // detached
	}
	b, ok := m.chevron.ComputeBounds(m.bubble)
	if !ok || b.Width() <= 0 || b.Height() <= 0 {
		return // not laid out yet
	}
	// Where the button sits without the offset of the last sync.
	x := float64(b.X()) + float64(m.chevron.MarginEnd())
	y := float64(b.Y()) - float64(m.chevron.MarginTop())
	class, top, end, card := m.backingFor(x, y, float64(b.Width()), float64(b.Height()))
	for _, c := range chevronBackingClasses {
		setClass(&m.chevron.Widget, c, c == class)
	}
	if m.chevron.MarginTop() != top {
		m.chevron.SetMarginTop(top)
	}
	if m.chevron.MarginEnd() != end {
		m.chevron.SetMarginEnd(end)
	}
	m.backingCard = card
	m.syncCardHover()
}

// syncCardHover follows the hover look of the card beneath the arrow: a
// hovered quote or link card is darker, and so is the backing then.
func (m *rowMenu) syncCardHover() {
	if m == nil || m.chevron == nil {
		return
	}
	on := m.backingCard != nil && m.backingCard.StateFlags()&gtk.StateFlagPrelight != 0
	if on != m.chevron.HasCSSClass(chevronCardHover) {
		setClass(&m.chevron.Widget, chevronCardHover, on)
	}
}

// chevronShows are the states of the bubble's wrapper in which the arrow
// shows: the pointer is in the bubble, or the keyboard focus is on the
// arrow (css/extensions.css).
const chevronShows = gtk.StateFlagPrelight | gtk.StateFlagFocusWithin

// watchBacking keeps the backing right while the arrow shows: it is
// decided when the pointer enters the bubble or the keyboard focus
// reaches the arrow (open decides it for a menu opened another way), and
// the card's hover look is followed while the pointer moves.
func (m *rowMenu) watchBacking(wrap *gtk.Overlay) {
	wrap.ConnectStateFlagsChanged(func(prev gtk.StateFlags) {
		if now := wrap.StateFlags() & chevronShows; now&^prev != 0 {
			m.syncBacking()
		}
	})
	motion := gtk.NewEventControllerMotion()
	motion.ConnectMotion(func(_, _ float64) { m.syncCardHover() })
	wrap.AddController(motion)
}

// reboundBacking decides the backing again when the row shows another
// message while its arrow is showing (the list scrolled beneath a
// resting pointer), once the new content is laid out.
func (m *rowMenu) reboundBacking() {
	if m.chevron == nil {
		return
	}
	wrap := m.chevron.Parent()
	if wrap == nil || gtk.BaseWidget(wrap).StateFlags()&chevronShows == 0 {
		return
	}
	coreglib.IdleAdd(func() { m.syncBacking() })
}
