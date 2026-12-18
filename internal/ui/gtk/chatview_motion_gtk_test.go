// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	glibv2 "github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// withoutAnimations turns gtk-enable-animations off for the test (reduced
// motion) and restores it afterwards.
func withoutAnimations(t *testing.T) {
	t.Helper()
	s := gtk.SettingsGetDefault()
	if s == nil {
		t.Skip("no GTK settings")
	}
	prev, _ := s.ObjectProperty("gtk-enable-animations").(bool)
	s.SetObjectProperty("gtk-enable-animations", false)
	t.Cleanup(func() { s.SetObjectProperty("gtk-enable-animations", prev) })
	if animationsEnabled() {
		t.Fatal("animations still enabled")
	}
}

// addRows appends n message rows after the newest one, as an update of
// kind upd, and returns their keys.
func addRows(v *ChatView, n int, upd rowUpdate, tag string) []string {
	last := v.rows[len(v.rows)-1]
	rows := slices.Clone(v.rows)
	keys := make([]string, 0, n)
	for i := range n {
		m := *last.Msg
		m.ID = fmt.Sprintf("arrive-%s-%d", tag, i)
		m.At = m.At.Add(time.Duration(i+1) * time.Second)
		m.Reactions = nil
		r := view.Row{Kind: view.RowMessage, Key: "m_" + m.ID, Msg: &m}
		rows = append(rows, r)
		keys = append(keys, r.Key)
	}
	v.setRows(rows, upd)
	return keys
}

// arrivalsDone waits until no row is arriving and the view settled. The
// pin needs frames, which a loaded compositor sends slowly: up to 15 s.
func arrivalsDone(t *testing.T, v *ChatView) {
	t.Helper()
	mc := glibv2.MainContextDefault()
	for deadline := time.Now().Add(15 * time.Second); len(v.arriving) != 0 || v.tickID != 0; {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for arrivals done (%d arriving, pin %v)", len(v.arriving), v.tickID != 0)
		}
		if !mc.Iteration(false) {
			time.Sleep(time.Millisecond)
		}
	}
	pumpFor(50 * time.Millisecond)
}

// checkArriving fails unless every key is arriving (want) or no row is (!want).
func checkArriving(t *testing.T, v *ChatView, keys []string, want bool, what string) {
	t.Helper()
	for _, k := range keys {
		if v.arriving[k] != want {
			t.Fatalf("%s: row %s arriving=%v, want %v (%d added)", what, k, v.arriving[k], want, len(keys))
		}
	}
	if !want && len(v.arriving) != 0 {
		t.Fatalf("%s: %d rows arriving", what, len(v.arriving))
	}
}

// Only a few rows landing at the end the user looks at slide in: a batch
// (a reconnect backlog, an album, a forward) or rows added while the user
// reads older history appear without motion.
func TestChatViewArrivalAnimationRule(t *testing.T) {
	v := newPinnedChatView(t)

	one := addRows(v, 1, updNew, "one")
	checkArriving(t, v, one, true, "one at the bottom")
	pumpUntil(t, "arriving row bound with the class", func() bool {
		w := v.bound[one[0]]
		return w != nil && w.row.HasCSSClass("arriving")
	})
	start := time.Now()
	// The class outlives message-slide-in (motionBase), which starts a
	// frame or more after the row is marked: removed at motionBase it
	// cut the animation's end off.
	pumpFor(time.Duration(motionBase+arrivalSlack/2) * time.Millisecond)
	if w := v.bound[one[0]]; w == nil || !w.row.HasCSSClass("arriving") || !v.arriving[one[0]] {
		t.Fatalf("arriving class removed after %v, before the slide-in could end", time.Since(start))
	}
	arrivalsDone(t, v)
	if w := v.bound[one[0]]; w != nil && w.row.HasCSSClass("arriving") {
		t.Fatal("arriving class kept after the animation")
	}
	if d := time.Since(start); d > time.Second {
		t.Logf("arrival cleared after %v", d)
	}

	three := addRows(v, maxArrivals, updNew, "three")
	checkArriving(t, v, three, true, "exactly 3")
	arrivalsDone(t, v)

	four := addRows(v, maxArrivals+1, updNew, "four")
	checkArriving(t, v, four, false, "4 at once")
	arrivalsDone(t, v)
	for _, k := range four {
		if w := v.bound[k]; w != nil && w.row.HasCSSClass("arriving") {
			t.Fatalf("bulk row %s bound arriving", k)
		}
	}

	sent := addRows(v, 1, updSent, "sent")
	checkArriving(t, v, sent, true, "sent at the bottom")
	arrivalsDone(t, v)
	sentBulk := addRows(v, 5, updSent, "sentbulk")
	checkArriving(t, v, sentBulk, false, "5 sent at once")
	arrivalsDone(t, v)

	// Other updates never animate.
	older := addRows(v, 1, updNewer, "newer")
	checkArriving(t, v, older, false, "updNewer")
	v.returnToLatest()
	arrivalsDone(t, v)

	// A reset in between drops the arrivals; a stale timeout leaves the
	// next arrivals alone.
	two := addRows(v, 2, updNew, "two")
	checkArriving(t, v, two, true, "two")
	v.setRows(v.rows, updReset)
	checkArriving(t, v, two, false, "after reset")
	next := addRows(v, 1, updNew, "next")
	pumpFor(time.Duration(motionBase/2) * time.Millisecond)
	checkArriving(t, v, next, true, "after reset, next arrival")
	arrivalsDone(t, v)

	// Scrolled up reading history: nothing animates.
	v.adj.SetValue(math.Floor((v.adj.Upper() - v.adj.PageSize()) / 2))
	pumpFor(150 * time.Millisecond)
	if v.atBottom() || v.stick {
		t.Skip("could not scroll up")
	}
	up := addRows(v, 1, updNew, "up")
	checkArriving(t, v, up, false, "scrolled up")
}

