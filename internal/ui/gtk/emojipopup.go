package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/emoji"
)

// emojiSuggestMax caps the suggestion rows: the popup is a hint, the picker
// shows everything.
const emojiSuggestMax = 8

// emojiPopup is the ":query" suggestion list, like mentionPopup: a popover
// above the caret that never takes the keyboard focus from the composer (the
// composer forwards Up/Down/Enter/Tab/Escape). Main-thread only.
type emojiPopup struct {
	popover *gtk.Popover
	scroll  *gtk.ScrolledWindow
	list    *gtk.ListBox
	items   []emoji.Emoji
	shown   bool

	// onPick receives the chosen emoji (click or Enter/Tab).
	onPick func(e emoji.Emoji)
}

// newEmojiPopup creates the popup attached to parent; it is unparented when
// parent is destroyed.
func newEmojiPopup(parent gtk.Widgetter) *emojiPopup {
	p := &emojiPopup{}
	p.list = gtk.NewListBox()
	p.list.AddCSSClass("emoji-suggest-list")
	p.list.SetSelectionMode(gtk.SelectionSingle)
	p.list.SetActivateOnSingleClick(true)
	p.list.SetCanFocus(false)
	p.list.ConnectRowActivated(func(row *gtk.ListBoxRow) { p.pick(row.Index()) })

	p.scroll = gtk.NewScrolledWindow()
	p.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	p.scroll.SetPropagateNaturalHeight(true)
	p.scroll.SetMaxContentHeight(emojiSuggestMax * 42)
	p.scroll.SetChild(p.list)

	p.popover = gtk.NewPopover()
	p.popover.AddCSSClass("emoji-suggest-popup")
	p.popover.SetChild(p.scroll)
	p.popover.SetAutohide(false) // typing continues in the composer
	p.popover.SetHasArrow(false)
	p.popover.SetCanFocus(false)
	p.popover.SetPosition(gtk.PosTop)
	p.popover.SetOffset(0, -8)
	p.popover.SetHAlign(gtk.AlignStart)
	p.popover.SetParent(parent)
	gtk.BaseWidget(parent).ConnectDestroy(p.popover.Unparent)
	return p
}

// show lists items (non-empty) and points the popup at rect, in the parent's
// coordinates. The first row is selected.
func (p *emojiPopup) show(items []emoji.Emoji, rect gdk.Rectangle) {
	if !sameEmojis(p.items, items) {
		p.items = append(p.items[:0:0], items...)
		p.list.RemoveAll()
		for _, e := range items {
			p.list.Append(p.row(e))
		}
	}
	p.list.SelectRow(p.list.RowAtIndex(0))
	p.scroll.VAdjustment().SetValue(0)
	p.popover.SetPointingTo(&rect)
	if !p.shown {
		p.shown = true
		p.popover.Popup()
	} else {
		p.popover.Present()
	}
}

func sameEmojis(a, b []emoji.Emoji) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Char != b[i].Char {
			return false
		}
	}
	return true
}

// row is one suggestion: the emoji and its CLDR name.
func (p *emojiPopup) row(e emoji.Emoji) *gtk.ListBoxRow {
	box := gtk.NewBox(gtk.OrientationHorizontal, 12)
	box.AddCSSClass("emoji-suggest-row")
	ch := gtk.NewLabel(e.Char)
	ch.AddCSSClass("emoji-suggest-char")
	box.Append(ch)
	name := gtk.NewLabel(e.Name)
	name.AddCSSClass("emoji-suggest-name")
	name.SetXAlign(0)
	name.SetEllipsize(pango.EllipsizeEnd)
	name.SetMaxWidthChars(24)
	box.Append(name)

	row := gtk.NewListBoxRow()
	row.SetChild(box)
	row.SetCanFocus(false)
	row.SetTooltipText(e.Name)
	return row
}

func (p *emojiPopup) hide() {
	if !p.shown {
		return
	}
	p.shown = false
	p.popover.Popdown()
}

func (p *emojiPopup) visible() bool { return p.shown }

// selected is the highlighted row index (-1 when hidden or empty).
func (p *emojiPopup) selected() int {
	if !p.shown {
		return -1
	}
	if row := p.list.SelectedRow(); row != nil {
		return row.Index()
	}
	return -1
}

// move highlights the next (+1) or previous (-1) row, wrapping around.
func (p *emojiPopup) move(delta int) {
	n := len(p.items)
	if !p.shown || n == 0 {
		return
	}
	i := (max(p.selected(), 0) + delta%n + n) % n
	row := p.list.RowAtIndex(i)
	p.list.SelectRow(row)
	a := row.Allocation()
	p.scroll.VAdjustment().ClampPage(float64(a.Y()), float64(a.Y()+a.Height()))
}

// pickSelected chooses the highlighted emoji; false when nothing is shown.
func (p *emojiPopup) pickSelected() bool {
	i := p.selected()
	if i < 0 {
		return false
	}
	p.pick(i)
	return true
}

func (p *emojiPopup) pick(i int) {
	if i < 0 || i >= len(p.items) {
		return
	}
	e := p.items[i]
	p.hide()
	if p.onPick != nil {
		p.onPick(e)
	}
}
