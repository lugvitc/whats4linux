// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"slices"
	"sort"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// windowExtBackend adds model.MessageWindower to extBackend.
type windowExtBackend struct{ *extBackend }

func (b windowExtBackend) history(chatID string) []model.Message {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.msgs[chatID])
}

func (b windowExtBackend) MessagesAround(_ context.Context, chatID, id string, radius int) ([]model.Message, bool, bool, error) {
	all := b.history(chatID)
	i := slices.IndexFunc(all, func(m model.Message) bool { return m.ID == id })
	if i < 0 {
		return nil, false, false, model.ErrNotFound
	}
	if radius <= 0 {
		radius = model.DefaultWindowRadius
	}
	end := min(i+radius+1, len(all))
	return all[max(i-radius, 0):end], true, end < len(all), nil
}

func (b windowExtBackend) MessagesAfter(_ context.Context, chatID string, limit int, after model.Cursor) ([]model.Message, bool, error) {
	all := b.history(chatID)
	start := sort.Search(len(all), func(i int) bool { return after.Before(model.CursorOf(all[i])) })
	end := min(start+limit, len(all))
	return all[start:end], end < len(all), nil
}

// newWindowChatView shows alice's chat (250 messages) settled at the
// bottom, on a backend with history windows.
func newWindowChatView(t *testing.T) *ChatView {
	t.Helper()
	testUI(t)
	c := &Context{Ctx: context.Background(), Backend: windowExtBackend{newExtBackend()}, Now: func() time.Time { return extT0 },
		Dark: func() bool { return false }, Post: func(f func()) { coreglib.IdleAdd(f) }}
	v := NewChatView(c)
	gtk.BaseWidget(v.Root).SetSizeRequest(500, 600) // a real page whatever the compositor's tile
	win := showInWindow(t, v.Root)
	t.Cleanup(win.Destroy)
	v.Open(model.Chat{ID: "alice@s.whatsapp.net", Name: "Alice"})
	pumpUntil(t, "alice settled", func() bool { return v.ctl.loaded && v.tickID == 0 && v.bound["m_"+aliceLast] != nil })
	pumpFor(150 * time.Millisecond)
	return v
}

// showWindowAt opens the window around id and waits until it is revealed.
func showWindowAt(t *testing.T, v *ChatView, id string) {
	t.Helper()
	found := -1
	v.showWindow(id, func(ok bool) {
		found = 0
		if ok {
			found = 1
		}
	})
	pumpUntil(t, "window "+id, func() bool { return found >= 0 })
	if found != 1 {
		t.Fatalf("window around %s not shown", id)
	}
	pumpUntil(t, "row "+id+" bound", func() bool { return v.bound["m_"+id] != nil })
}

func TestWindowRevealsAndHighlights(t *testing.T) {
	v := newWindowChatView(t)
	if v.LatestVisible() {
		t.Fatal("return-to-latest shown at the bottom")
	}
	showWindowAt(t, v, "al0100")
	if v.Highlighted() != "m_al0100" || !v.Detached() {
		t.Fatalf("highlight %q detached %v", v.Highlighted(), v.Detached())
	}
	if ids := msgIDs(v.rows); len(ids) != 2*model.DefaultWindowRadius+1 || ids[0] != "al0075" {
		t.Fatalf("window rows %d from %s", len(ids), ids[0])
	}
	if !v.LatestVisible() {
		t.Fatal("return-to-latest hidden while detached")
	}
	if v.latest.TooltipText() != i18n.T("Return to latest messages") {
		t.Fatalf("tooltip %q", v.latest.TooltipText())
	}
	// The target is on screen.
	pumpUntil(t, "reveal centred", func() bool { return v.revealTick == 0 })
	w := v.bound["m_al0100"]
	b, ok := w.root.ComputeBounds(v.scroll)
	if mid := float32(v.scroll.Height()) / 2; !ok || b.Y() > mid || b.Y()+b.Height() < mid {
		t.Fatalf("target not centred: y %v h %v in %d", b.Y(), b.Height(), v.scroll.Height())
	}
	// Live messages do not pull a detached window down.
	before := v.adj.Value()
	m := model.Message{ID: "live", ChatID: "alice@s.whatsapp.net", SenderID: "alice@s.whatsapp.net", At: extT0.Add(time.Minute), Kind: model.KindText, Text: "x"}
	v.Apply(model.Event{Type: model.EventNewMessage, Message: &m})
	pumpFor(100 * time.Millisecond)
	if v.adj.Value() != before || v.ctl.has("live") {
		t.Fatalf("live message moved the window (%v → %v)", before, v.adj.Value())
	}
}

