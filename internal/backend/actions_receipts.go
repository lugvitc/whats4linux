package backend

import (
	"sync"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

// Per-recipient receipts and the all-read group ticks (M3).
//
// Every delivered/read/played receipt for one of our messages in a direct
// chat or group is stored per recipient (message_receipts, the first time
// of each status kept) and published as EventReceipt. The message's own
// status (its ticks) then follows:
//   - direct chats: the receipt's status (advance only);
//   - groups: aggregateStatus over the expected recipients — double grey
//     only when every one has it delivered, blue only when every one has
//     read it. The expected recipients are the message's snapshot (below)
//     still in the group, else the current members except us. Without a
//     known roster or snapshot the M2 rule applies (any receipt proves
//     delivery) and the roster is fetched in the background; when it
//     arrives recomputeGroupTicks re-applies the rule.
//
// Expected-recipient snapshot: when one of our own live group messages is
// saved (our sends and echoes of what our phone sent) with a cached roster,
// every member is recorded as a message_receipts row without times, plus a
// marker row for our own JID (selfJIDs keep it out of counts and message
// info). A member who joins later is then not waited for. The rows can only
// be written once the message is stored, which happens after the save hook,
// so the snapshot waits in a per-session queue until the next event, the
// next receipt or a message info call (flushSnapshots). History messages
// have no snapshot and keep the current-roster rule.
//
// Statuses only ever advance (store.AdvanceStatus), so duplicated or
// out-of-order receipts, members who left and restarts never move ticks
// backwards.

// recomputeLimit bounds how many own messages recomputeGroupTicks revisits.
const recomputeLimit = 200

// rosterRetryEvery throttles roster fetches started by receipts of one
// group while one is in flight or after it failed.
const rosterRetryEvery = time.Minute

// receiptStateKey is the sessionValue key of receiptState.
type receiptStateKey struct{}

// receiptState throttles the roster refreshes receipts start, per session.
type receiptState struct {
	mu      sync.Mutex
	pending map[string]time.Time // group → when its refresh started (cleared on success)
}

func newReceiptState() *receiptState { return &receiptState{pending: map[string]time.Time{}} }

// maxPendingSnapshots bounds the snapshots waiting for their message row
// (the oldest is dropped); snapshotTTL drops one whose message never got
// stored.
const (
	maxPendingSnapshots = 256
	snapshotTTL         = 2 * time.Minute
)

// snapshotKey is the sessionValue key of pendingSnapshots.
type snapshotKey struct{}

// pendingSnapshots are expected-recipient snapshots whose message row is
// not written yet, per session.
type pendingSnapshots struct {
	mu sync.Mutex
	m  map[[2]string]pendingSnapshot // {chat, message ID} → snapshot
}

type pendingSnapshot struct {
	recipients []string // members except us, then our own JID (the marker)
	at         time.Time
}

func newPendingSnapshots() *pendingSnapshots {
	return &pendingSnapshots{m: map[[2]string]pendingSnapshot{}}
}

func init() {
	registerReceiptHook(func(b *Backend, s *session, v *events.Receipt) bool { return b.onReceipt(s, v) })
	registerSaveHook(func(b *Backend, s *session, m *model.Message, _ *waE2E.Message, _ *events.Message, live bool) {
		b.snapshotOnSave(s, m, live)
	})
	// Every event: the message an echo snapshot belongs to was stored by
	// the built-in handler just before (own sends: before their send).
	registerEventHook(func(b *Backend, s *session, evt any) {
		b.flushSnapshots(s)
		if v, ok := evt.(*events.GroupInfo); ok && v != nil && len(v.Leave) > 0 && !v.JID.IsEmpty() {
			b.onMembersLeft(s, v.JID.ToNonAD().String(), v.Leave)
		}
	})
	registerHistoryHook(func(b *Backend, s *session, conv *waHistorySync.Conversation) {
		b.importHistoryReceipts(s, conv)
	})
}

// onReceipt is the "receipts" receipt hook: delivered, read and played
// receipts of others for our messages in direct chats and groups (ReadSelf,
// receipts from our own devices, server errors, other chat kinds and group
// receipts without a sender keep the built-in path). The recipient is the
// peer in direct chats and the canonical, device-less sender in groups. It
// stores the receipt, publishes one EventReceipt{ChatID, MessageIDs:
// changed, SenderID: recipient, NewStatus, At} when a row changed, then
// advances the ticks (see the file comment). It reports whether it handled
// the receipt (the built-in status advance is then skipped).
func (b *Backend) onReceipt(s *session, v *events.Receipt) bool {
	if v == nil || s == nil || s.store == nil || v.IsFromMe || len(v.MessageIDs) == 0 {
		return false
	}
	st, ok := receiptStatus(v.Type)
	if !ok || st == model.StatusFailed {
		return false
	}
	chatJ := b.canon(v.Chat)
	kind := chatKindFor(chatJ)
	var recipient types.JID
	switch kind {
	case model.ChatDirect:
		recipient = chatJ // the only recipient besides ourselves
	case model.ChatGroup:
		recipient = b.canon(v.Sender)
	}
	if chatJ.IsEmpty() || recipient.IsEmpty() {
		return false
	}
	if kind == model.ChatGroup {
		if b.selfJIDs()[recipient.String()] {
			return true // our own account is no recipient (it marks snapshots)
		}
		b.flushSnapshots(s) // an early receipt must see the snapshot of its message
	}
	chat, rcpt := chatJ.String(), recipient.String()
	at := v.Timestamp
	if at.Unix() <= 0 {
		at = b.clock()
	}
	changed, err := s.store.UpsertReceipts(chat, v.MessageIDs, rcpt, st, at)
	if err != nil {
		b.log.Warnf("store receipt %s: %v", chat, err)
	} else if len(changed) > 0 {
		b.publish(model.Event{Type: model.EventReceipt, ChatID: chat, MessageIDs: changed,
			SenderID: rcpt, NewStatus: st, At: at})
	}
	if kind == model.ChatDirect {
		b.advanceStatus(chat, v.MessageIDs, st)
		return true
	}
	if len(changed) == 0 {
		return true // a duplicate (or nothing stored): the ticks cannot move
	}
	r, ok := b.cachedRoster(chat)
	known := ok && !r.FetchedAt.IsZero()
	if !known {
		// Roster unknown or changed since (a member joined or left): the
		// snapshot alone, else the M2 rule, until the fresh roster
		// recomputes the ticks.
		b.refreshTicksLater(s, chat)
	}
	b.applyAggregate(s, chat, v.MessageIDs, r, known)
	return true
}

// aggregateStatus is the group tick rule. c counts the receipts of the
// expected recipients (expectedOf); expected is how many they are. Played when
// every one played it (voice and video notes), Read when every one read
// it, Delivered when it reached every one, else Sent. expected <= 0 (the
// roster is unknown, or we are alone) falls back to the M2 rule: any
// receipt proves delivery.
func aggregateStatus(c store.ReceiptCount, expected int) model.MessageStatus {
	switch {
	case expected <= 0:
		if c.Delivered > 0 {
			return model.StatusDelivered
		}
	case c.Played >= expected:
		return model.StatusPlayed
	case c.Read >= expected:
		return model.StatusRead
	case c.Delivered >= expected:
		return model.StatusDelivered
	}
	return model.StatusSent
}

// applyAggregate advances the ticks of ids in group chat by aggregateStatus
// over each message's expected recipients (expectedOf; known: roster r is
// current), publishing EventMessageStatus per resulting status.
func (b *Backend) applyAggregate(s *session, chat string, ids []string, r groupRoster, known bool) {
	rows, err := s.store.ReceiptsOf(chat, ids)
	if err != nil {
		b.log.Warnf("receipt counts %s: %v", chat, err)
		return
	}
	self := b.selfJIDs()
	var members map[string]bool
	if known {
		members = recipientsOf(r, self)
	}
	lidPN := lidToPN(r)
	by := map[model.MessageStatus][]string{}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		rs := foldRows(rows[id], lidPN)
		among, expected := expectedOf(rs, self, members, known)
		if expected == 0 {
			among = nil // M2 rule over every receipt
		}
		if st := aggregateStatus(store.CountReceipts(rs, among), expected); st > model.StatusSent {
			by[st] = append(by[st], id)
		}
	}
	for _, st := range []model.MessageStatus{model.StatusDelivered, model.StatusRead, model.StatusPlayed} {
		if len(by[st]) > 0 {
			b.advanceStatus(chat, by[st], st)
		}
	}
}

