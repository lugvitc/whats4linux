// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"math"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Rows growing in place (a reaction pill, a link preview's poster, a
// picture or a quote resolving) keep a view that was at the bottom at the
// bottom; a view the user scrolled up does not move.

const aliceLast = "al0249" // newest of newExtBackend's alice messages

// newPinnedChatView shows alice's chat in a window, settled at the bottom.
func newPinnedChatView(t *testing.T) *ChatView {
	t.Helper()
	testUI(t)
	c := &Context{Ctx: context.Background(), Backend: newExtBackend(), Now: func() time.Time { return extT0 },
		Dark: func() bool { return false }, Post: func(f func()) { coreglib.IdleAdd(f) }}
	v := NewChatView(c)
	useAppCSS(t, v.Root)
	win := showInWindow(t, v.Root)
	t.Cleanup(win.Destroy)
	v.Open(model.Chat{ID: "alice@s.whatsapp.net", Name: "Alice"})
	pumpUntil(t, "alice settled", func() bool { return v.ctl.loaded && v.tickID == 0 && v.bound["m_"+aliceLast] != nil })
	pumpFor(150 * time.Millisecond)
	if v.adj.Upper() <= v.adj.PageSize() {
		t.Skipf("the chat fits the window (%v <= %v): nothing to scroll", v.adj.Upper(), v.adj.PageSize())
	}
	if gap := bottomGap(v); gap > 1 {
		t.Fatalf("not at the bottom after opening: %vpx below", gap)
	}
	return v
}

// bottomGap is how far the content's end lies below the viewport (px).
func bottomGap(v *ChatView) float64 {
	return v.adj.Upper() - (v.adj.Value() + v.adj.PageSize())
}

// screenRow is a row on screen and its top in the scrolled window.
type screenRow struct {
	key string
	y   float32
}

// midRow is the bound row nearest the middle of the viewport.
func midRow(t *testing.T, v *ChatView) screenRow {
	t.Helper()
	mid := float32(v.scroll.Height()) / 2
	best, bestD := screenRow{}, float32(math.MaxFloat32)
	for key, w := range v.bound {
		b, ok := w.root.ComputeBounds(v.scroll)
		if !ok || !w.root.Mapped() || b.Height() <= 0 {
			continue
		}
		if d := float32(math.Abs(float64(b.Y() + b.Height()/2 - mid))); d < bestD {
			best, bestD = screenRow{key, b.Y()}, d
		}
	}
	if best.key == "" {
		t.Fatal("no row on screen")
	}
	return best
}

// steadyRow waits until the view stops moving on its own (after a
// programmatic scroll GtkListView may still shift the rows for a few
// frames while it measures them; under load that takes a while) and
// returns the middle row then: its position is unchanged over three
// samples 60 ms apart.
func steadyRow(t *testing.T, v *ChatView) screenRow {
	t.Helper()
	r, still := midRow(t, v), 0
	for deadline := time.Now().Add(5 * time.Second); still < 3; {
		if time.Now().After(deadline) {
			t.Fatalf("the view kept moving (row %s at y %v)", r.key, r.y)
		}
		pumpFor(60 * time.Millisecond)
		next := midRow(t, v)
		if next.key == r.key && math.Abs(float64(next.y-r.y)) < 0.5 {
			still++
		} else {
			r, still = next, 0
		}
	}
	return r
}

// notPinned fails if a view that does not follow the bottom was moved
// there: keepBottom only ever scrolls to the very end (value = upper -
// page), so a snap shows as the gap closing and following turning on.
// Neither the adjustment value nor a row's position on screen is
// compared: GtkListView re-estimates unmeasured row heights and
// re-anchors on its own (traced: a GTK "changed" with the same upper moved
// the value by ~220 px with following off, no snap, no splice; in about
// 1 run in 12 the rows moved on screen with it), so both can move without
// keepBottom. How far the middle row moved is logged.
func notPinned(t *testing.T, v *ChatView, r screenRow, what string) {
	t.Helper()
	if v.stick {
		t.Fatalf("%s: the view follows the bottom again", what)
	}
	if gap := bottomGap(v); gap <= atBottomPx {
		t.Fatalf("%s: view snapped to the bottom (gap %v)", what, gap)
	}
	if w := v.bound[r.key]; w != nil {
		if b, ok := w.root.ComputeBounds(v.scroll); ok && math.Abs(float64(b.Y()-r.y)) > 2 {
			t.Logf("%s: row %s moved on screen from y %v to %v (GtkListView re-anchored; gap %v)", what, r.key, r.y, b.Y(), bottomGap(v))
		}
	}
}

