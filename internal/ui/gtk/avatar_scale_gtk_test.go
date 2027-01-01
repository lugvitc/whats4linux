//go:build !race

package gtkui

import (
	"context"
	"image/color"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// avatarFileBackend answers every AvatarPath with one picture.
type avatarFileBackend struct {
	stubBackend
	path string
}

func (b *avatarFileBackend) AvatarPath(context.Context, string) (string, error) { return b.path, nil }

// withScale makes widgetScale report s for the test.
func withScale(t *testing.T, s int) {
	prev := widgetScale
	widgetScale = func(gtk.Widgetter) int { return s }
	t.Cleanup(func() { widgetScale = prev })
}

func paintableWidth(p gdk.Paintabler) int {
	if p == nil {
		return 0
	}
	return p.IntrinsicWidth()
}

// Moving a window to a screen of another scale (notify::scale-factor)
// reloads avatars at the new device-pixel size: decoded at display size,
// they were blurry (or oversized) at the old one.
func TestAvatarsFollowScaleFactor(t *testing.T) {
	testUI(t)
	b := &avatarFileBackend{path: writePNG(t, 256, 256, func(int, int) color.Color { return color.White })}
	c := mediaContext(b)
	c.Ctx = context.Background()

	a := NewAvatar(c, "a@s.whatsapp.net", "A", 40)
	s := newSenderAvatar(c)
	q := newRoundGroupAvatar(c.host(), "g@g.us", "G", 48)
	box := gtk.NewBox(gtk.OrientationHorizontal, 0)
	box.Append(a.Root)
	box.Append(s.root)
	box.Append(q.root)
	showInWindow(t, box)
	s.set("s@s.whatsapp.net", "S")
	pool := newAvatarPool(c, context.Background())
	q.hydrate(pool)
	pumpUntil(t, "pictures at scale 1", func() bool {
		return a.image != nil && paintableWidth(a.image.Paintable()) == 40 &&
			s.image != nil && paintableWidth(s.image.Paintable()) == senderAvatarSize &&
			q.image != nil && paintableWidth(q.image.Paintable()) == 48
	})

	withScale(t, 2)
	a.scaleChanged()
	s.scaleChanged()
	q.scaleChanged()
	pumpUntil(t, "pictures at scale 2", func() bool {
		return paintableWidth(a.image.Paintable()) == 80 &&
			paintableWidth(s.image.Paintable()) == 2*senderAvatarSize &&
			paintableWidth(q.image.Paintable()) == 96
	})
	// The same scale again: nothing to reload.
	gen := a.gen
	a.scaleChanged()
	if a.gen != gen {
		t.Error("reloaded at an unchanged scale")
	}
}