// recipientsOf returns the members of r who receive our messages (every
// member except self) as a set.
func recipientsOf(r groupRoster, self map[string]bool) map[string]bool {
	among := make(map[string]bool, len(r.Members))
	for _, m := range r.Members {
		if m.JID != "" && !self[m.JID] {
			among[m.JID] = true
		}
	}
	return among
}

// lidToPN maps the LIDs of r's members to their phone-number JIDs (from
// the participant list), for receipt rows stored under a LID before the
// LID store learnt the mapping.
func lidToPN(r groupRoster) map[string]string {
	if len(r.pnLID) == 0 {
		return nil
	}
	out := make(map[string]string, len(r.pnLID))
	for pn, lid := range r.pnLID {
		out[lid] = pn
	}
	return out
}

// foldRows renames rows under a LID in lidPN to the member's PN JID and
// merges duplicates (the earliest known time per status wins). rs is not
// modified; without a mapping it is returned as is.
func foldRows(rs []store.Receipt, lidPN map[string]string) []store.Receipt {
	if len(lidPN) == 0 {
		return rs
	}
	out := make([]store.Receipt, 0, len(rs))
	idx := map[string]int{}
	earliest := func(a, b time.Time) time.Time {
		if a.IsZero() || (!b.IsZero() && b.Before(a)) {
			return b
		}
		return a
	}
	for _, r := range rs {
		if pn, ok := lidPN[r.RecipientJID]; ok {
			r.RecipientJID = pn
		}
		i, dup := idx[r.RecipientJID]
		if !dup {
			idx[r.RecipientJID] = len(out)
			out = append(out, r)
			continue
		}
		m := out[i]
		m.DeliveredAt, m.ReadAt, m.PlayedAt = earliest(m.DeliveredAt, r.DeliveredAt),
			earliest(m.ReadAt, r.ReadAt), earliest(m.PlayedAt, r.PlayedAt)
		out[i] = m
	}
	return out
}

