// GTK display tests of the Status list at a UI scale (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"math"
	"path/filepath"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// statusRowShape is one sender row of the Status list: the ring box and
// what lies over it (the avatar, and the preview of the newest update when
// it has a picture or a coloured text status), as centre and side in px of
// the window.
type statusRowShape struct {
	ring   [3]float64   // centre x, centre y, side
	over   [][3]float64 // avatar first
	nameX  float64      // left edge of the sender's name
	square bool         // every box is as wide as it is high
}

func boxShape(w, target gtk.Widgetter) ([3]float64, bool) {
	b, ok := gtk.BaseWidget(w).ComputeBounds(target)
	if !ok {
		return [3]float64{}, false
	}
	return [3]float64{float64(b.X() + b.Width()/2), float64(b.Y() + b.Height()/2), float64(b.Width())},
		b.Width() == b.Height()
}

// statusRowShapes reads the sender rows of tab; why is what is missing
// when they are not laid out yet.
func statusRowShapes(u *ui, tab *statusTab) (rows []statusRowShape, why string) {
	for i, ring := range tab.rings {
		var s statusRowShape
		if !ring.Mapped() {
			return nil, fmt.Sprintf("ring %d not mapped", i)
		}
		s.ring, s.square = boxShape(ring, u.surface)
		layer, isOverlay := ring.FirstChild().(*gtk.Overlay)
		if !isOverlay {
			return nil, fmt.Sprintf("ring %d holds a %T", i, ring.FirstChild())
		}
		canvas := layer.Child()
		for c := gtk.BaseWidget(layer).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			w := gtk.BaseWidget(c)
			if !w.Mapped() {
				continue
			}
			shape, square := boxShape(w, u.surface)
			if sameObject(w, canvas) {
				// The drawn ring fills the ring box.
				if shape != s.ring {
					return nil, fmt.Sprintf("ring %d: drawing %v in box %v", i, shape, s.ring)
				}
				continue
			}
			s.over = append(s.over, shape)
			s.square = s.square && square
		}
		// The name is the first label of the box beside the ring.
		text := gtk.BaseWidget(ring).NextSibling()
		if text == nil {
			return nil, fmt.Sprintf("ring %d has no text beside it", i)
		}
		name, ok := boxShape(gtk.BaseWidget(text).FirstChild(), u.surface)
		if !ok && name[2] == 0 {
			return nil, fmt.Sprintf("ring %d: name not laid out", i)
		}
		s.nameX = name[0] - name[2]/2
		rows = append(rows, s)
	}
	if len(rows) < 2 {
		return nil, fmt.Sprintf("%d sender rows", len(rows))
	}
	return rows, ""
}

