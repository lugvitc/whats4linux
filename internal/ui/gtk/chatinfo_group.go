package gtkui

import (
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// groupAboutSection is the group description and the "Group created
// by …" line (React ChatInfo.tsx "Group Description").
type groupAboutSection struct {
	p       *chatInfoPanel
	root    *gtk.Box
	topic   *gtk.Label
	created *gtk.Label
}

func newGroupAboutSection(p *chatInfoPanel) *groupAboutSection {
	s := &groupAboutSection{p: p}
	s.topic = infoLabel("", "info-text")
	s.topic.AddCSSClass("info-topic")
	s.created = infoLabel("", "info-muted")
	s.created.AddCSSClass("info-created")
	s.root = infoBlock()
	s.root.AddCSSClass("info-description")
	s.root.Append(s.topic)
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
	s.topic.SetText(topic)
	s.topic.SetVisible(topic != "")
	s.created.SetText(created)
	s.created.SetVisible(created != "")
	s.root.SetVisible(topic != "" || created != "")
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
