package model

import "context"

type GroupSettings struct {
	AdminEditOnly, AdminSendOnly, AdminAddOnly, ApproveNewMembers bool
}

type NewGroup struct {
	Name     string
	Members  []string
	Settings GroupSettings
}

type GroupAction int

const (
	RenameGroup GroupAction = iota + 1
	DescribeGroup
	ChangeGroupPicture
	RemoveGroupPicture
	AddMembers
	RemoveMember
	PromoteMember
	DemoteMember
	RestrictEditing
	RestrictSending
	RestrictAdding
	RequireApproval
	ApproveMember
	RejectMember
)

type GroupChange struct {
	Action  GroupAction
	Text    string
	Photo   []byte // square JPEG
	Enabled bool
	Members []string
}

func (g GroupInfo) CanManage(action GroupAction) bool {
	if !g.SelfIsMember || g.IsParent || g.IsDefaultSub {
		return false
	}
	switch action {
	case RenameGroup, DescribeGroup, ChangeGroupPicture, RemoveGroupPicture:
		return g.SelfIsAdmin || !g.Locked
	case AddMembers:
		return g.SelfIsAdmin || !g.AdminAddOnly
	case RemoveMember, PromoteMember, DemoteMember, RestrictEditing, RestrictSending, RestrictAdding,
		RequireApproval, ApproveMember, RejectMember:
		return g.SelfIsAdmin
	default:
		return false
	}
}

// GroupManager manages ordinary groups, including community subgroups.
// A nonzero failure count reports individual adds refused by WhatsApp.
type GroupManager interface {
	CreateGroup(context.Context, NewGroup) (chat Chat, failed int, err error)
	ChangeGroup(context.Context, string, GroupChange) (failed int, err error)
	GroupInviteLink(ctx context.Context, id string, reset bool) (string, error)
	GroupRequests(context.Context, string) ([]Member, error)
}

type SharedGroups interface {
	GroupsInCommon(context.Context, string) ([]Chat, error)
}

// GroupMemberHistory lists recent membership notices available on this device.
type GroupMemberHistory interface {
	GroupMemberChanges(context.Context, string) ([]Message, error)
}
