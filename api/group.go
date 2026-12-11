package api

import (
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/markdown"
	"github.com/lugvitc/whats4linux/internal/wa"
	"go.mau.fi/whatsmeow/types"
)

type Group struct {
	GroupName               string             `json:"group_name"`
	GroupTopic              string             `json:"group_topic,omitempty"`
	GroupTopicHTML          string             `json:"group_topic_html,omitempty"`
	IsGroupLock             bool               `json:"is_group_lock"` // whether the group info can only be edited by admins
	IsCommunityAnnouncement bool               `json:"is_community_announcement"`
	CanSend                 bool               `json:"can_send"`
	IsGroupAnnounce         bool               `json:"is_group_announce"` // whether only admins can send messages in the group
	GroupOwner              Contact            `json:"group_owner"`
	GroupCreatedAt          time.Time          `json:"group_created_at"`
	ParticipantCount        int                `json:"participant_count"`
	Participants            []GroupParticipant `json:"group_participants"`
}

type GroupParticipant struct {
	Contact Contact `json:"contact"`
	IsAdmin bool    `json:"is_admin"`
}

func (a *Api) FetchGroups() ([]wa.Group, error) {
	// Refresh local cache so community parent links stay current.
	if a.cw != nil {
		if err := a.cw.FetchAndStoreGroups(a.waClient); err != nil {
			log.Println("FetchGroups: cache refresh failed:", err)
		}
	}

	groups, err := a.waClient.GetJoinedGroups(a.ctx)
	if err != nil {
		return nil, err
	}

	var result []wa.Group
	for _, g := range groups {
		parentJID := ""
		if !g.LinkedParentJID.IsEmpty() {
			parentJID = g.LinkedParentJID.String()
		}
		result = append(result, wa.Group{
			JID:              g.JID.String(),
			Name:             g.Name,
			Topic:            g.Topic,
			OwnerJID:         g.OwnerJID.String(),
			ParticipantCount: len(g.Participants),
			ParentJID:        parentJID,
			IsParent:         g.IsParent,
			IsDefaultSub:     g.IsDefaultSubGroup,
		})
	}
	return result, nil
}

func (a *Api) GetGroupInfo(jidStr string) (Group, error) {
	if !strings.HasSuffix(jidStr, "@g.us") {
		return Group{}, fmt.Errorf("JID is not a group JID")
	}
	jid, err := types.ParseJID(jidStr)
	if err != nil {
		return Group{}, fmt.Errorf("Invalid JID: %w", err)
	}

	GroupInfo, err := a.waClient.GetGroupInfo(a.ctx, jid)

	if err != nil {
		return Group{}, err
	}

	var participants []GroupParticipant
	canSend := !GroupInfo.GroupAnnounce.IsAnnounce
	self := a.waClient.Store.GetJID().ToNonAD()
	selfLID := a.waClient.Store.GetLID().ToNonAD()
	for _, p := range GroupInfo.Participants {
		if (p.JID.ToNonAD() == self || p.JID.ToNonAD() == selfLID || p.PhoneNumber.ToNonAD() == self || p.LID.ToNonAD() == selfLID) && p.IsAdmin {
			canSend = true
		}
		lookupJID := p.JID
		if !p.PhoneNumber.IsEmpty() {
			lookupJID = p.PhoneNumber
		}
		contact, err := a.GetContact(lookupJID)
		if err != nil {
			contact = &Contact{JID: p.JID.String()}
		}
		if contact.PushName == "" {
			lid := p.LID
			if lid.IsEmpty() && p.JID.ActualAgent() == types.LIDDomain {
				lid = p.JID
			}
			if !lid.IsEmpty() {
				if known, err := a.waClient.Store.Contacts.GetContact(a.ctx, lid.ToNonAD()); err == nil {
					contact.PushName = contactPushName(known)
				}
			}
			if contact.PushName == "" {
				contact.PushName = p.DisplayName
			}
		}

		participants = append(participants, GroupParticipant{
			Contact: *contact,
			IsAdmin: p.IsAdmin,
		})
	}
	owner := &Contact{}
	if !GroupInfo.OwnerJID.IsEmpty() {
		if found, err := a.GetContact(GroupInfo.OwnerJID); err == nil {
			owner = found
		} else {
			owner.JID = GroupInfo.OwnerJID.String()
		}
	}
	return Group{
		GroupName:               GroupInfo.GroupName.Name,
		GroupTopic:              GroupInfo.GroupTopic.Topic,
		GroupTopicHTML:          markdown.MarkdownLinesToHTML(GroupInfo.GroupTopic.Topic),
		IsGroupLock:             GroupInfo.GroupLocked.IsLocked,
		IsGroupAnnounce:         GroupInfo.GroupAnnounce.IsAnnounce,
		IsCommunityAnnouncement: GroupInfo.IsDefaultSubGroup && GroupInfo.GroupAnnounce.IsAnnounce,
		CanSend:                 canSend,
		GroupOwner:              *owner,
		GroupCreatedAt:          GroupInfo.GroupCreated,
		ParticipantCount:        GroupInfo.ParticipantCount,
		Participants:            participants,
	}, nil
}

// Community participants may be LID JIDs while our device ID is a phone JID.
func (a *Api) isSelfGroupParticipant(participant, self types.JID) bool {
	if participant.ToNonAD() == self {
		return true
	}
	if participant.ActualAgent() == types.LIDDomain && a.waClient.Store.LIDs != nil {
		pn, err := a.waClient.Store.LIDs.GetPNForLID(a.ctx, participant)
		return err == nil && pn.ToNonAD() == self
	}
	return false
}
