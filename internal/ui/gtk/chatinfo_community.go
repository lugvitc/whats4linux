package gtkui

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The "Community" block of a community sub-group's info page (React
// ChatInfo.tsx community row): the community's name and a "Community ·
// View groups" row that opens its home on the Communities tab. The
// announcement group adds who may post there.

const (
	infoSecCommunity   = "community"
	infoCommunityOrder = 5 // between the profile and the description

	// communityNameTimeout bounds the background community-name lookup.
	communityNameTimeout = 10 * time.Second
)

func init() { registerCommunityInfo() }

// registerCommunityInfo registers the info section (init; tests call it
// after isolateExtensions and isolateInfoSections).
func registerCommunityInfo() {
	registerInfoSection(infoSectionSpec{ID: infoSecCommunity, Order: infoCommunityOrder, New: newCommunityInfoSection})
}

// hasCommunitySection reports whether chat's info shows the community
// block: a group linked to a community other than itself.
func hasCommunitySection(chat model.Chat) bool {
	parent := strings.TrimSpace(chat.ParentJID)
	return chat.Kind == model.ChatGroup && !chat.IsParent && parent != "" && parent != chat.ID
}

// communityInfoSection is the block. Main thread only.
type communityInfoSection struct {
	h        *Host
	c        model.Community // the community (Name "" until known)
	root     *gtk.Box
	button   *gtk.Button
	name     *gtk.Label
	sub      *gtk.Label
	avatar   *squareAvatar
	note     *gtk.Label // announcement group only
	a11yName string     // the button's accessible name (GTK has no getter)
	cancel   context.CancelFunc
	closed   bool
}

// newCommunityInfoSection builds the block for a community sub-group;
// nil for other chats and without a Communities tab to open.
func newCommunityInfoSection(h *Host, chat model.Chat, _ infoNav) infoSection {
	if h == nil || !hasCommunitySection(chat) || communitiesTabOf(h) == nil {
		return nil
	}
	s := &communityInfoSection{h: h, c: model.Community{JID: strings.TrimSpace(chat.ParentJID)}}
	s.name = gtk.NewLabel("")
	s.name.AddCSSClass("info-row-title")
	s.name.SetXAlign(0)
	s.name.SetEllipsize(pango.EllipsizeEnd)
	sub := gtk.NewLabel(i18n.T("Community · View groups"))
	s.sub = sub
	sub.AddCSSClass("info-muted")
	sub.SetXAlign(0)
	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	text.Append(s.name)
	text.Append(sub)
	box := gtk.NewBox(gtk.OrientationHorizontal, 12)
	s.avatar = newSquareAvatar(h, s.c.JID, chat.ParentName, 48)
	s.avatar.hydrate(h.communityPool())
	box.Append(s.avatar.root)
	box.Append(text)
	s.button = gtk.NewButton()
	s.button.AddCSSClass("info-row-button")
	s.button.AddCSSClass("info-community")
	s.button.SetChild(box)
	s.button.ConnectClicked(s.open)

	s.note = infoLabel(i18n.T("Only community admins can send announcements. Members can react to posts."), "info-muted")
	s.note.AddCSSClass("info-community-note")
	s.note.SetVisible(chat.IsDefaultSub)

	s.root = infoBlock()
	s.root.AddCSSClass("info-community-block")
	s.root.Append(s.button)
	s.root.Append(s.note)
	s.setName(chat.ParentName)
	s.resolveName()
	return s
}

func (s *communityInfoSection) Root() gtk.Widgetter { return s.root }
func (s *communityInfoSection) Refresh()            {}

// Close stops the name lookup.
func (s *communityInfoSection) Close() {
	s.closed = true
	if s.cancel != nil {
		s.cancel()
	}
}

// setName shows the community's name ("Community" while unknown).
func (s *communityInfoSection) setName(name string) {
	s.c.Name = strings.TrimSpace(name)
	shown := s.c.Name
	if shown == "" {
		shown = i18n.T("Community")
	}
	s.name.SetText(shown)
	if s.c.GroupCount > 0 {
		s.sub.SetText(i18n.T("Community") + " · " + communitySubtitle(s.c))
	}
	if p := hubOf(s.h).panel; p != nil && p.chat.ParentJID == s.c.JID && s.c.Name != "" {
		p.chat.ParentName = s.c.Name
		if p.profile != nil {
			p.profile.Refresh()
		}
	}
	s.a11yName = i18n.Tf("View groups of %s", shown)
	s.button.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(s.a11yName), *coreglib.NewValue(i18n.T("Opens the community's home"))})
}

// resolveName names the community from the Communities tab's list, else
// from a background ListCommunities.
func (s *communityInfoSection) resolveName() {
	if t := communitiesTabOf(s.h); t != nil {
		if r := t.rows[s.c.JID]; r != nil && strings.TrimSpace(r.c.Name) != "" {
			s.c.GroupCount = r.c.GroupCount
			s.setName(r.c.Name)
			return
		}
	}
	svc, ok := s.h.Backend().(model.CommunityService)
	c := s.h.Context()
	if !ok || c == nil || c.Post == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctxOf(c), communityNameTimeout)
	s.cancel = cancel
	jid := s.c.JID
	go func() {
		defer cancel()
		list, err := svc.ListCommunities(ctx)
		name := communityNameIn(list, jid)
		count := 0
		for _, c := range list {
			if c.JID == jid {
				count = c.GroupCount
				break
			}
		}
		c.Post(func() {
			if s.closed {
				return
			}
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					log.Printf("community name %s: %v", jid, err)
				}
				return
			}
			if name != "" {
				s.c.GroupCount = count
				s.setName(name)
			}
		})
	}()
}

// communityNameIn is the name of community jid in list ("" when absent).
func communityNameIn(list []model.Community, jid string) string {
	for _, c := range list {
		if c.JID == jid {
			return strings.TrimSpace(c.Name)
		}
	}
	return ""
}

// Keep the current chat and Group info open when browsing its parent.
func (s *communityInfoSection) open() {
	h, c := s.h, s.c
	returnToCommunity(h, c)
}
