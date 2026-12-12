package fake

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.ContactShare = (*Backend)(nil)

// maxContactField bounds the name and phone of a shared contact (bytes).
const maxContactField = 1024

// ShareableContacts returns the address book sorted by DisplayName (case
// insensitive, then JID): the scenario's contacts, or one per direct chat.
func (b *Backend) ShareableContacts(ctx context.Context) ([]model.Contact, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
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

// SendContactCard sends c as a one-card contact message (KindContact,
// Text = the card name). It needs a phone or a user JID (ErrInvalid). The
// pending message is echoed as EventNewMessage.
func (b *Backend) SendContactCard(ctx context.Context, chatID string, c model.Contact) (model.Message, error) {
	if err := ctx.Err(); err != nil {
		return model.Message{}, err
	}
	card, err := cardOf(c)
	if err != nil {
		return model.Message{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sendLocked(chatID, model.SendOptions{}, true, func(m *model.Message) {
		m.Kind, m.Text, m.Contact = model.KindContact, card.DisplayName, card
	})
}

// cardOf validates c and builds its contact card.
func cardOf(c model.Contact) (*model.ContactCard, error) {
	if c.JID != "" && !userJID(c.JID) {
		return nil, fmt.Errorf("fake: contact JID %q: %w", c.JID, model.ErrInvalid)
	}
	for _, s := range []string{c.FullName, c.PushName, c.Phone} {
		if len(s) > maxContactField || !utf8.ValidString(s) {
			return nil, fmt.Errorf("fake: contact field too long or not UTF-8: %w", model.ErrInvalid)
		}
	}
	phone := c.Phone
	if phone == "" && strings.HasSuffix(c.JID, "@s.whatsapp.net") {
		phone = phoneOf(c.JID)
	}
	if phone == "" {
		return nil, fmt.Errorf("fake: contact without a phone number: %w", model.ErrInvalid)
	}
	sc := model.SharedContact{Name: c.DisplayName(), Phone: phone}
	if strings.HasSuffix(c.JID, "@s.whatsapp.net") {
		sc.JID = c.JID
	}
	return &model.ContactCard{DisplayName: sc.Name, Contacts: []model.SharedContact{sc}}, nil
}
