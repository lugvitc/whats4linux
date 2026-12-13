package gtkui

import (
	"strings"
	"unicode"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The business card bubble part (plan task 7): the footer and actions of a
// WhatsApp Business buttons, template, list or interactive message
// (model.BusinessCard). The title and body are the message's text (the
// title is its bold first line: never shown again here) and header media
// is the message's media, so both render like any message. Below them:
// the muted footer, then one button per action, list rows grouped under
// their section titles with their description, and a status line for
// replies (business_reply.go).
//
// Everything on a card comes from a remote sender: it is shown with
// SetText only (never Pango markup), bidi controls and control
// characters removed, and acted on only through guards: a link opens
// through the app's opener (http/https with a host, model.CardURL then
// view.OpenableLink), a call button copies the number (no tel: launch), a
// copy button copies the code, and a reply names only the action's index
// and ID (the backend re-reads the stored card).

const (
	businessCardPartID = "business-card"
	businessCardMinW   = 240
)

// Seams (tests replace them).
var (
	// businessCardOpen opens a card's link (the app's link opener).
	businessCardOpen = openLink
	// businessCardClipboard puts text on w's clipboard.
	businessCardClipboard = func(w *gtk.Widget, text string) { w.Clipboard().SetText(text) }
	// businessCardA11y sets w's accessible label and description.
	businessCardA11y = func(w gtk.Widgetter, label, desc string) {
		props := []gtk.AccessibleProperty{gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyDescription}
		vals := []coreglib.Value{*coreglib.NewValue(label), *coreglib.NewValue(desc)}
		gtk.BaseWidget(w).UpdateProperty(props, vals)
	}
)

func init() { registerBusinessCardExtensions() }

// registerBusinessCardExtensions registers the card part (init; tests call
// it after isolateExtensions). It sits below the text, before the link
// preview (Order 10).
func registerBusinessCardExtensions() {
	registerBubblePart(BubblePartSpec{ID: businessCardPartID, Slot: SlotBelowText, Order: 5, New: newBusinessCardPart})
	registerBusinessReplyExtensions()
}

// businessCardPart is the card of one timeline row.
type businessCardPart struct {
	h       *Host
	root    *gtk.Box
	footer  *gtk.Label
	actions *gtk.Box // section titles and action buttons, rebuilt per bind
	status  *gtk.Label
	rows    []*businessCardRow

	bound bool
	chat  model.Chat
	msg   model.Message
}

// businessCardRow is one action button of a bound card.
type businessCardRow struct {
	btn    *gtk.Button
	label  *gtk.Label
	desc   *gtk.Label
	index  int
	action model.CardAction
}

func newBusinessCardPart(h *Host) BubblePart {
	p := &businessCardPart{h: h}
	p.root = gtk.NewBox(gtk.OrientationVertical, 4)
	p.root.SetObjectProperty("accessible-role", gtk.AccessibleRoleGroup)
	p.root.AddCSSClass("business-card")
	p.root.SetSizeRequest(businessCardMinW, -1)
	businessCardA11y(p.root, i18n.T("Business message actions"), "")

	p.footer = businessCardLabel("business-card-footer")
	p.actions = gtk.NewBox(gtk.OrientationVertical, 4)
	p.actions.AddCSSClass("business-card-actions")
	p.status = businessCardLabel("business-card-status")
	p.root.Append(p.footer)
	p.root.Append(p.actions)
	p.root.Append(p.status)
	return p
}

// businessCardLabel is a wrapping, start-aligned plain-text label.
func businessCardLabel(class string) *gtk.Label {
	l := gtk.NewLabel("")
	l.AddCSSClass(class)
	l.SetXAlign(0)
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar)
	l.SetUseMarkup(false)
	l.SetVisible(false)
	return l
}

func (p *businessCardPart) Root() gtk.Widgetter { return p.root }

