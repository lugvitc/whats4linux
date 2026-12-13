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
	px    int // device pixels of the last load (0: none)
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
	onScaleFactor(a.root, a.scaleChanged)
	return a
}

// scaleChanged reloads the picture at the new device-pixel size (the
// current one stays until it arrives).
func (a *senderAvatar) scaleChanged() {
	if a.id != "" && a.px != 0 && avatarPx(senderAvatarSize, widgetScale(a.root)) != a.px {
		a.gen++
		a.load()
	}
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

	a.load()
}

// load resolves and decodes a.id's picture off the main thread and shows
// it (replacing the shown one).
func (a *senderAvatar) load() {
	c, gen, jid := a.c, a.gen, a.id
	if c == nil || c.Backend == nil || c.Post == nil || jid == "" {
		return
	}
	px := avatarPx(senderAvatarSize, widgetScale(a.root))
	a.px = px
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
			if a.image == nil {
				a.image = gtk.NewImage()
				a.image.SetPixelSize(senderAvatarSize)
				a.root.Append(a.image)
			}
			a.image.SetFromPaintable(texPaintable(e.texture()))
			a.icon.SetVisible(false)
		})
	}()
}
