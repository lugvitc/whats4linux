//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// TestGIFBudgetOnlyVisible: a mapped GIF outside the scrolled window's
// visible area takes no slot and no stream; scrolled into view it plays,
// scrolled out again it releases both (R-M4-1, mapped vs visible).
func TestGIFBudgetOnlyVisible(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	made := stubStreams(t, nil)
	h := mediaContext(&stubBackend{}).host()
	before := gifBudget.InUse()

	spacer := gtk.NewBox(gtk.OrientationVertical, 0)
	spacer.SetSizeRequest(10, 6000) // taller than any window
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.Append(spacer)
	v := newVideoPart(h).(*videoPart)
	box.Append(v.Root())
	sw := gtk.NewScrolledWindow()
	sw.SetSizeRequest(300, 300)
	sw.SetChild(box)
	showInWindow(t, sw)
	pumpUntil(t, "scroller allocated", func() bool { return sw.Height() > 0 && sw.VAdjustment().Upper() > float64(sw.Height()) })

	v.Bind(BubbleBinding{Host: h, Msg: videoMsg("off", "/g.webm", true, model.MediaReady)})
	pumpFor(100e6)
	if !v.root.Mapped() || !v.vis.watching() {
		t.Fatalf("mapped %v watching %v", v.root.Mapped(), v.vis.watching())
	}
	if v.pb.stream != nil || gifBudget.InUse() != before || len(*made) != 0 {
		t.Fatalf("off-screen GIF plays: stream %v budget %d made %d", v.pb.stream != nil, gifBudget.InUse(), len(*made))
	}

	adj := sw.VAdjustment()
	adj.SetValue(adj.Upper() - adj.PageSize())
	pumpUntil(t, "GIF plays in view", func() bool { return v.pb.stream != nil })
	if !v.pb.slot || gifBudget.InUse() != before+1 {
		t.Fatalf("slot %v budget %d", v.pb.slot, gifBudget.InUse())
	}
	s := v.pb.stream

	adj.SetValue(0)
	pumpUntil(t, "GIF released out of view", func() bool { return v.pb.stream == nil })
	if !s.released || gifBudget.InUse() != before {
		t.Fatalf("released %v budget %d", s.released, gifBudget.InUse())
	}

	// Unbind stops watching; nothing runs on scroll any more.
	v.Unbind()
	if v.vis.watching() {
		t.Fatal("still watching after unbind")
	}
	adj.SetValue(adj.Upper() - adj.PageSize())
	pumpFor(50e6)
	if v.pb.stream != nil || gifBudget.InUse() != before {
		t.Fatal("an unbound part played")
	}
}

// TestLightboxGIFPausesWhileHidden: a lightbox GIF stops decoding while
// the window is hidden (to the tray) and loops on when shown again.
func TestLightboxGIFPausesWhileHidden(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	resetActive(t)
	sample := sampleWebM(t)
	requireMediaBackend(t, sample)
	h := mediaContext(&stubBackend{}).host()
	lv := newLightboxPlayer(h, sample, true)
	if lv == nil {
		t.Fatal("no player")
	}
	p := lv.(*lightboxPlayerView)
	t.Cleanup(p.Release)
	win := showInWindow(t, p.Widget())
	pumpWithin(t, "GIF playing", 5*time.Second, func() bool { return p.s.Playing() })
	win.SetVisible(false)
	pumpWithin(t, "GIF paused while hidden", 5*time.Second, func() bool { return !p.s.Playing() })
	if !p.hidden {
		t.Fatal("not marked as paused by hiding")
	}
	win.SetVisible(true)
	pumpWithin(t, "GIF playing again", 5*time.Second, func() bool { return p.s.Playing() })
	if p.hidden {
		t.Fatal("still marked hidden")
	}
	// A GIF the user paused stays paused across hide/show.
	p.TogglePlay()
	win.SetVisible(false)
	pumpFor(50 * time.Millisecond)
	win.SetVisible(true)
	pumpFor(200 * time.Millisecond)
	if p.s.Playing() || p.hidden {
		t.Fatal("a paused GIF resumed on show")
	}
	// Released: map/unmap do nothing.
	p.Release()
	win.SetVisible(false)
	win.SetVisible(true)
	pumpFor(50 * time.Millisecond)
}

// TestGIFPausedUnderFullPage: a full page (lightbox, settings) over the
// chat stops a playing GIF and frees its slot; closing it plays again.
// Widgets inside the page layer are never covered by it.
func TestGIFPausedUnderFullPage(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	stubStreams(t, nil)
	h := mediaContext(&stubBackend{}).host()
	h.u = &ui{fullPages: newPageHost()}
	t.Cleanup(func() { h.u = nil })
	before := gifBudget.InUse()

	v := newVideoPart(h).(*videoPart)
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.Append(v.Root())
	ov := gtk.NewOverlay()
	ov.SetChild(box)
	ov.AddOverlay(h.u.fullPages.layer)
	showInWindow(t, ov)
	v.Bind(BubbleBinding{Host: h, Msg: videoMsg("g", "/g.webm", true, model.MediaReady)})
	pumpUntil(t, "GIF plays", func() bool { return v.pb.stream != nil })
	if pageCovers(h, v.root) {
		t.Fatal("covered with no page shown")
	}

	page := gtk.NewLabel("page")
	h.u.fullPages.show(FullPage{ID: "test.page", Body: page})
	pumpUntil(t, "GIF stops under the page", func() bool { return v.pb.stream == nil })
	if gifBudget.InUse() != before || !pageCovers(h, v.root) || pageCovers(h, page) {
		t.Fatalf("budget %d covered %v page covered %v", gifBudget.InUse(), pageCovers(h, v.root), pageCovers(h, page))
	}
	h.u.fullPages.close("test.page")
	pumpUntil(t, "GIF plays again", func() bool { return v.pb.stream != nil })
	v.Unbind()
	if windowSuspended(h) || len(coverSources(h)) != 1 || windowSuspended(nil) {
		t.Fatal("suspended without a window / cover sources")
	}
}