// react adds a reaction to message id, as a live EventReaction does.
func react(v *ChatView, id string) {
	v.c.host().UpdateMessage(v.ChatID(), id, func(m model.Message) model.Message {
		m.Reactions = &model.ReactionSet{Items: []model.Reaction{{SenderID: "bob@s.whatsapp.net", Emoji: "👍"}}}
		return m
	})
}

// growLast reacts to the newest message and waits until its row grew.
func growLast(t *testing.T, v *ChatView) {
	t.Helper()
	upper := v.adj.Upper()
	react(v, aliceLast)
	pumpUntil(t, "row grew", func() bool { return v.adj.Upper() > upper })
	pumpFor(150 * time.Millisecond) // later layouts and corrections
}

func TestChatViewStaysAtBottomWhenLastRowGrows(t *testing.T) {
	v := newPinnedChatView(t)
	growLast(t, v)
	if gap := bottomGap(v); gap > 1 {
		t.Fatalf("view left the bottom when the last row grew: its end is %vpx below", gap)
	}
	// Again, from the new bottom: every growth is followed.
	upper := v.adj.Upper()
	v.c.host().UpdateMessage(v.ChatID(), aliceLast, func(m model.Message) model.Message {
		m.Reactions = &model.ReactionSet{Items: []model.Reaction{
			{SenderID: "bob@s.whatsapp.net", Emoji: "👍"}, {SenderID: "carol@s.whatsapp.net", Emoji: "😂"}}}
		m.Text = "a much longer text now, long enough to wrap onto a few more lines of the bubble " +
			"so that the row grows again by more than the at-bottom tolerance of the view"
		m.Edited = true
		return m
	})
	pumpUntil(t, "row grew again", func() bool { return v.adj.Upper() > upper })
	pumpFor(150 * time.Millisecond)
	if gap := bottomGap(v); gap > 1 {
		t.Fatalf("view left the bottom on the second growth: %vpx below", gap)
	}
}

func TestChatViewScrolledUpDoesNotJumpWhenLastRowGrows(t *testing.T) {
	v := newPinnedChatView(t)
	target := math.Floor((v.adj.Upper() - v.adj.PageSize()) / 2)
	v.adj.SetValue(target)
	pumpFor(150 * time.Millisecond)
	if bottomGap(v) <= atBottomPx {
		t.Fatalf("scrolling up left the view at the bottom (gap %v)", bottomGap(v))
	}
	r := steadyRow(t, v)
	growLast(t, v)
	notPinned(t, v, r, "scrolled-up view, last row grew")
}

// A view scrolled back down to the bottom by the user follows again.
func TestChatViewFollowsAgainAfterScrollingBackDown(t *testing.T) {
	v := newPinnedChatView(t)
	v.adj.SetValue(0)
	pumpFor(100 * time.Millisecond)
	v.adj.SetValue(v.adj.Upper() - v.adj.PageSize())
	pumpFor(100 * time.Millisecond)
	growLast(t, v)
	if gap := bottomGap(v); gap > 1 {
		t.Fatalf("view scrolled back to the bottom did not follow: %vpx below", gap)
	}
}

// A jump to an older message (JumpToMessage) is not undone when the last
// row then grows.
func TestChatViewRevealDoesNotSnapBack(t *testing.T) {
	v := newPinnedChatView(t)
	// A row in the middle: near the top, older history would page in and
	// move the value legitimately.
	key := v.rows[len(v.rows)/2].Key
	v.reveal(key)
	pumpFor(150 * time.Millisecond)
	if bottomGap(v) <= atBottomPx || v.adj.Value() < loadOlderPx {
		t.Skipf("revealed row not in the middle (value %v, gap %v)", v.adj.Value(), bottomGap(v))
	}
	r := steadyRow(t, v)
	growLast(t, v)
	notPinned(t, v, r, "revealed view, last row grew")
}

// A row growing on its own, with no update from the controller (a part's
// poster, picture or quote finishing loading), is followed too.
func TestChatViewStaysAtBottomWhenRowGrowsAsync(t *testing.T) {
	v := newPinnedChatView(t)
	upper := v.adj.Upper()
	spacer := v.bound["m_"+aliceLast].bubble
	spacer.SetSizeRequest(-1, spacer.Height()+120) // what an image arriving does
	pumpUntil(t, "row grew", func() bool { return v.adj.Upper() > upper })
	pumpFor(150 * time.Millisecond)
	if gap := bottomGap(v); gap > 1 {
		t.Fatalf("view left the bottom when a row grew by itself: %vpx below", gap)
	}
}

