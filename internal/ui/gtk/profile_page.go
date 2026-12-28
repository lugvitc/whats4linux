package gtkui

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/nyaruka/phonenumbers"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

const selfProfilePageID = "self-profile"

var (
	iconProfilePencil = iconDef{24, "M3 17.25V21h3.75L17.81 9.94l-3.75-3.75L3 17.25ZM5 19v-.92l9.06-9.06.92.92L5.92 19H5ZM20.71 7.04a1 1 0 0 0 0-1.41l-2.34-2.34a1 1 0 0 0-1.41 0l-1.83 1.83 3.75 3.75 1.83-1.83Z"}
	iconProfileCheck  = iconDef{24, "M9 16.17 4.83 12 3.41 13.41 9 19 21 7 19.59 5.59Z"}
	iconProfileAt     = iconDef{24, "M12 2a10 10 0 1 0 0 20h5v-2h-5a8 8 0 1 1 8-8v1.5a1.5 1.5 0 0 1-3 0V12a5 5 0 1 0-1.51 3.58A3.5 3.5 0 0 0 22 13.5V12A10 10 0 0 0 12 2m0 7a3 3 0 1 1 0 6 3 3 0 1 1 0-6Z"}
)

type selfProfilePage struct {
	*profileForm
	root               *gtk.Box
	stop               context.CancelFunc
	avatar             *Avatar
	name, about, until *gtk.Label
	modal              *pollModal
	business           *businessEditor
}

func openSelfProfile(h *Host) *selfProfilePage {
	if h == nil || h.sidebar == nil || h.Backend() == nil {
		return nil
	}
	s := h.sidebar
	if s.profilePage != nil {
		return s.profilePage
	}
	s.closeCompose()
	ctx, stop := context.WithCancel(ctxOf(h.Context()))
	page, _ := drawerBody(i18n.T("Edit profile"), s.closeProfile)
	page.AddCSSClass("self-profile")
	col := gtk.NewBox(gtk.OrientationVertical, 0)
	col.AddCSSClass("profile-fields")
	sc := vScrollable(col)
	sc.SetVExpand(true)
	page.Append(sc)
	svc, _ := h.Backend().(model.AccountEditor)
	p := &selfProfilePage{profileForm: &profileForm{h: h, ctx: ctx, svc: svc, col: col}, root: page, stop: stop}
	s.profilePage = p
	for _, tab := range s.tabs {
		tab.button.RemoveCSSClass("active")
	}
	s.profile.AddCSSClass("active")
	s.composeStack.AddNamed(page, selfProfilePageID)
	showDrawerPage(s.composeStack, selfProfilePageID, "home")
	if s.selfJID != "" {
		p.build(model.Profile{JID: s.selfJID, Name: s.selfName})
	} else {
		// The screenshot action and keyboard shortcuts can precede the rail avatar.
		b := h.Backend()
		profileWork(h, ctx, func(ctx context.Context) model.Profile { v, _ := b.Self(ctx); return v }, func(v model.Profile) {
			if v.JID == "" {
				col.Append(callsLabel(i18n.T("Couldn’t load your profile."), "profile-note"))
				return
			}
			p.build(v)
		})
	}
	return p
}

func (s *Sidebar) closeProfile() {
	p := s.profilePage
	if p == nil {
		return
	}
	s.profilePage = nil
	p.stop()
	p.modal.close()
	s.profile.RemoveCSSClass("active")
	for _, tab := range s.tabs {
		setClass(&tab.button.Widget, "active", tab.spec.ID == s.curTab)
	}
	jumpDrawerPage(s.composeStack, "home")
	s.composeStack.Remove(p.root)
}

func profileValue(v string) *gtk.Label {
	l := newRowLabel("profile-value")
	l.SetText(v)
	l.SetHExpand(true)
	return l
}

func (p *selfProfilePage) row(title string) *gtk.Box {
	p.col.Append(callsLabel(title, "profile-caption"))
	row := gtk.NewBox(gtk.OrientationHorizontal, 12)
	row.AddCSSClass("profile-line")
	p.col.Append(row)
	return row
}

