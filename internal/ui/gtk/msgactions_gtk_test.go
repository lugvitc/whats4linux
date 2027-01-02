// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

// popoverLabels lists the action labels of an open message menu.
func popoverLabels(p *gtk.Popover) []string {
	var out []string
	box, ok := p.Child().(*gtk.Box)
	if !ok {
		return nil
	}
	for c := box.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		b := c.(*gtk.Button)
		row := b.Child().(*gtk.Box)
		out = append(out, gtk.BaseWidget(row.LastChild()).Cast().(*gtk.Label).Text())
	}
	return out
}

func TestMessageMenuTriggers(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	var ran []string
	var last MessageActionCtx
	act := func(id string) func(MessageActionCtx) {
		return func(a MessageActionCtx) { ran = append(ran, id); last = a }
	}
	registerMessageAction(MessageAction{ID: "reply", Label: "Reply", Order: 10, DoubleClick: true, Activate: act("reply")})
	registerMessageAction(MessageAction{ID: "edit", Label: "Edit", Order: 20, Icon: &iconChatSend,
		Visible: func(a MessageActionCtx) bool { return a.Msg.FromMe }, Activate: act("edit")})
	registerMessageAction(MessageAction{ID: "delete", Label: "Delete", Order: 90, Danger: true,
		Visible: func(a MessageActionCtx) bool { return !a.Msg.Deleted }, Activate: act("delete")})

	c := testRowContext()
	w := newTimelineRow(c)
	win := gtk.NewWindow()
	win.SetChild(w.root)
	win.SetDefaultSize(600, 200)
	win.Present()
	defer win.Destroy()

	text, ents := textfmt.Parse("see https://a.example", nil)
	m := model.Message{ID: "1", ChatID: "c", Kind: model.KindText, Text: text, Entities: ents, FromMe: true}
	w.bind(msgRow(m), false)
	if w.menu == nil || w.bubbleWrap == nil || !w.menu.chevron.Visible() {
		t.Fatal("no chevron with visible actions")
	}

	// Chevron: the popover lists the visible actions in order. (Autohide
	// off: programmatic popups get no input grab in tests.)
	popped := 0
	prev := popupPopover
	popupPopover = func(*gtk.Popover) { popped++ }
	defer func() { popupPopover = prev }()
	w.menu.chevron.Emit("clicked")
	if w.menu.popover == nil || popped != 1 {
		t.Fatal("chevron did not open the menu")
	}
	if got := popoverLabels(w.menu.popover); !slices.Equal(got, []string{"Reply", "Edit", "Delete"}) {
		t.Fatalf("labels %v", got)
	}
	box := w.menu.popover.Child().(*gtk.Box)
	if del := gtk.BaseWidget(box.LastChild()); !del.HasCSSClass("danger") {
		t.Fatal("danger class missing")
	}
	box.FirstChild().(*gtk.Button).Emit("clicked")
	if !slices.Equal(ran, []string{"reply"}) || last.Msg.ID != "1" || last.Anchor == nil || last.Host != c.host() {
		t.Fatalf("activate: %v %+v", ran, last)
	}

	// Right click (at a point) and Shift+F10 (no point) open it too.
	if !w.menu.open(nil) {
		t.Fatal("keyboard trigger")
	}
	w.menu.close()
	r := gtkRect(5, 5)
	if !w.menu.open(&r) {
		t.Fatal("right-click trigger")
	}
	w.menu.close()

	// The selectable label has no context menu of its own (no extra
	// entries either); run runs a visible action by ID.
	if w.text.ExtraMenu() != nil {
		t.Fatal("label context menu entries on a bubble")
	}
	ran = nil
	w.menu.run("edit")
	w.menu.run("unknown")
	if !slices.Equal(ran, []string{"edit"}) {
		t.Fatalf("run ran %v", ran)
	}

	// Incoming message: Edit is hidden everywhere.
	in := model.Message{ID: "2", ChatID: "c", Kind: model.KindText, Text: "plain"}
	w.bind(msgRow(in), false)
	w.menu.open(nil)
	if got := popoverLabels(w.menu.popover); !slices.Equal(got, []string{"Reply", "Delete"}) {
		t.Fatalf("incoming labels %v", got)
	}
	w.menu.close()
	ran = nil
	w.menu.run("edit")
	if len(ran) != 0 {
		t.Fatal("hidden action ran")
	}

	// Double click beside the bubble runs Reply; inside it does not.
	win.SetDefaultSize(600, 200)
	for i := 0; i < 50 && w.bubble.Width() == 0; i++ {
		glib.MainContextDefault().Iteration(false)
	}
	ran = nil
	b, _ := w.bubble.ComputeBounds(w.row)
	if w.menu.doubleClick(float64(b.X()+2), float64(b.Y()+2)) {
		t.Fatal("double click inside the bubble ran an action")
	}
	if !w.menu.doubleClick(float64(b.X()+b.Width()+5), float64(b.Y()+2)) || !slices.Equal(ran, []string{"reply"}) {
		t.Fatalf("double click beside: %v", ran)
	}

	// Separator row: no message, triggers inert.
	w.bind(separatorRow(), false)
	if w.menu.open(nil) || w.menu.doubleClick(1000, 1000) {
		t.Fatal("menu for a separator")
	}
	ran = nil
	w.menu.run("reply")
	if len(ran) != 0 {
		t.Fatal("action ran for a separator")
	}
}

