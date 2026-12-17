package backend

import (
	"context"
	"errors"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

var _ model.GroupJoinService = (*Backend)(nil)

// Keep the protocol details here. JoinGroupWithLink returns the same JID
// for a pending request and a successful join, and GetSubGroups discards
// the approval mode and member count.
type groupJoinClient interface {
	readGroup(ctx context.Context, to types.JID, node waBinary.Node) (*waBinary.Node, error)
	writeGroup(ctx context.Context, to types.JID, node waBinary.Node) (*waBinary.Node, error)
}

var _ groupJoinClient = waAdapter{}

func (a waAdapter) readGroup(ctx context.Context, to types.JID, node waBinary.Node) (*waBinary.Node, error) {
	return a.DangerousInternals().SendGroupIQ(ctx, "get", to, node)
}
func (a waAdapter) writeGroup(ctx context.Context, to types.JID, node waBinary.Node) (*waBinary.Node, error) {
	return a.DangerousInternals().SendGroupIQ(ctx, "set", to, node)
}

func (b *Backend) joinClient() (groupJoinClient, error) {
	c, err := b.loggedIn()
	if err != nil {
		return nil, err
	}
	client, ok := c.(groupJoinClient)
	if !ok {
		return nil, model.ErrUnsupported
	}
	return client, nil
}

// Do not propagate raw invite stanzas (which may include private codes).
func joinError(err error) error {
	switch {
	case errors.Is(err, whatsmeow.ErrIQGone):
		return model.ErrExpired
	case errors.Is(err, whatsmeow.ErrIQNotAcceptable), errors.Is(err, whatsmeow.ErrIQNotFound):
		return model.ErrNotFound
	case errors.Is(err, whatsmeow.ErrIQForbidden), errors.Is(err, whatsmeow.ErrIQNotAllowed), errors.Is(err, whatsmeow.ErrIQResourceLimit):
		return model.ErrNotAllowed
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, context.Canceled):
		return context.Canceled
	default:
		return errors.New("group membership query failed")
	}
}

func inviteGroup(n waBinary.Node) (model.CommunityGroup, error) {
	a := n.AttrGetter()
	id := a.OptionalJIDOrEmpty("jid")
	if id.IsEmpty() {
		id = types.NewJID(a.String("id"), types.GroupServer)
	}
	if id.Server != types.GroupServer || id.User == "" || a.Error() != nil {
		return model.CommunityGroup{}, model.ErrInvalid
	}
	mode, hasMode := n.GetOptionalChildByTag("membership_approval_mode")
	state := mode.GetChildByTag("group_join")
	_, pending := n.GetOptionalChildByTag("membership_approval_request")
	_, ann := n.GetOptionalChildByTag("default_sub_group")
	return model.CommunityGroup{
		JID: id.String(), Name: validUTF8(a.OptionalString("subject")),
		MemberCount: a.OptionalInt("size"), IsAnnouncement: ann,
		ApprovalRequired: hasMode && state.AttrGetter().OptionalString("state") != "off",
		Pending:          pending,
	}, nil
}

func communitySubgroups(ctx context.Context, c waClient, parent types.JID) ([]CommunityGroup, error) {
	var groups []CommunityGroup
	if client, ok := c.(groupJoinClient); ok {
		resp, err := client.readGroup(ctx, parent, waBinary.Node{Tag: "sub_groups"})
		if err != nil {
			return nil, err
		}
		if resp == nil {
			return nil, model.ErrInvalid
		}
		subs, ok := resp.GetOptionalChildByTag("sub_groups")
		if !ok {
			return nil, model.ErrInvalid
		}
		for _, n := range subs.GetChildrenByTag("group") {
			g, err := inviteGroup(n)
			if err != nil {
				return nil, err
			}
			groups = append(groups, g)
		}
		return groups, nil
	}
	subs, err := c.GetSubGroups(ctx, parent)
	for _, sg := range subs {
		if sg != nil {
			groups = append(groups, CommunityGroup{JID: sg.JID.String(), Name: validUTF8(sg.Name), IsAnnouncement: sg.IsDefaultSubGroup})
		}
	}
	return groups, err
}

func inviteNode(code string) waBinary.Node {
	return waBinary.Node{Tag: "invite", Attrs: waBinary.Attrs{"code": code}}
}

func (b *Backend) PreviewGroupInvite(ctx context.Context, code string) (model.GroupInvite, error) {
	var v model.GroupInvite
	if code == "" || model.GroupInviteCode(code, true) != code {
		return v, model.ErrInvalid
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return v, err
	}
	defer done()
	client, err := b.joinClient()
	if err != nil {
		return v, err
	}
	resp, err := client.readGroup(ctx, types.GroupServerJID, inviteNode(code))
	if err != nil {
		return v, joinError(err)
	}
	if resp == nil {
		return v, model.ErrInvalid
	}
	n := resp.GetChildByTag("group")
	g, err := inviteGroup(n)
	if err != nil {
		return v, err
	}
	v.Code = code
	_, v.IsCommunity = n.GetOptionalChildByTag("parent")
	parent := n.GetChildByTag("linked_parent")
	if jid := parent.AttrGetter().OptionalJIDOrEmpty("jid"); !jid.IsEmpty() {
		v.ParentJID = jid.String()
	}
	if body, ok := n.GetChildByTag("description", "body").Content.([]byte); ok {
		v.Topic = strings.TrimSpace(validUTF8(string(body)))
	}
	set := joinedOf(b.cur())
	g.IsJoined, _ = set.state(g.JID)
	g.Pending = !g.IsJoined && (g.Pending || set.pendingRequest(g.JID))
	v.Group = g
	return v, nil
}

