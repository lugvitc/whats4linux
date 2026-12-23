// GTK display tests of the chat info panel's layout (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// infoPanelChats are the m5 chats whose info panels are compared: one of
// each kind, the group with three media previews.
var infoPanelChats = []struct{ name, id string }{
	{"contact", fake.M5ContactID},
	{"group", fake.M5GroupID},
	{"channel", shotChannelID},
	{"blocked contact", fake.M5BlockedID},
}

// stepInfoShown opens chatID's info panel and waits until it is loaded,
// slid in and laid out (the group's media previews included).
func stepInfoShown(chatID string) []uiStep {
	return steps(
		// Through the host: a channel is not in the chat list.
		uiStep{"select " + chatID, func(u *ui) bool { u.c.Host().SelectChat(chatID); return true }},
		patient(uiStep{"loaded " + chatID, func(u *ui) bool { return u.chatView.ChatID() == chatID && u.chatView.Loaded() }}, 4),
		uiStep{"open info " + chatID, func(u *ui) bool {
			chat, ok := u.c.Host().OpenChat()
			if !ok {
				return false
			}
			openChatInfo(u.c.Host(), chat)
			return true
		}},
		patient(stepInfoLoaded, 3),
		uiStep{"panel open " + chatID, func(u *ui) bool {
			p := panelOf(u)
			if p == nil || p.chat.ID != chatID || !u.panel.revealer.ChildRevealed() {
				return false
			}
			for _, s := range p.sections {
				if g, ok := s.(*galleryInfoSection); ok && !g.loaded {
					return false
				}
			}
			return true
		}},
		stepFrames(3))
}

// TestInfoPanelsShareOneWidth: the info panels of a contact, a group, a
// channel and a blocked contact are all as wide as the default side
// panel at every UI scale, so the chat beside them keeps its width from
// chat to chat; the group's media previews fit instead of widening it.
func TestInfoPanelsShareOneWidth(t *testing.T) {
	for _, scale := range []int{80, 100, 150} {
		t.Run(fmt.Sprintf("%d%%", scale), func(t *testing.T) {
			t.Setenv("W4L_TEST_WINDOW", "1920x1080") // room for the panel beside the chat at 150 %
			const want = sidePanelWidth
			var problems []string
			all := steps(patient(stepLoaded, 3),
				uiStep{"scale", func(u *ui) bool { applyFontScale(u.c.host(), scale); return true }},
				stepFrames(3))
			for _, c := range infoPanelChats {
				all = append(all, stepInfoShown(c.id)...)
				all = append(all, uiStep{"measure " + c.name, func(u *ui) bool {
					if u.panel.overlaid() {
						failf("%s: the panel covers the chat in a %d px window", c.name, u.window.Width())
						return true
					}
					b, _ := boxIn(u.panel.root, u.window)
					if int(b.w) != want {
						problems = append(problems, fmt.Sprintf("%s info is %.0f px wide, want %d; its minimum is forced by:\n    %s",
							c.name, b.w, want, strings.Join(minChain(u.panel.root, gtk.OrientationHorizontal), "\n    ")))
					}
					if got := unreachable(u, u.panel.root); len(got) > 0 {
						problems = append(problems, c.name+" info: cut off: "+strings.Join(got, "; "))
					}
					return true
				}})
			}
			runUISteps(t, newM5(t), Options{}, all...)
			for _, p := range problems {
				t.Error(p)
			}
		})
	}
}