// A shrinking viewport (the reply bar opening above the composer) keeps a
// view at the bottom there.
func TestChatViewStaysAtBottomWhenViewportShrinks(t *testing.T) {
	v := newPinnedChatView(t)
	page := v.adj.PageSize()
	v.input.root.SetSizeRequest(-1, v.input.root.Height()+80)
	pumpUntil(t, "viewport shrank", func() bool { return v.adj.PageSize() < page })
	pumpFor(150 * time.Millisecond)
	if gap := bottomGap(v); gap > 1 {
		t.Fatalf("view left the bottom when the viewport shrank: %vpx below", gap)
	}
}

// Scrolling up in one chat does not carry over: the next chat opens at
// the bottom and follows its growing rows again.
func TestChatViewFollowsAfterSwitchFromScrolledUpChat(t *testing.T) {
	testUI(t)
	be := newExtBackend()
	const other = "grp@g.us"
	be.msgs[other] = mkMsgs(other, 60, extT0, "gr")
	c := &Context{Ctx: context.Background(), Backend: be, Now: func() time.Time { return extT0 },
		Dark: func() bool { return false }, Post: func(f func()) { coreglib.IdleAdd(f) }}
	v := NewChatView(c)
	win := showInWindow(t, v.Root)
	t.Cleanup(win.Destroy)
	v.Open(model.Chat{ID: "alice@s.whatsapp.net", Name: "Alice"})
	pumpUntil(t, "alice settled", func() bool { return v.ctl.loaded && v.tickID == 0 && v.bound["m_"+aliceLast] != nil })
	v.adj.SetValue(math.Floor((v.adj.Upper() - v.adj.PageSize()) / 2))
	pumpFor(100 * time.Millisecond)
	if v.stick {
		t.Fatal("still following after scrolling up")
	}

	last := "gr0059"
	v.Open(model.Chat{ID: other, Name: "Group", Kind: model.ChatGroup})
	pumpUntil(t, "group settled", func() bool { return v.ctl.loaded && v.tickID == 0 && v.bound["m_"+last] != nil })
	pumpFor(150 * time.Millisecond)
	if v.adj.Upper() <= v.adj.PageSize() {
		t.Skip("the group fits the window")
	}
	if !v.stick || bottomGap(v) > 1 {
		t.Fatalf("switched chat not following the bottom: stick %v gap %v", v.stick, bottomGap(v))
	}
	upper := v.adj.Upper()
	react(v, last)
	pumpUntil(t, "row grew", func() bool { return v.adj.Upper() > upper })
	pumpFor(150 * time.Millisecond)
	if gap := bottomGap(v); gap > 1 {
		t.Fatalf("switched chat left the bottom when its last row grew: %vpx below", gap)
	}
}

func TestChatViewTypingSlide(t *testing.T) {
	v := newPinnedChatView(t)
	v.ctl.typing.Group = true
	typing := func(active bool) {
		v.ctl.typing.Apply(model.Event{Type: model.EventTyping, SenderID: "alice@s.whatsapp.net", Typing: active}, v.ctl.now())
		v.updateTypingBubble()
	}

	full, page := v.scroll.Height(), v.adj.PageSize()
	if b, ok := v.input.root.ComputeBounds(v.scroll); !ok || math.Abs(float64(b.Y())-float64(full)) > 0.5 {
		t.Fatal("the bottom scroll effect should meet the composer")
	}
	// Check the viewport through the transition, including on desktops
	// where GTK is configured to finish animations immediately.
	for _, active := range []bool{true, false} {
		typing(active)
		pumpUntil(t, "typing row to settle", func() bool {
			if gap := bottomGap(v); math.Abs(gap) > 1 {
				t.Fatalf("typing=%v: gap below last message %v", active, gap)
			}
			h := v.typingBubble.Height()
			if h > 0 && v.typingAvatars[0].id == "" && v.typingBubble.ChildRevealed() {
				t.Fatal("avatar removed before the typing row collapsed")
			}
			return v.typingBubble.ChildRevealed() == active && (h > 0) == active && v.scroll.Height() == full && v.adj.PageSize()+float64(h) == page
		})
	}
	if v.typingAvatars[0].id != "" {
		t.Fatal("hidden avatar still bound")
	}

	v.adj.SetValue(math.Floor((v.adj.Upper() - v.adj.PageSize()) / 2))
	r := steadyRow(t, v)
	typing(true)
	pumpUntil(t, "typing above history", v.typingBubble.ChildRevealed)
	if !v.typingBubble.HasCSSClass("floating") || v.list.HasCSSClass("with-typing") || v.scroll.Height() != full {
		t.Fatal("typing did not float above history")
	}
	if b, ok := v.typingBubble.ComputeBounds(v.scroll); !ok || b.Y() >= float32(full) || v.typingBubble.CanTarget() {
		t.Fatal("typing must overlay the messages and let input through")
	}
	notPinned(t, v, r, "typing in history")
	v.returnToLatest()
	pumpUntil(t, "typing after returning to latest", func() bool { return v.adj.PageSize() < page })
	if v.typingBubble.HasCSSClass("floating") || v.scroll.Height() != full {
		t.Fatal("typing did not make room for the last message")
	}
	typing(false)
	typing(true)
	pumpUntil(t, "typing resumed", v.typingBubble.ChildRevealed)
	if v.typingAvatars[0].id == "" || math.Abs(bottomGap(v)) > 1 {
		t.Fatal("resuming typing lost the avatar or bottom position")
	}
}