// onMembersLeft runs on a group change that removed members: when some of
// our messages there still wait for readers, the roster is refetched now
// (not on the next receipt) and the ticks recomputed, so a message that
// only waited for a leaver turns blue. Nothing happens when we ourselves
// left (no roster to fetch) or nothing waits.
func (b *Backend) onMembersLeft(s *session, chat string, left []types.JID) {
	if s == nil || s.store == nil {
		return
	}
	self := b.selfJIDs()
	for _, j := range left {
		if self[j.ToNonAD().String()] || self[b.canon(j).String()] {
			return
		}
	}
	if ids, err := s.store.OwnMessagesBelow(chat, model.StatusRead, 1); err != nil || len(ids) == 0 {
		return
	}
	rosterCacheOf(s).markStale(chat) // this hook may run before the roster's own
	rs := sessionValue(s, receiptStateKey{}, newReceiptState)
	rs.mu.Lock()
	delete(rs.pending, chat) // a refresh started before the change is not enough
	rs.mu.Unlock()
	b.refreshTicksLater(s, chat)
}

// hasSnapshot reports whether a message's rows carry the snapshot marker
// (a row for our own account).
func hasSnapshot(rows []store.Receipt, self map[string]bool) bool {
	for _, r := range rows {
		if self[r.RecipientJID] {
			return true
		}
	}
	return false
}

