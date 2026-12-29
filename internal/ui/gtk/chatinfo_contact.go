package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// contactAboutSection is the About, Phone and "Business account" blocks
// of a contact (React ChatInfo.tsx; the business line is a WhatsApp Web
// gap React did not fill).
type contactAboutSection struct {
	p        *chatInfoPanel
	root     *gtk.Box
	about    *gtk.Label
	phoneBox *gtk.Box
	phone    *gtk.Label
	business *gtk.Box
}

func newContactAboutSection(p *chatInfoPanel) *contactAboutSection {
	s := &contactAboutSection{p: p}

	aboutBox := infoBlock()
	aboutBox.AddCSSClass("info-about")
	aboutBox.Append(infoLabel(i18n.T("About"), "info-caption"))
	s.about = infoLabel("", "info-text")
	aboutBox.Append(s.about)

	s.phoneBox = infoBlock()
	s.phoneBox.AddCSSClass("info-phone")
	s.phoneBox.Append(infoLabel(i18n.T("Phone"), "info-caption"))
	s.phone = infoLabel("", "info-text")
	s.phoneBox.Append(s.phone)

	s.business = infoBlock()
	s.business.AddCSSClass("info-business")
	s.business.Append(infoLabel(i18n.T("Business account"), "info-text"))

	s.root = gtk.NewBox(gtk.OrientationVertical, 0)
	s.root.Append(aboutBox)
	s.root.Append(s.phoneBox)
	s.root.Append(s.business)
	s.Refresh()
	return s
}

func (s *contactAboutSection) Root() gtk.Widgetter { return s.root }

func (s *contactAboutSection) Refresh() {
	ci := model.ContactInfo{}
	if s.p.contact != nil {
		ci = *s.p.contact
	}
	s.about.SetText(aboutText(ci))
	phone := contactPhone(ci, s.p.chat.ID)
	s.phone.SetText(phone)
	s.phoneBox.SetVisible(phone != "")
	s.business.SetVisible(ci.IsBusiness)
}

func (s *contactAboutSection) Close() {}

// Keep actions tied to the contact being inspected. A profile opened from a
// group can have a different peer from the conversation behind the panel.
func (p *chatInfoPanel) contactActions() gtk.Widgetter {
	row := gtk.NewBox(gtk.OrientationHorizontal, 16)
	row.SetHAlign(gtk.AlignCenter)
	row.SetMarginTop(12)
	add := func(label string, icon iconDef, run func()) {
		col := gtk.NewBox(gtk.OrientationVertical, 7)
		b := callsButton(icon, label, "calls-action-button", run)
		b.SetHAlign(gtk.AlignCenter)
		col.Append(b)
		caption := callsLabel(label, "calls-caption")
		caption.SetXAlign(.5)
		col.Append(caption)
		row.Append(col)
	}
	h, chat := p.h, p.chat
	add(i18n.T("Message"), railChats, func() {
		chat.Name = p.displayName()
		h.CloseSidePanel(chatInfoPanelID)
		if current, open := h.OpenChat(); !open || current.ID != chat.ID {
			h.SelectChatWith(chat)
		}
		if h.chat != nil && h.chat.ChatID() == chat.ID {
			h.chat.selectMessages(false)
			if !h.composerLocked() {
				h.ComposerFocus()
			}
		}
	})
	if callHeaderVisible(h, chat) {
		dial := func(video bool) func() {
			if callService(h) == nil || video && callVideoService(h) == nil {
				return nil
			}
			return func() {
				if p.blocked() {
					h.Toast(i18n.T("Unblock this contact to call them"))
					return
				}
				placeCallKind(h, chat, video)
			}
		}
		add(i18n.T("Voice"), iconChatPhone, dial(false))
		add(i18n.T("Video"), callVideoIcon, dial(true))
	}
	return row
}