func TestAnimateArrivals(t *testing.T) {
	for _, c := range []struct {
		upd   rowUpdate
		added int
		atEnd bool
		want  bool
	}{
		{updNew, 0, true, false},
		{updNew, 1, true, true},
		{updNew, 3, true, true},
		{updNew, 4, true, false},
		{updNew, 1, false, false},
		{updSent, 3, true, true},
		{updSent, 4, true, false},
		{updSent, 1, false, false},
		{updReset, 1, true, false},
		{updOlder, 1, true, false},
		{updNewer, 1, true, false},
		{updWindow, 1, true, false},
	} {
		if got := animateArrivals(c.upd, c.added, c.atEnd); got != c.want {
			t.Errorf("animateArrivals(%v, %d, %v) = %v", c.upd, c.added, c.atEnd, got)
		}
	}
}

// With reduced motion every chat view motion is at its end at once: no
// arrival, and the typing bubble and the history banner show unanimated.
func TestChatViewArrivalReducedMotion(t *testing.T) {
	v := newPinnedChatView(t)
	withoutAnimations(t)
	keys := addRows(v, 1, updNew, "still")
	checkArriving(t, v, keys, false, "reduced motion")

	v.ctl.typing.Apply(model.Event{Type: model.EventTyping, SenderID: "alice@s.whatsapp.net", Typing: true}, v.ctl.now())
	v.updateTypingBubble()
	if !v.typingBubble.ChildRevealed() {
		t.Fatal("typing bubble animated in")
	}
	v.SetHistoryProgress(10)
	if !v.history.ChildRevealed() {
		t.Fatal("history banner faded in")
	}
	v.SetHistoryProgress(100)
	if v.history.ChildRevealed() {
		t.Fatal("history banner faded out")
	}
}

