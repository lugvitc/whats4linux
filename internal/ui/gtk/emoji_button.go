package gtkui

import (
	"errors"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The composer's emoji button (React ChatInput.tsx: the emoji icon left
// of the text toggles the picker above the input, w-full max-w-[560px];
// a pick is inserted at the caret and closes the picker).

// emojiPopoverMaxWidth caps the composer picker width (React max-w-[560px]).
const emojiPopoverMaxWidth = 560

func init() { registerEmojiComposer() }

// registerEmojiComposer registers the composer emoji button and its
// screenshot actions (init; tests call it after isolateExtensions).
func registerEmojiComposer() {
	registerEmojiStateHooks()
	registerComposerAccessory(ComposerAccessorySpec{ID: accessoryEmoji, Slot: ComposerLeft, New: newEmojiButton})
	registerScreenshotAction("m3-emoji", func(h *Host, done func(error)) { shotEmoji(h, "", false, done) })
	registerScreenshotAction("m3-emoji-search", func(h *Host, done func(error)) { shotEmoji(h, "heart", false, done) })
	registerScreenshotAction("m3-emoji-tones", func(h *Host, done func(error)) { shotEmoji(h, "", true, done) })
}

// emojiButton is the composer accessory: an icon button toggling a
// popover with a lazily built emojiTray. Main thread only.
type emojiButton struct {
	h        *Host
	btn      *gtk.Button
	pop      *gtk.Popover
	tray     *emojiTray
	stickers *stickerTray
	chatID   string
}

func newEmojiButton(h *Host) ComposerAccessory {
	b := &emojiButton{h: h}
	b.btn = gtk.NewButton()
	b.btn.AddCSSClass("composer-emoji")
	b.btn.SetVAlign(gtk.AlignCenter)
	label := i18n.T("Emoji")
	if _, ok := h.Backend().(model.StickerLibrary); ok {
		label = i18n.T("Emoji and stickers")
	}
	b.btn.SetTooltipText(label)
	// Without a label the button is named after its content, which includes
	// the parented popover: every glyph of the tray concatenated.
	setAccessibleLabel(b.btn, label)
	b.btn.SetChild(newIcon(iconChatEmoji, 24, "composer-icon"))
	b.btn.ConnectClicked(b.toggle)
	return b
}

// Root implements ComposerAccessory.
func (b *emojiButton) Root() gtk.Widgetter { return b.btn }

// SetChat implements ComposerAccessory: a chat switch closes the pickers.
func (b *emojiButton) SetChat(chat model.Chat) {
	b.close()
	if b.stickers != nil {
		b.stickers.stop()
	}
	b.chatID = chat.ID
	closeReactionPicker(b.h)
}

// isOpen reports whether the picker is shown.
func (b *emojiButton) isOpen() bool { return b.pop != nil && b.pop.IsVisible() }

func (b *emojiButton) toggle() {
	if b.isOpen() {
		b.close()
		return
	}
	b.open()
}

// open shows the picker above the composer, as wide as the composer
// (at most emojiPopoverMaxWidth) and aligned with its left edge.
func (b *emojiButton) open() bool {
	if b.chatID == "" {
		return false
	}
	b.ensure()
	width := emojiPopoverMaxWidth
	var at gdk.Rectangle
	if comp := composerAncestor(b.btn); comp != nil {
		width = min(max(comp.Width(), 1), emojiPopoverMaxWidth)
		if r, ok := gtk.BaseWidget(comp).ComputeBounds(b.btn); ok {
			at = gdk.NewRectangle(int(r.X()), int(r.Y()), width, 1)
		}
	} else {
		at = gdk.NewRectangle(0, 0, max(b.btn.Width(), 1), 1)
	}
	b.tray.prepare(width)
	if b.stickers != nil {
		b.stickers.prepare(width)
	}
	b.pop.SetPointingTo(&at)
	showPopover(b.pop)
	return true
}

// ensure builds the popover and the tray on first use.
func (b *emojiButton) ensure() {
	if b.pop != nil {
		return
	}
	b.tray = newEmojiTray(b.h, b.picked)
	b.tray.onEscape = b.close
	b.pop = guardPopover(gtk.NewPopover())
	b.pop.AddCSSClass("emoji-popover")
	repeatEntrance(b.pop)
	b.pop.SetHasArrow(false)
	b.pop.SetPosition(gtk.PosTop)
	b.pop.SetOffset(0, -8)
	if lib, ok := b.h.Backend().(model.StickerLibrary); ok {
		b.stickers = newStickerTray(b, lib)
		b.pop.SetChild(b.stickers.root)
		setAccessibleLabel(b.pop, i18n.T("Emoji and stickers"))
	} else {
		b.pop.SetChild(b.tray.Root())
		setAccessibleLabel(b.pop, i18n.T("Emoji picker"))
	}
	b.pop.SetParent(b.btn)
	b.pop.ConnectClosed(func() {
		b.tray.Reset()
		if b.stickers != nil {
			b.stickers.stop()
		}
	})
}

// close hides the picker.
func (b *emojiButton) close() {
	if b.isOpen() {
		b.pop.Popdown()
	}
}

// picked inserts seq at the caret (not while a send holds the composer
// read-only) and closes the picker.
func (b *emojiButton) picked(seq string) {
	b.close()
	if v := b.h.ComposerView(); v != nil && !v.Editable() {
		return
	}
	b.h.ComposerInsert(seq)
}

// composerAncestor is the composer box (".composer") holding w, or nil.
func composerAncestor(w gtk.Widgetter) *gtk.Widget {
	for cur := gtk.BaseWidget(w).Parent(); cur != nil; cur = gtk.BaseWidget(cur).Parent() {
		if bw := gtk.BaseWidget(cur); bw.HasCSSClass("composer") {
			return bw
		}
	}
	return nil
}

// composerEmojiButton is the open composer's emoji accessory, if any.
func composerEmojiButton(h *Host) *emojiButton {
	if h == nil || h.chat == nil || h.chat.input == nil {
		return nil
	}
	for _, acc := range h.chat.input.acc.all {
		if b, ok := acc.(*emojiButton); ok {
			return b
		}
	}
	return nil
}

var errNoEmojiButton = errors.New("no open chat with an emoji button (use --select)")

// shotEmoji opens the composer picker for a screenshot (query typed,
// tone row open when asked). The popover is a separate surface: the
// window capture shows it only where the harness composites popovers.
func shotEmoji(h *Host, query string, tones bool, done func(error)) {
	b := composerEmojiButton(h)
	if b == nil || b.chatID == "" {
		done(errNoEmojiButton)
		return
	}
	b.ensure()
	b.pop.SetAutohide(false) // no input event to grab with
	if !b.open() {
		done(errNoEmojiButton)
		return
	}
	if query != "" {
		b.tray.entry.SetText(query)
		b.tray.search(query)
	}
	if tones {
		b.tray.showTones(true)
	}
	done(nil)
}
