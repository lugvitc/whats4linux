// GTK display tests of what a scrolled window paints at an end it is pulled
// past (see sidebar_gtk_test.go for why they skip -race). With
// W4L_SHOTS_DIR set, a picture of every pulled end is written there.

//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// overGrey is c's brightness (0–255) over mid grey: a scrolled window
// without a background of its own renders transparent pixels.
func overGrey(c color.NRGBA) float64 {
	a := float64(c.A) / 255
	return (float64(c.R)+float64(c.G)+float64(c.B))/3*a + 128*(1-a)
}

// scrollEdge is one end of one scrolled window.
type scrollEdge struct {
	name   string
	find   func(u *ui) *gtk.ScrolledWindow
	dx, dy float64 // the pull past the end, px per move
	glow   bool    // the message list: its own soft glow shows
	wheel  bool    // the wheel turned at the end instead of a two-finger pull
	// ready (optional) is polled before the end is pulled.
	ready func(u *ui) bool
}

// ends are the adjustment of e's axis, e's end of it and the other end.
func (e scrollEdge) ends(sw *gtk.ScrolledWindow) (adj *gtk.Adjustment, end, other float64) {
	adj, d := sw.VAdjustment(), e.dy
	if e.dx != 0 {
		adj, d = sw.HAdjustment(), e.dx
	}
	end, other = adj.Lower(), max(adj.Upper()-adj.PageSize(), adj.Lower())
	if d > 0 {
		end, other = other, end
	}
	return adj, end, other
}

// stopMomentum ends what GTK still runs of an earlier swipe. While a
// pulled end springs back (longer than it shows) GTK keeps its own idea of
// the position and ignores the adjustment's: a value set then is thrown
// away by the next scroll event.
func stopMomentum(sw *gtk.ScrolledWindow) {
	kinetic := sw.KineticScrolling()
	sw.SetKineticScrolling(false) // cancels the deceleration
	sw.SetKineticScrolling(kinetic)
}

// prime leaves e's end with GTK's momentum stopped: the move back (atEnd)
// is then one GTK takes the position from. Along an axis with nothing to
// scroll there is no position to go stale.
func (e scrollEdge) prime(sw *gtk.ScrolledWindow) {
	if adj, end, other := e.ends(sw); end != other {
		stopMomentum(sw)
		adj.SetValue((end + other) / 2)
	}
}

// drop ends a pull at once instead of letting the end spring back (about
// a second): GTK takes the position from a changed adjustment. False
// along an axis with nothing to scroll: only GTK can let go.
func (e scrollEdge) drop(sw *gtk.ScrolledWindow) bool {
	adj, end, other := e.ends(sw)
	if end == other {
		return false
	}
	stopMomentum(sw)
	adj.SetValue(end + (other-end)/math.Abs(other-end))
	adj.SetValue(end)
	return true
}

// atEnd reports whether sw is scrolled to e's end, and moves it there.
func (e scrollEdge) atEnd(sw *gtk.ScrolledWindow) bool {
	adj, end, _ := e.ends(sw)
	if adj.Value() == end {
		return true
	}
	adj.SetValue(end)
	return false
}

// edgeTint is how much lighter (+) or darker (-) the middle of e's edge is
// in now than in rest.
func (e scrollEdge) edgeTint(rest, now *image.NRGBA) float64 {
	r := now.Rect
	band := image.Rect(r.Min.X+r.Dx()/2-20, r.Min.Y, r.Min.X+r.Dx()/2+20, r.Min.Y+4) // top
	switch {
	case e.dy > 0:
		band = band.Add(image.Pt(0, r.Dy()-4))
	case e.dx < 0:
		band = image.Rect(r.Min.X, r.Min.Y+r.Dy()/2-10, r.Min.X+4, r.Min.Y+r.Dy()/2+10)
	case e.dx > 0:
		band = image.Rect(r.Max.X-4, r.Min.Y+r.Dy()/2-10, r.Max.X, r.Min.Y+r.Dy()/2+10)
	}
	band = band.Intersect(r)
	sum, n := 0.0, 0
	for y := band.Min.Y; y < band.Max.Y; y++ {
		for x := band.Min.X; x < band.Max.X; x++ {
			sum += overGrey(now.NRGBAAt(x, y)) - overGrey(rest.NRGBAAt(x, y))
			n++
		}
	}
	return sum / float64(max(n, 1))
}

