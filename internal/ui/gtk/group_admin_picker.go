package gtkui

import (
	"context"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Only explicitly touched roles are written. Live membership refreshes
// must not turn another admin's unrelated changes into edits of our own.
type adminPicker struct {
	p     *chatInfoPanel
	page  *membersPage
	chips *gtk.Box
	save  *gtk.Button
	edits map[string]bool
	busy  bool
}

func (p *chatInfoPanel) editAdmins() {
	if !p.canManage(model.PromoteMember) || p.memberModal != nil {
		return
	}
	d := &adminPicker{p: p, edits: make(map[string]bool)}
	p.adminEditor = d
	page := buildMembersPage(p.h, p.avatars, nil, p.selfJID(), false)
	d.page = page
	page.owner = p
	page.editor = d
	setSearchHint(page.entry, i18n.T("Search name or number"))
	d.chips = gtk.NewBox(gtk.OrientationVertical, 4)
	d.chips.AddCSSClass("admin-chips")
	scroll := vScrollable(d.chips)
	scroll.SetPropagateNaturalHeight(true)
	scroll.SetMaxContentHeight(132)
	scroll.SetVExpand(false)
	page.root.InsertChildAfter(scroll, page.root.FirstChild())
	ov := gtk.NewOverlay()
	ov.SetChild(page.root)
	d.save = callsButton(iconCallCheck, i18n.T("Save"), "admin-save", d.submit)
	d.save.SetHAlign(gtk.AlignEnd)
	d.save.SetVAlign(gtk.AlignEnd)
	ov.AddOverlay(d.save)
	if !p.memberDialog(i18n.T("Edit group admins"), ov, func() {
		page.release()
		p.adminEditor = nil
	}) {
		return
	}
	d.refresh()
	page.entry.GrabFocus()
}

func (d *adminPicker) selected(m model.Member) bool {
	if val, ok := d.edits[m.JID]; ok {
		return val
	}
	return m.IsAdmin || m.IsSuperAdmin || m.JID == d.p.group.OwnerJID || m.JID == d.p.selfJID()
}

func (d *adminPicker) toggle(m model.Member) {
	if d.busy || !d.p.canEditMember(m) {
		return
	}
	if _, ok := d.edits[m.JID]; ok {
		delete(d.edits, m.JID)
	} else {
		d.edits[m.JID] = !m.IsAdmin
	}
	d.render()
}

func (d *adminPicker) mark(r *memberRow) {
	r.updating = true
	r.check.SetSensitive(d.p.canEditMember(r.member))
	r.check.SetActive(d.selected(r.member))
	setAccessibleLabel(r.check, r.title.Text())
	r.updating = false
}

func (d *adminPicker) refresh() {
	if !d.p.canManage(model.PromoteMember) {
		d.p.memberModal.close()
		return
	}
	if d.busy {
		return
	}
	next := make(map[string]bool)
	for _, m := range d.p.group.Members {
		if v, ok := d.edits[m.JID]; ok && d.p.canEditMember(m) && m.IsAdmin != v {
			next[m.JID] = v
		}
	}
	d.edits = next
	d.page.setMembers(d.p.group.Members, d.p.selfJID())
	d.render()
}

func (d *adminPicker) render() {
	for _, r := range d.page.rows {
		if r.member.JID != "" {
			d.mark(r)
		}
	}
	for c := d.chips.FirstChild(); c != nil; c = d.chips.FirstChild() {
		d.chips.Remove(c)
		releaseGoHandlers(c)
	}
	var line *gtk.Box
	n := 0
	for _, m := range view.SortMembers(d.page.all, d.page.self) {
		if !d.selected(m) {
			continue
		}
		if n%2 == 0 {
			line = gtk.NewBox(gtk.OrientationHorizontal, 8)
			line.SetHomogeneous(true)
			d.chips.Append(line)
		}
		n++
		name := view.MemberTitle(m, d.page.self)
		cell := gtk.NewBox(gtk.OrientationHorizontal, 6)
		cell.SetHExpand(true)
		avatar := NewAvatar(nil, m.JID, name, 26)
		cell.Append(avatar.Root)
		label := newRowLabel("member-title")
		label.SetText(name)
		cell.Append(label)
		if d.p.canEditMember(m) {
			b := callsButton(iconSidePanelClose, i18n.Tf("Remove %s", name), "admin-chip-remove", func() { d.toggle(m) })
			cell.Append(b)
		}
		line.Append(cell)
	}
}

func (d *adminPicker) submit() {
	if d.busy || d.p.closed || !d.p.canManage(model.PromoteMember) {
		return
	}
	var promote, demote []string
	for _, m := range d.p.group.Members {
		v, ok := d.edits[m.JID]
		if !ok || v == m.IsAdmin || !d.p.canEditMember(m) {
			continue
		}
		if v {
			promote = append(promote, m.JID)
		} else {
			demote = append(demote, m.JID)
		}
	}
	if len(promote)+len(demote) == 0 {
		d.p.memberModal.close()
		return
	}
	d.busy = true
	d.save.SetSensitive(false)
	d.page.root.SetSensitive(false)
	svc, id := d.p.manager(), d.p.chat.ID
	runInfoCall(d.p.h, func(ctx context.Context) groupResult {
		// Never dismiss existing admins after a failed promotion.
		for _, c := range []model.GroupChange{{Action: model.PromoteMember, Members: promote}, {Action: model.DemoteMember, Members: demote}} {
			if len(c.Members) == 0 {
				continue
			}
			n, err := svc.ChangeGroup(ctx, id, c)
			if err != nil || n != 0 {
				return groupResult{failed: n, err: err}
			}
		}
		return groupResult{}
	}, func(result groupResult) {
		if result.err != nil || result.failed != 0 {
			d.p.h.Toast(i18n.T("Some admin changes couldn’t be saved. Check the updated list."))
		}
		if d.p.adminEditor == d {
			d.p.memberModal.close()
		}
		if !d.p.closed {
			d.p.load(true)
		}
	})
}