// TestGalleryStripTiles: the strip's tiles are equal squares: the
// gallery's tile size where the row has room, an equal share of a
// narrower row; a hidden tile keeps its place, and the strip's minimum
// stays small.
func TestGalleryStripTiles(t *testing.T) {
	testUI(t)
	strip := newGalleryStrip()
	var tiles []gtk.Widgetter
	for range galleryPreviewCount {
		b := gtk.NewBox(gtk.OrientationVertical, 0)
		strip.Append(b)
		tiles = append(tiles, b)
	}
	showInWindow(t, strip)
	if m, n, _, _ := strip.Measure(gtk.OrientationHorizontal, -1); m != 152 || n != 356 {
		t.Errorf("width: minimum %d natural %d, want 152 and 356", m, n)
	}
	for _, c := range []struct {
		name        string
		width, side float64
	}{
		{"room for full tiles", 400, 116},
		{"exactly full tiles", 356, 116},
		{"the default panel", 343, 111},
		{"the largest UI scale", 307, 99},
		{"the smallest strip", 152, 48},
	} {
		if m, _, _, _ := strip.Measure(gtk.OrientationVertical, int(c.width)); float64(m) != c.side {
			t.Errorf("%s: %d px high in %.0f px, want %.0f", c.name, m, c.width, c.side)
		}
		for i, b := range layoutAt(t, strip, int(c.width), int(c.side), tiles...) {
			if want := (box{float64(i) * (c.side + galleryTileGap), 0, c.side, c.side}); b != want {
				t.Errorf("%s: tile %d at %+v, want %+v", c.name, i, b, want)
			}
		}
	}
	strip.SetDirection(gtk.TextDirRTL)
	if got := layoutAt(t, strip, 400, 116, tiles...); got[0].x != 284 || got[2].x != 44 {
		t.Errorf("right to left: tiles at x %.0f and %.0f, want 284 and 44", got[0].x, got[2].x)
	}
	strip.SetDirection(gtk.TextDirLTR)
	// One media only: the tile keeps the usual size and its place.
	gtk.BaseWidget(tiles[1]).SetVisible(false)
	gtk.BaseWidget(tiles[2]).SetVisible(false)
	if got := layoutAt(t, strip, 343, 111, tiles[0])[0]; got != (box{0, 0, 111, 111}) {
		t.Errorf("a single tile at %+v, want 111 px square", got)
	}
	gtk.BaseWidget(tiles[0]).SetVisible(false)
	if m, n, _, _ := strip.Measure(gtk.OrientationVertical, 343); m != 0 || n != 0 {
		t.Errorf("no tiles: %d/%d px high, want none", m, n)
	}
}

// TestInfoPanelRowsAlign: in every info panel the "Starred messages" row
// starts where the "Media, links and docs" row above it starts, is as
// wide, and sits in a block of the page like its siblings (which draws
// the divider under it); the group's media previews are equal squares
// inside their block.
func TestInfoPanelRowsAlign(t *testing.T) {
	var problems []string
	note := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	all := steps(patient(stepLoaded, 3))
	for _, c := range infoPanelChats {
		all = append(all, stepInfoShown(c.id)...)
		all = append(all, uiStep{"rows of " + c.name, func(u *ui) bool {
			p := panelOf(u)
			var star *starredInfoSection
			var media *galleryInfoSection
			for _, s := range p.sections {
				switch v := s.(type) {
				case *starredInfoSection:
					star = v
				case *galleryInfoSection:
					media = v
				}
			}
			if star == nil || media == nil {
				failf("%s: no starred or media section", c.name)
				return true
			}
			sb, _ := boxIn(star.row, p.page)
			mb, _ := boxIn(media.head, p.page)
			if sb.x != mb.x || sb.w != mb.w {
				note("%s: Starred messages row at x %.0f, %.0f px wide; the media row at x %.0f, %.0f px", c.name, sb.x, sb.w, mb.x, mb.w)
			}
			blockS, _ := boxIn(star.Root(), p.page)
			blockM, _ := boxIn(media.root, p.page)
			if !gtk.BaseWidget(star.Root()).HasCSSClass("info-block") || blockS.x != blockM.x || blockS.w != blockM.w {
				note("%s: the starred row's block (classes %v) at x %.0f, %.0f px wide; the media block at x %.0f, %.0f px",
					c.name, gtk.BaseWidget(star.Root()).CSSClasses(), blockS.x, blockS.w, blockM.x, blockM.w)
			}
			if c.id != fake.M5GroupID {
				return true
			}
			var sides []float64
			for _, tile := range media.tiles {
				tb, ok := boxIn(tile.root, media.root)
				if !ok || !tile.root.Mapped() {
					note("group: a media preview is not shown")
					continue
				}
				if tb.w != tb.h || tb.x < 0 || tb.right() > blockM.w {
					note("group: media preview at x %.0f..%.0f, %.0fx%.0f, in a %.0f px block", tb.x, tb.right(), tb.w, tb.h, blockM.w)
				}
				sides = append(sides, tb.w)
			}
			if len(sides) != galleryPreviewCount || sides[0] != sides[1] || sides[1] != sides[2] {
				note("group: media previews %v px, want %d equal ones", sides, galleryPreviewCount)
			}
			return true
		}})
	}
	runUISteps(t, newM5(t), Options{}, all...)
	for _, p := range problems {
		t.Error(p)
	}
}

