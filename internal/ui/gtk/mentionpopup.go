package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/view"
)

const mentionAvatarSize = 36

// Shown on the keyboard selection to hint that Enter inserts the name.
var iconMentionEnter = iconDef{24, "M19 5v8H6.83l3.58-3.59L9 8l-6 6 6 6 1.41-1.41L6.83 15H21V5z"}

// mentionPopup is the @mention suggestion list: a popover above the caret
// that never takes the keyboard focus from the composer (the composer
// forwards Up/Down/Enter/Tab/Escape). Main-thread only.
type mentionPopup struct {
	c       *Context
	popover *gtk.Popover
	scroll  *gtk.ScrolledWindow
	list    *gtk.ListBox
	members []view.Member
	shown   bool

	// onPick receives the chosen member (click or Enter/Tab).
	onPick func(m view.Member)
}

// newMentionPopup creates the popup attached to parent; it is unparented
// when parent is destroyed.
func newMentionPopup(c *Context, parent gtk.Widgetter) *mentionPopup {
	p := &mentionPopup{c: c}
	p.list = gtk.NewListBox()
	p.list.AddCSSClass("mention-list")
	p.list.SetSelectionMode(gtk.SelectionSingle)
	p.list.SetActivateOnSingleClick(true)
	p.list.SetCanFocus(false)
	p.list.ConnectRowActivated(func(row *gtk.ListBoxRow) { p.pick(row.Index()) })

	// Keep enough of the conversation visible even for a full result set.
	p.scroll = gtk.NewScrolledWindow()
	p.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	p.scroll.SetPropagateNaturalHeight(true)
	p.scroll.SetMaxContentHeight(5 * (mentionAvatarSize + 16))
	p.scroll.SetChild(p.list)

	p.popover = gtk.NewPopover()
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

// show lists members (non-empty) and points the popup at rect, in the
// parent's coordinates. The first row is selected.
func (p *mentionPopup) show(members []view.Member, rect gdk.Rectangle) {
	if !sameMembers(p.members, members) {
		p.members = append(p.members[:0:0], members...)
		p.list.RemoveAll()
		for _, m := range members {
			p.list.Append(p.row(m))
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

func sameMembers(a, b []view.Member) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// row is one suggestion: avatar, name and, when the name is known, the
// number below it.
func (p *mentionPopup) row(m view.Member) *gtk.ListBoxRow {
	box := gtk.NewBox(gtk.OrientationHorizontal, 12)
	box.AddCSSClass("mention-row")
	if m.All {
		icon := gtk.NewImageFromIconName("system-users-symbolic")
		icon.SetPixelSize(23)
		icon.SetSizeRequest(mentionAvatarSize, mentionAvatarSize)
		icon.AddCSSClass("mention-name")
		box.Append(icon)
	} else {
		box.Append(NewAvatar(p.c, m.JID, m.Label(), mentionAvatarSize).Root)
	}

	text := gtk.NewBox(gtk.OrientationVertical, 1)
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	name := gtk.NewLabel(m.Label())
	name.AddCSSClass("mention-name")
	name.SetXAlign(0)
	name.SetEllipsize(pango.EllipsizeEnd)
	name.SetMaxWidthChars(28)
	text.Append(name)
	if num := m.Number(); m.Name != "" && num != "" { // LID-only members have no number
		sub := gtk.NewLabel(num)
		sub.AddCSSClass("mention-number")
		sub.SetXAlign(0)
		text.Append(sub)
	}
	box.Append(text)
	box.Append(newIcon(iconMentionEnter, 17, "mention-enter"))

	row := gtk.NewListBoxRow()
	row.SetChild(box)
	row.SetCanFocus(false)
	row.SetTooltipText(m.Label())
	return row
}

func (p *mentionPopup) hide() {
	if !p.shown {
		return
	}
	p.shown = false
	p.popover.Popdown()
}

func (p *mentionPopup) visible() bool { return p.shown }

// selected is the highlighted row index (-1 when hidden or empty).
func (p *mentionPopup) selected() int {
	if !p.shown {
		return -1
	}
	if row := p.list.SelectedRow(); row != nil {
		return row.Index()
	}
	return -1
}

// move highlights the next (+1) or previous (-1) row, wrapping around.
func (p *mentionPopup) move(delta int) {
	n := len(p.members)
	if !p.shown || n == 0 {
		return
	}
	i := (max(p.selected(), 0) + delta%n + n) % n
	row := p.list.RowAtIndex(i)
	p.list.SelectRow(row)
	// Keyboard focus stays in the composer, so GTK won't reveal the
	// selection automatically when it wraps past either end.
	a := row.Allocation()
	p.scroll.VAdjustment().ClampPage(float64(a.Y()), float64(a.Y()+a.Height()))
}

// pickSelected chooses the highlighted member; false when nothing is shown.
func (p *mentionPopup) pickSelected() bool {
	i := p.selected()
	if i < 0 {
		return false
	}
	p.pick(i)
	return true
}

func (p *mentionPopup) pick(i int) {
	if i < 0 || i >= len(p.members) {
		return
	}
	m := p.members[i]
	p.hide()
	if p.onPick != nil {
		p.onPick(m)
	}
}
