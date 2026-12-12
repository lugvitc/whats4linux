package backend

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

// MessageInfoOf reports the delivery state of one of our messages (message
// info). Errors: model.ErrNotFound (unknown or invalid chat, unknown
// message), model.ErrNotAllowed (not ours, or a notice row), ctx's error,
// ErrClosed / the session's error.
//
// Groups, messages with an expected-recipient snapshot (actions_receipts.go):
// exactly the snapshot's recipients (members when sent, leavers included,
// later joiners not), each with its receipt; names from the cached roster,
// no network. Other group messages: one entry per current member except
// us — the roster as at most
// rosterMaxAge old (fetched when older; on a fetch failure the cached
// roster, and without one only the recipients that have receipts) — each
// with its receipt (none → StatusSent), plus recipients that have receipts
// but left the group. Direct chats: exactly one entry, the peer (D3); a
// message whose ticks predate per-recipient receipts shows its own status
// without times. Other chats (broadcast lists): the recipients with
// receipts. Recipients are sorted by status (most advanced first), then
// newest receipt time, then name, then JID. Network I/O (roster); never
// call it on the GTK main thread.
func (b *Backend) MessageInfoOf(ctx context.Context, chatID, messageID string) (model.MessageInfo, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.MessageInfo{}, err
	}
	defer done()
	if len(chatID) > maxJIDLen || messageID == "" {
		return model.MessageInfo{}, fmt.Errorf("%w: message %q in %q", model.ErrNotFound, messageID, chatID)
	}
	j, err := parseJID(chatID)
	if err != nil {
		return model.MessageInfo{}, fmt.Errorf("%w: %v", model.ErrNotFound, err)
	}
	chatJ := b.canon(j)
	chat := chatJ.String()
	st := b.st()
	m, err := st.Message(chat, messageID)
	if errors.Is(err, store.ErrNotFound) {
		return model.MessageInfo{}, fmt.Errorf("%w: message %s in %s", model.ErrNotFound, messageID, chat)
	}
	if err != nil {
		return model.MessageInfo{}, err
	}
	if !m.FromMe || m.Kind == model.KindPinNotice {
		return model.MessageInfo{}, fmt.Errorf("%w: message info of %s", model.ErrNotAllowed, messageID)
	}
	if chatKindFor(chatJ) == model.ChatGroup {
		b.flushSnapshots(b.cur())
	}
	rs, err := st.Receipts(chat, m.ID)
	if err != nil {
		return model.MessageInfo{}, err
	}
	info := model.MessageInfo{ChatID: chat, MessageID: m.ID, SentAt: m.At, Status: m.Status}
	names := map[string]string{}
	switch chatKindFor(chatJ) {
	case model.ChatDirect:
		info.Recipients = []model.RecipientStatus{b.peerStatus(chat, m, rs, names)}
	case model.ChatGroup:
		if hasSnapshot(rs, b.selfJIDs()) {
			if r, ok := b.cachedRoster(chat); ok {
				for _, mb := range r.Members {
					if mb.Name != "" {
						names[mb.JID] = mb.Name
					}
				}
			}
			info.Recipients = b.groupRecipients(nil, rs, names)
			break
		}
		members, err := b.infoMembers(ctx, chat)
		if err != nil {
			return model.MessageInfo{}, err
		}
		info.Recipients = b.groupRecipients(members, rs, names)
	default:
		info.Recipients = b.groupRecipients(nil, rs, names)
	}
	sortRecipients(info.Recipients)
	return info, nil
}

// infoMembers returns group chat's members for message info: a roster at
// most rosterMaxAge old, else (fetch failed) the cached one, else nil.
// Only ctx ending is an error.
func (b *Backend) infoMembers(ctx context.Context, chat string) ([]model.Member, error) {
	r, err := b.roster(ctx, chat, rosterMaxAge)
	if err == nil {
		return r.Members, nil
	}
	if cerr := ctx.Err(); cerr != nil {
		return nil, cerr
	}
	b.log.Debugf("message info roster %s: %v", chat, err)
	if r, ok := b.cachedRoster(chat); ok {
		return r.Members, nil
	}
	return nil, nil
}

