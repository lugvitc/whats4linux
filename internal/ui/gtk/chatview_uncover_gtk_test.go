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