// Bind shows b.Msg's card: false (hidden) without one or for a deleted
// message.
func (p *businessCardPart) Bind(b BubbleBinding) bool {
	p.Unbind()
	c := b.Msg.Card
	if c == nil || b.Msg.Deleted || b.Msg.Kind == model.KindDeleted {
		return false
	}
	footer := businessCardText(c.Footer, true)
	if footer == "" && len(c.Actions) == 0 {
		return false
	}
	p.bound, p.chat, p.msg = true, b.Chat, b.Msg
	p.footer.SetText(footer)
	p.footer.SetVisible(footer != "")
	section := ""
	for i, a := range c.Actions {
		if s := businessCardText(a.Section, false); s != "" && s != section {
			head := businessCardLabel("business-card-section")
			head.SetText(s)
			head.SetVisible(true)
			p.actions.Append(head)
			section = s
		}
		r := p.newRow(i, a)
		p.rows = append(p.rows, r)
		p.actions.Append(r.btn)
	}
	p.actions.SetVisible(len(p.rows) > 0)
	if p.h != nil {
		businessStateOf(p.h).parts[p] = true
	}
	p.render()
	return true
}

// Unbind drops the card (row recycled or message changed).
func (p *businessCardPart) Unbind() {
	if p.h != nil && p.bound {
		delete(businessStateOf(p.h).parts, p)
	}
	for c := p.actions.FirstChild(); c != nil; c = p.actions.FirstChild() {
		p.actions.Remove(c)
	}
	p.rows = nil
	p.bound, p.chat, p.msg = false, model.Chat{}, model.Message{}
	p.footer.SetText("")
	p.status.SetText("")
	p.status.SetVisible(false)
}

// newRow builds the button of action i.
func (p *businessCardPart) newRow(i int, a model.CardAction) *businessCardRow {
	r := &businessCardRow{index: i, action: a}
	r.label = gtk.NewLabel(businessActionText(a))
	r.label.AddCSSClass("business-card-action-label")
	r.label.SetUseMarkup(false)
	r.label.SetWrap(true)
	r.label.SetWrapMode(pango.WrapWordChar)
	r.label.SetJustify(gtk.JustifyCenter)
	r.label.SetHExpand(true)
	r.desc = businessCardLabel("business-card-action-desc")
	r.desc.SetJustify(gtk.JustifyCenter)
	r.desc.SetXAlign(0.5)
	desc := businessCardText(a.Description, false)
	if a.Kind == model.ActionUnsupported {
		desc = i18n.T("Use WhatsApp on your phone")
	}
	r.desc.SetText(desc)
	r.desc.SetVisible(desc != "")

	col := gtk.NewBox(gtk.OrientationVertical, 0)
	col.Append(r.label)
	col.Append(r.desc)
	r.btn = gtk.NewButton()
	r.btn.AddCSSClass("business-card-action")
	r.btn.AddCSSClass(businessActionClass[a.Kind])
	if a.Section != "" {
		r.btn.AddCSSClass("row") // a list row: start-aligned like WhatsApp's menu
		r.label.SetJustify(gtk.JustifyLeft)
		r.label.SetXAlign(0)
		r.desc.SetJustify(gtk.JustifyLeft)
		r.desc.SetXAlign(0)
	}
	r.btn.SetChild(col)
	if tip := businessActionTooltip(a); tip != "" {
		r.btn.SetTooltipText(tip)
	}
	label, adesc := businessActionA11y(a)
	businessCardA11y(r.btn, label, adesc)
	r.btn.ConnectClicked(func() { p.activate(r) })
	return r
}

