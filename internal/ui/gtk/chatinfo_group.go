package gtkui

import (
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

// groupAboutSection is the group description and the "Group created
// by …" line (React ChatInfo.tsx "Group Description"). The description is
// WhatsApp markup shown like message text: formatting as Pango attributes
// over plain text (never Pango markup), links clickable and keyboard
// reachable through the http(s)-only open guard.
type groupAboutSection struct {
	p         *chatInfoPanel
	root      *gtk.Box
	edit      *gtk.Button
	topic     *gtk.Label
	topicSel  *pointerSelect // keeps the description a Tab stop while it has links
	created   *gtk.Label
	spans     []view.AttrSpan // the description's styling and links
	menuLinks string          // links of the installed context menu
}

func newGroupAboutSection(p *chatInfoPanel) *groupAboutSection {
	s := &groupAboutSection{p: p}
	s.topic, s.topicSel = infoLinkLabel("", "info-text")
	s.topic.AddCSSClass("info-topic")
	linkLabel(p.h, s.topic, func() []view.AttrSpan { return s.spans }, nil)
	s.created = infoLabel("", "info-muted")
	s.created.AddCSSClass("info-created")
	s.root = infoBlock()
	s.root.AddCSSClass("info-description")
	if p.manager() != nil {
		s.edit = callsButton(iconMsgEdit, i18n.T("Edit group description"), "header-button", func() { p.editGroupText(true) })
		s.root.Append(groupEditable(s.topic, s.edit))
	} else {
		s.root.Append(s.topic)
	}
	s.root.Append(s.created)
	s.Refresh()
	return s
}

func (s *groupAboutSection) Root() gtk.Widgetter { return s.root }

func (s *groupAboutSection) Refresh() {
	g := s.p.group
	if g == nil {
		s.root.SetVisible(false)
		return
	}
	topic := strings.TrimSpace(g.Topic)
	created := view.GroupCreatedLabel(s.ownerName(*g), g.CreatedAt.Local())
	if s.edit != nil {
		can := s.p.canManage(model.DescribeGroup)
		s.edit.SetVisible(can)
		if topic == "" && can {
			topic = i18n.T("Add group description")
		}
	}
	s.setTopic(topic)
	s.topic.SetVisible(topic != "")
	s.created.SetText(created)
	s.created.SetVisible(created != "")
	s.root.SetVisible(topic != "" || created != "")
}

// setTopic shows the description: WhatsApp markup parsed into plain text
// and entities (invalid UTF-8 replaced), styled like a bubble's text.
func (s *groupAboutSection) setTopic(topic string) {
	text, ents := textfmt.Parse(topic, nil)
	text, s.spans = view.RichTextWithNames(text, ents, nil)
	// Enter and the Menu key open its links from the focused label.
	s.topicSel.keyboardLinks(len(uniqueLinks(s.spans)) > 0)
	if key := strings.Join(uniqueLinks(s.spans), "\x00"); key != s.menuLinks {
		s.menuLinks = key
		setLinkMenu(s.topic, s.spans)
	}
	dark := s.p.h.c != nil && s.p.h.c.Dark != nil && s.p.h.c.Dark()
	setRichText(s.topic, text, s.spans, textStyle{dark: dark, noHyphens: true})
}

// ownerName names the group's creator: the member's name, the cached
// contact name, else the number.
func (s *groupAboutSection) ownerName(g model.GroupInfo) string {
	if g.OwnerJID == "" {
		return ""
	}
	self := s.p.selfJID()
	for _, m := range g.Members {
		if m.JID == g.OwnerJID {
			if self != "" && m.JID == self {
				return view.MemberTitle(m, self)
			}
			if strings.TrimSpace(m.Name) != "" {
				return m.Name
			}
		}
	}
	if n, ok := s.p.h.Name(g.OwnerJID); ok && n != "" {
		return n
	}
	return view.MemberTitle(model.Member{JID: g.OwnerJID}, self)
}

func (s *groupAboutSection) Close() {}
