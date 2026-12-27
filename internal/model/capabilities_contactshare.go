package model

import (
	"context"
	"strings"
)

// Contact is an address book entry that can be shared as a contact card.
type Contact struct {
	JID, Phone         string
	FullName, PushName string
	IsBusiness         bool
}

// DisplayName returns FullName, then PushName, then Phone, then the user
// part of JID (before "@"); "" when all are empty.
func (c Contact) DisplayName() string {
	for _, s := range []string{c.FullName, c.PushName, c.Phone} {
		if s != "" {
			return s
		}
	}
	user, _, _ := strings.Cut(c.JID, "@")
	return user
}

// ContactShare lists shareable contacts and sends contact cards. Disk and
// network I/O; never call on the GTK main thread.
type ContactShare interface {
	ShareableContacts(ctx context.Context) ([]Contact, error) // address book, sorted by DisplayName
	SendContactCard(ctx context.Context, chatID string, c Contact) (Message, error)
}

// PhoneLookup checks one explicitly submitted number without saving a contact.
type PhoneLookup interface {
	LookupPhone(context.Context, string) (Contact, error)
}
