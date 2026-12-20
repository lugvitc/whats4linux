// GTK display tests of scrolling the timeline with real GtkScrolledWindow
// scroll handling: wheel ticks, two-finger touchpad swipes and the kinetic
// deceleration after a swipe (see sidebar_gtk_test.go for why they skip
// -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

const scrollChat = "alice@s.whatsapp.net"

// scrollText gives message i one of four heights, so the list view works
// with rows of different (and, off screen, estimated) heights.
func scrollText(i int) string {
	switch {
	case i%11 == 0:
		return strings.Repeat("A long paragraph of text that wraps over several lines in the bubble. ", 6) + fmt.Sprint(i)
	case i%7 == 0:
		return fmt.Sprintf("line one %d\nline two\nline three\nline four", i)
	case i%3 == 0:
		return strings.Repeat("medium text ", 8) + fmt.Sprint(i)
	}
	return fmt.Sprintf("m%d", i)
}

// newScrollChatView opens a chat of n messages of varied heights (n must
// be several pages), settled at the bottom.
func newScrollChatView(t *testing.T, n int) *ChatView {
	t.Helper()
	return newScrollChatViewOn(t, n, func(b *extBackend) model.Backend { return b })
}

// slowOlderBackend answers requests for older pages after delay, as a
// database or the network does.
type slowOlderBackend struct {
	*extBackend
	delay time.Duration
}

func (b slowOlderBackend) FetchMessages(ctx context.Context, chatID string, limit int, before *model.Cursor) ([]model.Message, error) {
	if before != nil {
		time.Sleep(b.delay)
	}
	return b.extBackend.FetchMessages(ctx, chatID, limit, before)
}

// newScrollChatViewOn is newScrollChatView on the backend wrap makes of
// the fixture.
func newScrollChatViewOn(t *testing.T, n int, wrap func(*extBackend) model.Backend) *ChatView {
	t.Helper()
	testUI(t)
	b := newExtBackend()
	msgs := mkMsgs(scrollChat, n, extT0, "al")
	for i := range msgs {
		msgs[i].Text = scrollText(i)
		msgs[i].FromMe = i%4 == 1
	}
	b.msgs[scrollChat] = msgs
	c := &Context{Ctx: context.Background(), Backend: wrap(b), Now: func() time.Time { return extT0 },
		Dark: func() bool { return false }, Post: func(f func()) { coreglib.IdleAdd(f) }}
	v := NewChatView(c)
	useAppCSS(t, v.Root)
	win := gtk.NewWindow()
	win.SetDefaultSize(720, 520)
	win.SetChild(v.Root)
	win.Present()
	t.Cleanup(win.Destroy)
	pumpUntil(t, "window mapped", gtk.BaseWidget(v.Root).Mapped)
	v.Open(model.Chat{ID: scrollChat, Name: "Alice"})
	last := fmt.Sprintf("m_al%04d", n-1)
	pumpUntil(t, "chat settled", func() bool { return v.ctl.loaded && v.tickID == 0 && v.bound[last] != nil })
	pumpFor(300 * time.Millisecond)
	if v.adj.Upper() <= v.adj.PageSize()+loadOlderPx {
		t.Skipf("the first page fits the window (%v, page %v): nothing to scroll", v.adj.Upper(), v.adj.PageSize())
	}
	if gap := bottomGap(v); gap > 1 {
		t.Fatalf("not at the bottom after opening: %vpx below", gap)
	}
	return v
}

// scrollFeed feeds the scrolled window scroll events through GTK's own
// handlers, by emitting the signals of its scroll controllers in the order
// a real event runs them: the view's capture controller, then the scrolled
// window's capture controller (it handles the scrolls of a running
// two-finger swipe and "decelerate"), then its bubble controller (it
// starts the swipe and handles wheel ticks). See gtkscrolledwindow.c.
type scrollFeed struct {
	v               *ChatView
	ours            *coreglib.Object
	capture, bubble *coreglib.Object
}

func newScrollFeed(t *testing.T, v *ChatView) *scrollFeed {
	t.Helper()
	in := &scrollFeed{v: v, ours: coreglib.BaseObject(v.scrollCtl)}
	m := v.scroll.ObserveControllers()
	for i := uint(0); i < m.NItems(); i++ {
		c, ok := m.Item(i).Cast().(*gtk.EventControllerScroll)
		if !ok || coreglib.InternObject(c).Native() == in.ours.Native() {
			continue
		}
		if c.PropagationPhase() == gtk.PhaseCapture {
			in.capture = coreglib.BaseObject(c)
		} else {
			in.bubble = coreglib.BaseObject(c)
		}
	}
	if in.capture == nil || in.bubble == nil {
		t.Fatal("the scrolled window's scroll controllers were not found")
	}
	return in
}