// TestInfoPanelEndsWithoutDivider: the blocks of an info page are divided
// by a line under each but the last one shown, in both themes: nothing
// follows it. A hidden block at the end does not count as the last.
func TestInfoPanelEndsWithoutDivider(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			dir := t.TempDir()
			var problems []string
			// lined reports whether the block paints a line at its lower edge.
			lined := func(block gtk.Widgetter) (bool, error) {
				img, err := paintedImage(block, filepath.Join(dir, "block.png"))
				if err != nil {
					return false, err
				}
				b := img.Bounds()
				for y := b.Dy() - 2; y < b.Dy(); y++ {
					if rgbaAt(img, b.Dx()/2, y).A > 0x40 {
						return true, nil
					}
				}
				return false, nil
			}
			// shown lists the page's blocks on screen, in order.
			shown := func(u *ui) []*gtk.Widget {
				var blocks []*gtk.Widget
				p := panelOf(u)
				for w := p.page.FirstChild(); w != nil; w = gtk.BaseWidget(w).NextSibling() {
					if bw := gtk.BaseWidget(w); bw.Mapped() && bw.HasCSSClass("info-block") {
						blocks = append(blocks, bw)
					}
				}
				return blocks
			}
			// check notes every shown block whose divider is not as wanted:
			// one under each but the last.
			check := func(u *ui, name string) {
				blocks := shown(u)
				if len(blocks) < 2 {
					failf("%s: %d blocks", name, len(blocks))
					return
				}
				for i, b := range blocks {
					got, err := lined(b)
					if err != nil {
						failf("%s: block %d: %v", name, i, err)
						return
					}
					if want := i < len(blocks)-1; got != want {
						problems = append(problems, fmt.Sprintf("%s: block %d of %d (%s): divider %v, want %v", name, i+1, len(blocks), widgetName(b), got, want))
					}
				}
			}
			all := steps(patient(stepLoaded, 3))
			for _, c := range infoPanelChats {
				var last *gtk.Widget
				all = append(all, stepInfoShown(c.id)...)
				all = append(all,
					uiStep{"dividers of " + c.name, func(u *ui) bool {
						blocks := shown(u)
						if len(blocks) < 3 {
							failf("%s: %d blocks", c.name, len(blocks))
							return true
						}
						last = blocks[len(blocks)-1]
						if end := gtk.BaseWidget(panelOf(u).page.LastChild()); !sameObject(end, last) {
							failf("%s: the page ends with %s, not with a block", c.name, widgetName(end))
							return true
						}
						check(u, c.name)
						last.SetVisible(false)
						return true
					}},
					stepFrames(3),
					uiStep{"last block hidden in " + c.name, func(u *ui) bool {
						if last.Mapped() {
							failf("%s: the last block still shows", c.name)
							return true
						}
						check(u, c.name+", last block hidden")
						last.SetVisible(true)
						return true
					}},
					stepFrames(3),
					uiStep{"last block back in " + c.name, func(u *ui) bool {
						check(u, c.name+", last block shown again")
						return true
					}},
				)
			}
			runUISteps(t, newM5(t), Options{Theme: theme}, all...)
			for _, p := range problems {
				t.Error(p)
			}
		})
	}
}