// withReceipt sets out's times from receipt r and its status from them.
func withReceipt(out model.RecipientStatus, r store.Receipt) model.RecipientStatus {
	out.DeliveredAt, out.ReadAt, out.PlayedAt = r.DeliveredAt, r.ReadAt, r.PlayedAt
	switch {
	case !r.PlayedAt.IsZero():
		out.Status = model.StatusPlayed
	case !r.ReadAt.IsZero():
		out.Status = model.StatusRead
	case !r.DeliveredAt.IsZero():
		out.Status = model.StatusDelivered
	default:
		out.Status = model.StatusSent
	}
	return out
}

// peerStatus is the single recipient of a message in direct chat: the
// peer's receipt (rows under other JIDs — a LID not yet mapped — fill the
// times the peer row lacks), at least the message's own delivered/read/
// played status.
func (b *Backend) peerStatus(chat string, m model.Message, rs []store.Receipt, names map[string]string) model.RecipientStatus {
	merged := store.Receipt{RecipientJID: chat}
	// The peer's own row first, then the others in Receipts order.
	ordered := make([]store.Receipt, 0, len(rs))
	for _, r := range rs {
		if r.RecipientJID == chat {
			ordered = append([]store.Receipt{r}, ordered...)
		} else {
			ordered = append(ordered, r)
		}
	}
	for _, r := range ordered {
		if merged.DeliveredAt.IsZero() {
			merged.DeliveredAt = r.DeliveredAt
		}
		if merged.ReadAt.IsZero() {
			merged.ReadAt = r.ReadAt
		}
		if merged.PlayedAt.IsZero() {
			merged.PlayedAt = r.PlayedAt
		}
	}
	out := withReceipt(model.RecipientStatus{JID: chat, Name: b.displayName(chat, names)}, merged)
	if m.Status > out.Status && m.Status >= model.StatusDelivered && m.Status <= model.StatusPlayed {
		out.Status = m.Status
	}
	return out
}

// groupRecipients merges members (except us; each without a receipt is
// Sent) with the receipts rs (recipients not among members — they left —
// are added).
func (b *Backend) groupRecipients(members []model.Member, rs []store.Receipt, names map[string]string) []model.RecipientStatus {
	self := b.selfJIDs()
	idx := map[string]int{}
	out := make([]model.RecipientStatus, 0, len(members)+len(rs))
	for _, mb := range members {
		if mb.JID == "" || self[mb.JID] {
			continue
		}
		if _, dup := idx[mb.JID]; dup {
			continue
		}
		name := mb.Name
		if name == "" {
			name = b.displayName(mb.JID, names)
		}
		idx[mb.JID] = len(out)
		out = append(out, model.RecipientStatus{JID: mb.JID, Name: name, Status: model.StatusSent})
	}
	for _, r := range rs {
		if self[r.RecipientJID] {
			continue
		}
		i, ok := idx[r.RecipientJID]
		if !ok {
			i = len(out)
			idx[r.RecipientJID] = i
			out = append(out, model.RecipientStatus{JID: r.RecipientJID, Name: b.displayName(r.RecipientJID, names)})
		}
		out[i] = withReceipt(out[i], r)
	}
	return out
}

// latest is the newest of a recipient's times.
func latest(r model.RecipientStatus) int64 {
	t := store.Receipt{DeliveredAt: r.DeliveredAt, ReadAt: r.ReadAt, PlayedAt: r.PlayedAt}.Latest()
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

// sortRecipients orders message info recipients: status desc, newest time,
// name, JID.
func sortRecipients(rs []model.RecipientStatus) {
	sort.SliceStable(rs, func(i, j int) bool {
		a, c := rs[i], rs[j]
		if a.Status != c.Status {
			return a.Status > c.Status
		}
		if la, lc := latest(a), latest(c); la != lc {
			return la > lc
		}
		if a.Name != c.Name {
			return a.Name < c.Name
		}
		return a.JID < c.JID
	})
}