// The history-sync banner floats over the top of the timeline and fades:
// showing it moves neither the timeline nor the rows the user reads.
func TestChatViewHistoryBannerOverlay(t *testing.T) {
	v := newPinnedChatView(t)
	if v.history.TransitionType() != gtk.RevealerTransitionTypeCrossfade || v.history.TransitionDuration() != motionBase ||
		v.history.CanTarget() {
		t.Fatalf("banner: type %v duration %d targetable %v", v.history.TransitionType(), v.history.TransitionDuration(), v.history.CanTarget())
	}
	// (Widget.Native is the window's GtkNative, not the object pointer.)
	if p := gtk.BaseWidget(v.history).Parent(); p == nil || coreglib.InternObject(p).Native() != coreglib.InternObject(v.area).Native() {
		t.Fatal("banner is not an overlay of the timeline")
	}
	// The timeline's top and its height less the composer's (a tiling
	// compositor may resize the window meanwhile; the composer has its
	// own reasons to change, e.g. the text view settling).
	scrollBounds := func() (float32, float32) {
		b, ok := v.scroll.ComputeBounds(v.Root)
		if !ok {
			t.Fatal("timeline not laid out")
		}
		return b.Y(), float32(gtk.BaseWidget(v.Root).Height()) - b.Height() - float32(gtk.BaseWidget(v.input.root).Height())
	}
	y0, h0 := scrollBounds()
	before := steadyRow(t, v)
	value := v.adj.Value()

	v.SetHistoryProgress(42)
	pumpUntil(t, "banner shown", v.history.ChildRevealed)
	pumpFor(100 * time.Millisecond)
	if y, h := scrollBounds(); y != y0 || h != h0 {
		t.Fatalf("timeline moved from y %v (other rows %v) to y %v (%v)", y0, h0, y, h)
	}
	// GtkListView re-anchors and re-estimates rows on its own (see
	// notPinned), so the value and the rows are only logged; the
	// timeline's allocation above is what the banner could have pushed.
	if w := v.bound[before.key]; w != nil {
		if b, ok := w.root.ComputeBounds(v.scroll); ok && math.Abs(float64(b.Y()-before.y)) > 0.5 {
			t.Logf("row %s moved from y %v to %v (value %v -> %v)", before.key, before.y, b.Y(), value, v.adj.Value())
		}
	}
	b, ok := v.history.ComputeBounds(v.scroll)
	if !ok || b.Height() <= 0 || math.Abs(float64(b.Y())) > 0.5 {
		t.Fatalf("banner not at the timeline's top: ok %v y %v h %v", ok, b.Y(), b.Height())
	}
	v.SetHistoryProgress(100)
	pumpUntil(t, "banner hidden", func() bool { return !v.history.ChildRevealed() })
	if y, h := scrollBounds(); y != y0 || h != h0 {
		t.Fatal("timeline moved when the banner hid")
	}
}

// jumpTarget picks a bound, measured row well away from the viewport's
// middle and the value that centres it.
func jumpTarget(t *testing.T, v *ChatView) (string, float64) {
	t.Helper()
	g := v.geom()
	key, target, best := "", 0.0, 0.0
	for k, w := range v.bound {
		if v.byKey[k].Msg == nil || !w.root.Mapped() {
			continue
		}
		b, ok := w.root.ComputeBounds(v.scroll)
		if !ok || b.Height() <= 0 || b.Y() < 0 {
			continue
		}
		tg := max(0, min(g.value+float64(b.Y())-(g.page-float64(b.Height()))/2, g.upper-g.page))
		if d := math.Abs(tg - g.value); d > best {
			key, target, best = k, tg, d
		}
	}
	if best <= 24 {
		t.Skipf("no row far enough from the middle (best %v)", best)
	}
	return key, target
}

// recordValues collects the adjustment values set until the returned stop
// runs.
func recordValues(v *ChatView) (*[]float64, func()) {
	var vals []float64
	h := v.adj.ConnectValueChanged(func() { vals = append(vals, v.adj.Value()) })
	return &vals, func() { v.adj.HandlerDisconnect(h) }
}

// With reduced motion a quote jump lands on its target in one step; with
// motion it eases there over motionPage.
func TestChatViewQuoteJumpReducedMotion(t *testing.T) {
	v := newPinnedChatView(t)
	steadyRow(t, v)
	withoutAnimations(t)
	key, target := jumpTarget(t, v)
	vals, stop := recordValues(v)
	v.revealAnimated(key)
	if v.Highlighted() != key {
		t.Fatal("jump not highlighted")
	}
	pumpUntil(t, "jump done", func() bool { return v.revealTick == 0 })
	stop()
	if len(*vals) == 0 {
		t.Fatal("the jump did not scroll")
	}
	if first := (*vals)[0]; math.Abs(first-target) > 1 {
		t.Fatalf("reduced motion: first step to %v, target %v (steps %v)", first, target, *vals)
	}
}

func TestChatViewQuoteJumpEases(t *testing.T) {
	v := newPinnedChatView(t)
	steadyRow(t, v)
	withAnimations(t)
	key, target := jumpTarget(t, v)
	start := v.adj.Value()
	vals, stop := recordValues(v)
	v.revealAnimated(key)
	pumpUntil(t, "jump done", func() bool { return v.revealTick == 0 })
	stop()
	if len(*vals) == 0 {
		t.Fatalf("jump did not move towards %v", target)
	}
	// Frames come as the compositor sends them: a loaded one may send none
	// mid-ease, so the steps are logged, not counted.
	mid := 0
	for _, x := range *vals {
		if math.Abs(x-start) > 1 && math.Abs(x-target) > 1 {
			mid++
		}
	}
	t.Logf("eased from %v to %v through %d intermediate values", start, target, mid)
}
