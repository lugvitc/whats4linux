// Excluded from -race builds; see sidebar_gtk_test.go for why.

//go:build !race

package gtkui

import (
	"context"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// stallTimers is a manual chatController.after: timers fire only when the
// test says so.
type stallTimers struct {
	pending []*stallTimer
}

type stallTimer struct {
	d       time.Duration
	f       func()
	stopped bool
}

func (s *stallTimers) after(d time.Duration, f func()) func() {
	tm := &stallTimer{d: d, f: f}
	s.pending = append(s.pending, tm)
	return func() { tm.stopped = true }
}

// live returns the stall watches neither fired nor stopped.
func (s *stallTimers) live() []*stallTimer {
	var out []*stallTimer
	for _, tm := range s.pending {
		if !tm.stopped && tm.f != nil && tm.d == pinStall {
			out = append(out, tm)
		}
	}
	return out
}

// fire runs the only live stall watch.
func (s *stallTimers) fire(t *testing.T) {
	t.Helper()
	live := s.live()
	if len(live) != 1 {
		t.Fatalf("%d live stall watches, want 1", len(live))
	}
	f := live[0].f
	live[0].f = nil
	f()
}

// newStalledChatView builds a chat view in no window: its list has no frame
// clock, so a pin's tick callback never runs, as for a hidden or occluded
// window whose compositor sends no frames.
func newStalledChatView(t *testing.T) (*ChatView, postQueue, *stallTimers) {
	t.Helper()
	testUI(t)
	isolateExtensions(t)
	q := make(postQueue, 64)
	c := &Context{
		Ctx:     context.Background(),
		Backend: newExtBackend(),
		Now:     func() time.Time { return extT0 },
		Dark:    func() bool { return false },
		Post:    q.post,
	}
	v := NewChatView(c)
	timers := &stallTimers{}
	v.ctl.after = timers.after
	return v, q, timers
}

// runUntilLoaded runs posted callbacks until the first page is in.
func runUntilLoaded(t *testing.T, v *ChatView, q postQueue) {
	t.Helper()
	for !v.ctl.loaded {
		q.runOne(t)
	}
}

func TestChatViewSettlesWithoutFrames(t *testing.T) {
	v, q, timers := newStalledChatView(t)
	v.Open(model.Chat{ID: "alice@s.whatsapp.net", Name: "Alice"})
	if v.Loaded() || v.tickID == 0 {
		t.Fatalf("loaded %v tick %d before the first page", v.Loaded(), v.tickID)
	}
	// The stall watch fires while the first page is in flight: not loaded,
	// so nothing settles and the watch ends.
	if live := timers.live(); len(live) != 1 || live[0].d != pinStall {
		t.Fatalf("stall watch not armed: %+v", live)
	}
	timers.fire(t)
	if v.settled || v.stall != nil {
		t.Fatalf("settled %v before the first page; watch %v", v.settled, v.stall != nil)
	}

	runUntilLoaded(t, v, q)
	if !v.ctl.loaded || len(v.rows) == 0 {
		t.Fatalf("first page not shown: loaded %v rows %d", v.ctl.loaded, len(v.rows))
	}
	if v.Loaded() {
		t.Fatal("loaded before the stall timeout")
	}
	timers.fire(t) // re-armed by the first page's pin; no frame came
	if !v.Loaded() {
		t.Fatal("not loaded after the frames stalled")
	}
	// The pin keeps waiting for frames and blocks paging until it ends.
	if v.tickID == 0 || v.pinning != pinFrames || v.stall != nil {
		t.Fatalf("pin tick %d pinning %d watch %v", v.tickID, v.pinning, v.stall != nil)
	}
	before := len(v.ctl.msgs)
	v.maybeLoadOlder()
	if v.ctl.loadingOlder || len(v.ctl.msgs) != before {
		t.Fatal("paged older history during a stalled pin")
	}
	if n := len(timers.live()); n != 0 {
		t.Fatalf("%d stall watches left running", n)
	}

	v.Close()
	if v.Loaded() || v.tickID != 0 || v.pinning != 0 || v.stall != nil {
		t.Fatalf("close kept loaded %v tick %d pinning %d watch %v", v.Loaded(), v.tickID, v.pinning, v.stall != nil)
	}
}

// A pin whose frames still come is not settled by the watch: it re-arms
// and the pin settles the view itself.
func TestChatViewStallWatchRearmsWhileFramesCome(t *testing.T) {
	v, q, timers := newStalledChatView(t)
	v.Open(model.Chat{ID: "alice@s.whatsapp.net", Name: "Alice"})
	runUntilLoaded(t, v, q)
	v.ticked = true // a frame ran since the watch was armed
	timers.fire(t)
	if v.settled {
		t.Fatal("settled while frames still come")
	}
	if live := timers.live(); len(live) != 1 || v.stall == nil || v.ticked {
		t.Fatalf("watch not re-armed: %d live, watch %v, ticked %v", len(live), v.stall != nil, v.ticked)
	}
	// A new pin (new message at the bottom) keeps the running watch.
	v.pinToBottom()
	if n := len(timers.live()); n != 1 {
		t.Fatalf("%d watches after a second pin", n)
	}
	v.Close()
	if n := len(timers.live()); n != 0 {
		t.Fatalf("%d stall watches left after close", n)
	}
}

// A JumpToMessage reveal ends the pin and its watch.
func TestChatViewRevealStopsStallWatch(t *testing.T) {
	v, q, timers := newStalledChatView(t)
	v.Open(model.Chat{ID: "alice@s.whatsapp.net", Name: "Alice"})
	runUntilLoaded(t, v, q)
	v.reveal(v.rows[len(v.rows)-1].Key)
	if !v.Loaded() || v.tickID != 0 || v.pinning != 0 || v.stall != nil {
		t.Fatalf("reveal: loaded %v tick %d pinning %d watch %v", v.Loaded(), v.tickID, v.pinning, v.stall != nil)
	}
	if n := len(timers.live()); n != 0 {
		t.Fatalf("%d stall watches left after reveal", n)
	}
	v.Close()
}

// A watch that fires after its pin ended (the tick won the race) does
// nothing.
func TestChatViewStallWatchAfterPinEnded(t *testing.T) {
	v, q, timers := newStalledChatView(t)
	v.Open(model.Chat{ID: "alice@s.whatsapp.net", Name: "Alice"})
	runUntilLoaded(t, v, q)
	live := timers.live()
	if len(live) != 1 {
		t.Fatalf("%d live stall watches", len(live))
	}
	v.list.RemoveTickCallback(v.tickID)
	v.tickID = 0
	v.stall = nil
	live[0].f()
	if v.settled || v.stall != nil {
		t.Fatalf("stale watch settled %v / re-armed %v", v.settled, v.stall != nil)
	}
	v.Close()
}
