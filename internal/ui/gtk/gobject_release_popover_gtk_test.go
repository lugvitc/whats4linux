// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Host-owned popovers anchored inside a row (the shared reaction picker,
// the reactor list, the popover the guard tracks) must survive the row's
// teardown: releaseGoHandlers must never reach their content.

// newReactChatView shows alice's chat with a backend that can react.
func newReactChatView(t *testing.T) (*ChatView, *reactUIBackend) {
	t.Helper()
	testUI(t)
	memoryEmojiState(t)
	stubPopups(t)
	b := &reactUIBackend{extBackend: newExtBackend()}
	c := &Context{Ctx: context.Background(), Backend: b, Now: func() time.Time { return extT0 },
		Dark: func() bool { return false }, Post: func(f func()) { coreglib.IdleAdd(f) }}
	v := NewChatView(c)
	win := showInWindow(t, v.Root)
	t.Cleanup(win.Destroy)
	v.Open(model.Chat{ID: "alice@s.whatsapp.net", Name: "Alice"})
	pumpUntil(t, "alice settled", func() bool { return v.ctl.loaded && v.tickID == 0 && v.bound["m_"+aliceLast] != nil })
	return v, b
}

// quickOf is the bound quick-react part of the row showing key.
func quickOf(t *testing.T, v *ChatView, key string) *quickReactPart {
	t.Helper()
	w := v.bound[key]
	if w == nil || w.parts == nil || w.parts.slots[SlotSide] == nil {
		t.Fatalf("row %s has no side slot", key)
	}
	q, ok := w.parts.slots[SlotSide].parts[quickReactPartID].(*quickReactPart)
	if !ok || !w.parts.slots[SlotSide].bound[quickReactPartID] {
		t.Fatalf("row %s has no bound quick-react part", key)
	}
	return q
}

// switchToBob tears every alice row down (the list replaces them all).
func switchToBob(t *testing.T, v *ChatView) {
	t.Helper()
	old := map[*timelineRow]bool{}
	for _, w := range v.items {
		old[w] = true
	}
	v.Open(model.Chat{ID: "bob@s.whatsapp.net", Name: "Bob"})
	pumpUntil(t, "bob settled", func() bool { return v.ctl.loaded && v.tickID == 0 && v.bound["m_bo0002"] != nil })
	for _, w := range v.items {
		if old[w] {
			t.Fatal("an alice row survived the switch: nothing torn down")
		}
	}
}

// reactsOnBob opens the picker from bob's last row and picks the first
// quick reaction, then checks the tray still expands: the shared content
// kept its handlers.
func reactsOnBob(t *testing.T, v *ChatView, b *reactUIBackend) {
	t.Helper()
	quickOf(t, v, "m_bo0002").btn.Emit("clicked")
	rp := reactionPickerOf(v.c.host())
	if rp.msgID != "bo0002" || rp.pop == nil {
		t.Fatalf("picker not opened on bob's row (msg %q)", rp.msgID)
	}
	rp.more.Emit("clicked")
	if rp.tray == nil || !gtk.BaseWidget(rp.tray.Root()).Visible() || rp.more.Visible() {
		t.Fatal(`"more" no longer expands the tray`)
	}
	rp.quick[0].Emit("clicked")
	pumpUntil(t, "reaction sent", func() bool { return slices.Contains(b.reacts(), "bo0002:👍") })
}

func TestTeardownKeepsReactionPickerWorking(t *testing.T) {
	v, b := newReactChatView(t)
	h := v.c.host()
	// Open the picker on alice's quick-react button with the tray built,
	// as the guard tracks it, and tear the row down while it is open.
	quickOf(t, v, "m_"+aliceLast).btn.Emit("clicked")
	rp := reactionPickerOf(h)
	if rp.pop == nil || rp.anchor == nil {
		t.Fatal("picker not opened")
	}
	rp.more.Emit("clicked")
	popCur = rp.pop
	switchToBob(t, v)
	if rp.pop != nil || rp.anchor != nil {
		t.Fatal("picker still parented in a torn-down row")
	}
	if popCur != nil {
		t.Fatal("the guard still tracks a torn-down row's popover")
	}
	if p := gtk.BaseWidget(rp.content).Parent(); p != nil {
		t.Fatal("picker content still inside a popover of the torn-down row")
	}
	reactsOnBob(t, v, b)
}

