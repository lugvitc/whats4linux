// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"image/color"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/voip"
)

// twoVoiceSources gives the recording source menu two sources for the
// test, the first of them the one in use, whatever the machine has (a
// desktop lists a dozen, a build server none).
func twoVoiceSources(t *testing.T) {
	was := listVoiceSources
	listVoiceSources = func() (voip.AudioDevices, error) {
		return voip.AudioDevices{Inputs: []voip.AudioDevice{{ID: "", Name: "Built-in microphone"}, {ID: "usb", Name: "USB headset"}}}, nil
	}
	t.Cleanup(func() { listVoiceSources = was })
}

// The recording bar showed "Default microph…" with 72 px of empty bar
// beside it: the source name was capped at 13 characters. The name uses
// the room the bar has and is cut only when the bar is too narrow.
func TestRecordingSourceNameUsesRoom(t *testing.T) {
	bad := &popProblems{}
	defer bad.report(t)
	var bar *gtk.Box
	var frame *gtk.ScrolledWindow
	// shown waits for the bar at width and then reports whether the name
	// is cut short.
	shown := func(name string, width int, wantCut bool) []uiStep {
		return []uiStep{
			{name + ": width", func(u *ui) bool { frame.SetSizeRequest(width, -1); return true }},
			{name + ": laid out", func(u *ui) bool {
				l := u.chatView.input.micPickerLabel
				if !l.Mapped() || bar.Width() != width || l.Width() == 0 {
					return false
				}
				_, natural, _, _ := l.Measure(gtk.OrientationHorizontal, -1)
				cut := l.Layout().IsEllipsized()
				if cut != wantCut {
					bad.addf("%s: name %q cut=%v in a %d px bar (label %d px, needs %d), want cut=%v",
						name, l.Text(), cut, width, l.Width(), natural, wantCut)
				}
				return true
			}},
		}
	}
	// The theme does not matter here: see TestRecordingSourceFollowsTheme.
	runUISteps(t, newM5(t), Options{Theme: "light"}, steps(
		stepLoaded,
		stepOpenSlow(fake.M5GroupID),
		uiStep{"a recording bar", func(u *ui) bool {
			// The source button, room to spare and one more control, as
			// startRecording lays them out.
			spacer := gtk.NewBox(gtk.OrientationHorizontal, 0)
			spacer.SetHExpand(true)
			other := gtk.NewBox(gtk.OrientationHorizontal, 0)
			other.SetSizeRequest(40, 40)
			bar = gtk.NewBox(gtk.OrientationHorizontal, 4)
			bar.AddCSSClass("voice-recording-bar")
			bar.Append(u.chatView.input.micPicker)
			bar.Append(spacer)
			bar.Append(other)
			// A frame that gives the bar the width asked for, whatever
			// the bar would like.
			frame = gtk.NewScrolledWindow()
			frame.SetPolicy(gtk.PolicyExternal, gtk.PolicyNever)
			frame.SetChild(bar)
			frame.SetHAlign(gtk.AlignCenter)
			frame.SetVAlign(gtk.AlignCenter)
			u.surface.AddOverlay(frame)
			return true
		}},
		shown("default name, room to spare", 400, false),
		uiStep{"a long device name", func(u *ui) bool {
			u.chatView.input.micPickerLabel.SetText("HDA Intel PCH, ALC897 Analog (front microphone)")
			return true
		}},
		shown("long name, room to spare", 600, false),
		shown("long name, narrow bar", 180, true),
		uiStep{"default name again", func(u *ui) bool {
			u.chatView.input.micPickerLabel.SetText("Default microphone")
			frame.SetSizeRequest(400, -1)
			return true
		}},
		uiStep{"bar removed", func(u *ui) bool {
			bar.Remove(u.chatView.input.micPicker)
			u.surface.RemoveOverlay(frame)
			return true
		}},
	)...)
}

