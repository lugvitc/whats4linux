package gtkui

import (
	"slices"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/view"
)

const mentionAvatarSize = 36

// mentionPopup is the @mention suggestion list. Main-thread only.
type mentionPopup struct {
	*suggestPopup
	c       *Context
	members []view.Member

	// onPick receives the chosen member.
	onPick func(m view.Member)
}

// newMentionPopup creates the popup attached to parent.
func newMentionPopup(c *Context, parent gtk.Widgetter) *mentionPopup {
	p := &mentionPopup{c: c, suggestPopup: newSuggestPopup(parent)}
	p.picked = func(i int) { p.onPick(p.members[i]) }
	return p
}

// show lists members (non-empty) at rect (see showAt).
func (p *mentionPopup) show(members []view.Member, rect gdk.Rectangle) {
	if !sameMembers(p.members, members) {
		p.members = slices.Clone(members)
		p.setRows(len(members), func(i int) *gtk.ListBoxRow { return p.row(members[i]) })
	}
	p.showAt(rect)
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
	text.Append(suggestNameLabel(m.Label()))
	if num := m.Number(); m.Name != "" && num != "" { // LID-only members have no number
		sub := gtk.NewLabel(num)
		sub.AddCSSClass("mention-number")
		sub.SetXAlign(0)
		text.Append(sub)
	}
	box.Append(text)
	return suggestRow(box, m.Label())
}
