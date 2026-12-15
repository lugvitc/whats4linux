// Excluded from -race builds; see sidebar_gtk_test.go for why.

//go:build !race

package gtkui

import (
	"context"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// TestChatViewGTK drives the real widgets against the fake backend: first
// page lands at the bottom, scrolling to the top pages in older history
// without jumping, and the composer sends. Needs a display; skipped without.
func TestChatViewGTK(t *testing.T) {
	if testing.Short() {
		t.Skip("GTK test skipped in -short mode")
	}
	testUI(t)
	isolateExtensions(t) // the M2 rows: milestone message actions would add menu sections

	fb, err := fake.New(fake.Options{Scenario: "default", Seed: 1, AvatarDir: t.TempDir(), StatusStep: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := newMainLoopPoster()
	defer p.shutdown()
	c := &Context{Ctx: ctx, Backend: fb, Now: time.Now, Dark: func() bool { return false }, Post: p.post}

	assets, err := prepareAssets()
	if err != nil {
		t.Fatal(err)
	}
	css, err := embeddedCSS(dirURI(assets))
	if err != nil {
		t.Fatal(err)
	}
	prov := gtk.NewCSSProvider()
	loadCSSChecked(prov, css)
	win := gtk.NewWindow()
	gtk.StyleContextAddProviderForDisplay(gtk.BaseWidget(win).Display(), prov, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
	defer gtk.StyleContextRemoveProviderForDisplay(gtk.BaseWidget(win).Display(), prov) // the display outlives the test
	v := NewChatView(c)
	win.SetChild(v.Root)
	win.SetDefaultSize(900, 700)
	// A tiling compositor sizes the window as it likes (a 38 px viewport
	// was seen with several test windows open): the scroll checks need a
	// real page.
	gtk.BaseWidget(v.Root).SetSizeRequest(900, 700)
	win.Present()
	defer win.Destroy()

	mc := glib.MainContextDefault()
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			mc.Iteration(false)
			time.Sleep(time.Millisecond)
		}
	}
	// spin runs the loop for d (idles, timers and whatever frames come).
	spin := func(d time.Duration) {
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			mc.Iteration(false)
			time.Sleep(time.Millisecond)
		}
	}
	// settle waits until the list's frame clock has drawn n more frames.
	// Row heights, the scroll anchor and the adjustment are only updated
	// in a frame's layout phase, and a busy compositor may not ask for a
	// frame for hundreds of milliseconds: a fixed spin can end before any
	// layout ran (the old "position not preserved: value 0" flake).
	// The tick callback asks for the frames: nothing else need be animating
	// for them to come (a backend without a compositor, or a view where
	// nothing visible changed, draws no frame unless one is requested).
	settle := func(what string, n int64) {
		t.Helper()
		var ticks int64
		id := v.list.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
			ticks++
			return true
		})
		defer v.list.RemoveTickCallback(id)
		// Tick k runs before frame k's layout: n+1 ticks follow n layouts.
		waitFor(what, func() bool { return ticks > n })
	}

	v.Open(model.Chat{ID: fake.AliceChatID, Name: "Alice Johnson"})
	waitFor("first page", v.Loaded)
	// Loaded also holds when the pin to the bottom got no frame for
	// pinStall (a busy compositor); the pin then finishes when frames
	// resume and scrolls to the end again, undoing the scroll below.
	waitFor("pin to bottom", func() bool { return v.tickID == 0 })
	spin(200 * time.Millisecond)
	if n := len(v.ctl.msgs); n != chatPageSize {
		t.Fatalf("first page = %d messages", n)
	}
	if int(v.keys.NItems()) != len(v.rows) {
		t.Fatalf("list has %d items, rows %d", v.keys.NItems(), len(v.rows))
	}
	if !v.atBottom() {
		t.Fatalf("not at bottom after open: value %v page %v upper %v", v.adj.Value(), v.adj.PageSize(), v.adj.Upper())
	}
	if len(v.bound) == 0 {
		t.Fatal("no rows bound")
	}
	if v.subtitle.Visible() || v.input.placeholder.Label() != "Type a message" {
		t.Fatalf("subtitle visible %v, placeholder %q", v.subtitle.Visible(), v.input.placeholder.Label())
	}
	// Bubbles use at most 85% of the list (65% on a window past the lg
	// breakpoint, which a tiling compositor may give it).
	listW := v.list.Width()
	for _, w := range v.bound {
		if bw := w.bubble.Width(); w.row.Visible() && float64(bw) > 0.85*float64(listW)+1 {
			t.Fatalf("bubble %s is %dpx in a %dpx list", w.key, bw, listW)
		}
	}
	// Bound bubbles reflect their message's flags.
	for key, w := range v.bound {
		r := v.byKey[key]
		if r.Kind != view.RowMessage {
			continue
		}
		// A deleted message shows neither mark.
		edited, fwd := r.Msg.Edited && !r.Msg.Deleted, r.Msg.Forwarded && !r.Msg.Deleted
		if w.edited.Visible() != edited || w.forwarded.Visible() != fwd ||
			w.ticks.Visible() != r.Msg.FromMe || w.sender.Visible() {
			t.Fatalf("row %s: edited %v/%v forwarded %v/%v ticks %v/%v sender %v", key,
				w.edited.Visible(), edited, w.forwarded.Visible(), fwd,
				w.ticks.Visible(), r.Msg.FromMe, w.sender.Visible())
		}
	}

	// Scroll to the top: one older page loads and the view stays where the
	// user was (it does not sit at the new top and cascade-load).
	v.adj.SetValue(0)
	waitFor("older page", func() bool { return len(v.ctl.msgs) == 2*chatPageSize })
	settle("layout after prepending", 3)
	spin(300 * time.Millisecond) // a cascade would start another page now
	if n := len(v.ctl.msgs); n != 2*chatPageSize {
		t.Fatalf("after one scroll to top: %d messages (cascade?)", n)
	}
	if v.adj.Value() < loadOlderPx {
		t.Fatalf("position not preserved: value %v after prepending", v.adj.Value())
	}

	// Scroll up a bit: an incoming message must not yank the view down.
	v.adj.SetValue(v.adj.Value() + 50)
	settle("layout after scrolling", 2)
	before := v.adj.Value()
	in := model.Message{ID: "in-test", ChatID: fake.AliceChatID, SenderID: fake.AliceChatID,
		At: time.Now().Add(-time.Minute), Kind: model.KindText, Text: "incoming"} // after the fixture, before the send below
	v.Apply(model.Event{Type: model.EventNewMessage, ChatID: in.ChatID, Message: &in})
	settle("layout after the incoming message", 3)
	if v.atBottom() || v.adj.Value() < before-1 || v.adj.Value() > before+1 {
		t.Fatalf("incoming message moved a scrolled-up view: %v → %v", before, v.adj.Value())
	}

	// Send from the composer: input clears, the pending bubble appears at
	// the bottom and its ticks progress through status events.
	v.input.buf.SetText("hello from the test")
	if !v.input.send.Sensitive() {
		t.Fatal("send button disabled with text")
	}
	v.input.submit()
	if v.input.text() != "" {
		t.Fatal("composer not cleared after send")
	}
	if v.input.send.Sensitive() {
		t.Fatal("send button enabled with empty input")
	}
	waitFor("sent message", func() bool {
		last := v.rows[len(v.rows)-1]
		return last.Kind == view.RowMessage && last.Msg.Text == "hello from the test"
	})
	settle("pin to bottom after sending", pinFrames+1)
	if !v.atBottom() {
		t.Fatal("not at bottom after sending")
	}
	// Route backend status events to the view as the app does.
	events := fb.Events()
	waitFor("read receipt", func() bool {
		for {
			select {
			case ev := <-events:
				if ev.Type == model.EventMessageStatus && ev.ChatID == fake.AliceChatID {
					v.Apply(ev)
				}
				continue
			default:
			}
			break
		}
		last := v.rows[len(v.rows)-1].Msg
		return last.Status == model.StatusRead
	})
	sentKey := v.rows[len(v.rows)-1].Key
	if w := v.bound[sentKey]; w == nil || w.status != model.StatusRead {
		t.Fatal("bound bubble not updated to read")
	}

	// Switching chats keeps a per-chat draft.
	v.input.buf.SetText("draft for alice")
	v.Open(model.Chat{ID: fake.GroupChatID, Name: "Family", Kind: model.ChatGroup})
	if v.input.text() != "" {
		t.Fatal("draft leaked into another chat")
	}
	waitFor("group page", v.Loaded)
	spin(200 * time.Millisecond)
	// Group: first received bubble of a run has the silhouette avatar and a
	// sender name in the sender's profile color.
	groupRows := 0
	for key, w := range v.bound {
		r := v.byKey[key]
		if r.Kind != view.RowMessage || r.Msg.FromMe {
			continue
		}
		groupRows++
		if !w.avatarSlot.Visible() {
			t.Fatalf("row %s: avatar column hidden in a group", key)
		}
		first := r.FirstInGroup
		if w.sender.Visible() != first || (w.avatar != nil && w.avatar.root.Visible() != first) {
			t.Fatalf("row %s: sender %v avatar visible mismatch (first %v)", key, w.sender.Visible(), first)
		}
		if first && (w.sender.Text() != senderName(r.Msg.SenderName) || w.senderShown != senderName(r.Msg.SenderName)+"\x00"+r.Msg.SenderID) {
			t.Fatalf("row %s: sender %q (%q)", key, w.sender.Text(), w.senderShown)
		}
	}
	if groupRows == 0 {
		t.Fatal("no received group rows bound")
	}
	checkLiveGroup(t, v, spin)
	v.Open(model.Chat{ID: fake.AliceChatID, Name: "Alice Johnson"})
	if v.input.text() != "draft for alice" {
		t.Fatalf("draft = %q", v.input.text())
	}
	waitFor("alice again", v.Loaded)

	checkColorSchemeProperty(t)
}