// The rows of the recording source menu were 34 px high with 16 px
// icons, 10 px inside the sheet; a row of every other menu is 42 px high
// with a 20 px icon, 6 px inside the sheet. They are rows of the app's
// menus now: measured here against the attach menu beside it.
func TestRecordingSourceRowsAreMenuRows(t *testing.T) {
	bad := &popProblems{}
	defer bad.report(t)
	// sheetEdge is how far the first row of a menu starts inside the
	// menu's sheet.
	sheetEdge := func(p *gtk.Popover) int {
		rows := menuRows(p)
		if len(rows) == 0 {
			return -1
		}
		r, _ := popBoundsIn(rows[0], popContents(p))
		return r.Min.X
	}
	twoVoiceSources(t)
	var want menuMetrics
	var wantEdge int
	var bar *gtk.Box
	var menu *gtk.Popover
	var since time.Time
	runUISteps(t, newM5(t), Options{Theme: "light"}, steps(
		stepLoaded,
		stepOpenSlow(fake.M5GroupID),
		popProbe(t, "recording-rows-attach", func(u *ui) *gtk.Popover {
			u.chatView.input.attach.Popup()
			return u.chatView.input.attach.Popover()
		}, func(u *ui, p *gtk.Popover) { want, wantEdge = readMenuMetrics(p), sheetEdge(p) }),
		uiStep{"a recording bar", func(u *ui) bool {
			if len(want.heights) == 0 || len(want.icons) == 0 || len(want.insets) == 0 || len(want.fonts) == 0 {
				return failNow("the attach menu has no rows to compare with: %+v", want)
			}
			bar = gtk.NewBox(gtk.OrientationHorizontal, 8)
			bar.AddCSSClass("voice-recording-bar")
			bar.SetHAlign(gtk.AlignCenter)
			bar.SetVAlign(gtk.AlignCenter)
			bar.Append(u.chatView.input.micPicker)
			u.surface.AddOverlay(bar)
			return true
		}},
		uiStep{"bar shown", func(u *ui) bool { p := u.chatView.input.micPicker; return p.Mapped() && p.Width() > 0 }},
		uiStep{"source menu: open", func(u *ui) bool {
			u.chatView.input.micPicker.Popup()
			menu = u.chatView.input.micPicker.Popover()
			since = time.Now()
			return true
		}},
		uiStep{"source menu: two sources", func(u *ui) bool {
			if !menu.Mapped() || len(menuRows(menu)) < 2 {
				return time.Since(since) > 5*time.Second && failNow("the recording source menu did not list its sources: %s", popState(menu))
			}
			since = time.Now()
			return true
		}},
		uiStep{"source menu: rows", func(u *ui) bool {
			if time.Since(since) < 500*time.Millisecond { // the menu has slid in
				return false
			}
			if _, err := popRender(menu, t.TempDir()); err != nil {
				return false
			}
			m, edge := readMenuMetrics(menu), sheetEdge(menu)
			if len(m.heights) < 2 || len(m.steps) < 1 {
				bad.addf("recording source menu: %d rows", len(m.heights))
				return true
			}
			if !allEqual(m.heights, want.heights[0]) || !allEqual(m.steps, want.heights[0]) {
				bad.addf("recording source rows %v high, %v apart, want %d as in the attach menu", m.heights, m.steps, want.heights[0])
			}
			if !allEqual(m.icons, want.icons[0]) {
				bad.addf("recording source icons %v, want %d as in the attach menu", m.icons, want.icons[0])
			}
			if !allEqual(m.insets, want.insets[0]) {
				bad.addf("recording source rows: content starts %v px into the row, want %d as in the attach menu", m.insets, want.insets[0])
			}
			if !allEqual(m.fonts, want.fonts[0]) {
				bad.addf("recording source rows: label font sizes %v (Pango units), want %d as in the attach menu", m.fonts, want.fonts[0])
			}
			if edge != wantEdge {
				bad.addf("recording source rows start %d px inside the sheet, want %d as in the attach menu", edge, wantEdge)
			}
			return true
		}},
		uiStep{"source menu: picture", func(u *ui) bool {
			if !popSave(t, &u.window.Window, menu, "recording-source-rows") {
				return false
			}
			menu.Popdown()
			return true
		}},
		uiStep{"source menu: closed", func(u *ui) bool { return !menu.IsVisible() }},
		uiStep{"bar removed", func(u *ui) bool {
			bar.Remove(u.chatView.input.micPicker)
			u.surface.RemoveOverlay(bar)
			return true
		}},
	)...)
}

