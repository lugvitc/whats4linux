package gtkui

import (
	"slices"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Community + subgroup stacked avatar geometry inside the rowAvatarSize
// (48px) column. Smaller icons give a cleaner offset between parent and group.
const (
	pairParentAvatarSize = 28
	pairGroupAvatarSize  = 26
)

// Keep the same avatar widgets when a list item is rebound. Changing JIDs
// invalidates in-flight loads and drops the previous picture immediately.
type communityPair struct {
	root          *gtk.Overlay
	parent, group *squareAvatar
}

func (h *Host) communityPool() *avatarPool {
	if h.sidebar == nil {
		return nil
	}
	if h.sidebar.communityPhotos == nil {
		h.sidebar.communityPhotos = newAvatarPool(h.Context(), ctxOf(h.Context()))
	}
	return h.sidebar.communityPhotos
}

func (a *squareAvatar) bindTo(jid, name string, pool *avatarPool) {
	a.name = name
	if a.jid == jid && a.pool == pool {
		return
	}
	a.jid = jid
	a.showPlaceholder()
	if a.image != nil {
		a.image.Clear()
	}
	a.hydrate(pool)
}

func (p *communityPair) reload(jid string) {
	for _, a := range []*squareAvatar{p.parent, p.group} {
		if a.jid == jid {
			a.hydrate(a.pool)
		}
	}
}

func (r *chatRow) bindCommunity(c model.Chat) {
	if r.pair == nil {
		p := &communityPair{
			root:   gtk.NewOverlay(),
			parent: newSquareAvatar(r.host, "", "", pairParentAvatarSize),
			group:  newRoundGroupAvatar(r.host, "", "", pairGroupAvatarSize),
		}
		// As large as a chat row's avatar at every UI scale: the names of
		// community rows line up with the other chats'.
		root := p.root
		side := scaleSize(rowAvatarSize, uiScalePercent)
		root.SetSizeRequest(side, side)
		root.SetHAlign(gtk.AlignCenter)
		root.SetVAlign(gtk.AlignCenter)
		followUIScale(root, func(percent int) {
			side := scaleSize(rowAvatarSize, percent)
			root.SetSizeRequest(side, side)
		})
		p.parent.root.SetHAlign(gtk.AlignStart)
		p.parent.root.SetVAlign(gtk.AlignStart)
		p.root.SetChild(p.parent.root)
		p.group.root.SetHAlign(gtk.AlignEnd)
		p.group.root.SetVAlign(gtk.AlignEnd)
		p.group.root.AddCSSClass("linked-avatar")
		p.root.AddOverlay(p.group.root)
		r.root.Prepend(p.root)
		r.pair = p
		r.parent = newRowLabel("chat-preview")
		r.parent.SetHExpand(true)
		r.parentLine = gtk.NewBox(gtk.OrientationHorizontal, 4)
		r.parentLine.Append(r.parent)
		r.parentLine.SetVisible(false)
		r.text.Prepend(r.parentLine)
	}
	name := c.ParentName
	if name == "" {
		name = i18n.T("Community")
	}
	r.parent.SetText(name)
	if !r.parentLine.Visible() {
		r.top.Remove(r.time)
		r.parentLine.Append(r.time)
		r.parentLine.SetVisible(true)
	}
	r.root.AddCSSClass("linked-chat")
	gtk.BaseWidget(r.avatar.Root).SetVisible(false)
	r.pair.root.SetVisible(true)
	pool := r.host.communityPool()
	r.pair.parent.bindTo(c.ParentJID, name, pool)
	r.pair.group.bindTo(c.ID, c.Name, pool)
}

// Index once per list update, ignoring inbox pin order and the archive split.
type communityRecent struct {
	announcement string
	groups       []model.Chat
	latest       time.Time
}

func recentCommunities(chats []model.Chat) map[string]*communityRecent {
	byParent := map[string]*communityRecent{}
	for _, c := range chats {
		if !hasCommunitySection(c) {
			continue
		}
		r := byParent[c.ParentJID]
		if r == nil {
			r = &communityRecent{}
			byParent[c.ParentJID] = r
		}
		if c.LastAt.After(r.latest) {
			r.latest = c.LastAt
		}
		if c.IsDefaultSub {
			r.announcement = c.ID
			continue
		}
		r.groups = append(r.groups, c)
	}
	for _, r := range byParent {
		slices.SortStableFunc(r.groups, func(a, b model.Chat) int { return b.LastAt.Compare(a.LastAt) })
		r.groups = r.groups[:min(len(r.groups), 2)]
	}
	return byParent
}

func (r *communityRecent) activity() time.Time {
	if r == nil {
		return time.Time{}
	}
	return r.latest
}

func (t *communitiesTab) orderByActivity(recent map[string]*communityRecent) {
	slices.SortStableFunc(t.order, func(a, b *communityRow) int { return recent[b.c.JID].activity().Compare(recent[a.c.JID].activity()) })
	for i, r := range t.order {
		if r.row.Index() != i {
			t.list.Remove(r.row)
			t.list.Insert(r.row, i)
		}
	}
	t.list.InvalidateFilter()
}

func (t *communitiesTab) recent() map[string]*communityRecent {
	if t.h.sidebar == nil {
		return nil
	}
	return recentCommunities(t.h.sidebar.list.chats)
}

func (t *communitiesTab) previewRows(r *communityRow, recent *communityRecent) {
	ann := r.c.AnnouncementJID
	var groups []model.CommunityGroup
	if recent != nil && recent.announcement != "" {
		ann = recent.announcement
	}
	if ann != "" {
		groups = append(groups, model.CommunityGroup{JID: ann, IsAnnouncement: true, IsJoined: true})
	}
	if recent != nil {
		for _, ch := range recent.groups {
			groups = append(groups, model.CommunityGroup{JID: ch.ID, Name: ch.Name, IsJoined: true})
		}
	}
	for i, g := range groups {
		if i < len(r.previews) && r.previews[i].g.JID == g.JID && r.previews[i].g.IsAnnouncement == g.IsAnnouncement {
			row := r.previews[i]
			row.g = g
			row.update(t.h, false)
			if row.avatar.pool != t.pool {
				row.avatar.hydrate(t.pool)
			}
			continue
		}
		for len(r.previews) > i {
			r.body.Remove(r.previews[len(r.previews)-1].button)
			r.previews = r.previews[:len(r.previews)-1]
		}
		row := newCommunityGroupRow(t.h, g, false, func() { t.selectGroup(r.c, g) })
		row.button.AddCSSClass("community-preview")
		row.avatar.hydrate(t.pool)
		r.body.Append(row.button)
		r.previews = append(r.previews, row)
	}
	for len(r.previews) > len(groups) {
		i := len(r.previews) - 1
		r.body.Remove(r.previews[i].button)
		r.previews = r.previews[:i]
	}
}

func (r *communityGroupRow) update(h *Host, detail bool) {
	g := r.g
	chat := model.Chat{ID: g.JID, Name: g.Name, Kind: model.ChatGroup}
	now := time.Now()
	if s := h.sidebar; s != nil {
		if c, ok := s.list.chat(g.JID); ok && g.IsJoined {
			chat = c
		}
		now = s.now()
		r.summary.names = s.mentionName
	}
	if g.IsAnnouncement {
		chat.Name = i18n.T("Announcements")
		chat.Pinned = detail
	}

	if s := h.sidebar; s != nil {
		setClass(&r.button.Widget, "selected", s.list.selected == g.JID)
	}
	muted := view.IsMuted(chat, now)
	if r.last.ID != "" && view.SameChat(chat, r.last) && r.lastMuted == muted {
		return
	}
	r.last, r.lastMuted = chat, muted
	r.summary.bind(chat, false, false, now)
	if chat.LastAt.IsZero() && g.IsJoined {
		r.summary.preview.SetText("")
	}

	r.summary.time.SetVisible(!chat.LastAt.IsZero())
	if !g.IsJoined {
		label := i18n.T("Request to join")
		if _, ok := h.Backend().(model.GroupJoinService); ok {
			label = joinRowLabel(g)
		}
		r.summary.preview.SetText(label)
	}

}

func (t *communitiesTab) selectGroup(parent model.Community, g model.CommunityGroup) {
	if !g.IsJoined || g.JID == "" || t.h.sidebar == nil {
		return
	}
	chat := communityGroupChat(parent.JID, g)
	chat.ParentName = parent.Name
	t.h.sidebar.openInPlace(chat)
	if t.home != nil {
		t.h.RegisterChatBack(g.JID, func(h *Host) bool { return returnToCommunity(h, parent) })
	}
}

func (t *communitiesTab) refreshActivity() {
	if !t.shown {
		return
	}
	if t.home != nil {
		for _, r := range t.home.groupRows() {
			r.update(t.h, true)
		}
		return
	}
	if t.loaded {
		recent := t.recent()
		// Move newly active communities up without reloading pictures or metadata.
		if !slices.IsSortedFunc(t.order, func(a, b *communityRow) int { return recent[b.c.JID].activity().Compare(recent[a.c.JID].activity()) }) {
			t.orderByActivity(recent)
		}
		for _, r := range t.order {
			t.previewRows(r, recent[r.c.JID])
		}
	}
}
