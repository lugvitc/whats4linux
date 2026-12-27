package gtkui

import (
	"context"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func (p *chatInfoPanel) manager() model.GroupManager {
	if p == nil || p.h == nil {
		return nil
	}
	svc, _ := p.h.Backend().(model.GroupManager)
	return svc
}

func (p *chatInfoPanel) canManage(action model.GroupAction) bool {
	return p != nil && !p.closed && p.group != nil && p.group.CanManage(action)
}

func (p *chatInfoPanel) changeGroup(c model.GroupChange, done func(bool)) {
	svc := p.manager()
	if svc == nil || !p.canManage(c.Action) {
		if done != nil {
			done(false)
		}
		return
	}
	id := p.chat.ID
	runInfoCall(p.h, func(ctx context.Context) groupResult {
		n, err := svc.ChangeGroup(ctx, id, c)
		return groupResult{failed: n, err: err}
	}, func(r groupResult) {
		if r.err != nil {
			p.h.Toast(i18n.T("Couldn’t update the group. Check your permissions and connection."))
		} else if r.failed > 0 {
			if c.Action == model.AddMembers {
				p.h.Toast(i18n.Tf("Couldn’t add %d people. Try sharing the invite link.", r.failed))
			} else {
				p.h.Toast(i18n.T("WhatsApp declined this change."))
			}
		}
		if !p.closed && done != nil {
			done(r.err == nil && (r.failed == 0 || r.failed < len(c.Members)))
		}
	})
}

func groupEditable(label *gtk.Label, button *gtk.Button) *gtk.Box {
	row := gtk.NewBox(gtk.OrientationHorizontal, 4)
	label.SetHExpand(true)
	row.Append(label)
	row.Append(button)
	return row
}

func (p *chatInfoPanel) editGroupText(description bool) {
	if !p.canManage(model.RenameGroup) {
		return
	}
	col := gtk.NewBox(gtk.OrientationVertical, 16)
	col.AddCSSClass("group-form")
	title := i18n.T("Group name")
	c := model.GroupChange{Action: model.RenameGroup}
	var read func() string
	if description {
		title = i18n.T("Group description")
		c.Action = model.DescribeGroup
		field := gtk.NewTextView()
		field.SetWrapMode(gtk.WrapWordChar)
		field.AddCSSClass("group-description")
		buf := field.Buffer()
		buf.SetText(p.group.Topic)
		read = func() string { return buf.Text(buf.StartIter(), buf.EndIter(), false) }
		col.Append(field)
	} else {
		entry := gtk.NewEntry()
		entry.SetText(p.group.Name)
		entry.AddCSSClass("calls-number")
		read = entry.Text
		col.Append(entry)
	}
	var submit *gtk.Button
	active := true
	submit = tabButton(i18n.T("Save"), func() {
		c.Text = strings.TrimSpace(read())
		limit := 25
		if description {
			limit = 2048
		}
		if len([]rune(c.Text)) > limit || (!description && c.Text == "") {
			p.h.Toast(i18n.Tf("Enter a valid value up to %d characters.", limit))
			return
		}
		submit.SetSensitive(false)
		p.changeGroup(c, func(ok bool) {
			if !active {
				return
			}
			submit.SetSensitive(true)
			if ok {
				p.nav.Pop()
			}
		})
	})
	col.Append(submit)
	p.nav.Push(title, vScrollable(col), func() { active = false })
}

type groupTools struct {
	p                                  *chatInfoPanel
	root                               *gtk.Box
	add, invite, permissions, requests *gtk.Button
}

func newGroupTools(p *chatInfoPanel) *groupTools {
	s := &groupTools{p: p, root: infoBlock()}
	s.permissions, _ = infoRowButton(iconSettingsLock, i18n.T("Group permissions"), false)
	s.permissions.ConnectClicked(p.permissionsPage)
	s.requests, _ = infoRowButton(iconNewGroup, i18n.T("Pending members"), false)
	s.requests.ConnectClicked(p.requestsPage)
	s.add = communityShortcut(i18n.T("Add member"), iconCallPerson, false, p.addMembersPage)
	s.invite = communityShortcut(i18n.T("Invite via link"), iconGalleryLink, false, p.invitePage)
	s.root.Append(s.permissions)
	s.root.Append(s.requests)
	s.root.Append(s.add)
	s.root.Append(s.invite)
	s.Refresh()
	return s
}

func (s *groupTools) Root() gtk.Widgetter { return s.root }
func (s *groupTools) Close()              {}
func (s *groupTools) Refresh() {
	admin := s.p.canManage(model.RestrictEditing)
	add := s.p.canManage(model.AddMembers)
	s.permissions.SetVisible(admin)
	s.requests.SetVisible(admin && s.p.group.ApproveNewMembers)
	s.invite.SetVisible(admin)
	s.add.SetVisible(add)
	s.root.SetVisible(add || admin)
}

func (p *chatInfoPanel) permissionsPage() {
	if !p.canManage(model.RestrictEditing) {
		return
	}
	g := p.group
	s := model.GroupSettings{AdminSendOnly: g.Announce, AdminEditOnly: g.Locked, AdminAddOnly: g.AdminAddOnly, ApproveNewMembers: g.ApproveNewMembers}
	col := gtk.NewBox(gtk.OrientationVertical, 12)
	col.AddCSSClass("group-form")
	groupPermissionRows(col, &s, p.changeGroup)
	p.nav.Push(i18n.T("Group permissions"), vScrollable(col), nil)
}

func (p *chatInfoPanel) addMembersPage() {
	if !p.canManage(model.AddMembers) {
		return
	}
	active := true
	var picker *groupPicker
	picker = newGroupPicker(p.h, p.group.Members, i18n.T("Add members"), func(ids []string) {
		showConfirm(p.h, confirmSpec{Title: i18n.T("Add members"), Body: i18n.Tf("Add the selected contacts to %s?", p.displayName()), Confirm: i18n.T("Add")}, func(ok, _ bool) {
			if !ok || !active {
				return
			}
			picker.root.SetSensitive(false)
			p.changeGroup(model.GroupChange{Action: model.AddMembers, Members: ids}, func(ok bool) {
				if !active {
					return
				}
				picker.root.SetSensitive(true)
				if ok {
					p.nav.Pop()
				}
			})
		})
	})
	p.nav.Push(i18n.T("Add members"), picker.root, func() { active = false; picker.dir.Hidden() })
	picker.search.GrabFocus()
}

func (r *memberRow) enableManagement(p *chatInfoPanel) {
	if p.manager() == nil {
		return
	}
	r.menu = headerMenuButton(iconMenu, i18n.T("Member options"), "header-button")
	pop := gtk.NewPopover()
	pop.AddCSSClass("chat-menu")
	pop.SetHasArrow(false)
	r.menu.SetPopover(pop)
	col := gtk.NewBox(gtk.OrientationVertical, 2)
	r.role = gtk.NewButton()
	r.role.AddCSSClass("member-option")
	r.role.ConnectClicked(func() {
		pop.Popdown()
		action := model.PromoteMember
		if r.member.IsAdmin {
			action = model.DemoteMember
		}
		p.confirmMember(r.member, action, r.role.Label())
	})
	col.Append(r.role)
	remove := gtk.NewButtonWithLabel(i18n.T("Remove from group"))
	remove.AddCSSClass("member-option")
	remove.ConnectClicked(func() {
		pop.Popdown()
		p.confirmMember(r.member, model.RemoveMember, remove.Label())
	})
	col.Append(remove)
	pop.SetChild(col)
	r.root.Append(r.menu)
}

func (r *memberRow) bindManagement(p *chatInfoPanel, m model.Member, self string) {
	if r.menu == nil {
		return
	}
	if r.member.JID != m.JID || r.member.IsAdmin != m.IsAdmin {
		r.menu.Popdown()
	}
	r.member = m
	if m.IsAdmin {
		r.role.SetLabel(i18n.T("Dismiss as admin"))
	} else {
		r.role.SetLabel(i18n.T("Make group admin"))
	}
	r.menu.SetVisible(p.canManage(model.RemoveMember) && m.JID != "" && m.JID != self && !m.IsSuperAdmin && m.JID != p.group.OwnerJID)
}

func (p *chatInfoPanel) confirmMember(m model.Member, action model.GroupAction, label string) {
	name := view.MemberTitle(m, "")
	body := i18n.Tf("Make %s a group admin?", name)
	switch action {
	case model.DemoteMember:
		body = i18n.Tf("Dismiss %s as a group admin?", name)
	case model.RemoveMember:
		body = i18n.Tf("Remove %s from this group?", name)
	}
	showConfirm(p.h, confirmSpec{Title: label, Body: body, Confirm: label, Danger: action == model.RemoveMember, SafeDefault: true}, func(ok, _ bool) {
		if ok {
			p.changeGroup(model.GroupChange{Action: action, Members: []string{m.JID}}, nil)
		}
	})
}
