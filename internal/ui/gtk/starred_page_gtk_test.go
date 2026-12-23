// GTK display test of the Starred messages page (see sidebar_gtk_test.go
// for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image/color"
	"math"
	"path/filepath"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// pageHeader is what a header row looks like: its height, where its
// button and title sit in it, the title's font, and the pixels of its
// lower edge and of the row above that (a divider differs from it).
type pageHeader struct {
	height       float64
	button       box
	titleX       float64
	font         string
	edge, inside color.NRGBA
}

// measureHeader reads header (a row of parent, which paints nothing
// around it) with its button and title.
func measureHeader(parent, header, button, title gtk.Widgetter, path string) (pageHeader, error) {
	hb, ok := boxIn(header, parent)
	if !ok {
		return pageHeader{}, fmt.Errorf("header not laid out")
	}
	// In the header's own box (boxIn measures from a widget's content,
	// inside its padding).
	bb, _ := boxIn(button, parent)
	tb, _ := boxIn(title, parent)
	bb.x, bb.y, tb.x = bb.x-hb.x, bb.y-hb.y, tb.x-hb.x
	img, err := paintedImage(parent, path)
	if err != nil {
		return pageHeader{}, err
	}
	x, y := int(hb.x+hb.w/2), int(hb.bottom())-1
	return pageHeader{
		height: hb.h,
		button: bb,
		titleX: tb.x,
		font:   gtk.BaseWidget(title).PangoContext().FontDescription().String(),
		edge:   rgbaAt(img, x, y),
		inside: rgbaAt(img, x, y-4),
	}, nil
}

// TestStarredPageHeaderMatchesOthers: the Starred messages page has the
// header of the side panels (65 px high with a divider under it, the
// button 12 px from the top, the same title), which is as high as the chat
// header it stands in for; with nothing starred, the page says so in its
// middle.
func TestStarredPageHeaderMatchesOthers(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			dir := t.TempDir()
			var panel pageHeader
			var chatHeader float64
			runUISteps(t, newM5(t), Options{Theme: theme}, steps(patient(stepLoaded, 3),
				stepInfoShown(fake.M5ContactID),
				uiStep{"the other headers", func(u *ui) bool {
					head := u.panel.root.FirstChild()
					var err error
					panel, err = measureHeader(u.panel.root, head, gtk.BaseWidget(head).FirstChild(), u.panel.title, filepath.Join(dir, "panel.png"))
					if err != nil {
						failf("side panel header: %v", err)
						return true
					}
					hs := setTestFind(u.chatView.Root, "chat-header")
					if len(hs) != 1 {
						failf("%d chat headers", len(hs))
						return true
					}
					b, _ := boxIn(hs[0], u.chatView.Root)
					chatHeader = b.h
					if panel.height != 65 || chatHeader != 65 || panel.button.y != 12 || panel.edge == panel.inside {
						failf("reference headers: side panel %+v, chat header %.0f px", panel, chatHeader)
					}
					return true
				}},
				uiStep{"open the page", func(u *ui) bool {
					if openStarredPage(u.c.Host()) == nil {
						failf("no starred page")
					}
					return true
				}},
				uiStep{"page loaded", func(u *ui) bool {
					l := starredHubOf(u.c.Host()).page
					return l != nil && !l.loading && l.root.Mapped()
				}},
				stepFrames(3),
				uiStep{"its header", func(u *ui) bool {
					l := starredHubOf(u.c.Host()).page
					head := l.back.Parent()
					page := gtk.BaseWidget(head).Parent()
					got, err := measureHeader(page, head, l.back, gtk.BaseWidget(head).LastChild(), filepath.Join(dir, "page.png"))
					if err != nil {
						failf("page header: %v", err)
						return true
					}
					if got != panel {
						failf("%s: the page's header %+v, the side panels' %+v", theme, got, panel)
					}
					if l.stack.VisibleChildName() != "empty" {
						failf("the fixture has starred messages: the empty state is not shown")
						return true
					}
					room, _ := boxIn(l.root, page)
					text, _ := boxIn(l.empty, page)
					dx := (text.x + text.w/2) - (room.x + room.w/2)
					dy := (text.y + text.h/2) - (room.y + room.h/2)
					if math.Abs(dx) > 1 || math.Abs(dy) > 1 {
						failf("\"%s\" is %.0f px right of and %.0f px below the middle of the page", l.empty.Text(), dx, dy)
					}
					return true
				}},
			)...)
		})
	}
}