// expectedOf returns who a message waits for, and how many: with a
// snapshot its recipients (every row except ours) that are still members
// (when the roster is known), else the current members (known), else
// nobody (0: the M2 rule).
func expectedOf(rows []store.Receipt, self, members map[string]bool, known bool) (map[string]bool, int) {
	if hasSnapshot(rows, self) {
		among := map[string]bool{}
		for _, r := range rows {
			if !self[r.RecipientJID] && (!known || members[r.RecipientJID]) {
				among[r.RecipientJID] = true
			}
		}
		return among, len(among)
	}
	if known {
		return members, len(members)
	}
	return nil, 0
}

// snapshotOnSave is the save hook: it queues the expected-recipient
// snapshot of one of our own live group messages (not pin notices) from
// the cached roster — no network; nothing without a current one.
func (b *Backend) snapshotOnSave(s *session, m *model.Message, live bool) {
	if !live || s == nil || m == nil || !m.FromMe || m.Kind == model.KindPinNotice || m.ID == "" {
		return
	}
	j, err := parseJID(m.ChatID)
	if err != nil || j.Server != types.GroupServer {
		return
	}
	r, ok := b.cachedRoster(m.ChatID)
	marker := b.ownJID()
	if !ok || r.FetchedAt.IsZero() || len(r.Members) == 0 || marker == "" {
		return
	}
	self := b.selfJIDs()
	recips := make([]string, 0, len(r.Members)+1)
	for _, mb := range r.Members {
		if mb.JID != "" && !self[mb.JID] {
			recips = append(recips, mb.JID)
		}
	}
	recips = append(recips, marker)
	ps := sessionValue(s, snapshotKey{}, newPendingSnapshots)
	now := b.clock()
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if len(ps.m) >= maxPendingSnapshots {
		var oldest [2]string
		var at time.Time
		for k, p := range ps.m {
			if at.IsZero() || p.at.Before(at) {
				oldest, at = k, p.at
			}
		}
		delete(ps.m, oldest)
	}
	ps.m[[2]string{m.ChatID, m.ID}] = pendingSnapshot{recipients: recips, at: now}
}

// flushSnapshots writes the queued snapshots whose message is stored now;
// one still unstored after snapshotTTL is dropped (a failed write too).
// Local I/O only.
func (b *Backend) flushSnapshots(s *session) {
	if s == nil || s.store == nil {
		return
	}
	ps := sessionValue(s, snapshotKey{}, newPendingSnapshots)
	ps.mu.Lock()
	if len(ps.m) == 0 {
		ps.mu.Unlock()
		return
	}
	todo := make(map[[2]string]pendingSnapshot, len(ps.m))
	for k, p := range ps.m {
		todo[k] = p
	}
	ps.mu.Unlock()
	now := b.clock()
	for k, p := range todo {
		stored, err := s.store.SnapshotRecipients(k[0], k[1], p.recipients)
		if err != nil {
			b.log.Warnf("recipient snapshot %s/%s: %v", k[0], k[1], err)
		}
		if !stored && err == nil && now.Sub(p.at) < snapshotTTL {
			continue
		}
		ps.mu.Lock()
		if cur, ok := ps.m[k]; ok && cur.at.Equal(p.at) {
			delete(ps.m, k)
		}
		ps.mu.Unlock()
	}
}

// selfJIDs is every canonical and raw form of our own account (PN and
// LID, without device); empty when not logged in.
func (b *Backend) selfJIDs() map[string]bool {
	out := map[string]bool{}
	c := b.client()
	if c == nil {
		return out
	}
	dev := c.DeviceStore()
	if dev == nil {
		return out
	}
	for _, j := range []types.JID{ptrJID(dev.ID), dev.LID} {
		if j.IsEmpty() {
			continue
		}
		out[j.ToNonAD().String()] = true
		out[b.canon(j).String()] = true
	}
	return out
}

func ptrJID(j *types.JID) types.JID {
	if j == nil {
		return types.JID{}
	}
	return *j
}

