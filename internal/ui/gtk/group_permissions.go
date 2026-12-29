package gtkui

import (
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

type permissionPanel struct {
	owner    *chatInfoPanel
	settings model.GroupSettings
	root     *gtk.Box
	admins   *gtk.Label
	sync     []func()
}

func groupActionRow(icon iconDef, title, description string) (*gtk.Button, *gtk.Label) {
	b := gtk.NewButton()
	b.AddCSSClass("info-row-button")
	row, desc := permissionLine(icon, title, description)
	b.SetChild(row)
	setAccessibleLabel(b, title)
	return b, desc
}

func permissionLine(icon iconDef, title, description string) (*gtk.Box, *gtk.Label) {
	row := gtk.NewBox(gtk.OrientationHorizontal, 18)
	row.Append(newIcon(icon, 22, "info-icon"))
	labels := gtk.NewBox(gtk.OrientationVertical, 3)
	labels.SetHExpand(true)
	labels.SetVAlign(gtk.AlignCenter)
	label := gtk.NewLabel(title)
	label.AddCSSClass("member-title")
	label.SetXAlign(0)
	label.SetWrap(true)
	labels.Append(label)
	desc := newRowLabel("info-muted")
	desc.SetSingleLineMode(false)
	desc.SetWrap(true)
	desc.SetEllipsize(pango.EllipsizeNone)
	desc.SetText(description)
	desc.SetVisible(description != "")
	labels.Append(desc)
	row.Append(labels)
	return row, desc
}

func permissionTitle(col *gtk.Box, name string) {
	title := gtk.NewLabel(name)
	title.SetXAlign(0)
	title.AddCSSClass("permission-heading")
	col.Append(title)
}

func (p *chatInfoPanel) permissionsPage() {
	if !p.canManage(model.RestrictEditing) || p.permissions != nil {
		return
	}
	pane := &permissionPanel{owner: p, root: gtk.NewBox(gtk.OrientationVertical, 0)}
	p.permissions = pane
	pane.root.AddCSSClass("group-permissions")
	pane.sync = groupPermissionRows(pane.root, &pane.settings, p.changeGroup)
	permissionTitle(pane.root, i18n.T("Group admins"))
	edit, label := groupActionRow(memberRoleIcon, i18n.T("Edit group admins"), "")
	pane.admins = label
	edit.ConnectClicked(p.editAdmins)
	pane.root.Append(edit)
	pane.refresh()
	p.nav.Push(i18n.T("Group permissions"), vScrollable(pane.root), func() { p.permissions = nil })
}

func (p *permissionPanel) refresh() {
	g := p.owner.group
	allowed := p.owner.canManage(model.RestrictEditing)
	p.root.SetSensitive(allowed)
	if !allowed {
		return
	}
	p.settings = model.GroupSettings{AdminSendOnly: g.Announce, AdminEditOnly: g.Locked, AdminAddOnly: g.AdminAddOnly, ApproveNewMembers: g.ApproveNewMembers}
	for _, sync := range p.sync {
		sync()
	}
	var names []string
	self := p.owner.selfJID()
	for _, m := range g.Members {
		if m.JID != self && (m.IsAdmin || m.IsSuperAdmin || m.JID == g.OwnerJID) {
			names = append(names, view.MemberTitle(m, ""))
		}
	}
	if g.SelfIsAdmin {
		names = append(names, i18n.T("You"))
	}
	p.admins.SetText(strings.Join(names, ", "))
	p.admins.SetVisible(len(names) > 0)
	p.admins.SetLines(2)
	p.admins.SetEllipsize(pango.EllipsizeEnd)
}

// Group creation and existing groups use the same positive labels. Three
// server settings express restrictions and therefore invert the switch.
func groupPermissionRows(box *gtk.Box, s *model.GroupSettings, save func(model.GroupChange, func(bool))) []func() {
	var sync []func()
	for _, spec := range []struct {
		icon               iconDef
		label, description string
		action             model.GroupAction
		field              *bool
		invert             bool
	}{
		{iconMsgEdit, i18n.T("Edit group settings"), i18n.T("This includes the name, icon, description, disappearing message timer, and the ability to pin, keep or unkeep messages."), model.RestrictEditing, &s.AdminEditOnly, true},
		{railChats, i18n.T("Send new messages"), "", model.RestrictSending, &s.AdminSendOnly, true},
		{iconCallPerson, i18n.T("Add other members"), "", model.RestrictAdding, &s.AdminAddOnly, true},
		{memberRoleIcon, i18n.T("Approve new members"), i18n.T("When turned on, admins must approve anyone who wants to join this group."), model.RequireApproval, &s.ApproveNewMembers, false},
	} {
		switch spec.action {
		case model.RestrictEditing:
			permissionTitle(box, i18n.T("Members can"))
		case model.RequireApproval:
			// The linked-device library does not expose the history mode.
			if save != nil {
				history, _ := permissionLine(iconComposerClock, i18n.T("Send message history"), i18n.T("Manage this permission in WhatsApp on your phone."))
				history.AddCSSClass("group-setting")
				box.Append(history)
			}
			permissionTitle(box, i18n.T("Admins can"))
		}
		row, _ := permissionLine(spec.icon, spec.label, spec.description)
		row.AddCSSClass("group-setting")
		sw := gtk.NewSwitch()
		sw.SetVAlign(gtk.AlignCenter)
		sw.AddCSSClass("settings-switch")
		sw.AddCSSClass("permission-switch")
		setAccessibleLabel(sw, spec.label)
		var updating, busy bool
		refresh := func() {
			if busy {
				return
			}
			updating = true
			sw.SetActive(*spec.field != spec.invert)
			updating = false
		}
		refresh()
		sync = append(sync, refresh)
		sw.NotifyProperty("active", func() {
			if updating || busy {
				return
			}
			value := sw.Active() != spec.invert
			if save == nil {
				*spec.field = value
				return
			}
			busy = true
			sw.SetSensitive(false)
			save(model.GroupChange{Action: spec.action, Enabled: value}, func(ok bool) {
				if ok {
					*spec.field = value
				}
				busy = false
				refresh()
				sw.SetSensitive(true)
			})
		})
		row.Append(sw)
		box.Append(row)
	}
	return sync
}
