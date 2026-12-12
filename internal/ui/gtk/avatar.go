package gtkui

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"  // avatar decoders
	_ "image/jpeg" // avatar decoders
	_ "image/png"  // avatar decoders
	"log"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	"github.com/diamondburned/gotk4/pkg/pangocairo"

	"github.com/lugvitc/whats4linux/internal/view"
)

// Avatar is a circular contact picture: the image from Backend.AvatarPath, or
// initials on a per-ID background color. Main-thread only.
type Avatar struct {
	Root gtk.Widgetter

	c        *Context
	box      *gtk.Box
	initials *gtk.DrawingArea
	image    *gtk.Image
	size     int
	id, name string
	gen      int // bumps on Update so stale async loads are discarded
}

// Limits for avatar files read from disk.
const (
	maxAvatarBytes = 8 << 20
	maxAvatarSide  = 4096
)

// NewAvatar creates an avatar of size×size pixels for id (JID) and name.
func NewAvatar(c *Context, id, name string, size int) *Avatar {
	if size <= 0 {
		size = 40
	}
	a := &Avatar{c: c, size: size}
	a.box = gtk.NewBox(gtk.OrientationHorizontal, 0)
	a.box.AddCSSClass("avatar")
	a.box.SetSizeRequest(size, size)
	a.box.SetHAlign(gtk.AlignCenter)
	a.box.SetVAlign(gtk.AlignCenter)
	a.box.SetOverflow(gtk.OverflowHidden)

	a.initials = gtk.NewDrawingArea()
	a.initials.SetContentWidth(size)
	a.initials.SetContentHeight(size)
	a.initials.SetDrawFunc(a.draw)
	a.box.Append(a.initials)

	a.Root = a.box
	a.Update(id, name)
	return a
}

// Update re-targets the avatar (e.g. when a list row is rebound).
func (a *Avatar) Update(id, name string) {
	a.gen++
	a.id, a.name = id, name
	a.showInitials()
	a.load(a.gen, false)
}

// UpdateName changes the name behind the initials without touching the
// picture shown or loading.
func (a *Avatar) UpdateName(name string) {
	a.name = name
	a.initials.QueueDraw()
}

// Reload fetches the picture of the same contact again (it changed): the
// current image stays until the new one is decoded, so there is no flash
// of initials; a removed picture falls back to the initials.
func (a *Avatar) Reload() {
	a.gen++
	a.load(a.gen, true)
}

func (a *Avatar) showInitials() {
	if a.image != nil {
		a.box.Remove(a.image)
		a.image = nil
	}
	a.initials.SetVisible(true)
	a.initials.QueueDraw()
}

func (a *Avatar) showTexture(tex gdk.Paintabler) {
	// gtk.Image at a fixed pixel size: unlike gtk.Picture its natural size
	// does not follow the texture. The texture is already a centered square.
	if a.image == nil {
		a.image = gtk.NewImage()
		a.image.SetPixelSize(a.size)
		a.box.Append(a.image)
	}
	a.image.SetFromPaintable(tex)
	a.initials.SetVisible(false)
}

// load resolves and decodes the avatar off the main thread, then applies it
// via Post. Errors fall back to initials silently (logged). reload: the
// shown image is replaced only by the outcome (a new image, or the
// initials when the contact has no picture any more).
func (a *Avatar) load(gen int, reload bool) {
	c, id := a.c, a.id
	if c == nil || c.Backend == nil || c.Post == nil || id == "" {
		return
	}
	initials := func() {
		if reload {
			c.Post(func() {
				if gen == a.gen {
					a.showInitials()
				}
			})
		}
	}
	go func() {
		path, err := c.Backend.AvatarPath(c.Ctx, id)
		if err != nil || path == "" {
			if err != nil && c.Ctx.Err() == nil {
				log.Printf("avatar %s: %v", id, err)
			}
			if err == nil {
				initials() // the picture was removed
			}
			return
		}
		img, err := decodeAvatar(path)
		if err != nil {
			log.Printf("avatar %s: %v", id, err)
			return
		}
		c.Post(func() {
			if gen != a.gen {
				return
			}
			a.showTexture(rgbaTexture(img))
		})
	}()
}

// decodeAvatar reads and decodes an image file with size limits.
func decodeAvatar(path string) (*image.RGBA, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if st.Size() > maxAvatarBytes {
		return nil, fmt.Errorf("file too large (%d bytes)", st.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxAvatarSide || cfg.Height > maxAvatarSide {
		return nil, fmt.Errorf("bad dimensions %dx%d", cfg.Width, cfg.Height)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return squareCrop(src), nil
}

// squareCrop copies the centered square of src into a new RGBA image
// (the CSS object-fit: cover equivalent for a circular avatar).
func squareCrop(src image.Image) *image.RGBA {
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	origin := image.Pt(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2)
	dst := image.NewRGBA(image.Rect(0, 0, side, side))
	draw.Draw(dst, dst.Bounds(), src, origin, draw.Src)
	return dst
}

func rgbaTexture(img *image.RGBA) *gdk.MemoryTexture {
	b := img.Bounds()
	// image.RGBA is premultiplied, 8 bits per channel, R G B A byte order.
	return gdk.NewMemoryTexture(b.Dx(), b.Dy(), gdk.MemoryR8G8B8A8Premultiplied,
		glib.NewBytesWithGo(img.Pix), uint(img.Stride))
}

// draw paints the initials fallback: a filled circle plus centered text whose
// color comes from CSS (so a theme switch restyles and redraws it).
func (a *Avatar) draw(da *gtk.DrawingArea, cr *cairo.Context, w, h int) {
	dark := a.c != nil && a.c.Dark != nil && a.c.Dark()
	r, g, b := hexRGB(view.AvatarColor(a.id, dark))
	cx, cy := float64(w)/2, float64(h)/2
	radius := math.Min(cx, cy)
	cr.SetSourceRGB(r, g, b)
	cr.Arc(cx, cy, radius, 0, 2*math.Pi)
	cr.Fill()

	layout := da.CreatePangoLayout(view.Initials(a.name))
	desc := layout.Context().FontDescription()
	desc.SetWeight(pango.WeightSemibold)
	desc.SetAbsoluteSize(radius * 0.8 * pango.SCALE)
	layout.SetFontDescription(desc)
	tw, th := layout.PixelSize()
	fg := da.Color()
	cr.SetSourceRGBA(float64(fg.Red()), float64(fg.Green()), float64(fg.Blue()), float64(fg.Alpha()))
	cr.MoveTo(cx-float64(tw)/2, cy-float64(th)/2)
	pangocairo.ShowLayout(cr, layout)
}

func hexRGB(hex string) (r, g, b float64) {
	v, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	if err != nil {
		return 0.5, 0.5, 0.5
	}
	return float64(v>>16&0xff) / 255, float64(v>>8&0xff) / 255, float64(v&0xff) / 255
}