// Joining via the parent community requires a different IQ from an invite.
// A successful linked-group response can be an empty result IQ.
func joinTarget(v model.GroupInvite) (types.JID, waBinary.Node, error) {
	id, err := validCommunityJID(v.Group.JID)
	if err != nil {
		return types.EmptyJID, waBinary.Node{}, model.ErrInvalid
	}
	var parent types.JID
	if v.ParentJID != "" {
		parent, err = validCommunityJID(v.ParentJID)
		if err != nil || parent == id {
			return types.EmptyJID, waBinary.Node{}, model.ErrInvalid
		}
	}
	if v.Code != "" {
		if model.GroupInviteCode(v.Code, true) != v.Code {
			return types.EmptyJID, waBinary.Node{}, model.ErrInvalid
		}
		return types.GroupServerJID, inviteNode(v.Code), nil
	}
	if parent.IsEmpty() || v.IsCommunity {
		return types.EmptyJID, waBinary.Node{}, model.ErrInvalid
	}
	kind := "sub_group"
	if v.Group.IsAnnouncement {
		kind = "default_sub_group"
	}
	return parent, waBinary.Node{Tag: "join_linked_group", Attrs: waBinary.Attrs{"type": kind, "jid": id}}, nil
}

func (b *Backend) JoinGroup(ctx context.Context, v model.GroupInvite) (bool, error) {
	to, node, err := joinTarget(v)
	if err != nil {
		return false, err
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return false, err
	}
	defer done()
	client, err := b.joinClient()
	if err != nil {
		return false, err
	}
	id := v.Group.JID
	set := joinedOf(b.cur())
	if joined, _ := set.state(id); joined {
		return false, nil
	}
	if set.pendingRequest(id) {
		return true, nil
	}
	snap := set.snapshot()
	resp, err := client.writeGroup(ctx, to, node)
	if err != nil {
		return false, joinError(err)
	}
	if resp == nil || resp.Tag != "iq" || resp.Attrs["type"] != "result" {
		return false, model.ErrInvalid
	}
	result, pending := resp.GetOptionalChildByTag("membership_approval_request")
	if !pending {
		result = resp.GetChildByTag("group")
	}
	jid := result.AttrGetter().OptionalJIDOrEmpty("jid")
	if (!jid.IsEmpty() && jid.String() != id) || (v.Code != "" && jid.IsEmpty()) {
		return false, model.ErrInvalid
	}
	if pending {
		if !set.requestSince(id, snap) {
			return false, model.ErrNotAllowed
		}
	} else if set.setSince(id, true, snap) {
		adminsOf(b.cur()).invalidate(id)
		parent, _ := types.ParseJID(v.ParentJID)
		b.storeGroup(id, v.Group.Name, parent, v.IsCommunity, v.Group.IsAnnouncement)
		b.publish(model.Event{Type: model.EventChatListRefresh})
	} else if joined, _ := set.state(id); !joined {
		return false, model.ErrNotAllowed
	}
	b.publish(model.Event{Type: model.EventGroupUpdate, ChatID: id})
	return pending, nil
}

func (b *Backend) CancelJoinRequest(ctx context.Context, id string) error {
	group, err := validCommunityJID(id)
	if err != nil {
		return err
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	client, err := b.joinClient()
	if err != nil {
		return err
	}
	self := b.self()
	me := self.LID
	if me.IsEmpty() {
		me = self.PN
	}
	if me.IsEmpty() {
		return model.ErrNotAllowed
	}
	resp, err := client.writeGroup(ctx, group, waBinary.Node{
		Tag:     "cancel_membership_requests",
		Content: []waBinary.Node{{Tag: "participant", Attrs: waBinary.Attrs{"jid": me}}},
	})
	if err != nil {
		return joinError(err)
	}
	if resp == nil || resp.Tag != "iq" || resp.Attrs["type"] != "result" {
		return model.ErrInvalid
	}
	participant := resp.GetChildByTag("cancel_membership_requests", "participant")
	if !self.has(participant.AttrGetter().OptionalJIDOrEmpty("jid")) || participant.Attrs["error"] != nil || len(participant.GetChildren()) > 0 {
		return model.ErrNotAllowed
	}
	joinedOf(b.cur()).clearPending(id)
	b.publish(model.Event{Type: model.EventGroupUpdate, ChatID: id})
	return nil
}