func (p *selfProfilePage) build(me model.Profile) {
	h := p.h
	p.avatar = p.addPhoto(me.JID, me.Name, h.sidebar.self)
	about := p.row(i18n.T("About"))
	p.about = profileValue(i18n.T("Share a thought"))
	var loadAbout func()
	change := func() {
		if p.until.Visible() {
			p.openAbout()
		} else {
			loadAbout()
		}
	}
	face := callsButton(iconPollEmoji, i18n.T("Edit About"), "profile-face", change)
	edit := callsButton(iconProfilePencil, i18n.T("Edit About"), "header-button", change)
	face.SetSensitive(false)
	edit.SetSensitive(false)
	about.Append(face)
	about.Append(p.about)
	about.Append(edit)
	p.until = callsLabel(i18n.T("Until I change it"), "profile-note")
	p.col.Append(p.until)
	loadAbout = func() {
		edit.SetSensitive(false)
		p.loadAbout(func(v model.ProfileAbout, err error) {
			if err != nil {
				p.about.SetText(i18n.T("Couldn’t load your About"))
				edit.SetTooltipText(i18n.T("Retry"))
				edit.SetSensitive(true)
				p.until.SetVisible(false)
				return
			}
			p.about.SetText(i18n.T("Share a thought"))
			if v.Text != "" {
				p.about.SetText(v.Text)
			}
			edit.SetTooltipText(i18n.T("Edit About"))
			p.until.SetVisible(true)
			p.until.SetText(aboutUntil(v.ExpiresAt))
			face.SetSensitive(true)
			edit.SetSensitive(true)
		})
	}
	loadAbout()
	p.addName(me.Name)
	user := p.row(i18n.T("Reserved Username"))
	user.Append(newIcon(iconProfileAt, 24, "profile-muted"))
	user.Append(profileValue(i18n.T("Manage on phone")))
	user.Append(callsButton(iconGalleryChevronR, i18n.T("Reserved username"), "header-button", func() {
		phoneOnly(h, i18n.T("Reserved username"), i18n.T("This linked device cannot read or change your reserved username. Open your WhatsApp profile on your phone."))
	}))
	if number := view.PhoneLabel(me.JID); number != "" {
		phone := p.row(i18n.T("Phone"))
		phone.Append(newIcon(iconChatPhone, 22, "profile-muted"))
		display := number
		if parsed, err := phonenumbers.Parse(number, ""); err == nil {
			display = phonenumbers.Format(parsed, phonenumbers.INTERNATIONAL)
		}
		value := profileValue(display)
		value.SetSelectable(true)
		phone.Append(value)
		phone.Append(callsButton(iconMsgCopy, i18n.T("Copy phone number"), "header-button", func() {
			value.Clipboard().SetText(number)
			h.Toast(i18n.T("Phone number copied"))
		}))
	}
	if service, ok := h.Backend().(model.BusinessProfileService); ok {
		p.loadBusiness(service)
	}
}

func (p *selfProfilePage) addName(name string) {
	row := p.row(i18n.T("Name"))
	p.name = profileValue(name)
	row.Append(p.name)
	form := gtk.NewBox(gtk.OrientationHorizontal, 4)
	form.AddCSSClass("profile-inline")
	input := gtk.NewEntry()
	input.AddCSSClass("profile-name-input")
	input.SetMaxLength(25)
	input.SetHExpand(true)
	input.SetWidthChars(1)
	input.SetMaxWidthChars(1)
	setAccessibleLabel(input, i18n.T("Name"))
	remaining := callsLabel("", "profile-muted")
	var edit *gtk.Button
	setEditing := func(on bool) {
		p.name.SetVisible(!on)
		edit.SetVisible(!on)
		form.SetVisible(on)
		if on {
			input.SetText(p.name.Text())
			input.GrabFocus()
			input.SetPosition(-1)
		} else {
			edit.GrabFocus()
		}
	}
	edit = callsButton(iconProfilePencil, i18n.T("Edit name"), "header-button", func() { setEditing(true) })
	edit.AddCSSClass("profile-edit-name")
	edit.SetSensitive(p.svc != nil)
	row.Append(edit)
	apply := func() {
		text := strings.TrimSpace(input.Text())
		if text == "" {
			p.h.Toast(i18n.T("Enter your name"))
			return
		}
		if text == p.name.Text() {
			setEditing(false)
			return
		}
		svc := p.svc
		p.run(func(ctx context.Context) error { return svc.SetProfileName(ctx, text) }, func() {
			p.name.SetText(text)
			p.avatar.UpdateName(text)
			setEditing(false)
		})
	}
	save := callsButton(iconProfileCheck, i18n.T("Save"), "header-button", apply)
	input.ConnectChanged(func() {
		remaining.SetText(fmt.Sprint(25 - utf8.RuneCountInString(input.Text())))
		save.SetSensitive(strings.TrimSpace(input.Text()) != "")
	})
	input.ConnectActivate(func() { save.GrabFocus(); apply() })
	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(k, _ uint, _ gdk.ModifierType) bool {
		if k != gdk.KEY_Escape {
			return false
		}
		setEditing(false)
		return true
	})
	form.AddController(keys)
	form.Append(input)
	form.Append(remaining)
	form.Append(entryEmojiButton(p.h, input, func() bool { return p.ctx.Err() != nil || p.busy }, "profile-face"))
	form.Append(save)
	form.SetVisible(false)
	row.Append(form)
}

func init() {
	registerScreenshotAction("profile", func(h *Host, done func(error)) { openSelfProfile(h); done(nil) })
}
