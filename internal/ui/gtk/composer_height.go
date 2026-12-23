package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
)

// padVertically puts composerPad px above and below the text as gutters of
// the text view. A gutter does not scroll with the text, a margin does: with
// margins the field at its maximum height showed composerMaxLines lines
// plus the margin's worth of the next one (half a line cut through the
// glyphs, below the text with the caret at the top and above it while
// typing at the end). A short draft looks the same either way.
func (k *composer) padVertically() {
	for _, side := range []gtk.TextWindowType{gtk.TextWindowTop, gtk.TextWindowBottom} {
		pad := gtk.NewBox(gtk.OrientationHorizontal, 0)
		pad.SetSizeRequest(-1, composerPad)
		pad.SetCanTarget(false) // a click there is still the text view's
		k.view.SetGutter(side, pad)
	}
}

// composerLineHeight is the height in px of one line of plain text in the
// composer's current font (0 before the text view is realized). The text
// view rounds a line's height to the nearest pixel; a layout's pixel size
// is rounded up, which is a pixel more per line at font sizes with a
// fraction (the UI scales other than 100%).
func (k *composer) composerLineHeight() int {
	if !k.view.Realized() {
		return 0
	}
	_, h := k.view.CreatePangoLayout("Xg").Size()
	return (h + pango.SCALE/2) / pango.SCALE
}

// capHeight limits the field to composerMaxLines whole lines of the
// current font (plus the gutters). It runs when the text view is realized
// and whenever the text's height changes, which also happens some frames
// after a UI scale change, once the text view has its new font.
func (k *composer) capHeight() {
	lh := k.composerLineHeight()
	if lh <= 0 {
		return
	}
	if h := composerMaxHeight(lh); k.scroll.MaxContentHeight() != h {
		k.scroll.SetMaxContentHeight(h)
	}
}

// composerMaxHeight is the field's maximum height for lines lh px high:
// composerMaxLines of them between the two gutters. Pure.
func composerMaxHeight(lh int) int {
	if lh <= 0 {
		lh = 20
	}
	return composerMaxLines*lh + 2*composerPad
}
