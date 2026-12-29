package backend

import (
	"context"
	"strings"
	"unicode"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/nyaruka/phonenumbers"
	"go.mau.fi/whatsmeow/types"
)

type numberClient interface {
	IsOnWhatsApp(context.Context, []string) ([]types.IsOnWhatsAppResponse, error)
}

var _ numberClient = waAdapter{}

func internationalPhone(input, own string) string {
	input = strings.TrimSpace(input)
	if len(input) > 80 {
		return ""
	}
	var s strings.Builder
	for i, r := range input {
		switch {
		case r >= '0' && r <= '9', i == 0 && r == '+':
			s.WriteRune(r)
		case unicode.IsSpace(r), strings.ContainsRune("().-", r):
		default:
			return ""
		}
	}
	raw := s.String()
	if strings.HasPrefix(raw, "00") {
		raw = "+" + raw[2:]
	}
	region := ""
	if n, err := phonenumbers.Parse("+"+own, ""); err == nil {
		region = phonenumbers.GetRegionCodeForNumber(n)
	}
	if !strings.HasPrefix(raw, "+") {
		if n, err := phonenumbers.Parse(raw, region); err == nil && phonenumbers.IsPossibleNumber(n) {
			return phonenumbers.Format(n, phonenumbers.E164)
		}
		raw = "+" + raw
	}
	if n, err := phonenumbers.Parse(raw, ""); err == nil && phonenumbers.IsPossibleNumber(n) {
		return phonenumbers.Format(n, phonenumbers.E164)
	}
	return ""
}

func (b *Backend) LookupPhone(ctx context.Context, input string) (model.Contact, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.Contact{}, err
	}
	defer done()
	c, err := b.loggedIn()
	if err != nil {
		return model.Contact{}, err
	}
	lookup, ok := c.(numberClient)
	if !ok {
		return model.Contact{}, model.ErrUnsupported
	}
	number := internationalPhone(input, b.self().PN.User)
	if number == "" {
		return model.Contact{}, model.ErrInvalid
	}
	result, err := lookup.IsOnWhatsApp(ctx, []string{number})
	if err != nil {
		return model.Contact{}, err
	}
	if len(result) != 1 || !result[0].IsIn {
		return model.Contact{}, model.ErrNotFound
	}
	j := result[0].JID
	if !result[0].PhoneNumber.IsEmpty() {
		j = result[0].PhoneNumber
	}
	if j.IsEmpty() || (j.Server != types.DefaultUserServer && j.Server != types.HiddenUserServer) {
		return model.Contact{}, model.ErrInvalid
	}
	contact := b.contactFor(j)
	if contact.Phone == "" {
		contact.Phone = number
	}
	return model.Contact{JID: contact.JID, Phone: contact.Phone, FullName: contact.FullName, PushName: contact.PushName, IsBusiness: result[0].VerifiedName != nil}, nil
}
