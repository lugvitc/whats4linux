package gtkui

import (
	"fmt"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// The contact card bubble part (KindContact). React showed shared
// contacts as text; the card follows WhatsApp Web: avatar initials, name,
// phone, here with a "Copy number" button per contact.

const (
	contactCardMaxRows    = 3
	contactCardAvatarSize = 40
)

// iconContactCopy is the "Copy number" icon (Material "content_copy").
var iconContactCopy = iconDef{24, "M16 1H4c-1.1 0-2 .9-2 2v14h2V3h12V1zm3 4H8c-1.1 0-2 .9-2 2v14c0 1.1.9 2 2 2h11c1.1 0 2-.9 2-2V7c0-1.1-.9-2-2-2zm0 16H8V7h11v14z"}

// contactCardPart is the contact card of one timeline row.
type contactCardPart struct {
	h     *Host
	root  *gtk.Box
	title *gtk.Label
	rows  []*contactCardRow
	more  *gtk.Label
	bound bool
}

// contactCardRow is one shared contact: avatar, name, phone, copy button.
type contactCardRow struct {
	box    *gtk.Box
	avatar *Avatar
	name   *gtk.Label
	phone  *gtk.Label
	copy   *gtk.Button
	number string // "+digits" copied by the button
}

func newContactCardPart(h *Host) BubblePart {
	p := &contactCardPart{h: h}
	p.title = gtk.NewLabel("")
	p.title.AddCSSClass("contact-card-title")
	p.title.SetXAlign(0)
	p.title.SetWrap(true)
	p.title.SetWrapMode(pango.WrapWordChar)
	p.title.SetLines(2)
	p.title.SetEllipsize(pango.EllipsizeEnd)
	p.more = gtk.NewLabel("")
	p.more.AddCSSClass("contact-card-more")
	p.more.SetXAlign(0)

	p.root = gtk.NewBox(gtk.OrientationVertical, 4)
	p.root.AddCSSClass("contact-card")
	p.root.SetSizeRequest(240, -1)
	p.root.Append(p.title)
	// Initials only: a shared contact is not necessarily a WhatsApp user
	// we may fetch a picture of.
	var dark func() bool
	if c := h.Context(); c != nil {
		dark = c.Dark
	}
	initials := &Context{Dark: dark}
	for range contactCardMaxRows {
		r := newContactCardRow(h, initials)
		p.root.Append(r.box)
		p.rows = append(p.rows, r)
	}
	p.root.Append(p.more)
	return p
}

func newContactCardRow(h *Host, initials *Context) *contactCardRow {
	r := &contactCardRow{}
	r.avatar = NewAvatar(initials, "", "", contactCardAvatarSize)
	gtk.BaseWidget(r.avatar.Root).AddCSSClass("contact-card-avatar")
	r.name = gtk.NewLabel("")
	r.name.AddCSSClass("contact-card-name")
	r.name.SetXAlign(0)
	r.name.SetEllipsize(pango.EllipsizeEnd)
	r.phone = gtk.NewLabel("")
	r.phone.AddCSSClass("contact-card-phone")
	r.phone.SetXAlign(0)
	mouseSelectable(r.phone) // copyable, but no Tab stop (label_select.go)
	r.phone.SetEllipsize(pango.EllipsizeEnd)
	col := gtk.NewBox(gtk.OrientationVertical, 0)
	col.SetHExpand(true)
	col.SetVAlign(gtk.AlignCenter)
	col.Append(r.name)
	col.Append(r.phone)

	r.copy = gtk.NewButton()
	r.copy.AddCSSClass("contact-card-copy")
	r.copy.SetVAlign(gtk.AlignCenter)
	r.copy.SetTooltipText(i18n.T("Copy number"))
	pollA11yLabel(r.copy, i18n.T("Copy number"))
	r.copy.SetChild(newIcon(iconContactCopy, 18, "contact-card-copy-icon"))
	r.copy.ConnectClicked(func() { contactCardCopy(h, gtk.BaseWidget(r.copy), r.number) })

	r.box = gtk.NewBox(gtk.OrientationHorizontal, 12)
	r.box.AddCSSClass("contact-card-row")
	r.box.Append(r.avatar.Root)
	r.box.Append(col)
	r.box.Append(r.copy)
	return r
}

func (p *contactCardPart) Root() gtk.Widgetter { return p.root }

// Bind shows b.Msg's contact card; false when it has none (the message
// text shows instead).
func (p *contactCardPart) sameBinding(prev, next BubbleBinding) bool {
	return prev.Host == next.Host &&
		prev.Msg.Kind == next.Msg.Kind &&
		prev.Msg.Deleted == next.Msg.Deleted &&
		prev.Msg.Contact != nil && prev.Msg.Contact == next.Msg.Contact
}

func (p *contactCardPart) Bind(b BubbleBinding) bool {
	card := b.Msg.Contact
	if card == nil || len(card.Contacts) == 0 {
		p.Unbind()
		return false
	}
	p.bound = true
	n := len(card.Contacts)
	p.title.SetText(contactCardTitle(*card))
	p.title.SetVisible(n > 1)
	for i, r := range p.rows {
		r.box.SetVisible(i < n)
		if i >= n {
			r.number = ""
			continue
		}
		sc := card.Contacts[i]
		name := contactCardName(sc, "")
		if n == 1 {
			name = contactCardName(sc, card.DisplayName)
		}
		r.number = contactCardNumber(sc)
		id := r.number
		if id == "" {
			id = name
		}
		r.avatar.Update(id, name)
		r.name.SetText(name)
		phone := sc.Phone
		if phone == "" {
			phone = r.number
		}
		r.phone.SetText(phone)
		r.phone.SetVisible(phone != "")
		r.copy.SetVisible(r.number != "")
	}
	more := n - contactCardMaxRows
	p.more.SetText(fmt.Sprintf(i18n.N("+%d more", "+%d more", more), more))
	p.more.SetVisible(more > 0)
	return true
}

// Unbind forgets the bound card.
func (p *contactCardPart) Unbind() {
	p.bound = false
	for _, r := range p.rows {
		r.number = ""
	}
}

// contactCardCopy puts number on the clipboard and toasts.
func contactCardCopy(h *Host, w *gtk.Widget, number string) {
	if number == "" {
		return
	}
	w.Clipboard().SetText(number)
	h.Toast(i18n.T("Number copied"))
}
