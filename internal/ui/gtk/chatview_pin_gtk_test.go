// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"math"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"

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
	before := v.adj.Value()
	if bottomGap(v) <= atBottomPx {
		t.Fatalf("scrolling up left the view at the bottom (gap %v)", bottomGap(v))
	}
	growLast(t, v)
	if got := v.adj.Value(); math.Abs(got-before) > 1 {
		t.Fatalf("scrolled-up view moved from %v to %v when the last row grew", before, got)
	}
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
	before := v.adj.Value()
	if bottomGap(v) <= atBottomPx || before < loadOlderPx {
		t.Skipf("revealed row not in the middle (value %v, gap %v)", before, bottomGap(v))
	}
	growLast(t, v)
	if got := v.adj.Value(); math.Abs(got-before) > 1 {
		t.Fatalf("revealed view moved from %v to %v when the last row grew", before, got)
	}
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
