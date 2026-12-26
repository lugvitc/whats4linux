// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The popovers of message search (dates, people) and of the poll dialog
// (emoji, end date, end time) had GTK's stock frame: a grey #2d2d2d box
// with a 1 px black border, 9 px corners and an arrow, and inside it a
// stock calendar. These tests open the real popovers and read what they
// paint.

// popLook is the app's popover sheet in one theme.
type popLook struct {
	theme         string
	sheet, border color.NRGBA // contents background and border
	tray          color.NRGBA // the emoji tray's own surface
	accent        color.NRGBA
}

var popLooks = []popLook{
	{"dark", popHex("#242525"), popHex("#333535"), popHex("#242626"), popHex(themeAccent("dark"))},
	{"light", popHex("#ffffff"), popHex("#e5e7e7"), popHex("#ffffff"), popHex(themeAccent("light"))},
}

// popFrame is what a popover's frame paints.
type popFrame struct {
	arrow  bool
	bg     color.NRGBA // main colour inside the contents box
	edge   color.NRGBA // the left border, half way down
	corner color.NRGBA // 3 px inside the top left corner
	img    *image.NRGBA
	box    image.Rectangle // the contents box in img
}

func readPopFrame(p *gtk.Popover, dir string) (popFrame, error) {
	img, err := popRender(p, dir)
	if err != nil {
		return popFrame{}, err
	}
	box, _ := popBoundsIn(popContents(p), p)
	return popFrame{
		arrow:  p.HasArrow(),
		bg:     popMainColor(img, box.Inset(2)),
		edge:   img.NRGBAAt(box.Min.X, (box.Min.Y+box.Max.Y)/2),
		corner: img.NRGBAAt(box.Min.X+3, box.Min.Y+3),
		img:    img,
		box:    box,
	}, nil
}

// checkAppFrame fails unless f is the app's sheet: no arrow, the sheet
// colour, an opaque border in the app's colour and corners of at least
// 12 px (a 9 px corner paints the probed pixel).
func checkAppFrame(bad *popProblems, name string, f popFrame, bg, border color.NRGBA) {
	if f.arrow {
		bad.addf("%s: the popover has an arrow", name)
	}
	if !popNear(f.bg, bg, 3) {
		bad.addf("%s: background %v, want %v", name, f.bg, bg)
	}
	if !popNear(f.edge, border, 3) {
		bad.addf("%s: border %v, want %v (the stock border is translucent black)", name, f.edge, border)
	}
	if f.corner.A > 128 {
		bad.addf("%s: corner pixel %v is painted: the corner radius is the stock 9 px", name, f.corner)
	}
}

// boxColor is the main colour f paints in w's box (inset by pad).
func (f popFrame) boxColor(p *gtk.Popover, w gtk.Widgetter, pad int) color.NRGBA {
	r, _ := popBoundsIn(w, p)
	return popMainColor(f.img, r.Inset(pad))
}

// checkAppCalendar fails unless cal is in the app's palette: no frame of
// its own and the selected day on the accent colour (stock: a 1 px box
// around the calendar and Adwaita blue).
func checkAppCalendar(bad *popProblems, name string, f popFrame, p *gtk.Popover, cal *gtk.Calendar, look popLook) {
	r, _ := popBoundsIn(cal, p)
	if c := f.img.NRGBAAt(r.Min.X, (r.Min.Y+r.Max.Y)/2); !popNear(c, look.sheet, 3) {
		bad.addf("%s: the calendar paints a frame: %v at its left edge, want the sheet %v", name, c, look.sheet)
	}
	day := popWalk(cal, func(w gtk.Widgetter) bool {
		bw := gtk.BaseWidget(w)
		return bw.HasCSSClass("day-number") && bw.StateFlags()&gtk.StateFlagSelected != 0
	})
	if day == nil {
		bad.addf("%s: no selected day", name)
		return
	}
	if c := f.boxColor(p, day, 5); !popNear(c, look.accent, 3) {
		bad.addf("%s: selected day painted %v, want the accent %v", name, c, look.accent)
	}
}

