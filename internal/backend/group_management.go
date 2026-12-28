package backend

import (
	"bytes"
	"context"
	"image/jpeg"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

type groupWriter interface {
	SetGroupName(context.Context, types.JID, string) error
	SetGroupTopic(context.Context, types.JID, string, string, string) error
	SetGroupPhoto(context.Context, types.JID, []byte) (string, error)
	SetGroupLocked(context.Context, types.JID, bool) error
	SetGroupAnnounce(context.Context, types.JID, bool) error
	SetGroupMemberAddMode(context.Context, types.JID, types.GroupMemberAddMode) error
	SetGroupJoinApprovalMode(context.Context, types.JID, bool) error
	UpdateGroupParticipants(context.Context, types.JID, []types.JID, whatsmeow.ParticipantChange) ([]types.GroupParticipant, error)
	GetGroupRequestParticipants(context.Context, types.JID) ([]types.GroupParticipantRequest, error)
	UpdateGroupRequestParticipants(context.Context, types.JID, []types.JID, whatsmeow.ParticipantRequestChange) ([]types.GroupParticipant, error)
	GetGroupInviteLink(context.Context, types.JID, bool) (string, error)
}

var _ groupWriter = waAdapter{}
var _ model.GroupManager = (*Backend)(nil)

func addMode(restrict bool) types.GroupMemberAddMode {
	if restrict {
		return types.GroupMemberAddModeAdmin
	}
	return types.GroupMemberAddModeAllMember
}

func groupTargets(ids []string, self selfIDs) ([]types.JID, error) {
	if len(ids) < 1 || len(ids) > 1023 {
		return nil, model.ErrInvalid
	}
	seen := map[types.JID]bool{}
	var js []types.JID
	for _, id := range ids {
		j, err := parseUserJID(id)
		if err != nil || self.has(j) || seen[j] {
			return nil, model.ErrInvalid
		}
		seen[j] = true
		js = append(js, j)
	}
	return js, nil
}

func refused(ps []types.GroupParticipant) int {
	n := 0
	for _, p := range ps {
		if p.Error != 0 || p.AddRequest != nil {
			n++
		}
	}
	return n
}

func (b *Backend) CreateGroup(ctx context.Context, g model.NewGroup) (model.Chat, int, error) {
	name := strings.TrimSpace(g.Name)
	if blankName(name) || utf8.RuneCountInString(name) > 25 {
		return model.Chat{}, 0, model.ErrInvalid
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.Chat{}, 0, err
	}
	defer done()
	s := b.cur()
	c, err := b.loggedIn()
	if err != nil {
		return model.Chat{}, 0, err
	}
	w, ok := c.(communityWriter)
	if !ok {
		return model.Chat{}, 0, model.ErrUnsupported
	}
	targets, err := groupTargets(g.Members, b.self())
	if err != nil {
		return model.Chat{}, 0, err
	}
	req := whatsmeow.ReqCreateGroup{Name: name, Participants: targets, MemberAddMode: addMode(g.Settings.AdminAddOnly)}
	req.IsAnnounce = g.Settings.AdminSendOnly
	req.IsLocked = g.Settings.AdminEditOnly
	req.IsJoinApprovalRequired = g.Settings.ApproveNewMembers
	info, err := w.CreateGroup(ctx, req)
	if err != nil {
		return model.Chat{}, 0, err
	}
	if info == nil || info.JID.IsEmpty() || info.JID.Server != types.GroupServer {
		return model.Chat{}, 0, model.ErrInvalid
	}
	if s != b.cur() {
		return model.Chat{}, 0, ErrClosed
	}
	id := info.JID.String()
	joinedOf(s).set(id, true)
	b.storeGroup(id, name, types.EmptyJID, false, false)
	b.publish(model.Event{Type: model.EventChatListRefresh})
	return model.Chat{ID: id, Name: name, Kind: model.ChatGroup}, refused(info.Participants), nil
}

func (b *Backend) groupWriterFor(ctx context.Context, id string, action model.GroupAction) (groupWriter, types.JID, model.GroupInfo, error) {
	j, err := parseGroupJID(id)
	if err != nil {
		return nil, j, model.GroupInfo{}, err
	}
	c, err := b.loggedIn()
	if err != nil {
		return nil, j, model.GroupInfo{}, err
	}
	w, ok := c.(groupWriter)
	if !ok {
		return nil, j, model.GroupInfo{}, model.ErrUnsupported
	}
	info, err := b.GroupDetails(ctx, id)
	if err == nil && !info.CanManage(action) {
		err = model.ErrNotAllowed
	}
	return w, j, info, err
}

func (b *Backend) ChangeGroup(ctx context.Context, id string, change model.GroupChange) (int, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return 0, err
	}
	defer done()
	s := b.cur()
	w, j, g, err := b.groupWriterFor(ctx, id, change.Action)
	if err != nil {
		return 0, err
	}
	text := strings.TrimSpace(change.Text)
	var results []types.GroupParticipant
	switch change.Action {
	case model.RenameGroup:
		if blankName(text) || utf8.RuneCountInString(text) > 25 {
			return 0, model.ErrInvalid
		}
		err = w.SetGroupName(ctx, j, text)
	case model.DescribeGroup:
		if utf8.RuneCountInString(text) > 2048 {
			return 0, model.ErrInvalid
		}
		err = w.SetGroupTopic(ctx, j, "", "", text)
	case model.ChangeGroupPicture, model.RemoveGroupPicture:
		var photo []byte
		if change.Action == model.ChangeGroupPicture {
			photo = change.Photo
			config, e := jpeg.DecodeConfig(bytes.NewReader(photo))
			if e != nil || config.Width != config.Height || config.Width < 192 || len(photo) > 5<<20 {
				return 0, model.ErrInvalid
			}
		}
		_, err = w.SetGroupPhoto(ctx, j, photo)
	case model.RestrictEditing:
		err = w.SetGroupLocked(ctx, j, change.Enabled)
	case model.RestrictSending:
		err = w.SetGroupAnnounce(ctx, j, change.Enabled)
	case model.RestrictAdding:
		err = w.SetGroupMemberAddMode(ctx, j, addMode(change.Enabled))
	case model.RequireApproval:
		err = w.SetGroupJoinApprovalMode(ctx, j, change.Enabled)
	case model.ApproveMember, model.RejectMember, model.AddMembers, model.RemoveMember, model.PromoteMember, model.DemoteMember:
		targets, e := groupTargets(change.Members, b.self())
		bulk := change.Action == model.AddMembers || change.Action == model.PromoteMember || change.Action == model.DemoteMember
		if e != nil || (!bulk && len(targets) != 1) {
			return 0, model.ErrInvalid
		}
		if change.Action == model.RejectMember || change.Action == model.ApproveMember {
			op := whatsmeow.ParticipantChangeApprove
			if change.Action == model.RejectMember {
				op = whatsmeow.ParticipantChangeReject
			}
			results, err = w.UpdateGroupRequestParticipants(ctx, j, targets, op)
		} else {
			op := whatsmeow.ParticipantChangeAdd
			if change.Action != model.AddMembers {
				// Validate the entire selection before sending a role change.
				// A phone JID and its LID can refer to the same member.
				eligible := make(map[string]bool, len(g.Members))
				for _, m := range g.Members {
					eligible[m.JID] = !m.IsSuperAdmin && m.JID != g.OwnerJID
				}
				for _, j := range targets {
					target := b.canon(j).String()
					if !eligible[target] || b.self().has(b.canon(j)) {
						return 0, model.ErrNotAllowed
					}
					delete(eligible, target)
				}
				switch change.Action {
				case model.RemoveMember:
					op = whatsmeow.ParticipantChangeRemove
				case model.PromoteMember:
					op = whatsmeow.ParticipantChangePromote
				case model.DemoteMember:
					op = whatsmeow.ParticipantChangeDemote
				}
			}
			results, err = w.UpdateGroupParticipants(ctx, j, targets, op)
		}
	default:
		return 0, model.ErrInvalid
	}
	if err != nil {
		return 0, err
	}
	if s != b.cur() {
		return 0, ErrClosed
	}
	if change.Action == model.RenameGroup {
		b.storeGroupName(id, text)
		b.publishChatUpdate(id)
	}
	if change.Action == model.ChangeGroupPicture || change.Action == model.RemoveGroupPicture {
		b.refreshAvatar(id, change.Action == model.RemoveGroupPicture)
	}
	adminsOf(s).invalidate(id)
	if len(change.Members) > 0 {
		b.forgetSuggestions(s, id)
	}
	b.publish(model.Event{Type: model.EventGroupUpdate, ChatID: id})
	return refused(results), nil
}

