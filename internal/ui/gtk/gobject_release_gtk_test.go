// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Object lifetime under gotk4 v0.4.1: a GObject whose only remaining
// reference is gotk4's toggle reference is finalized once Go drops its
// wrapper (v0.3.1 never finalized it: the M4 T8 leak). These tests count
// GObject finalizations through g_object_weak_ref and Go wrapper
// collections through runtime.AddCleanup.

// collectGarbage runs the Go GC and the main loop until done() holds or
// the rounds run out. gotk4 queues the toggle-reference removal of a
// collected wrapper on the default main context, so both are needed.
func collectGarbage(done func() bool) {
	for i := 0; i < 60 && !done(); i++ {
		runtime.GC()
		pumpFor(25 * time.Millisecond)
	}
}

// watchFinalize counts obj's finalization in n. The notify must not
// reference obj.
func watchFinalize(obj coreglib.Objector, n *atomic.Int32) {
	coreglib.WeakRefObject(obj, func() { n.Add(1) })
}

// leakTestMessage is message i of the row-release tests: every bubble part
// kind (text with a link preview, reactions and a quote; image, video,
// audio, document, sticker, poll and contact bodies) shows up.
func leakTestMessage(i int) model.Message {
	m := model.Message{ID: fmt.Sprint(i), ChatID: "c", FromMe: i%2 == 0, Kind: model.KindText,
		Text: fmt.Sprintf("message %d with some words to wrap", i), Status: model.StatusRead, At: extT0}
	switch i % 10 {
	case 1:
		m.Text = "see https://example.com"
		m.LinkPreview = &model.LinkPreview{URL: "https://example.com", Title: "Example", HasPoster: true}
	case 2:
		m.Reactions = &model.ReactionSet{Items: []model.Reaction{{SenderID: "a@s.whatsapp.net", Emoji: "👍"}}}
	case 3:
		m.ReplyToID = "0"
		m.Quote = &model.Quote{MessageID: "0", Text: "quoted"}
	case 4:
		m.Kind, m.Media = model.KindImage, &model.Media{Mime: "image/png", Width: 64, Height: 48}
	case 5:
		m.Kind, m.Media = model.KindVideo, &model.Media{Mime: "video/mp4", Width: 64, Height: 48}
	case 6:
		m.Kind, m.Media = model.KindAudio, &model.Media{Mime: "audio/ogg", Voice: true}
	case 7:
		m.Kind, m.Media = model.KindDocument, &model.Media{Mime: "application/pdf", FileName: "a.pdf"}
	case 8:
		m.Kind, m.Media = model.KindSticker, &model.Media{Mime: "image/webp", Width: 64, Height: 64}
	case 9:
		if i%20 == 9 {
			m.Kind, m.Poll = model.KindPoll, &model.Poll{Question: "q", Options: []string{"a", "b"}}
		} else {
			m.Kind, m.Contact = model.KindContact, &model.ContactCard{DisplayName: "x",
				Contacts: []model.SharedContact{{Name: "x", Phone: "+1"}}}
		}
	}
	return m
}

// watchTree counts the finalization of root and every widget under it in
// n and returns how many it watches.
func watchTree(root gtk.Widgetter, n *atomic.Int32) int {
	w := gtk.BaseWidget(root)
	watchFinalize(w, n)
	count := 1
	for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		count += watchTree(c, n)
	}
	return count
}

// TestTimelineRowsReleased creates bound message rows (every bubble part
// kind) in a window, takes them out again, tears them down the way the
// chat view's list factory does and drops them; the row roots, every
// widget under them and the Go rows must be freed.
//
// Before the fix none was: callbacks inside a row captured the row's own
// widgets, and gotk4 keeps the Go closures of a widget held by C (a child
// in its parent, a controller on its widget) strongly reachable, so the
// row's wrappers, and through their toggle references the GObjects, were
// never released (see gobject_release.go).
func TestTimelineRowsReleased(t *testing.T) {
	testUI(t)
	const n = 40
	var finalized, widgetsFreed, collected atomic.Int32
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	win := showInWindow(t, box)
	defer win.Destroy()

	widgets := 0
	func() {
		c := testRowContext()
		rows := make([]*timelineRow, 0, n)
		for i := range n {
			w := newTimelineRow(c)
			w.bind(msgRow(leakTestMessage(i)), i%3 == 0)
			watchFinalize(w.root, &finalized)
			runtime.AddCleanup(w, func(int) { collected.Add(1) }, 0)
			box.Append(w.root)
			rows = append(rows, w)
		}
		iterate(func() bool { return rows[n-1].root.Mapped() })
		for _, w := range rows {
			widgets += watchTree(w.root, &widgetsFreed)
		}
		for _, w := range rows {
			box.Remove(w.root)
			w.teardown()
		}
	}()
	collectGarbage(func() bool {
		return finalized.Load() == n && collected.Load() == n && int(widgetsFreed.Load()) == widgets
	})
	t.Logf("rows: %d/%d GObjects finalized, %d/%d Go rows collected, %d/%d widgets finalized",
		finalized.Load(), n, collected.Load(), n, widgetsFreed.Load(), widgets)
	if finalized.Load() < n-2 || collected.Load() < n-2 {
		t.Fatalf("dropped rows leak: %d/%d finalized, %d/%d collected (want >= %d)",
			finalized.Load(), n, collected.Load(), n, n-2)
	}
	if got := int(widgetsFreed.Load()); got < widgets*95/100 {
		t.Fatalf("widgets inside dropped rows leak: %d/%d finalized", got, widgets)
	}
}

