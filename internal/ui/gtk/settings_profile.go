package gtkui

import (
	"context"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

func (p *settingsPage) editProfile() { p.Select("profile") }

func profileAction(label, class string, run func()) *gtk.Button {
	b := gtk.NewButtonWithLabel(label)
	b.AddCSSClass(class)
	b.ConnectClicked(run)
	return b
}

func (p *settingsPage) newProfile(sc *settingsCtx) gtk.Widgetter {
	col := newSettingsColumn("edit-profile")
	svc, _ := p.h.Backend().(model.AccountEditor)
	ctx, stop := context.WithCancel(ctxOf(p.h.Context()))
	sc.OnLeave(stop)
	alive := func() bool { return ctx.Err() == nil }
	form := &profileForm{h: p.h, ctx: ctx, col: col, svc: svc}
	avatar := form.addPhoto(p.h.SelfJID(), p.selfName.Text(), p.avatar)
	form.addAbout(p)
	name := form.addField(i18n.T("Name"), "", 25)
	name.line.Append(entryEmojiButton(p.h, name.input, func() bool { return ctx.Err() != nil || form.busy }, "header-button"))
	name.save = func(text string) {
		if text == name.current {
			name.finish()
			return
		}
		if text == "" {
			p.h.Toast(i18n.T("Enter your name"))
			return
		}
		form.run(func(ctx context.Context) error { return svc.SetProfileName(ctx, text) }, func() {
			name.set(text)
			name.finish()
			p.selfName.SetText(text)
			p.avatar.UpdateName(text)
			avatar.UpdateName(text)
		})
	}
	usr, _ := newSettingsDetailLink(i18n.T("Reserved username"), i18n.T("Manage on phone"), func() {
		phoneOnly(p.h, i18n.T("Reserved username"), i18n.T("This linked device cannot read or change your reserved username. Open your WhatsApp profile on your phone."))
	})
	col.Append(usr)
	phone := gtk.NewBox(gtk.OrientationHorizontal, 10)
	text, _, number := newSettingsRowText(i18n.T("Phone"), p.selfPhone.Text())
	phone.Append(text)
	phone.Append(callsButton(iconMsgCopy, i18n.T("Copy phone number"), "header-button", func() {
		number.Clipboard().SetText(number.Text())
		p.h.Toast(i18n.T("Phone number copied"))
	}))
	col.Append(phone)
	p.whenProfile(func() {
		if !alive() {
			return
		}
		name.set(p.selfName.Text())
		name.edit.SetSensitive(svc != nil)
		avatar.UpdateName(p.selfName.Text())
		number.SetText(p.selfPhone.Text())
		number.SetVisible(number.Text() != "")
	})
	if biz, ok := p.h.Backend().(model.BusinessProfileService); ok {
		form.loadBusiness(biz)
	}
	return col
}

// Name and About stay in the same settings card throughout an edit.
type profileField struct {
	row, line, editor *gtk.Box
	input             *gtk.Entry
	edit              *gtk.Button
	value             *gtk.Label
	hint, current     string
	begin             func() bool
	reset             func()
	save              func(string)
}

func (f *profileForm) addField(title, hint string, limit int) *profileField {
	field := &profileField{hint: hint}
	row := gtk.NewBox(gtk.OrientationHorizontal, 14)
	field.row, _, field.value = newSettingsRowText(title, hint)
	row.Append(field.row)
	field.edit = callsButton(iconMsgEdit, i18n.Tf("Edit %s", title), "header-button", nil)
	field.edit.AddCSSClass("edit-profile-value")
	field.edit.SetCursorFromName("pointer")
	field.edit.SetSensitive(false)
	row.Append(field.edit)
	f.col.Append(row)
	field.editor = gtk.NewBox(gtk.OrientationVertical, 12)
	field.editor.SetVisible(false)
	field.row.Append(field.editor)
	field.line = gtk.NewBox(gtk.OrientationHorizontal, 8)
	field.editor.Append(field.line)
	field.input = gtk.NewEntry()
	field.input.SetWidthChars(1)
	field.input.SetHExpand(true)
	field.input.AddCSSClass("profile-input")
	field.input.SetMaxLength(limit)
	field.input.SetPlaceholderText(hint)
	setAccessibleLabel(field.input, title)
	field.line.Append(field.input)

	controls := gtk.NewBox(gtk.OrientationHorizontal, 8)
	controls.SetHAlign(gtk.AlignEnd)
	field.editor.Append(controls)
	field.edit.ConnectClicked(func() {
		field.input.SetText(field.current)
		if field.begin != nil && !field.begin() {
			return
		}
		field.value.SetVisible(false)
		field.editor.SetVisible(true)
		field.edit.SetVisible(false)
		field.input.GrabFocus()
	})
	controls.Append(profileAction(i18n.T("Cancel"), "settings-cancel", field.finish))
	apply := func() { field.save(strings.TrimSpace(field.input.Text())) }
	save := profileAction(i18n.T("Save"), "settings-save", apply)
	controls.Append(save)
	field.input.ConnectActivate(func() { save.GrabFocus(); apply() })
	return field
}

func (field *profileField) set(s string) {
	field.current = s
	if strings.TrimSpace(s) == "" {
		s = field.hint
	}
	field.value.SetText(s)
	field.value.SetVisible(true)
	field.edit.SetSensitive(true)
}

func (field *profileField) finish() {
	field.edit.SetVisible(true)
	field.edit.GrabFocus()
	field.editor.SetVisible(false)
	field.value.SetVisible(true)
	if field.reset != nil {
		field.reset()
	}
}
