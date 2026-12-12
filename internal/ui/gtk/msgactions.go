package gtkui

import (
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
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
	Host   *Host
	Chat   model.Chat
	Msg    model.Message
	Anchor gtk.Widgetter // the bubble, for popovers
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
func actionVisible(act MessageAction, a MessageActionCtx) bool {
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

// Action group installed on rows with message actions; the text label's
// context menu reaches the entries through it.
const (
	msgActionGroup = "msg"
	msgActionRun   = "run"
)

// rowMenu is a timeline row's message-menu triggers: the hover chevron,
// right click on the bubble, Menu / Shift+F10 on the text label, the text
// label's context-menu section and double-click beside the bubble. Rows
// get one only when message actions are registered.
type rowMenu struct {
	host    *Host
	actions []MessageAction
	ctx     func() (MessageActionCtx, bool) // the bound message
	bubble  *gtk.Box
	row     gtk.Widgetter
	chevron *gtk.Button
	popover *gtk.Popover
	shown   bool   // open was called and close not since
	labelID string // action IDs in the label's menu section, "\x00"-joined
}

func newRowMenu(h *Host, reg *extensionRegistry, ctx func() (MessageActionCtx, bool)) *rowMenu {
	if len(reg.msgActions) == 0 {
		return nil
	}
	return &rowMenu{host: h, actions: reg.msgActions, ctx: ctx}
}

// attach wires the triggers: bubble is wrapped by wrap (an overlay that
// carries the chevron), row receives the double-click, text the keys and
// menu section.
func (m *rowMenu) attach(wrap *gtk.Overlay, bubble *gtk.Box, row gtk.Widgetter, text *gtk.Label) {
	m.bubble = bubble
	m.chevron = gtk.NewButton()
	m.chevron.AddCSSClass("bubble-chevron")
	m.chevron.SetChild(newIcon(iconChevronDown, 18, ""))
	m.chevron.SetHAlign(gtk.AlignEnd)
	m.chevron.SetVAlign(gtk.AlignStart)
	m.chevron.SetTooltipText(i18n.T("Menu"))
	m.chevron.ConnectClicked(func() { m.open(nil) })
	wrap.AddCSSClass("bubble-wrap")
	wrap.AddOverlay(m.chevron)

	right := gtk.NewGestureClick()
	right.SetButton(gdk.BUTTON_SECONDARY)
	right.ConnectPressed(func(_ int, x, y float64) {
		r := gdk.NewRectangle(int(x), int(y), 1, 1)
		if m.open(&r) {
			right.SetState(gtk.EventSequenceClaimed)
		}
	})
	bubble.AddController(right)

	text.AddController(newShortcuts("<Shift>F10|Menu", func() bool { return m.open(nil) }))

	m.row = row
	dbl := gtk.NewGestureClick()
	dbl.ConnectPressed(func(n int, x, y float64) {
		if n == 2 && !eventFromPopover(dbl, row) && m.doubleClick(x, y) {
			dbl.SetState(gtk.EventSequenceClaimed)
		}
	})
	gtk.BaseWidget(row).AddController(dbl)

	group := gio.NewSimpleActionGroup()
	run := gio.NewSimpleAction(msgActionRun, glib.NewVariantType("s"))
	run.ConnectActivate(func(p *glib.Variant) {
		if p != nil {
			m.run(p.String())
		}
	})
	group.AddAction(run)
	gtk.BaseWidget(row).InsertActionGroup(msgActionGroup, group)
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

// bound refreshes the triggers for the bound message: the chevron shows
// only when an action is visible; the text label's context menu lists the
// link entries of spans, then the visible actions as a section.
func (m *rowMenu) bound(text *gtk.Label, spans []view.AttrSpan) {
	var vis []MessageAction
	if a, ok := m.message(); ok {
		vis = visibleMessageActions(m.actions, m.withAnchor(a))
	}
	m.chevron.SetVisible(len(vis) > 0)
	parts := make([]string, 0, len(vis)+1)
	parts = append(parts, strings.Join(uniqueLinks(spans), "\x01"))
	for _, a := range vis {
		parts = append(parts, a.ID)
	}
	key := strings.Join(parts, "\x00")
	if key == m.labelID {
		return
	}
	m.labelID = key
	menu := gio.NewMenu()
	if links := linkMenu(spans); links != nil {
		menu.AppendSection("", links)
	}
	if len(vis) > 0 {
		sec := gio.NewMenu()
		for _, a := range vis {
			it := gio.NewMenuItem(i18n.T(a.Label), "")
			it.SetActionAndTargetValue(msgActionGroup+"."+msgActionRun, glib.NewVariantString(a.ID))
			sec.AppendItem(it)
		}
		menu.AppendSection("", sec)
	}
	if menu.NItems() == 0 {
		text.SetExtraMenu(nil)
		return
	}
	text.SetExtraMenu(menu)
}

// run activates action id for the bound message.
func (m *rowMenu) run(id string) {
	a, ok := m.message()
	if !ok {
		return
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
	for _, act := range vis {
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
		b.ConnectClicked(func() { m.run(id) })
		box.Append(b)
	}
	m.popover.SetChild(box)
	if at == nil {
		r := gdk.NewRectangle(m.bubble.Width()-1, 0, 1, 1)
		at = &r
	}
	m.popover.SetPointingTo(at)
	m.shown = true
	popupPopover(m.popover)
	return true
}

// popupPopover shows a popover (tests replace it: a programmatic popup
// without an input event can block on some compositors).
var popupPopover = (*gtk.Popover).Popup

// ensurePopover creates the menu popover on first use.
func (m *rowMenu) ensurePopover() *gtk.Popover {
	if m.popover == nil {
		m.popover = gtk.NewPopover()
		m.popover.AddCSSClass("chat-menu")
		m.popover.AddCSSClass("message-menu")
		m.popover.SetHasArrow(false)
		m.popover.SetPosition(gtk.PosBottom)
		m.popover.SetParent(m.bubble)
	}
	return m.popover
}

// detach drops the menu's widgets and its bound-message lookup when the
// row is torn down. The shortcut action and the action group's action keep
// their callbacks outside the row's widget tree (releaseGoHandlers does
// not reach them), so through m they must not keep the row alive.
func (m *rowMenu) detach() {
	if m == nil {
		return
	}
	m.close()
	m.ctx, m.bubble, m.row, m.chevron, m.popover = nil, nil, nil, nil, nil
}

// message is the bound message's action context (none once detached).
func (m *rowMenu) message() (MessageActionCtx, bool) {
	if m.ctx == nil {
		return MessageActionCtx{}, false
	}
	return m.ctx()
}

// close pops the menu down (row rebound or recycled).
func (m *rowMenu) close() {
	if m != nil && m.popover != nil {
		m.shown = false
		m.popover.Popdown()
	}
}

// iconChevronDown is MessageMenu.tsx's DownArrowIcon trigger.
var iconChevronDown = iconDef{24, "M7.41 8.59 12 13.17l4.59-4.58L18 10l-6 6-6-6 1.41-1.41z"}