// TestDroppedWidgetsReleased: plain widgets made by Go and never parented
// (floating refs sunk by gotk4), parented then removed, and a popover
// parented to a removed button.
func TestDroppedWidgetsReleased(t *testing.T) {
	testUI(t)
	const n = 30
	var finalized atomic.Int32
	parent := gtk.NewBox(gtk.OrientationVertical, 0)
	win := showInWindow(t, parent)
	defer win.Destroy()
	func() {
		for i := range n {
			l := gtk.NewLabel(fmt.Sprint(i))
			watchFinalize(l, &finalized)
			switch i % 3 {
			case 1:
				parent.Append(l)
				parent.Remove(l)
			case 2:
				b := gtk.NewButton()
				pop := gtk.NewPopover()
				pop.SetChild(l)
				pop.SetParent(b)
				b.ConnectClicked(func() { pop.Popup() })
				parent.Append(b)
				parent.Remove(b)
				pop.Unparent()
			}
		}
	}()
	collectGarbage(func() bool { return finalized.Load() == n })
	t.Logf("widgets: %d/%d finalized", finalized.Load(), n)
	if finalized.Load() < n-1 {
		t.Fatalf("dropped widgets leak: %d/%d finalized", finalized.Load(), n)
	}
}

// TestLiveWidgetsSurviveGC: the other side of a working finalizer — a
// widget referenced only from C (in a window), whose Go wrapper is gone,
// must stay alive with its signal handlers, and come back as the same
// Go-side state when looked up again.
func TestLiveWidgetsSurviveGC(t *testing.T) {
	testUI(t)
	var finalized atomic.Int32
	var clicks atomic.Int32
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	win := showInWindow(t, box)
	defer win.Destroy()
	func() {
		for range 10 {
			b := gtk.NewButton()
			b.SetLabel("x")
			b.ConnectClicked(func() { clicks.Add(1) })
			watchFinalize(b, &finalized)
			box.Append(b)
		}
	}()
	collectGarbage(func() bool { return false })
	if finalized.Load() != 0 {
		t.Fatalf("%d widgets still in the window were finalized", finalized.Load())
	}
	count := 0
	for c := box.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		gtk.BaseWidget(c).Emit("clicked")
		count++
	}
	if count != 10 || clicks.Load() != 10 {
		t.Fatalf("%d children, %d clicks after GC; want 10/10", count, clicks.Load())
	}
}

// TestChatViewTornDownRowsFreed: rows the chat view's list factory tears
// down (here when a long chat is replaced by a short one) are freed, Go
// rows and GObjects, with all extensions registered.
func TestChatViewTornDownRowsFreed(t *testing.T) {
	testUI(t)
	c := &Context{Ctx: context.Background(), Backend: newExtBackend(), Now: func() time.Time { return extT0 },
		Dark: func() bool { return false }, Post: func(f func()) { coreglib.IdleAdd(f) }}
	v := NewChatView(c)
	win := showInWindow(t, v.Root)
	defer win.Destroy()
	v.Open(model.Chat{ID: "alice@s.whatsapp.net", Name: "Alice"})
	pumpUntil(t, "alice loaded", func() bool { return v.ctl.loaded && v.tickID == 0 })

	var finalized, collected atomic.Int32
	tracked := map[uintptr]bool{} // row roots
	func() {
		for _, w := range v.items {
			watchFinalize(w.root, &finalized)
			runtime.AddCleanup(w, func(int) { collected.Add(1) }, 0)
			tracked[coreglib.InternObject(w.root).Native()] = true
		}
	}()
	v.Open(model.Chat{ID: "bob@s.whatsapp.net", Name: "Bob"})
	pumpUntil(t, "bob loaded", func() bool { return v.ctl.loaded && v.tickID == 0 && len(v.rows) < 10 })
	live := 0
	for _, w := range v.items {
		if tracked[coreglib.InternObject(w.root).Native()] {
			live++
		}
	}
	torn := int32(len(tracked) - live)
	if torn < 10 {
		t.Fatalf("only %d of %d rows were torn down", torn, len(tracked))
	}
	collectGarbage(func() bool { return finalized.Load() >= torn && collected.Load() >= torn })
	t.Logf("%d rows, %d torn down: %d GObjects finalized, %d Go rows collected", len(tracked), torn, finalized.Load(), collected.Load())
	if finalized.Load() < torn-2 || collected.Load() < torn-2 {
		t.Fatalf("torn-down rows leak: %d/%d finalized, %d/%d collected", finalized.Load(), torn, collected.Load(), torn)
	}
	if !v.Root.(*gtk.Box).Mapped() {
		t.Fatal("chat view unmapped")
	}
}

