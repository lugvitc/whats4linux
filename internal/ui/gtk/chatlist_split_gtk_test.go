// GTK display tests of the chat-list split (see sidebar_gtk_test.go for why
// they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// chatListSplit is the main paned's shape (a chat list and a content pane
// with their minimum widths, sized by sizeChatList) inside a GtkFixed: the
// test sets the width a compositor would give the window.
type chatListSplit struct {
	t        *testing.T
	win      *gtk.Window
	paned    *gtk.Paned
	list     *gtk.Box
	relayout func()
	moves    int // times the divider position changed
}

// newChatListSplit builds the split for a window of initialWidth without
// showing it.
func newChatListSplit(t *testing.T, initialWidth int) *chatListSplit {
	t.Helper()
	s := &chatListSplit{t: t, paned: gtk.NewPaned(gtk.OrientationHorizontal), list: gtk.NewBox(gtk.OrientationVertical, 0)}
	content := gtk.NewBox(gtk.OrientationVertical, 0)
	s.list.SetSizeRequest(sidebarMinWidth, -1)
	content.SetSizeRequest(contentMinWidth, -1)
	s.paned.SetStartChild(s.list)
	s.paned.SetResizeStartChild(false)
	s.paned.SetShrinkStartChild(false)
	s.paned.SetEndChild(content)
	s.paned.SetShrinkEndChild(false)
	s.relayout = sizeChatList(s.paned, initialWidth)
	s.paned.NotifyProperty("position", func() { s.moves++ })
	return s
}

// show presents the split width px wide.
func (s *chatListSplit) show(width int) {
	s.t.Helper()
	box := gtk.NewFixed()
	box.Put(s.paned, 0, 0)
	s.paned.SetSizeRequest(width, 120)
	s.win = showInWindow(s.t, box)
}

// limit is the widest the chat list can be at the current width.
func (s *chatListSplit) limit() int {
	v, _ := s.paned.ObjectProperty("max-position").(int)
	return v
}

// resize gives the split width px, as a compositor resizing the window
// does, and waits for the chat list to be want px wide and to stay so.
func (s *chatListSplit) resize(width, want int) {
	s.t.Helper()
	s.paned.SetSizeRequest(width, 120)
	s.settle(width, want)
}

// settle waits for the chat list to be want px wide in a width px split,
// then checks that no later frame moves the divider again.
func (s *chatListSplit) settle(width, want int) {
	s.t.Helper()
	what := fmt.Sprintf("a %d px chat list in a %d px window", want, width)
	iterate(func() bool { return s.paned.Width() == width && s.list.Width() == want })
	if s.paned.Width() != width || s.list.Width() != want {
		s.t.Fatalf("want %s, got %d px in %d px (the list can be up to %d px)", what, s.list.Width(), s.paned.Width(), s.limit())
	}
	moves := s.moves
	pumpFrames(s.t, s.win, 4)
	if s.moves != moves || s.list.Width() != want {
		s.t.Fatalf("%s did not stay: %d px after %d more moves of the divider", what, s.list.Width(), s.moves-moves)
	}
}

// TestChatListSplitAcrossResizes: a tiling compositor resizes the window
// often and without the user. The chat list is a third of the window (at
// least its default width) at every size. When the window gets so narrow
// that GTK has to move the divider to keep the content's minimum, that move
// is not a drag: the third comes back with the room. A divider the user did
// drag keeps its width at every size that has room for it, also after a
// narrow window pushed it aside.
func TestChatListSplitAcrossResizes(t *testing.T) {
	testUI(t)
	s := newChatListSplit(t, 1280)
	s.show(900)
	s.settle(900, sidebarWidth)
	handle := 900 - s.limit() - contentMinWidth
	if handle <= 0 || handle > 16 {
		t.Fatalf("handle %d px wide", handle)
	}
	squeezed := func(width int) int { return width - handle - contentMinWidth }

	s.resize(1896, 632)
	s.resize(960, sidebarWidth) // half the screen: GTK squeezes the 632 px to 559 first
	s.resize(1896, 632)
	s.resize(750, squeezed(750)) // narrower than both defaults: the content keeps its minimum
	s.resize(1896, 632)
	// A burst of resizes, none waited for.
	for _, width := range []int{1000, 1300, 760, 1700, 900} {
		s.paned.SetSizeRequest(width, 120)
		pumpFrames(t, s.win, 1)
	}
	s.resize(1500, 500)

	// The user drags the divider.
	s.paned.SetPosition(506)
	s.settle(1500, 506)
	s.resize(1896, 506)
	s.resize(1350, 506)
	s.resize(800, squeezed(800))
	s.resize(1600, 506)
	for _, width := range []int{1000, 1300, 760, 1700, 900} {
		s.paned.SetSizeRequest(width, 120)
		pumpFrames(t, s.win, 1)
	}
	s.resize(1500, 506)
	// A second drag replaces the first.
	s.paned.SetPosition(450)
	s.settle(1500, 450)
	s.resize(1896, 450)
}