// detent is GTK's wheel step in px: emitted deltas are in wheel units.
func (in *scrollFeed) detent() float64 { return math.Pow(in.v.adj.PageSize(), 2.0/3.0) }

// scroll is one scroll event of dy wheel units (negative = up).
func (in *scrollFeed) scroll(dy float64) {
	in.ours.Emit("scroll", 0.0, dy)
	if stop, _ := in.capture.Emit("scroll", 0.0, dy).(bool); !stop {
		in.bubble.Emit("scroll", 0.0, dy)
	}
}

// wheel is one mouse wheel tick (dir -1 = up).
func (in *scrollFeed) wheel(dir float64) { in.scroll(dir) }

// begin puts two fingers on the touchpad.
func (in *scrollFeed) begin() {
	in.ours.Emit("scroll-begin")
	in.capture.Emit("scroll-begin")
	in.bubble.Emit("scroll-begin")
}

// move moves the fingers by px pixels (negative = up).
func (in *scrollFeed) move(px float64) { in.scroll(px / in.detent()) }

// end lifts the fingers with velocity vel px/s (0 = no fling): GTK then
// decelerates on its own.
func (in *scrollFeed) end(vel float64) {
	in.ours.Emit("scroll-end")
	in.capture.Emit("scroll-end")
	if vel != 0 {
		in.capture.Emit("decelerate", 0.0, vel/in.detent())
	}
	in.bubble.Emit("scroll-end")
}

// swipe is a two-finger swipe of n events of px pixels each, gap apart,
// ending in a fling of vel px/s.
func (in *scrollFeed) swipe(n int, px float64, gap time.Duration, vel float64) {
	in.begin()
	for i := 0; i < n; i++ {
		in.move(px)
		pumpFor(gap)
	}
	in.end(vel)
}

// fling is a short swipe ending in a fling of vel px/s (negative = up).
func (in *scrollFeed) fling(vel float64) {
	in.swipe(6, math.Copysign(12, vel), 8*time.Millisecond, vel)
}

// scrollRest waits until the view stopped moving: its value has not
// changed for 300 ms in which the window really got frames (a window the
// compositor does not show gets none, and nothing scrolls it). It skips
// the test when the frames do not come.
func scrollRest(t *testing.T, v *ChatView) {
	t.Helper()
	frames := 0
	id := v.scroll.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		frames++
		return true
	})
	defer v.scroll.RemoveTickCallback(id)
	last, since, at, moves := v.adj.Value(), time.Now(), 0, 0
	for end := time.Now().Add(10 * time.Second); ; {
		pumpFor(20 * time.Millisecond)
		if cur := v.adj.Value(); math.Abs(cur-last) >= 0.5 {
			last, since, at = cur, time.Now(), frames
			moves++
		}
		if time.Since(since) >= 300*time.Millisecond && frames-at >= 6 {
			return
		}
		if time.Now().After(end) {
			if frames-at < 6 {
				t.Skipf("the window gets too few frames (%d in all): the compositor does not show it", frames)
			}
			t.Fatalf("the view kept moving: value %v after %d moves and %d frames", v.adj.Value(), moves, frames)
		}
	}
}

// scrolledUp is how far the view is from the end of the timeline, px.
func scrolledUp(v *ChatView) float64 { return bottomGap(v) }

// rowWatch records, each frame, which rows are on screen: a frame sharing
// no row with the one before it (while the view did not scroll a whole
// page) is the timeline jumping somewhere else.
type rowWatch struct {
	v       *ChatView
	id      uint
	prev    map[string]bool
	prevVal float64
	jumps   []string
}

