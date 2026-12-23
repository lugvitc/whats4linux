package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// replyBar is the "reply" composer accessory (React ChatInput.tsx reply
// preview): a card above the input row with the quoted message and a
// close button. A send takes QuotedID and dismisses the preview immediately,
// even if delivery later fails; the close button slides it away.
type replyBar struct {
	h     *Host
	root  *gtk.Box      // the card
	card  *composerCard // slides the card in and out
	view  *quoteView
	close *gtk.Button

	chatID string      // chat the reply belongs to; "" = no reply
	quote  model.Quote // the message replied to (value copy)
}

func newReplyBar(h *Host) ComposerAccessory {
	r := &replyBar{h: h, view: newQuoteView(h)}
	r.root = gtk.NewBox(gtk.OrientationHorizontal, 8)
	r.root.AddCSSClass("reply-bar")
	r.card = newComposerCard(r.root)
	r.card.onHidden = func() {
		if !r.active() {
			r.view.dropThumb()
			r.setReplying(false) // the pill keeps the bar's corners while it leaves
		}
	}
	r.view.box.SetHExpand(true)
	r.root.Append(r.view.box)
	r.close = gtk.NewButton()
	r.close.AddCSSClass("reply-bar-close")
	r.close.SetChild(newIcon(iconQuoteClose, 20, ""))
	r.close.SetTooltipText(i18n.T("Cancel reply"))
	r.close.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(i18n.T("Cancel reply"))})
	r.close.SetVAlign(gtk.AlignCenter)
	r.close.ConnectClicked(func() {
		r.dismiss()
		r.h.ComposerFocus()
	})
	r.view.box.Append(r.close)
	return r
}

func (r *replyBar) Root() gtk.Widgetter { return r.card.rev }

// SetChat clears a reply that belongs to another chat (React clears the
// reply on a chat switch; closing the chat passes "").
func (r *replyBar) SetChat(chat model.Chat) {
	if r.chatID != "" && chat.ID != r.chatID {
		r.clear()
	}
}

// SendOptions quotes the replied message for sends in its chat.
func (r *replyBar) SendOptions(chatID string) model.SendOptions {
	if r.chatID == "" || chatID != r.chatID {
		return model.SendOptions{}
	}
	opts := model.SendOptions{QuotedID: r.quote.MessageID}
	if r.quote.Partial {
		opts.QuoteSelection = r.quote.Text
	}
	return opts
}

// Sent clears the reply once the outgoing message has its own quote.
func (r *replyBar) Sent(chatID string) {
	if chatID == r.chatID {
		r.clear()
	}
}

// active reports whether a reply is set.
func (r *replyBar) active() bool { return r.chatID != "" }

// set shows q as the reply of chatID.
func (r *replyBar) set(chatID string, q model.Quote) {
	r.chatID, r.quote = chatID, q
	dark := false
	if c := r.h.Context(); c != nil && c.Dark != nil {
		dark = c.Dark()
	}
	r.view.show(q, dark)
	r.card.show()
	r.setReplying(true)
}

// clear drops the reply and hides the bar at once: a send, a chat switch
// or an edit leaves the composer ready without waiting for a slide.
func (r *replyBar) clear() {
	r.chatID, r.quote = "", model.Quote{}
	r.card.hide(false)
	r.setReplying(false)
}

// dismiss drops the reply and slides the bar away (the close button).
// The reply is gone at once; only the card is still leaving.
func (r *replyBar) dismiss() {
	r.chatID, r.quote = "", model.Quote{}
	r.card.hide(true)
}

func (r *replyBar) setReplying(on bool) {
	if r.h != nil && r.h.chat != nil && r.h.chat.input != nil {
		setClass(&r.h.chat.input.row.Widget, "replying", on)
	}
}