func TestScrollDownLoadsNewer(t *testing.T) {
	v := newWindowChatView(t)
	showWindowAt(t, v, "al0100")
	pumpUntil(t, "settled", func() bool { return v.settled && v.revealTick == 0 })
	n := len(v.ctl.msgs)
	v.adj.SetValue(v.adj.Upper() - v.adj.PageSize())
	pumpUntil(t, "newer page", func() bool { return len(v.ctl.msgs) > n })
	pumpFor(100 * time.Millisecond)
	if gap := bottomGap(v); gap < float64(loadOlderPx) {
		t.Fatalf("the view followed the newer page to its end (%vpx below)", gap)
	}
	// Paging down to the newest message reattaches the timeline.
	for v.Detached() {
		n = len(v.ctl.msgs)
		pumpFor(100 * time.Millisecond) // the newer rows are laid out: a real end to scroll to
		v.adj.SetValue(v.adj.Upper() - v.adj.PageSize())
		pumpUntil(t, "next newer page", func() bool { return len(v.ctl.msgs) > n || !v.Detached() })
	}
	if ids := msgIDs(v.rows); ids[len(ids)-1] != aliceLast {
		t.Fatalf("last row %s", ids[len(ids)-1])
	}
}

func TestReturnToLatestButton(t *testing.T) {
	v := newWindowChatView(t)
	// Attached but more than a screen up: the button scrolls to the end.
	v.adj.SetValue(0)
	pumpUntil(t, "button shown away from the bottom", v.LatestVisible)
	v.latest.Activate()
	pumpUntil(t, "back at the bottom", func() bool { return v.tickID == 0 && bottomGap(v) <= 1 })
	pumpUntil(t, "button hidden at the bottom", func() bool { return !v.LatestVisible() })

	// Detached: the button reloads the newest page.
	showWindowAt(t, v, "al0100")
	v.latest.Activate()
	pumpUntil(t, "newest page", func() bool {
		return !v.Detached() && v.ctl.loaded && v.tickID == 0 && v.bound["m_"+aliceLast] != nil
	})
	pumpUntil(t, "button hidden", func() bool { return !v.LatestVisible() })
	if ids := msgIDs(v.rows); len(ids) != chatPageSize || ids[len(ids)-1] != aliceLast {
		t.Fatalf("after return: %d rows, last %s", len(ids), ids[len(ids)-1])
	}
	if gap := bottomGap(v); gap > 1 {
		t.Fatalf("not at the bottom after return: %vpx", gap)
	}
}

// shortWindowBackend answers windows of 3 messages each side: a window
// that fits on screen, both of its ends in view.
type shortWindowBackend struct{ windowExtBackend }

func (b shortWindowBackend) MessagesAround(ctx context.Context, chatID, id string, _ int) ([]model.Message, bool, bool, error) {
	return b.windowExtBackend.MessagesAround(ctx, chatID, id, 3)
}

// A revealed window does not page by itself, even with both ends in view
// (plan §1: paging starts only after the user scrolls). A scroll gesture
// starts it, at the edges too (nothing to scroll there).
func TestRevealedWindowPagesOnlyAfterUserScroll(t *testing.T) {
	testUI(t)
	b := shortWindowBackend{windowExtBackend{newExtBackend()}}
	c := &Context{Ctx: context.Background(), Backend: b, Now: func() time.Time { return extT0 },
		Dark: func() bool { return false }, Post: func(f func()) { coreglib.IdleAdd(f) }}
	v := NewChatView(c)
	gtk.BaseWidget(v.Root).SetSizeRequest(500, 600)
	win := showInWindow(t, v.Root)
	t.Cleanup(win.Destroy)
	v.Open(model.Chat{ID: "alice@s.whatsapp.net", Name: "Alice"})
	pumpUntil(t, "alice settled", func() bool { return v.ctl.loaded && v.tickID == 0 && v.bound["m_"+aliceLast] != nil })
	v.userScrolled() // nothing held: nothing to release
	if v.pagingHeld {
		t.Fatal("paging held before any reveal")
	}
	showWindowAt(t, v, "al0100")
	pumpUntil(t, "reveal centred", func() bool { return v.revealTick == 0 })
	pumpFor(300 * time.Millisecond)
	if n := len(v.ctl.msgs); n != 7 || v.ctl.loadingOlder || v.ctl.loadingNewer {
		t.Fatalf("the window paged without a scroll: %d messages", n)
	}
	// Content size changes (rows measured again) do not start it either.
	v.scrolled()
	pumpFor(100 * time.Millisecond)
	if n := len(v.ctl.msgs); n != 7 {
		t.Fatalf("paged on a layout change: %d messages", n)
	}
	// The user scrolls (wheel or touchpad): both ends page.
	v.scrollCtl.Emit("scroll", 0.0, 1.0)
	pumpUntil(t, "paged both ways", func() bool {
		return v.ctl.has("al0096") && v.ctl.has("al0104")
	})
}