// overshootSteps pulls e's end with two fingers (or turns the wheel there)
// and checks, while the end is held past its limit, that nothing of the
// theme's is painted (and, for the message list, that its glow is). The
// control rule then proves that the end really was past its limit, and
// the pull ends.
//
// After a wheel tick GTK lets the end spring back within a second (it
// starts 50 ms after the last tick). The check does not race that: the
// wheel keeps turning, a tick at every poll, until the checks are done.
func overshootSteps(e scrollEdge, theme, tmp, shots string) []uiStep {
	var (
		sw         *gtk.ScrolledWindow
		drive      *swDrive
		rest       *image.NRGBA
		primed     bool
		still      int
		f1, f2, f3 frameWait
	)
	settle := 5 // polls of 20 ms at the end before the pull
	if e.glow {
		settle = 15 // the chat's rows are laid out
	}
	// turn is one more wheel tick past e's end (nothing for a finger pull,
	// which GTK holds by itself).
	turn := func() {
		if e.wheel && drive != nil {
			drive.scroll(e.dx/math.Max(math.Abs(e.dx), 1), e.dy/math.Max(math.Abs(e.dy), 1))
		}
	}
	shot := func() *image.NRGBA {
		img, err := paintedImage(sw, filepath.Join(tmp, "edge.png"))
		if err != nil {
			failf("%s: %v", e.name, err)
			return image.NewNRGBA(image.Rect(0, 0, 1, 1))
		}
		return img
	}
	return []uiStep{
		{e.name + ": at the end", func(u *ui) bool {
			if sw = e.find(u); sw == nil || !sw.Mapped() || sw.Width() == 0 {
				return false
			}
			if e.ready != nil && !e.ready(u) {
				still = 0
				return false
			}
			if !primed {
				primed = true
				e.prime(sw)
				return false
			}
			if !e.atEnd(sw) {
				still = 0
				return false
			}
			if still++; still < settle {
				return false
			}
			var err error
			if drive, err = driveScrolled(sw); err != nil {
				failf("%s: %v", e.name, err)
			}
			return true
		}},
		{e.name + ": frames", f1.done},
		{e.name + ": pull", func(u *ui) bool {
			rest = shot()
			if e.wheel {
				turn()
				return true
			}
			drive.begin()
			for range 6 {
				drive.move(e.dx, e.dy)
			}
			return true
		}},
		{e.name + ": frames", func(u *ui) bool { turn(); return f2.done(u) }},
		{e.name + ": nothing of the theme's", func(u *ui) bool {
			now := shot()
			turn()
			if shots != "" {
				saveWidgetPNG(sw, sw.Width(), sw.Height(), filepath.Join(shots, fmt.Sprintf("overshoot-%s-%s.png", theme, e.name)))
			}
			if n := newProbePixels(rest, now); n > 0 {
				failf("%s (%s): the pull painted %d px of the theme's overshoot", e.name, theme, n)
			}
			tint := e.edgeTint(rest, now)
			switch {
			case !e.glow && math.Abs(tint) > 0.5:
				failf("%s (%s): the pulled edge changed by %.1f, want nothing painted", e.name, theme, tint)
			case e.glow && theme == "dark" && (tint < 3 || tint > 30):
				failf("%s (dark): the pulled edge changed by %.1f, want the soft light glow (+3…30)", e.name, tint)
			case e.glow && theme != "dark" && (tint > -3 || tint < -30):
				failf("%s (light): the pulled edge changed by %.1f, want the soft dark glow (-3…-30)", e.name, tint)
			}
			sw.AddCSSClass(scrollControlClass)
			return true
		}},
		// The pictures are of the last painted frame, and a style change of
		// the overshoot alone repaints nothing: ask for the next frame.
		{e.name + ": the control rule shows the end past its limit", func(u *ui) bool {
			now, err := paintedImage(sw, filepath.Join(tmp, "edge.png"))
			sw.QueueDraw()
			turn()
			return err == nil && newProbePixels(rest, now) >= 50
		}},
		{e.name + ": let go", func(u *ui) bool {
			if !e.wheel {
				drive.end()
			}
			e.drop(sw)
			return true
		}},
		{e.name + ": back at the end", func(u *ui) bool {
			now, err := paintedImage(sw, filepath.Join(tmp, "edge.png"))
			sw.QueueDraw()
			if err != nil || newProbePixels(rest, now) > 0 {
				return false
			}
			sw.RemoveCSSClass(scrollControlClass)
			return true
		}},
		{e.name + ": frames", f3.done},
	}
}

