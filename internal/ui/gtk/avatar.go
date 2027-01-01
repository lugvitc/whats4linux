package gtkui

import (
	"log"
	"math"
	"strconv"
	"strings"
	"weak"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	"github.com/diamondburned/gotk4/pkg/pangocairo"

	"github.com/lugvitc/whats4linux/internal/view"
)

// Avatar is a circular contact picture: the image from Backend.AvatarPath, or
// initials on a per-ID background color, or (silhouette) a figure for somebody
// without a name. Main-thread only.
type Avatar struct {
	Root gtk.Widgetter

	c        *Context
	box      *gtk.Box
	initials *gtk.DrawingArea
	image    *gtk.Image
	base     int // unscaled side from the constructor
	size     int // shown side, follows the UI scale
	id, name string
	gen      int // bumps on Update so stale async loads are discarded
	px       int // device pixels of the last load (0: none)

	// silhouette is the light theme's circle of the figure that stands for an
	// id without a name; "" shows a digit or "?" instead.
	silhouette string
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
	a := &Avatar{c: c, base: size, size: scaleSize(size, uiScalePercent)}
	a.box = gtk.NewBox(gtk.OrientationHorizontal, 0)
	a.box.AddCSSClass("avatar")
	a.box.SetSizeRequest(a.size, a.size)
	a.box.SetHAlign(gtk.AlignCenter)
	a.box.SetVAlign(gtk.AlignCenter)
	a.box.SetOverflow(gtk.OverflowHidden)

	a.initials = gtk.NewDrawingArea()
	a.initials.SetContentWidth(a.size)
	a.initials.SetContentHeight(a.size)
	a.initials.SetDrawFunc(a.draw)
	a.box.Append(a.initials)

	a.Root = a.box
	wp := weak.Make(a)
	followUIScale(a.box, func(percent int) {
		if a := wp.Value(); a != nil {
			a.applyScale(percent)
		}
	})
	onScaleFactor(a.box, a.scaleChanged)
	a.Update(id, name)
	return a
}

// applyScale resizes the avatar for percent and reloads its picture at the
// new device-pixel size.
func (a *Avatar) applyScale(percent int) {
	size := scaleSize(a.base, percent)
	if size == a.size {
		return
	}
	a.size = size
	a.box.SetSizeRequest(size, size)
	a.initials.SetContentWidth(size)
	a.initials.SetContentHeight(size)
	a.initials.QueueDraw()
	if a.image != nil {
		a.image.SetPixelSize(size)
	}
	a.scaleChanged()
}

// scaleChanged reloads the picture at the new device-pixel size.
func (a *Avatar) scaleChanged() {
	if a.id != "" && a.px != 0 && avatarPx(a.size, widgetScale(a.box)) != a.px {
		a.Reload()
	}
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
	px := avatarPx(a.size, widgetScale(a.box))
	a.px = px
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
		e, err := avatars.get(path, px)
		if err != nil {
			log.Printf("avatar %s: %v", id, err)
			return
		}
		c.Post(func() {
			if gen != a.gen {
				return
			}
			a.showTexture(texPaintable(e.texture()))
		})
	}()
}

// draw paints the fallback for a missing picture. The initials are a filled
// circle plus centered text whose color comes from CSS (so a theme switch
// restyles and redraws it).
func (a *Avatar) draw(da *gtk.DrawingArea, cr *cairo.Context, w, h int) {
	dark := a.c != nil && a.c.Dark != nil && a.c.Dark()
	if isChannelID(a.id) {
		drawChannelAvatar(cr, w, h, a.id, dark)
		return
	}
	initials := view.Initials(a.name)
	if a.silhouette != "" && (initials == "?" || !isRealName(a.name)) {
		drawSilhouette(cr, w, h, a.silhouette, dark)
		return
	}
	cx, cy, radius := fillCircle(cr, w, h, view.AvatarColor(a.id, dark))

	layout := da.CreatePangoLayout(initials)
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

// fillCircle paints the largest circle of color in the middle of w×h.
func fillCircle(cr *cairo.Context, w, h int, color string) (cx, cy, radius float64) {
	cx, cy = float64(w)/2, float64(h)/2
	radius = math.Min(cx, cy)
	r, g, b := hexRGB(color)
	cr.SetSourceRGB(r, g, b)
	cr.Arc(cx, cy, radius, 0, 2*math.Pi)
	cr.Fill()
	return cx, cy, radius
}

var silhouetteOps, _ = parseSVGPath(iconChatUser.d)

// The circle behind a figure in the light theme. Our own bubble has the
// color of the first one.
const (
	silhouetteCircle    = "#d9fdd3"
	silhouetteCircleOwn = "#c0e4d1"
)

// drawSilhouette paints a figure on a circle, in the green of WhatsApp Web.
func drawSilhouette(cr *cairo.Context, w, h int, circle string, dark bool) {
	figure := "#1b8755"
	if dark {
		circle, figure = "#103529", "#25d366"
	}
	fillCircle(cr, w, h, circle)
	r, g, b := hexRGB(figure)
	paintIcon(cr, silhouetteOps, iconChatUser.viewBox, w, h, [4]float64{r, g, b, 1})
}

func hexRGB(hex string) (r, g, b float64) {
	v, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	if err != nil {
		return 0.5, 0.5, 0.5
	}
	return float64(v>>16&0xff) / 255, float64(v>>8&0xff) / 255, float64(v&0xff) / 255
}
