package backend

import (
	"strconv"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
)

// historyNotice reads WhatsApp's saved timeline stubs, which don't have a
// waE2E.Message and are therefore skipped by ParseWebMessage.
func (b *Backend) historyNotice(chat types.JID, web *waWeb.WebMessageInfo) (model.Message, bool) {
	key := web.GetKey()
	if web.GetMessage() != nil || validMessageID(key.GetID()) != nil || web.GetMessageTimestamp() == 0 || web.GetMessageStubType() == waWeb.WebMessageInfo_UNKNOWN {
		return model.Message{}, false
	}
	chat = b.canon(chat)
	if chat.IsEmpty() || (!isDirect(chat) && chat.Server != types.GroupServer) {
		return model.Message{}, false
	}
	params := web.GetMessageStubParameters()
	param := func(i int) string {
		if i < len(params) {
			return validUTF8(params[i])
		}
		return ""
	}
	name := func(s string) string {
		j, err := types.ParseJID(s)
		if err == nil && !j.IsEmpty() {
			return b.groupNoticeName(j)
		}
		if s == "" {
			return "Someone"
		}
		return validUTF8(s)
	}
	names := func() string {
		members := make([]string, 0, len(params))
		for _, p := range params {
			members = append(members, name(p))
		}
		if len(members) == 0 {
			return "Someone"
		}
		if len(members) == 1 {
			return members[0]
		}
		return strings.Join(members[:len(members)-1], ", ") + " and " + members[len(members)-1]
	}
	// Display names (including a contact literally named "You") are
	// not identities. Use the participant JID for self-only notices.
	firstIsSelf := func() bool {
		j, err := types.ParseJID(param(0))
		return err == nil && !j.IsEmpty() && b.self().has(j)
	}
	actor := key.GetParticipant()
	if actor == "" {
		actor = web.GetParticipant()
	}
	by := name(actor)
	if key.GetFromMe() {
		actor, by = b.ownJID(), "You"
	} else if actor == "" && chat.Server != types.GroupServer {
		by = name(chat.String())
	}
	text := ""
	kind := model.KindGroupNotice
	direct := false
	switch web.GetMessageStubType() {
	case waWeb.WebMessageInfo_GROUP_CREATE:
		text = by + " created this group"
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_ADD:
		text = by + " added " + names()
		if len(params) == 1 && firstIsSelf() {
			text = by + " added you"
		}
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_INVITE:
		text = name(param(0)) + " joined using this group's invite link"
		if firstIsSelf() {
			text = "You joined using this group's invite link"
		}
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_ADD_REQUEST_JOIN:
		text = name(param(0)) + " joined the group"
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_LINKED_GROUP_JOIN, waWeb.WebMessageInfo_GROUP_PARTICIPANT_JOINED_GROUP_AND_PARENT_GROUP:
		text = name(param(0)) + " joined from the community"
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_ACCEPT:
		text = name(param(0)) + " joined the group"
	case waWeb.WebMessageInfo_GROUP_MEMBERSHIP_JOIN_APPROVAL_REQUEST:
		text = name(param(0)) + " requested to join"
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_LEAVE:
		text = name(param(0)) + " left"
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_REMOVE:
		text = by + " removed " + name(param(0))
		if firstIsSelf() {
			text = "You were removed"
		}
	case waWeb.WebMessageInfo_GROUP_PARTICIPANT_PROMOTE, waWeb.WebMessageInfo_GROUP_PARTICIPANT_DEMOTE:
		if firstIsSelf() {
			if web.GetMessageStubType() == waWeb.WebMessageInfo_GROUP_PARTICIPANT_PROMOTE {
				text = "You're now an admin"
			} else {
				text = "You're no longer an admin"
			}
			break
		}
		_, admin, known := adminsOf(b.cur()).selfState(chat.String())
		if !known || !admin {
			return model.Message{}, false
		}
		if web.GetMessageStubType() == waWeb.WebMessageInfo_GROUP_PARTICIPANT_PROMOTE {
			text = name(param(0)) + " is now an admin"
		} else {
			text = name(param(0)) + " is no longer an admin"
		}
	case waWeb.WebMessageInfo_GROUP_CHANGE_SUBJECT:
		text = by + " changed the group name to “" + param(0) + "”"
		if param(1) != "" {
			text = by + " changed the group name from “" + param(1) + "” to “" + param(0) + "”"
		}
	case waWeb.WebMessageInfo_GROUP_CHANGE_ICON:
		text = by + " changed this group's icon"
	case waWeb.WebMessageInfo_GROUP_CHANGE_DESCRIPTION:
		text = by + " changed the group description"
		if param(0) == "" {
			text = by + " removed the group description"
		}
	case waWeb.WebMessageInfo_GROUP_CHANGE_INVITE_LINK:
		text = by + " reset this group's invite link"
	case waWeb.WebMessageInfo_CHANGE_EPHEMERAL_SETTING:
		direct = true
		secs, err := strconv.ParseUint(param(0), 10, 32)
		if err != nil {
			return model.Message{}, false
		}
		text = by + " updated the message timer to " + disappearingLabel(uint32(secs))
		if secs == 0 {
			text = by + " turned off disappearing messages"
		}
	case waWeb.WebMessageInfo_GROUP_CHANGE_RESTRICT:
		text = by + " changed this group's settings to allow only admins to edit this group's info"
		if param(0) == "false" || param(0) == "0" {
			text = by + " changed this group's settings to allow all participants to edit this group's info"
		}
	case waWeb.WebMessageInfo_GROUP_CHANGE_ANNOUNCE:
		text = by + " changed this group's settings to allow only admins to send messages to this group"
		if param(0) == "false" || param(0) == "0" {
			text = by + " changed this group's settings to allow all participants to send messages to this group"
		}
	case waWeb.WebMessageInfo_GROUP_MEMBERSHIP_JOIN_APPROVAL_MODE:
		text = by + " changed admin approval to join this group"
		if param(0) == "true" || param(0) == "1" {
			text = by + " turned on admin approval to join this group"
		} else if param(0) == "false" || param(0) == "0" {
			text = by + " turned off admin approval to join this group"
		}
	case waWeb.WebMessageInfo_GROUP_MEMBER_ADD_MODE:
		text = by + " changed who can add other members to this group"
		switch param(0) {
		case string(types.GroupMemberAddModeAdmin):
			text = by + " changed this group's setting to allow only admins to add others to this group"
		case string(types.GroupMemberAddModeAllMember):
			text = by + " changed this group's setting to allow all members to add others to this group"
		}
	case waWeb.WebMessageInfo_GROUP_CHANGE_RECENT_HISTORY_SHARING:
		text = by + " changed who can send message history to new members"
		switch param(0) {
		case "admin", "admin_share", "admin_only":
			text = by + " changed this group's settings to allow only admins to send message history to new members"
		case "all", "all_member", "all_member_share":
			text = by + " changed this group's settings to allow all members to send message history to new members"
		}
	case waWeb.WebMessageInfo_COMMUNITY_CREATE:
		text = by + " created this community"
	case waWeb.WebMessageInfo_COMMUNITY_LINK_PARENT_GROUP, waWeb.WebMessageInfo_COMMUNITY_LINK_SUB_GROUP, waWeb.WebMessageInfo_COMMUNITY_LINK_SIBLING_GROUP:
		text = by + " added this group to the community"
	case waWeb.WebMessageInfo_COMMUNITY_UNLINK_PARENT_GROUP, waWeb.WebMessageInfo_COMMUNITY_UNLINK_SUB_GROUP, waWeb.WebMessageInfo_COMMUNITY_UNLINK_SIBLING_GROUP:
		text = "This group was removed from the community"
	case waWeb.WebMessageInfo_GROUP_DEACTIVATED, waWeb.WebMessageInfo_COMMUNITY_PARENT_GROUP_DELETED:
		text = "This community was deactivated"
	case waWeb.WebMessageInfo_COMMUNITY_PARTICIPANT_PROMOTE:
		text = "You're now a community admin"
	case waWeb.WebMessageInfo_COMMUNITY_PARTICIPANT_DEMOTE:
		text = "You're no longer a community admin"
	case waWeb.WebMessageInfo_E2E_ENCRYPTED, waWeb.WebMessageInfo_E2E_ENCRYPTED_NOW:
		direct = true
		text = "Messages and calls are end-to-end encrypted. No one outside of this chat, not even WhatsApp, can read or listen to them."
	case waWeb.WebMessageInfo_E2E_IDENTITY_CHANGED:
		direct = true
		text = "Your security code with " + by + " changed"
	case waWeb.WebMessageInfo_INDIVIDUAL_CHANGE_NUMBER, waWeb.WebMessageInfo_GROUP_PARTICIPANT_CHANGE_NUMBER:
		direct = true
		text = by + " changed their phone number"
	case waWeb.WebMessageInfo_BLOCK_CONTACT:
		direct = true
		text = "You blocked this contact"
		if param(0) == "unblock" {
			text = "You unblocked this contact"
		}
	case waWeb.WebMessageInfo_DISAPPEARING_MODE:
		direct = true
		text = by + " uses a default timer for disappearing messages in new chats"
	case waWeb.WebMessageInfo_CHANGE_LIMIT_SHARING:
		direct = true
		switch param(0) {
		case "1", "true":
			text = by + " turned on advanced chat privacy"
		case "0", "false":
			text = by + " turned off advanced chat privacy"
		default:
			text = by + " changed advanced chat privacy"
		}
	case waWeb.WebMessageInfo_BIZ_MOVE_TO_CONSUMER_APP:
		direct = true
		text = "This business account has now registered as a standard account"
	case waWeb.WebMessageInfo_BLUE_MSG_CONSUMER_TO_SELF_FB_UNVERIFIED, waWeb.WebMessageInfo_BLUE_MSG_CONSUMER_TO_SELF_PREMISE_UNVERIFIED,
		waWeb.WebMessageInfo_BLUE_MSG_CONSUMER_TO_BSP_FB_UNVERIFIED, waWeb.WebMessageInfo_BLUE_MSG_CONSUMER_TO_BSP_PREMISE_UNVERIFIED:
		direct = true
		text = by + " is now using a business account"
	case waWeb.WebMessageInfo_BIZ_INTRO_TOP, waWeb.WebMessageInfo_BIZ_INTRO_BOTTOM:
		direct = true
		text = "This chat is with a business account"
	case waWeb.WebMessageInfo_BIZ_PRIVACY_MODE_INIT_FB, waWeb.WebMessageInfo_BIZ_PRIVACY_MODE_TO_FB:
		direct = true
		text = "This business uses a secure service from Meta to manage this chat"
	case waWeb.WebMessageInfo_CALL_MISSED_VOICE, waWeb.WebMessageInfo_CALL_MISSED_VIDEO:
		kind = model.KindCall
		if key.GetFromMe() {
			text = "Voice call\nNo answer"
			if web.GetMessageStubType() == waWeb.WebMessageInfo_CALL_MISSED_VIDEO {
				text = "Video call\nNo answer"
			}
			break
		}
		title := "Missed voice call"
		if web.GetMessageStubType() == waWeb.WebMessageInfo_CALL_MISSED_VIDEO {
			title = "Missed video call"
		}
		text = title + "\nClick to call back"
	default:
		return model.Message{}, false
	}
	if chat.Server != types.GroupServer && kind == model.KindGroupNotice && !direct {
		return model.Message{}, false
	}
	if strings.TrimSpace(text) == "" {
		return model.Message{}, false
	}
	sender := ""
	if j, err := types.ParseJID(actor); err == nil && !j.IsEmpty() {
		sender = b.canon(j).String()
	}
	m := model.Message{ID: key.GetID(), ChatID: chat.String(), SenderID: sender, FromMe: key.GetFromMe(),
		At: time.Unix(int64(web.GetMessageTimestamp()), 0), Kind: kind, Text: text, Status: model.StatusSent}
	return m, true
}
