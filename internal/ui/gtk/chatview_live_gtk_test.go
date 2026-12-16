// Excluded from -race builds; see sidebar_gtk_test.go for why.

//go:build !race

package gtkui

import (
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

// checkLiveGroup runs on the GTK thread of TestChatViewGTK with the fake
// family group open and loaded: named mentions, typing line, live edit and
// delete of bound bubbles, the history-sync row and keyboard link access.
func checkLiveGroup(t *testing.T, v *ChatView, spin func(time.Duration)) {
	t.Helper()

	// The fixture's second-to-last message mentions a member by number; the
	// bubble shows the member's name (learned from the timeline).
	var mention model.Entity
	var mentionKey string
	for key := range v.bound {
		r := v.byKey[key]
		if r.Kind != view.RowMessage {
			continue
		}
		for _, e := range r.Msg.Entities {
			if e.Type == textfmt.Mention {
				mention, mentionKey = e, key
			}
		}
	}
	if mentionKey == "" {
		t.Fatal("no bound message with a mention")
	}
	name := v.ctl.senderNames[mention.Data]
	if name == "" {
		t.Fatalf("mentioned member %s has no learned name", mention.Data)
	}
	if got := v.bound[mentionKey].text.Text(); !strings.HasPrefix(got, "@"+name+" ") {
		t.Fatalf("mention shown as %q, want @%s", got, name)
	}

	// Typing line in the header subtitle.
	v.Apply(model.Event{Type: model.EventTyping, ChatID: v.ChatID(), SenderID: mention.Data, Typing: true})
	if got := v.Subtitle(); got != name+" is typing…" || !v.subtitle.HasCSSClass("typing") {
		t.Fatalf("typing subtitle %q (class %v)", got, v.subtitle.HasCSSClass("typing"))
	}
	v.Apply(model.Event{Type: model.EventTyping, ChatID: v.ChatID(), SenderID: mention.Data, Typing: false})
	if v.Subtitle() != "" || v.subtitle.HasCSSClass("typing") {
		t.Fatal("typing line stayed after paused")
	}

	// Live edit, then delete, of a bound incoming bubble.
	var target view.Row
	for key, w := range v.bound {
		if r := v.byKey[key]; r.Kind == view.RowMessage && !r.Msg.FromMe && !r.Msg.Deleted && w.row.Visible() && key != mentionKey {
			target = r
			break
		}
	}
	if target.Msg == nil {
		t.Fatal("no bound incoming bubble")
	}
	edited := *target.Msg
	edited.Kind, edited.Edited = model.KindText, true
	edited.Text, edited.Entities = textfmt.Parse("edited *live*", nil)
	v.Apply(model.Event{Type: model.EventMessageUpdate, ChatID: v.ChatID(), MessageIDs: []string{edited.ID}, Message: &edited})
	spin(50 * time.Millisecond)
	w := v.bound[target.Key]
	if w == nil || w.text.Text() != "edited live" || !w.edited.Visible() {
		t.Fatalf("edited bubble %q edited-label %v", w.text.Text(), w.edited.Visible())
	}
	v.Apply(model.Event{Type: model.EventMessageDeleted, ChatID: v.ChatID(), MessageIDs: []string{edited.ID}})
	spin(50 * time.Millisecond)
	if w = v.bound[target.Key]; w == nil || w.text.Text() != "This message was deleted" || w.placeholder == nil || !w.placeholder.Visible() || w.edited.Visible() {
		t.Fatalf("deleted bubble %q", w.text.Text())
	}

	// History-sync row.
	v.SetHistoryProgress(42)
	if !v.HistoryVisible() || v.historyLabel.Text() != "Syncing chat history… 42%" || v.historyBar.Fraction() != 0.42 {
		t.Fatalf("history row %v %q %v", v.HistoryVisible(), v.historyLabel.Text(), v.historyBar.Fraction())
	}
	v.SetHistoryProgress(100)
	if v.HistoryVisible() {
		t.Fatal("history row shown at 100%")
	}

	// A contact name that arrives later relabels the mention in place.
	v.ctl.gotName(mention.Data, "Papa Ji")
	for wait := time.Now().Add(5 * time.Second); !strings.HasPrefix(v.bound[mentionKey].text.Text(), "@Papa Ji ") && time.Now().Before(wait); {
		spin(5 * time.Millisecond) // the coalesced names restyle runs from the main loop
	}
	if got := v.bound[mentionKey].text.Text(); !strings.HasPrefix(got, "@Papa Ji ") {
		t.Fatalf("after rename %q", got)
	}

	// A refresh refetches the newest page; nothing changes on screen.
	rows := len(v.rows)
	v.Refresh()
	waitIdle := time.Now().Add(5 * time.Second)
	for v.ctl.refreshing && time.Now().Before(waitIdle) {
		spin(5 * time.Millisecond)
	}
	if v.ctl.refreshing || len(v.rows) != rows {
		t.Fatalf("refresh: in flight %v, rows %d → %d", v.ctl.refreshing, rows, len(v.rows))
	}

	// Visible unread messages are acknowledged only while focused, and only
	// those inside the viewport.
	for key := range v.bound {
		if id, ok := strings.CutPrefix(key, "m_"); ok {
			v.ctl.markUnread(id)
		}
	}
	v.focused = func() bool { return false }
	v.reportVisible()
	if len(v.ctl.pendingRead) != 0 {
		t.Fatal("unfocused window acknowledged messages")
	}
	v.focused = func() bool { return true }
	v.reportVisible()
	if len(v.ctl.pendingRead) == 0 {
		t.Fatal("no visible message queued for a receipt")
	}
	height := float32(v.scroll.Height())
	for id := range v.ctl.pendingRead {
		w := v.bound["m_"+id]
		if w == nil {
			t.Fatalf("queued %s is not bound", id)
		}
		b, ok := w.root.ComputeBounds(v.scroll)
		if !ok || b.Y()+b.Height() <= 0 || b.Y() >= height {
			t.Fatalf("queued %s is off screen", id)
		}
	}
	v.focused = v.windowFocused
	v.ctl.resetRead()

	checkLinkKeys(t, v)
	checkFocusWatch(t, v, spin)
}

// checkFocusWatch: a mapped view watches its window's is-active, a second
// view in its own window stops watching when that window is destroyed.
func checkFocusWatch(t *testing.T, v *ChatView, spin func(time.Duration)) {
	t.Helper()
	if v.focusWin == nil || v.focusSig == 0 {
		t.Fatal("mapped view does not watch window focus")
	}
	other := NewChatView(v.c)
	win := gtk.NewWindow()
	win.SetChild(other.Root)
	win.Present()
	// Mapping waits for the compositor; poll instead of a fixed spin.
	for deadline := time.Now().Add(10 * time.Second); other.focusWin == nil && time.Now().Before(deadline); {
		spin(10 * time.Millisecond)
	}
	if other.focusWin == nil {
		t.Fatal("second view not watching")
	}
	win.Destroy()
	for deadline := time.Now().Add(10 * time.Second); other.focusWin != nil && time.Now().Before(deadline); {
		spin(10 * time.Millisecond)
	}
	if other.focusWin != nil || other.focusSig != 0 {
		t.Fatal("watcher kept after destroy")
	}
}

// checkLinkKeys: a bubble with links is focusable, lists "Open link" entries
// in its context menu and opens a link through the action.
func checkLinkKeys(t *testing.T, v *ChatView) {
	t.Helper()
	isolateExtensions(t) // registered message actions wrap the link entries in a section
	var opened []string
	prev := openLinkFn
	openLinkFn = func(l string) { opened = append(opened, l) }
	defer func() { openLinkFn = prev }()

	// Without message actions (milestones register some): the label menu
	// is the bare link menu.
	isolateExtensions(t)
	w := newTimelineRow(v.c)
	text, ents := textfmt.Parse("see https://a.example/x and https://b.example", nil)
	m := model.Message{ID: "l1", ChatID: "x", Kind: model.KindText, Text: text, Entities: ents}
	w.bind(view.Row{Kind: view.RowMessage, Key: "m_l1", Msg: &m}, false)
	if !w.text.Focusable() {
		t.Fatal("bubble text not focusable")
	}
	menu, ok := w.text.ExtraMenu().(*gio.Menu)
	if !ok || menu == nil || menu.NItems() != 2 {
		t.Fatalf("link menu %T", w.text.ExtraMenu())
	}
	if !w.text.ActivateAction(linkActionGroup+"."+linkAction, glib.NewVariantString("https://b.example")) {
		t.Fatal("open-link action not found")
	}
	if len(opened) != 1 || opened[0] != "https://b.example" {
		t.Fatalf("opened %v", opened)
	}
	// Rebinding to a message without links clears the menu.
	plain := model.Message{ID: "l2", ChatID: "x", Kind: model.KindText, Text: "no links"}
	w.bind(view.Row{Kind: view.RowMessage, Key: "m_l2", Msg: &plain}, false)
	if w.text.ExtraMenu() != nil {
		t.Fatal("menu kept for a message without links")
	}
}

func TestBubblePlaceholderIcon(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	w := newTimelineRow(testRowContext())
	defer w.release()
	m := model.Message{ID: "pic", Kind: model.KindImage}
	m.Text, m.Entities = textfmt.Parse("📷 *Photo*", nil)
	w.bind(msgRow(m), false)
	text := w.text.Text()
	if text != "Photo\n📷 Photo" || len(w.spans) != 1 || text[w.spans[0].Start:w.spans[0].End] != "Photo" || !w.spans[0].Bold {
		t.Fatalf("caption %q, spans %+v", text, w.spans)
	}
	m.ID, m.Kind = "text", model.KindText
	w.bind(msgRow(m), false)
	if w.placeholder.Visible() || w.text.Text() != "📷 Photo" {
		t.Fatal("recycled row changed the user's emoji")
	}
}
