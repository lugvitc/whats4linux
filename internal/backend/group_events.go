package backend

import (
	"context"
	"errors"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func init() {
	registerEventHook(groupEventHook)
	registerRevokeAuthorizer(adminMayRevoke)
}

// groupEventHook keeps the admin cache and the group rows current from
// live events (whatsmeow's event goroutine, local I/O only):
//   - *events.GroupInfo: participant changes update the admin cache (our
//     own removal marks us a non-member), a new name is stored
//     (EventChatUpdate), the cached details are invalidated and
//     EventGroupUpdate is published (Group set only when we were removed).
//   - *events.JoinedGroup: the group is stored and cached;
//     EventGroupUpdate (Group set) and EventChatListRefresh follow.
//   - *events.HistorySync: chat disappearing timers are stored.
//   - *events.Message: direct chat disappearing timers are stored, and a
//     revoke by someone whose admin rights are not cached is checked in
//     the background (deferAdminRevoke).
func groupEventHook(b *Backend, s *session, evt any) {
	switch v := evt.(type) {
	case *events.GroupInfo:
		b.onGroupInfo(s, v)
	case *events.JoinedGroup:
		b.onJoinedGroup(s, v)
	case *events.Picture:
		if v.JID.Server == types.GroupServer {
			by := b.groupNoticeName(v.Author)
			text := by + " changed this group's icon"
			if v.Remove {
				text = by + " removed this group's icon"
			}
			b.groupNotice(v.JID.ToNonAD().String(), "icon", b.canon(v.Author).String(), v.Timestamp, text)
		}
	case *events.IdentityChange:
		if !v.Implicit && isDirect(v.JID) {
			chat := b.canon(v.JID).String()
			b.groupNotice(chat, "security-code", chat, v.Timestamp, "Your security code with "+b.groupNoticeName(v.JID)+" changed")
		}
	case *events.HistorySync:
		for _, conv := range v.Data.GetConversations() {
			b.disappearingFromHistory(conv)
		}
	case *events.Message:
		if chat := b.canon(v.Info.Chat); b.trackDisappearing(chat, v.Message, v.Info.Timestamp) {
			b.publishChatUpdate(chat.String())
			b.directTimerNotice(v)
		}
		b.deferAdminRevoke(s, v)
	}
}

// jidForms returns the canonical and the raw form (without device) of
// each JID in js, skipping empty JIDs, so the admin cache knows a member by
// either.
func (b *Backend) jidForms(js []types.JID) []string {
	out := make([]string, 0, 2*len(js))
	for _, j := range js {
		if j.IsEmpty() {
			continue
		}
		c, r := b.canon(j).String(), j.ToNonAD().String()
		out = append(out, c)
		if r != c {
			out = append(out, r)
		}
	}
	return out
}

// canonStrings canonicalises js to strings, skipping empty JIDs.
func (b *Backend) canonStrings(js []types.JID) []string {
	out := make([]string, 0, len(js))
	for _, j := range js {
		if !j.IsEmpty() {
			out = append(out, b.canon(j).String())
		}
	}
	return out
}

func (b *Backend) onGroupInfo(s *session, v *events.GroupInfo) {
	if v.JID.Server != types.GroupServer || v.JID.User == "" {
		return
	}
	id := v.JID.ToNonAD().String()
	cache := adminsOf(s)
	self := b.self()
	selfStrs := append(self.strings(), b.canonStrings([]types.JID{self.PN, self.LID})...)
	cache.applyChange(id, b.jidForms(v.Promote), b.jidForms(v.Demote), b.jidForms(v.Join),
		b.jidForms(v.Leave), selfStrs...)
	_, selfAdmin, _ := cache.selfState(id)
	b.groupInfoNotices(v, selfAdmin)
	if e := v.Ephemeral; e != nil {
		secs := e.DisappearingTimer
		if !e.IsEphemeral {
			secs = 0
		}
		b.recordTimer(id, secs, v.Timestamp.Unix())
	}
	if v.Name != nil {
		if name := validUTF8(v.Name.Name); name != "" && name != b.storedName(id) {
			b.storeGroupName(id, name)
			b.publishChatUpdate(id)
		}
	}
	ev := model.Event{Type: model.EventGroupUpdate, ChatID: id}
	if hasSelf(v.Leave, self) || v.Delete != nil { // we were removed, left on another device, or it was deleted
		info := b.markGroupLeft(s, id)
		ev.Group = &info
	} else {
		if len(v.Join) > 0 || len(v.Leave) > 0 {
			b.forgetSuggestions(s, id)
		}
		cache.invalidate(id)
	}
	b.publish(ev)
	if len(v.Leave) > 0 {
		b.onMembersLeft(s, id, v.Leave)
	}
}

// hasSelf reports whether js contains one of our own JIDs.
func hasSelf(js []types.JID, self selfIDs) bool {
	for _, j := range js {
		if self.has(j) {
			return true
		}
	}
	return false
}

func (b *Backend) onJoinedGroup(s *session, v *events.JoinedGroup) {
	if v.JID.Server != types.GroupServer || v.JID.User == "" {
		return
	}
	id := v.JID.ToNonAD().String()
	b.storeGroup(id, v.Name, v.LinkedParentJID, v.IsParent, v.IsDefaultSubGroup)
	info := b.groupInfoFrom(&v.GroupInfo)
	info.JID = id
	info.SelfIsMember = true // we just joined, even if the list omits us
	b.cacheGroup(adminsOf(s), id, &v.GroupInfo, info)
	rosterCacheOf(s).put(id, rosterOf(&v.GroupInfo, info, b.clock()))
	b.publish(model.Event{Type: model.EventGroupUpdate, ChatID: id, Group: &info})
	b.publish(model.Event{Type: model.EventChatListRefresh})
	if v.Type == "new" {
		if v.IsParent && b.self().has(v.OwnerJID) {
			b.groupNotice(id, "created", "", v.GroupCreated, "You created this community")
			return
		}
		by := "Someone"
		if !v.OwnerJID.IsEmpty() {
			by = b.groupNoticeName(v.OwnerJID)
		}
		if v.OwnerJID.IsEmpty() && v.Sender != nil {
			by = b.groupNoticeName(*v.Sender)
		}
		b.groupNotice(id, "created", "", v.GroupCreated, by+" created this group")
	} else {
		text := "You joined the group"
		if v.IsParent {
			text = "You joined the community"
		}
		if v.Reason == "invite" {
			text = "You joined using this group's invite link"
		} else if v.Sender != nil && !b.self().has(*v.Sender) {
			text = b.groupNoticeName(*v.Sender) + " added you"
		}
		b.groupNotice(id, "joined", b.ownJID(), b.serverNow(), text)
	}
}

// adminMayRevoke is the revoke authorizer for groups: a revoke of someone
// else's message is allowed when the revoker is a cached admin (or super
// admin) of the group. Unknown admin rights refuse here; groupEventHook
// then checks them in the background (deferAdminRevoke).
func adminMayRevoke(b *Backend, chatJID, _, revoker string) bool {
	admin, _ := b.revokerAdmin(adminsOf(b.cur()), chatJID, revoker)
	return admin
}

// revokerAdmin looks revoker's admin rights in chatJID up in cache: our
// own JIDs use the cached self state, others their canonical JID.
func (b *Backend) revokerAdmin(cache *adminCache, chatJID, revoker string) (admin, known bool) {
	chat, err := types.ParseJID(chatJID)
	if err != nil || chat.Server != types.GroupServer {
		return false, true
	}
	r, err := types.ParseJID(revoker)
	if err != nil || r.IsEmpty() {
		return false, true
	}
	if b.self().has(r) {
		_, admin, known := cache.selfState(chatJID)
		return admin, known
	}
	for _, j := range []string{b.canon(r).String(), revoker} {
		a, k := cache.isAdmin(chatJID, j)
		if a {
			return true, true
		}
		known = known || k
	}
	return false, known
}

// deferAdminRevoke handles a live revoke the built-in handling refused
// because the revoker's admin rights were not cached: once per (chat,
// target) it fetches the group's details in the background and, if the
// revoker is an admin, applies the revoke (exactly once).
func (b *Backend) deferAdminRevoke(s *session, v *events.Message) {
	if v.Info.Chat.Server != types.GroupServer ||
		unwrapMessage(v.Message).GetProtocolMessage().GetType() != waE2E.ProtocolMessage_REVOKE {
		return // cheap filter: only group revokes are converted
	}
	c := convert(v.Info, v.Message, b.canon)
	if c.op != opRevoke {
		return
	}
	orig, err := b.st().Message(c.msg.ChatID, c.target)
	if err != nil || orig.Deleted || sameAuthor(orig, c.msg, b.canon) {
		return
	}
	if client, err := b.loggedIn(); err != nil || !connected(client) {
		return // nothing can be checked; a redelivered revoke may try again
	}
	cache := adminsOf(s)
	if _, known := b.revokerAdmin(cache, c.msg.ChatID, c.msg.SenderID); known {
		return
	}
	if !cache.claim(c.msg.ChatID, c.target) {
		return
	}
	c.raw = v
	b.startBackground(func() { b.checkAdminRevoke(s, cache, c) }) // refused only while closing
}

// checkAdminRevoke is deferAdminRevoke's background part. The revoke is
// applied under eventMu (write) so no event handler applies it at the same
// time; a check that could not decide (offline) releases the claim.
func (b *Backend) checkAdminRevoke(s *session, cache *adminCache, c converted) {
	chat, target := c.msg.ChatID, c.target
	if _, err := b.GroupDetails(b.ctx, chat); err != nil && !errors.Is(err, context.Canceled) {
		b.log.Debugf("admin revoke check %s: %v", chat, err)
	}
	admin, known := b.revokerAdmin(cache, chat, c.msg.SenderID)
	if !known {
		cache.release(chat, target)
		return
	}
	if !admin {
		return
	}
	b.eventMu.Lock()
	defer b.eventMu.Unlock()
	if b.isClosing() || b.cur() != s || s.isClosed() {
		return
	}
	orig, err := b.st().Message(chat, target)
	if err != nil || orig.Deleted {
		return
	}
	if err := b.st().MarkDeleted(chat, target); err != nil {
		b.log.Warnf("admin revoke %s/%s: %v", chat, target, err)
		return
	}
	b.runOpHooks(c, true)
	b.publish(model.Event{Type: model.EventMessageDeleted, ChatID: chat, MessageIDs: []string{target}})
	b.publishChatUpdate(chat)
}
