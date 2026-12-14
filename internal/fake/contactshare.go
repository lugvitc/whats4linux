package fake

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.ContactShare = (*Backend)(nil)

// maxContactField bounds the name and phone of a shared contact (bytes).
const maxContactField = 1024

// ShareableContacts returns the address book sorted by DisplayName (case
// insensitive, then JID): the scenario's contacts, or one per direct chat.
// Before login: ErrNotLoggedIn (matches model.ErrOffline); it works in the
// "offline" scenario (a local list).
func (b *Backend) ShareableContacts(ctx context.Context) ([]model.Contact, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	if b.needQR {
		return nil, ErrNotLoggedIn
	}
	out := slices.Clone(b.x.shareable)
	if out == nil {
		out = []model.Contact{}
		for _, id := range b.order {
			c := b.chats[id]
			if c.Kind == model.ChatDirect && strings.HasSuffix(id, "@s.whatsapp.net") {
				out = append(out, model.Contact{JID: id, Phone: phoneOf(id), FullName: c.Name})
			}
		}
	}
	slices.SortStableFunc(out, func(a, c model.Contact) int {
		if r := cmp.Compare(strings.ToLower(a.DisplayName()), strings.ToLower(c.DisplayName())); r != 0 {
			return r
		}
		return cmp.Compare(a.JID, c.JID)
	})
	return out, nil
}

// SendContactCard sends c as a one-card contact message like the real
// backend: Kind KindContact, Text "<name>\n+<digits>", Contact with one
// entry (Name, Phone "+<digits>", JID "<digits>@s.whatsapp.net"). The
// number is the user of a phone-number JID, else the digits of Phone;
// 5..15 digits or ErrInvalid. Line breaks in the name become spaces, a
// nameless contact is sent under its number and a name over 1 KiB is
// ErrInvalid. The pending message is echoed as EventNewMessage. Offline it
// fails with an error matching model.ErrOffline (validation first).
func (b *Backend) SendContactCard(ctx context.Context, chatID string, c model.Contact) (model.Message, error) {
	if err := ctx.Err(); err != nil {
		return model.Message{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return model.Message{}, ErrClosed
	}
	card, err := cardOf(c)
	if err != nil {
		return model.Message{}, err
	}
	if err := b.netLocked(); err != nil {
		return model.Message{}, err
	}
	sc := card.Contacts[0]
	return b.sendLocked(chatID, model.SendOptions{}, true, func(m *model.Message) {
		m.Kind, m.Text, m.Contact = model.KindContact, sc.Name+"\n"+sc.Phone, card
	})
}

// cardOf validates c and builds its contact card (see SendContactCard).
func cardOf(c model.Contact) (*model.ContactCard, error) {
	digits, err := contactDigits(c)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(c.DisplayName(), "\uFFFD")))
	if len(name) > maxContactField {
		return nil, fmt.Errorf("fake: contact name longer than %d bytes: %w", maxContactField, model.ErrInvalid)
	}
	if user, _, _ := strings.Cut(c.JID, "@"); name == "" || name == user {
		name = "+" + digits
	}
	sc := model.SharedContact{Name: name, Phone: "+" + digits, JID: digits + "@s.whatsapp.net"}
	return &model.ContactCard{DisplayName: name, Contacts: []model.SharedContact{sc}}, nil
}

// contactDigits is the number of c: the user of a phone-number JID (device
// suffix dropped), else the ASCII digits of Phone; 5..15 digits or
// ErrInvalid.
func contactDigits(c model.Contact) (string, error) {
	var digits string
	if user, server, ok := strings.Cut(c.JID, "@"); ok && server == "s.whatsapp.net" && user != "" {
		digits, _, _ = strings.Cut(user, ":")
	} else {
		digits = strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, c.Phone)
	}
	if n := len(digits); n < 5 || n > 15 || strings.Trim(digits, "0123456789") != "" {
		return "", fmt.Errorf("fake: contact number must have 5..15 digits: %w", model.ErrInvalid)
	}
	return digits, nil
}