// render updates what depends on state: which buttons work, the status.
func (p *businessCardPart) render() {
	if !p.bound {
		return
	}
	st := businessStateOf(p.h)
	key := businessKey(p.msg.ChatID, p.msg.ID)
	busy := st.inflight[key]
	for _, r := range p.rows {
		on := r.action.Kind != model.ActionUnsupported
		if r.action.Kind == model.ActionReply {
			on = !busy && p.replyEnabled(r.action)
		}
		r.btn.SetSensitive(on)
	}
	s := st.status[key]
	p.status.SetText(s.text)
	p.status.SetVisible(s.text != "")
	setClass(gtk.BaseWidget(p.status), "error", s.err)
}

// activate runs row r's action.
func (p *businessCardPart) activate(r *businessCardRow) {
	if !p.bound {
		return
	}
	a := r.action
	switch a.Kind {
	case model.ActionURL:
		if u, ok := model.CardURL(a.Value); ok {
			businessCardOpen(u)
		}
	case model.ActionCall:
		// Linux desktops rarely handle tel: (user decision): copy instead.
		if model.CardPhone(a.Value) {
			businessCardClipboard(gtk.BaseWidget(r.btn), a.Value)
			p.h.Toast(i18n.T("Number copied"))
		}
	case model.ActionCopy:
		if a.Value != "" {
			businessCardClipboard(gtk.BaseWidget(r.btn), a.Value)
			p.h.Toast(i18n.T("Code copied"))
		}
	case model.ActionReply:
		p.reply(r)
	}
}

var businessActionClass = map[model.CardActionKind]string{
	model.ActionUnsupported: "unsupported",
	model.ActionReply:       "reply",
	model.ActionURL:         "url",
	model.ActionCall:        "call",
	model.ActionCopy:        "copy",
}

// businessActionText is the button text of a: its label, else a fallback
// for its kind (an unsupported action may have none).
func businessActionText(a model.CardAction) string {
	if l := businessCardText(a.Label, false); l != "" {
		return l
	}
	switch a.Kind {
	case model.ActionURL:
		return i18n.T("Open link")
	case model.ActionCall:
		return i18n.T("Call")
	case model.ActionCopy:
		return i18n.T("Copy code")
	}
	return i18n.T("Not supported here")
}

// businessActionTooltip is a's tooltip: the link it opens (safe text),
// the number it copies, or why it does not work here.
func businessActionTooltip(a model.CardAction) string {
	switch a.Kind {
	case model.ActionURL:
		return previewTooltip(a.Value)
	case model.ActionCall:
		return i18n.Tf("Copy %s", a.Value)
	case model.ActionUnsupported:
		return i18n.T("Use WhatsApp on your phone")
	}
	return ""
}

// businessActionA11y is a's accessible name and description: what the
// button does with its label (the link's host, the number), then the row
// description and section.
func businessActionA11y(a model.CardAction) (label, desc string) {
	text := businessActionText(a)
	switch a.Kind {
	case model.ActionReply:
		label = i18n.Tf("Reply: %s", text)
	case model.ActionURL:
		label = i18n.Tf("Open link: %s", text)
		if host := previewDomain(a.Value); host != "" {
			label = i18n.Tf("Open link: %s (%s)", text, host)
		}
	case model.ActionCall:
		label = i18n.Tf("Copy number: %s (%s)", text, a.Value)
	case model.ActionCopy:
		label = i18n.Tf("Copy code: %s", text)
	default:
		label = text
	}
	hint := ""
	if a.Kind == model.ActionUnsupported {
		hint = i18n.T("Use WhatsApp on your phone")
	}
	return label, joinNonEmpty(" · ", businessCardText(a.Description, false), businessCardText(a.Section, false), hint)
}

// businessCardText is sender text as a card shows it: valid UTF-8 without
// bidi embedding/override/isolate marks or control characters (they could
// disguise what a button says), trimmed; line breaks are kept only when
// multiline, else they become spaces. Joiners stay (emoji sequences).
func businessCardText(s string, multiline bool) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' && multiline:
			return r
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069,
			r == 0x200E, r == 0x200F, r == 0x061C, unicode.IsControl(r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "�"))
	return strings.TrimSpace(s)
}