// popProbe opens a popover in the running UI, waits until it is mapped
// and has painted, runs check and closes it again.
func popProbe(t *testing.T, name string, open func(u *ui) *gtk.Popover, check func(u *ui, p *gtk.Popover)) []uiStep {
	var p *gtk.Popover
	var since time.Time
	return []uiStep{
		{name + ": open", func(u *ui) bool {
			p = open(u)
			if p == nil {
				failf("%s: no popover", name)
			}
			since = time.Now()
			return true
		}},
		{name + ": mapped", func(u *ui) bool {
			if !p.Mapped() {
				return time.Since(since) > 5*time.Second && failNow("%s: not mapped: %s", name, popState(p))
			}
			return time.Since(since) > 400*time.Millisecond // entrance animations are over
		}},
		{name + ": check", func(u *ui) bool {
			// A popover between two layouts has nothing to paint: wait.
			if _, err := popRender(p, t.TempDir()); err != nil {
				return false
			}
			check(u, p)
			return true
		}},
		{name + ": picture", func(u *ui) bool {
			if !popSave(t, &u.window.Window, p, name) {
				return false
			}
			p.Popdown()
			return true
		}},
		{name + ": closed", func(u *ui) bool { return !p.IsVisible() }},
	}
}

// failNow is failf as a step result (true: the step is over).
func failNow(format string, args ...any) bool {
	failf(format, args...)
	return true
}

func TestPopoversUseAppFrame(t *testing.T) {
	for _, look := range popLooks {
		t.Run(look.theme, func(t *testing.T) { testPopoverFrames(t, look) })
	}
}

