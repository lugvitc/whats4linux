package gtkui

import (
	"errors"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Contact sharing registrations (plan M6 Appendix A): the "contact-card"
// bubble part, the "contact" attach item and the "contact-share"
// screenshot action.

// iconContactAttach is the attach menu's contact icon (Material "person";
// React's menu entry reads "👤 Contact").
var iconContactAttach = "M12 12c2.21 0 4-1.79 4-4s-1.79-4-4-4-4 1.79-4 4 1.79 4 4 4zm0 2c-2.67 0-8 1.34-8 4v2h16v-2c0-2.66-5.33-4-8-4z"

// contactShareShotGroupID is fake.M6GroupID (the UI does not import the
// fake).
const contactShareShotGroupID = "120363025550060001@g.us"

func init() { registerContactShareExtensions() }

// registerContactShareExtensions registers the contact sharing extensions
// (init; tests call it after isolateExtensions).
func registerContactShareExtensions() {
	registerBubblePart(BubblePartSpec{
		ID: "contact-card", Slot: SlotContent, Kinds: []model.MessageKind{model.KindContact},
		Caption: CaptionHidden, New: newContactCardPart,
	})
	registerAttachMenuItem(AttachMenuItem{
		ID: "contact", Label: "Contact", Icon: iconContactAttach, Order: 40,
		Visible: contactShareAttachVisible,
		Activate: func(h *Host, chatID string) {
			openContactShareDialog(h, model.Chat{ID: chatID, Kind: chatKindOf(chatID)})
		},
	})
	registerEventHandler(model.EventLoggedOut, "contact-share-reset", contactShareReset)
	registerScreenshotAction("contact-share", contactShareShot)
}

// contactShareAttachVisible: the contact entry shows when the backend
// shares contacts and the chat is not a channel or a broadcast list (as
// the poll entry).
func contactShareAttachVisible(h *Host, chatID string) bool {
	if _, ok := h.Backend().(model.ContactShare); !ok {
		return false
	}
	switch pollChatFor(h, chatID).Kind {
	case model.ChatNewsletter, model.ChatBroadcast:
		return false
	}
	return true
}

// contactShareReset closes the dialog on logout.
func contactShareReset(h *Host, _ model.Event) {
	if d := contactShareStateOf(h).dialog; d != nil {
		d.close()
	}
}

// contactShareShot (--show contact-share) opens the dialog over the m6
// group and types "a" into the search once the contacts are in.
func contactShareShot(h *Host, done func(error)) {
	h.SelectChat(contactShareShotGroupID)
	d := contactShareOpen(h, model.Chat{ID: contactShareShotGroupID, Kind: model.ChatGroup}, func(d *contactShareDialog) {
		if d.loadErr {
			done(errors.New("the contacts did not load"))
			return
		}
		d.search.SetText("a")
		d.search.SetPosition(-1)
		done(nil)
	})
	if d == nil {
		done(errors.New("the share-contact dialog did not open"))
	}
}
