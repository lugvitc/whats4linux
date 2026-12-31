package gtkui

// What features add to the call card: small round buttons in a row above the
// big ones (add people, raise hand, share the screen…), and lines of text that
// say what is wrong with the call. Both are registered like every other
// extension; the card asks them again at each state of the call.

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// CallAction is a button of the call card. All callbacks run on the main
// thread.
type CallAction struct {
	ID    string
	Order int
	Icon  iconDef
	Label string // msgid: what a click does
	// Visible is asked only while a call that was answered or placed goes on.
	Visible func(h *Host, c model.Call) bool
	// On marks a button whose feature is on (nil: it is never marked), and
	// OnLabel is its label meanwhile ("": Label).
	On      func(h *Host, c model.Call) bool
	OnLabel string
	// Activate runs on a click; at is the button, for a popover.
	Activate func(h *Host, c model.Call, at *gtk.Button)
}

// CallLine is a line of the call card.
type CallLine struct {
	ID    string
	Order int
	// Text is what it says about c now, "" for nothing. warn marks trouble. A
	// new text is read out by screen readers.
	Text func(h *Host, c model.Call) (text string, warn bool)
}

func registerCallAction(a CallAction) { extensions.addCallAction(a) }

func (r *extensionRegistry) addCallAction(a CallAction) {
	r.claim("call action", a.ID, a.Visible != nil, a.Activate != nil)
	r.callActions = insertOrdered(r.callActions, a, func(x CallAction) (int, string) { return x.Order, x.ID })
}

func registerCallLine(l CallLine) { extensions.addCallLine(l) }

func (r *extensionRegistry) addCallLine(l CallLine) {
	r.claim("call line", l.ID, l.Text != nil)
	r.callLines = insertOrdered(r.callLines, l, func(x CallLine) (int, string) { return x.Order, x.ID })
}

// callExtras is the part of one card that shows them. Main thread only.
type callExtras struct {
	h       *Host
	lines   *gtk.Box
	labels  []*gtk.Label
	actions *gtk.Box
	btns    []*gtk.Button
	call    model.Call
}

func newCallExtras(h *Host) *callExtras {
	x := &callExtras{h: h, lines: gtk.NewBox(gtk.OrientationVertical, 2), actions: gtk.NewBox(gtk.OrientationHorizontal, 6)}
	x.lines.AddCSSClass("call-extra-lines")
	for range extensions.callLines {
		l := gtk.NewLabel("")
		l.AddCSSClass("call-extra-line")
		l.SetXAlign(0)
		l.SetWrap(true)
		l.SetWrapMode(pango.WrapWordChar) // a long name must not widen the sidebar
		l.SetVisible(false)
		x.labels = append(x.labels, l)
		x.lines.Append(l)
	}
	x.actions.AddCSSClass("call-actions")
	x.actions.SetHAlign(gtk.AlignCenter)
	for _, a := range extensions.callActions {
		b := gtk.NewButton()
		b.AddCSSClass("call-action")
		b.SetChild(newIcon(a.Icon, 18, ""))
		b.ConnectClicked(func() {
			if callMuteVisible(x.call) {
				safeCall("call action "+a.ID, func() { a.Activate(x.h, x.call, b) })
			}
		})
		x.btns = append(x.btns, b)
		x.actions.Append(b)
	}
	x.lines.SetVisible(false)
	x.actions.SetVisible(false)
	return x
}

// apply shows what c has, and returns the lines that are news.
func (x *callExtras) apply(c model.Call) []string {
	same := c.ID == x.call.ID
	x.call = c
	live := callMuteVisible(c)
	var news []string
	any := false
	for i, l := range extensions.callLines {
		text, warn := "", false
		if live {
			safeCall("call line "+l.ID, func() { text, warn = l.Text(x.h, c) })
		}
		w := x.labels[i]
		if text != "" && (text != w.Text() || !same) {
			news = append(news, text)
		}
		w.SetText(text)
		w.SetVisible(text != "")
		setClass(&w.Widget, "warn", warn)
		any = any || text != ""
	}
	x.lines.SetVisible(any)
	any = false
	for i, a := range extensions.callActions {
		b, visible, on := x.btns[i], false, false
		if live {
			safeCall("call action "+a.ID, func() {
				visible = a.Visible(x.h, c)
				on = visible && a.On != nil && a.On(x.h, c)
			})
		}
		label := i18n.T(a.Label)
		if on && a.OnLabel != "" {
			label = i18n.T(a.OnLabel)
		}
		if b.TooltipText() != label {
			b.SetTooltipText(label)
			setAccessibleLabel(b, label)
		}
		b.SetVisible(visible)
		setClass(&b.Widget, "on", on)
		any = any || visible
	}
	x.actions.SetVisible(any)
	return news
}

// button is the button of action id (nil: not on this card).
func (x *callExtras) button(id string) *gtk.Button {
	for i, a := range extensions.callActions {
		if a.ID == id && i < len(x.btns) {
			return x.btns[i]
		}
	}
	return nil
}
