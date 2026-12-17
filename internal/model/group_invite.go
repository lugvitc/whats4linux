package model

import (
	"context"
	"net/url"
	"regexp"
	"strings"
)

// GroupInvite describes the destination shown before a user confirms.
// Code is empty for joins through a community. Never persist or log it.
type GroupInvite struct {
	Group                  CommunityGroup
	ParentJID, Code, Topic string
	IsCommunity            bool
}

type GroupJoinService interface {
	PreviewGroupInvite(ctx context.Context, code string) (GroupInvite, error)
	JoinGroup(ctx context.Context, invite GroupInvite) (pending bool, err error)
	CancelJoinRequest(ctx context.Context, jid string) error
}

var inviteCode = regexp.MustCompile("^[A-Za-z0-9]{22}$")

// GroupInviteCode extracts a token from a pasted link or a bare invite code.
// Only explicit paste input may accept a bare code.
func GroupInviteCode(raw string, allowCode bool) string {
	raw = strings.TrimSpace(raw)
	if allowCode && inviteCode.MatchString(raw) {
		return raw
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || !strings.EqualFold(u.Host, "chat.whatsapp.com") {
		return ""
	}
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	code := strings.TrimPrefix(strings.TrimPrefix(path, "/"), "invite/")
	if !inviteCode.MatchString(code) {
		return ""
	}
	return code
}