// Pulling a list past an end with two fingers, or turning the wheel there,
// paints nothing of the theme's (GTK's default: a dark arc and a grey
// glow) and nothing else, at every end of the chat list, the composer, a
// dialog's list and a popover's list, and at the sides of a strip that only
// tracks its width. The message list shows its own soft glow, the same at
// both ends. In both themes.
func TestOvershootPaintsNoThemeGlow(t *testing.T) {
	shots := os.Getenv("W4L_SHOTS_DIR")
	chat := fake.M5GroupID
	chatList := func(u *ui) *gtk.ScrolledWindow {
		return findScrolled(u.sidebar.Root, func(sw *gtk.ScrolledWindow) bool { return sw.HasCSSClass("chat-list-scroll") })
	}
	messages := func(u *ui) *gtk.ScrolledWindow { return u.chatView.scroll }
	// The start of the chat: with older messages still to load, a page
	// coming in while the top is held would end the pull.
	wholeChat := func(u *ui) bool {
		k := u.chatView.ctl
		if k.hasMore {
			k.loadOlder()
			return false
		}
		return !k.loadingOlder
	}
	chips := func(u *ui) *gtk.ScrolledWindow { return u.sidebar.filters.viewport }
	composer := func(u *ui) *gtk.ScrolledWindow { return u.chatView.input.scroll }
	shareList := func(u *ui) *gtk.ScrolledWindow {
		d := contactShareStateOf(u.c.host()).dialog
		if d == nil || d.stack.VisibleChildName() != "list" {
			return nil
		}
		sw, _ := gtk.BaseWidget(d.list).Parent().(*gtk.ScrolledWindow)
		return sw
	}
	newChatList := func(u *ui) *gtk.ScrolledWindow {
		return findScrolled(u.sidebar.newChat.Popover(), func(sw *gtk.ScrolledWindow) bool {
			return sw.VAdjustment().Upper() > sw.VAdjustment().PageSize()
		})
	}
	// Both ends of the lists in the dark theme; in the light one (the rule
	// is the same, only the message list's glow differs) one end of each
	// kind.
	type edges struct{ main, dialog, popover []scrollEdge }
	themes := map[string]edges{
		"dark": {
			main: []scrollEdge{
				{name: "chat-list-top", dy: -40, find: chatList},
				{name: "chat-list-bottom", dy: 40, find: chatList},
				{name: "chat-list-top-wheel", dy: -1, wheel: true, find: chatList},
				{name: "messages-bottom", dy: 40, glow: true, find: messages},
				{name: "messages-top", dy: -40, glow: true, find: messages, ready: wholeChat},
				{name: "folder-chips-left", dx: -40, find: chips},
				{name: "folder-chips-right", dx: 40, find: chips},
				{name: "composer-bottom", dy: 40, find: composer},
			},
			dialog: []scrollEdge{
				{name: "share-contact-top", dy: -40, find: shareList},
				{name: "share-contact-bottom", dy: 40, find: shareList},
			},
			popover: []scrollEdge{{name: "new-chat-bottom", dy: 40, find: newChatList}},
		},
		"light": {
			main: []scrollEdge{
				{name: "chat-list-top", dy: -40, find: chatList},
				{name: "messages-bottom", dy: 40, glow: true, find: messages},
				{name: "messages-top", dy: -40, glow: true, find: messages, ready: wholeChat},
				{name: "folder-chips-right", dx: 40, find: chips},
			},
			dialog: []scrollEdge{{name: "share-contact-bottom", dy: 40, find: shareList}},
		},
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			t.Setenv("W4L_TEST_WINDOW", "1000x640") // lists longer than their views, whatever the compositor's tile
			testUI(t)
			useScrollProbe(t)
			tmp := t.TempDir()
			all := steps(stepLoaded, stepOpen(chat),
				uiStep{"a long draft", func(u *ui) bool {
					u.chatView.input.buf.SetText("a line of the draft\n\n\n\n\n\n\n\n\n\n\nend")
					return true
				}})
			for _, e := range themes[theme].main {
				all = append(all, overshootSteps(e, theme, tmp, shots)...)
			}
			all = append(all, uiStep{"open share contact", func(u *ui) bool {
				openContactShareDialog(u.c.host(), model.Chat{ID: chat, Kind: model.ChatGroup})
				return true
			}})
			for _, e := range themes[theme].dialog {
				all = append(all, overshootSteps(e, theme, tmp, shots)...)
			}
			all = append(all, uiStep{"open new chat", func(u *ui) bool {
				contactShareStateOf(u.c.host()).dialog.close()
				pop := u.sidebar.newChat.Popover()
				pop.SetAutohide(false) // no input serial for a grab
				u.sidebar.newChat.Popup()
				return true
			}})
			for _, e := range themes[theme].popover {
				all = append(all, overshootSteps(e, theme, tmp, shots)...)
			}
			all = append(all, uiStep{"close", func(u *ui) bool { u.sidebar.newChat.Popdown(); return true }})
			runUISteps(t, newM5(t), Options{Theme: theme}, all...)
		})
	}
}
