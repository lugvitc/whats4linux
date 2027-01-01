package gtkui

import (
	"context"
	"errors"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

const joinPanelID = "group-join"

func openChatLink(h *Host, url string, external func(string)) {
	if openCallLink(h, url) {
		return
	}
	code := model.GroupInviteCode(url, false)
	if _, ok := h.Backend().(model.GroupJoinService); code != "" && ok {
		showGroupJoin(h, model.GroupInvite{Code: code}, nil)
		return
	}
	external(url)
}

func groupJoinAction(v model.GroupInvite) string {
	switch {
	case v.Group.IsJoined:
		if v.IsCommunity {
			return i18n.T("Open community")
		}
		return i18n.T("Open chat")
	case v.Group.Pending:
		return i18n.T("Cancel request")
	case v.Group.ApprovalRequired:
		return i18n.T("Request to join")
	case v.IsCommunity:
		return i18n.T("Join community")
	default:
		return i18n.T("Join group")
	}
}

func joinProblem(err error) string {
	switch {
	case errors.Is(err, model.ErrExpired), errors.Is(err, model.ErrNotFound):
		return i18n.T("This invite is no longer available. Ask an admin for a new link.")
	case errors.Is(err, model.ErrNotAllowed):
		return i18n.T("WhatsApp couldn’t complete this request. Check with a group admin.")
	case errors.Is(err, model.ErrInvalid):
		return i18n.T("Couldn’t verify this group. Check the link and try again.")
	default:
		return i18n.T("Couldn’t reach WhatsApp. Check your connection and try again.")
	}
}

type joinPanel struct {
	h       *Host
	service model.GroupJoinService
	ctx     context.Context
	home    *communityHome
	invite  model.GroupInvite
	body    *gtk.Box
	entry   *gtk.Entry
	status  *gtk.Label
	action  *gtk.Button
	busy    bool
}

// All entry points share the same confirmation boundary. Opening a link
// only loads its preview. No membership action runs on entry activation.
func showGroupJoin(h *Host, v model.GroupInvite, home *communityHome) *joinPanel {
	svc, ok := h.Backend().(model.GroupJoinService)
	if !ok {
		h.Toast(i18n.T(communityJoinToast))
		return nil
	}
	ctx, cancel := context.WithCancel(ctxOf(h.Context()))
	p := &joinPanel{h: h, service: svc, invite: v, home: home, ctx: ctx}
	p.body = gtk.NewBox(gtk.OrientationVertical, 14)
	p.body.AddCSSClass("community-form")
	p.status = tabStatusLabel("")
	p.entry = gtk.NewEntry()
	p.entry.SetPlaceholderText(i18n.T("Paste invite link or code"))
	p.entry.SetMaxLength(2048)
	p.entry.SetText(v.Code)
	p.action = tabButton(i18n.T("Preview"), p.submit)
	p.entry.ConnectActivate(func() {
		if p.invite.Group.JID == "" {
			p.submit()
		}
	})
	p.body.Append(p.entry)
	p.body.Append(p.status)
	p.body.Append(p.action)
	title := "Join via link"
	if home != nil {
		title = "Group info"
	}
	h.OpenSidePanel(SidePanel{ID: joinPanelID, Title: title, Body: p.body, OnClose: cancel})
	switch {
	case v.Group.JID != "":
		p.preview(v)
	case v.Code != "":
		p.submit()
	default:
		p.entry.GrabFocus()
	}
	return p
}

func (p *joinPanel) preview(v model.GroupInvite) {
	p.invite = v
	p.entry.SetVisible(false)
	p.entry.SetText("")
	g := v.Group
	name := communityGroupTitle(g)
	hero := gtk.NewBox(gtk.OrientationVertical, 0)
	hero.AddCSSClass("community-hero")
	var avatar *squareAvatar
	if v.IsCommunity {
		avatar = newSquareAvatar(p.h, g.JID, name, communityHeroAvatar)
	} else {
		avatar = newRoundGroupAvatar(p.h, g.JID, name, communityHeroAvatar)
	}
	avatar.root.SetHAlign(gtk.AlignCenter)
	hero.Append(avatar.root)
	avatar.hydrate(newAvatarPool(p.h.Context(), p.ctx))
	label := tabStatusLabel(name)
	label.AddCSSClass("community-hero-name")
	hero.Append(label)
	for _, line := range []string{communityMembersLabel(g.MemberCount), v.Topic} {
		if line != "" {
			sub := tabStatusLabel(line)
			sub.AddCSSClass("community-hero-subtitle")
			hero.Append(sub)
		}
	}
	p.body.Prepend(hero)
	text := ""
	switch {
	case g.IsJoined:
		text = i18n.T("You’re already a member.")
	case g.Pending:
		text = i18n.T("Your request is waiting for admin approval.")
	case g.ApprovalRequired:
		text = i18n.T("A group admin must approve your request before you can join.")
	case !v.IsCommunity:
		text = i18n.T("Group members may see your phone number when you join.")
	}
	p.status.SetText(text)
	p.action.SetLabel(groupJoinAction(v))
}

func (p *joinPanel) submit() {
	if p.busy || p.ctx.Err() != nil {
		return
	}
	v := p.invite
	lookup := v.Group.JID == ""
	switch {
	case lookup:
		v.Code = model.GroupInviteCode(p.entry.Text(), true)
		if v.Code == "" {
			p.status.SetText(i18n.T("Enter a valid WhatsApp group invite link or code."))
			return
		}
		p.status.SetText(i18n.T("Checking invite…"))
	case v.Group.IsJoined:
		p.open(v)
		return
	case v.Group.Pending:
		p.status.SetText(i18n.T("Cancelling request…"))
	default:
		p.status.SetText(i18n.T("Joining…"))
	}
	p.busy = true
	p.action.SetSensitive(false)
	p.entry.SetSensitive(false)
	c := p.h.Context()
	go func() {
		ctx, cancel := context.WithTimeout(p.ctx, tabLoadTimeout)
		defer cancel()
		var err error
		var pending bool
		switch {
		case lookup:
			v, err = p.service.PreviewGroupInvite(ctx, v.Code)
		case v.Group.Pending:
			err = p.service.CancelJoinRequest(ctx, v.Group.JID)
		default:
			pending, err = p.service.JoinGroup(ctx, v)
		}
		c.Post(func() {
			if p.ctx.Err() != nil {
				return
			}
			p.busy = false
			p.action.SetSensitive(true)
			p.entry.SetSensitive(true)
			switch {
			case err != nil:
				p.status.SetText(joinProblem(err))
			case lookup:
				p.preview(v)
			case v.Group.Pending || pending:
				p.h.CloseSidePanel(joinPanelID)
				if pending {
					p.h.Toast(i18n.T("Request sent. Waiting for admin approval."))
				} else {
					p.h.Toast(i18n.T("Request cancelled"))
				}
			default:
				p.open(v)
			}
		})
	}()
}

func (p *joinPanel) open(v model.GroupInvite) {
	p.h.CloseSidePanel(joinPanelID)
	g := v.Group
	g.IsJoined = true
	switch {
	case v.IsCommunity:
		returnToCommunity(p.h, model.Community{JID: g.JID, Name: g.Name})
	case p.home != nil:
		if p.home.closed {
			p.h.Toast(i18n.T("Joined group"))
		} else {
			p.home.openGroup(g)
		}
	default:
		p.h.SelectChatWith(communityGroupChat(v.ParentJID, g))
	}
}

func joinRowLabel(g model.CommunityGroup) string {
	if g.Pending {
		return i18n.T("Request sent")
	}
	if !g.ApprovalRequired && g.MemberCount > 0 {
		return communityMembersLabel(g.MemberCount)
	}
	return groupJoinAction(model.GroupInvite{Group: g})
}
