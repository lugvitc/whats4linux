package fake

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.ContactIdentityService = (*Backend)(nil)

// ContactIdentity returns a contact's locally known identity for sender
// labels. Fixture profiles (x.contacts) win as-is; otherwise the saved
// name comes from a direct chat, a message sender, the address book or a
// group member, the push name stays empty, and phone-number JIDs get
// phoneOf's formatted phone. Unknown valid user JIDs return zero names
// (and only a derived phone for PN JIDs) with a nil error.
func (b *Backend) ContactIdentity(ctx context.Context, jid string) (model.ContactIdentity, error) {
	if err := ctx.Err(); err != nil {
		return model.ContactIdentity{}, err
	}
	if !userJID(jid) {
		return model.ContactIdentity{}, fmt.Errorf("fake: %q is not a user JID: %w", jid, model.ErrInvalid)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return model.ContactIdentity{}, ErrClosed
	}
	isPN := strings.HasSuffix(jid, "@s.whatsapp.net")
	if ci, ok := b.x.contacts[jid]; ok {
		id := model.ContactIdentity{Name: ci.Name, PushName: ci.PushName, Phone: ci.Phone}
		if id.Phone == "" && isPN {
			id.Phone = phoneOf(jid)
		}
		return id, nil
	}
	name := b.contactNameLocked(jid)
	if strings.TrimSpace(name) == "" {
		name = b.memberNameLocked(jid)
	}
	id := model.ContactIdentity{Name: name}
	if isPN {
		id.Phone = phoneOf(jid)
	}
	return id, nil
}

// memberNameLocked finds jid's first non-blank group member name scanning
// fixture groups in sorted JID order (deterministic). Caller holds b.mu.
func (b *Backend) memberNameLocked(jid string) string {
	ids := make([]string, 0, len(b.members))
	for id := range b.members {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if i := slices.IndexFunc(b.members[id], func(m model.Member) bool { return m.JID == jid }); i >= 0 {
			if name := b.members[id][i].Name; strings.TrimSpace(name) != "" {
				return name
			}
		}
	}
	return ""
}