func watchRows(t *testing.T, v *ChatView) *rowWatch {
	w := &rowWatch{v: v, prevVal: v.adj.Value()}
	w.id = v.scroll.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		cur := map[string]bool{}
		for key, r := range v.bound {
			if !r.root.Mapped() {
				continue
			}
			if b, ok := r.root.ComputeBounds(v.scroll); ok && b.Height() > 0 && b.Y()+b.Height() > 0 && float64(b.Y()) < v.adj.PageSize() {
				cur[key] = true
			}
		}
		shared := false
		for key := range cur {
			shared = shared || w.prev[key]
		}
		val := v.adj.Value()
		if len(w.prev) > 0 && len(cur) > 0 && !shared {
			w.jumps = append(w.jumps, fmt.Sprintf("value %.0f -> %.0f, %d rows loaded", w.prevVal, val, v.keys.NItems()))
		}
		w.prev, w.prevVal = cur, val
		return true
	})
	t.Cleanup(w.stop)
	return w
}

func (w *rowWatch) stop() {
	if w.id != 0 {
		w.v.scroll.RemoveTickCallback(w.id)
		w.id = 0
	}
}

// A fling up that reaches the top of the loaded history while it still
// decelerates loads the next page and keeps the reader's place. The
// scrolled window's deceleration writes its own position every frame, so
// it used to undo the list's re-anchoring after the page was prepended:
// the view landed on the top of the new page, which loaded the next one,
// and so on to the start of the chat.
func TestChatViewFlingIntoHistoryKeepsPlace(t *testing.T) {
	v := newScrollChatView(t, 12*chatPageSize)
	in := newScrollFeed(t, v)
	w := watchRows(t, v)
	// A fling of v px/s travels v/4 px (GTK's friction): one that surely
	// leaves the first page.
	first := v.adj.Upper()
	vel := 4 * (first + 600)
	in.fling(-vel)
	scrollRest(t, v)
	w.stop()
	if len(w.jumps) > 0 {
		t.Errorf("the timeline jumped %d times: %v", len(w.jumps), w.jumps)
	}
	if n := v.keys.NItems(); n <= chatPageSize+1 {
		t.Fatalf("the fling loaded no older page (%d rows)", n)
	}
	// It ends about where the fling leads, not at the start of the chat.
	if up, most := scrolledUp(v), 1.5*vel/4; up > most {
		t.Errorf("a fling of about %.0f px left the view %.0f px up, with %d rows loaded", vel/4, up, v.keys.NItems())
	}
	if up := scrolledUp(v); up < first-v.adj.PageSize() {
		t.Errorf("the fling stopped %.0f px up, inside the first page (%.0f px)", up, first)
	}
	if v.adj.Value() < 1 && v.ctl.canLoadOlder() {
		t.Errorf("the view ended at the very top of %d rows with more history to load", v.keys.NItems())
	}
}

// Repeated swipes up, each landing while the last still decelerates, read
// back through history page by page without the timeline jumping.
func TestChatViewRepeatedFlingsKeepPlace(t *testing.T) {
	v := newScrollChatView(t, 16*chatPageSize)
	in := newScrollFeed(t, v)
	w := watchRows(t, v)
	const flings, vel = 6, 5000.0
	for i := 0; i < flings; i++ {
		in.fling(-vel)
		pumpFor(450 * time.Millisecond)
	}
	scrollRest(t, v)
	w.stop()
	if len(w.jumps) > 0 {
		t.Errorf("the timeline jumped %d times: %v", len(w.jumps), w.jumps)
	}
	// Each fling travels about vel/4 px (and its swipe 72 px); GTK adds
	// part of the running fling's speed to the next one, so allow for
	// more, but nothing like the whole history.
	if up, most := scrolledUp(v), 2.5*flings*(vel/4+72); up > most {
		t.Errorf("%d flings of about %.0f px left the view %.0f px up, with %d rows loaded", flings, vel/4, up, v.keys.NItems())
	}
	if v.adj.Value() < 1 && v.ctl.canLoadOlder() {
		t.Errorf("the view ended at the very top of %d rows with more history to load", v.keys.NItems())
	}
}

// The fingers stay on the touchpad through a page load: the view keeps
// following them.
func TestChatViewFingerScrollThroughPaging(t *testing.T) {
	v := newScrollChatView(t, 8*chatPageSize)
	in := newScrollFeed(t, v)
	w := watchRows(t, v)
	in.begin()
	for i := 0; i < 400 && v.keys.NItems() <= chatPageSize+1; i++ {
		in.move(-20)
		pumpFor(8 * time.Millisecond)
	}
	for i := 0; i < 30; i++ {
		in.move(-20)
		pumpFor(8 * time.Millisecond)
	}
	in.end(0)
	scrollRest(t, v)
	w.stop()
	if len(w.jumps) > 0 {
		t.Errorf("the timeline jumped %d times: %v", len(w.jumps), w.jumps)
	}
	if n := v.keys.NItems(); n != 2*chatPageSize+1 {
		t.Errorf("scrolling just past the first page loaded %d rows, want one more page", n)
	}
}

