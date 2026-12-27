package gtkui

import (
	"context"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

func (p *settingsPage) editProfile() {
	if p.closed {
		return
	}
	p.runLeave()
	p.selected = "profile"
	p.nested = nil
	p.shown = nil
	p.setDrawer(true)
	col := newSettingsColumn("edit-profile")
	col.SetSpacing(8)
	p.setBody(i18n.T("Edit profile"), col, false)
	svc, _ := p.h.Backend().(model.AccountEditor)
	ctx, stop := context.WithCancel(ctxOf(p.h.Context()))
	p.leave = append(p.leave, stop)
	alive := func() bool { return ctx.Err() == nil }
	run := func(save func(context.Context) error, ok func()) {
		col.SetSensitive(false)
		runInfoCall(p.h, save, func(err error) {
			if !alive() {
				return
			}
			col.SetSensitive(true)
			if err != nil {
				p.h.Toast(i18n.T("Couldn’t save your profile. Please try again."))
				return
			}
			ok()
			p.h.Toast(i18n.T("Profile updated"))
		})
	}
	me := p.h.SelfJID()
	avatar := NewAvatar(p.h.Context(), me, p.selfName.Text(), 120)
	photo := gtk.NewButton()
	photo.AddCSSClass("account-photo")
	photo.SetHAlign(gtk.AlignCenter)
	overlay := gtk.NewOverlay()
	overlay.SetChild(avatar.Root)
	avatar.initials.SetOpacity(0)
	camera := newIcon(channelCamera, 42, "profile-camera")
	camera.SetHAlign(gtk.AlignCenter)
	camera.SetVAlign(gtk.AlignCenter)
	camera.SetCanTarget(false)
	overlay.AddOverlay(camera)
	photo.SetChild(overlay)
	photo.SetSensitive(svc != nil)
	photo.SetCursorFromName("pointer")
	photo.SetTooltipText(i18n.T("Change profile photo"))
	setAccessibleLabel(photo, i18n.T("Change profile photo"))
	col.Append(photo)
	photoOptions := gtk.NewBox(gtk.OrientationHorizontal, 8)
	photoOptions.SetHAlign(gtk.AlignCenter)
	photoOptions.SetVisible(false)
	col.Append(photoOptions)
	var pending []byte
	choose := func() {
		chooseProfilePhoto(i18n.T("Profile photo"), p.h, ctx, col, func(img decodedImage, data []byte) {
			if !alive() {
				return
			}
			pending = data
			avatar.Update("", "")
			avatar.showTexture(texPaintable(memoryTexture(img)))
			photoOptions.SetVisible(true)
		})
	}
	photo.ConnectClicked(choose)
	photoOptions.Append(tabButton(i18n.T("Cancel"), func() {
		pending = nil
		avatar.Update(me, p.selfName.Text())
		photoOptions.SetVisible(false)
	}))
	photoOptions.Append(tabButton(i18n.T("Save photo"), func() {
		data := pending
		if len(data) == 0 {
			return
		}
		run(func(ctx context.Context) error { return svc.SetProfilePhoto(ctx, data) }, func() {
			pending = nil
			if avatar.image != nil {
				p.avatar.showTexture(avatar.image.Paintable())
			}
			photoOptions.SetVisible(false)
		})
	}))
	remove := tabButton(i18n.T("Remove photo"), func() {
		showConfirm(p.h, confirmSpec{Title: i18n.T("Remove profile photo?"), Confirm: i18n.T("Remove"), SafeDefault: true, Danger: true}, func(ok, _ bool) {
			if !ok || !alive() {
				return
			}
			run(func(ctx context.Context) error { return svc.SetProfilePhoto(ctx, nil) }, func() {
				pending = nil
				photoOptions.SetVisible(false)
				avatar.Update(me, p.selfName.Text())
				avatar.Reload()
				p.avatar.Reload()
			})
		})
	})
	remove.SetHAlign(gtk.AlignCenter)
	remove.SetSensitive(svc != nil)
	remove.RemoveCSSClass("tab-action")
	remove.AddCSSClass("header-button")
	col.Append(remove)
	showPhotoState := func() {
		empty := avatar.initials.Visible()
		camera.SetVisible(empty)
		remove.SetVisible(!empty && !photoOptions.Visible())
	}
	avatar.initials.Connect("notify::visible", showPhotoState)
	photoOptions.Connect("notify::visible", showPhotoState)
	showPhotoState()

	field := func(title, hint string, limit int, save func(context.Context, string) error, saved func(string)) func(string) {
		col.Append(accountTitle(title))
		line := gtk.NewBox(gtk.OrientationHorizontal, 6)
		value := callsLabel(hint, "account-label")
		value.SetHExpand(true)
		line.Append(value)
		input := gtk.NewEntry()
		input.SetHExpand(true)
		input.AddCSSClass("profile-input")
		input.SetMaxLength(limit)
		input.SetPlaceholderText(hint)
		input.SetVisible(false)
		setAccessibleLabel(input, title)
		line.Append(input)
		edit := callsButton(iconMsgEdit, i18n.Tf("Edit %s", title), "header-button", nil)
		line.Append(edit)
		col.Append(line)
		var current string
		set := func(s string) {
			current = s
			if s == "" {
				s = hint
			}
			value.SetText(s)
			edit.SetSensitive(svc != nil)
		}
		controls := gtk.NewBox(gtk.OrientationHorizontal, 8)
		controls.SetHAlign(gtk.AlignEnd)
		controls.SetVisible(false)
		col.Append(controls)
		mode := func(on bool) {
			edit.SetVisible(!on)
			value.SetVisible(!on)
			input.SetVisible(on)
			controls.SetVisible(on)
			if on {
				input.SetText(current)
				input.GrabFocus()
			} else {
				edit.GrabFocus()
			}
		}
		edit.AddCSSClass("edit-profile-value")
		edit.SetCursorFromName("pointer")
		edit.ConnectClicked(func() { mode(true) })
		apply := func() {
			text := strings.TrimSpace(input.Text())
			if text == current {
				mode(false)
				return
			}
			if text == "" && limit == 25 {
				p.h.Toast(i18n.T("Enter your name"))
				return
			}
			run(func(ctx context.Context) error { return save(ctx, text) }, func() { set(text); mode(false); saved(text) })
		}
		controls.Append(tabButton(i18n.T("Cancel"), func() { mode(false) }))
		controls.Append(tabButton(i18n.T("Save"), apply))
		input.ConnectActivate(apply)
		return set
	}
	about := field(i18n.T("About"), i18n.T("Share a thought"), 139, func(ctx context.Context, text string) error { return svc.SetProfileAbout(ctx, text) }, func(string) {})
	col.Append(callsLabel(i18n.T("Until I change it"), "settings-row-desc"))
	if svc != nil {
		type result struct {
			text string
			err  error
		}
		runInfoCall(p.h, func(ctx context.Context) result { text, err := svc.ProfileAbout(ctx); return result{text, err} }, func(r result) {
			if !alive() {
				return
			}
			about(r.text)
			if r.err != nil {
				p.h.Toast(i18n.T("Couldn’t load your About"))
			}
		})
	}
	setName := field(i18n.T("Name"), "", 25, func(ctx context.Context, name string) error { return svc.SetProfileName(ctx, name) }, func(name string) {
		p.selfName.SetText(name)
		p.avatar.UpdateName(name)
		avatar.UpdateName(name)
	})
	col.Append(accountTitle(i18n.T("Reserved username")))
	usr, _ := accountRow(i18n.T("Manage on phone"), "", func() {
		phoneOnly(p.h, i18n.T("Reserved username"), i18n.T("This linked device cannot read or change your reserved username. Open your WhatsApp profile on your phone."))
	})
	col.Append(usr)
	col.Append(accountTitle(i18n.T("Phone")))
	phone := gtk.NewBox(gtk.OrientationHorizontal, 10)
	phone.Append(newIcon(iconChatPhone, 19, "settings-link-icon"))
	number := callsLabel("", "account-label")
	number.SetHExpand(true)
	phone.Append(number)
	phone.Append(callsButton(iconMsgCopy, i18n.T("Copy phone number"), "header-button", func() {
		number.Clipboard().SetText(number.Text())
		p.h.Toast(i18n.T("Phone number copied"))
	}))
	col.Append(phone)
	p.whenProfile(func() {
		if !alive() {
			return
		}
		setName(p.selfName.Text())
		avatar.UpdateName(p.selfName.Text())
		number.SetText(p.selfPhone.Text())
	})
}