// TestChatListSplitInEveryFrame: no frame is painted with the split of
// another width, neither the first one, in a window that got another size
// than it asked for, nor the first one after a resize.
func TestChatListSplitInEveryFrame(t *testing.T) {
	testUI(t)
	s := newChatListSplit(t, 1280)
	var bad []string
	frames := 0
	s.paned.ConnectRealize(func() {
		s.paned.FrameClock().(*gdk.FrameClock).ConnectAfterPaint(func() {
			width, got := s.paned.Width(), s.list.Width()
			if width == 0 {
				return
			}
			frames++
			if want := min(clampSidebarWidth(width), s.limit()); got != want {
				bad = append(bad, fmt.Sprintf("%d px in %d px, want %d", got, width, want))
			}
		})
	})
	s.show(1800)
	s.settle(1800, 600)
	for _, width := range []int{900, 1500, 750, 1890, 1350} {
		s.paned.SetSizeRequest(width, 120)
		if !iterate(func() bool { return s.paned.Width() == width }) {
			t.Fatalf("still %d px wide, want %d", s.paned.Width(), width)
		}
		pumpFrames(t, s.win, 2)
	}
	if len(bad) > 0 || frames < 10 {
		t.Fatalf("painted with the wrong chat list in %d of %d frames: %v", len(bad), frames, bad)
	}
}

// TestChatListSplitDragBeforeAllocation: a drag between a resize and the
// frame that lays it out is the user's choice, not a position to restore the
// third over.
func TestChatListSplitDragBeforeAllocation(t *testing.T) {
	testUI(t)
	s := newChatListSplit(t, 1280)
	s.show(1350)
	s.settle(1350, 450)
	s.paned.SetSizeRequest(1600, 120)
	s.paned.SetPosition(520)
	s.settle(1600, 520)
	s.resize(1896, 520)
	s.resize(1350, 520)
}

// TestChatListSplitRelayout: the func sizeChatList returns re-applies the
// split when the UI scale changes. Before the first allocation it keeps the
// split of the window's intended width (the first frame is not laid out at
// the bare default); later it follows the scaled default without being
// taken for a drag, and leaves a dragged divider alone.
func TestChatListSplitRelayout(t *testing.T) {
	testUI(t)
	s := newChatListSplit(t, 1500)
	if got := s.paned.Position(); got != 500 {
		t.Fatalf("initial split %d, want 500", got)
	}
	s.relayout()
	if got := s.paned.Position(); got != 500 {
		t.Fatalf("split %d after a relayout before the first allocation, want 500", got)
	}
	uiScalePercent = 150
	s.relayout()
	if got := s.paned.Position(); got != 600 {
		t.Fatalf("split %d at 150%% before the first allocation, want 600", got)
	}
	uiScalePercent = 100
	s.relayout()
	s.show(1500)
	s.settle(1500, 500)

	uiScalePercent = 150
	s.relayout()
	s.settle(1500, 600)
	s.resize(1890, 630) // still a third: the relayout was not a drag
	s.resize(1500, 600)
	uiScalePercent = 100
	s.relayout()
	s.settle(1500, 500)
	s.resize(1896, 632)

	// A relayout in the allocation that splits the panes (the scale
	// changing while the window resizes) is not a drag either.
	rescale := false
	s.paned.NotifyProperty("max-position", func() {
		if rescale {
			rescale = false
			uiScalePercent = 150
			s.relayout()
		}
	})
	rescale = true
	s.resize(1500, 600)
	s.resize(1890, 630)
	uiScalePercent = 100
	s.relayout()
	s.settle(1890, 630)

	// A dragged divider keeps its width whatever the scale.
	s.paned.SetPosition(506)
	s.settle(1890, 506)
	uiScalePercent = 150
	s.relayout()
	s.settle(1890, 506)
	uiScalePercent = 100
	s.relayout()
	s.resize(1500, 506)
	s.list.SetSizeRequest(540, -1) // the list's minimum grows past it ...
	s.relayout()
	s.settle(1500, 540)
	s.resize(1890, 540)
	s.list.SetSizeRequest(sidebarMinWidth, -1) // ... and shrinks again
	s.relayout()
	s.resize(1500, 506)
}