func TestMessageMenuInsideBubble(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerMessageAction(MessageAction{ID: "reply", Label: "Reply", Activate: func(MessageActionCtx) {}})
	w := newTimelineRow(testRowContext())
	win := gtk.NewWindow()
	css := newCSSManager(gtk.BaseWidget(win).Display(), "", "")
	if err := css.start(); err != nil {
		t.Fatal(err)
	}
	defer css.stop()
	win.SetChild(w.root)
	win.SetDefaultSize(480, 180)
	win.Present()
	defer win.Destroy()
	for _, tc := range []struct{ outgoing, group, failed bool }{
		{}, {outgoing: true, failed: true}, {outgoing: true}, {group: true},
	} {
		m := model.Message{ID: "m", Kind: model.KindText, Text: "see go.dev", FromMe: tc.outgoing, SenderName: "Sam", Status: model.StatusSent}
		if tc.failed {
			m.Status = model.StatusFailed
		}
		w.bind(msgRow(m), tc.group)
		pumpFor(60 * time.Millisecond)
		b, ok := w.bubble.ComputeBounds(w.row)
		c, placed := w.menu.chevron.ComputeBounds(w.row)
		if !ok || !placed || c.Width() <= 0 || c.X() < b.X() || c.Y() < b.Y() ||
			c.X()+c.Width() > b.X()+b.Width() || c.Y()+c.Height() > b.Y()+b.Height() {
			t.Fatalf("%+v: menu outside bubble", tc)
		}
		footer, ok := w.footer.ComputeBounds(w.row)
		if !ok || b.X()+b.Width()-footer.X()-footer.Width() != 9 {
			t.Fatalf("%+v: menu added a gutter beside the footer", tc)
		}
		w.bubbleWrap.SetStateFlags(gtk.StateFlagPrelight, false)
		pumpFor(150 * time.Millisecond)
		hovered, ok := w.footer.ComputeBounds(w.row)
		if !ok || hovered.X() != footer.X() || hovered.Y() != footer.Y() || hovered.Width() != footer.Width() {
			t.Fatalf("%+v: hover moved the timestamp", tc)
		}
		w.bubbleWrap.UnsetStateFlags(gtk.StateFlagPrelight)
		if tc.outgoing {
			ticks, ok := w.ticks.ComputeBounds(w.row)
			if !ok || (c.X()+c.Width() <= ticks.X()) != tc.failed {
				t.Fatalf("%+v: expected the chevron to cover normal ticks and leave the retry button clear", tc)
			}
		}
	}
}

func TestMessageMenuNoVisibleActions(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerMessageAction(MessageAction{ID: "never", Label: "Never", Visible: func(MessageActionCtx) bool { return false },
		Activate: func(MessageActionCtx) {}})
	w := newTimelineRow(testRowContext())
	w.bind(msgRow(model.Message{ID: "1", Text: "x"}), false)
	if w.menu.chevron.Visible() {
		t.Fatal("chevron without visible actions")
	}
	if w.menu.open(nil) || w.menu.popover != nil {
		t.Fatal("menu opened without visible actions")
	}
	if w.text.ExtraMenu() != nil {
		t.Fatal("label menu entries")
	}
	if w.menu.doubleClick(1000, 1000) {
		t.Fatal("double click without a double-click action")
	}
}

