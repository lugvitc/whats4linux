// GTK display tests: the chat view after the side panel stops covering it
// (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// readRecorder records MarkRead calls.
type readRecorder struct {
	*extBackend
	mu    sync.Mutex
	reads [][]string
}

func (b *readRecorder) MarkRead(_ context.Context, _ string, ids []string) error {
	b.mu.Lock()
	b.reads = append(b.reads, ids)
	b.mu.Unlock()
	return nil
}

func (b *readRecorder) read(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, ids := range b.reads {
		for _, x := range ids {
			if x == id {
				return true
			}
		}
	}
	return false
}

// coverSetup shows a chat view and a side panel host in a content area
// (sidepanel_layout.go), next to an entry outside both, with alice's chat
// open and settled.
func coverSetup(t *testing.T) (*ChatView, *sidePanelHost, *readRecorder, *gtk.Entry, *gtk.Window) {
	t.Helper()
	testUI(t)
	be := &readRecorder{extBackend: newExtBackend()}
	c := &Context{Ctx: context.Background(), Backend: be, Now: func() time.Time { return extT0 },
		Dark: func() bool { return false }, Post: func(f func()) { coreglib.IdleAdd(f) }}
	v := NewChatView(c)
	p := newSidePanelHost()
	area := newSidePanelArea(v.Root, p)
	area.SetVExpand(true)
	outside := gtk.NewEntry()
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.Append(outside)
	box.Append(area)
	win := showInWindow(t, box)
	v.Open(model.Chat{ID: "alice@s.whatsapp.net", Name: "Alice"})
	pumpUntil(t, "alice settled", func() bool { return v.ctl.loaded && v.tickID == 0 && v.bound["m_"+aliceLast] != nil })
	return v, p, be, outside, win
}

// cover opens a panel too wide to sit beside the chat: it covers (and
// unmaps) the chat.
func cover(t *testing.T, v *ChatView, p *sidePanelHost, body gtk.Widgetter) {
	t.Helper()
	p.open(SidePanel{ID: "cover", Title: "T", Body: body, Width: 5000})
	pumpUntil(t, "covered", func() bool { return p.overlaid() && !gtk.BaseWidget(v.Root).Mapped() })
}

func uncover(t *testing.T, v *ChatView, p *sidePanelHost) {
	t.Helper()
	p.close("")
	pumpUntil(t, "uncovered", func() bool { return gtk.BaseWidget(v.Root).Mapped() })
}

// Messages that arrive while the panel covers the chat are read once it
// shows again (the window is focused): nothing scrolls and the window
// focus does not change, so only the map can report them.
func TestChatUncoverReadsNewMessages(t *testing.T) {
	v, p, be, _, _ := coverSetup(t)
	v.focused = func() bool { return true }
	pumpFor(200 * time.Millisecond)
	cover(t, v, p, gtk.NewLabel("panel"))
	for i := range 3 {
		in := model.Message{ID: fmt.Sprintf("in-%d", i), ChatID: "alice@s.whatsapp.net", SenderID: "alice@s.whatsapp.net",
			At: extT0.Add(time.Duration(i+1) * time.Second), Kind: model.KindText, Text: "incoming while covered"}
		v.Apply(model.Event{Type: model.EventNewMessage, ChatID: in.ChatID, Message: &in})
	}
	pumpFor(500 * time.Millisecond)
	if be.read("in-2") || len(v.ctl.unread) == 0 {
		t.Fatalf("read while covered (unread %d)", len(v.ctl.unread))
	}
	uncover(t, v, p)
	pumpUntil(t, "read after uncover", func() bool { return be.read("in-2") && len(v.ctl.unread) == 0 })
	if v.mapTick != 0 {
		t.Fatal("map report tick still running")
	}
	// Covered and uncovered again with nothing new: no extra receipts.
	be.mu.Lock()
	n := len(be.reads)
	be.mu.Unlock()
	cover(t, v, p, gtk.NewLabel("panel"))
	uncover(t, v, p)
	pumpFor(300 * time.Millisecond)
	be.mu.Lock()
	defer be.mu.Unlock()
	if len(be.reads) != n {
		t.Fatalf("receipts without new messages: %v", be.reads[n:])
	}
}