// Reaching the paging threshold loads one page: the next waits until the
// list has laid the page out and moved the view down by its height. The
// adjustment still shows the old, small value right after the rows are
// added, which used to load a second page at once.
func TestChatViewWheelLoadsOnePageAtATime(t *testing.T) {
	v := newScrollChatView(t, 8*chatPageSize)
	in := newScrollFeed(t, v)
	w := watchRows(t, v)
	for i := 0; i < 200 && v.keys.NItems() <= chatPageSize+1; i++ {
		in.wheel(-1)
		pumpFor(25 * time.Millisecond)
	}
	scrollRest(t, v)
	w.stop()
	if n := v.keys.NItems(); n != 2*chatPageSize+1 {
		t.Errorf("crossing the threshold once loaded %d rows, want one more page (%d)", n, 2*chatPageSize+1)
	}
	if len(w.jumps) > 0 {
		t.Errorf("the timeline jumped %d times: %v", len(w.jumps), w.jumps)
	}
	if v.adj.Value() < loadOlderPx {
		t.Errorf("the view was not kept in place: value %v", v.adj.Value())
	}
}

// scrollTyping turns the typing indicator on or off.
func scrollTyping(v *ChatView, active bool) {
	v.ctl.typing.Apply(model.Event{Type: model.EventTyping, SenderID: scrollChat, Typing: active}, v.ctl.now())
	v.updateTypingBubble()
}

// The user starts scrolling up from the bottom while the typing indicator
// slides in: their scroll wins. Following the bottom used to push the view
// back to the end on every frame of the slide, against each scroll event.
func TestChatViewSwipeUpDuringTypingSlide(t *testing.T) {
	v := newScrollChatView(t, 4*chatPageSize)
	in := newScrollFeed(t, v)
	scrollTyping(v, true)
	pumpFor(30 * time.Millisecond) // the list's margin is still sliding
	in.begin()
	var pushed []string
	last := v.adj.Value()
	for i := 0; i < 40; i++ {
		in.move(-4)
		pumpFor(8 * time.Millisecond)
		if cur := v.adj.Value(); cur > last+0.5 {
			pushed = append(pushed, fmt.Sprintf("event %d: %.1f -> %.1f", i, last, cur))
		}
		last = v.adj.Value()
	}
	in.end(0)
	scrollRest(t, v)
	if len(pushed) > 0 {
		t.Errorf("the view moved down against the swipe up %d times: %v", len(pushed), pushed)
	}
	if v.stick {
		t.Error("the view follows the bottom after the user scrolled 160 px up")
	}
}

// scrollArrive delivers a new incoming message.
func scrollArrive(v *ChatView, id string) {
	v.Apply(model.Event{Type: model.EventNewMessage, ChatID: scrollChat, Message: &model.Message{
		ID: id, ChatID: scrollChat, SenderID: scrollChat, At: extT0.Add(time.Minute),
		Kind: model.KindText, Text: "a new message arrives\nwith two lines", Status: model.StatusDelivered}})
}

// A message arriving while the user flicks up from the bottom does not
// pull the view back down, even though it is still within atBottomPx.
func TestChatViewFlickUpNotPulledBackByArrival(t *testing.T) {
	v := newScrollChatView(t, 4*chatPageSize)
	in := newScrollFeed(t, v)
	in.swipe(5, -3, 8*time.Millisecond, -700) // 15 px, then a fling of about 175 px
	scrollArrive(v, "new1")
	scrollRest(t, v)
	if v.byKey["m_new1"].Key == "" {
		t.Fatal("the new message was not added")
	}
	if gap := bottomGap(v); gap < atBottomPx {
		t.Errorf("the view was pulled back to the bottom: %.0f px below", gap)
	}
	if v.stick {
		t.Error("the view follows the bottom while the user scrolls up")
	}
}

