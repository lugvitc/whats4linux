package gtkui

import (
	"log"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// senderAvatar is the 28px avatar next to a group sender's first bubble
// (MessageItem.tsx SenderAvatar): the contact picture when the backend has
// one, else a white silhouette (UserAvatar) on a gray circle. Main-thread
// only; recycled by the list view through set.
type senderAvatar struct {
	c     *Context
	root  *gtk.Box
	icon  *gtk.DrawingArea
	image *gtk.Image
	id    string
	gen   int // bumps on set so stale loads are discarded
}

func newSenderAvatar(c *Context) *senderAvatar {
	a := &senderAvatar{c: c}
	a.root = gtk.NewBox(gtk.OrientationVertical, 0)
	a.root.AddCSSClass("sender-avatar")
	a.root.SetSizeRequest(senderAvatarSize, senderAvatarSize)
	a.root.SetHAlign(gtk.AlignCenter)
	a.root.SetVAlign(gtk.AlignStart)
	a.root.SetOverflow(gtk.OverflowHidden)
	a.icon = newIcon(iconChatUser, senderAvatarIcon, "sender-avatar-icon")
	a.icon.SetVExpand(true)
	a.root.Append(a.icon)
	return a
}

// set shows the avatar for jid, loading its picture off the main thread.
func (a *senderAvatar) set(jid string) {
	if jid == a.id {
		return
	}
	a.id = jid
	a.gen++
	if a.image != nil {
		a.root.Remove(a.image)
		a.image = nil
	}
	a.icon.SetVisible(true)

	c, gen := a.c, a.gen
	if c == nil || c.Backend == nil || c.Post == nil || jid == "" {
		return
	}
	px := avatarPx(senderAvatarSize, a.root.ScaleFactor())
	go func() {
		path, err := c.Backend.AvatarPath(c.Ctx, jid)
		if err != nil || path == "" {
			if err != nil && c.Ctx.Err() == nil {
				log.Printf("sender avatar %s: %v", jid, err)
			}
			return
		}
		e, err := avatars.get(path, px)
		if err != nil {
			log.Printf("sender avatar %s: %v", jid, err)
			return
		}
		c.Post(func() {
			if gen != a.gen {
				return
			}
			a.image = gtk.NewImage()
			a.image.SetPixelSize(senderAvatarSize)
			a.image.SetFromPaintable(texPaintable(e.texture()))
			a.icon.SetVisible(false)
			a.root.Append(a.image)
		})
	}()
}
