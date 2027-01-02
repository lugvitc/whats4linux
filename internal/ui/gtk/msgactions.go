package gtkui

import (
	"image"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Message actions: the per-message menu (React MessageMenu.tsx: Reply,
// React, Copy, Forward, Pin, Message info, Delete…). C3 provides the
// triggers; milestones register the entries.

// MessageActionCtx is what an action sees.
type MessageActionCtx struct {
	Host      *Host
	Chat      model.Chat
	Msg       model.Message
	Anchor    gtk.Widgetter // the bubble, for popovers
	Selection string        // selected message text in its original form
}

// MessageAction registers one menu entry (registerMessageAction).
type MessageAction struct {
	ID, Label   string
	Icon        *iconDef // nil = none
	Order       int
	Danger      bool                          // red label (delete)
	DoubleClick bool                          // also runs on double-click beside the bubble (React reply); at most one
	Visible     func(a MessageActionCtx) bool // nil = always
	Activate    func(a MessageActionCtx)
}

// visibleMessageActions returns the actions shown for a, in order.
func visibleMessageActions(all []MessageAction, a MessageActionCtx) []MessageAction {
	var out []MessageAction
	for _, act := range all {
		if actionVisible(act, a) {
			out = append(out, act)
		}
	}
	return out
}

// actionVisible runs act.Visible contained (nil = visible; a panic hides).
// Nothing can be done with a file on its way (one of an album, too).
func actionVisible(act MessageAction, a MessageActionCtx) bool {
	if uploadOf(a.Host, a.Msg.ID) != nil {
		return false
	}
	if act.Visible == nil {
		return true
	}
	vis := false
	safeCall("message action "+act.ID+" Visible", func() { vis = act.Visible(a) })
	return vis
}

// activateAction runs act.Activate contained.
func activateAction(act MessageAction, a MessageActionCtx) {
	safeCall("message action "+act.ID, func() { act.Activate(a) })
}

// doubleClickAction is the visible double-click action for a, if any.
func doubleClickAction(all []MessageAction, a MessageActionCtx) (MessageAction, bool) {
	for _, act := range all {
		if act.DoubleClick && actionVisible(act, a) {
			return act, true
		}
	}
	return MessageAction{}, false
}

// rowMenu is a timeline row's message-menu triggers: the hover chevron,
// right click on the bubble or the chevron, Menu / Shift+F10 on the text
// label and double-click beside the bubble. The selectable text label keeps its
// selection but not its own context menu (Cut/Copy/Paste/Select All on a
// read-only label, and a second Copy/Delete beside the app's): right
// click and the menu keys open only the message menu. Rows get one only
// when message actions are registered.
type rowMenu struct {
	albumItemAt func(x, y float64) *model.Message
	child       *model.Message
	host        *Host
	actions     []MessageAction
	ctx         func() (MessageActionCtx, bool) // the bound message
	bubble      *gtk.Box
	row         gtk.Widgetter
	chevron     *gtk.Button
	right       *gtk.GestureClick // secondary click on the bubble
	popover     *gtk.Popover
	shown       bool // open was called and close not since
	// focus is the focus before the menu opened (the chevron or the text
	// label for the keyboard, usually the composer for a right click). It
	// gets the focus back when the menu closes, so a dialog an entry opens
	// returns there too: GTK itself would leave it on the message list,
	// the nearest focusable ancestor of the bubble, which shows nothing.
	// Its own value: the popover's handler holds it, and must not reach
	// the row through the menu (gobject_release.go).
	focus *focusReturn
	// the state of the chevron's backing (chevron_backing.go)
	backing chevronBackingState
}

func newRowMenu(h *Host, reg *extensionRegistry, ctx func() (MessageActionCtx, bool)) *rowMenu {
	if len(reg.msgActions) == 0 {
		return nil
	}
	return &rowMenu{host: h, actions: reg.msgActions, ctx: ctx, focus: &focusReturn{}}
}

// attach wires the triggers: bubble is wrapped by wrap (an overlay that
// carries the chevron), row receives the double-click, text the keys.
func (m *rowMenu) attach(wrap *gtk.Overlay, bubble *gtk.Box, row gtk.Widgetter, text *gtk.Label) {
	m.bubble = bubble
	m.chevron = gtk.NewButton()
	m.chevron.AddCSSClass("bubble-chevron")
	m.chevron.SetChild(newIcon(iconChevronDown, 24, "menu-arrow"))
	m.chevron.SetHAlign(gtk.AlignEnd)
	m.chevron.SetVAlign(gtk.AlignStart)
	m.chevron.SetTooltipText(i18n.T("Menu"))
	m.chevron.SetCursorFromName("pointer")
	m.chevron.SetFocusOnClick(false) // hover-revealed: a click must not pin it (Tab still reaches it)
	m.chevron.ConnectClicked(func() { m.open(nil) })
	wrap.AddCSSClass("bubble-wrap")
	wrap.AddOverlay(m.chevron)
	m.watchBacking(wrap)

	// Capture phase: the click is claimed before the label (a descendant)
	// sees it, so GtkLabel's own context menu never opens on a bubble. It
	// is claimed even when open shows nothing (no visible action): a right
	// click on a bubble never falls through to the label's menu.
	right := gtk.NewGestureClick()
	right.SetButton(gdk.BUTTON_SECONDARY)
	right.SetPropagationPhase(gtk.PhaseCapture)
	right.ConnectPressed(func(_ int, x, y float64) {
		right.SetState(gtk.EventSequenceClaimed)
		x, y, _ = pointIn(wrap, bubble, x, y) // its padding lies between them
		r := gdk.NewRectangle(int(x), int(y), 1, 1)
		m.open(&r)
	})
	wrap.AddController(right) // with the chevron
	m.right = right

	text.AddController(newShortcuts("<Shift>F10|Menu", func() bool { return m.open(nil) }))
	text.ActionSetEnabled(labelMenuAction, false) // GtkLabel's own Menu-key binding
	text.SetExtraMenu(nil)

	m.row = row
	dbl := gtk.NewGestureClick()
	dbl.ConnectPressed(func(n int, x, y float64) {
		if n == 2 && !eventFromPopover(dbl, row) && m.doubleClick(x, y) {
			dbl.SetState(gtk.EventSequenceClaimed)
		}
	})
	gtk.BaseWidget(row).AddController(dbl)
}

// doubleClick runs the double-click action for a double click at (x, y)
// in row coordinates beside the bubble (inside it, a double click selects
// text; on a button beside it, such as quick react, the button handles
// it). It reports whether an action ran.
func (m *rowMenu) doubleClick(x, y float64) bool {
	if m.ctx == nil { // detached
		return false
	}
	if b, ok := gtk.BaseWidget(m.bubble).ComputeBounds(m.row); ok &&
		x >= float64(b.X()) && x < float64(b.X()+b.Width()) && y >= float64(b.Y()) && y < float64(b.Y()+b.Height()) {
		return false
	}
	if onButton(m.row, m.chevron, x, y) {
		return false
	}
	a, ok := m.message()
	if !ok {
		return false
	}
	act, ok := doubleClickAction(m.actions, m.withAnchor(a))
	if !ok {
		return false
	}
	activateAction(act, m.withAnchor(a))
	return true
}

// onButton reports whether (x, y) in row coordinates is on a button inside
// row other than except (the menu chevron, which double-click ignores). A
// GtkButton claims its click only on release, so the row's double-click
// gesture also sees the presses on it.
func onButton(row, except gtk.Widgetter, x, y float64) bool {
	r := gtk.BaseWidget(row)
	top := coreglib.InternObject(r).Native()
	var skip uintptr
	if except != nil {
		skip = coreglib.InternObject(gtk.BaseWidget(except)).Native()
	}
	for w := r.Pick(x, y, gtk.PickDefault); w != nil; w = gtk.BaseWidget(w).Parent() {
		bw := gtk.BaseWidget(w)
		switch coreglib.InternObject(bw).Native() {
		case top:
			return false
		case skip:
			return false
		}
		if bw.CSSName() == "button" {
			return true
		}
	}
	return false
}

func (m *rowMenu) withAnchor(a MessageActionCtx) MessageActionCtx {
	a.Anchor = m.bubble
	return a
}

// labelMenuAction is GtkLabel's action opening its context menu.
const labelMenuAction = "menu.popup"

// bound refreshes the triggers for the bound message: the chevron shows
// only when an action is visible. (The label and its spans no longer
// matter: the label has no context menu of its own on a bubble.)
func (m *rowMenu) bound(_ *gtk.Label, _ []view.AttrSpan) {
	var vis []MessageAction
	if a, ok := m.message(); ok {
		vis = visibleMessageActions(m.actions, m.withAnchor(a))
	}
	if m.chevron != nil { // nil once detached
		m.chevron.SetVisible(len(vis) > 0)
		setClass(&m.bubble.Widget, "has-menu", len(vis) > 0)
		m.reboundBacking()
	}
}

// run activates action id for the bound message.
func (m *rowMenu) run(id string) {
	m.runSelected(id, "", "")
}

// Opening the popover can clear the label selection. Use the snapshot from
// before focus moved, but recheck the row and action permissions on click.
func (m *rowMenu) runSelected(id, msgID, selected string) {
	a, ok := m.message()
	if !ok || (msgID != "" && a.Msg.ID != msgID) {
		return
	}
	if msgID != "" {
		a.Selection = selected
	}
	a = m.withAnchor(a)
	for _, act := range visibleMessageActions(m.actions, a) {
		if act.ID == id {
			m.close()
			activateAction(act, a)
			return
		}
	}
}

// open shows the menu at at (bubble coordinates; nil = the bubble's top
// right corner). It reports whether a menu opened (no visible action:
// none).
func (m *rowMenu) open(at *gdk.Rectangle) bool {
	m.child = nil
	if at != nil && m.albumItemAt != nil {
		m.child = m.albumItemAt(float64(at.X()), float64(at.Y()))
	}
	a, ok := m.message()
	if !ok {
		return false
	}
	vis := visibleMessageActions(m.actions, m.withAnchor(a))
	if len(vis) == 0 {
		return false
	}
	m.ensurePopover()
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	msgID, selected := a.Msg.ID, a.Selection
	for _, act := range vis {
		if act.ID == "reply" && selected != "" {
			act.Label = "Reply to selection"
		}
		b := gtk.NewButton()
		b.AddCSSClass("flat")
		b.AddCSSClass("msg-action")
		if act.Danger {
			b.AddCSSClass("danger")
		}
		row := gtk.NewBox(gtk.OrientationHorizontal, 12)
		if act.Icon != nil {
			row.Append(newIcon(*act.Icon, 20, "msg-action-icon"))
		}
		l := gtk.NewLabel(i18n.T(act.Label))
		l.SetXAlign(0)
		row.Append(l)
		b.SetChild(row)
		id := act.ID
		b.ConnectClicked(func() { m.runSelected(id, msgID, selected) })
		box.Append(b)
	}
	m.popover.SetChild(box)
	m.place(at)
	if !m.popover.IsVisible() {
		m.focus.capture(m.bubble)
	}
	m.syncBacking() // the chevron shows while the menu is open
	m.shown = true
	showPopover(m.popover)
	return true
}

// place puts the menu beside the chevron (at nil) or at the pointer (at,
// in bubble coordinates), inside the chat area (menu_place.go).
func (m *rowMenu) place(at *gdk.Rectangle) {
	size := popoverSize(m.popover)
	bubble, ok := rectIn(m.bubble, m.bubble)
	if !ok {
		bubble = image.Rect(0, 0, m.bubble.Width(), m.bubble.Height())
	}
	// Outside a chat pane (a row shown on its own) the menu has all the
	// room it wants.
	const far = 1 << 20
	area := image.Rect(-far, -far, far, far)
	if m.host != nil && m.host.chat != nil && m.host.chat.Root != nil && m.bubble.IsAncestor(m.host.chat.Root) {
		if r, ok := rectIn(m.host.chat.Root, m.bubble); ok {
			area = r
		}
	}
	if at != nil {
		popoverAt(m.popover, menuAtPointer(image.Pt(at.X(), at.Y()), size, area))
		return
	}
	chevron, ok := rectIn(m.chevron, m.bubble)
	if !ok { // not laid out yet: where it will be
		chevron = image.Rect(bubble.Max.X-24, bubble.Min.Y, bubble.Max.X, bubble.Min.Y+24)
	}
	popoverAt(m.popover, menuByChevron(bubble, chevron, size, area))
}

// ensurePopover creates the menu popover on first use.
func (m *rowMenu) ensurePopover() *gtk.Popover {
	if m.popover == nil {
		m.popover = guardPopover(gtk.NewPopover())
		m.popover.AddCSSClass("chat-menu")
		m.popover.AddCSSClass("message-menu")
		repeatEntrance(m.popover)
		m.popover.SetHasArrow(false)
		m.popover.SetParent(m.bubble)
		// Keep the trigger visible while the pointer is over the menu.
		chevron := m.chevron
		m.popover.ConnectMap(func() { chevron.AddCSSClass("open") })
		m.popover.ConnectUnmap(func() { chevron.RemoveCSSClass("open") })
		// Closed by GTK (Escape, a click outside): the focus goes back
		// once its own move to the bubble's ancestor is done.
		focus := m.focus
		m.popover.ConnectClosed(focus.restoreSoon)
	}
	return m.popover
}

// detach drops the menu's widgets and its bound-message lookup when the
// row is torn down. The shortcut action keeps its callback outside the
// row's widget tree (releaseGoHandlers does not reach it), so through m it
// must not keep the row alive.
func (m *rowMenu) detach() {
	if m == nil {
		return
	}
	m.close()
	m.focus.drop() // it holds widgets of the row
	m.dropBacking()
	m.albumItemAt = nil
	m.ctx, m.bubble, m.row, m.chevron, m.right, m.popover = nil, nil, nil, nil, nil, nil
}

// message is the bound message's action context (none once detached).
func (m *rowMenu) message() (MessageActionCtx, bool) {
	if m.ctx == nil {
		return MessageActionCtx{}, false
	}
	a, ok := m.ctx()
	if ok && m.child != nil {
		a.Msg = *m.child
		a.Selection = ""
	}
	return a, ok
}

// close pops the menu down (row rebound or recycled) and drops a pending
// retry of a refused open: its entries were built for the old message.
func (m *rowMenu) close() {
	if m != nil {
		m.child = nil
		m.watchCard(nil) // the next look at the backing finds it again
	}
	if m != nil && m.popover != nil {
		m.shown = false
		cancelPopoverRetry(m.popover)
		m.popover.Popdown()
		m.focus.restore()
	}
}

// iconChevronDown is MessageMenu.tsx's DownArrowIcon trigger.
var iconChevronDown = iconDef{24, "M7.41 8.59 12 13.17l4.59-4.58L18 10l-6 6-6-6 1.41-1.41z"}