func testPopoverFrames(t *testing.T, look popLook) {
	dir := t.TempDir()
	bad := &popProblems{}
	defer bad.report(t)
	frame := func(name string, bg, border color.NRGBA) func(u *ui, p *gtk.Popover) {
		return func(_ *ui, p *gtk.Popover) {
			f, err := readPopFrame(p, dir)
			if err != nil {
				bad.addf("%s: %v", name, err)
				return
			}
			checkAppFrame(bad, name, f, bg, border)
		}
	}
	// The emoji tray brings its own surface and border: the popover
	// around it must paint none (the reported double border).
	trayEdge := popOver(color.NRGBA{255, 255, 255, 20}, look.tray)
	if look.theme == "light" {
		trayEdge = popOver(color.NRGBA{11, 20, 26, 26}, look.tray)
	}
	var d *pollDialog
	runUISteps(t, newM5(t), Options{Theme: look.theme, Width: 1280, Height: 800}, steps(
		stepLoaded,
		// A menu button holds a node named "contents" too: the sheet is
		// for the one of a popover only (the green New chat button once
		// turned into a bordered sheet).
		uiStep{"menu buttons keep their look", func(u *ui) bool {
			img, err := popRender(u.sidebar.newChat, dir)
			if err != nil {
				return false // not painted yet
			}
			if c := popMainColor(img, img.Bounds().Inset(4)); !popNear(c, look.accent, 3) {
				bad.addf("New chat button painted %v, want the accent %v", c, look.accent)
			}
			return true
		}},
		stepOpenSlow(fake.M5GroupID),
		uiStep{"search panel", func(u *ui) bool {
			return openMessageSearch(u.c.Host(), model.Chat{ID: fake.M5GroupID, Kind: model.ChatGroup}) != nil || failNow("no search panel")
		}},
		popProbe(t, look.theme+"-search-dates", func(u *ui) *gtk.Popover {
			dp := searchPanelIn(u).dates
			dp.open()
			return dp.pop
		}, func(u *ui, p *gtk.Popover) {
			frame("search dates", look.sheet, look.border)(u, p)
			f, err := readPopFrame(p, dir)
			if err != nil {
				return
			}
			dp := searchPanelIn(u).dates
			checkAppCalendar(bad, "search dates", f, p, dp.cal, look)
			// Stock buttons are grey boxes: ours are the dialog buttons
			// and two tiles, the picked end tinted with the accent.
			tile := popHex("#f0f2f5")
			if look.theme == "dark" {
				tile = popHex("#2e2f2f")
			}
			picked := popOver(color.NRGBA{look.accent.R, look.accent.G, look.accent.B, 51}, look.sheet)
			for _, c := range []struct {
				what string
				w    gtk.Widgetter
				want color.NRGBA
			}{
				{"From (picked)", dp.fromBtn, picked},
				{"Through", dp.throughBtn, tile},
				{"Clear dates", popByClass(p, "msg-search-dates-clear"), look.sheet},
				{"Done", popByClass(p, "msg-search-dates-done"), look.accent},
			} {
				if got := f.boxColor(p, c.w, 3); !popNear(got, c.want, 3) {
					bad.addf("search dates: %s painted %v, want %v", c.what, got, c.want)
				}
			}
			// The outlined button's outline can be seen on the sheet.
			if r, ok := popBoundsIn(popByClass(p, "msg-search-dates-clear"), p); ok {
				edge := popOver(f.img.NRGBAAt(r.Min.X+r.Dx()/2, r.Min.Y), look.sheet)
				if c := popContrast(edge, look.sheet); c < 3 {
					bad.addf("search dates: the outline of Clear dates %v is %.2f:1 against the sheet, want at least 3:1", edge, c)
				}
			}
		}),
		popProbe(t, look.theme+"-search-people", func(u *ui) *gtk.Popover {
			sp := searchPanelIn(u).senders
			sp.open()
			return sp.pop
		}, frame("search people", look.sheet, look.border)),
		uiStep{"poll dialog", func(u *ui) bool {
			u.c.Host().CloseSidePanel(msgSearchPanelID)
			d = pollOpenDialog(u.c.Host(), model.Chat{ID: fake.M5GroupID, Kind: model.ChatGroup})
			if d == nil {
				return failNow("no poll dialog")
			}
			d.endEnabled.SetActive(true)
			return true
		}},
		uiStep{"poll dialog shown", func(u *ui) bool { return d.endBox.Mapped() && d.endBox.Width() > 0 }},
		popProbe(t, look.theme+"-poll-emoji", func(u *ui) *gtk.Popover {
			d.questionEmoji.Emit("clicked")
			return popFind(d.questionEmoji, func(*gtk.Popover) bool { return true })
		}, frame("poll emoji", look.tray, trayEdge)),
		popProbe(t, look.theme+"-poll-date", func(u *ui) *gtk.Popover {
			return popClickPopover(d.endBox, 0)
		}, func(u *ui, p *gtk.Popover) {
			frame("poll end date", look.sheet, look.border)(u, p)
			if f, err := readPopFrame(p, dir); err == nil {
				checkAppCalendar(bad, "poll end date", f, p, d.endCalendar, look)
			}
		}),
		popProbe(t, look.theme+"-poll-time", func(u *ui) *gtk.Popover {
			return popClickPopover(d.endBox, 1)
		}, func(u *ui, p *gtk.Popover) {
			// The hour and minute lists fill the popover: their stock
			// background (#2d2d2d in the dark theme) is its main colour.
			frame("poll end time", look.sheet, look.border)(u, p)
		}),
	)...)
}

// popClickPopover clicks the n-th button under root that owns a popover
// and returns that popover.
func popClickPopover(root gtk.Widgetter, n int) *gtk.Popover {
	for c := gtk.BaseWidget(root).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		b, ok := c.(*gtk.Button)
		if !ok {
			continue
		}
		p := popFind(b, func(*gtk.Popover) bool { return true })
		if p == nil {
			continue
		}
		if n == 0 {
			b.Emit("clicked")
			return p
		}
		n--
	}
	return nil
}
