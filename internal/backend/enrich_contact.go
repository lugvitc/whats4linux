package backend

import (
	"regexp"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
)

func init() { registerEnricher("contact", enrichContacts) }

// contactPhoneRE matches a TEL line of a stored contact message.
var contactPhoneRE = regexp.MustCompile(`^\+?[0-9][0-9 ().-]{3,}$`)

// enrichContacts attaches Contact to every KindContact message without one,
// rebuilt from its stored text (no store read). Messages whose text holds
// no contact keep Contact nil.
func enrichContacts(_ *Backend, _ string, msgs []model.Message) {
	for i := range msgs {
		if msgs[i].Kind != model.KindContact || msgs[i].Contact != nil {
			continue
		}
		if card := parseContactText(msgs[i].Text); len(card.Contacts) > 0 {
			msgs[i].Contact = &card
		}
	}
}

// parseContactText rebuilds a contact card from the text conversion stores
// for contact messages (convert.contactLines: per contact a name line, then
// an optional TEL line). A line is a phone when it matches
// ^\+?[0-9][0-9 ().-]{3,}$. A line with no name before it starts a contact
// as its name; a phone right after a name completes that contact; a
// contact whose name is a phone and that gets no phone uses its name as
// Phone. JID is "<digits>@s.whatsapp.net" when the phone has 5..15 digits.
// DisplayName is the first contact's Name. Blank lines are skipped; empty
// text gives the zero card.
func parseContactText(text string) model.ContactCard {
	var card model.ContactCard
	var pending *model.SharedContact
	flush := func() {
		if pending == nil {
			return
		}
		if pending.Phone == "" && contactPhoneRE.MatchString(pending.Name) {
			pending.Phone = pending.Name
		}
		pending.JID = contactJIDOf(pending.Phone)
		card.Contacts = append(card.Contacts, *pending)
		pending = nil
	}
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
		case pending != nil && contactPhoneRE.MatchString(line):
			pending.Phone = line
			flush()
		default:
			flush()
			pending = &model.SharedContact{Name: line}
		}
	}
	flush()
	if len(card.Contacts) > 0 {
		card.DisplayName = card.Contacts[0].Name
	}
	return card
}

// contactJIDOf is the WhatsApp JID of a phone with 5..15 digits, else "".
func contactJIDOf(phone string) string {
	digits, err := contactDigits(model.Contact{Phone: phone})
	if err != nil {
		return ""
	}
	return digits + "@s.whatsapp.net"
}
