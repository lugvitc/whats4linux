package gtkui

import (
	"context"
	"log"
	"math"
	"weak"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/view"
)

// Community avatars (React Communities.tsx CommunityAvatar): a rounded
// square (radius 22/12/10 px at 80/48/40 px; WhatsApp's community badge
// shape) showing the picture, else a people glyph on the JID's avatar
// colour. Group rows of a community home use the same widget, round.

// Community glyphs (React Communities.tsx).
var (
	// CommunityPeopleIcon / CommunitiesEmptyIcon.
	iconCommunityPeople = iconDef{24, "M16 11c1.66 0 2.99-1.34 2.99-3S17.66 5 16 5c-1.66 0-3 1.34-3 3s1.34 3 3 3zm-8 0c1.66 0 2.99-1.34 2.99-3S9.66 5 8 5C6.34 5 5 6.34 5 8s1.34 3 3 3zm0 2c-2.33 0-7 1.17-7 3.5V19h14v-2.5c0-2.33-4.67-3.5-7-3.5zm8 0c-.29 0-.62.02-.97.05 1.16.84 1.97 1.97 1.97 3.45V19h6v-2.5c0-2.33-4.67-3.5-7-3.5z"}
	// The announcement group's glyph.
	iconCommunityAnnouncement = iconDef{24, "M3 9h4v6H3a2 2 0 0 1-2-2v-2a2 2 0 0 1 2-2zm5 0 6-4v14l-6-4zM4 15h3l1 5H5zM17 11h5v2h-5zM16 6l4-3 1 2-4 3zm1 10 4 3-1 2-4-3z"}
)

// squareRadius is the corner radius of a size px community avatar
// (React rounded-[22px] / [12px] / [10px]).
func squareRadius(size int) float64 {
	switch {
	case size >= 80:
		return 22
	case size >= 48:
		return 12
	default:
		return 10
	}
}

// squareGlyphSize is the glyph size inside a size px avatar (React 36 /
// 24 / 20 px).
func squareGlyphSize(size int) int {
	switch {
	case size >= 80:
		return 36
	case size >= 48:
		return 24
	case size <= 30:
		return 16
	default:
		return 20
	}
}

// squareAvatar is one community (or community group) avatar. Main
// thread only.
type squareAvatar struct {
	root       *gtk.Box
	bg         *gtk.DrawingArea // placeholder: colour + glyph
	image      *gtk.Image       // the picture, once loaded
	c          *Context
	jid        string
	name       string
	base       int     // unscaled side from the constructor
	size       int     // shown side, follows the UI scale
	radius     float64 // 0 < radius; size/2 = round
	baseRadius float64
	glyph      iconDef
	glyphSize  float64 // drawn glyph side, follows the UI scale
	baseGlyph  float64
	ops        []pathOp
	gen        int         // bumps per load; stale pictures are dropped
	pool       *avatarPool // of the last hydrate (reloads on a scale change)
	px         int         // device pixels of the last hydrate (0: none)
}

// newSquareAvatar is a size px rounded-square avatar of jid (named name
// for screen readers) showing the people glyph until hydrate loads its
// picture.
func newSquareAvatar(h *Host, jid, name string, size int) *squareAvatar {
	return newShapedAvatar(h, jid, name, size, squareRadius(size), iconCommunityPeople, squareGlyphSize(size))
}

// newRoundGroupAvatar is a round size px group avatar (React community
// home group rows: w-12 rounded-full, 26 px glyph).
func newRoundGroupAvatar(h *Host, jid, name string, size int) *squareAvatar {
	return newShapedAvatar(h, jid, name, size, float64(size)/2, iconCommunityPeople, size/2)
}