// myStatusAvatarBox is the avatar box of the "My status" row (nil when
// there is none): the overlay that starts the first status row.
func myStatusAvatarBox(tab *statusTab) gtk.Widgetter {
	var found gtk.Widgetter
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		if found != nil {
			return
		}
		if w.HasCSSClass("status-row") {
			if ov, ok := w.FirstChild().(*gtk.Overlay); ok {
				found = ov
			}
			return
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	walk(gtk.BaseWidget(tab.root))
	return found
}

// TestStatusRingFollowsUIScale: at every font size the Status list's ring
// box, the avatar in it and the preview over the avatar have the scaled
// 48 px and 40 px sides and one centre, the ring's inner edge clears the
// avatar, and the name starts 12 px right of the ring box. The painted row
// shows the ring in its own colour all the way round. (The ring box stayed
// 48 px: at 150% the 60 px avatar covered the ring and reached 6 px
// towards the name, and a photo preview stayed 40 px inside it.)
func TestStatusRingFollowsUIScale(t *testing.T) {
	dir := shotsDirOrTemp(t)
	for _, percent := range model.FontScales {
		sc := chatScene{"m5", "", 1280, 800, percent, true}
		t.Run(sc.String(), func(t *testing.T) {
			name := "status-" + sc.String()
			var rows []statusRowShape
			var mine [3]float64
			var ringRGB [3]float64
			var why string
			t.Cleanup(func() {
				if t.Failed() && why != "" {
					t.Log("status rows: " + why)
				}
			})
			runChatScene(t, sc, steps(
				stepTab(statusTabID),
				uiStep{"status rows", func(u *ui) bool {
					tab := statusTabIn(u)
					if tab == nil {
						why = "no status tab"
						return false
					}
					rows, why = statusRowShapes(u, tab)
					return why == ""
				}},
				stepSettled(10),
				uiStep{"measure", func(u *ui) bool {
					tab := statusTabIn(u)
					if rows, why = statusRowShapes(u, tab); why != "" {
						failf("status rows not laid out: %s", why)
						return true
					}
					// The "My status" row's avatar box is as large as a ring box.
					box := myStatusAvatarBox(tab)
					if box == nil {
						failf("no My status row")
						return true
					}
					mine, _ = boxShape(box, u.surface)
					c := tab.rings[0].Color()
					ringRGB = [3]float64{float64(c.Red()), float64(c.Green()), float64(c.Blue())}
					return true
				}},
				stepShot(dir, name),
			)...)
			ringSide, thumbSide := float64(statusRingSide(percent)), float64(statusThumbSide(percent))
			previews := 0
			for i, r := range rows {
				if !r.square || r.ring[2] != ringSide || len(r.over) == 0 {
					t.Fatalf("row %d: ring box %v (square %v), want side %v, %d boxes over it", i, r.ring, r.square, ringSide, len(r.over))
				}
				for j, o := range r.over {
					if o[2] != thumbSide || math.Abs(o[0]-r.ring[0]) > 0.5 || math.Abs(o[1]-r.ring[1]) > 0.5 {
						t.Errorf("row %d: box %d over the ring is %v, want side %v centred on %v", i, j, o, thumbSide, r.ring)
					}
				}
				previews += len(r.over) - 1
				line, radius := statusRingStroke(int(ringSide), int(ringSide))
				if inner := radius - line/2; inner < thumbSide/2 {
					t.Errorf("row %d: ring's inner edge at %.2f px, inside the %v px avatar", i, inner, thumbSide)
				}
				// (16 px: the gap every sidebar tab's rows share.)
				if gap := r.nameX - (r.ring[0] + ringSide/2); gap != 16 {
					t.Errorf("row %d: name starts %v px right of the ring box, want 16", i, gap)
				}
			}
			if previews == 0 {
				t.Error("no status preview over an avatar in the fixture")
			}
			if mine[2] != ringSide {
				t.Errorf("My status avatar box %v px, want %v", mine[2], ringSide)
			}
			// Painted: the first row's ring shows in its colour at the
			// stroke's radius (the stroke is at least 1.5 px wide; a
			// multi-part ring has small gaps).
			img, err := readPNG(filepath.Join(dir, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			_, radius := statusRingStroke(int(ringSide), int(ringSide))
			seen, total := 0, 0
			for a := 0.0; a < 2*math.Pi; a += math.Pi / 12 {
				x := int(math.Floor(rows[0].ring[0] + radius*math.Cos(a)))
				y := int(math.Floor(rows[0].ring[1] + radius*math.Sin(a)))
				r, g, b, _ := img.At(x, y).RGBA()
				d := math.Abs(float64(r)/65535-ringRGB[0]) + math.Abs(float64(g)/65535-ringRGB[1]) + math.Abs(float64(b)/65535-ringRGB[2])
				total++
				if d < 0.35 {
					seen++
				}
			}
			if seen < total*3/4 {
				t.Errorf("the ring's colour shows at %d of %d points of its circle", seen, total)
			}
		})
	}
}

// statusRingStroke: the 2 px ring of the 48 px box in proportion, its outer
// edge half a (scaled) pixel inside the box.
func TestStatusRingStroke(t *testing.T) {
	for _, c := range []struct {
		w, h         int
		line, radius float64
	}{
		{48, 48, 2, 22.5},  // 100%: as before
		{72, 72, 3, 33.75}, // 150%
		{38, 38, 2 * 38.0 / 48, 19 - 0.75*2*38.0/48},
		{72, 48, 2, 22.5}, // the smaller side counts
		{0, 0, 0, 0},
	} {
		line, radius := statusRingStroke(c.w, c.h)
		if math.Abs(line-c.line) > 1e-9 || math.Abs(radius-c.radius) > 1e-9 {
			t.Errorf("statusRingStroke(%d, %d) = %v, %v; want %v, %v", c.w, c.h, line, radius, c.line, c.radius)
		}
	}
	for _, p := range model.FontScales {
		ring, thumb := statusRingSide(p), statusThumbSide(p)
		line, radius := statusRingStroke(ring, ring)
		if outer := radius + line/2; outer > float64(ring)/2 {
			t.Errorf("%d%%: ring's outer edge %.2f outside its %d px box", p, outer, ring)
		}
		if inner := radius - line/2; inner < float64(thumb)/2 {
			t.Errorf("%d%%: ring's inner edge %.2f inside the %d px avatar", p, inner, thumb)
		}
		if p == 100 && (ring != statusRingSize || thumb != statusAvatarSize) {
			t.Errorf("100%%: ring %d, avatar %d", ring, thumb)
		}
	}
}