// refreshTicksLater fetches group chat's roster in the background and then
// recomputes its ticks (recomputeGroupTicks). At most one refresh per group
// is started while one is in flight or within rosterRetryEvery of a failed
// one. It never blocks (event goroutine).
func (b *Backend) refreshTicksLater(s *session, chat string) {
	rs := sessionValue(s, receiptStateKey{}, newReceiptState)
	now := b.clock()
	rs.mu.Lock()
	if t, ok := rs.pending[chat]; ok && now.Sub(t) < rosterRetryEvery && now.Sub(t) >= 0 {
		rs.mu.Unlock()
		return
	}
	rs.pending[chat] = now
	rs.mu.Unlock()
	b.refreshRosterAsync(chat, func(groupRoster) {
		rs.mu.Lock()
		delete(rs.pending, chat)
		rs.mu.Unlock()
		// On a background task: it holds the session gate, so a Logout
		// cannot close the store underneath, and a replaced session skips.
		b.startBackground(func() {
			if b.cur() == s {
				b.recomputeGroupTicks(chat)
			}
		})
	})
}

// recomputeGroupTicks re-applies the group tick rule to up to 200 of our
// newest messages in chatID that are sent but not yet read, with the
// cached roster (no network). It does nothing without one.
func (b *Backend) recomputeGroupTicks(chatID string) {
	r, ok := b.cachedRoster(chatID)
	if !ok || r.FetchedAt.IsZero() {
		return
	}
	s := b.cur()
	if s.store == nil {
		return
	}
	ids, err := s.store.OwnMessagesBelow(chatID, model.StatusRead, recomputeLimit)
	if err != nil {
		b.log.Warnf("recompute ticks %s: %v", chatID, err)
		return
	}
	if len(ids) > 0 {
		b.applyAggregate(s, chatID, ids, r, true)
	}
}

// importHistoryReceipts is the "receipts" history hook: the user receipts
// of our own messages in a history conversation (WebMessageInfo.UserReceipt:
// ReceiptTimestamp → delivered, ReadTimestamp → read, PlayedTimestamp →
// played) are merged into message_receipts quietly (no events; the
// messages' statuses come with the history itself). Receipts of our own
// account are skipped; in direct chats the recipient is the peer.
func (b *Backend) importHistoryReceipts(s *session, conv *waHistorySync.Conversation) {
	if s == nil || s.store == nil || conv == nil {
		return
	}
	raw, err := parseJID(conv.GetID())
	if err != nil {
		return
	}
	chatJ := b.canon(raw)
	kind := chatKindFor(chatJ)
	if kind != model.ChatDirect && kind != model.ChatGroup {
		return
	}
	var self map[string]bool
	var rs []store.MessageReceipt
	for _, hm := range conv.GetMessages() {
		web := hm.GetMessage()
		id := web.GetKey().GetID()
		if !web.GetKey().GetFromMe() || id == "" || len(web.GetUserReceipt()) == 0 {
			continue
		}
		if self == nil {
			self = b.selfJIDs()
		}
		for _, ur := range web.GetUserReceipt() {
			u, err := parseJID(ur.GetUserJID())
			if err != nil {
				continue
			}
			rcpt := b.canon(u)
			if self[rcpt.String()] || self[u.ToNonAD().String()] {
				continue
			}
			if kind == model.ChatDirect {
				rcpt = chatJ
			}
			rs = append(rs, store.MessageReceipt{MessageID: id, Receipt: store.Receipt{
				RecipientJID: rcpt.String(),
				DeliveredAt:  receiptTime(ur.GetReceiptTimestamp()),
				ReadAt:       receiptTime(ur.GetReadTimestamp()),
				PlayedAt:     receiptTime(ur.GetPlayedTimestamp()),
			}})
		}
	}
	if len(rs) == 0 {
		return
	}
	if _, err := s.store.ImportReceipts(chatJ.String(), rs); err != nil {
		b.log.Warnf("history receipts %s: %v", chatJ, err)
	}
}

// receiptTime converts a history receipt timestamp (Unix seconds; values
// that only make sense as milliseconds are accepted too) to a time; zero
// for none.
func receiptTime(v int64) time.Time {
	switch {
	case v <= 0:
		return time.Time{}
	case v > 1e11: // beyond year 5138 in seconds: milliseconds
		return time.UnixMilli(v)
	}
	return time.Unix(v, 0)
}