// The recording source button and its menu were dark in the light theme
// too. They have the sheet, text and hover colours of the app's other
// menus, and their texts and icons are readable.
func TestRecordingSourceFollowsTheme(t *testing.T) {
	for _, look := range popLooks {
		t.Run(look.theme, func(t *testing.T) {
			twoVoiceSources(t)
			bad := &popProblems{}
			defer bad.report(t)
			var bar *gtk.Box
			dir := t.TempDir()
			// readable checks w's text colour on what is painted at the
			// top of the row or button around it.
			readable := func(what string, w gtk.Widgetter, bg color.NRGBA, want float64) {
				if w == nil {
					bad.addf("no %s", what)
					return
				}
				fg := gdkNRGBA(gtk.BaseWidget(w).Color())
				k := sbContrast(fg, bg)
				t.Logf("%s: %s on %s = %.1f:1", what, sbHex(fg), sbHex(bg), k)
				if k < want {
					bad.addf("%s: %s on %s is %.1f:1, want %.1f:1", what, sbHex(fg), sbHex(bg), k, want)
				}
			}
			runUISteps(t, newM5(t), Options{Theme: look.theme}, steps(
				stepLoaded,
				stepOpenSlow(fake.M5GroupID),
				uiStep{"a bar", func(u *ui) bool {
					bar = gtk.NewBox(gtk.OrientationHorizontal, 4)
					bar.AddCSSClass("voice-recording-bar")
					bar.SetHAlign(gtk.AlignCenter)
					bar.SetVAlign(gtk.AlignCenter)
					bar.Append(u.chatView.input.micPicker)
					u.surface.AddOverlay(bar)
					return true
				}},
				uiStep{"button", func(u *ui) bool {
					b := gtk.BaseWidget(findCSS(u.chatView.input.micPicker, "button"))
					img, err := paintedNRGBA(b, dir)
					if err != nil || b.Width() < 20 {
						return false
					}
					bg := img.at(b.Width()/2, 3)
					if !popNear(bg, look.sheet, 3) {
						bad.addf("source button painted %s, want %s", sbHex(bg), sbHex(look.sheet))
					}
					readable("source button", u.chatView.input.micPickerLabel, bg, 4.5)
					return true
				}},
				popProbe(t, "voice-source-"+look.theme, func(u *ui) *gtk.Popover {
					u.chatView.input.micPicker.Popup()
					return u.chatView.input.micPicker.Popover()
				}, func(u *ui, p *gtk.Popover) {
					f, err := readPopFrame(p, dir)
					if err != nil {
						bad.addf("%v", err)
						return
					}
					if !popNear(f.edge, look.border, 3) {
						bad.addf("menu border %s, want %s", sbHex(f.edge), sbHex(look.border))
					}
					rows := 0
					for _, name := range []string{"Built-in microphone", "USB headset"} {
						label := sbLabel(p, name)
						if label == nil {
							bad.addf("no row %q", name)
							continue
						}
						rows++
						row := label.Parent().(*gtk.Box).Parent()
						r, ok := popBoundsIn(row, p)
						if !ok {
							bad.addf("%s: no bounds", name)
							continue
						}
						bg := f.img.NRGBAAt((r.Min.X+r.Max.X)/2, r.Min.Y+4)
						active := gtk.BaseWidget(row).HasCSSClass("active")
						if !active && !popNear(bg, look.sheet, 3) {
							bad.addf("%s painted on %s, want the sheet %s", name, sbHex(bg), sbHex(look.sheet))
						}
						readable(name, label, bg, 4.5)
						readable(name+": icon", sbFirst(row, sbWithClass("voice-source-icon")), bg, 3)
						if active {
							readable(name+": check mark", sbFirst(row, sbWithClass("voice-source-check")), bg, 3)
						}
					}
					if rows != 2 {
						bad.addf("%d rows, want 2", rows)
					}
				}),
			)...)
		})
	}
}
