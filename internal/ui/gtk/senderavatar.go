package gtkui

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// senderAvatar is a WhatsApp-style contact avatar (picture or initials on
// the green palette) shown in the group sender gutter, the announcement
// header, voice notes and poll voter rows. It wraps Avatar so pictures,
// initials, async loading, caching and UI scaling stay in one place.
// Main-thread only; recycled by the list view through set/invalidate.
type senderAvatar struct {
	*Avatar
	root *gtk.Box
}

func newSenderAvatar(c *Context) *senderAvatar {
	return newSizedSenderAvatar(c, senderAvatarSize, 0)
}

// newSizedSenderAvatar creates a sender avatar with side size; iconSize is
// kept for callers from the silhouette layout and is ignored.
func newSizedSenderAvatar(c *Context, size, iconSize int) *senderAvatar {
	_ = iconSize
	a := newWhatsAppAvatar(c, "", "", size)
	a.box.AddCSSClass("sender-avatar")
	a.box.SetVAlign(gtk.AlignStart)
	return &senderAvatar{Avatar: a, root: a.box}
}

// set shows the avatar for jid with an optional name for the initials.
// Rebinding the same contact and name keeps the loaded picture; a changed
// name redraws the initials only. An empty set clears the avatar.
func (a *senderAvatar) set(jid string, name ...string) {
	if a == nil || a.Avatar == nil {
		return
	}
	if jid == "" && len(name) == 0 {
		a.invalidate()
		return
	}
	n := a.name
	if len(name) > 0 {
		n = name[0]
	} else if jid != a.id {
		n = ""
	}
	if jid == a.id {
		if n != a.name {
			a.UpdateName(n)
		}
		return
	}
	a.Update(jid, n)
}

// invalidate forgets the cached contact and picture so a later set loads
// the current picture again, even for the same JID; loads in flight are
// discarded. Released rows use it so they retain no stale state.
func (a *senderAvatar) invalidate() {
	if a == nil || a.Avatar == nil {
		return
	}
	a.Clear()
	a.setLabel("")
}

// setLabel names the avatar for tooltips and screen readers.
func (a *senderAvatar) setLabel(label string) {
	if a == nil || a.root == nil {
		return
	}
	a.root.SetTooltipText(label)
	setAccessibleLabel(a.root, label)
}