// Moving just outside the follow distance collapses the typing margin.
// GTK re-anchors the list while the margin animates, which can take the
// gap back inside the follow distance without a scroll back to the end.
func TestChatViewTypingNearBottom(t *testing.T) {
	v := newPinnedChatView(t)
	v.ctl.typing.Group = true
	page := v.adj.PageSize()
	v.ctl.typing.Apply(model.Event{Type: model.EventTyping, SenderID: "alice@s.whatsapp.net", Typing: true}, v.ctl.now())
	v.updateTypingBubble()
	ready := func() bool {
		return v.typingBubble.ChildRevealed() && v.adj.PageSize() < page &&
			v.adj.PageSize()+float64(v.typingBubble.Height()) == page && bottomGap(v) <= 1
	}
	pumpUntil(t, "typing at the bottom", ready)

	// Once floating, the pill must stay floating through every frame of
	// the transition, even if another presence update arrives.
	resumed := false
	v.list.NotifyProperty("css-classes", func() {
		if v.list.HasCSSClass("with-typing") {
			resumed = true
		}
	})
	checkFloat := func() {
		t.Helper()
		pumpFor(300 * time.Millisecond)
		if resumed || v.list.HasCSSClass("with-typing") || v.stick || v.adj.PageSize() != page {
			t.Fatalf("typing resumed following above the end: gap=%v page=%v", bottomGap(v), v.adj.PageSize())
		}
	}
	v.adj.SetValue(v.adj.Upper() - v.adj.PageSize() - atBottomPx - 1)
	v.adj.SetValue(v.adj.Upper() - v.adj.PageSize() - atBottomPx + 1)
	v.updateTypingBubble()
	checkFloat()
	v.adj.SetValue(v.adj.Upper() - v.adj.PageSize())
	pumpUntil(t, "typing after scrolling to the end", ready)

	// Jump to a message that centres just beyond the follow distance.
	// Pick by geometry so this exercises different font and window sizes.
	var key string
	best := math.MaxFloat64
	for k, w := range v.bound {
		b, ok := w.root.ComputeBounds(v.scroll)
		if !ok || !w.root.Mapped() || b.Height() <= 0 {
			continue
		}
		gap := v.adj.PageSize()/2 - float64(b.Y()+b.Height()/2)
		if gap > atBottomPx && gap < best {
			key, best = k, gap
		}
	}
	if key == "" {
		t.Fatal("no visible row for quote jump")
	}
	resumed = false
	v.reveal(key)
	pumpUntil(t, "quote centred", func() bool { return v.revealTick == 0 })
	checkFloat()
	if v.Highlighted() != key {
		t.Fatal("quote lost its highlight")
	}
	v.returnToLatest()
	pumpUntil(t, "typing after returning to latest", ready)
}

// A swipe past the bottom starts the same GTK deceleration as a wheel
// overshoot. A quote jump must take over even while the glow is fading.
func TestChatViewRevealDuringOvershoot(t *testing.T) {
	v := newPinnedChatView(t)
	controllers := v.scroll.ObserveControllers()
	var swipe *gtk.GestureSwipe
	for i := uint(0); i < controllers.NItems(); i++ {
		if s, ok := controllers.Item(i).Cast().(*gtk.GestureSwipe); ok {
			swipe = s
			break
		}
	}
	if swipe == nil {
		t.Fatal("missing scrolled window swipe gesture")
	}
	swipe.Emit("swipe", 0.0, -2800.0)
	pumpFor(45 * time.Millisecond)
	left, bounced := false, false
	v.adj.ConnectValueChanged(func() {
		if bottomGap(v) > atBottomPx {
			left = true
		} else if left {
			bounced = true
		}
	})
	key := v.rows[len(v.rows)/2].Key
	v.reveal(key)
	pumpUntil(t, "jump to quote", func() bool { return v.revealTick == 0 })
	pumpFor(300 * time.Millisecond)
	if !left || bounced || bottomGap(v) <= atBottomPx || v.Highlighted() != key {
		t.Fatalf("quote jump during overshoot: left=%v bounced=%v gap=%v highlight=%q", left, bounced, bottomGap(v), v.Highlighted())
	}
	if !v.scroll.KineticScrolling() {
		t.Fatal("jump disabled kinetic scrolling")
	}
}