// checkColorSchemeProperty round-trips gtk-interface-color-scheme through
// setEnumProperty/systemScheme (gotk4 v0.4.1 reads the property back as
// gtk.InterfaceColorScheme, v0.3.1 read a plain int;
// GTK < 4.20 lacks the property, so the check is skipped there). Runs on the
// GTK thread of TestChatViewGTK.
func checkColorSchemeProperty(t *testing.T) {
	t.Helper()
	th := &theme{settings: gtk.SettingsGetDefault()}
	if th.settings == nil {
		t.Fatal("no default GtkSettings")
	}
	th.hasScheme = th.hasProperty(propColorScheme)
	if !th.hasScheme {
		t.Logf("GTK %d.%d lacks %s; fallback path only", gtk.GetMajorVersion(), gtk.GetMinorVersion(), propColorScheme)
		if got := th.systemScheme(); got != th.fallbackScheme {
			t.Fatalf("systemScheme() = %d, want fallback %d", got, th.fallbackScheme)
		}
		return
	}
	prev := th.systemScheme()
	defer setEnumProperty(th.settings, propColorScheme, prev)
	for _, want := range []int{schemeDark, schemeLight, schemeDefault} {
		setEnumProperty(th.settings, propColorScheme, want)
		if got := th.systemScheme(); got != want {
			t.Fatalf("after setting %d: systemScheme() = %d", want, got)
		}
	}
}
