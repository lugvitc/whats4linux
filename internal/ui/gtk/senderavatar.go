package gtkui

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// senderAvatar is the avatar of somebody who wrote a message or voted: in the
// group sender gutter, an announcement's header, a voice note or a poll. Like
// WhatsApp Web it shows a silhouette for a sender without a name (only a
// number, or ourselves). Main-thread only; recycled by the list view through
// set.
type senderAvatar struct {
	*Avatar
	root *gtk.Box
}

func newSenderAvatar(c *Context) *senderAvatar { return newSizedSenderAvatar(c, senderAvatarSize) }

func newSizedSenderAvatar(c *Context, size int) *senderAvatar {
	a := NewAvatar(c, "", "", size)
	a.silhouette = silhouetteCircle
	a.box.AddCSSClass("sender-avatar")
	a.box.SetVAlign(gtk.AlignStart)
	return &senderAvatar{Avatar: a, root: a.box}
}

// set shows jid, called name ("" when unknown). The same jid again keeps its
// picture: pictureChanged loads a new one.
func (a *senderAvatar) set(jid, name string) {
	switch {
	case jid != a.id:
		a.Update(jid, name)
	case name != a.name:
		a.UpdateName(name)
	}
}

// pictureChanged loads the picture again if it is jid's.
func (a *senderAvatar) pictureChanged(jid string) {
	if a != nil && a.id == jid {
		a.Reload()
	}
}

// setLabel names the avatar for the tooltip and screen readers, where no name
// stands beside it.
func (a *senderAvatar) setLabel(label string) {
	if a.root.TooltipText() != label {
		a.root.SetTooltipText(label)
		setAccessibleLabel(a.root, label)
	}
}