// The message menu's React opens the picker on the bubble.
func TestTeardownKeepsPickerAnchoredToBubbleWorking(t *testing.T) {
	v, b := newReactChatView(t)
	m, _ := v.c.host().Message("alice@s.whatsapp.net", aliceLast)
	openReactionPicker(v.c.host(), v.bound["m_"+aliceLast].bubble, v.ctl.chat, m)
	rp := reactionPickerOf(v.c.host())
	if rp.pop == nil {
		t.Fatal("picker not opened on the bubble")
	}
	switchToBob(t, v)
	if rp.pop != nil {
		t.Fatal("picker still parented in a torn-down bubble")
	}
	reactsOnBob(t, v, b)
}

func TestTeardownClosesReactionDetails(t *testing.T) {
	v, _ := newReactChatView(t)
	h := v.c.host()
	react(v, aliceLast)
	pumpUntil(t, "reaction shown", func() bool {
		m, _ := h.Message("alice@s.whatsapp.net", aliceLast)
		return m.Reactions != nil
	})
	m, _ := h.Message("alice@s.whatsapp.net", aliceLast)
	d := openReactionDetails(h, v.bound["m_"+aliceLast].bubble, v.ctl.chat, m)
	if d == nil || openDetails(h) != d {
		t.Fatal("reactor list not opened")
	}
	switchToBob(t, v)
	if openDetails(h) != nil || !d.closed || d.scrollOn != nil || d.anchor != nil {
		t.Fatal("reactor list left open on a torn-down row")
	}
}

// A row's own popover (its message menu) does not keep the row alive and
// a popover the row does not own is skipped by releaseGoHandlers.
func TestReleaseGoHandlersSkipsPopovers(t *testing.T) {
	testUI(t)
	root := gtk.NewBox(gtk.OrientationVertical, 0)
	btn := gtk.NewButton()
	root.Append(btn)
	shared := gtk.NewButton()
	var clicks int
	shared.ConnectClicked(func() { clicks++ })
	pop := gtk.NewPopover()
	pop.SetChild(shared)
	pop.SetParent(btn)
	releaseGoHandlers(root)
	shared.Emit("clicked")
	if clicks != 1 {
		t.Fatalf("a popover's content lost its handler (%d clicks)", clicks)
	}
	pop.SetChild(nil)
	pop.Unparent()
}

// A torn-down row whose message menu was opened is freed (its popover is
// skipped by the walk, and the detached menu no longer reaches the row).
func TestRowWithOpenedMenuReleased(t *testing.T) {
	testUI(t)
	prev := popupPopover // a stub that keeps no reference (stubPopups records them)
	popupPopover = func(*gtk.Popover) {}
	t.Cleanup(func() { popupPopover = prev })
	var finalized, popFreed atomic.Int32
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	win := showInWindow(t, box)
	defer win.Destroy()
	func() {
		w := newTimelineRow(testRowContext())
		if w.menu == nil {
			t.Skip("no message actions registered")
		}
		w.bind(msgRow(leakTestMessage(0)), false)
		box.Append(w.root)
		iterate(w.root.Mapped)
		if !w.menu.open(nil) {
			t.Fatal("menu did not open")
		}
		watchFinalize(w.root, &finalized)
		watchFinalize(w.menu.popover, &popFreed)
		popCur = w.menu.popover // as the guard tracks a mapped menu
		box.Remove(w.root)
		w.teardown()
	}()
	if popCur != nil {
		t.Fatal("the guard still tracks the torn-down row's menu")
	}
	collectGarbage(func() bool { return finalized.Load() == 1 && popFreed.Load() == 1 })
	if finalized.Load() != 1 || popFreed.Load() != 1 {
		t.Fatalf("row with an opened menu: root %d/1, menu popover %d/1 finalized", finalized.Load(), popFreed.Load())
	}
}
