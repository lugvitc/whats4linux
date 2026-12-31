package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
)

// Shown on the keyboard selection to hint that Enter inserts it.
var iconMentionEnter = iconDef{24, "M19 5v8H6.83l3.58-3.59L9 8l-6 6 6 6 1.41-1.41L6.83 15H21V5z"}

// suggestMaxHeight keeps enough of the conversation visible even for a full
// result set: five mentions, or every emoji row.
const suggestMaxHeight = 5 * (mentionAvatarSize + 16)

// suggestPopup is what the composer's suggestion lists (@mentions, ":"
// emojis) share: a popover above the caret with one selected row. It never
// takes the keyboard focus from the composer, which hands it the keys (key).
// Main-thread only.
type suggestPopup struct {
	popover *gtk.Popover
	scroll  *gtk.ScrolledWindow
	list    *gtk.ListBox
	count   int // rows

	picked  func(i int) // the row chosen by click or Enter/Tab
	dismiss func()      // Escape
}

// newSuggestPopup creates the popup attached to parent; it is unparented
// when parent is destroyed.
func newSuggestPopup(parent gtk.Widgetter) *suggestPopup {
	p := &suggestPopup{}
	p.list = gtk.NewListBox()
	p.list.AddCSSClass("mention-list")
	p.list.SetSelectionMode(gtk.SelectionSingle)
	p.list.SetActivateOnSingleClick(true)
	p.list.SetCanFocus(false)
	p.list.ConnectRowActivated(func(row *gtk.ListBoxRow) { p.pick(row.Index()) })

	p.scroll = gtk.NewScrolledWindow()
	p.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	p.scroll.SetPropagateNaturalHeight(true)
	p.scroll.SetMaxContentHeight(suggestMaxHeight)
	p.scroll.SetChild(p.list)

	p.popover = guardPopover(gtk.NewPopover())
	p.popover.AddCSSClass("mention-popup")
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

// setRows replaces the rows with n new ones.
func (p *suggestPopup) setRows(n int, row func(i int) *gtk.ListBoxRow) {
	p.count = n
	p.list.RemoveAll()
	for i := range n {
		p.list.Append(row(i))
	}
}

// showAt selects the first row and points the popup at rect, in the parent's
// coordinates. It shows nothing when the parent lost the focus or is not on
// screen (members can arrive late): the popup would close the menu opened
// meanwhile, and GTK crashes on one of a widget outside any window.
func (p *suggestPopup) showAt(rect gdk.Rectangle) {
	parent := p.popover.Parent()
	if parent == nil || !gtk.BaseWidget(parent).Mapped() || !gtk.BaseWidget(parent).IsFocus() {
		return
	}
	p.list.SelectRow(p.list.RowAtIndex(0))
	p.scroll.VAdjustment().SetValue(0)
	p.popover.SetPointingTo(&rect)
	if p.visible() {
		p.popover.Present()
	} else {
		showPopover(p.popover)
	}
}

func (p *suggestPopup) hide() {
	cancelPopoverRetry(p.popover)
	if p.visible() {
		p.popover.Popdown()
	}
}

func (p *suggestPopup) visible() bool { return p.popover.IsVisible() }

// selected is the highlighted row index (-1 when hidden or empty).
func (p *suggestPopup) selected() int {
	if !p.visible() {
		return -1
	}
	if row := p.list.SelectedRow(); row != nil {
		return row.Index()
	}
	return -1
}

// key handles a key press of the composer while the popup is shown; true
// consumes it.
func (p *suggestPopup) key(keyval uint, state gdk.ModifierType) bool {
	if !p.visible() {
		return false
	}
	switch mentionKeyAction(keyval, state) {
	case mentionUp:
		p.move(-1)
	case mentionDown:
		p.move(1)
	case mentionPick:
		p.pick(p.selected())
	case mentionDismiss:
		p.dismiss()
	default:
		return false
	}
	return true
}

// move highlights the next (+1) or previous (-1) row of the shown popup,
// wrapping around.
func (p *suggestPopup) move(delta int) {
	i := (max(p.selected(), 0) + delta + p.count) % p.count
	row := p.list.RowAtIndex(i)
	p.list.SelectRow(row)
	// Keyboard focus stays in the composer, so GTK won't reveal the
	// selection automatically when it wraps past either end.
	if b, ok := row.ComputeBounds(p.list); ok {
		p.scroll.VAdjustment().ClampPage(float64(b.Y()), float64(b.Y()+b.Height()))
	}
}

func (p *suggestPopup) pick(i int) {
	if i < 0 || i >= p.count {
		return
	}
	p.hide()
	p.picked(i)
}

// suggestNameLabel is a row's main text, the name suggested.
func suggestNameLabel(name string) *gtk.Label {
	l := gtk.NewLabel(name)
	l.AddCSSClass("mention-name")
	l.SetXAlign(0)
	l.SetEllipsize(pango.EllipsizeEnd)
	l.SetMaxWidthChars(28)
	return l
}

// suggestRow wraps a row's content; the tooltip has the name in full.
func suggestRow(content *gtk.Box, name string) *gtk.ListBoxRow {
	content.AddCSSClass("mention-row")
	content.Append(newIcon(iconMentionEnter, 17, "mention-enter"))
	row := gtk.NewListBoxRow()
	row.SetChild(content)
	row.SetCanFocus(false)
	row.SetTooltipText(name)
	return row
}