// At rest within atBottomPx of the bottom the view still follows: a
// message arriving after the user's scroll came to rest there is shown.
func TestChatViewFollowsAgainAtRestNearBottom(t *testing.T) {
	v := newScrollChatView(t, 4*chatPageSize)
	in := newScrollFeed(t, v)
	in.swipe(5, -3, 8*time.Millisecond, 0) // 15 px up, no fling
	scrollRest(t, v)
	if gap := bottomGap(v); gap < 5 || gap > atBottomPx {
		t.Fatalf("setup: %.0f px below, want a small gap", gap)
	}
	pumpFor(leaveIdle + 100*time.Millisecond)
	scrollArrive(v, "new1")
	pumpUntil(t, "new message bound", func() bool { return v.bound["m_new1"] != nil })
	scrollRest(t, v)
	if gap := bottomGap(v); gap > 1 {
		t.Errorf("the view did not follow the new message: %.0f px below", gap)
	}
}

// Scrolling back down to the end follows again at once.
func TestChatViewFollowsAfterScrollingBackToEnd(t *testing.T) {
	v := newScrollChatView(t, 4*chatPageSize)
	in := newScrollFeed(t, v)
	in.wheel(-1)
	pumpFor(30 * time.Millisecond)
	if v.stick {
		t.Fatal("setup: the view follows after a wheel tick up")
	}
	in.wheel(1)
	in.wheel(1)
	pumpFor(30 * time.Millisecond)
	if gap := bottomGap(v); gap > 1 {
		t.Fatalf("setup: %.0f px below after scrolling down", gap)
	}
	scrollArrive(v, "new1")
	pumpUntil(t, "new message bound", func() bool { return v.bound["m_new1"] != nil })
	scrollRest(t, v)
	if gap := bottomGap(v); gap > 1 {
		t.Errorf("the view did not follow the new message: %.0f px below", gap)
	}
}

// A fast fling reaches the top of the loaded history before the next page
// arrives: it does not die there. Once the page is in, the fling goes on
// into it with the speed it has left.
func TestChatViewFlingResumesAfterLatePage(t *testing.T) {
	v := newScrollChatViewOn(t, 12*chatPageSize, func(b *extBackend) model.Backend {
		return slowOlderBackend{b, 120 * time.Millisecond}
	})
	in := newScrollFeed(t, v)
	w := watchRows(t, v)
	first := v.adj.Upper()
	in.fling(-4 * (first + 600))
	pumpUntil(t, "the fling to stop at the top", func() bool { return v.adj.Value() < 1 })
	if n := v.keys.NItems(); n > chatPageSize+1 {
		t.Skipf("the page arrived before the fling reached the top (%d rows)", n)
	}
	pumpUntil(t, "the older page", func() bool { return v.keys.NItems() > chatPageSize+1 && v.adj.Upper() > first+1 })
	added := v.adj.Upper() - first // where the list keeps the reader: this far down
	scrollRest(t, v)
	w.stop()
	if len(w.jumps) > 0 {
		t.Errorf("the timeline jumped %d times: %v", len(w.jumps), w.jumps)
	}
	if up := added - v.adj.Value(); up < 100 {
		t.Errorf("the fling did not go on into the new page: it moved %.0f px up from where the page left it", up)
	}
	if v.adj.Value() < 1 && v.ctl.canLoadOlder() && v.keys.NItems() > 4*chatPageSize {
		t.Errorf("the view ended at the very top of %d rows", v.keys.NItems())
	}
}

// Dragging the scrollbar (or the timeline, by touch) to the top is not a
// fling: when the page comes in, the view stays where the drag left it.
func TestChatViewDragToTopIsNotAFling(t *testing.T) {
	v := newScrollChatView(t, 8*chatPageSize)
	w := watchRows(t, v)
	drag := coreglib.BaseObject(v.timelineDrag)
	drag.Emit("drag-begin", 0.0, 0.0)
	if !v.userScroll.dragging {
		t.Fatal("setup: the drag was not seen")
	}
	for v.adj.Value() > 60 && v.keys.NItems() <= chatPageSize+1 {
		v.adj.SetValue(max(v.adj.Value()-40, 0))
		pumpFor(8 * time.Millisecond)
	}
	pumpUntil(t, "the older page", func() bool { return v.keys.NItems() > chatPageSize+1 })
	if v.userScroll.carryTick != 0 {
		t.Error("a drag was carried on as a fling")
	}
	drag.Emit("drag-end", 0.0, 0.0)
	if v.userScroll.dragging {
		t.Error("the drag did not end")
	}
	scrollRest(t, v)
	w.stop()
	if len(w.jumps) > 0 {
		t.Errorf("the timeline jumped %d times: %v", len(w.jumps), w.jumps)
	}
	if n := v.keys.NItems(); n != 2*chatPageSize+1 {
		t.Errorf("the drag loaded %d rows, want one more page", n)
	}
	if v.adj.Value() < loadOlderPx {
		t.Errorf("the view was not kept in place: value %v", v.adj.Value())
	}
}