// TestReleaseGoHandlersBreaksCycles: a label whose click gesture captures
// the label and whose parent box's draw func-bearing sibling captures the
// box (the row pattern) is never freed once dropped; after
// releaseGoHandlers it is. The handlers are gone, the widgets still work.
func TestReleaseGoHandlersBreaksCycles(t *testing.T) {
	testUI(t)
	parent := gtk.NewBox(gtk.OrientationVertical, 0)
	win := showInWindow(t, parent)
	defer win.Destroy()

	build := func(n *atomic.Int32, clicks *atomic.Int32) (*gtk.Box, *gtk.Button) {
		root := gtk.NewBox(gtk.OrientationVertical, 0)
		label := gtk.NewLabel("x")
		click := gtk.NewGestureClick()
		click.ConnectPressed(func(int, float64, float64) { label.SetText("pressed") })
		label.AddController(click)
		da := gtk.NewDrawingArea()
		da.SetDrawFunc(func(*gtk.DrawingArea, *cairo.Context, int, int) { _ = root })
		btn := gtk.NewButton()
		btn.ConnectClicked(func() { clicks.Add(1); _ = root })
		root.Append(label)
		root.Append(da)
		root.Append(btn)
		watchTree(root, n)
		parent.Append(root)
		return root, btn
	}

	var leaked, freed, clicks atomic.Int32
	func() {
		root, _ := build(&leaked, &clicks)
		parent.Remove(root)
	}()
	var kept *gtk.Button
	func() {
		root, btn := build(&freed, &clicks)
		releaseGoHandlers(root)
		kept = btn // a stale reference into the released tree stays usable
		btn.Emit("clicked")
		parent.Remove(root)
	}()
	if clicks.Load() != 0 {
		t.Fatalf("released handler ran %d times", clicks.Load())
	}
	kept.SetLabel("still valid")
	kept = nil
	collectGarbage(func() bool { return freed.Load() == 4 })
	if freed.Load() != 4 {
		t.Fatalf("released tree: %d/4 widgets finalized", freed.Load())
	}
	if leaked.Load() != 0 { // the control group: the cycle releaseGoHandlers breaks
		t.Fatalf("unreleased tree: %d/4 widgets finalized, want 0 (the leak this guards against is gone: revisit gobject_release.go)", leaked.Load())
	}
	releaseGoHandlers(nil) // no-op
}

// TestRowMenuDetach: a detached menu (row torn down) drops its widgets and
// the bound-message lookup and does nothing when its leftover callbacks
// (the shortcut, the action group's action) still fire.
func TestRowMenuDetach(t *testing.T) {
	testUI(t)
	w := newTimelineRow(testRowContext())
	if w.menu == nil {
		t.Skip("no message actions registered")
	}
	w.bind(msgRow(leakTestMessage(0)), false)
	m := w.menu
	if _, ok := m.message(); !ok {
		t.Fatal("bound row has no message context")
	}
	w.teardown()
	if m.ctx != nil || m.bubble != nil || m.row != nil || m.chevron != nil || m.popover != nil {
		t.Fatal("detach kept references")
	}
	if _, ok := m.message(); ok {
		t.Fatal("detached menu still has a message")
	}
	if m.open(nil) || m.doubleClick(1, 1) {
		t.Fatal("detached menu opened or ran an action")
	}
	m.run("reply")
	m.close()
	m.detach() // twice is fine
	var nilMenu *rowMenu
	nilMenu.detach()
}

