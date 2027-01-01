package gtkui

import (
	"context"
	"fmt"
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
				p.h.Toast(fmt.Sprintf(i18n.N("Couldn’t add %d person. Try sharing the invite link.", "Couldn’t add %d people. Try sharing the invite link.", r.failed), r.failed))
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
	p                     *chatInfoPanel
	root                  *gtk.Box
	permissions, requests *gtk.Button
}

func newGroupTools(p *chatInfoPanel) *groupTools {
	s := &groupTools{p: p, root: infoBlock()}
	s.root.Append(infoLabel(i18n.T("Settings"), "info-caption"))
	s.permissions, _ = groupActionRow(memberSettingsIcon, i18n.T("Group permissions"), i18n.T("Manage group, member and admin controls"))
	s.permissions.ConnectClicked(p.permissionsPage)
	s.requests, _ = infoRowButton(iconNewGroup, i18n.T("Pending members"), false)
	s.requests.ConnectClicked(p.requestsPage)
	s.root.Append(s.permissions)
	invite, _ := infoRowButton(iconGalleryLink, i18n.T("Invite via link"), false)
	invite.ConnectClicked(p.invitePage)
	s.root.Append(invite)
	s.root.Append(s.requests)

	s.Refresh()
	return s
}

func (s *groupTools) Root() gtk.Widgetter { return s.root }
func (s *groupTools) Close()              {}
func (s *groupTools) Refresh() {
	admin := s.p.canManage(model.RestrictEditing)

	s.permissions.SetVisible(admin)
	s.requests.SetVisible(admin && s.p.group.ApproveNewMembers)
	s.root.SetVisible(admin)
}

func (p *chatInfoPanel) addMembersPage() {
	if !p.canManage(model.AddMembers) {
		return
	}
	picker := newGroupPicker(p.h, p.group.Members, i18n.T("Add"), func(ids []string) {
		p.memberModal.close()
		showConfirm(p.h, confirmSpec{Title: i18n.T("Add members"), Body: i18n.Tf("Add the selected contacts to %s?", p.displayName()), Confirm: i18n.T("Add"), SafeDefault: true}, func(ok, _ bool) {
			if ok {
				p.changeGroup(model.GroupChange{Action: model.AddMembers, Members: ids}, nil)
			}
		})
	})
	if p.canManage(model.RestrictAdding) {
		actions := gtk.NewBox(gtk.OrientationHorizontal, 16)
		actions.SetHAlign(gtk.AlignCenter)
		actions.Append(groupActionButton(i18n.T("Share"), iconMsgForward, p.shareGroupLink))
		actions.Append(groupActionButton(i18n.T("Copy link"), iconContactCopy, p.copyGroupLink))
		picker.root.InsertChildAfter(actions, gtk.BaseWidget(picker.root.FirstChild()).NextSibling())
	}
	if !p.memberDialog(i18n.T("Add member"), picker.root, picker.dir.Hidden) {
		return
	}
	picker.search.GrabFocus()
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
		if ok && p.memberEligible(m, action) {
			p.changeGroup(model.GroupChange{Action: action, Members: []string{m.JID}}, nil)
		}
	})
}