// Keys that scroll up leave the bottom like a scroll does; keys that
// scroll down end that.
func TestChatViewScrollKeysLeaveTheBottom(t *testing.T) {
	v := newScrollChatView(t, 4*chatPageSize)
	for _, key := range []uint{gdk.KEY_Up, gdk.KEY_Page_Up, gdk.KEY_Home, gdk.KEY_KP_Up, gdk.KEY_KP_Page_Up, gdk.KEY_KP_Home} {
		v.userScroll.leaving, v.stick = false, true
		if v.timelineKey(key) {
			t.Errorf("key %#x was consumed", key)
		}
		if !v.isLeaving() || v.stick {
			t.Errorf("key %#x: leaving %v stick %v", key, v.userScroll.leaving, v.stick)
		}
	}
	for _, key := range []uint{gdk.KEY_Down, gdk.KEY_Page_Down, gdk.KEY_End, gdk.KEY_KP_Down, gdk.KEY_KP_Page_Down, gdk.KEY_KP_End} {
		v.userScroll.leaving, v.userScroll.leftAt = true, time.Now()
		v.timelineKey(key)
		if v.isLeaving() {
			t.Errorf("key %#x: still leaving", key)
		}
	}
	v.userScroll.leaving, v.userScroll.leftAt = true, time.Now()
	v.timelineKey(gdk.KEY_a)
	if !v.isLeaving() {
		t.Error("a key that does not scroll ended leaving")
	}
	// Leaving ends by itself once the view has been still for leaveIdle.
	v.userScroll.leftAt = time.Now().Add(-leaveIdle - time.Millisecond)
	if v.isLeaving() {
		t.Error("still leaving after leaveIdle")
	}
	if !v.stick {
		t.Error("at rest at the bottom the view follows again")
	}
}

// With animations off a fling is not carried on (nothing of the view's
// own moves over time); the page still keeps the reader's place.
func TestChatViewFlingIntoHistoryReducedMotion(t *testing.T) {
	v := newScrollChatView(t, 12*chatPageSize)
	withoutAnimations(t)
	in := newScrollFeed(t, v)
	w := watchRows(t, v)
	first := v.adj.Upper()
	carried := false
	id := v.scroll.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		carried = carried || v.userScroll.carryTick != 0
		return true
	})
	in.fling(-4 * (first + 600))
	scrollRest(t, v)
	v.scroll.RemoveTickCallback(id)
	w.stop()
	if carried {
		t.Error("a fling was carried on with animations off")
	}
	if len(w.jumps) > 0 {
		t.Errorf("the timeline jumped %d times: %v", len(w.jumps), w.jumps)
	}
	if n := v.keys.NItems(); n > 3*chatPageSize+1 {
		t.Errorf("one fling loaded %d rows", n)
	}
}

// Opening another chat forgets the user's scrolling of the last one.
func TestChatViewResetForgetsUserScroll(t *testing.T) {
	v := newScrollChatView(t, 4*chatPageSize)
	in := newScrollFeed(t, v)
	in.wheel(-1)
	v.carry(-3000)
	if !v.userScroll.leaving || v.userScroll.carryTick == 0 {
		t.Fatal("setup: not leaving with a carry")
	}
	v.Open(model.Chat{ID: "grp@g.us", Name: "Group"})
	if v.userScroll.leaving || v.userScroll.carryTick != 0 || v.userScroll.carryVel != 0 {
		t.Errorf("after opening another chat: %+v", v.userScroll)
	}
	// A scroll of the user ends a carry too.
	v.carry(-3000)
	in.wheel(1)
	if v.userScroll.carryTick != 0 {
		t.Error("a wheel tick did not end the carry")
	}
	v.carry(-3000)
	in.begin()
	if v.userScroll.carryTick != 0 || !v.userScroll.fingers {
		t.Error("fingers on the touchpad did not end the carry")
	}
	in.end(0)
	if v.userScroll.fingers {
		t.Error("fingers still down after the swipe")
	}
}
