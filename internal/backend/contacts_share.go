package backend

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

var _ model.ContactShare = (*Backend)(nil)

// Phone numbers in contact cards have 5..15 digits (E.164 allows 15).
const (
	contactMinDigits = 5
	contactMaxDigits = 15
	contactMaxName   = 1024 // bytes of a shared contact's name
)

// ShareableContacts lists the address-book contacts that have a phone
// number (phone-number JIDs only; LIDs, groups and broadcast lists are
// skipped), one per JID, sorted by case-folded DisplayName and then JID.
//
// Errors: ErrNotReady before login, ErrClosed, the context's error or a
// contact store error. Performs disk I/O; never call it on the GTK main
// thread.
func (b *Backend) ShareableContacts(ctx context.Context) ([]model.Contact, error) {
	all, err := b.Contacts(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(all, func(x, y Contact) int { return cmp.Compare(x.JID, y.JID) })
	out := make([]model.Contact, 0, len(all))
	for _, c := range all {
		if c.Phone == "" || c.JID == "" {
			continue
		}
		mc := model.Contact{JID: c.JID, Phone: c.Phone, FullName: c.FullName, PushName: c.PushName, IsBusiness: c.IsBusiness}
		if mc.FullName == "" {
			mc.FullName = c.FirstName
		}
		if n := len(out); n > 0 && out[n-1].JID == mc.JID { // same user, another key: merge
			out[n-1] = contactMerged(out[n-1], mc)
			continue
		}
		out = append(out, mc)
	}
	sortShareContacts(out)
	return out, nil
}

// contactMerged fills a's empty fields from c (two entries of one JID).
func contactMerged(a, c model.Contact) model.Contact {
	if a.FullName == "" {
		a.FullName = c.FullName
	}
	if a.PushName == "" {
		a.PushName = c.PushName
	}
	a.IsBusiness = a.IsBusiness || c.IsBusiness
	return a
}

// sortShareContacts sorts by case-folded DisplayName, then JID (stable).
func sortShareContacts(cs []model.Contact) {
	keys := make(map[string]string, len(cs))
	for _, c := range cs {
		n := c.DisplayName()
		if _, ok := keys[n]; !ok {
			keys[n] = contactFold(n)
		}
	}
	slices.SortStableFunc(cs, func(x, y model.Contact) int {
		if r := cmp.Compare(keys[x.DisplayName()], keys[y.DisplayName()]); r != 0 {
			return r
		}
		return cmp.Compare(x.JID, y.JID)
	})
}

// contactFold maps every rune to the smallest member of its Unicode simple
// case-folding orbit, so names that differ only in case compare equal.
func contactFold(s string) string {
	return strings.Map(func(r rune) rune {
		lo := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < lo {
				lo = f
			}
		}
		return lo
	}, s)
}

// SendContactCard shares c as one vCard 3.0 (escaped per RFC 6350) to
// chatID. Like Send, the message is stored as StatusPending and announced
// with EventNewMessage first; EventMessageStatus follows once the server
// acknowledged it (or it failed). The result has Kind KindContact, Text
// "<name>\n+<digits>" (what conversion stores) and Contact set.
//
// The number is the user of a phone-number JID, else the digits of Phone;
// fewer than 5 or more than 15 digits, or a name over 1 KiB, wrap
// model.ErrInvalid without sending. Line breaks in the name become spaces;
// a contact without a name is sent under its number.
//
// Errors: model.ErrInvalid, ErrNotReady (not logged in), ErrClosed, the
// context's error, or the send error; ErrNotReady and a send error caused
// by a lost connection or a timeout match model.ErrOffline. Performs network and disk I/O; never
// call it on the GTK main thread.
func (b *Backend) SendContactCard(ctx context.Context, chatID string, c model.Contact) (model.Message, error) {
	digits, err := contactDigits(c)
	if err != nil {
		return model.Message{}, err
	}
	name, err := contactShareName(c, digits)
	if err != nil {
		return model.Message{}, err
	}
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.Message{}, opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return model.Message{}, err
	}
	chat, err := parseJID(chatID)
	if err != nil {
		return model.Message{}, err
	}
	msg := &waE2E.Message{ContactMessage: &waE2E.ContactMessage{
		DisplayName: proto.String(name), Vcard: proto.String(buildVCard(name, digits))}}
	m, err := b.sendAndStore(ctx, client, chat, msg, sentFile{})
	if m.Kind == model.KindContact && m.Contact == nil {
		one := []model.Message{m}
		b.enrich(m.ChatID, one)
		m = one[0]
	}
	return m, markOffline(err)
}

// contactShareName is the card name: DisplayName with line breaks turned
// into spaces, invalid UTF-8 replaced and trimmed; "+<digits>" when empty.
func contactShareName(c model.Contact, digits string) (string, error) {
	name := contactOneLine(c.DisplayName())
	if len(name) > contactMaxName {
		return "", fmt.Errorf("%w: contact name longer than %d bytes", model.ErrInvalid, contactMaxName)
	}
	if name == "" || name == strings.Split(c.JID, "@")[0] {
		name = "+" + digits
	}
	return name, nil
}

// contactOneLine is s on one line for a vCard name: CR, LF, U+2028 and
// U+2029 become spaces, invalid UTF-8 is replaced, and it is trimmed.
func contactOneLine(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, validUTF8(s)))
}

// contactDigits returns the number to share: the user of a phone-number
// JID, else the ASCII digits of Phone. Fewer than 5 or more than 15 digits
// wrap model.ErrInvalid.
func contactDigits(c model.Contact) (string, error) {
	var digits string
	if j, err := types.ParseJID(c.JID); err == nil && j.Server == types.DefaultUserServer && j.User != "" {
		digits = j.User
	} else {
		digits = strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, c.Phone)
	}
	if n := len(digits); n < contactMinDigits || n > contactMaxDigits || strings.Trim(digits, "0123456789") != "" {
		return "", fmt.Errorf("%w: contact number must have %d..%d digits", model.ErrInvalid, contactMinDigits, contactMaxDigits)
	}
	return digits, nil
}

// vcardEscape escapes a vCard text value (RFC 6350 §3.4): backslash,
// comma and semicolon get a backslash; CRLF, CR and LF become "\n".
func vcardEscape(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; ch {
		case '\\', ',', ';':
			sb.WriteByte('\\')
			sb.WriteByte(ch)
		case '\r':
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			sb.WriteString(`\n`)
		case '\n':
			sb.WriteString(`\n`)
		default:
			sb.WriteByte(ch)
		}
	}
	return sb.String()
}

// buildVCard returns the vCard 3.0 WhatsApp sends for one contact, lines
// separated by "\n" (name escaped; digits as given).
func buildVCard(name, digits string) string {
	n := vcardEscape(name)
	return "BEGIN:VCARD\nVERSION:3.0\nN:;" + n + ";;;\nFN:" + n +
		"\nTEL;type=CELL;type=VOICE;waid=" + digits + ":+" + digits + "\nEND:VCARD"
}