// At an end of a revealed window that cannot scroll there, the keyboard
// (Page Up, Home, arrows), a touch or scrollbar drag and an overshoot do
// not move the view: each releases the held paging like a wheel scroll.
// Other keys do not.
func TestRevealedWindowPagesAfterKeysAndDrags(t *testing.T) {
	testUI(t)
	b := shortWindowBackend{windowExtBackend{newExtBackend()}}
	c := &Context{Ctx: context.Background(), Backend: b, Now: func() time.Time { return extT0 },
		Dark: func() bool { return false }, Post: func(f func()) { coreglib.IdleAdd(f) }}
	v := NewChatView(c)
	gtk.BaseWidget(v.Root).SetSizeRequest(500, 600)
	win := showInWindow(t, v.Root)
	t.Cleanup(win.Destroy)
	v.Open(model.Chat{ID: "alice@s.whatsapp.net", Name: "Alice"})
	pumpUntil(t, "alice settled", func() bool { return v.ctl.loaded && v.tickID == 0 && v.bound["m_"+aliceLast] != nil })
	hold := func(id string) {
		t.Helper()
		showWindowAt(t, v, id)
		pumpUntil(t, "reveal centred", func() bool { return v.revealTick == 0 })
		pumpFor(100 * time.Millisecond)
		if !v.pagingHeld {
			t.Fatal("paging not held after a reveal")
		}
	}
	hold("al0100")
	t.Logf("upper %.0f page %.0f", v.adj.Upper(), v.adj.PageSize())
	n := len(v.ctl.msgs)
	if v.timelineKey(gdk.KEY_a) || v.timelineKey(gdk.KEY_Escape) {
		t.Fatal("a timeline key handler consumed the key")
	}
	pumpFor(100 * time.Millisecond)
	if !v.pagingHeld || len(v.ctl.msgs) != n {
		t.Fatal("a non-scrolling key released the paging")
	}
	v.timelineKeys.Emit("key-pressed", uint(gdk.KEY_Page_Up), uint(0), gdk.NoModifierMask)
	if v.pagingHeld {
		t.Fatal("Page Up did not release the paging")
	}
	pumpUntil(t, "paged both ways after Page Up", func() bool {
		return v.ctl.has("al0096") && v.ctl.has("al0104")
	})
	for _, k := range []uint{gdk.KEY_Home, gdk.KEY_End, gdk.KEY_Up, gdk.KEY_Down, gdk.KEY_Page_Down, gdk.KEY_KP_Page_Up} {
		hold("al0200")
		if v.timelineKey(k) {
			t.Fatalf("key %#x consumed", k)
		}
		if v.pagingHeld {
			t.Fatalf("key %#x did not release the paging", k)
		}
	}
	// A drag (touch swipe, scrollbar) releases once it moves.
	hold("al0150")
	v.timelineDrag.Emit("drag-update", 0.0, 2.0)
	if !v.pagingHeld {
		t.Fatal("a click without a move released the paging")
	}
	v.timelineDrag.Emit("drag-update", 0.0, -40.0)
	if v.pagingHeld {
		t.Fatal("a drag did not release the paging")
	}
	// An overshoot past an end releases too.
	hold("al0050")
	v.scroll.Emit("edge-overshot", gtk.PosTop)
	if v.pagingHeld {
		t.Fatal("an overshoot did not release the paging")
	}
}
