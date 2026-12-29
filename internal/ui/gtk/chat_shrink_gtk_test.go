// GTK display tests of bubble parts that get narrower with the chat (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// stepsWalkChats opens each chat of ids in turn and pages through it from
// its oldest loaded message to its newest, calling visit on every page once
// it is laid out. The walk is spread over many short steps (each has ten
// seconds).
func stepsWalkChats(ids []string, visit func(u *ui, chat string)) []uiStep {
	chat, phase, settle := -1, 0, 0
	done := false
	var began time.Time
	walk := uiStep{"walk the chats", func(u *ui) bool {
		v := u.chatView
		if done {
			return true
		}
		if began.IsZero() {
			began = time.Now()
		}
		switch phase {
		case 0: // the next chat
			if chat++; chat >= len(ids) {
				done = true
				return true
			}
			u.sidebar.Select(ids[chat])
			phase = 1
		case 1: // loaded: to its top
			if v.ChatID() == ids[chat] && v.Loaded() {
				v.adj.SetValue(v.adj.Lower())
				phase, settle = 2, 0
			}
		case 2: // a page, once it has been laid out
			if settle++; settle < 4 {
				break
			}
			settle = 0
			visit(u, ids[chat])
			if v.adj.Value() >= v.adj.Upper()-v.adj.PageSize()-1 {
				phase = 0
			} else {
				v.adj.SetValue(v.adj.Value() + v.adj.PageSize()*0.8)
			}
		}
		if time.Since(began) > 7*time.Second {
			began = time.Time{}
			return true // the next copy of the step goes on
		}
		return done
	}}
	return slices.Repeat([]uiStep{walk}, 40)
}

// partWidths collects, for the bubble parts on screen, the width of each
// kind's box (as drawn, in px of the message column) and what its row needs:
// "doc" (document card), "audio", "voice", "link" (link preview), "photo"
// and "video" (the frame of a picture: its width and the width it is made
// for), and "seek" (the audio players' seek bars).
type partWidths map[string][]int

