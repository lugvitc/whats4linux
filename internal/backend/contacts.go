package backend

import (
	"context"
	"sort"
	"strings"

	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/nyaruka/phonenumbers"
	"go.mau.fi/whatsmeow/types"
)

// Contact is a WhatsApp user as shown in contact lists and group members.
type Contact struct {
	JID        string // canonical JID
	Phone      string // international format; "" when not a phone-number JID
	FullName   string // address book name
	FirstName  string
	PushName   string // name the user set
	IsBusiness bool
}

// DisplayName is the best name to show for c.
func (c Contact) DisplayName() string {
	n := contactName(types.ContactInfo{FullName: c.FullName, FirstName: c.FirstName, PushName: c.PushName})
	if n != "" {
		return n
	}
	if c.Phone != "" {
		return c.Phone
	}
	return c.JID
}

// formatPhone renders the user part of a phone-number JID internationally
// ("" for LIDs, groups and unparsable numbers).
func formatPhone(j types.JID) string {
	if j.Server != types.DefaultUserServer || j.User == "" {
		return ""
	}
	num, err := phonenumbers.Parse("+"+j.User, "")
	if err != nil {
		return "+" + j.User
	}
	return phonenumbers.Format(num, phonenumbers.INTERNATIONAL)
}

// contactFor builds a Contact for jid from the local contact store.
func (b *Backend) contactFor(jid types.JID) Contact {
	c, _ := b.contactRecord(jid)
	return c
}

// contactRecord is contactFor with the stored record it was built from
// (zero when none). PushName falls back to the business name
// (contactPushName).
func (b *Backend) contactRecord(jid types.JID) (Contact, types.ContactInfo) {
	j := b.canon(jid)
	c := Contact{JID: j.String(), Phone: formatPhone(j)}
	var info types.ContactInfo
	if cs := b.contactStore(); cs != nil && !j.IsEmpty() {
		if got, err := cs.GetContact(b.ctx, j); err == nil {
			info = got
			c = contactOf(c, info)
		}
	}
	return c, info
}

// contactOf fills c's names from a stored contact record.
func contactOf(c Contact, info types.ContactInfo) Contact {
	c.FullName, c.FirstName = validUTF8(info.FullName), validUTF8(info.FirstName)
	c.PushName = contactPushName(info)
	c.IsBusiness = info.BusinessName != ""
	return c
}

// Contact returns one contact from the local store ("" JID = ourselves).
func (b *Backend) Contact(ctx context.Context, jidStr string) (Contact, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return Contact{}, opErr
	}
	defer done()
	if err := ctx.Err(); err != nil {
		return Contact{}, err
	}
	if jidStr == "" {
		client, err := b.loggedIn()
		if err != nil {
			return Contact{}, err
		}
		// Our stored push name, else the device's, else the business name.
		c, info := b.contactRecord(client.DeviceStore().GetJID())
		if dev := client.DeviceStore().PushName; blankName(info.PushName) && !blankName(dev) {
			c.PushName = validUTF8(dev)
		}
		return c, nil
	}
	j, err := parseJID(jidStr)
	if err != nil {
		return Contact{}, err
	}
	return b.contactFor(j), nil
}

// Contacts lists every known contact with a phone number, sorted by name.
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) Contacts(ctx context.Context) ([]Contact, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := b.loggedIn(); err != nil {
		return nil, err
	}
	cs := b.contactStore()
	if cs == nil {
		return nil, ErrNotReady
	}
	all, err := cs.GetAllContacts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Contact, 0, len(all))
	for j, info := range all {
		if j.Server != types.DefaultUserServer {
			continue
		}
		out = append(out, contactOf(Contact{JID: j.ToNonAD().String(), Phone: formatPhone(j)}, info))
	}
	sort.Slice(out, func(i, k int) bool {
		return strings.ToLower(out[i].DisplayName()) < strings.ToLower(out[k].DisplayName())
	})
	return out, nil
}

// ProfileColor is the stable accent colour for a JID's initials avatar.
func (b *Backend) ProfileColor(jid string) string { return misc.GetProfileColor(jid) }
