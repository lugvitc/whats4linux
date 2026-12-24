// GTK display tests of the scroll bar of the lists beside the pane divider
// (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// sidebarScrolled is the scrolled list the sidebar shows now (not one in a
// popover), once it is laid out and longer than its view.
func sidebarScrolled(u *ui) (*gtk.ScrolledWindow, *gtk.Scrollbar, *gtk.Widget) {
	var walk func(w gtk.Widgetter) *gtk.ScrolledWindow
	walk = func(w gtk.Widgetter) *gtk.ScrolledWindow {
		bw := gtk.BaseWidget(w)
		if _, pop := bw.Cast().(*gtk.Popover); pop || !bw.Mapped() {
			return nil
		}
		if sw, ok := bw.Cast().(*gtk.ScrolledWindow); ok {
			if _, v := sw.Policy(); v != gtk.PolicyNever && sw.VAdjustment().Upper() > sw.VAdjustment().PageSize() {
				return sw
			}
		}
		for c := bw.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			if sw := walk(c); sw != nil {
				return sw
			}
		}
		return nil
	}
	sw := walk(u.sidebar.Root)
	if sw == nil {
		return nil, nil, nil
	}
	bar, _ := sw.VScrollbar().(*gtk.Scrollbar)
	if bar == nil || !bar.Mapped() {
		return nil, nil, nil
	}
	slider := sliderOf(bar)
	if slider == nil || slider.Width() == 0 || slider.Height() == 0 {
		return nil, nil, nil
	}
	return sw, bar, slider
}

// firstRow is the first list row under w (nil: the list is not made of
// rows).
func firstRow(w gtk.Widgetter) *gtk.Widget {
	bw := gtk.BaseWidget(w)
	if !bw.Mapped() {
		return nil
	}
	if bw.CSSName() == "row" {
		return bw
	}
	for c := bw.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if r := firstRow(c); r != nil {
			return r
		}
	}
	return nil
}