func (b *Backend) GroupInviteLink(ctx context.Context, id string, reset bool) (string, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return "", err
	}
	defer done()
	w, j, _, err := b.groupWriterFor(ctx, id, model.RestrictAdding)
	if err != nil {
		return "", err
	}
	return w.GetGroupInviteLink(ctx, j, reset)
}

func (b *Backend) GroupRequests(ctx context.Context, id string) ([]model.Member, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	w, j, _, err := b.groupWriterFor(ctx, id, model.ApproveMember)
	if err != nil {
		return nil, err
	}
	requests, err := w.GetGroupRequestParticipants(ctx, j)
	if err != nil {
		return nil, err
	}
	var out []model.Member
	for _, r := range requests {
		m := b.memberName(r.JID)
		m.JID = r.JID.ToNonAD().String()
		out = append(out, m)
	}
	return out, nil
}

// The joined-group sync already loads membership. Never fan out one
// metadata request per group just to open a contact profile.
func (b *Backend) GroupsInCommon(ctx context.Context, id string) ([]model.Chat, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	j, err := parseUserJID(id)
	if err != nil {
		return nil, err
	}
	target := b.canon(j).String()
	cache := b.admins()
	cache.mu.Lock()
	defer cache.mu.Unlock()
	var groups []model.Chat
	for key, d := range cache.infos {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		g := d.info
		if !g.SelfIsMember || g.IsParent || g.IsDefaultSub {
			continue
		}
		if slices.ContainsFunc(g.Members, func(m model.Member) bool { return m.JID == target }) {
			groups = append(groups, model.Chat{ID: key, Name: g.Name, Kind: model.ChatGroup, ParentJID: g.ParentJID})
		}
	}
	slices.SortFunc(groups, func(a, b model.Chat) int { return strings.Compare(foldName(a.Name), foldName(b.Name)) })
	return groups, nil
}

// GroupMemberChanges reads locally synced leave/removal notices without
// paging the chat, changing unread state or asking for contact profiles.
func (b *Backend) GroupMemberChanges(ctx context.Context, id string) ([]model.Message, error) {
	if _, err := parseGroupJID(id); err != nil {
		return nil, err
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	st := b.st()
	cutoff := b.clock().AddDate(0, 0, -60)
	var out []model.Message
	var cursor *model.Cursor
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := st.GalleryMessages(id, []model.MessageKind{model.KindGroupNotice}, false, 100, cursor)
		if err != nil {
			return nil, err
		}
		for _, m := range page {
			if m.At.Before(cutoff) {
				return out, nil
			}
			if strings.HasPrefix(m.ID, "group-notice:") && strings.Contains(m.ID, ":leave:") {
				out = append(out, m)
			}
		}
		if len(page) < 100 {
			return out, nil
		}
		m := page[len(page)-1]
		cursor = &model.Cursor{At: m.At, ID: m.ID, Seq: m.Seq}
	}
}
