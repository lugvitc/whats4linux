package gtkui

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The chat info side panel (React ChatInfo.tsx; ChatHeader.tsx opens it
// from the info icon and the title, ChatDetail.tsx toggles it): contact
// profile, About and phone, or group subject, description, members; mute
// and disappearing messages; block, report, exit group.

// chatInfoPanelID is the side panel ID of the chat info panel.
const chatInfoPanelID = "chatinfo"

// infoLoadTimeout bounds one info load.
const infoLoadTimeout = 30 * time.Second

// infoProfileAvatar is the profile picture size (React w-32 h-32).
const infoProfileAvatar = 128

func init() { registerChatInfo() }

// registerChatInfo registers the panel's extension points (init; tests
// call it after isolateExtensions).
func registerChatInfo() {
	registerHeaderAction(HeaderAction{ID: headerInfo, Order: 20, Icon: iconMenu, Tooltip: "Chat menu",
		Visible: func(_ *Host, chat model.Chat) bool { return hasChatInfo(chat) }, Activate: toggleChatHeaderMenu})
	registerHeaderTitleActivate(func(h *Host, chat model.Chat) {
		if hasChatInfo(chat) {
			toggleChatInfo(h, chat)
		}
	})
	// Before the send lock (-100): the blocked bar replaces the composer.
	registerComposerAccessory(ComposerAccessorySpec{ID: infoBlockedBarID, Slot: ComposerAbove, Order: -110,
		New: func(h *Host) ComposerAccessory { return newInfoBanner(h) }})
	for _, t := range []model.EventType{model.EventGroupUpdate, model.EventBlockChanged, model.EventChatMuted,
		model.EventChatUpdate, model.EventPictureUpdate} {
		registerEventHandler(t, "chatinfo", onInfoEvent)
	}
	registerEventHandler(model.EventLoggedOut, "chatinfo", onInfoLoggedOut)
	registerStartup("chatinfo", func(h *Host) {
		if w := h.Window(); w != nil {
			w.ConnectUnrealize(func() { delete(infoHubs, h) }) // window closed
		}
	})
	registerChatInfoShots()
}

// onInfoLoggedOut drops the account's panel, dialog and banner checks
// (the panel and pages close themselves; the banners stay with the chat
// view).
func onInfoLoggedOut(h *Host, _ model.Event) {
	hub := infoHubs[h]
	if hub == nil {
		return
	}
	hub.panel, hub.confirm = nil, nil
	for _, b := range hub.banners {
		b.stop()
	}
}

// infoHub is the per-Host chat info UI state (main thread only). It
// outlives logouts (the banners belong to the chat view), unlike
// Host.Ext.
type infoHub struct {
	panel   *chatInfoPanel
	banners []*infoBanner
	confirm *confirmDialog
}

var infoHubs = map[*Host]*infoHub{}

func hubOf(h *Host) *infoHub {
	hub := infoHubs[h]
	if hub == nil {
		hub = &infoHub{}
		infoHubs[h] = hub
	}
	return hub
}

// hasChatInfo reports whether chat has an info panel (header icon
// visibility).
func hasChatInfo(chat model.Chat) bool {
	_, ok := infoKindOf(chat)
	return ok
}

// toggleChatInfo opens the info panel of chat, or closes it when it is
// already open for chat (React toggle).
func toggleChatInfo(h *Host, chat model.Chat) {
	if h == nil || !hasChatInfo(chat) {
		return
	}
	if p := hubOf(h).panel; p != nil && p.chat.ID == chat.ID && h.SidePanelID() == chatInfoPanelID {
		h.CloseSidePanel(chatInfoPanelID)
		return
	}
	openChatInfo(h, chat)
}

// chatInfoPanel is one open info panel. Main thread only.
type chatInfoPanel struct {
	timerRequested bool
	addRequested   bool
	h              *Host
	chat           model.Chat
	kind           infoKind

	ctx        context.Context // cancelled on close
	cancel     context.CancelFunc
	loadCancel context.CancelFunc
	gen        int  // bumps per load; late results are dropped
	loading    bool // a load is in flight
	loaded     bool // a result arrived
	closed     bool
	avatars    *Context // the panel's avatar loader context (≤ 4 workers, cancelled on close)

	group         *model.GroupInfo   // infoGroup, once loaded
	sortedMembers []model.Member     // pre-sorted off main thread when loaded
	contact       *model.ContactInfo // infoContact, once loaded

	nav      *infoNavStack
	status   *gtk.Stack // "loading", "error", "info"
	spinner  *gtk.Spinner
	errLabel *gtk.Label
	retry    *gtk.Button
	page     *gtk.Box
	sections []infoSection
	ids      []string // section IDs, in order

	profile     *profileSection
	mute        *muteSection
	members     *membersSection
	share       *gtk.Widget
	memberModal *pollModal
	permissions *permissionPanel
	adminEditor *adminPicker
	actions     *actionsSection
}

// openChatInfo opens the info panel of chat (replacing an open side
// panel); nil when chat has none.
func openChatInfo(h *Host, chat model.Chat) *chatInfoPanel {
	kind, ok := infoKindOf(chat)
	if h == nil || !ok {
		return nil
	}
	if c, ok := h.OpenChat(); ok && c.ID == chat.ID {
		chat = c // the latest list value (mute state, name)
	}
	ctx, cancel := context.WithCancel(ctxOf(h.c))
	p := &chatInfoPanel{h: h, chat: chat, kind: kind, ctx: ctx, cancel: cancel}
	p.avatars = limitedAvatarContext(h.c, ctx)
	p.build()
	panel := SidePanel{ID: chatInfoPanelID, Title: infoTitle(kind), Body: p.nav.stack, OnClose: p.close}
	if kind == infoGroup && h.Window() != nil {
		panel.Width = min(560, max(sidePanelWidth, h.Window().Width()*30/100))
	}
	h.OpenSidePanel(panel)
	hubOf(h).panel = p
	p.load(false)
	return p
}

func (p *chatInfoPanel) build() {
	p.status = gtk.NewStack()
	p.status.SetVExpand(true)
	p.nav = newInfoNavStack(p.status)

	p.page = gtk.NewBox(gtk.OrientationVertical, 0)
	p.page.AddCSSClass("info-page")
	for _, spec := range mergeInfoSections(p.builtinSections(), infoSections) {
		var s infoSection
		safeCall("info section "+spec.ID, func() { s = spec.New(p.h, p.chat, p.nav) })
		if s == nil {
			continue
		}
		var root gtk.Widgetter
		safeCall("info section "+spec.ID+" Root", func() { root = s.Root() })
		if root == nil {
			continue
		}
		p.sections = append(p.sections, s)
		p.ids = append(p.ids, spec.ID)
		p.page.Append(root)
	}
	scroll := gtk.NewScrolledWindow()
	scroll.AddCSSClass("info-scroll")
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetChild(p.page)

	p.spinner = gtk.NewSpinner()
	p.spinner.AddCSSClass("info-spinner")
	p.spinner.SetSizeRequest(32, 32)
	p.spinner.SetHAlign(gtk.AlignCenter)
	p.spinner.SetVAlign(gtk.AlignCenter)

	p.errLabel = gtk.NewLabel(i18n.T("Couldn't load info"))
	p.errLabel.AddCSSClass("info-error")
	p.retry = gtk.NewButtonWithLabel(i18n.T("Retry"))
	p.retry.AddCSSClass("info-retry")
	p.retry.SetHAlign(gtk.AlignCenter)
	p.retry.ConnectClicked(func() { p.load(false) })
	errBox := gtk.NewBox(gtk.OrientationVertical, 12)
	errBox.SetVAlign(gtk.AlignCenter)
	errBox.Append(p.errLabel)
	errBox.Append(p.retry)

	p.status.AddNamed(p.spinner, "loading")
	p.status.AddNamed(errBox, "error")
	p.status.AddNamed(scroll, "info")
}

// builtinSections are the built-in blocks of the info page.
func (p *chatInfoPanel) builtinSections() []infoSectionSpec {
	return []infoSectionSpec{
		{ID: infoSecProfile, Order: 0, New: func(*Host, model.Chat, infoNav) infoSection {
			p.profile = newProfileSection(p)
			return p.profile
		}},
		{ID: infoSecAbout, Order: 10, New: func(*Host, model.Chat, infoNav) infoSection {
			switch p.kind {
			case infoGroup:
				return newGroupAboutSection(p)
			case infoChannel:
				// The channel description is part of its profile.
				return nil
			}
			return newContactAboutSection(p)
		}},
		{ID: infoSecMedia, Order: 20, New: func(*Host, model.Chat, infoNav) infoSection { return newMediaPlaceholder() }},
		{ID: infoSecMute, Order: 30, New: func(*Host, model.Chat, infoNav) infoSection {
			p.mute = newMuteSection(p)
			return p.mute
		}},
		{ID: "group-tools", Order: 38, New: func(*Host, model.Chat, infoNav) infoSection {
			if p.kind == infoContact {
				return newCommonGroups(p)
			}
			if p.kind != infoGroup || p.manager() == nil {
				return nil
			}
			return newGroupTools(p)
		}},
		{ID: infoSecMembers, Order: 15, New: func(*Host, model.Chat, infoNav) infoSection {
			if p.kind != infoGroup {
				return nil
			}
			p.members = newMembersSection(p)
			return p.members
		}},
		{ID: infoSecActions, Order: 50, New: func(*Host, model.Chat, infoNav) infoSection {
			p.actions = newActionsSection(p)
			return p.actions
		}},
	}
}

// load fetches the group or contact details off the main thread. silent
// keeps the shown info while reloading (events); otherwise the spinner
// shows until the first result. A channel has no details to wait for: its
// page shows at once, and only a missing name is looked up.
func (p *chatInfoPanel) load(silent bool) {
	if p.closed {
		return
	}
	if p.loadCancel != nil {
		p.loadCancel()
	}
	p.gen++
	gen := p.gen
	fetch := p.fetcher()
	if fetch == nil || p.h.c.Post == nil {
		p.loading = false
		p.loaded = true
		p.show("info")
		p.refresh()
		return
	}
	if p.kind == infoChannel {
		p.loaded, silent = true, true
		p.show("info")
		p.refresh()
	}
	if !silent || !p.loaded {
		p.show("loading")
	}
	ctx, cancel := context.WithTimeout(p.ctx, infoLoadTimeout)
	p.loadCancel = cancel
	p.loading = true
	post := p.h.c.Post
	self := p.selfJID()
	go func() {
		defer cancel()
		v, err := fetch(ctx)
		if err == nil {
			if g, ok := v.(model.GroupInfo); ok {
				v = groupLoadResult{group: g, sorted: view.SortMembers(g.Members, self)}
			}
		}
		post(func() { p.loadResult(gen, v, err) })
	}()
}

// fetcher returns the details call for the panel's chat, or nil when the
// backend cannot supply them.
func (p *chatInfoPanel) fetcher() func(context.Context) (any, error) {
	b, id := p.h.Backend(), p.chat.ID
	switch p.kind {
	case infoGroup:
		if gs, ok := b.(model.GroupService); ok {
			return func(ctx context.Context) (any, error) { return gs.GroupDetails(ctx, id) }
		}
	case infoContact:
		if cs, ok := b.(model.ContactInfoService); ok {
			return func(ctx context.Context) (any, error) { return cs.ContactDetails(ctx, id) }
		}
	case infoChannel:
		// A channel opened by JID alone is listed under a stand-in name
		// until the list entry's lookup returns, which this panel would
		// never hear of: it asks for the name itself.
		if n := strings.TrimSpace(p.chat.Name); n == "" || n == jidFallbackName(id) {
			return func(ctx context.Context) (any, error) {
				name, _ := resolveChatName(ctx, b, id)
				return channelName(name), nil
			}
		}
	}
	return nil
}

// channelName is the result of a channel panel's name lookup ("": unknown).
type channelName string

// groupLoadResult carries group details with members already sorted off the
// main thread.
type groupLoadResult struct {
	group  model.GroupInfo
	sorted []model.Member
}

// loadResult applies a finished load (main thread).
func (p *chatInfoPanel) loadResult(gen int, v any, err error) {
	if p.closed || gen != p.gen {
		return
	}
	p.loading = false
	if err != nil {
		if errors.Is(err, context.Canceled) && p.ctx.Err() != nil {
			return
		}
		log.Printf("chat info %s: %v", p.chat.ID, err)
		if !p.loaded {
			p.show("error")
		}
		return
	}
	switch info := v.(type) {
	case groupLoadResult:
		p.applyGroupSorted(info.group, info.sorted)
		return
	case model.GroupInfo:
		p.applyGroup(info)
		return
	case model.ContactInfo:
		if old := p.contact; old != nil && strings.TrimSpace(info.About) == "" && old.About != "" {
			// A refresh that could not fetch About must not replace the
			// shown one with "No about info".
			info.About, info.AboutAt = old.About, old.AboutAt
		}
		p.contact = &info
		if infoStateOf(p.h).setBlocked(p.chat.ID, info.Blocked) {
			refreshBanners(p.h, p.chat.ID)
		}
	case channelName:
		if info != "" {
			p.chat.Name = string(info)
		}
	}
	p.loaded = true
	p.show("info")
	p.refresh()
}

// applyGroup shows new group details (a load or an EventGroupUpdate).
func (p *chatInfoPanel) applyGroup(g model.GroupInfo) {
	p.applyGroupSorted(g, nil)
}

// applyGroupSorted shows new group details, reusing sorted when already
// ordered off the main thread.
func (p *chatInfoPanel) applyGroupSorted(g model.GroupInfo, sorted []model.Member) {
	if g.JID == "" {
		g.JID = p.chat.ID
	}
	p.group = &g
	p.sortedMembers = sorted
	if infoStateOf(p.h).setLeft(p.chat.ID, !g.SelfIsMember) {
		refreshBanners(p.h, p.chat.ID)
	}
	p.loaded = true
	p.show("info")
	p.refresh()
}

// show switches the status stack; the spinner runs only while shown.
func (p *chatInfoPanel) show(name string) {
	p.status.SetVisibleChildName(name)
	if name == "loading" {
		p.spinner.Start()
	} else {
		p.spinner.Stop()
	}
}

// refresh re-renders every section from the current details.
func (p *chatInfoPanel) refresh() {
	for i, s := range p.sections {
		safeCall("info section "+p.ids[i]+" Refresh", s.Refresh)
	}
	if p.permissions != nil {
		p.permissions.refresh()
	}
	if p.adminEditor != nil {
		p.adminEditor.refresh()
	}
	p.showRequestedTimer()
	p.showRequestedMembers()
}

func (p *chatInfoPanel) showRequestedMembers() {
	if !p.addRequested || !p.loaded || p.closed {
		return
	}
	p.addRequested = false
	if p.canManage(model.AddMembers) {
		p.addMembersPage()
	} else {
		p.h.Toast(i18n.T("You don’t have permission to add members to this group"))
	}
}

func (p *chatInfoPanel) showRequestedTimer() {
	if !p.timerRequested || !p.loaded || p.closed {
		return
	}
	p.timerRequested = false
	if p.mute != nil && p.mute.timerRow.Visible() && p.mute.timerRow.Sensitive() {
		p.mute.openTimerPage()
	} else {
		p.h.Toast(i18n.T("Disappearing messages are unavailable in this chat"))
	}
}

// close runs once when the side panel closes: work is cancelled and the
// sections released.
func (p *chatInfoPanel) close() {
	if p.closed {
		return
	}
	p.closed = true
	p.memberModal.close()
	p.cancel()
	p.spinner.Stop()
	p.nav.popAll()
	for i, s := range p.sections {
		safeCall("info section "+p.ids[i]+" Close", s.Close)
	}
	if hub := hubOf(p.h); hub.panel == p {
		hub.panel = nil
	}
}

// now is the UI clock.
func (p *chatInfoPanel) now() time.Time {
	if p.h.c != nil && p.h.c.Now != nil {
		return p.h.c.Now()
	}
	return time.Now()
}

// selfJID is our JID ("" until known).
func (p *chatInfoPanel) selfJID() string { return p.h.SelfJID() }

// displayName is the panel's name for the chat.
func (p *chatInfoPanel) displayName() string {
	switch {
	case p.group != nil && p.group.Name != "":
		return p.group.Name
	case p.contact != nil:
		return contactDisplayName(*p.contact, p.chat.Name)
	}
	return p.chat.Name
}

// actionName names the chat in action rows and dialogs.
func (p *chatInfoPanel) actionName() string {
	if p.kind != infoContact {
		return p.displayName()
	}
	ci := model.ContactInfo{}
	if p.contact != nil {
		ci = *p.contact
	}
	if ci.Phone == "" {
		ci.Phone = contactPhone(ci, p.chat.ID)
	}
	return contactActionName(ci, p.chat.Name)
}

// blocked reports the contact's block state (infoState first: events
// arrive there).
func (p *chatInfoPanel) blocked() bool {
	if b, ok := infoStateOf(p.h).blocked[p.chat.ID]; ok {
		return b
	}
	return p.contact != nil && p.contact.Blocked
}

// selfIsMember reports whether we are still in the group (true until
// known otherwise).
func (p *chatInfoPanel) selfIsMember() bool {
	if left, ok := infoStateOf(p.h).left[p.chat.ID]; ok {
		return !left
	}
	return p.group == nil || p.group.SelfIsMember
}

// onInfoEvent keeps the shared state, the banners and the open panel in
// step with backend events.
func onInfoEvent(h *Host, ev model.Event) {
	id, changed := infoStateOf(h).apply(ev)
	if changed {
		refreshBanners(h, id)
	}
	if ev.Type == model.EventGroupUpdate && ev.Group == nil {
		recheckBanners(h, ev.ChatID)
	}
	p := hubOf(h).panel
	if p == nil || p.closed {
		return
	}
	switch ev.Type {
	case model.EventGroupUpdate:
		if p.kind != infoGroup || ev.ChatID != p.chat.ID {
			return
		}
		if ev.Group != nil {
			if p.loadCancel != nil {
				p.loadCancel()
			}
			p.gen++ // a load in flight is older than this
			p.loading = false
			p.applyGroup(*ev.Group)
			return
		}
		p.load(true)
	case model.EventBlockChanged:
		if p.kind == infoContact && ev.JID == p.chat.ID {
			if p.contact != nil {
				c := *p.contact
				c.Blocked = ev.Enabled
				p.contact = &c
			}
			p.refresh()
		}
	case model.EventChatMuted, model.EventChatUpdate:
		if eventChatID(ev) != p.chat.ID {
			return
		}
		if ev.Chat != nil {
			p.chat.Name = ev.Chat.Name
			p.chat.Muted, p.chat.MutedUntil = ev.Chat.Muted, ev.Chat.MutedUntil
		} else if ev.Type == model.EventChatMuted {
			p.chat.Muted, p.chat.MutedUntil = ev.Muted, time.Time{}
		}
		if p.mute != nil {
			p.mute.syncMuted()
		}
		switch {
		case p.kind == infoChannel:
			p.refresh() // a channel has no details to reload: its name is the chat's
		case ev.Type == model.EventChatUpdate && p.kind == infoContact && p.loaded && !p.loading:
			p.load(true) // a direct chat's disappearing timer changes this way
		}
	case model.EventPictureUpdate:
		if ev.JID == p.chat.ID && p.profile != nil {
			p.profile.avatar.Reload()
		}
		if p.members != nil {
			p.members.pictureChanged(ev.JID)
		}
	}
}

// --- profile block ---------------------------------------------------

// profileSection is the avatar, name and phone / participant count.
type profileSection struct {
	p               *chatInfoPanel
	root            *gtk.Box
	avatar          *Avatar
	name            *gtk.Label
	sub             *gtk.Label
	edit, photo     *gtk.Button
	channelDetails  *gtk.Box
	channelVerified *gtk.DrawingArea
	channelCamera   *gtk.Button
}

func newProfileSection(p *chatInfoPanel) *profileSection {
	s := &profileSection{p: p}
	jobsOf(p.avatars).add(p.chat.ID) // the profile picture is always wanted
	size := infoProfileAvatar
	if p.kind == infoGroup {
		size = 120
	}
	s.avatar = NewAvatar(p.avatars, p.chat.ID, p.chat.Name, size)
	gtk.BaseWidget(s.avatar.Root).AddCSSClass("info-avatar")
	s.name = gtk.NewLabel(p.chat.Name)
	s.name.AddCSSClass("info-name")
	s.name.SetWrap(true)
	s.name.SetWrapMode(pango.WrapWordChar)
	s.name.SetJustify(gtk.JustifyCenter)
	mouseSelectable(s.name) // copyable, but no Tab stop (label_select.go)
	s.sub = gtk.NewLabel("")
	s.sub.AddCSSClass("info-subtitle")
	s.sub.SetWrap(true)
	s.sub.SetJustify(gtk.JustifyCenter)
	mouseSelectable(s.sub)
	s.root = gtk.NewBox(gtk.OrientationVertical, 4)
	s.root.AddCSSClass("info-profile")
	if p.kind == infoGroup {
		s.root.AddCSSClass("group-profile")
	}
	if hasCommunitySection(p.chat) {
		s.root.AddCSSClass("linked-profile")
	}
	if p.kind == infoGroup && p.manager() != nil {
		s.photo = callsButton(iconDef{24, iconAttachPhotos}, i18n.T("Change group photo"), "calls-green", p.picturePage)
		s.photo.SetHAlign(gtk.AlignEnd)
		s.photo.SetVAlign(gtk.AlignEnd)
		hero := gtk.NewOverlay()
		hero.SetHAlign(gtk.AlignCenter)
		hero.SetChild(s.avatar.Root)
		hero.AddOverlay(s.photo)
		s.root.Append(hero)
		s.edit = callsButton(iconMsgEdit, i18n.T("Edit group name"), "header-button", func() { p.editGroupText(false) })
		s.root.Append(groupEditable(s.name, s.edit))
	} else if p.kind == infoChannel {
		s.channelHeader()
	} else {
		s.root.Append(s.avatar.Root)
		s.root.Append(s.name)
	}
	s.root.Append(s.sub)
	if p.kind == infoGroup {
		s.root.Append(p.groupActions())
	}
	if p.kind == infoContact {
		s.root.Append(p.contactActions())
	}
	if p.kind == infoChannel {
		s.channelDetails = gtk.NewBox(gtk.OrientationVertical, 14)
		s.root.Append(s.channelDetails)
	}
	s.Refresh()
	return s
}

func (s *profileSection) Root() gtk.Widgetter { return s.root }

func (s *profileSection) Refresh() {
	p := s.p
	s.name.SetText(p.displayName())
	if p.share != nil {
		p.share.SetVisible(p.canManage(model.RestrictAdding))
	}
	if p.kind == infoGroup && s.edit != nil {
		can := p.canManage(model.RenameGroup)
		s.edit.SetVisible(can)
		s.photo.SetVisible(can)
	}
	sub := ""
	switch {
	case p.kind == infoGroup && p.group != nil:
		n := p.group.ParticipantCount
		if n == 0 {
			n = len(p.group.Members)
		}
		sub = i18n.T("Group") + " · " + view.MembersCountLabel(n)
		if name := p.chat.ParentName; name != "" {
			sub = i18n.Tf("Group in %s", name) + " · " + communityMembersLabel(n)
		}
	case p.kind == infoChannel && p.chat.Channel != nil:
		sub = s.refreshChannelProfile(*p.chat.Channel)
	case p.kind == infoContact:
		ci := model.ContactInfo{}
		if p.contact != nil {
			ci = *p.contact
		}
		sub = contactPhone(ci, p.chat.ID)
	}
	s.sub.SetText(sub)
	s.sub.SetVisible(sub != "")
}

func (s *profileSection) Close() {}

// --- media placeholder -----------------------------------------------

// mediaPlaceholder is React's "Media, links and docs / No media
// available" block, replaced by a registered "media" section (U2).
type mediaPlaceholder struct{ root *gtk.Box }

func newMediaPlaceholder() *mediaPlaceholder {
	head := gtk.NewBox(gtk.OrientationHorizontal, 12)
	head.AddCSSClass("info-row")
	head.Append(newIcon(iconInfoMedia, 20, "info-icon"))
	title := gtk.NewLabel(i18n.T("Media, links and docs"))
	title.AddCSSClass("info-row-title")
	title.SetXAlign(0)
	head.Append(title)
	empty := gtk.NewLabel(i18n.T("No media available"))
	empty.AddCSSClass("info-muted")
	empty.AddCSSClass("info-media-empty")
	root := gtk.NewBox(gtk.OrientationVertical, 0)
	root.AddCSSClass("info-block")
	root.Append(head)
	root.Append(empty)
	return &mediaPlaceholder{root: root}
}

func (m *mediaPlaceholder) Root() gtk.Widgetter { return m.root }
func (m *mediaPlaceholder) Refresh()            {}
func (m *mediaPlaceholder) Close()              {}

// --- helpers ---------------------------------------------------------

// infoBlock returns an empty bordered block of the info page.
func infoBlock() *gtk.Box {
	b := gtk.NewBox(gtk.OrientationVertical, 0)
	b.AddCSSClass("info-block")
	return b
}

// infoLabel is a wrapped, selectable, left-aligned label.
func infoLabel(text, class string) *gtk.Label {
	l, _ := infoLinkLabel(text, class)
	return l
}

// infoLinkLabel is infoLabel for a text that may carry links: the
// returned state keeps the label reachable by Tab while it has some
// (label_select.go keyboardLinks).
func infoLinkLabel(text, class string) (*gtk.Label, *pointerSelect) {
	l := gtk.NewLabel(text)
	l.AddCSSClass(class)
	l.SetXAlign(0)
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar)
	return l, mouseSelectable(l)
}

// infoRowButton is a full-width flat row with an icon and a title.
func infoRowButton(icon iconDef, title string, danger bool) (*gtk.Button, *gtk.Label) {
	label := gtk.NewLabel(title)
	label.AddCSSClass("info-row-title")
	label.SetXAlign(0)
	label.SetHExpand(true)
	label.SetEllipsize(pango.EllipsizeEnd)
	box := gtk.NewBox(gtk.OrientationHorizontal, 12)
	box.Append(newIcon(icon, 20, "info-icon"))
	box.Append(label)
	b := gtk.NewButton()
	b.AddCSSClass("info-row-button")
	if danger {
		b.AddCSSClass("danger")
	}
	b.SetChild(box)
	return b, label
}
