// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// composerGeometry is the composer measured in pill coordinates.
type composerGeometry struct {
	pillH           float64
	pillMid         float64
	lineTop, lineH  float64 // first text line (the caret rect)
	caretX          float64 // the first line's caret (start of the empty line)
	lines           int     // display lines of the buffer
	phTop, phH      float64 // placeholder's text line
	phLeft, phRight float64 // placeholder's text (logical extents)
	phBaseline      float64
	textBaseline    float64
	icons           []float64 // centres of the pill's icons/buttons other than the field
	sendMid         float64   // send button centre (pill coordinates)
	scrollH         float64
}

func (g composerGeometry) String() string {
	return fmt.Sprintf("pill h %.1f mid %.1f | line top %.1f h %.1f mid %.1f baseline %.1f caret x %.1f (%d lines) | placeholder top %.1f h %.1f mid %.1f baseline %.1f x %.1f..%.1f | icons %v | send mid %.1f | scroll h %.1f",
		g.pillH, g.pillMid, g.lineTop, g.lineH, g.lineTop+g.lineH/2, g.textBaseline, g.caretX, g.lines,
		g.phTop, g.phH, g.phTop+g.phH/2, g.phBaseline, g.phLeft, g.phRight, g.icons, g.sendMid, g.scrollH)
}

// composerPill is the composer's rounded pill.
func composerPill(k *composer) *gtk.Box {
	return gtk.BaseWidget(k.row).FirstChild().(*gtk.Box)
}

// measureComposer measures k's first text line, placeholder, icons and
// send button against its pill (ok false while not laid out).
func measureComposer(k *composer) (composerGeometry, bool) {
	var g composerGeometry
	pill := composerPill(k)
	if pill.Height() == 0 || !k.view.Mapped() {
		return g, false
	}
	g.pillH = float64(pill.Height())
	g.pillMid = g.pillH / 2
	g.scrollH = float64(k.scroll.Height())

	it := k.buf.StartIter()
	loc := k.view.IterLocation(it)
	wx, wy := k.view.BufferToWindowCoords(gtk.TextWindowWidget, loc.X(), loc.Y())
	left, top, ok := pointIn(k.view, pill, float64(wx), float64(wy))
	if !ok {
		return g, false
	}
	g.lineTop, g.lineH, g.caretX = top, float64(loc.Height()), left
	// Baseline: the line's top plus the first layout line's ascent.
	layout := k.view.CreatePangoLayout("Xg")
	g.textBaseline = g.lineTop + float64(layout.Baseline())/pango.SCALE
	g.lines = 1
	for it2 := k.buf.StartIter(); k.view.ForwardDisplayLine(it2); {
		g.lines++
	}

	lx, ly := k.placeholder.LayoutOffsets()
	pl := k.placeholder.Layout()
	_, logical := pl.PixelExtents()
	phLeft, phTop, ok := pointIn(k.placeholder, pill, float64(lx+logical.X()), float64(ly))
	if !ok {
		return g, false
	}
	_, lh := pl.PixelSize()
	g.phTop, g.phH = phTop, float64(lh)
	g.phLeft, g.phRight = phLeft, phLeft+float64(logical.Width())
	g.phBaseline = phTop + float64(pl.Baseline())/pango.SCALE

	field := gtk.BaseWidget(k.scroll).Parent()
	for c := pill.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if sameObject(c, field) || !gtk.BaseWidget(c).Visible() {
			continue
		}
		b, ok := gtk.BaseWidget(c).ComputeBounds(pill)
		if !ok {
			return g, false
		}
		g.icons = append(g.icons, float64(b.Y())+float64(b.Height())/2)
	}
	action := k.send
	if !action.Visible() {
		action = k.mic
	}
	sb, ok := gtk.BaseWidget(action).ComputeBounds(pill)
	if !ok {
		return g, false
	}
	g.sendMid = float64(sb.Y()) + float64(sb.Height())/2
	return g, true
}

