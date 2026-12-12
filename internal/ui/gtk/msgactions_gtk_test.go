// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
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

	// The selectable label's context menu: links, then the actions.
	menu, ok := w.text.ExtraMenu().(*gio.Menu)
	if !ok || menu.NItems() != 2 {
		t.Fatalf("label menu sections: %T", w.text.ExtraMenu())
	}
	sec := gio.BaseMenuModel(menu.ItemLink(1, "section"))
	if sec.NItems() != 3 {
		t.Fatalf("action section has %d items", sec.NItems())
	}
	ran = nil
	if !w.row.ActivateAction(msgActionGroup+"."+msgActionRun, glib.NewVariantString("edit")) {
		t.Fatal("msg.run not found")
	}
	w.row.ActivateAction(msgActionGroup+"."+msgActionRun, glib.NewVariantString("unknown"))
	if !slices.Equal(ran, []string{"edit"}) {
		t.Fatalf("label menu ran %v", ran)
	}

	// Incoming message: Edit is hidden everywhere.
	in := model.Message{ID: "2", ChatID: "c", Kind: model.KindText, Text: "plain"}
	w.bind(msgRow(in), false)
	w.menu.open(nil)
	if got := popoverLabels(w.menu.popover); !slices.Equal(got, []string{"Reply", "Delete"}) {
		t.Fatalf("incoming labels %v", got)
	}
	w.menu.close()
	if menu := w.text.ExtraMenu().(*gio.Menu); menu.NItems() != 1 {
		t.Fatalf("no-link menu sections %d", menu.NItems())
	}
	ran = nil
	w.row.ActivateAction(msgActionGroup+"."+msgActionRun, glib.NewVariantString("edit"))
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
	w.row.ActivateAction(msgActionGroup+"."+msgActionRun, glib.NewVariantString("reply"))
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
		t.Fatal("label menu without links or actions")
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
