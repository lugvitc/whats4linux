package gtkui

import (
	"context"
	"slices"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

var iconNewGroup = iconDef{24, "M9 4a4 4 0 1 0 0 8 4 4 0 1 0 0-8M1 20v-2c0-6 16-6 16 0v2zM15 4a4 4 0 0 1 0 8 6 6 0 0 0 0-8M19 7h2v2h2v2h-2v2h-2v-2h-2V9h2z"}

type groupPicker struct {
	dir      *directory
	root     *gtk.Box
	search   *gtk.Text
	chips    *gtk.Box
	next     *gtk.Button
	selected []model.Contact
}

func newGroupPicker(h *Host, existing []model.Member, label string, submit func([]string)) *groupPicker {
	p := &groupPicker{dir: newDirectory(h, false), root: gtk.NewBox(gtk.OrientationVertical, 8), search: newSearchText(), chips: gtk.NewBox(gtk.OrientationHorizontal, 6)}
	p.root.AddCSSClass("contact-drawer")
	p.dir.exclude = map[string]bool{h.SelfJID(): true}
	if h.sidebar != nil {
		p.dir.exclude[h.sidebar.selfLID] = true
	}
	for _, m := range existing {
		p.dir.exclude[m.JID] = true
	}
	p.search.SetMaxLength(256)
	p.search.AddCSSClass("search-text")
	setSearchHint(p.search, i18n.T("Search name or number"))
	p.search.ConnectChanged(func() { p.dir.Filter(p.search.Text()) })
	p.search.ConnectActivate(func() { p.dir.activate(0) })
	p.root.Append(hScrollable(p.chips))
	p.root.Append(dialogSearch(p.search))
	p.dir.root.SetVExpand(true)
	p.root.Append(p.dir.root)
	p.next = tabButton(label, func() {
		ids := make([]string, len(p.selected))
		for i, c := range p.selected {
			ids[i] = c.JID
		}
		if len(ids) > 0 {
			submit(ids)
		}
	})
	p.next.AddCSSClass("group-next")
	p.next.SetSensitive(false)
	p.root.Append(p.next)
	p.dir.onPick = func(c model.Contact) {
		if p.dir.exclude[c.JID] || len(p.selected) >= 1023 {
			return
		}
		p.selected = append(p.selected, c)
		p.dir.exclude[c.JID] = true
		p.next.SetSensitive(true)
		chip := gtk.NewButtonWithLabel(c.DisplayName() + "  ×")
		chip.AddCSSClass("folder-chip")
		setAccessibleLabel(chip, i18n.Tf("Remove %s", c.DisplayName()))
		chip.ConnectClicked(func() {
			p.chips.Remove(chip)
			delete(p.dir.exclude, c.JID)
			p.selected = slices.DeleteFunc(p.selected, func(item model.Contact) bool { return item.JID == c.JID })
			p.next.SetSensitive(len(p.selected) > 0)
			p.dir.Filter(p.search.Text())
		})
		p.chips.Append(chip)
		p.search.SetText("")
		p.dir.Filter("")
		p.search.GrabFocus()
	}
	p.dir.Shown()
	return p
}

func (d *composeDrawer) newGroup() {
	page, _ := drawerBody(i18n.T("Add group members"), d.contacts)
	picker := newGroupPicker(d.h, nil, i18n.T("Next"), func(ids []string) {
		d.groupForm(ids)
	})
	picker.root.SetVExpand(true)
	page.Append(picker.root)
	d.stop = picker.dir.Hidden
	d.push("members", page, d.contacts)
	picker.search.GrabFocus()
}

type groupResult struct {
	chat   model.Chat
	failed int
	err    error
}

func (d *composeDrawer) groupForm(ids []string) {
	back := func() { d.back = d.contacts; showDrawerPage(d.root, "members", "members") }
	page, _ := drawerBody(i18n.T("New group"), back)
	col := gtk.NewBox(gtk.OrientationVertical, 16)
	col.AddCSSClass("group-form")
	var photo []byte
	pick := gtk.NewButton()
	pick.SetHAlign(gtk.AlignCenter)
	pick.AddCSSClass("group-picture")
	pick.SetChild(newIcon(iconDef{24, iconAttachPhotos}, 40, ""))
	pick.SetTooltipText(i18n.T("Add group photo"))
	setAccessibleLabel(pick, i18n.T("Add group photo"))
	pick.ConnectClicked(func() {
		chooseProfilePhoto(i18n.T("Group photo"), d.h, ctxOf(d.h.c), col, func(img decodedImage, data []byte) {
			photo = data
			preview := NewAvatar(nil, "", "", 98)
			preview.showTexture(texPaintable(memoryTexture(img)))
			pick.SetChild(preview.Root)
		})
	})
	col.Append(pick)
	name := gtk.NewEntry()
	name.SetPlaceholderText(i18n.T("Group name"))
	name.SetMaxLength(25)
	name.AddCSSClass("calls-number")
	col.Append(name)
	col.Append(infoLabel(i18n.T("Group permissions"), "info-row-title"))
	var settings model.GroupSettings
	groupPermissionRows(col, &settings, nil)
	var busy bool
	submit := gtk.NewButtonWithLabel(i18n.T("Create group"))
	submit.SetHAlign(gtk.AlignCenter)
	submit.AddCSSClass("tab-action")
	submit.SetSensitive(false)
	name.ConnectChanged(func() { submit.SetSensitive(strings.TrimSpace(name.Text()) != "" && !busy) })
	name.ConnectActivate(func() { submit.Emit("clicked") })
	submit.ConnectClicked(func() {
		if busy || !submit.Sensitive() {
			return
		}
		busy = true
		page.SetSensitive(false)
		picture := photo
		submit.SetSensitive(false)
		spec := model.NewGroup{Name: strings.TrimSpace(name.Text()), Members: ids, Settings: settings}
		svc := d.h.Backend().(model.GroupManager)
		runInfoCall(d.h, func(ctx context.Context) groupResult {
			c, n, err := svc.CreateGroup(ctx, spec)
			return groupResult{c, n, err}
		}, func(result groupResult) {
			busy = false
			page.SetSensitive(true)
			if result.err != nil {
				submit.SetSensitive(strings.TrimSpace(name.Text()) != "")
				d.h.Toast(i18n.T("Couldn’t create the group. Check the name and participants."))
				return
			}
			if len(picture) > 0 {
				runInfoCall(d.h, func(ctx context.Context) error {
					_, err := svc.ChangeGroup(ctx, result.chat.ID, model.GroupChange{Action: model.ChangeGroupPicture, Photo: picture})
					return err
				}, func(err error) {
					if err != nil {
						d.h.Toast(i18n.T("Group created, but the photo couldn’t be updated."))
					}
				})
			}
			if d.s.compose == d && page.Mapped() {
				d.s.closeCompose()
				if d.groupCreated != nil {
					d.groupCreated(result.chat)
				} else {
					d.s.search.SetText("")
					d.s.ShowArchived(false)
					d.h.SelectChatWith(result.chat)
				}
			}
			if result.failed > 0 {
				d.h.Toast(i18n.Tf("Group created. Couldn’t add %d people.", result.failed))
			}
		})
	})
	col.Append(submit)
	page.Append(vScrollable(col))
	d.push("create", page, back)
	name.GrabFocus()
}

// A switch in the Members section grants access, whereas the network
// settings denote restrictions. Keep that inversion in one place.
func groupPermissionRows(box *gtk.Box, s *model.GroupSettings, save func(model.GroupChange, func(bool))) {
	for i, spec := range []struct {
		label  string
		action model.GroupAction
		field  *bool
		invert bool
	}{
		{i18n.T("Edit group settings"), model.RestrictEditing, &s.AdminEditOnly, true},
		{i18n.T("Send messages"), model.RestrictSending, &s.AdminSendOnly, true},
		{i18n.T("Add other members"), model.RestrictAdding, &s.AdminAddOnly, true},
		{i18n.T("Approve new members"), model.RequireApproval, &s.ApproveNewMembers, false},
	} {
		if i == 0 || i == 3 {
			title := i18n.T("Members can")
			if i == 3 {
				title = i18n.T("Admins can")
			}
			box.Append(infoLabel(title, "info-muted"))
		}
		row := gtk.NewBox(gtk.OrientationHorizontal, 10)
		row.AddCSSClass("group-setting")
		label := infoLabel(spec.label, "info-row-title")
		label.SetHExpand(true)
		row.Append(label)
		sw := gtk.NewSwitch()
		sw.SetVAlign(gtk.AlignCenter)
		sw.AddCSSClass("settings-switch")
		sw.SetActive(*spec.field != spec.invert)
		setAccessibleLabel(sw, spec.label)
		var updating bool
		sw.NotifyProperty("active", func() {
			if updating {
				return
			}
			value := sw.Active() != spec.invert
			if save == nil {
				*spec.field = value
				return
			}
			sw.SetSensitive(false)
			save(model.GroupChange{Action: spec.action, Enabled: value}, func(ok bool) {
				updating = true
				if ok {
					*spec.field = value
				}
				sw.SetActive(*spec.field != spec.invert)
				sw.SetSensitive(true)
				updating = false
			})
		})
		row.Append(sw)
		box.Append(row)
	}
}
