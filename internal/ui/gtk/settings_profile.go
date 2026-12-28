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
	field := func(title, hint string, note *gtk.Label, limit int, save func(context.Context, string) error, saved func(string)) func(string) {
		line := gtk.NewBox(gtk.OrientationHorizontal, 14)
		text, _, value := newSettingsRowText(title, hint)
		line.Append(text)
		input := gtk.NewEntry()
		input.SetHExpand(true)
		input.AddCSSClass("profile-input")
		input.SetMaxLength(limit)
		input.SetPlaceholderText(hint)
		input.SetVisible(false)
		setAccessibleLabel(input, title)
		text.Append(input)
		if note != nil {
			note.AddCSSClass("settings-row-desc")
			text.Append(note)
		}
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
			value.SetVisible(true)
			edit.SetSensitive(svc != nil)
		}
		controls := gtk.NewBox(gtk.OrientationHorizontal, 8)
		controls.SetHAlign(gtk.AlignEnd)
		controls.SetVisible(false)
		col.Append(controls)
		mode := func(on bool) {
			edit.SetVisible(!on)
			if !on {
				edit.GrabFocus()
			}
			value.SetVisible(!on)
			input.SetVisible(on)
			controls.SetVisible(on)
			if on {
				input.SetText(current)
				input.GrabFocus()
			}
		}
		edit.SetSensitive(false)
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
			form.run(func(ctx context.Context) error { return save(ctx, text) }, func() { set(text); mode(false); saved(text) })
		}
		controls.Append(profileAction(i18n.T("Cancel"), "settings-cancel", func() { mode(false) }))
		saveButton := profileAction(i18n.T("Save"), "settings-save", apply)
		controls.Append(saveButton)
		input.ConnectActivate(func() {
			// Let the entry finish editing before the save disables the form.
			saveButton.GrabFocus()
			apply()
		})
		return set
	}
	until := newSettingsParagraph("")
	about := field(i18n.T("About"), i18n.T("Share a thought"), until, 139, func(ctx context.Context, text string) error { return svc.SetProfileAbout(ctx, text) }, func(string) { until.SetText(i18n.T("Until I change it")) })
	form.loadAbout(func(v model.ProfileAbout, err error) {
		if err != nil {
			p.h.Toast(i18n.T("Couldn’t load your About"))
			return
		}
		about(v.Text)
		until.SetText(aboutUntil(v.ExpiresAt))
	})
	setName := field(i18n.T("Name"), "", nil, 25, func(ctx context.Context, name string) error { return svc.SetProfileName(ctx, name) }, func(name string) {
		p.selfName.SetText(name)
		p.avatar.UpdateName(name)
		avatar.UpdateName(name)
	})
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
		setName(p.selfName.Text())
		avatar.UpdateName(p.selfName.Text())
		number.SetText(p.selfPhone.Text())
		number.SetVisible(number.Text() != "")
	})
	return col
}