func (p partWidths) add(u *ui) {
	v := u.chatView
	width := func(w *gtk.Widget) int {
		b, _ := w.ComputeBounds(v.scroll)
		return int(b.Width())
	}
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		if !w.Mapped() {
			return
		}
		switch {
		case w.HasCSSClass("doc-card"):
			p["doc"] = append(p["doc"], width(w))
		case w.HasCSSClass("audio-player") && w.HasCSSClass("voice"):
			p["voice"] = append(p["voice"], width(w))
		case w.HasCSSClass("audio-player"):
			p["audio"] = append(p["audio"], width(w))
		case w.HasCSSClass("audio-seek"):
			p["seek"] = append(p["seek"], width(w))
		case w.HasCSSClass("link-preview"):
			p["link"] = append(p["link"], width(w))
		case w.HasCSSClass("media-frame") && !w.HasCSSClass("media-sticker"):
			// The frame against the width its placeholder is made for.
			kind := "photo"
			if w.HasCSSClass("media-video") {
				kind = "video"
			}
			if frame, ok := w.FirstChild().(*gtk.Box); ok {
				made, _ := designBoxSize(frame)
				p[kind] = append(p[kind], width(w))
				p[kind+" made"] = append(p[kind+" made"], made)
			}
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	walk(gtk.BaseWidget(v.list))
}

func (p partWidths) String() string {
	var keys []string
	for k := range p {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		w := slices.Clone(p[k])
		sort.Ints(w)
		fmt.Fprintf(&b, "%s %v; ", k, slices.Compact(w))
	}
	return b.String()
}

// mediaChats are the chats of the fake scenarios with photos, videos, audio,
// documents and link previews, sent and received, direct and in groups.
var mediaChats = map[string][]string{
	"m3": {fake.M3DirectID, fake.M3GroupID},
	"m4": {fake.M4ChatID, fake.M4GroupID},
	"m5": {fake.M5GroupID, fake.M5ContactID},
}

// TestNoRowScaledInNarrowChats: in the media chats of the m3, m4 and m5
// scenarios no row is drawn scaled down, in a 701 px window at 100% and in
// the smallest window at 150%: the parts that are made for a width get
// narrower with the chat instead. The message column fits its pane on
// every page, a received document in a group is narrower than the 330 px
// it is made for, and at 150% the audio players are narrower than made
// with a seek bar that is still there.
func TestNoRowScaledInNarrowChats(t *testing.T) {
	for _, scenario := range []string{"m3", "m4", "m5"} {
		for _, percent := range []int{100, 150} {
			sc := chatScene{scenario, "", 701, 900, percent, percent == 100}
			t.Run(sc.String(), func(t *testing.T) {
				pages, bubbles := 0, 0
				var problems []string
				got := partWidths{}
				runChatScene(t, sc, stepsWalkChats(mediaChats[scenario], func(u *ui, chat string) {
					st := columnOf(u)
					pages++
					bubbles += len(st.bubbles)
					if p := st.problem(); p != "" && len(problems) < 5 {
						problems = append(problems, chat+": "+p)
					}
					for _, b := range st.bubbles {
						if b.fit && len(problems) < 5 {
							problems = append(problems, fmt.Sprintf("%s: a bubble %s is drawn scaled down (%.0f px for %d)",
								chat, widgetName(b.w), b.right-b.left, b.w.Width()))
						}
					}
					got.add(u)
				})...)
				t.Logf("%d pages, %d bubbles; %v", pages, bubbles, got)
				for _, p := range problems {
					t.Error(p)
				}
				if pages < 2*len(mediaChats[scenario]) || bubbles < 20 {
					t.Errorf("walked %d pages with %d bubbles", pages, bubbles)
				}
				switch {
				case scenario == "m5" && percent == 100:
					// Received in a group: 86 px of margins and avatar column.
					if len(got["doc"]) == 0 || slices.Max(got["doc"]) >= 330 || slices.Min(got["doc"]) < 250 {
						t.Errorf("document cards %v px wide in the 400 px pane, want narrower than 330", got["doc"])
					}
				case scenario == "m4" && percent == 150:
					for _, kind := range []string{"audio", "voice", "doc"} {
						if len(got[kind]) == 0 || slices.Max(got[kind]) > 496-40 {
							t.Errorf("%s boxes %v px wide in the 496 px pane", kind, got[kind])
						}
					}
					if len(got["seek"]) == 0 || slices.Min(got["seek"]) < 60 {
						t.Errorf("seek bars %v px wide", got["seek"])
					}
				}
			})
		}
	}
}

// TestPartsKeepDesignWidthWithRoom: where the chat has the room (a 1280 px
// window) the parts that can get narrower are exactly as wide as they are
// made: 330 px document cards and link previews, 320 px audio players and
// 318 px voice notes, and every picture frame at the size of its box.
func TestPartsKeepDesignWidthWithRoom(t *testing.T) {
	got := partWidths{}
	for _, scenario := range []string{"m3", "m4", "m5"} {
		sc := chatScene{scenario, "", 1280, 900, 100, true}
		t.Run(sc.String(), func(t *testing.T) {
			runChatScene(t, sc, stepsWalkChats(mediaChats[scenario], func(u *ui, chat string) {
				for _, b := range columnOf(u).bubbles {
					if b.fit {
						failf("%s: a bubble is drawn scaled down in a 1280 px window", chat)
					}
				}
				got.add(u)
			})...)
		})
	}
	if len(got) == 0 {
		t.Skip("no display: nothing was measured")
	}
	t.Log(got)
	for kind, want := range map[string]int{"doc": 330, "link": 330, "audio": 320, "voice": 318} {
		if len(got[kind]) == 0 || slices.Min(got[kind]) != want || slices.Max(got[kind]) != want {
			t.Errorf("%s boxes %v px wide, want %d", kind, slices.Compact(slices.Sorted(slices.Values(got[kind]))), want)
		}
	}
	for _, kind := range []string{"photo", "video"} {
		if len(got[kind]) == 0 || !slices.Equal(got[kind], got[kind+" made"]) {
			t.Errorf("%s frames %v px wide, made for %v", kind, got[kind], got[kind+" made"])
		}
	}
}

// partRow is a photo row around one part made for a width, as the chat
// builds it: the row, the bubble side box with a 44 px side slot, the
// bubble with its 20 px margins and the content slot.
type partRow struct {
	row, bubble, part, side *gtk.Box
}

func newPartRow(made, least int) partRow {
	var r partRow
	strut := newDesignBox()
	setDesignBox(strut, made, 50, least)
	r.part = gtk.NewBox(gtk.OrientationVertical, 0)
	r.part.Append(strut)
	setDesignWidth(r.part, made)
	slot := gtk.NewBox(gtk.OrientationVertical, 0)
	slot.Append(r.part)
	r.bubble = gtk.NewBox(gtk.OrientationVertical, 0)
	r.bubble.SetMarginStart(bubbleMargin)
	r.bubble.SetMarginEnd(bubbleMargin)
	r.bubble.Append(slot)
	col := gtk.NewBox(gtk.OrientationVertical, 0)
	col.Append(r.bubble)
	r.side = gtk.NewBox(gtk.OrientationHorizontal, 0)
	r.side.AddCSSClass("bubble-slot-side")
	r.side.SetSizeRequest(44, 20)
	box := newBubbleSideBox()
	box.Append(col)
	box.Append(r.side)
	content := gtk.NewBox(gtk.OrientationHorizontal, 0)
	content.SetHAlign(gtk.AlignStart)
	content.Append(box)
	r.row = newRowContainer(2 * bubbleMargin)
	r.row.AddCSSClass("photo-row") // as wide as its part, whatever the cap
	r.row.Append(content)
	setRowSide(r.row, r.side)
	setDesignParts(r.row, box, slot, r.bubble)
	return r
}

// TestRowNarrowsDesignPartBeforeScaling: a row gives a part the width it is
// made for while it has it, with the side slot beside it; a narrower row
// leaves the side slot out first, then makes the part narrower (at its
// aspect ratio), and draws the content scaled down only when the row is
// narrower than the least the part can be.
func TestRowNarrowsDesignPartBeforeScaling(t *testing.T) {
	testUI(t)
	const made, least = 330, 100
	r := newPartRow(made, least)
	fixed := gtk.NewFixed()
	fixed.Put(r.row, 0, 0)
	showInWindow(t, fixed)
	for _, tc := range []struct {
		width  int
		part   int  // the part's width
		side   bool // the side slot is shown
		scaled bool // the content is drawn scaled down
	}{
		{1000, made, true, false},
		{made + 40 + 44, made, true, false},  // just room for both
		{made + 40 + 43, made, false, false}, // the side slot gives way first
		{made + 40, made, false, false},      // the part still as made
		{made + 39, made - 1, false, false},  // then it gets narrower
		{300, 260, false, false},             // …with the row
		{least + 40, least, false, false},    // down to the least it can be
		{least + 20, least, false, true},     // below that the row is scaled
		{made + 40 + 44, made, true, false},  // and back with the room
	} {
		r.row.SetSizeRequest(tc.width, -1)
		pumpUntil(t, fmt.Sprintf("row %d px wide", tc.width), func() bool { return r.row.Width() == tc.width })
		b, _ := r.part.ComputeBounds(r.row)
		scaled := float64(b.Width()) < float64(r.part.Width())-0.5
		if r.part.Width() != tc.part || r.side.Mapped() != tc.side || scaled != tc.scaled {
			t.Errorf("row %d px: part %d px wide, side slot shown %v, scaled %v; want %d, %v, %v",
				tc.width, r.part.Width(), r.side.Mapped(), scaled, tc.part, tc.side, tc.scaled)
		}
		// The part keeps its aspect ratio (made 330×50).
		if want := (50*tc.part + made/2) / made; r.part.Height() != want {
			t.Errorf("row %d px: part %d px high at %d px wide, want %d", tc.width, r.part.Height(), tc.part, want)
		}
		// Pointer input follows the drawing, also when it is scaled: the
		// middle of the part picks the part (or what is in it).
		mx, my := float64(b.X()+b.Width()/2), float64(b.Y()+b.Height()/2)
		if got := r.row.Pick(mx, my, gtk.PickDefault); got == nil || !(sameObject(got, r.part) || gtk.BaseWidget(got).IsAncestor(r.part)) {
			t.Errorf("row %d px: a click at %.0f,%.0f picks %v, not the part", tc.width, mx, my, got)
		}
		// Nothing outside the row.
		if bb, _ := r.bubble.ComputeBounds(r.row); bb.X() < -0.5 || float64(bb.X()+bb.Width()) > float64(tc.width)+0.5 {
			t.Errorf("row %d px: bubble at %g..%g", tc.width, bb.X(), bb.X()+bb.Width())
		}
	}
}

// TestDesignBox: a design box is as wide and high as made, can get as
// narrow as its floor, and keeps its aspect ratio at every width between.
func TestDesignBox(t *testing.T) {
	testUI(t)
	box := newDesignBox()
	showInWindow(t, box)
	measure := func(o gtk.Orientation, forSize int) (int, int) {
		min, nat, _, _ := box.Measure(o, forSize)
		return min, nat
	}
	for _, tc := range []struct {
		w, h, floor int
		minW        int
		forW, wantH int
	}{
		{330, 248, 96, 96, -1, 248},
		{330, 248, 96, 96, 330, 248},
		{330, 248, 96, 96, 1000, 248}, // never higher than made
		{330, 248, 96, 96, 165, 124},
		{330, 248, 96, 96, 96, 72},
		{330, 248, 96, 96, 314, 236},
		{330, 400, 96, 96, 1, 116}, // GTK asks for no less than the floor
		{60, 60, 96, 60, -1, 60},   // made narrower than the floor: as made
		{330, 0, 0, 0, 200, 0},     // a strut: no height at any width
		{330, 400, 0, 0, 1, 1},     // never nothing while it has a height
		{0, 0, 96, 0, 50, 0},       // not set yet
		{8192, 8192, 96, 96, 4096, 4096},
	} {
		setDesignBox(box, tc.w, tc.h, tc.floor)
		if w, h := designBoxSize(box); w != tc.w || h != tc.h {
			t.Errorf("designBoxSize = %d×%d after setting %d×%d", w, h, tc.w, tc.h)
		}
		if min, nat := measure(gtk.OrientationHorizontal, -1); min != tc.minW || nat != tc.w {
			t.Errorf("%d×%d (floor %d): width %d..%d, want %d..%d", tc.w, tc.h, tc.floor, min, nat, tc.minW, tc.w)
		}
		wantMin := tc.wantH
		if tc.forW == -1 {
			wantMin, _ = measure(gtk.OrientationVertical, tc.minW)
		}
		if min, nat := measure(gtk.OrientationVertical, tc.forW); min != wantMin || nat != tc.wantH {
			t.Errorf("%d×%d at %d px wide: height %d..%d, want %d..%d", tc.w, tc.h, tc.forW, min, nat, wantMin, tc.wantH)
		}
	}
	// A design width is kept per widget and can be withdrawn.
	if designWidth(box) != 0 {
		t.Errorf("design width %d before any was declared", designWidth(box))
	}
	setDesignWidth(box, 330)
	setDesignWidth(box, 330)
	if designWidth(box) != 330 {
		t.Errorf("design width %d, want 330", designWidth(box))
	}
	setDesignWidth(box, 0)
	if designWidth(box) != 0 {
		t.Errorf("design width %d after withdrawing it", designWidth(box))
	}
}
