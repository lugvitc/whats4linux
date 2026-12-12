//go:build !race

package gtkui

import (
	"testing"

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