// TestSidebarTornDownRowsFreed: chat-list rows the sidebar's list factory
// tears down (the list shrinks) are freed, GObjects and Go rows.
func TestSidebarTornDownRowsFreed(t *testing.T) {
	testUI(t)
	s := NewSidebar(&Context{Now: func() time.Time { return extT0 }})
	win := showInWindow(t, s.Root)
	defer win.Destroy()
	chats := make([]model.Chat, 60)
	for i := range chats {
		chats[i] = model.Chat{ID: fmt.Sprintf("%d@s.whatsapp.net", i), Name: fmt.Sprint("Chat ", i),
			LastMessage: "hello", LastAt: extT0.Add(-time.Duration(i) * time.Minute), Unread: i % 3}
	}
	s.SetChats(chats)
	pumpUntil(t, "rows set up", func() bool { return len(s.rows) > 10 })
	pumpFor(100 * time.Millisecond)

	var finalized, collected atomic.Int32
	tracked := map[uintptr]bool{}
	func() {
		for _, r := range s.rows {
			watchFinalize(r.root, &finalized)
			runtime.AddCleanup(r, func(int) { collected.Add(1) }, 0)
			tracked[coreglib.InternObject(r.root).Native()] = true
		}
	}()
	s.SetChats(chats[:2])
	pumpFor(100 * time.Millisecond)
	live := 0
	for _, r := range s.rows {
		if tracked[coreglib.InternObject(r.root).Native()] {
			live++
		}
	}
	torn := int32(len(tracked) - live)
	if torn < 5 {
		t.Fatalf("only %d of %d rows were torn down", torn, len(tracked))
	}
	collectGarbage(func() bool { return finalized.Load() >= torn && collected.Load() >= torn })
	t.Logf("%d rows, %d torn down: %d GObjects finalized, %d Go rows collected", len(tracked), torn, finalized.Load(), collected.Load())
	if finalized.Load() < torn-1 || collected.Load() < torn-1 {
		t.Fatalf("torn-down sidebar rows leak: %d/%d finalized, %d/%d collected", finalized.Load(), torn, collected.Load(), torn)
	}
}

// rowTracker follows every timeline row a chat view sets up (polled, e.g.
// per bench frame) without keeping any alive, and counts the freed ones.
type rowTracker struct {
	seen                 map[weak.Pointer[timelineRow]]struct{}
	finalized, collected atomic.Int32
}

func newRowTracker() *rowTracker {
	return &rowTracker{seen: map[weak.Pointer[timelineRow]]struct{}{}}
}

// poll registers the rows v holds now.
func (rt *rowTracker) poll(v *ChatView) {
	for _, w := range v.items {
		p := weak.Make(w)
		if _, ok := rt.seen[p]; ok {
			continue
		}
		rt.seen[p] = struct{}{}
		watchFinalize(w.root, &rt.finalized)
		runtime.AddCleanup(w, func(int) { rt.collected.Add(1) }, 0)
	}
}

// torn is how many tracked rows v no longer holds.
func (rt *rowTracker) torn(v *ChatView) int {
	live := 0
	for _, w := range v.items {
		if _, ok := rt.seen[weak.Make(w)]; ok {
			live++
		}
	}
	return len(rt.seen) - live
}

func (rt *rowTracker) String() string {
	return fmt.Sprintf("%d rows set up, %d GObjects finalized, %d Go rows collected",
		len(rt.seen), rt.finalized.Load(), rt.collected.Load())
}

// TestKeepWithWidget: a value kept with a widget lives while the widget is
// in a window, whatever Go still refers to and also after
// releaseGoHandlers; it goes, and the widget is finalized, once the widget
// is dropped, also when the value refers to the widget itself.
func TestKeepWithWidget(t *testing.T) {
	testUI(t)
	type kept struct{ self *gtk.Label }
	parent := gtk.NewBox(gtk.OrientationVertical, 0)
	win := showInWindow(t, parent)
	defer win.Destroy()
	const n = 20
	var finalized, collected atomic.Int32
	func() {
		for i := range n {
			l := gtk.NewLabel(fmt.Sprint(i))
			v := &kept{self: l}
			runtime.AddCleanup(v, func(int) { collected.Add(1) }, 0)
			if !keepWithWidget(l, v) {
				t.Fatal("a live label has no Go state")
			}
			watchFinalize(l, &finalized)
			parent.Append(l)
			if i%2 == 0 {
				releaseGoHandlers(l)
			}
		}
	}()
	collectGarbage(func() bool { return false })
	if finalized.Load() != 0 || collected.Load() != 0 {
		t.Fatalf("in the window: %d labels finalized, %d kept values collected; want none", finalized.Load(), collected.Load())
	}
	for c := parent.FirstChild(); c != nil; c = parent.FirstChild() {
		parent.Remove(c)
	}
	collectGarbage(func() bool { return finalized.Load() == n && collected.Load() == n })
	if finalized.Load() < n-1 || collected.Load() < n-1 {
		t.Fatalf("dropped: %d/%d labels finalized, %d/%d kept values collected", finalized.Load(), n, collected.Load(), n)
	}
}
