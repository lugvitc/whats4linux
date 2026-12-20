package gtkui

import (
	"log"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// iconDef is a single-path SVG icon drawn in the widget's CSS color.
type iconDef struct {
	viewBox float64 // square viewBox side
	d       string
}

// Icons copied verbatim from the React frontend.
var (
	// chat_icons.tsx MutedBellIcon.
	iconMutedBell = iconDef{24, "M20 18.69 7.84 6.14 5.27 3.49 4 4.76l2.8 2.8v.01c-.52.99-.8 2.16-.8 3.42v5l-2 2v1h13.73l2 2L21 19.72l-1-1.03ZM12 22c1.11 0 2-.89 2-2h-4c0 1.11.89 2 2 2Zm6-7.32V11c0-3.08-1.64-5.64-4.5-6.32V4c0-.83-.67-1.5-1.5-1.5s-1.5.67-1.5 1.5v.68c-.15.03-.29.08-.42.12-.1.03-.2.07-.3.11h-.01c-.01 0-.01 0-.02.01-.23.09-.46.2-.68.31 0 0-.01 0-.01.01L18 14.68Z"}
	// ChatScreen.tsx PinIcon.
	iconPin = iconDef{24, "M16 3a1 1 0 0 1 .95 1.31l-.9 2.72 3.42 3.42a1 1 0 0 1-.21 1.57l-3.62 2.07-1.9 4.75a1 1 0 0 1-1.64.33L9 16.07l-4.29 4.3-1.42-1.42 4.3-4.29-3.1-3.1a1 1 0 0 1 .33-1.64l4.75-1.9 2.07-3.62A1 1 0 0 1 12.5 4z"}
	// settings_icons.tsx SearchIcon (the one ChatScreen.tsx SearchBar uses).
	iconSearch = iconDef{24, "M10 18a7.952 7.952 0 0 0 4.897-1.688l4.396 4.396 1.414-1.414-4.396-4.396A7.952 7.952 0 0 0 18 10c0-4.411-3.589-8-8-8s-8 3.589-8 8 3.589 8 8 8zm0-14c3.309 0 6 2.691 6 6s-2.691 6-6 6-6-2.691-6-6 2.691-6 6-6z"}
	// chat_icons.tsx NewChatIcon.
	iconNewChat = iconDef{24, "M19.005 3.175H4.674C3.642 3.175 3 3.789 3 4.821V21.02l3.544-3.514h12.461c1.033 0 2.064-1.06 2.064-2.093V4.821c-.001-1.032-1.032-1.646-2.064-1.646zm-4.989 9.869H6.666V11.5h7.35v1.544zm3.35-4.135H6.666V7.36h10.7v1.55z"}
	// chat_icons.tsx MenuIcon.
	iconMenu = iconDef{24, "M12 7a2 2 0 1 0-.001-4.001A2 2 0 0 0 12 7zm0 2a2 2 0 1 0-.001 3.999A2 2 0 0 0 12 9zm0 6a2 2 0 1 0-.001 3.999A2 2 0 0 0 12 15z"}
)

// scaledIcons maps drawn icons to their unscaled size so a UI scale change
// can resize them in place. It is capped: an icon created after the cap is
// already drawn at the current scale, it just will not follow a later one.
// The destroy handler drops entries of widgets that are gone. Main thread
// only.
var scaledIcons = map[*gtk.DrawingArea]int{}

// maxScaledIcons bounds scaledIcons: gotk4 lets the Go wrapper die before its
// C widget, so an entry cannot be recovered once lost - but holding a wrapper
// keeps the widget alive, so the map must stay bounded.
const maxScaledIcons = 4096

// resizeIcons applies percent to every live drawn icon.
func resizeIcons(percent int) {
	for da, base := range scaledIcons {
		size := scaleSize(base, percent)
		da.SetContentWidth(size)
		da.SetContentHeight(size)
	}
}

// newIcon returns a size×size widget painting def in its CSS color, so
// theme switches restyle it. The size follows the UI scale. An unparsable
// path draws nothing (logged).
func newIcon(def iconDef, size int, class string) *gtk.DrawingArea {
	ops, err := parseSVGPath(def.d)
	if err != nil {
		log.Printf("icon %s: %v", class, err)
	}
	da := gtk.NewDrawingArea()
	da.SetContentWidth(scaleSize(size, uiScalePercent))
	da.SetContentHeight(scaleSize(size, uiScalePercent))
	if len(scaledIcons) < maxScaledIcons {
		scaledIcons[da] = size
		da.ConnectDestroy(func() { delete(scaledIcons, da) })
	}
	da.SetHAlign(gtk.AlignCenter)
	da.SetVAlign(gtk.AlignCenter)
	da.SetCanTarget(false)
	if class != "" {
		da.AddCSSClass(class)
	}
	da.SetDrawFunc(func(da *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		fg := da.Color()
		paintIcon(cr, ops, def.viewBox, w, h,
			[4]float64{float64(fg.Red()), float64(fg.Green()), float64(fg.Blue()), float64(fg.Alpha())})
	})
	return da
}

// paintIcon fills ops (in a viewBox×viewBox space) centered and scaled into
// a w×h area with rgba.
func paintIcon(cr *cairo.Context, ops []pathOp, viewBox float64, w, h int, rgba [4]float64) {
	if len(ops) == 0 || viewBox <= 0 || w <= 0 || h <= 0 {
		return
	}
	side := float64(min(w, h))
	cr.Save()
	defer cr.Restore()
	cr.Translate((float64(w)-side)/2, (float64(h)-side)/2)
	s := side / viewBox
	cr.Scale(s, s)
	cr.SetSourceRGBA(rgba[0], rgba[1], rgba[2], rgba[3])
	tracePath(cr, ops)
	cr.Fill()
}

// tracePath replays parsed path operations onto cr.
func tracePath(cr *cairo.Context, ops []pathOp) {
	for _, op := range ops {
		p := op.P
		switch op.Op {
		case 'M':
			cr.MoveTo(p[0], p[1])
		case 'L':
			cr.LineTo(p[0], p[1])
		case 'C':
			cr.CurveTo(p[0], p[1], p[2], p[3], p[4], p[5])
		case 'Z':
			cr.ClosePath()
		}
	}
}
