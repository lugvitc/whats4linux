package gtkui

import (
	"strings"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Composer geometry (ChatInput.tsx): textarea "p-2", up to 6 lines.
const (
	composerPad      = 8
	composerMaxLines = 6
)

// composer is the message input row: a rounded pill (emoji icon, text,
// attach icon) and a round send button. Main-thread only.
type composer struct {
	root        *gtk.Box
	view        *gtk.TextView
	buf         *gtk.TextBuffer
	scroll      *gtk.ScrolledWindow
	placeholder *gtk.Label
	send        *gtk.Button
	preedit     bool

	// onSend receives the text; returning true clears the input.
	onSend func(text string) bool
}

func newComposer() *composer {
	k := &composer{}

	k.view = gtk.NewTextView()
	k.view.AddCSSClass("composer-input")
	k.view.SetWrapMode(gtk.WrapWordChar)
	k.view.SetAcceptsTab(false)
	k.view.SetTopMargin(composerPad)
	k.view.SetBottomMargin(composerPad)
	k.view.SetLeftMargin(composerPad)
	k.view.SetRightMargin(composerPad)
	k.buf = k.view.Buffer()

	k.scroll = gtk.NewScrolledWindow()
	k.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	k.scroll.SetPropagateNaturalHeight(true)
	k.scroll.SetChild(k.view)
	k.scroll.SetHExpand(true)
	k.scroll.SetVAlign(gtk.AlignCenter)
	// Cap at 6 lines once the font is known.
	k.view.ConnectRealize(func() {
		layout := k.view.CreatePangoLayout("Xg")
		_, lh := layout.PixelSize()
		if lh <= 0 {
			lh = 20
		}
		k.scroll.SetMaxContentHeight(composerMaxLines*lh + 2*composerPad)
	})

	k.placeholder = gtk.NewLabel("Message")
	k.placeholder.AddCSSClass("composer-placeholder")
	k.placeholder.SetHAlign(gtk.AlignStart)
	k.placeholder.SetVAlign(gtk.AlignStart)
	k.placeholder.SetMarginStart(composerPad)
	k.placeholder.SetMarginTop(composerPad)
	k.placeholder.SetCanTarget(false)

	field := gtk.NewOverlay()
	field.SetChild(k.scroll)
	field.AddOverlay(k.placeholder)
	field.SetHExpand(true)
	field.SetVAlign(gtk.AlignCenter)

	pill := gtk.NewBox(gtk.OrientationHorizontal, 0)
	pill.AddCSSClass("composer-pill")
	pill.SetHExpand(true)
	pill.SetVAlign(gtk.AlignEnd)
	// Decorative for now (emoji picker and attachments are out of scope).
	pill.Append(newIcon(iconChatEmoji, 24, "composer-icon"))
	pill.Append(field)
	pill.Append(newIcon(iconChatAttach, 24, "composer-icon"))

	k.send = gtk.NewButton()
	k.send.AddCSSClass("send-button")
	k.send.SetChild(newIcon(iconChatSend, 24, ""))
	k.send.SetVAlign(gtk.AlignEnd)
	k.send.SetTooltipText("Send")
	k.send.ConnectClicked(k.submit)

	k.root = gtk.NewBox(gtk.OrientationHorizontal, 8)
	k.root.AddCSSClass("composer")
	k.root.Append(pill)
	k.root.Append(k.send)

	k.buf.ConnectChanged(k.sync)
	k.view.ConnectPreeditChanged(func(s string) { k.preedit = s != "" })

	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		if !isEnterKey(keyval) || !sendsOnEnter(state, k.preedit) {
			return false
		}
		k.submit()
		return true
	})
	k.view.AddController(keys)

	k.sync()
	return k
}

func isEnterKey(keyval uint) bool {
	return keyval == gdk.KEY_Return || keyval == gdk.KEY_KP_Enter || keyval == gdk.KEY_ISO_Enter
}

// sendsOnEnter: Enter sends, Shift+Enter inserts a newline, and Enter that
// commits an input-method composition is left to the input method.
func sendsOnEnter(state gdk.ModifierType, preedit bool) bool {
	return state&gdk.ShiftMask == 0 && !preedit
}

func (k *composer) text() string {
	start, end := k.buf.Bounds()
	return k.buf.Text(start, end, false)
}

// sync updates the placeholder and send button after an edit.
func (k *composer) sync() {
	t := k.text()
	k.placeholder.SetVisible(t == "")
	k.send.SetSensitive(strings.TrimSpace(t) != "")
}

func (k *composer) submit() {
	t := k.text()
	if strings.TrimSpace(t) == "" || k.onSend == nil {
		return
	}
	if k.onSend(t) {
		k.buf.SetText("")
	}
}

// clear empties the input (on chat switch).
func (k *composer) clear() { k.buf.SetText("") }

// restore puts back an unsent draft unless the user already typed again.
func (k *composer) restore(text string) {
	if k.text() == "" {
		k.buf.SetText(text)
	}
}

func (k *composer) focus() { k.view.GrabFocus() }