func nearPx(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// The composer's single text line, its caret and the "Message"
// placeholder sit in the middle of the pill (the placeholder exactly
// where typed text appears), whatever state the scroll bar is in; the
// pill keeps its one-line height until the text needs more, then grows
// with it up to composerMaxLines.
func TestComposerTextCentred(t *testing.T) {
	b := newExtBackend()
	var (
		k    *composer
		one  composerGeometry
		minW int
	)
	measured := func(name string, check func(g composerGeometry) bool) uiStep {
		n := 0
		return uiStep{name, func(*ui) bool {
			g, ok := measureComposer(k)
			if !ok {
				return false
			}
			if check(g) {
				return true
			}
			if n++; n > 25 { // laid out but wrong for half a second
				failf("%s: %v\n%s", name, g, composerDiag(k))
			}
			return false
		}}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("alice@s.whatsapp.net"),
		uiStep{"composer", func(u *ui) bool { k = u.chatView.input; return k != nil }},
		measured("empty composer centred", func(g composerGeometry) bool {
			one = g
			return nearPx(g.lineTop+g.lineH/2, g.pillMid, 1) &&
				nearPx(g.phTop+g.phH/2, g.pillMid, 1) &&
				nearPx(g.phBaseline, g.textBaseline, 0.5) && nearPx(g.phTop, g.lineTop, 0.5) &&
				nearPx(g.phLeft, g.caretX, 0.5) && iconsCentred(g)
		}),
		// A long translation is cut, never widens the composer.
		uiStep{"long placeholder", func(*ui) bool {
			_, minW, _, _ = composerPill(k).Measure(gtk.OrientationHorizontal, -1)
			k.placeholder.SetText(strings.Repeat("A very long placeholder translation ", 20))
			return true
		}},
		measured("long placeholder cut", func(g composerGeometry) bool {
			if m, _, _, _ := composerPill(k).Measure(gtk.OrientationHorizontal, -1); m != minW {
				failf("pill minimum width %d with a long placeholder, %d with %q", m, minW, i18n.T("Type a message"))
			}
			textRight := float64(k.view.Width() - k.view.RightMargin())
			right, _, _ := pointIn(k.view, composerPill(k), textRight, 0)
			return k.placeholder.Layout().IsEllipsized() && g.phRight <= right+0.5 && nearPx(g.phLeft, g.caretX, 0.5)
		}),
		uiStep{"short placeholder again", func(*ui) bool {
			k.placeholder.SetText(i18n.T("Type a message"))
			// Outside the composer's tree the caret cannot be located:
			// GtkOverlay's default placement.
			if _, ok := k.placeholderRect(gtk.NewBox(gtk.OrientationHorizontal, 0)); ok {
				failf("placed against a widget outside the window")
			}
			return true
		}},
		// Right to left: the placeholder ends at the caret (the start of
		// the line, on the right).
		uiStep{"right to left", func(*ui) bool {
			k.view.SetDirection(gtk.TextDirRTL)
			k.placeholder.SetDirection(gtk.TextDirRTL)
			return true
		}},
		measured("right to left: placeholder at the caret", func(g composerGeometry) bool {
			return g.caretX > g.pillMid && nearPx(g.phRight, g.caretX, 0.5) && nearPx(g.phTop, g.lineTop, 0.5)
		}),
		uiStep{"left to right", func(*ui) bool {
			k.view.SetDirection(gtk.TextDirLTR)
			k.placeholder.SetDirection(gtk.TextDirLTR)
			return true
		}},
		measured("left to right again", func(g composerGeometry) bool {
			return nearPx(g.phLeft, g.caretX, 0.5) && nearPx(g.caretX, one.caretX, 0.5)
		}),
		uiStep{"type one line", func(*ui) bool { k.buf.SetText("Hello"); return true }},
		measured("one line centred like the placeholder", func(g composerGeometry) bool {
			return !k.placeholder.Visible() && nearPx(g.lineTop, one.lineTop, 0.5) && nearPx(g.pillH, one.pillH, 0.5)
		}),
		uiStep{"type three lines", func(*ui) bool { k.buf.SetText("one\ntwo\nthree"); return true }},
		measured("three lines: the pill grows", func(g composerGeometry) bool {
			want := math.Max(one.pillH, 2*composerPad+3*g.lineH)
			return g.lines == 3 && nearPx(g.pillH, want, 1) && nearPx(g.lineTop+3*g.lineH/2, g.pillMid, 1)
		}),
		uiStep{"type many lines", func(*ui) bool { k.buf.SetText(strings.Repeat("line\n", 3*composerMaxLines)); return true }},
		measured("many lines: capped", func(g composerGeometry) bool {
			return nearPx(g.pillH, 2*composerPad+composerMaxLines*g.lineH, 1)
		}),
		uiStep{"the scroll bar keeps the arrow", func(*ui) bool {
			// The text cursor is for the strips around the text, not
			// for the scroll bar that shows past composerMaxLines.
			if c := cursorName(k.scroll.VScrollbar()); c != "default" {
				failf("scroll bar cursor %q", c)
			}
			return true
		}},
		uiStep{"a click beside the text focuses it", func(u *ui) bool {
			if c := k.scroll.Cursor(); c == nil || c.Name() != "text" {
				failf("no text cursor around the text view")
			}
			u.chatView.input.send.GrabFocus()
			var strip *gtk.GestureClick
			ctrls := k.scroll.ObserveControllers()
			for i := uint(0); i < ctrls.NItems(); i++ {
				if g, ok := ctrls.Item(i).Cast().(*gtk.GestureClick); ok {
					strip = g
				}
			}
			if strip == nil {
				failf("no click gesture on the scrolled window")
				return true
			}
			strip.Emit("pressed", 1, 2.0, 2.0)
			if !isFocus(windowOf(k.view), k.view) {
				failf("the click did not focus the text view")
			}
			return true
		}},
		uiStep{"clear", func(*ui) bool { k.buf.SetText(""); return true }},
		measured("back to one line", func(g composerGeometry) bool {
			return nearPx(g.pillH, one.pillH, 0.5) && nearPx(g.lineTop, one.lineTop, 0.5)
		}),
	)...)
}

// iconsCentred reports whether the pill's icons and the send button sit
// on the pill's middle (±1 px).
func iconsCentred(g composerGeometry) bool {
	for _, c := range g.icons {
		if !nearPx(c, g.pillMid, 1) {
			return false
		}
	}
	return nearPx(g.sendMid, g.pillMid, 1)
}

// composerDiag describes the pill's children for failure messages.
func composerDiag(k *composer) string {
	pill := composerPill(k)
	var out []string
	add := func(name string, w gtk.Widgetter) {
		b, _ := gtk.BaseWidget(w).ComputeBounds(pill)
		mn, nat, _, _ := gtk.BaseWidget(w).Measure(gtk.OrientationVertical, -1)
		out = append(out, fmt.Sprintf("%s y%.2f h%.2f (height %d, min %d nat %d)", name, b.Y(), b.Height(), gtk.BaseWidget(w).Height(), mn, nat))
	}
	add("pill", pill)
	for c := pill.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		add(gtk.BaseWidget(c).Type().Name(), c)
	}
	add("scroll", k.scroll)
	if sb := k.scroll.VScrollbar(); sb != nil {
		add(fmt.Sprintf("vscrollbar %v", gtk.BaseWidget(sb).CSSClasses()), sb)
	}
	add("view", k.view)
	add("placeholder", k.placeholder)
	add("send", k.send)
	return strings.Join(out, "\n")
}