// Unmapped again before the report ran: the pending tick is dropped.
func TestChatUncoverReportCancelled(t *testing.T) {
	v, p, _, _, _ := coverSetup(t)
	cover(t, v, p, gtk.NewLabel("panel"))
	p.close("")
	pumpUntil(t, "mapped", func() bool { return gtk.BaseWidget(v.Root).Mapped() })
	cover(t, v, p, gtk.NewLabel("panel"))
	if v.mapTick != 0 {
		t.Fatal("tick survives the unmap")
	}
	uncover(t, v, p)
	pumpUntil(t, "tick done", func() bool { return v.mapTick == 0 })
}

// focusOn reports whether w is win's focus widget (whether or not the
// compositor made the window active).
// pumpFrames iterates the main loop until win painted n more frames.
func pumpFrames(t *testing.T, win *gtk.Window, n int) {
	t.Helper()
	fc := gdk.BaseFrameClock(win.FrameClock())
	frames := 0
	h := fc.ConnectAfterPaint(func() { frames++ })
	defer fc.HandlerDisconnect(h)
	pumpUntil(t, "frames painted", func() bool {
		fc.RequestPhase(gdk.FrameClockPhaseAfterPaint)
		return frames >= n
	})
}

func focusOn(win *gtk.Window, w gtk.Widgetter) bool {
	f := win.Focus()
	if f == nil {
		return false
	}
	return coreglib.InternObject(f).Native() == coreglib.InternObject(w).Native() || gtk.BaseWidget(f).IsAncestor(w)
}