// The pane divider takes the pointer within 6 px of itself, which is where
// the scroll bar of a sidebar list would be. On every list beside the
// divider (the five tabs, the archive, search results, a community's home)
// the whole painted thumb can be grabbed: at each of its columns the
// pointer is on the thumb, not on the divider. The thumb stays in the
// gutter beside the rows' highlight, at rest and within the pointer's
// reach, at 80%, 100% and 150%, left to right and right to left.
func TestSidebarScrollbarClearOfDivider(t *testing.T) {
	type list struct {
		name string
		open func(u *ui, done func())
	}
	tab := func(id string) func(u *ui, done func()) {
		return func(u *ui, done func()) {
			u.sidebar.search.SetText("")
			u.sidebar.ShowArchived(false)
			u.sidebar.ShowTab(id)
			done()
		}
	}
	lists := []list{
		{"chats", tab(tabChats)},
		{"archive", func(u *ui, done func()) { u.sidebar.ShowArchived(true); done() }},
		{"search results", func(u *ui, done func()) {
			u.sidebar.ShowArchived(false)
			u.sidebar.search.SetText("a")
			done()
		}},
		{"calls", tab(callsTabID)},
		{"status", tab(statusTabID)},
		{"channels", tab(channelsTabID)},
		{"communities", tab(communitiesTabID)},
		{"community home", func(u *ui, done func()) {
			extensions.shots["m5-community-home"](u.c.Host(), func(err error) {
				if err != nil {
					failf("community home: %v", err)
				}
				done()
			})
		}},
	}
	// check reports the thumb's columns the pointer cannot grab and how far
	// the thumb reaches into the rows.
	check := func(u *ui, where string, percent int, dir gtk.TextDirection) {
		sw, bar, slider := sidebarScrolled(u)
		if sw == nil {
			failf("%s: the list is gone", where)
			return
		}
		thumb, ok := contentRect(slider, u.window)
		if !ok {
			failf("%s: the thumb has no place in the window", where)
			return
		}
		// Each column at its two edges and in the middle: the divider's
		// reach ends on the edge of a pixel, and a pointer that moves in
		// whole pixels is on a pixel's near edge.
		y := float64(thumb.Min.Y + thumb.Dy()/2)
		var lost []string
		for x := thumb.Min.X; x < thumb.Max.X; x++ {
			for _, part := range []float64{0, 0.5, 255.0 / 256} {
				if name, _ := pickedAtPoint(&u.window.Window, float64(x)+part, y, bar); name != "slider" {
					lost = append(lost, fmt.Sprintf("%.2f: %s", float64(x)+part, name))
				}
			}
		}
		if len(lost) > 0 {
			failf("%s: of the thumb's columns %d..%d the pointer cannot grab %v", where, thumb.Min.X, thumb.Max.X-1, lost)
		}
		if row := firstRow(sw.Child()); row != nil {
			if b, ok := row.ComputeBounds(u.window); ok {
				rows := image.Rect(int(b.X()), thumb.Min.Y, int(b.X()+b.Width()), thumb.Max.Y)
				allowed := 0
				if percent < 100 {
					allowed++ // the gutter shrinks with the scale, the divider's reach does not
				}
				if dir == gtk.TextDirRTL {
					allowed++ // the divider's reach is a pixel longer on that side
				}
				// Rows as wide as the list have no gutter to keep to: the
				// thumb lies over them as in any other list.
				if over := rows.Intersect(thumb).Dx(); over > allowed && !thumb.In(rows) {
					failf("%s: the thumb (columns %d..%d) lies %d px over the rows' highlight (columns %d..%d)", where, thumb.Min.X, thumb.Max.X-1, over, rows.Min.X, rows.Max.X-1)
				}
			}
		}
	}
	for _, dir := range []gtk.TextDirection{gtk.TextDirLTR, gtk.TextDirRTL} {
		name := map[gtk.TextDirection]string{gtk.TextDirLTR: "ltr", gtk.TextDirRTL: "rtl"}[dir]
		t.Run(name, func(t *testing.T) {
			t.Setenv("W4L_TEST_WINDOW", "1000x240") // short: every list is longer than its view
			testUI(t)
			prev := gtk.WidgetGetDefaultDirection()
			gtk.WidgetSetDefaultDirection(dir)
			t.Cleanup(func() { gtk.WidgetSetDefaultDirection(prev) })
			all := []uiStep{stepLoaded}
			for _, percent := range []int{100, 80, 150} {
				var f0 frameWait
				all = append(all,
					uiStep{fmt.Sprintf("scale %d%%", percent), func(u *ui) bool { applyFontScale(u.c.host(), percent); return true }},
					uiStep{"frames", f0.done})
				for _, l := range lists {
					where := fmt.Sprintf("%s, %d%%, %s", l.name, percent, name)
					var (
						opened bool
						still  int
						f1, f2 frameWait
						bar    *gtk.Scrollbar
						at     image.Rectangle
					)
					all = append(all,
						uiStep{where + ": open", func(u *ui) bool { l.open(u, func() { opened = true }); return true }},
						uiStep{where + ": the list is longer than its view", func(u *ui) bool {
							_, b, slider := sidebarScrolled(u)
							// While a page slides in, the list under it still shows too.
							if !opened || b == nil || u.sidebar.drawer.TransitionRunning() {
								still = 0
								return false
							}
							// The page may still slide in: wait until the thumb stays put.
							now, _ := contentRect(slider, u.window)
							if now != at {
								at, still = now, 0
								return false
							}
							still++
							return still > 6
						}},
						uiStep{where + ": frames", f1.done},
						uiStep{where + ": at rest", func(u *ui) bool {
							check(u, where+", at rest", percent, dir)
							_, bar, _ = sidebarScrolled(u)
							if bar != nil {
								bar.AddCSSClass("hovering") // as GTK does with the pointer within 5 px
							}
							return true
						}},
						uiStep{where + ": frames", f2.done},
						uiStep{where + ": within reach", func(u *ui) bool {
							check(u, where+", within the pointer's reach", percent, dir)
							if bar != nil {
								bar.RemoveCSSClass("hovering")
							}
							return true
						}})
				}
			}
			runUISteps(t, newM5(t), Options{Theme: "dark"}, all...)
		})
	}
}
