package gtkui

import (
	"context"
	"net/url"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

var (
	memberMailIcon     = iconDef{24, "M4 4h16a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2zM4 8v10h16V8l-8 5zM5 6l7 4.6L19 6z"}
	memberSettingsIcon = iconDef{24, "M10 2H14L15 4.5L17 5.6L20 5.4L22 9L20 11V13L22 15L20 18.6L17 18.4L15 19.5L14 22H10L9 19.5L7 18.4L4 18.6L2 15L4 13V11L2 9L4 5.4L7 5.6L9 4.5Z M11.3 4L10.5 6L7.4 7.8L5 7.6L4.5 8.6L6 10.2V13.8L4.5 15.4L5 16.4L7.4 16.2L10.5 18L11.3 20H12.7L13.5 18L16.6 16.2L19 16.4L19.5 15.4L18 13.8V10.2L19.5 8.6L19 7.6L16.6 7.8L13.5 6L12.7 4Z M12 8a4 4 0 1 0 0 8a4 4 0 1 0 0-8 M12 10a2 2 0 1 1 0 4a2 2 0 1 1 0-4"}
	memberChangesIcon  = iconDef{24, "M3 5h3v3H3zM9 5.5h12v2H9zM3 11h3v3H3zM9 11.5h12v2H9zM3 17h3v3H3zM9 17.5h12v2H9z"}
	memberRoleIcon     = iconDef{24, "M10 3a4 4 0 1 0 0 8a4 4 0 1 0 0-8 M10 5a2 2 0 1 1 0 4a2 2 0 1 1 0-4 M2 19v-2c0-3 5-5 10-4v2c-4-1-8 1-8 2h7v2Z M18 11l5 2v3q0 4-5 6q-5-2-5-6v-3z M18 13l-3 1.2V16q0 2.5 3 4q3-1.5 3-4v-1.8z"}
	memberRemoveIcon   = iconDef{24, "M12 2a10 10 0 1 0 0 20a10 10 0 1 0 0-20 M12 4a8 8 0 1 1 0 16a8 8 0 1 1 0-16 M7 11h10v2H7z"}
	memberInfoIcon     = iconDef{24, "M12 2a10 10 0 1 0 0 20a10 10 0 1 0 0-20 M12 4a8 8 0 1 1 0 16a8 8 0 1 1 0-16 M11 7h2v2h-2zM11 11h2v6h-2z"}
)

// The member dialogs share the app's focus trap, Escape and backdrop handling.
func (p *chatInfoPanel) memberDialog(title string, body gtk.Widgetter, closed func()) bool {
	card := gtk.NewBox(gtk.OrientationVertical, 0)
	card.AddCSSClass("member-dialog")
	card.SetSizeRequest(min(436, max(280, p.h.Window().Width()-32)), min(790, max(280, p.h.Window().Height()-100)))
	bar := gtk.NewBox(gtk.OrientationHorizontal, 4)
	bar.AddCSSClass("member-dialog-header")
	bar.Append(callsButton(iconSidePanelClose, i18n.T("Close"), "header-button", func() { p.memberModal.close() }))
	bar.Append(gtk.NewLabel(title))
	card.Append(bar)
	gtk.BaseWidget(body).SetVExpand(true)
	card.Append(body)
	modal := pollShowModal(p.h, "member-scrim", card, func() { p.memberModal = nil; closed() })
	if modal == nil {
		closed()
		return false
	}
	p.memberModal = modal
	return true
}

func memberShortcut(text string, icon iconDef, green bool, run func()) *gtk.Button {
	b := gtk.NewButton()
	b.AddCSSClass("member-shortcut")
	box := gtk.NewBox(gtk.OrientationHorizontal, 14)
	holder := gtk.NewBox(gtk.OrientationHorizontal, 0)
	holder.AddCSSClass("member-symbol")
	if green {
		holder.AddCSSClass("positive")
	}
	holder.SetVAlign(gtk.AlignCenter)
	holder.Append(newIcon(icon, 24, ""))
	box.Append(holder)
	l := newRowLabel("member-title")
	l.SetText(text)
	l.SetHExpand(true)
	box.Append(l)
	b.SetChild(box)
	setAccessibleLabel(b, text)
	b.ConnectClicked(run)
	return b
}

func (p *chatInfoPanel) memberProfile(m model.Member) {
	if p.closed || m.JID == "" || m.JID == p.selfJID() {
		return
	}
	p.memberModal.close()
	ctx, cancel := context.WithCancel(p.ctx)
	contact := &chatInfoPanel{h: p.h, kind: infoContact, chat: model.Chat{ID: m.JID, Name: view.MemberTitle(m, ""), Kind: model.ChatDirect}, ctx: ctx, cancel: cancel}
	contact.avatars = limitedAvatarContext(p.h.c, ctx)
	contact.build()
	p.nav.Push(i18n.T("Contact info"), contact.nav.stack, contact.close)
	contact.load(false)
}

func (p *chatInfoPanel) canEditMember(m model.Member) bool {
	return p.manager() != nil && p.canManage(model.RemoveMember) && m.JID != "" && m.JID != p.selfJID() && !m.IsSuperAdmin && m.JID != p.group.OwnerJID
}

// A role or membership update can arrive while confirmation is open.
func (p *chatInfoPanel) memberEligible(m model.Member, a model.GroupAction) bool {
	if !p.canManage(a) {
		return false
	}
	for _, current := range p.group.Members {
		if current.JID == m.JID {
			return p.canEditMember(current) && (a == model.RemoveMember || (a == model.PromoteMember && !current.IsAdmin) || (a == model.DemoteMember && current.IsAdmin))
		}
	}
	return false
}

func (r *memberRow) enableManagement(p *chatInfoPanel) {
	if p == nil {
		return
	}
	r.menu = iconMenuButton(iconChevronDown, 18, i18n.T("Member options"), "member-chevron")
	r.menu.SetHAlign(gtk.AlignEnd)
	r.menu.SetHasFrame(false)
	r.menu.SetCreatePopupFunc(func(b *gtk.MenuButton) {
		if !p.closed && r.member.JID != "" {
			b.SetPopover(r.memberMenu(p))
		}
	})
	r.end.Append(r.menu)
	click := gtk.NewGestureClick()
	click.SetButton(3)
	click.ConnectPressed(func(int, float64, float64) {
		if r.menu.Visible() {
			r.menu.Popup()
		}
	})
	r.root.AddController(click)
}

func (r *memberRow) bindManagement(m model.Member, self string) {
	if r.menu == nil {
		return
	}
	if r.menu.Popover() != nil {
		r.menu.Popdown()
		r.menu.SetPopover(nil)
	}
	r.member = m
	r.menu.SetVisible(m.JID != "" && m.JID != self)
}

func (r *memberRow) memberMenu(p *chatInfoPanel) *gtk.Popover {
	m := r.member
	pop := gtk.NewPopover()
	pop.AddCSSClass("member-menu")
	pop.AddCSSClass("chat-menu")
	closeOtherPopover(pop)
	guardPopover(pop)
	pop.SetHasArrow(false)
	col := gtk.NewBox(gtk.OrientationVertical, 0)
	pop.SetChild(col)
	add := func(icon iconDef, title string, run func()) {
		b, label := infoRowButton(icon, title, false)
		label.SetMaxWidthChars(26)
		label.SetEllipsize(pango.EllipsizeEnd)
		b.AddCSSClass("member-option")
		b.ConnectClicked(func() {
			pop.Popdown()
			if p.closed || r.member.JID != m.JID {
				return
			}
			p.memberModal.close()
			run()
		})
		col.Append(b)
	}
	if p.canEditMember(m) {
		action := func(icon iconDef, title string, a model.GroupAction) {
			add(icon, title, func() {
				if p.memberEligible(m, a) {
					p.confirmMember(m, a, title)
				}
			})
		}
		if !m.IsAdmin {
			action(memberRoleIcon, i18n.T("Make group admin"), model.PromoteMember)
		}
		action(memberRemoveIcon, i18n.T("Remove"), model.RemoveMember)
		if m.IsAdmin {
			action(memberRoleIcon, i18n.T("Dismiss as admin"), model.DemoteMember)
		}
	}
	if r.full {
		add(memberInfoIcon, i18n.T("Contact info"), func() { p.memberProfile(m) })
	}
	add(iconSettingsLock, i18n.T("Verify security code"), func() {
		page := gtk.NewBox(gtk.OrientationVertical, 14)
		page.AddCSSClass("group-form")
		page.Append(infoLabel(i18n.Tf("Verify your chat with %s on your phone", view.MemberTitle(m, "")), "member-title"))
		page.Append(infoLabel(i18n.T("Open the chat in WhatsApp on your phone. Tap the contact’s name and select Encryption. Scan their QR code or compare the 60 digits with them."), "info-muted"))
		p.nav.Push(i18n.T("Verify security code"), page, nil)
	})
	if r.full {
		add(railChats, i18n.Tf("Message %s", view.MemberTitle(m, "")), func() { openMember(p.h, m) })
	}
	return pop
}

func (p *chatInfoPanel) memberChanges() {
	svc, ok := p.h.Backend().(model.GroupMemberHistory)
	if !ok {
		return
	}
	id := p.chat.ID
	col := gtk.NewBox(gtk.OrientationVertical, 8)
	col.AddCSSClass("group-form")
	info := infoLabel(i18n.T("Members who left or were removed in the last 60 days, from updates available on this device."), "info-muted")
	info.SetJustify(gtk.JustifyCenter)
	col.Append(info)
	status := infoLabel(i18n.T("Loading…"), "info-muted")
	col.Append(status)
	active := true
	p.nav.Push(i18n.T("Member changes"), vScrollable(col), func() {
		active = false
	})
	runInfoCall(p.h, func(ctx context.Context) []model.Message {
		changes, err := svc.GroupMemberChanges(ctx, id)
		if err != nil {
			return nil
		}
		if changes == nil {
			return []model.Message{}
		}
		return changes
	}, func(changes []model.Message) {
		if !active {
			return
		}
		if changes == nil {
			status.SetText(i18n.T("Couldn’t load member changes."))
			return
		}
		if len(changes) == 0 {
			status.SetText(i18n.T("No member changes"))
			status.AddCSSClass("member-title")
			status.SetHAlign(gtk.AlignCenter)
			col.SetVAlign(gtk.AlignCenter)
			col.ReorderChildAfter(status, nil)
			return
		}
		status.SetVisible(false)
		for _, m := range changes {
			box := gtk.NewBox(gtk.OrientationVertical, 3)
			box.AddCSSClass("member-change")
			box.Append(infoLabel(m.Text, "member-title"))
			box.Append(infoLabel(view.Date(m.At.Local())+" · "+view.Clock(m.At.Local()), "info-muted"))
			col.Append(box)
		}
	})
}

func groupActionButton(label string, icon iconDef, action func()) gtk.Widgetter {
	col := gtk.NewBox(gtk.OrientationVertical, 6)
	b := callsButton(icon, label, "calls-action-button", action)
	b.SetHAlign(gtk.AlignCenter)
	col.Append(b)
	caption := callsLabel(label, "calls-caption")
	caption.SetXAlign(.5)
	col.Append(caption)
	return col
}

func (p *chatInfoPanel) groupActions() gtk.Widgetter {
	row := gtk.NewBox(gtk.OrientationHorizontal, 16)
	row.SetHAlign(gtk.AlignCenter)
	row.SetMarginTop(12)
	if callHeaderVisible(p.h, p.chat) {
		row.Append(groupActionButton(i18n.T("Voice"), iconChatPhone, func() { placeCallKind(p.h, p.chat, false) }))
		row.Append(groupActionButton(i18n.T("Video"), callVideoIcon, func() { placeCallKind(p.h, p.chat, true) }))
	}
	if p.manager() != nil {
		share := groupActionButton(i18n.T("Share"), iconMsgForward, p.shareGroupLink)
		p.share = gtk.BaseWidget(share)
		p.share.SetVisible(false)
		row.Append(share)
	}
	row.Append(groupActionButton(i18n.T("Search"), iconSearch, func() { openMessageSearch(p.h, p.chat) }))
	return row
}

func (p *chatInfoPanel) withGroupLink(use func(string)) {
	if !p.canManage(model.RestrictAdding) {
		return
	}
	svc, id := p.manager(), p.chat.ID
	runInfoCall(p.h, func(ctx context.Context) string {
		link, err := svc.GroupInviteLink(ctx, id, false)
		if err != nil {
			return ""
		}
		return link
	}, func(link string) {
		if !p.canManage(model.RestrictAdding) {
			return
		}
		if link == "" {
			p.h.Toast(i18n.T("Couldn’t load invite link."))
			return
		}
		use(link)
	})
}

func (p *chatInfoPanel) shareGroupLink() {
	p.withGroupLink(func(link string) {
		p.memberModal.close()
		showForwardPicker(p.h, p.chat, model.Message{}, nil, link, nil)
	})
}

func (p *chatInfoPanel) copyGroupLink() {
	p.withGroupLink(func(link string) {
		p.page.Clipboard().SetText(link)
		p.h.Toast(i18n.T("Link copied"))
	})
}

func (p *chatInfoPanel) emailGroupLink() {
	p.withGroupLink(func(link string) {
		// Only the body contains group-provided text. Leave the recipient
		// empty and let the user review and send in their own mail client.
		body := i18n.Tf("Join %s on WhatsApp", p.displayName()) + "\r\n" + link
		uri := "mailto:?body=" + strings.ReplaceAll(url.QueryEscape(body), "+", "%20")
		launcher := gtk.NewURILauncher(uri)
		launcher.Launch(p.ctx, nil, func(res gio.AsyncResulter) {
			if err := launcher.LaunchFinish(res); err != nil && !p.closed {
				p.h.Toast(i18n.T("Couldn’t open your email app. Try copying the invite link."))
			}
		})
	})
}