// When the panel covers the chat the focus in the chat moves into the
// panel; when the chat shows again the composer gets the focus back only
// if it is left on nothing or on a widget no longer shown (the closed
// panel), never from a visible widget (the sidebar search, the panel
// beside the chat after the window widened).
func TestChatUncoverFocus(t *testing.T) {
	v, p, _, outside, win := coverSetup(t)
	composer := func() bool { return focusOn(win, v.input.view) }
	v.input.view.GrabFocus()
	pumpFor(100 * time.Millisecond)
	if !composer() {
		f := win.Focus()
		name := "<nil>"
		if f != nil {
			name = gtk.BaseWidget(f).Type().Name()
		}
		t.Fatalf("composer not focused: %s", name)
	}
	cover(t, v, p, gtk.NewLabel("panel"))
	// The focus follows into the panel (not wherever GTK puts it).
	pumpUntil(t, "focus in the panel while covered", func() bool {
		f := win.Focus()
		return f != nil && gtk.BaseWidget(f).IsAncestor(p.root)
	})
	uncover(t, v, p)
	pumpUntil(t, "composer focused (was in the chat)", composer)

	// Focus moved to the sidebar search while covered (Escape there
	// closes the panel through the window shortcut): the search keeps it.
	v.input.view.GrabFocus()
	pumpFor(100 * time.Millisecond)
	cover(t, v, p, gtk.NewLabel("panel"))
	outside.GrabFocus()
	pumpFor(100 * time.Millisecond)
	uncover(t, v, p)
	pumpFor(300 * time.Millisecond)
	if composer() || !focusOn(win, outside) {
		t.Fatal("closing the panel took the focus from the search")
	}

	// The window widens while covered (the panel moves beside the chat):
	// the focus stays in the panel.
	inPanel := gtk.NewButtonWithLabel("in panel")
	v.input.view.GrabFocus()
	pumpFor(100 * time.Millisecond)
	cover(t, v, p, inPanel)
	inPanel.GrabFocus()
	pumpFor(100 * time.Millisecond)
	p.root.SetSizeRequest(1, -1) // now it fits beside the chat
	pumpUntil(t, "chat shown beside the panel", func() bool { return gtk.BaseWidget(v.Root).Mapped() && !p.overlaid() })
	pumpFor(300 * time.Millisecond)
	if !focusOn(win, inPanel) {
		t.Fatal("the chat took the focus from the visible panel")
	}
	p.close("")
	pumpFor(100 * time.Millisecond)

	// Composer focused, panel beside the chat; the window shrinks (the
	// panel covers the chat; the focus moves to the panel) and widens
	// again: the focus nobody moved goes back to the composer (on a tiling
	// WM this happens whenever another window opens and closes; Enter
	// would close the panel instead of sending).
	p.open(SidePanel{ID: "side", Title: "T", Body: gtk.NewLabel("x"), Width: 60})
	pumpUntil(t, "beside the chat", func() bool { return gtk.BaseWidget(v.Root).Mapped() && !p.overlaid() })
	v.input.view.GrabFocus()
	pumpFor(100 * time.Millisecond)
	p.root.SetSizeRequest(5000, -1) // stands in for the window shrinking
	pumpUntil(t, "covered by the shrink", func() bool { return p.overlaid() && !gtk.BaseWidget(v.Root).Mapped() })
	pumpUntil(t, "focus in the panel", func() bool {
		f := win.Focus()
		return f != nil && gtk.BaseWidget(f).IsAncestor(p.root)
	})
	p.root.SetSizeRequest(60, -1) // widens again
	pumpUntil(t, "beside again", func() bool { return gtk.BaseWidget(v.Root).Mapped() && !p.overlaid() })
	pumpUntil(t, "composer focused after shrink and widen", composer)

	// The same, but the user moved the focus inside the panel meanwhile:
	// it stays there.
	inPanel2 := gtk.NewButtonWithLabel("in panel")
	p.open(SidePanel{ID: "side", Title: "T", Body: inPanel2, Width: 60})
	pumpUntil(t, "beside the chat (2)", func() bool { return gtk.BaseWidget(v.Root).Mapped() && !p.overlaid() })
	v.input.view.GrabFocus()
	pumpFor(100 * time.Millisecond)
	p.root.SetSizeRequest(5000, -1)
	pumpUntil(t, "covered (2)", func() bool { return p.overlaid() && !gtk.BaseWidget(v.Root).Mapped() })
	inPanel2.GrabFocus()
	pumpFor(100 * time.Millisecond)
	p.root.SetSizeRequest(60, -1)
	pumpUntil(t, "beside again (2)", func() bool { return gtk.BaseWidget(v.Root).Mapped() && !p.overlaid() })
	pumpFor(300 * time.Millisecond)
	if !focusOn(win, inPanel2) {
		t.Fatal("the composer took the focus the user moved in the panel")
	}

	// Hiding the whole window (minimize to tray) with the panel beside the
	// chat is no cover: the focus stays in the chat.
	v.input.view.GrabFocus()
	pumpFor(100 * time.Millisecond)
	win.SetVisible(false)
	pumpFor(200 * time.Millisecond)
	if f := win.Focus(); f != nil && gtk.BaseWidget(f).IsAncestor(p.root) {
		t.Fatal("hiding the window moved the focus into the panel")
	}
	win.SetVisible(true)
	pumpUntil(t, "shown again", func() bool { return gtk.BaseWidget(v.Root).Mapped() })
	pumpUntil(t, "composer focused after hide and show", composer)
	p.close("")
	pumpFor(100 * time.Millisecond)

	// Focus inside the panel when it closes: back to the composer.
	btn := gtk.NewButtonWithLabel("in panel")
	cover(t, v, p, btn)
	btn.GrabFocus()
	pumpFor(100 * time.Millisecond)
	if !focusOn(win, btn) {
		t.Fatalf("panel button not focused (%v)", win.Focus())
	}
	uncover(t, v, p)
	pumpUntil(t, "composer focused (was in the panel)", composer)

	// Focus elsewhere before covering and after: left there.
	outside.GrabFocus()
	pumpFor(100 * time.Millisecond)
	cover(t, v, p, gtk.NewLabel("panel"))
	uncover(t, v, p)
	pumpFor(300 * time.Millisecond)
	if composer() {
		t.Fatal("composer took the focus from the entry")
	}
}