func TestNoActionsNoTriggers(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	w := newTimelineRow(testRowContext())
	if w.menu != nil || w.bubbleWrap != nil {
		t.Fatal("triggers without registered actions")
	}
	w.menu.close() // nil-safe
}

func gtkRect(x, y int) gdk.Rectangle { return gdk.NewRectangle(x, y, 1, 1) }

func separatorRow() view.Row { return view.Row{Kind: view.RowSeparator, Key: "d_x", Label: "Today"} }

// labelPopoverMenu is the context menu GtkLabel built for label, if any.
func labelPopoverMenu(label *gtk.Label) *gtk.PopoverMenu {
	for c := label.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if pm, ok := c.(*gtk.PopoverMenu); ok {
			return pm
		}
	}
	return nil
}

// TestBubbleRightClickAppMenuOnly: a right click on a bubble (text
// included) opens only the app's message menu: the bubble claims the
// secondary click in the capture phase, before the selectable label;
// the label's menu action (Menu key, Shift+F10) is off and it carries no
// extra entries, so its Cut/Copy/Paste/Delete/Select All menu never
// shows. The text stays selectable.
func TestBubbleRightClickAppMenuOnly(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	for _, a := range []MessageAction{
		{ID: "reply", Label: "Reply", Order: 10},
		{ID: "copy", Label: "Copy", Order: 20},
		{ID: "delete", Label: "Delete", Order: 90, Danger: true},
	} {
		a.Activate = func(MessageActionCtx) {}
		registerMessageAction(a)
	}
	popped := stubPopups(t)
	w := newTimelineRow(testRowContext())
	win := gtk.NewWindow()
	win.SetChild(w.root)
	win.SetDefaultSize(600, 200)
	win.Present()
	defer win.Destroy()
	text, ents := textfmt.Parse("see https://a.example and *bold*", nil)
	w.bind(msgRow(model.Message{ID: "1", ChatID: "c", Kind: model.KindText, Text: text, Entities: ents}), false)

	if !w.text.Selectable() {
		t.Fatal("bubble text not selectable")
	}
	r := w.menu.right
	if r == nil || r.Button() != gdk.BUTTON_SECONDARY || r.PropagationPhase() != gtk.PhaseCapture {
		t.Fatal("bubble right click is not a capture-phase secondary-button gesture")
	}
	if r.Widget() == nil || !gtk.BaseWidget(w.text).IsAncestor(r.Widget()) {
		t.Fatal("the right-click gesture is not on an ancestor of the text")
	}
	r.Emit("pressed", 1, 6.0, 4.0)
	if len(*popped) != 1 || !samePopover((*popped)[0], w.menu.popover) {
		t.Fatalf("right click opened %d popovers, not the message menu", len(*popped))
	}
	if got := popoverLabels(w.menu.popover); !slices.Equal(got, []string{"Reply", "Copy", "Delete"}) {
		t.Fatalf("menu entries %v", got)
	}
	// The menu starts at the click: it hangs from the bottom left corner
	// of the rectangle it points to.
	x, y, _ := pointIn(r.Widget(), w.bubble, 6, 4)
	if pt, ok := w.menu.popover.PointingTo(); !ok || pt.X() != int(x) || pt.Y()+pt.Height() != int(y) ||
		w.menu.popover.Position() != gtk.PosBottom || w.menu.popover.HAlign() != gtk.AlignStart {
		t.Fatal("menu not at the click")
	}
	w.menu.close()

	// The label's own context menu cannot open (Menu key / Shift+F10
	// route to the message menu) and has no entries to add. (The window
	// is hidden first: were the action enabled, a real popup without an
	// input event could block on the compositor.)
	win.SetVisible(false)
	w.text.ActivateAction(labelMenuAction, nil)
	if pm := labelPopoverMenu(w.text); pm != nil {
		t.Fatal("GtkLabel built its Cut/Copy/Paste menu")
	}
	if w.text.ExtraMenu() != nil {
		t.Fatal("label extra menu entries")
	}
	// Rebinding keeps it so.
	w.bind(msgRow(model.Message{ID: "2", ChatID: "c", Kind: model.KindText, Text: "plain"}), false)
	w.text.ActivateAction(labelMenuAction, nil)
	if labelPopoverMenu(w.text) != nil || w.text.ExtraMenu() != nil {
		t.Fatal("label menu after a rebind")
	}
}
