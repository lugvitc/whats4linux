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

// The community home content page (React Communities.tsx CommunityHome):
// a top bar (back, 40 px avatar, name, member count), a hero card (80 px
// avatar, name, topic), the announcement group ("Only admins can send
// messages") and the linked groups, split into "Groups you're in" and
// "Groups you can join". A joined row opens its chat; a row of a group we
// are not in never opens (we cannot read or send there, and joining is out
// of scope): it stays focusable so keyboard and screen reader users reach
// it, is marked disabled for assistive technologies, and activating it
// says to join the group on the phone.

const (
	communityHomeID = "community-home"

	communityTopAvatar   = 40
	communityHeroAvatar  = 80
	communityGroupAvatar = 48
)

// communityGroupRow is one announcement or group row.
type communityGroupRow struct {
	button   *gtk.Button
	avatar   *squareAvatar
	g        model.CommunityGroup
	a11yName string // accessible name and description (GTK has no getter)
	a11yDesc string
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

	root         *gtk.Box
	back         *gtk.Button
	topAvatar    *squareAvatar
	heroAvatar   *squareAvatar
	topName      *gtk.Label
	topMembers   *gtk.Label
	heroName     *gtk.Label
	heroSub      *gtk.Label
	status       *gtk.Label  // loading / error
	retry        *gtk.Button // shown with a load error
	sections     *gtk.Box
	annHeader    *gtk.Label
	grpHeader    *gtk.Label // "Groups" over the empty text; nil otherwise
	joinedHeader *gtk.Label // "Groups you're in · N"; nil without joined groups
	openHeader   *gtk.Label // "Groups you can join · N"; nil when all are joined
	emptyText    *gtk.Label
	ann          *communityGroupRow
	groups       []*communityGroupRow // joined rows first, then the others
}

// showCommunityHome shows c's home in the content pane (replacing any
// content page) and loads its details.
func showCommunityHome(h *Host, c model.Community) *communityHome {
	if h == nil || strings.TrimSpace(c.JID) == "" {
		return nil
	}
	ctx, cancel := context.WithCancel(ctxOf(h.Context()))
	home := &communityHome{h: h, t: communitiesTabOf(h), c: c, ctx: ctx, cancel: cancel}
	home.pool = newAvatarPool(h.Context(), ctx)
	home.build()
	h.ShowContent(ContentPage{ID: communityHomeID, Body: home.root, OnClose: home.close})
	if t := home.t; t != nil {
		// After ShowContent: closing the previous home cleared the highlight.
		t.page, t.home = communityHomeID, home
		t.highlight(c.JID)
	}
	home.topAvatar.hydrate(home.pool)
	home.heroAvatar.hydrate(home.pool)
	home.load(false)
	return home
}

func (p *communityHome) build() {
	name := p.title(p.c.Name)

	p.back = gtk.NewButton()
	p.back.AddCSSClass("community-back")
	p.back.SetTooltipText(i18n.T("Back"))
	p.back.SetChild(newIcon(iconGoBack, backIconSize, ""))
	p.back.ConnectClicked(p.goBack)

	p.topAvatar = newSquareAvatar(p.h, p.c.JID, name, communityTopAvatar)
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
	titles.Append(p.topMembers)

	top := gtk.NewBox(gtk.OrientationHorizontal, 12)
	top.AddCSSClass("community-topbar")
	top.Append(p.back)
	top.Append(p.topAvatar.root)
	top.Append(titles)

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
	p.heroSub.SetSelectable(true)
	hero := gtk.NewBox(gtk.OrientationVertical, 0)
	hero.AddCSSClass("community-hero")
	hero.Append(p.heroAvatar.root)
	hero.Append(p.heroName)
	hero.Append(p.heroSub)

	p.status = gtk.NewLabel(i18n.T("Loading groups…"))
	p.status.AddCSSClass("community-status")
	p.status.SetWrap(true)
	p.retry = tabButton(i18n.T("Retry"), func() { p.load(false) })
	p.retry.SetVisible(false)

	p.sections = gtk.NewBox(gtk.OrientationVertical, 0)
	p.sections.SetVisible(false)
	singleTabStop(p.sections) // one Tab stop for the group rows, arrows move between them (a11y_tabstop.go)

	page := gtk.NewBox(gtk.OrientationVertical, 0)
	page.Append(hero)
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
	p.annHeader, p.emptyText = nil, nil

	if d.Announcement != nil {
		sec := communitySection()
		p.annHeader = communitySectionHeader(i18n.T("Announcements"))
		sec.Append(p.annHeader)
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
	if len(joined) > 0 {
		p.joinedHeader = p.appendGroups(communityJoinedHeader(len(joined)), joined)
	}
	if len(open) > 0 {
		p.openHeader = p.appendGroups(communityJoinableHeader(len(open)), open)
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
func (p *communityHome) appendGroups(title string, gs []model.CommunityGroup) *gtk.Label {
	sec := communitySection()
	sec.AddCSSClass("community-groups")
	header := communitySectionHeader(title)
	sec.Append(header)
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

// newGroupRow builds an announcement (rounded-square avatar, "Only
// admins can send messages") or group row (round avatar, "Joined group");
// the row of a group we are not in says "Not joined", is disabled for
// assistive technologies (still focusable) and only explains on
// activation.
func (p *communityHome) newGroupRow(g model.CommunityGroup, announcement bool) *communityGroupRow {
	r := &communityGroupRow{g: g}
	title := communityGroupTitle(g)
	sub := communityGroupSubtitle(g, announcement)
	if announcement {
		r.avatar = newShapedAvatar(p.h, g.JID, title, communityGroupAvatar, squareRadius(communityGroupAvatar),
			iconCommunityAnnouncement, 22)
	} else {
		r.avatar = newRoundGroupAvatar(p.h, g.JID, title, communityGroupAvatar)
	}
	name := newRowLabel("chat-name")
	name.SetText(title)
	subtitle := newRowLabel("chat-preview")
	subtitle.SetText(sub)
	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	text.Append(name)
	text.Append(subtitle)
	box := gtk.NewBox(gtk.OrientationHorizontal, 16)
	box.Append(r.avatar.root)
	box.Append(text)
	r.button = gtk.NewButton()
	r.button.AddCSSClass("community-group-row")
	r.button.SetChild(box)
	r.a11yName, r.a11yDesc = communityGroupA11y(g, announcement)
	r.button.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(r.a11yName), *coreglib.NewValue(r.a11yDesc)})
	if !g.IsJoined {
		r.button.AddCSSClass("not-joined")
		r.button.UpdateState([]gtk.AccessibleState{gtk.AccessibleStateDisabled}, []coreglib.Value{*coreglib.NewValue(true)})
	}
	if announcement {
		g.IsAnnouncement = true
	}
	r.button.ConnectClicked(func() { p.openGroup(g) })
	return r
}

// communityJoinToast is said when a group we are not in is activated.
const communityJoinToast = "Join this group in WhatsApp on your phone"

// openGroup opens g's chat (it may not be in the chat list yet; the
// sidebar switches to Chats, closing this home). Escape from that chat
// returns to this community's home on the Communities tab. A group we are
// not in is never opened: a toast says to join it on the phone.
func (p *communityHome) openGroup(g model.CommunityGroup) {
	if strings.TrimSpace(g.JID) == "" {
		return
	}
	if !g.IsJoined {
		p.h.Toast(i18n.T(communityJoinToast))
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

// goBack returns to the welcome page (React onBack).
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
		p.topAvatar.hydrate(p.pool)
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
		if t.page == communityHomeID {
			t.page = ""
		}
		t.highlight("")
	}
}
