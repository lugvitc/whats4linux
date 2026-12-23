package gtkui

import (
	"context"
	"errors"
	"log"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The selected community occupies the left sidebar. Its metadata is
// available separately through Community info in the overflow menu.
const (
	communityHomeID = "community-home"

	communityHeroAvatar  = 80
	communityGroupAvatar = 40
)

// communityGroupRow is one announcement or group row.
type communityGroupRow struct {
	button    *gtk.Button
	summary   *chatRow
	avatar    *squareAvatar
	g         model.CommunityGroup
	last      model.Chat
	lastMuted bool
	a11yName  string // accessible name and description (GTK has no getter)
	a11yDesc  string
}

// communityHome is one shown home. Main thread only.
type communityHome struct {
	h      *Host
	t      *communitiesTab // nil outside a tab (tests)
	c      model.Community
	ctx    context.Context // cancelled on close
	cancel context.CancelFunc
	pool   *avatarPool

	gen        int
	liveGen    int  // gen of the last live answer (CommunityInfo)
	liveFailed bool // that answer was an error
	loading    bool // the live load is in flight
	loaded     bool // details arrived (live or stored)
	failed     bool // the last load failed with nothing shown
	closed     bool
	details    model.CommunityDetails

	root       *gtk.Box
	back       *gtk.Button
	hero       *gtk.Box
	heroScroll *gtk.ScrolledWindow
	heroAvatar *squareAvatar
	topName    *gtk.Label
	topMembers *gtk.Label
	heroName   *gtk.Label
	heroSub    *gtk.Label
	status     *gtk.Label  // loading / error
	retry      *gtk.Button // shown with a load error
	sections   *gtk.Box

	grpHeader    *gtk.Label // "Groups" over the empty text; nil otherwise
	joinedHeader *gtk.Label // "Groups you're in · N"; nil without joined groups
	openHeader   *gtk.Label // "Groups you can join · N"; nil when all are joined
	emptyText    *gtk.Label
	ann          *communityGroupRow
	groups       []*communityGroupRow // joined rows first, then the others
}

// showCommunityHome replaces the community list and starts the cached and live loads.
func showCommunityHome(h *Host, c model.Community) *communityHome {
	if h == nil || strings.TrimSpace(c.JID) == "" {
		return nil
	}
	ctx, cancel := context.WithCancel(ctxOf(h.Context()))
	home := &communityHome{h: h, t: communitiesTabOf(h), c: c, ctx: ctx, cancel: cancel}
	home.pool = newAvatarPool(h.Context(), ctx)
	home.build()
	if t := home.t; t != nil {
		t.closeExtra()
		if t.home != nil {
			t.home.close()
		}
		t.overview.SetVisible(false)
		t.h.sidebar.searchBar.SetVisible(false)
		t.root.Append(home.root)
		t.page, t.home = communityHomeID, home
		t.highlight(c.JID)
	} else {
		h.ShowContent(ContentPage{ID: communityHomeID, Body: home.root, OnClose: home.close})
	}
	home.heroAvatar.hydrate(home.pool)
	home.load(false)
	return home
}

func (p *communityHome) build() {
	name := p.title(p.c.Name)

	p.back = gtk.NewButton()
	p.back.AddCSSClass("community-back")
	p.back.SetVAlign(gtk.AlignCenter)
	p.back.SetTooltipText(i18n.T("Back"))
	p.back.SetChild(newIcon(iconGoBack, backIconSize, ""))
	p.back.ConnectClicked(p.goBack)

	p.topName = gtk.NewLabel(name)
	p.topName.AddCSSClass("community-top-name")
	p.topName.SetXAlign(0)
	p.topName.SetEllipsize(pango.EllipsizeEnd)
	p.topMembers = gtk.NewLabel("")
	p.topMembers.AddCSSClass("community-top-members")
	p.topMembers.SetXAlign(0)
	p.topMembers.SetVisible(false)
	titles := gtk.NewBox(gtk.OrientationVertical, 0)
	titles.SetHExpand(true)
	titles.SetVAlign(gtk.AlignCenter)
	titles.Append(p.topName)

	top := gtk.NewBox(gtk.OrientationHorizontal, 12)
	top.AddCSSClass("community-topbar")
	top.Append(p.back)
	top.Append(titles)
	top.Append(p.moreMenu())

	p.heroAvatar = newSquareAvatar(p.h, p.c.JID, name, communityHeroAvatar)
	p.heroName = gtk.NewLabel(name)
	p.heroName.AddCSSClass("community-hero-name")
	p.heroName.SetJustify(gtk.JustifyCenter)
	p.heroName.SetWrap(true)
	p.heroName.SetWrapMode(pango.WrapWordChar)
	p.heroSub = gtk.NewLabel(communityHeroSubtitle(model.CommunityDetails{}))
	p.heroSub.AddCSSClass("community-hero-subtitle")
	p.heroSub.SetJustify(gtk.JustifyCenter)
	p.heroSub.SetWrap(true)
	p.heroSub.SetWrapMode(pango.WrapWordChar)
	p.heroSub.SetMaxWidthChars(60)
	mouseSelectable(p.heroSub) // copyable, but no Tab stop (label_select.go)
	hero := gtk.NewBox(gtk.OrientationVertical, 0)
	hero.AddCSSClass("community-hero")
	hero.Append(p.heroAvatar.root)
	hero.Append(p.heroName)
	hero.Append(p.topMembers)
	hero.Append(p.heroSub)
	p.hero = hero

	p.status = gtk.NewLabel(i18n.T("Loading groups…"))
	p.status.AddCSSClass("community-status")
	p.status.SetWrap(true)
	p.retry = tabButton(i18n.T("Retry"), func() { p.load(false) })
	p.retry.SetVisible(false)

	p.sections = gtk.NewBox(gtk.OrientationVertical, 0)
	p.sections.SetVisible(false)
	singleTabStop(p.sections) // one Tab stop for the group rows, arrows move between them (a11y_tabstop.go)

	page := gtk.NewBox(gtk.OrientationVertical, 0)

	page.Append(p.status)
	page.Append(p.retry)
	page.Append(p.sections)
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetChild(page)

	p.root = gtk.NewBox(gtk.OrientationVertical, 0)
	p.root.AddCSSClass("community-home")
	p.root.SetHExpand(true)
	p.root.SetVExpand(true)
	p.root.Append(top)
	p.root.Append(scroll)
}

// title is name, else "Community".
func (p *communityHome) title(name string) string {
	if n := strings.TrimSpace(name); n != "" {
		return n
	}
	return i18n.T("Community")
}

// load fetches the details off the main thread. quiet (a live update):
// the shown details stay until the new ones arrive, and a failure keeps
// them. A load with nothing shown also asks a model.CommunityCache for the
// stored details and shows them until the live ones arrive (cachedResult).
func (p *communityHome) load(quiet bool) {
	if p.closed {
		return
	}
	p.gen++
	gen := p.gen
	svc, ok := p.h.Backend().(model.CommunityService)
	c := p.h.Context()
	if !ok || c == nil || c.Post == nil {
		p.showError(i18n.T("Not available"), false)
		return
	}
	if !quiet || !p.loaded {
		p.retry.SetVisible(false)
		p.status.SetText(i18n.T("Loading groups…"))
		p.status.RemoveCSSClass("error")
		p.status.SetVisible(!p.loaded)
	}
	p.loading = true
	ctx, cancel := context.WithTimeout(p.ctx, tabLoadTimeout)
	jid := p.c.JID
	// The stored details have their own context: a failed live load must
	// not cancel them; live details make them useless (cancelled).
	cacheCancel := context.CancelFunc(func() {})
	if cache, ok := svc.(model.CommunityCache); ok && !p.loaded {
		var cctx context.Context
		cctx, cacheCancel = context.WithTimeout(p.ctx, tabLoadTimeout)
		go func() {
			d, err := cache.CachedCommunityInfo(cctx, jid)
			c.Post(func() {
				cacheCancel()
				p.cachedResult(gen, d, err)
			})
		}()
	}
	go func() {
		d, err := svc.CommunityInfo(ctx, jid)
		c.Post(func() {
			cancel()
			if err == nil {
				cacheCancel()
			}
			if gen != p.gen || p.closed {
				return
			}
			p.loading = false
			p.liveGen, p.liveFailed = gen, err != nil
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					log.Printf("community %s: %v", jid, err)
				}
				switch {
				case quiet && p.loaded:
				case p.loaded:
					p.showStale()
				default:
					p.showError(i18n.T("Could not load community details"), true)
				}
				return
			}
			p.fill(d)
			if p.t != nil {
				p.t.groupCountKnown(jid, len(d.Groups)) // the list row counts what the home lists
			}
		})
	}()
}

