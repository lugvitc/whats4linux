package gtkui

import (
	"math"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/view"
)

// Story progress bars (React: one h-0.5 bg-white/30 bar per update, gap-1,
// filled white up to the current progress).

const (
	storyBarHeight = 2
	storyBarGap    = 4
	storyBarTrack  = 0.3 // track alpha (bg-white/30)
)

// storyBars is one DrawingArea painting a segment per update from the
// player's fractions. It redraws only when asked (QueueDraw per tick while
// the viewer plays).
type storyBars struct {
	area   *gtk.DrawingArea
	player func() *view.StoryPlayer
}

func newStoryBars(player func() *view.StoryPlayer) *storyBars {
	b := &storyBars{area: gtk.NewDrawingArea(), player: player}
	b.area.AddCSSClass("story-bars")
	b.area.SetContentHeight(storyBarHeight)
	b.area.SetHExpand(true)
	b.area.SetDrawFunc(b.draw)
	return b
}

// redraw repaints the bars.
func (b *storyBars) redraw() { b.area.QueueDraw() }

func (b *storyBars) draw(_ *gtk.DrawingArea, cr *cairo.Context, w, h int) {
	p := b.player()
	if p == nil {
		return
	}
	for i, s := range storyBarLayout(p.Len(), float64(w), storyBarGap) {
		cr.SetSourceRGBA(1, 1, 1, storyBarTrack)
		roundedBar(cr, s.x, s.w, float64(h))
		cr.Fill()
		if f := p.Fraction(i); f > 0 {
			cr.SetSourceRGBA(1, 1, 1, 1)
			roundedBar(cr, s.x, s.w*f, float64(h))
			cr.Fill()
		}
	}
}

// roundedBar adds a w×h bar at x with fully rounded ends.
func roundedBar(cr *cairo.Context, x, w, h float64) {
	r := min(h/2, w/2)
	if r <= 0 {
		cr.Rectangle(x, 0, w, h)
		return
	}
	cr.NewSubPath()
	cr.Arc(x+w-r, h/2, r, -math.Pi/2, math.Pi/2)
	cr.Arc(x+r, h/2, r, math.Pi/2, 3*math.Pi/2)
	cr.ClosePath()
}
