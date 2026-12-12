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
