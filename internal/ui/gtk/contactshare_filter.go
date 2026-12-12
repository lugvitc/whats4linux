package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Pure helpers of the contact share dialog and the contact card.

// filterShareContacts keeps contacts whose fold-cased DisplayName contains the
// fold-cased query; a query of digits (spaces, +, -, () ignored) also matches
// phone digits. Empty/blank query → a copy of all. Never mutates cs.
//
// Folding is Unicode simple case folding plus two search-only rules so
// Turkish and German names are found the way people type them: İ and ı
// match i, and ß/ẞ match "ss".
func filterShareContacts(cs []model.Contact, query string) []model.Contact {
	q := strings.TrimSpace(query)
	if q == "" {
		return slices.Clone(cs)
	}
	fq := contactShareFold(q)
	digits := contactShareQueryDigits(q)
	out := make([]model.Contact, 0, len(cs))
	for _, c := range cs {
		if strings.Contains(contactShareFold(c.DisplayName()), fq) ||
			(digits != "" && strings.Contains(contactShareDigits(c), digits)) {
			out = append(out, c)
		}
	}
	return out
}

// contactShareFold is the search key of s (see filterShareContacts).
func contactShareFold(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case 'İ', 'ı':
			b.WriteRune(contactShareFoldRune('i'))
		case 'ß', 'ẞ':
			b.WriteRune(contactShareFoldRune('s'))
			b.WriteRune(contactShareFoldRune('s'))
		default:
			b.WriteRune(contactShareFoldRune(r))
		}
	}
	return b.String()
}

// contactShareFoldRune is the smallest rune of r's simple case folding
// orbit (k, K and the Kelvin sign all become K).
func contactShareFoldRune(r rune) rune {
	lo := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		lo = min(lo, f)
	}
	return lo
}

// contactShareQueryDigits returns the digits of a phone-number query
// (digits plus spaces, '+', '-', '(', ')'); "" when q is anything else
// or has no digit.
func contactShareQueryDigits(q string) string {
	var b strings.Builder
	for _, r := range q {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '+' || r == '-' || r == '(' || r == ')':
		default:
			return ""
		}
	}
	return b.String()
}

// contactShareDigits is the number of c as ASCII digits: its phone's
// digits, else the user of a phone-number JID.
func contactShareDigits(c model.Contact) string {
	if d := contactShareASCIIDigits(c.Phone); d != "" {
		return d
	}
	return view.JIDUser(c.JID)
}

func contactShareASCIIDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// contactCardTitle names a contact message: "Contact" without contacts,
// the name of a single one, else "<first> and N other contact(s)".
func contactCardTitle(card model.ContactCard) string {
	switch n := len(card.Contacts); n {
	case 0:
		return i18n.T("Contact")
	case 1:
		return contactCardName(card.Contacts[0], card.DisplayName)
	default:
		first := contactCardName(card.Contacts[0], "")
		return fmt.Sprintf(i18n.N("%s and %d other contact", "%s and %d other contacts", n-1), first, n-1)
	}
}

// contactCardName is a shared contact's name, else fallback, else its
// phone, else "Contact".
func contactCardName(sc model.SharedContact, fallback string) string {
	for _, s := range []string{sc.Name, fallback, sc.Phone} {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return i18n.T("Contact")
}

// contactCardMaxDigits is the longest phone number (E.164).
const contactCardMaxDigits = 15

// contactCardNumber is the "+digits" form of a shared contact's number
// (its phone, else its WhatsApp JID); "" when it has none or it is longer
// than an E.164 number (15 digits).
func contactCardNumber(sc model.SharedContact) string {
	d := contactShareASCIIDigits(sc.Phone)
	if d == "" {
		d = view.JIDUser(sc.JID)
	}
	if d == "" || len(d) > contactCardMaxDigits {
		return ""
	}
	return "+" + d
}

// contactShareError is the dialog's error line for a failed share.
func contactShareError(err error) string {
	switch {
	case errors.Is(err, model.ErrInvalid):
		return i18n.T("This contact has no phone number")
	case contactShareOffline(err):
		return i18n.T("You're offline")
	}
	return i18n.T("Couldn't share the contact")
}

// contactShareOffline reports whether err means the session is not
// connected (matched by text: the UI cannot import the backend).
func contactShareOffline(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	s := strings.ToLower(err.Error())
	for _, sub := range []string{"not ready", "not connected", "offline", "no connection"} {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
