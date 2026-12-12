package backend

import (
	"regexp"
	"strings"
	"unicode"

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
// text gives the zero card. Each line is cleaned first (contactCleanName:
// no control or bidi formatting characters reach a name), and at most
// contactMaxCards contacts are kept.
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
		if len(card.Contacts) >= contactMaxCards {
			pending = nil
			break
		}
		line = contactCleanName(line)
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

// contactMaxCards caps the contacts parsed from one message: a crafted
// contacts array cannot make the card (and its widgets) unbounded.
const contactMaxCards = 256

// contactCleanName makes a name from a received card safe to show: each
// run of control characters (Cc) and line/paragraph separators becomes
// one space, bidi formatting characters (LRM/RLM/ALM, embeddings,
// overrides and isolates) are dropped, invalid UTF-8 is replaced, and the
// result is trimmed. Other format characters (ZWJ in emoji sequences, soft
// hyphen) stay.
func contactCleanName(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	space := false
	for _, r := range validUTF8(s) {
		switch {
		case contactBidiControl(r):
			continue
		case unicode.Is(unicode.Cc, r) || r == '\u2028' || r == '\u2029':
			if !space {
				sb.WriteByte(' ')
				space = true
			}
			continue
		}
		sb.WriteRune(r)
		space = false
	}
	return strings.TrimSpace(sb.String())
}

// contactBidiControl reports the bidi formatting characters (Unicode
// Bidi_Control): ALM, LRM, RLM, LRE..RLO, LRI..PDI.
func contactBidiControl(r rune) bool {
	switch {
	case r == '\u061c', r == '\u200e', r == '\u200f':
		return true
	case r >= '\u202a' && r <= '\u202e', r >= '\u2066' && r <= '\u2069':
		return true
	}
	return false
}

// contactJIDOf is the WhatsApp JID of a phone with 5..15 digits, else "".
func contactJIDOf(phone string) string {
	digits, err := contactDigits(model.Contact{Phone: phone})
	if err != nil {
		return ""
	}
	return digits + "@s.whatsapp.net"
}
