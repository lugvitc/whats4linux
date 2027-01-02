package gtkui

import (
	"math"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// addPlaceholder adds the "Message" placeholder over field (the overlay
// around the text's scrolled window), placed where the empty buffer's
// caret is: the text view's margins put the caret composerPad px inside
// the view (on the right in a right-to-left locale). It is an overlay of
// field, not of the text view: a text view measures its overlays (a long
// translation widened the composer) and allocates them at their minimum
// width (an ellipsized label showed "…"). Here it is not measured, gets
// the width left on the caret's line and ellipsizes past it, and is
// placed on every allocation of field (width or direction changes).
func (k *composer) addPlaceholder(field *gtk.Overlay) {
	k.placeholder = gtk.NewLabel(i18n.T("Type a message"))
	k.placeholder.AddCSSClass("composer-placeholder")
	k.placeholder.SetCanTarget(false)
	k.placeholder.SetXAlign(0)
	k.placeholder.SetEllipsize(pango.EllipsizeEnd)
	field.AddOverlay(k.placeholder)
	field.SetMeasureOverlay(k.placeholder, false)
	field.ConnectGetChildPosition(func(gtk.Widgetter) (*gdk.Rectangle, bool) {
		return k.placeholderRect(field)
	})
}

// showPlaceholder swaps the placeholder and the text. The whole field is
// drawn again: the placeholder reaches above and beyond the first glyph.
func (k *composer) showPlaceholder(empty bool) {
	k.placeholder.SetVisible(empty)
	if k.batch != nil {
		k.batch.caption.QueueDraw()
	} else {
		k.controls.QueueDraw()
	}
}

// placeholderRect is the placeholder's allocation in field: its line on
// the first text line, starting at the caret (ok false while the text
// view cannot be located: field's default placement then).
func (k *composer) placeholderRect(field gtk.Widgetter) (*gdk.Rectangle, bool) {
	minW, natW, _, _ := k.placeholder.Measure(gtk.OrientationHorizontal, -1)
	_, natH, _, _ := k.placeholder.Measure(gtk.OrientationVertical, -1)
	loc := k.view.IterLocation(k.buf.StartIter())
	bx, by := k.view.BufferToWindowCoords(gtk.TextWindowWidget, loc.X(), loc.Y())
	caret, top, ok := pointIn(k.view, field, float64(bx), float64(by))
	left, _, okL := pointIn(k.view, field, float64(k.view.LeftMargin()), 0)
	right, _, okR := pointIn(k.view, field, float64(k.view.Width()-k.view.RightMargin()), 0)
	if !ok || !okL || !okR {
		r := gdk.NewRectangle(0, 0, natW, natH)
		return &r, false
	}
	x, w := placeholderSpan(caret, left, right, minW, natW, k.view.Direction() == gtk.TextDirRTL)
	r := gdk.NewRectangle(x, int(math.Round(top)), w, natH)
	return &r, true
}

// placeholderSpan is the placeholder's x and width for a text area from
// left to right with the caret at caret: from the caret towards the line
// end (rtl: towards the left), its natural width when it fits, else the
// room left (never below its minimum).
func placeholderSpan(caret, left, right float64, minW, natW int, rtl bool) (x, w int) {
	room := right - caret
	if rtl {
		room = caret - left
	}
	w = max(min(natW, int(math.Floor(room))), minW)
	x = int(math.Round(caret))
	if rtl {
		x -= w
	}
	return x, w
}

// pointIn maps (x, y) of from into to.
func pointIn(from, to gtk.Widgetter, x, y float64) (float64, float64, bool) {
	p, ok := gtk.BaseWidget(from).ComputePoint(to, graphene.NewPointAlloc().Init(float32(x), float32(y)))
	if !ok {
		return 0, 0, false
	}
	return float64(p.X()), float64(p.Y()), true
}
