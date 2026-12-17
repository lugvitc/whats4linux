package backend

import (
	"fmt"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func (b *Backend) groupNotice(chat, action, actor string, at time.Time, text string) {
	id := fmt.Sprintf("group-notice:%d:%s:%s", at.UnixNano(), action, actor)
	b.saveGroupNotice(chat, id, actor, at, text)
}

func (b *Backend) saveGroupNotice(chat, id, actor string, at time.Time, text string) {
	if chat == "" || id == "" || at.IsZero() || text == "" {
		return
	}
	m := model.Message{ID: id, ChatID: chat,
		SenderID: actor, At: at, Kind: model.KindGroupNotice, Text: text, Status: model.StatusSent}
	b.prepareChat(chat)
	seq, inserted, err := b.st().SaveMessageIfAbsent(m)
	if err != nil {
		b.log.Warnf("save group notice %s: %v", chat, err)
		return
	}
	if !inserted {
		return
	}
	m.Seq = seq
	b.warnIf(b.touchChat(m, false), "touch chat", m)
	b.publish(model.Event{Type: model.EventNewMessage, ChatID: chat, Message: &m})
}

func (b *Backend) groupNoticeName(j types.JID) string {
	if j.IsEmpty() {
		return "Someone"
	}
	if b.self().has(j) {
		return "You"
	}
	m := b.participantName(b.canon(j), types.GroupParticipant{LID: j})
	if m.Name != "" {
		return strings.ToValidUTF8(m.Name, "�")
	}
	if m.Phone != "" {
		return m.Phone
	}
	return "Someone"
}

func disappearingLabel(seconds uint32) string {
	switch seconds {
	case 0:
		return "off"
	case 86400:
		return "24 hours"
	case 604800:
		return "7 days"
	case 7776000:
		return "90 days"
	default:
		return "After reading"
	}
}

func groupSettingValue(node *waBinary.Node) string {
	if raw, ok := node.Content.([]byte); ok {
		return string(raw)
	}
	return node.AttrGetter().OptionalString("value")
}

func (b *Backend) directTimerNotice(v *events.Message) {
	p := unwrapMessage(v.Message).GetProtocolMessage()
	if p == nil || p.GetType() != waE2E.ProtocolMessage_EPHEMERAL_SETTING || !isDirect(b.canon(v.Info.Chat)) {
		return
	}
	by := "You"
	if !v.Info.IsFromMe {
		by = b.groupNoticeName(b.canon(v.Info.Sender))
	}
	label := disappearingLabel(uint32(p.GetEphemeralExpiration()))
	text := by + " set disappearing messages to " + label
	if label == "off" {
		text = by + " turned off disappearing messages"
	}
	b.groupNotice(b.canon(v.Info.Chat).String(), "timer", b.canon(v.Info.Sender).String(), v.Info.Timestamp, text)
}

func (b *Backend) groupInfoNotices(v *events.GroupInfo, admin bool) {
	id := v.JID.ToNonAD().String()
	chat, _ := b.st().Chat(id)
	at := v.Timestamp
	actor := ""
	if v.Sender != nil {
		actor = b.canon(*v.Sender).String()
	}
	by := "Someone"
	if v.Sender != nil {
		by = b.groupNoticeName(*v.Sender)
	}
	var added []string
	for _, j := range v.Join {
		who := b.groupNoticeName(j)
		switch {
		case v.JoinReason == "invite":
			b.groupNotice(id, "join", b.canon(j).String(), at, who+" joined using this group's invite link")
		case v.JoinReason == "community":
			b.groupNotice(id, "join", b.canon(j).String(), at, who+" joined from the community")
		case v.Sender == nil || j.ToNonAD() == v.Sender.ToNonAD():
			b.groupNotice(id, "join", b.canon(j).String(), at, who+" joined the group")
		default:
			if b.self().has(j) {
				who = "you"
			}
			added = append(added, who)
		}
	}
	if len(added) > 0 {
		list := strings.Join(added, ", ")
		if len(added) > 1 {
			list = strings.Join(added[:len(added)-1], ", ") + " and " + added[len(added)-1]
		}
		b.groupNotice(id, "added", actor, at, by+" added "+list)
	}
	for _, j := range v.Leave {
		who := b.groupNoticeName(j)
		text := who + " left"
		if chat.IsParent && b.self().has(j) {
			text = "You left the community"
		}
		if v.Sender != nil && j.ToNonAD() != v.Sender.ToNonAD() {
			text = by + " removed " + who
			if b.self().has(j) {
				text = "You were removed"
			}
		}
		b.groupNotice(id, "leave", b.canon(j).String(), at, text)
	}
	if v.Delete != nil && chat.IsParent {
		b.groupNotice(id, "deactivated", actor, at, "This community was deactivated")
	}
	for _, j := range v.Promote {
		if admin || b.self().has(j) {
			text := b.groupNoticeName(j) + " is now an admin"
			if b.self().has(j) {
				text = "You're now an admin"
			}
			b.groupNotice(id, "promote", b.canon(j).String(), at, text)
		}
	}
	for _, j := range v.Demote {
		if admin || b.self().has(j) {
			text := b.groupNoticeName(j) + " is no longer an admin"
			if b.self().has(j) {
				text = "You're no longer an admin"
			}
			b.groupNotice(id, "demote", b.canon(j).String(), at, text)
		}
	}
	if v.Name != nil {
		old := b.storedName(id)
		text := by + " changed the group name to “" + validUTF8(v.Name.Name) + "”"
		if old != "" {
			text = by + " changed the group name from “" + old + "” to “" + validUTF8(v.Name.Name) + "”"
		}
		b.groupNotice(id, "name", actor, at, text)
	}
	if v.Topic != nil {
		text := by + " changed the group description"
		if v.Topic.TopicDeleted || v.Topic.Topic == "" {
			text = by + " removed the group description"
		}
		b.groupNotice(id, "description", actor, at, text)
	}
	if v.NewInviteLink != nil {
		b.groupNotice(id, "invite", actor, at, by+" reset this group's invite link")
	}
	if v.Link != nil {
		b.groupNotice(id, "community-link", actor, at, by+" added this group to the community")
	}
	if v.Unlink != nil {
		b.groupNotice(id, "community-unlink", actor, at, "This group was removed from the community")
	}
	if v.Ephemeral != nil {
		text := by + " turned off disappearing messages"
		if v.Ephemeral.IsEphemeral {
			label := disappearingLabel(v.Ephemeral.DisappearingTimer)
			text = fmt.Sprintf("%s set disappearing messages to %s", by, label)
		}
		b.groupNotice(id, "timer", actor, at, text)
	}
	if v.Locked != nil {
		text := by + " changed this group's settings to allow all participants to edit this group's info"
		if v.Locked.IsLocked {
			text = by + " changed this group's settings to allow only admins to edit this group's info"
		}
		b.groupNotice(id, "locked", actor, at, text)
	}
	if v.Announce != nil {
		text := by + " changed this group's settings to allow all participants to send messages to this group"
		if v.Announce.IsAnnounce {
			text = by + " changed this group's settings to allow only admins to send messages to this group"
		}
		b.groupNotice(id, "announce", actor, at, text)
	}
	if v.MembershipApprovalMode != nil {
		text := by + " turned off admin approval to join this group"
		if v.MembershipApprovalMode.IsJoinApprovalRequired {
			text = by + " turned on admin approval to join this group"
		}
		b.groupNotice(id, "approval", actor, at, text)
	}
	for _, node := range v.UnknownChanges {
		if node == nil {
			continue
		}
		switch node.Tag {
		case "member_add_mode":
			text := ""
			switch groupSettingValue(node) {
			case string(types.GroupMemberAddModeAdmin):
				text = by + " changed this group's setting to allow only admins to add others to this group"
			case string(types.GroupMemberAddModeAllMember):
				text = by + " changed this group's setting to allow all members to add others to this group"
			}
			b.groupNotice(id, "member-add-mode", actor, at, text)
		case "member_share_group_history_mode":
			text := ""
			switch groupSettingValue(node) {
			case "admin", "admin_share", "admin_only":
				text = by + " changed this group's settings to allow only admins to send message history to new members"
			case "all", "all_member", "all_member_share":
				text = by + " changed this group's settings to allow all members to send message history to new members"
			}
			b.groupNotice(id, "history-sharing", actor, at, text)
		}
	}
}