// A panel beside the chat that closes with the keyboard focus inside it
// gives the focus to the composer (it would be left on hidden widgets);
// a focus outside the panel stays where it is.
func TestSidePanelCloseBesideChatRefocuses(t *testing.T) {
	v, p, _, outside, win := coverSetup(t)
	p.refocus = v.focusAfterPanel
	composer := func() bool { return focusOn(win, v.input.view) }
	inPanel := gtk.NewButtonWithLabel("in panel")
	p.open(SidePanel{ID: "side", Title: "T", Body: inPanel, Width: 60})
	pumpUntil(t, "beside the chat", func() bool { return gtk.BaseWidget(v.Root).Mapped() && p.root.Mapped() && !p.overlaid() })
	inPanel.GrabFocus()
	pumpUntil(t, "focus in the panel", func() bool { return focusOn(win, inPanel) })
	p.close("")
	pumpUntil(t, "composer focused after close", composer)
	// GTK moves the focus out of a hidden widget once the next frame is
	// painted (gtk_widget_hide defers it); that must not take the focus
	// from the composer afterwards.
	pumpFrames(t, win, 2)
	pumpFor(200 * time.Millisecond)
	if !composer() {
		t.Fatal("the composer lost the focus after the panel closed")
	}

	// The focus outside the panel stays.
	p.open(SidePanel{ID: "side", Title: "T", Body: gtk.NewButtonWithLabel("x"), Width: 60})
	pumpUntil(t, "beside again", func() bool { return p.root.Mapped() && !p.overlaid() })
	outside.GrabFocus()
	pumpUntil(t, "focus outside", func() bool { return focusOn(win, outside) })
	p.close("")
	pumpFor(200 * time.Millisecond)
	if !focusOn(win, outside) {
		t.Fatal("closing the panel took the focus from outside it")
	}

	// A composer that cannot take the focus: the chat's first focusable
	// widget (its header) gets it instead of nothing.
	inPanel2 := gtk.NewButtonWithLabel("in panel")
	p.open(SidePanel{ID: "side", Title: "T", Body: inPanel2, Width: 60})
	pumpUntil(t, "beside (3)", func() bool { return p.root.Mapped() && !p.overlaid() })
	inPanel2.GrabFocus()
	pumpUntil(t, "focus in the panel (3)", func() bool { return focusOn(win, inPanel2) })
	v.input.view.SetCanFocus(false)
	t.Cleanup(func() { v.input.view.SetCanFocus(true) })
	p.close("")
	pumpUntil(t, "focus in the chat", func() bool {
		f := win.Focus()
		return f != nil && gtk.BaseWidget(f).Mapped() && gtk.BaseWidget(f).IsAncestor(v.Root)
	})
	// No hook: nothing moves (and nothing breaks).
	p.refocus = nil
	p.open(SidePanel{ID: "side", Title: "T", Body: gtk.NewLabel("x"), Width: 60})
	p.close("")
}