// cachedResult shows the stored details of load gen until the live ones
// arrive: dropped once live details of gen are shown (or the home moved
// on), and on error (the live load still runs). When the live load of gen
// already failed they are shown with the "could not refresh" note.
func (p *communityHome) cachedResult(gen int, d model.CommunityDetails, err error) {
	if gen != p.gen || p.closed || (p.liveGen == gen && !p.liveFailed) {
		return
	}
	if err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, model.ErrNotFound) {
			log.Printf("community %s (stored): %v", p.c.JID, err)
		}
		return
	}
	p.fill(d)
	if p.liveGen == gen && p.liveFailed {
		p.showStale()
	}
}

// showStale keeps the shown details after a failed refresh, with a note
// and Retry above them.
func (p *communityHome) showStale() {
	p.failed = false
	p.retry.SetVisible(true)
	p.status.SetText(i18n.T("Could not refresh community details"))
	p.status.AddCSSClass("error")
	p.status.SetVisible(true)
	p.sections.SetVisible(true)
}

func (p *communityHome) showError(text string, retry bool) {
	p.loading, p.failed = false, true
	p.retry.SetVisible(retry)
	p.status.SetText(text)
	p.status.AddCSSClass("error")
	p.status.SetVisible(true)
	p.sections.SetVisible(false)
}