func newShapedAvatar(h *Host, jid, name string, size int, radius float64, glyph iconDef, glyphSize int) *squareAvatar {
	if size <= 0 {
		size = 48
	}
	ratio := float64(scaleSize(size, uiScalePercent)) / float64(size)
	a := &squareAvatar{
		c: h.Context(), jid: jid, name: name,
		base: size, size: scaleSize(size, uiScalePercent),
		baseRadius: radius, radius: radius * ratio,
		glyph: glyph, baseGlyph: float64(max(glyphSize, 1)),
	}
	a.glyphSize = a.baseGlyph * ratio
	ops, err := parseSVGPath(glyph.d)
	if err != nil {
		log.Printf("community avatar glyph: %v", err)
	}
	a.ops = ops
	a.root = gtk.NewBox(gtk.OrientationHorizontal, 0)
	a.root.AddCSSClass("square-avatar")
	switch {
	case radius*2 >= float64(size):
		a.root.AddCSSClass("square-avatar-round")
	case size >= 80:
		a.root.AddCSSClass("square-avatar-80")
	case size >= 48:
		a.root.AddCSSClass("square-avatar-48")
	default:
		a.root.AddCSSClass("square-avatar-40")
	}
	a.root.SetSizeRequest(a.size, a.size)
	a.root.SetHAlign(gtk.AlignCenter)
	a.root.SetVAlign(gtk.AlignCenter)
	a.root.SetOverflow(gtk.OverflowHidden)
	a.root.SetCanTarget(false) // decorative: the row's label names it
	onScaleFactor(a.root, a.scaleChanged)
	a.bg = gtk.NewDrawingArea()
	a.bg.SetContentWidth(a.size)
	a.bg.SetContentHeight(a.size)
	a.bg.SetDrawFunc(func(da *gtk.DrawingArea, cr *cairo.Context, w, hgt int) {
		a.draw(da, cr, w, hgt, a.glyphSize)
	})
	a.root.Append(a.bg)
	wp := weak.Make(a)
	followUIScale(a.root, func(percent int) {
		if a := wp.Value(); a != nil {
			a.applyScale(percent)
		}
	})
	return a
}

// applyScale resizes the avatar for percent (radius and glyph keep their
// proportions) and reloads its picture at the new device-pixel size.
func (a *squareAvatar) applyScale(percent int) {
	size := scaleSize(a.base, percent)
	if size == a.size {
		return
	}
	ratio := float64(size) / float64(a.base)
	a.size = size
	a.radius = a.baseRadius * ratio
	a.glyphSize = a.baseGlyph * ratio
	a.root.SetSizeRequest(size, size)
	a.bg.SetContentWidth(size)
	a.bg.SetContentHeight(size)
	a.bg.QueueDraw()
	if a.image != nil {
		a.image.SetPixelSize(size)
	}
	a.scaleChanged()
}

// draw paints the placeholder: a rounded square (or circle) in the JID's
// avatar colour with the glyph centred in the widget's CSS colour.
func (a *squareAvatar) draw(da *gtk.DrawingArea, cr *cairo.Context, w, h int, glyph float64) {
	dark := a.c != nil && a.c.Dark != nil && a.c.Dark()
	r, g, b := hexRGB(view.AvatarColor(a.jid, dark))
	color := da.Color()
	fg := [4]float64{float64(color.Red()), float64(color.Green()), float64(color.Blue()), float64(color.Alpha())}
	if dark {
		// Use a tinted surface with a high-contrast glyph, including on
		// recycled rows that have no contact photo.
		fg = [4]float64{r, g, b, 1}
		if a.glyph == iconCommunityAnnouncement {
			fg = [4]float64{.31, .76, .92, 1}
		}
		cr.SetSourceRGB(.035+.17*fg[0], .045+.19*fg[1], .05+.21*fg[2])
	} else {
		cr.SetSourceRGB(r, g, b)
	}
	roundedRect(cr, 0, 0, float64(w), float64(h), a.radius)
	cr.Fill()

	side := min(glyph, float64(min(w, h)))
	cr.Save()
	cr.Translate((float64(w)-side)/2, (float64(h)-side)/2)
	paintIcon(cr, a.ops, a.glyph.viewBox, int(side), int(side), fg)
	cr.Restore()
}