// A panel beside the chat hands the keyboard focus to the composer as it
// starts to close, not once it has slid out: keys must not reach a panel
// whose OnClose has not run. Without a refocus hook the focus still
// leaves it. closeNow (a chat switch) moves no focus.
func TestSidePanelCloseBesideChatRefocusesAtOnce(t *testing.T) {
	v, p, _, _, win := coverSetup(t)
	p.refocus = v.focusAfterPanel
	closed := 0
	open := func(what string) *gtk.Button {
		t.Helper()
		in := gtk.NewButtonWithLabel("in panel")
		p.open(SidePanel{ID: "side", Title: "T", Body: in, Width: 60, OnClose: func() { closed++ }})
		pumpUntil(t, what+": beside the chat", func() bool { return p.root.Mapped() && !p.overlaid() && p.revealer.ChildRevealed() })
		in.GrabFocus()
		pumpUntil(t, what+": focus in the panel", func() bool { return focusOn(win, in) })
		return in
	}

	in := open("hook")
	p.close("")
	if !focusOn(win, v.input.view) || focusOn(win, in) || closed != 0 {
		t.Fatalf("at the close: composer focused %v, panel focused %v, OnClose ran %d", focusOn(win, v.input.view), focusOn(win, in), closed)
	}
	if animationsEnabled() && !p.root.Visible() {
		t.Fatal("the panel did not slide out")
	}
	pumpUntil(t, "closed", func() bool { return closed == 1 })
	if !focusOn(win, v.input.view) {
		t.Fatal("the composer lost the focus as the panel finished closing")
	}

	p.refocus = nil
	in = open("no hook")
	p.close("")
	if f := win.Focus(); f != nil && (sameObject(f, in) || gtk.BaseWidget(f).IsAncestor(p.root)) {
		t.Fatal("without a hook the focus stayed in the closing panel")
	}
	pumpUntil(t, "closed (2)", func() bool { return closed == 2 })

	p.refocus = v.focusAfterPanel
	open("closeNow")
	p.closeNow()
	if closed != 3 || focusOn(win, v.input.view) {
		t.Fatalf("closeNow: OnClose %d, composer focused %v", closed, focusOn(win, v.input.view))
	}
}

// A panel replacing another (open while one is open) keeps the keyboard
// focus in the panel area: the old panel's close does not hand it to the
// composer.
func TestSidePanelReplaceKeepsFocusOutOfComposer(t *testing.T) {
	v, p, _, _, win := coverSetup(t)
	refocused := 0
	p.refocus = func() { refocused++; v.focusAfterPanel() }
	inPanel := gtk.NewButtonWithLabel("in panel")
	closed := 0
	p.open(SidePanel{ID: "a", Title: "A", Body: inPanel, Width: 60, OnClose: func() { closed++ }})
	pumpUntil(t, "beside the chat", func() bool { return gtk.BaseWidget(v.Root).Mapped() && p.root.Mapped() && !p.overlaid() })
	inPanel.GrabFocus()
	pumpUntil(t, "focus in the panel", func() bool { return focusOn(win, inPanel) })
	inNew := gtk.NewButtonWithLabel("in new panel")
	p.open(SidePanel{ID: "b", Title: "B", Body: inNew, Width: 60})
	pumpFrames(t, win, 2)
	if closed != 1 || p.id() != "b" {
		t.Fatalf("replaced panel: OnClose ran %d times, open %q", closed, p.id())
	}
	if refocused != 0 || focusOn(win, v.input.view) {
		t.Fatalf("replacing the panel moved the focus to the composer (refocus ran %d times)", refocused)
	}
	// Closing the new panel with the focus in it still refocuses.
	inNew.GrabFocus()
	pumpUntil(t, "focus in the new panel", func() bool { return focusOn(win, inNew) })
	p.close("")
	pumpUntil(t, "composer focused after close", func() bool { return focusOn(win, v.input.view) })
	if refocused != 1 {
		t.Fatalf("refocus ran %d times on close", refocused)
	}
}

// Widgets outside any window: the focus helpers do nothing.
func TestFocusHelpersWithoutWindow(t *testing.T) {
	testUI(t)
	if windowOf(gtk.NewLabel("x")) != nil {
		t.Fatal("a window for an unparented widget")
	}
	p := newSidePanelHost()
	if p.hasFocus() {
		t.Fatal("focus in a panel without a window")
	}
	c := &Context{Ctx: context.Background(), Backend: newExtBackend(), Now: func() time.Time { return extT0 },
		Dark: func() bool { return false }, Post: func(f func()) { coreglib.IdleAdd(f) }}
	v := NewChatView(c)
	v.focusAfterPanel() // no window: nothing to focus
	if v.window() != nil {
		t.Fatal("a window for an unshown chat view")
	}
}