// fill shows d (names fall back to the list entry's).
func (p *communityHome) fill(d model.CommunityDetails) {
	p.details, p.loaded, p.failed = d, true, false
	p.retry.SetVisible(false)
	name := p.title(d.Name)
	if strings.TrimSpace(d.Name) == "" {
		name = p.title(p.c.Name)
	}
	p.topName.SetText(name)
	p.heroName.SetText(name)
	members := communityMembersLabel(d.MemberCount)
	p.topMembers.SetText(members)
	p.topMembers.SetVisible(members != "")
	p.heroSub.SetText(communityHeroSubtitle(d))
	setClass(&p.heroSub.Widget, "topic", strings.TrimSpace(d.Topic) != "")
	p.status.SetVisible(false)

	focused := p.focusedRow() // the rows are rebuilt: keep the keyboard focus
	for c := p.sections.FirstChild(); c != nil; c = p.sections.FirstChild() {
		p.sections.Remove(c)
	}
	p.ann, p.groups = nil, nil
	p.emptyText = nil

	if d.Announcement != nil {
		sec := communitySection()

		p.ann = p.newGroupRow(*d.Announcement, true)
		sec.Append(p.ann.button)
		p.sections.Append(sec)
	}
	p.grpHeader, p.joinedHeader, p.openHeader = nil, nil, nil
	if text := communityEmptyText(d); text != "" {
		sec := communitySection()
		sec.AddCSSClass("community-groups")
		p.grpHeader = communitySectionHeader(communityGroupsHeader(0))
		sec.Append(p.grpHeader)
		p.emptyText = gtk.NewLabel(text)
		p.emptyText.AddCSSClass("community-empty")
		if d.Announcement == nil {
			p.emptyText.AddCSSClass("centered")
		} else {
			p.emptyText.SetXAlign(0)
		}
		p.emptyText.SetWrap(true)
		sec.Append(p.emptyText)
		p.sections.Append(sec)
	}
	joined, open := splitCommunityGroups(d.Groups)
	if len(joined) > 0 || (d.Announcement != nil && d.Announcement.IsJoined) || (d.Announcement == nil && len(d.Groups) == 0) {
		p.joinedHeader = p.appendGroups(i18n.T("Groups you're in"), joined, true)
	}
	if len(open) > 0 {
		p.openHeader = p.appendGroups(i18n.T("Groups you can join"), open, false)
	}
	p.sections.SetVisible(true)

	for _, r := range p.groupRows() {
		r.avatar.hydrate(p.pool)
		if focused != "" && r.g.JID == focused {
			r.button.GrabFocus()
		}
	}
}

// focusedRow is the JID of the row holding the keyboard focus ("" when
// none does), so a refill (stored, then live details) can give the
// focus back to the same group.
func (p *communityHome) focusedRow() string {
	for _, r := range p.groupRows() {
		if r.button.IsFocus() {
			return r.g.JID
		}
	}
	return ""
}

// appendGroups adds a section headed title with a row per group of gs
// and returns its header.
func (p *communityHome) appendGroups(title string, gs []model.CommunityGroup, joined bool) *gtk.Label {
	sec := communitySection()
	sec.AddCSSClass("community-groups")
	header := communitySectionHeader(title)
	sec.Append(header)
	if joined && p.t != nil {
		sec.Append(communityShortcut(i18n.T("Add group"), iconCallPerson, false, p.addGroups))
	}
	for _, g := range gs {
		r := p.newGroupRow(g, false)
		p.groups = append(p.groups, r)
		sec.Append(r.button)
	}
	p.sections.Append(sec)
	return header
}

// groupRows is the announcement row (if any) then the group rows.
func (p *communityHome) groupRows() []*communityGroupRow {
	out := make([]*communityGroupRow, 0, len(p.groups)+1)
	if p.ann != nil {
		out = append(out, p.ann)
	}
	return append(out, p.groups...)
}

func communitySection() *gtk.Box {
	sec := gtk.NewBox(gtk.OrientationVertical, 0)
	sec.AddCSSClass("community-section")
	return sec
}