// roundedRect traces a rectangle with corner radius r (clamped to half
// the shorter side).
func roundedRect(cr *cairo.Context, x, y, w, h, r float64) {
	r = math.Max(0, math.Min(r, math.Min(w, h)/2))
	cr.NewSubPath()
	cr.Arc(x+w-r, y+r, r, -math.Pi/2, 0)
	cr.Arc(x+w-r, y+h-r, r, 0, math.Pi/2)
	cr.Arc(x+r, y+h-r, r, math.Pi/2, math.Pi)
	cr.Arc(x+r, y+r, r, math.Pi, 3*math.Pi/2)
	cr.ClosePath()
}

// hasPicture reports whether the loaded picture is shown.
func (a *squareAvatar) hasPicture() bool { return a.image != nil && a.image.Visible() }

// showPicture replaces the placeholder with e's picture.
func (a *squareAvatar) showPicture(e *avatarEntry) {
	if a.image == nil {
		a.image = gtk.NewImage()
		a.image.SetPixelSize(a.size)
		a.root.Append(a.image)
	}
	a.image.SetFromPaintable(texPaintable(e.texture()))
	a.image.SetVisible(true)
	a.bg.SetVisible(false)
}

// showPlaceholder drops the picture (it was removed).
func (a *squareAvatar) showPlaceholder() {
	if a.image != nil {
		a.image.SetVisible(false)
	}
	a.bg.SetVisible(true)
	a.bg.QueueDraw()
}

// hydrate loads the picture through pool (nil pool: placeholder only).
// A newer hydrate wins; a picture that no longer exists falls back to
// the placeholder.
func (a *squareAvatar) hydrate(pool *avatarPool) {
	a.gen++
	gen := a.gen
	a.pool, a.px = pool, avatarPx(a.size, widgetScale(a.root))
	pool.load(a.jid, a.px, func(img *avatarEntry) {
		if gen != a.gen {
			return
		}
		if img == nil {
			a.showPlaceholder()
			return
		}
		a.showPicture(img)
	})
}

// scaleChanged hydrates again at the new device-pixel size.
func (a *squareAvatar) scaleChanged() {
	if a.pool != nil && a.px != 0 && avatarPx(a.size, widgetScale(a.root)) != a.px {
		a.hydrate(a.pool)
	}
}

// avatarPool loads community avatars with at most maxAvatarWorkers
// concurrent AvatarPath calls (React: 4 workers); every load stops when
// ctx ends (the list reloads, the page closes, the tab hides).
// TODO(M7 hygiene): it duplicates limitedAvatarContext (members.go), which
// wraps the Backend for round Avatar widgets; squareAvatar decodes and
// paints itself, so sharing one limiter needs an Avatar-agnostic loader.
type avatarPool struct {
	c   *Context
	ctx context.Context
	sem chan struct{}
}

func newAvatarPool(c *Context, ctx context.Context) *avatarPool {
	return &avatarPool{c: c, ctx: ctx, sem: make(chan struct{}, maxAvatarWorkers)}
}

// load resolves and decodes jid's avatar (at px device pixels, shared
// through the avatar cache) off the main thread and passes it to apply on
// the main thread (nil: the contact has no picture). Errors
// are logged and leave the avatar as it is.
func (p *avatarPool) load(jid string, px int, apply func(*avatarEntry)) {
	if p == nil || p.c == nil || p.c.Backend == nil || p.c.Post == nil || jid == "" || p.ctx.Err() != nil {
		return
	}
	c, ctx := p.c, p.ctx
	go func() {
		select {
		case p.sem <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-p.sem }()
		if ctx.Err() != nil {
			return
		}
		var img *avatarEntry
		path, err := c.Backend.AvatarPath(ctx, jid)
		switch {
		case err != nil:
			if ctx.Err() == nil {
				log.Printf("community avatar %s: %v", jid, err)
			}
			return
		case path != "":
			if img, err = avatars.get(path, px); err != nil {
				log.Printf("community avatar %s: %v", jid, err)
				return
			}
		}
		c.Post(func() {
			if ctx.Err() == nil {
				apply(img)
			}
		})
	}()
}
