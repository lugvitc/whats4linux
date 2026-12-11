package gtkui

import (
	"context"
	"log"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/view"
)

// Link and mention colors of the web UI (WhatsApp's link blue).
const (
	linkColorLight = "#027eb5"
	linkColorDark  = "#53bdeb"
)

// Placeholder lines ("📷 Photo") and quotes are drawn at reduced opacity.
const (
	placeholderAlpha = 0.6
	quoteAlpha       = 0.75
)

// textStyle is what the Pango attributes of a text need besides its spans.
type textStyle struct {
	dark      bool
	phLen     int  // leading placeholder bytes drawn italic and muted
	noHyphens bool // breaking inside long words (URLs) adds no hyphens
}

// rgb16 converts "#rrggbb" into Pango's 16-bit channels.
func rgb16(hex string) (r, g, b uint16) {
	fr, fg, fb := hexRGB(hex)
	return uint16(fr*65535 + 0.5), uint16(fg*65535 + 0.5), uint16(fb*65535 + 0.5)
}

func alpha16(a float64) uint16 { return uint16(a*65535 + 0.5) }

// attrSpec is one Pango attribute over a byte range, kept as plain data so
// the mapping from spans is testable without GTK.
type attrSpec struct {
	kind       attrKind
	start, end int
	color      string  // attrForeground
	alpha      float64 // attrAlpha
}

type attrKind int

const (
	attrBold attrKind = iota
	attrItalic
	attrStrike
	attrMono
	attrUnderline
	attrForeground
	attrAlpha
	attrNoHyphens
)

// attrSpecs maps styled spans onto Pango attributes.
func attrSpecs(spans []view.AttrSpan, st textStyle) []attrSpec {
	var out []attrSpec
	if st.noHyphens {
		out = append(out, attrSpec{kind: attrNoHyphens, start: 0, end: -1})
	}
	if st.phLen > 0 {
		out = append(out,
			attrSpec{kind: attrItalic, start: 0, end: st.phLen},
			attrSpec{kind: attrAlpha, start: 0, end: st.phLen, alpha: placeholderAlpha})
	}
	accent := linkColorLight
	if st.dark {
		accent = linkColorDark
	}
	for _, sp := range spans {
		add := func(k attrKind) { out = append(out, attrSpec{kind: k, start: sp.Start, end: sp.End}) }
		if sp.Bold {
			add(attrBold)
		}
		if sp.Italic {
			add(attrItalic)
		}
		if sp.Strike {
			add(attrStrike)
		}
		if sp.Mono {
			add(attrMono)
		}
		if sp.Link != "" || sp.Mention != "" {
			out = append(out, attrSpec{kind: attrForeground, start: sp.Start, end: sp.End, color: accent})
		}
		if sp.Link != "" {
			add(attrUnderline)
		}
		if sp.Quote {
			out = append(out, attrSpec{kind: attrAlpha, start: sp.Start, end: sp.End, alpha: quoteAlpha})
		}
	}
	return out
}

// newAttrList builds the Pango attribute list for spans.
func newAttrList(spans []view.AttrSpan, st textStyle) *pango.AttrList {
	list := pango.NewAttrList()
	for _, a := range attrSpecs(spans, st) {
		var attr *pango.Attribute
		switch a.kind {
		case attrBold:
			attr = pango.NewAttrWeight(pango.WeightBold)
		case attrItalic:
			attr = pango.NewAttrStyle(pango.StyleItalic)
		case attrStrike:
			attr = pango.NewAttrStrikethrough(true)
		case attrMono:
			attr = pango.NewAttrFamily("monospace")
		case attrUnderline:
			attr = pango.NewAttrUnderline(pango.UnderlineSingle)
		case attrForeground:
			attr = pango.NewAttrForeground(rgb16(a.color))
		case attrAlpha:
			attr = pango.NewAttrForegroundAlpha(alpha16(a.alpha))
		case attrNoHyphens:
			attr = pango.NewAttrInsertHyphens(false)
		}
		if a.end >= 0 { // -1: the whole text (Pango's default range)
			attr.SetStartIndex(uint(a.start))
			attr.SetEndIndex(uint(a.end))
		}
		list.Insert(attr)
	}
	return list
}

// setRichText shows text with spans in label.
func setRichText(label *gtk.Label, text string, spans []view.AttrSpan, st textStyle) {
	label.SetText(text)
	label.SetAttributes(newAttrList(spans, st))
}

// linkAt returns the link of the span holding byte index i, or "".
func linkAt(spans []view.AttrSpan, i int) string {
	for _, sp := range spans {
		if i >= sp.Start && i < sp.End {
			return sp.Link
		}
	}
	return ""
}

// linkUnder returns the link under widget coordinates (x, y) of label.
func linkUnder(label *gtk.Label, spans []view.AttrSpan, x, y float64) string {
	if len(spans) == 0 {
		return ""
	}
	ox, oy := label.LayoutOffsets()
	idx, _, inside := label.Layout().XYToIndex(int((x-float64(ox))*pango.SCALE), int((y-float64(oy))*pango.SCALE))
	if !inside {
		return ""
	}
	return linkAt(spans, idx)
}

// linkLabel makes links in a (selectable) label clickable: a primary click
// on a link opens it with the desktop's URI handler (http/https only); any
// other press is left to the label (text selection). The pointer turns into
// a hand over links. spans returns the label's current spans.
func linkLabel(label *gtk.Label, spans func() []view.AttrSpan) {
	click := gtk.NewGestureClick()
	click.SetButton(1)
	// Capture phase: the press is claimed (taking it from the label's own
	// selection gesture) only when it lands on a link.
	click.SetPropagationPhase(gtk.PhaseCapture)
	pressed := ""
	click.ConnectPressed(func(n int, x, y float64) {
		pressed = ""
		if n != 1 {
			return
		}
		if link := linkUnder(label, spans(), x, y); link != "" {
			pressed = link
			click.SetState(gtk.EventSequenceClaimed)
		}
	})
	click.ConnectReleased(func(n int, x, y float64) {
		link := pressed
		pressed = ""
		if link == "" || linkUnder(label, spans(), x, y) != link {
			return
		}
		openLink(link)
	})
	label.AddController(click)

	motion := gtk.NewEventControllerMotion()
	over := false
	motion.ConnectMotion(func(x, y float64) {
		on := linkUnder(label, spans(), x, y) != ""
		if on == over {
			return
		}
		over = on
		if on {
			label.SetCursorFromName("pointer")
		} else {
			label.SetCursorFromName("text")
		}
	})
	motion.ConnectLeave(func() {
		if over {
			over = false
			label.SetCursorFromName("text")
		}
	})
	label.AddController(motion)
}

// openLink hands an http(s) URL to the desktop (GtkUriLauncher, GTK 4.10).
func openLink(link string) {
	uri, ok := view.OpenableLink(link)
	if !ok {
		log.Printf("not opening link with an unsupported scheme")
		return
	}
	l := gtk.NewURILauncher(uri)
	l.Launch(context.Background(), nil, func(res gio.AsyncResulter) {
		if err := l.LaunchFinish(res); err != nil {
			log.Printf("open link: %v", err)
		}
	})
}