// communitySectionHeader is a green section title (React text-xs
// uppercase tracking-wide text-[#008069]; CSS text-transform upper-cases
// it, so the casing follows Pango's rules for the text).
func communitySectionHeader(text string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.AddCSSClass("community-section-header")
	l.SetXAlign(0)
	return l
}

// Detail and preview rows share the chat summary and avatar treatment.
func (p *communityHome) newGroupRow(g model.CommunityGroup, announcement bool) *communityGroupRow {
	g.IsAnnouncement = announcement
	return newCommunityGroupRow(p.h, g, true, func() { p.openGroup(g) })
}

func newCommunityGroupRow(h *Host, g model.CommunityGroup, detail bool, open func()) *communityGroupRow {
	r := &communityGroupRow{g: g, summary: newChatSummary()}
	announcement := g.IsAnnouncement
	title := communityGroupTitle(g)
	if announcement {
		r.avatar = newShapedAvatar(h, g.JID, title, 48, 10, iconCommunityAnnouncement, 22)
	} else {
		r.avatar = newRoundGroupAvatar(h, g.JID, title, communityGroupAvatar)
	}
	r.summary.root.Prepend(r.avatar.root)
	r.button = gtk.NewButton()
	r.button.AddCSSClass("community-group-row")
	if announcement {
		r.button.AddCSSClass("announcement")
	}
	r.button.SetChild(r.summary.root)
	r.summary.root.RemoveCSSClass("chat-row")
	r.update(h, detail)
	r.a11yName, r.a11yDesc = communityGroupA11y(g, announcement)
	_, canJoin := h.Backend().(model.GroupJoinService)
	if !g.IsJoined && canJoin {
		r.a11yDesc = groupJoinAction(model.GroupInvite{Group: g})
		r.button.SetTooltipText(r.a11yDesc)
	}
	r.button.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(r.a11yName), *coreglib.NewValue(r.a11yDesc)})
	if !g.IsJoined && !canJoin {
		r.button.AddCSSClass("not-joined")
		r.button.SetTooltipText(i18n.T(communityJoinToast))
		r.button.UpdateState([]gtk.AccessibleState{gtk.AccessibleStateDisabled}, []coreglib.Value{*coreglib.NewValue(true)})
	}
	r.button.ConnectClicked(open)
	return r
}

// communityJoinToast is said when a group we are not in is activated.
const communityJoinToast = "Join this group in WhatsApp on your phone"

// Keep unjoined chats out of the timeline, even on keyboard activation.
func (p *communityHome) openGroup(g model.CommunityGroup) {
	if strings.TrimSpace(g.JID) == "" {
		return
	}
	if !g.IsJoined {
		showGroupJoin(p.h, model.GroupInvite{ParentJID: p.c.JID, Group: g}, p)
		return
	}
	if p.t != nil {
		p.t.selectGroup(p.c, g)
		return
	}
	h, c := p.h, p.c
	h.SelectChatWith(communityGroupChat(c.JID, g))
	h.RegisterChatBack(g.JID, func(h *Host) bool { return returnToCommunity(h, c) })
}

// returnToCommunity shows the Communities tab with c's home.
func returnToCommunity(h *Host, c model.Community) bool {
	h.ShowTab(communitiesTabID)
	t := communitiesTabOf(h)
	if t == nil || !t.shown {
		return false
	}
	t.open(c)
	return true
}

// goBack restores the community list without closing the open conversation.
func (p *communityHome) goBack() {
	if p.t != nil && p.t.home == p {
		p.t.back()
		return
	}
	p.h.CloseContent(communityHomeID)
}

// concerns reports whether chatID is this community or one of its
// shown groups.
func (p *communityHome) concerns(chatID string) bool {
	if chatID == p.c.JID {
		return true
	}
	for _, r := range p.groupRows() {
		if r.g.JID == chatID {
			return true
		}
	}
	return false
}

// pictureUpdated reloads the avatars showing jid.
func (p *communityHome) pictureUpdated(jid string) {
	if jid == p.c.JID {

		p.heroAvatar.hydrate(p.pool)
	}
	for _, r := range p.groupRows() {
		if r.g.JID == jid {
			r.avatar.hydrate(p.pool)
		}
	}
}

// close ends the page (ContentPage.OnClose): loads and avatar loads stop
// and the tab forgets it.
func (p *communityHome) close() {
	if p.closed {
		return
	}
	p.closed = true
	p.cancel()
	if t := p.t; t != nil && t.home == p {
		t.home = nil
		t.root.Remove(p.root)
		t.overview.SetVisible(true)
		if t.shown && t.h.sidebar != nil {
			t.h.sidebar.searchBar.SetVisible(t.query != "")
			t.Filter(t.query)
		}
		if t.page == communityHomeID {
			t.page = ""
		}
		t.highlight("")
	}
}
