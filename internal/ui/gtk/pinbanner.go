package gtkui

import (
	"strconv"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The pinned-messages banner under the chat header (React ChatDetail.tsx):
// pin icon, the newest pin's text on one line and, with more than one pin,
// their count. A click jumps to a pin, cycling newest first; it is hidden
// while the open chat has no pins.

// pinBanner is the banner of one chat view. Main thread only.
type pinBanner struct {
	h     *Host
	root  *gtk.Button
	text  *gtk.Label
	count *gtk.Label
	chat  string // open chat ("" = none)
	cycle int    // pinCycle position of the next click
}

// pinBanners are the live banners per Host (one per chat view).
var pinBanners = map[*Host][]*pinBanner{}

func newPinBanner(h *Host) ChatBanner {
	b := &pinBanner{h: h}
	b.text = gtk.NewLabel("")
	b.text.AddCSSClass("pin-banner-text")
	b.text.SetXAlign(0)
	b.text.SetHExpand(true)
	b.text.SetSingleLineMode(true)
	b.text.SetEllipsize(pango.EllipsizeEnd)
	b.count = gtk.NewLabel("")
	b.count.AddCSSClass("pin-banner-count")
	b.count.SetVisible(false)

	box := gtk.NewBox(gtk.OrientationHorizontal, 8)
	box.Append(newIcon(iconPin, 16, "pin-banner-icon"))
	box.Append(b.text)
	box.Append(b.count)

	b.root = gtk.NewButton()
	b.root.AddCSSClass("pin-banner")
	b.root.SetChild(box)
	b.root.SetTooltipText(i18n.T("Go to pinned message"))
	b.root.SetVisible(false)
	b.root.ConnectClicked(b.activate)
	pinBanners[h] = append(pinBanners[h], b)
	return b
}

func (b *pinBanner) Root() gtk.Widgetter { return b.root }

// SetChat shows chat's cached pins at once and reloads them off the main
// thread; another chat restarts the cycle. chat.ID "" hides the banner.
func (b *pinBanner) SetChat(chat model.Chat) {
	if chat.ID != b.chat {
		b.cycle = 0
	}
	b.chat = chat.ID
	b.render()
	loadPins(b.h, chat.ID)
}

// render shows the open chat's cached pins (hidden without any).
func (b *pinBanner) render() {
	var pins []model.PinnedMessage
	if b.chat != "" {
		pins, _ = pinsOf(b.h, b.chat)
	}
	if len(pins) == 0 {
		b.root.SetVisible(false)
		return
	}
	b.text.SetText(pinBannerText(pins[len(pins)-1], b.h.Name))
	b.count.SetText(strconv.Itoa(len(pins)))
	b.count.SetVisible(len(pins) > 1)
	b.root.SetVisible(true)
}

// activate jumps to the next pin (newest first, wrapping); a pin outside
// the loadable history shows a toast.
func (b *pinBanner) activate() {
	pins, _ := pinsOf(b.h, b.chat)
	if len(pins) == 0 {
		return
	}
	p, next := pinCycle(pins, b.cycle)
	b.cycle = next
	jumpToPinned(b.h, b.chat, p.MessageID)
}

// pinBannersRender re-renders h's banners showing chatID.
func pinBannersRender(h *Host, chatID string) {
	for _, b := range pinBanners[h] {
		if b.chat == chatID {
			b.render()
		}
	}
}

// jumpToPinned scrolls to message id of chatID; "Message not available"
// when it cannot be found.
func jumpToPinned(h *Host, chatID, id string) {
	h.JumpToMessage(chatID, id, func(found bool) {
		if !found {
			h.Toast(i18n.T("Message not available"))
		}
	})
}
