package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Composer accessories (React ChatInput.tsx: emoji picker button before
// the text, attachment button after it, reply bar and attachment preview
// above the input row).

// ComposerSlot is where an accessory sits.
type ComposerSlot int

const (
	ComposerLeft   ComposerSlot = iota // in the pill before the text ("emoji" replaces the decorative icon)
	ComposerAttach                     // in the pill after the text ("attach" replaces the decorative icon)
	ComposerAbove                      // bar above the input row (reply bar, attachment preview)
)

// ComposerAccessory is one accessory instance (one per composer).
type ComposerAccessory interface {
	Root() gtk.Widgetter
	SetChat(chat model.Chat) // chat switched (reset per-chat state); ID "" = closed
}

// SendOptionSource is optionally implemented by a ComposerAccessory that
// contributes send options (the reply bar's QuotedID).
type SendOptionSource interface {
	SendOptions(chatID string) model.SendOptions
	Sent(chatID string)
}

// ComposerAccessorySpec registers an accessory (registerComposerAccessory).
type ComposerAccessorySpec struct {
	ID    string
	Slot  ComposerSlot
	Order int
	New   func(h *Host) ComposerAccessory
}

// SendRequest is one send the composer asks for.
type SendRequest struct {
	ChatID, Text string
	Opts         model.SendOptions // what the accessories collected (quote, …)
}

// SendInterceptor may take over a send (attachments with a caption). It
// reports whether it handled req. When it did, the composer keeps the
// text, the accessories' state and Send disabled until done is called:
// done(true) clears the text and tells the option sources (MarkSent),
// like a successful default send; done(false) keeps everything and
// re-enables Send. done may be called from any goroutine (it posts to
// the main thread) and only its first call counts. When no interceptor
// handles the request, the default text send runs.
type SendInterceptor func(h *Host, req SendRequest, done func(sent bool)) (handled bool)

// AttachMenuItem is an entry of the composer's attach menu
// (registerAttachMenuItem). Label is a msgid; Icon is an SVG path in a
// 24×24 viewBox ("" = none). Visible (nil = always) decides per chat; the
// attach button hides when no item is visible.
type AttachMenuItem struct {
	ID, Label, Icon string
	Order           int
	Visible         func(h *Host, chatID string) bool
	Activate        func(h *Host, chatID string)
}

// Built-in decorative composer icons.
const (
	accessoryEmoji  = "emoji"
	accessoryAttach = "attach"
)

// mergeSendOptions merges the sources' options in order: the first
// non-empty QuotedID wins.
func mergeSendOptions(chatID string, srcs []SendOptionSource) model.SendOptions {
	var out model.SendOptions
	for _, s := range srcs {
		o := s.SendOptions(chatID)
		if out.QuotedID == "" && o.QuotedID != "" {
			out.QuotedID = o.QuotedID
		}
	}
	return out
}

// composerAccessories is the accessories of one composer.
type composerAccessories struct {
	all     []ComposerAccessory
	sources []SendOptionSource
}

func (a *composerAccessories) add(acc ComposerAccessory) {
	a.all = append(a.all, acc)
	if s, ok := acc.(SendOptionSource); ok {
		a.sources = append(a.sources, s)
	}
}

func (a *composerAccessories) setChat(chat model.Chat) {
	for _, acc := range a.all {
		acc.SetChat(chat)
	}
}

// buildSlot fills box with slot's accessories; the decorative built-in
// (def, may be nil) stays unless an accessory with id builtinID replaces
// it. The built-in comes first.
func (k *composer) buildSlot(box *gtk.Box, reg *extensionRegistry, slot ComposerSlot, builtinID string, def gtk.Widgetter) {
	specs := reg.composerFor(slot)
	replaced := false
	for _, s := range specs {
		if s.ID == builtinID {
			replaced = true
		}
	}
	if def != nil && !replaced {
		box.Append(def)
	}
	for _, s := range specs {
		acc := s.New(k.c.host())
		k.acc.add(acc)
		box.Append(acc.Root())
	}
}

// newAttachButton is the attach icon as a menu button listing the
// registered attach items (none registered: nil, the icon stays
// decorative). Labels are msgids, translated here.
func (k *composer) newAttachButton(items []AttachMenuItem) gtk.Widgetter {
	if len(items) == 0 {
		return nil
	}
	mb := gtk.NewMenuButton()
	mb.AddCSSClass("composer-attach")
	mb.SetAlwaysShowArrow(false)
	mb.SetVAlign(gtk.AlignCenter)
	mb.SetTooltipText(i18n.T("Attach"))
	setAccessibleLabel(mb, i18n.T("Attach")) // else named after its popover's items
	mb.SetChild(newIcon(iconChatAttach, 24, "composer-icon"))
	pop := gtk.NewPopover()
	pop.AddCSSClass("chat-menu")
	pop.AddCSSClass("attach-menu")
	pop.SetHasArrow(false)
	pop.SetPosition(gtk.PosTop)
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	k.attachItems = nil
	for _, it := range items {
		b := gtk.NewButton()
		b.AddCSSClass("flat")
		b.AddCSSClass("msg-action")
		row := gtk.NewBox(gtk.OrientationHorizontal, 12)
		if it.Icon != "" {
			row.Append(newIcon(iconDef{24, it.Icon}, 20, "msg-action-icon"))
		}
		l := gtk.NewLabel(i18n.T(it.Label))
		l.SetXAlign(0)
		row.Append(l)
		b.SetChild(row)
		it := it
		b.ConnectClicked(func() {
			pop.Popdown()
			if id := k.chat.ID; id != "" {
				safeCall("attach item "+it.ID, func() { it.Activate(k.c.host(), id) })
			}
		})
		box.Append(b)
		k.attachItems = append(k.attachItems, attachEntry{item: it, button: b})
	}
	pop.SetChild(box)
	mb.SetPopover(pop)
	guardMenuButton(mb)
	k.attach = mb
	return mb
}

// attachEntry is one attach-menu button and its item.
type attachEntry struct {
	item   AttachMenuItem
	button *gtk.Button
}

// attachVisible reports whether it is shown for chatID (nil Visible =
// always; a panicking Visible hides it).
func attachVisible(h *Host, it AttachMenuItem, chatID string) bool {
	if it.Visible == nil {
		return true
	}
	vis := false
	safeCall("attach item visibility "+it.ID, func() { vis = it.Visible(h, chatID) })
	return vis
}

// updateAttach shows the attach items visible for the open chat; the
// button hides when none is (or no chat is open).
func (k *composer) updateAttach() {
	if k.attach == nil {
		return
	}
	any := false
	for _, e := range k.attachItems {
		vis := k.chat.ID != "" && attachVisible(k.c.host(), e.item, k.chat.ID)
		e.button.SetVisible(vis)
		any = any || vis
	}
	k.attach.SetVisible(any)
}
