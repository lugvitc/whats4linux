package gtkui

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Communities and their groups share the sidebar. The welcome page
// occupies the conversation area only when no chat is open.
const (
	communitiesTabID = "communities"

	// communitiesReloadDelayMS coalesces chat-list refreshes into one
	// reload of the shown list.
	communitiesReloadDelayMS = 500

	// tabLoadTimeout bounds one list or details load.
	tabLoadTimeout = 30 * time.Second

	// communityRowAvatar is a list row's avatar (React w-12 rounded-[12px]).
	communityRowAvatar = 48
)

// Tab content states (stack page names).
const (
	tabStateLoading     = "loading"
	tabStateError       = "error"
	tabStateEmpty       = "empty"
	tabStateList        = "list"
	tabStateUnavailable = "unavailable"
)

func init() { registerCommunities() }

// registerCommunities registers the tab, its event handlers, the Escape
// shortcut (community home → overview) and the screenshot actions (init;
// tests call it after isolateExtensions).
func registerCommunities() {
	registerSidebarTab(SidebarTabSpec{ID: communitiesTabID, Label: "Communities", Order: 30,
		SearchPlaceholder: "Search communities", New: newCommunitiesTab})
	registerEventHandler(model.EventChatListRefresh, "communities", func(h *Host, _ model.Event) {
		if t := communitiesTabOf(h); t != nil {
			t.scheduleReload()
		}
	})
	registerEventHandler(model.EventGroupUpdate, "communities", func(h *Host, ev model.Event) {
		if t := communitiesTabOf(h); t != nil {
			t.groupUpdated(ev.ChatID)
		}
	})
	registerEventHandler(model.EventPictureUpdate, "communities", func(h *Host, ev model.Event) {
		if t := communitiesTabOf(h); t != nil {
			t.pictureUpdated(ev.JID)
		}
	})
	registerEventHandler(model.EventLoggedOut, "communities", func(h *Host, _ model.Event) {
		if t := communitiesTabOf(h); t != nil {
			t.reset()
		}
	})
	registerShortcut(Shortcut{ID: "communities-escape", Trigger: "Escape", Activate: communitiesEscape})
	registerStartup("communities", func(h *Host) {
		if w := h.Window(); w != nil {
			w.ConnectUnrealize(func() { delete(communityTabs, h) }) // window closed
		}
	})
	registerCommunitiesShots()
}

// communityTabs maps a Host to its Communities tab (main thread only).
var communityTabs = map[*Host]*communitiesTab{}

// communitiesTabOf is h's Communities tab (nil when it has none).
func communitiesTabOf(h *Host) *communitiesTab {
	if h == nil {
		return nil
	}
	return communityTabs[h]
}

// communitiesEscape steps back within the community sidebar. It
// runs after the built-in Escape (full pages, side panel).
func communitiesEscape(h *Host) bool {
	t := communitiesTabOf(h)
	if t == nil || !t.shown {
		return false
	}
	if t.extra != nil {
		t.closeExtra()
		return true
	}
	if t.home == nil && t.h.sidebar != nil && t.h.sidebar.searchBar.Visible() {
		t.h.sidebar.search.SetText("")
		t.h.sidebar.searchBar.SetVisible(false)
		t.Filter("")
		return true
	}
	if t.home == nil {
		return false
	}
	t.back()
	return true
}

// communityRow is one list entry.
type communityRow struct {
	row      *gtk.ListBoxRow
	body     *gtk.Box
	previews []*communityGroupRow
	box      *gtk.Box
	avatar   *squareAvatar
	name     *gtk.Label
	sub      *gtk.Label
	c        model.Community
}

// communitiesTab is the tab's content (SidebarTab). Main thread only.
type communitiesTab struct {
	h        *Host
	root     *gtk.Box
	stack    *gtk.Stack
	list     *gtk.ListBox
	errLabel *gtk.Label
	retry    *gtk.Button
	empty    *gtk.Label
	hint     *gtk.Label
	refresh  *gtk.Button

	all      []model.Community
	rows     map[string]*communityRow
	order    []*communityRow // list order
	visible  map[string]bool // rows matching the query
	query    string
	selected string // open community ("" none)
	state    string

	shown   bool
	loaded  bool // a list arrived (this account)
	loading bool
	gen     int // bumps per load and on stop; late results are dropped
	cancel  context.CancelFunc
	pool    *avatarPool
	poolEnd context.CancelFunc
	timer   glib.SourceHandle

	overview *gtk.Box
	create   *gtk.Button
	extra    *gtk.Box
	saving   bool
	page     string
	home     *communityHome // the open home, if any
}

// newCommunitiesTab builds the tab (SidebarTabSpec.New).
func newCommunitiesTab(h *Host) SidebarTab {
	t := &communitiesTab{h: h, rows: map[string]*communityRow{}, visible: map[string]bool{}}
	t.build()
	communityTabs[h] = t
	return t
}

func (t *communitiesTab) build() {
	t.stack = gtk.NewStack()
	t.stack.SetVExpand(true)

	loading := tabStatusLabel(i18n.T("Loading communities…"))
	t.stack.AddNamed(loading, tabStateLoading)

	t.errLabel = tabStatusLabel(i18n.T("Could not load communities"))
	t.retry = tabButton(i18n.T("Retry"), t.load)
	t.stack.AddNamed(tabStatusBox(t.errLabel, t.retry), tabStateError)

	icon := newIcon(iconCommunityPeople, 96, "tab-empty-icon")
	t.empty = tabStatusLabel("")
	t.hint = tabStatusLabel(i18n.T("Communities bring related groups together with a shared announcement channel."))
	t.hint.AddCSSClass("tab-empty-hint")
	t.hint.SetMaxWidthChars(34)
	t.refresh = tabButton(i18n.T("Refresh"), t.load)
	emptyBox := tabStatusBox(icon, t.empty, t.hint, t.refresh)
	t.stack.AddNamed(emptyBox, tabStateEmpty)

	t.stack.AddNamed(tabStatusLabel(i18n.T("Not available")), tabStateUnavailable)

	t.list = gtk.NewListBox()
	t.list.AddCSSClass("community-list")
	atActivatableListBox(t.list) // AT-SPI selection opens a row (a11y_nav.go)
	singleTabStop(t.list)        // Tab leaves the list, arrows move between rows (a11y_tabstop.go)
	t.list.SetFilterFunc(func(row *gtk.ListBoxRow) bool {
		i := row.Index()
		return i >= 0 && i < len(t.order) && t.visible[t.order[i].c.JID]
	})
	t.list.ConnectRowActivated(func(row *gtk.ListBoxRow) {
		if i := row.Index(); i >= 0 && i < len(t.order) {
			t.open(t.order[i].c)
		}
	})
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	feed := gtk.NewBox(gtk.OrientationVertical, 0)
	t.create = communityShortcut(i18n.T("New community"), iconCommunityPeople, true, func() { t.createForm("") })
	feed.Append(t.create)
	feed.Append(t.list)
	scroll.SetChild(feed)
	t.stack.AddNamed(scroll, tabStateList)

	t.root = gtk.NewBox(gtk.OrientationVertical, 0)
	t.root.AddCSSClass("communities-tab")
	t.overview = gtk.NewBox(gtk.OrientationVertical, 0)
	header := gtk.NewBox(gtk.OrientationHorizontal, 8) // as the Chats header
	header.AddCSSClass("community-overview-header")
	title := newRowLabel("community-title")
	title.SetText(i18n.T("Communities"))
	title.SetHExpand(true)
	header.Append(title)
	if _, ok := t.h.Backend().(model.GroupJoinService); ok {
		link := gtk.NewButton()
		link.AddCSSClass("header-button")
		link.SetVAlign(gtk.AlignCenter)
		link.SetTooltipText(i18n.T("Join via link"))
		setAccessibleLabel(link, i18n.T("Join via link"))
		link.SetChild(newIcon(iconGalleryLink, 24, ""))
		link.ConnectClicked(func() { showGroupJoin(t.h, model.GroupInvite{}, nil) })
		header.Append(link)
	}
	add := gtk.NewButton()
	add.AddCSSClass("calls-green") // the "new" disc of every tab header
	add.SetVAlign(gtk.AlignCenter)
	add.SetTooltipText(i18n.T("New community"))
	add.SetCursorFromName("pointer")
	add.SetChild(newIcon(iconNewPlus, headerIconSize, ""))
	add.ConnectClicked(func() { t.createForm("") })
	header.Append(add)
	t.overview.Append(header)
	t.overview.Append(t.stack)
	t.root.Append(t.overview)
	t.root.AddController(newShortcuts("<Control>f", t.search))
	t.setState(tabStateLoading)
}

// Root is the tab's widget.
func (t *communitiesTab) Root() gtk.Widgetter { return t.root }

// Browsing communities changes only the sidebar. Leave the chat, its draft
// and the info panel in place, including when entered via Group info.
func (t *communitiesTab) Shown() {
	t.shown = true
	if s := t.h.sidebar; s != nil {
		s.header.SetVisible(false)
		s.searchBar.SetVisible(s.search.Text() != "")
	}
	if _, ok := t.h.OpenChat(); !ok {
		showCommunitiesWelcome(t.h)
	}
	t.load()
}

func (t *communitiesTab) search() bool {
	if t.home != nil || t.extra != nil || t.h.sidebar == nil {
		return false
	}
	s := t.h.sidebar
	s.searchBar.SetVisible(true)
	t.Filter(s.search.Text())
	s.search.GrabFocus()
	return true
}

func (t *communitiesTab) Hidden() {
	t.shown = false
	t.stopLoad()
	t.stopTimer()
	t.stopAvatars()
	t.closeExtra()
	if t.home != nil {
		t.home.close()
	}
	t.h.CloseContent(communitiesWelcomeID)
	t.page = ""
	if s := t.h.sidebar; s != nil {
		s.header.SetVisible(true)
	}
}

func (t *communitiesTab) Filter(term string) {
	t.query = term
	searching := t.h.sidebar != nil && t.h.sidebar.searchBar.Visible() && t.shown
	t.create.SetVisible(!searching)
	gtk.BaseWidget(t.overview.FirstChild()).SetVisible(!searching)
	t.render()
}

// load fetches the list off the main thread; a shown list stays until
// the new one arrives.
func (t *communitiesTab) load() {
	t.stopLoad()
	svc, ok := t.h.Backend().(model.CommunityService)
	c := t.h.Context()
	if !ok || c == nil || c.Post == nil {
		t.setState(tabStateUnavailable)
		return
	}
	gen := t.gen
	ctx, cancel := context.WithTimeout(ctxOf(c), tabLoadTimeout)
	t.cancel, t.loading = cancel, true
	if !t.loaded {
		t.setState(tabStateLoading)
	}
	go func() {
		cs, err := svc.ListCommunities(ctx)
		c.Post(func() {
			cancel()
			if gen != t.gen {
				return
			}
			t.cancel, t.loading = nil, false
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					log.Printf("communities: %v", err)
				}
				if t.loaded {
					return // keep the shown list
				}
				t.setState(tabStateError)
				return
			}
			t.loaded = true
			t.setCommunities(cs)
		})
	}()
}

// stopLoad cancels a list load in flight (its result is dropped).
func (t *communitiesTab) stopLoad() {
	t.gen++
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	t.loading = false
}

func (t *communitiesTab) stopTimer() {
	if t.timer != 0 {
		glib.SourceRemove(t.timer)
		t.timer = 0
	}
}

func (t *communitiesTab) stopAvatars() {
	if t.poolEnd != nil {
		t.poolEnd()
		t.poolEnd, t.pool = nil, nil
	}
}

// scheduleReload reloads the shown list after communitiesReloadDelayMS
// (several refreshes in that window cause one reload). A hidden tab
// reloads when shown.
func (t *communitiesTab) scheduleReload() {
	if !t.shown || t.timer != 0 {
		return
	}
	t.timer = glib.TimeoutAdd(communitiesReloadDelayMS, func() bool {
		t.timer = 0
		if t.shown {
			t.load()
		}
		return false
	})
}

// setCommunities replaces the list: rows are reused by JID (a shown
// picture stays until its reload finishes) and every row hydrates
// through a fresh pool.
func (t *communitiesTab) setCommunities(cs []model.Community) {
	recent := t.recent()
	cs = slices.Clone(cs)
	slices.SortStableFunc(cs, func(a, b model.Community) int {
		return recent[b.JID].activity().Compare(recent[a.JID].activity())
	})
	t.all = cs
	t.stopAvatars()
	ctx, end := context.WithCancel(ctxOf(t.h.Context()))
	t.pool, t.poolEnd = newAvatarPool(t.h.Context(), ctx), end

	t.list.RemoveAll()
	keep := make(map[string]*communityRow, len(cs))
	t.order = t.order[:0]
	for _, c := range cs {
		if _, dup := keep[c.JID]; dup || c.JID == "" {
			continue
		}
		r := t.rows[c.JID]
		if r == nil {
			r = newCommunityRow(t.h, c)
		}
		r.set(c)
		t.previewRows(r, recent[c.JID])
		keep[c.JID] = r
		t.order = append(t.order, r)
		t.list.Append(r.row)
	}
	t.rows = keep
	for _, r := range t.order {
		r.avatar.hydrate(t.pool) // also picks up pictures that changed while the tab was hidden
	}
	t.render()
}

// render applies the query: the matching rows, or the empty state.
func (t *communitiesTab) render() {
	if !t.loaded {
		return
	}
	t.visible = map[string]bool{}
	for _, c := range filterCommunities(t.all, t.query) {
		t.visible[c.JID] = true
	}
	t.list.InvalidateFilter()
	n := 0
	for _, r := range t.order {
		if t.visible[r.c.JID] {
			n++
		}
	}
	if n > 0 {
		t.setState(tabStateList)
		return
	}
	searching := strings.TrimSpace(t.query) != ""
	if searching {
		t.empty.SetText(i18n.T("No communities match your search."))
	} else {
		t.empty.SetText(i18n.T("You're not in any communities yet."))
	}
	t.refresh.SetVisible(!searching)
	t.setState(tabStateEmpty)
}

func (t *communitiesTab) setState(s string) {
	t.state = s
	t.stack.SetVisibleChildName(s)
}

// open selects c and shows its home.
func (t *communitiesTab) open(c model.Community) {
	showCommunityHome(t.h, c) // highlights c once the previous home closed
}

// highlight highlights the row of jid ("" = none).
func (t *communitiesTab) highlight(jid string) {
	t.selected = jid
	for _, r := range t.order {
		setClass(&r.box.Widget, "selected", r.c.JID == jid && jid != "")
	}
}

// back closes the home: the welcome page while the tab is shown.
func (t *communitiesTab) back() {
	if t.home != nil {
		t.home.close()
	}
	t.refreshActivity()
}

func (t *communitiesTab) groupUpdated(chatID string) {
	if chatID == "" {
		return
	}
	if t.home != nil && t.home.concerns(chatID) {
		t.home.load(true)
	}
	if _, ok := t.rows[chatID]; ok {
		t.scheduleReload()
	}
}

// pictureUpdated reloads the avatars showing jid.
func (t *communitiesTab) pictureUpdated(jid string) {
	if jid == "" {
		return
	}
	if r := t.rows[jid]; r != nil && t.pool != nil {
		r.avatar.hydrate(t.pool)
	}
	for _, r := range t.order {
		for _, pr := range r.previews {
			if pr.g.JID == jid {
				pr.avatar.hydrate(t.pool)
			}
		}
	}
	if t.home != nil {
		t.home.pictureUpdated(jid)
	}
}

// groupCountKnown shows n linked groups in community jid's row: the home's
// live details (joined and joinable groups, not the announcement group),
// so the row agrees with the home before the next list load brings the
// backend's count. Unlisted communities are ignored.
func (t *communitiesTab) groupCountKnown(jid string, n int) {
	r := t.rows[jid]
	if r == nil || r.c.GroupCount == n {
		return
	}
	c := r.c
	c.GroupCount = n
	r.set(c)
}

// reset forgets the account's communities (logout).
func (t *communitiesTab) reset() {
	t.closeExtra()
	if t.home != nil {
		t.home.close()
	}
	t.stopLoad()
	t.stopTimer()
	t.stopAvatars()
	t.list.RemoveAll()
	t.all, t.order = nil, nil
	t.rows, t.visible = map[string]*communityRow{}, map[string]bool{}
	t.loaded, t.selected = false, ""
	t.setState(tabStateLoading)
}

func newCommunityRow(h *Host, c model.Community) *communityRow {
	r := &communityRow{c: c}
	r.avatar = newSquareAvatar(h, c.JID, c.Name, communityRowAvatar)
	r.name = newRowLabel("chat-name")
	r.sub = newRowLabel("chat-preview")
	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	text.Append(r.name)
	text.Append(r.sub)
	r.box = gtk.NewBox(gtk.OrientationHorizontal, 16)
	r.box.AddCSSClass("chat-row")
	r.box.AddCSSClass("community-row")
	r.box.Append(r.avatar.root)
	r.box.Append(text)
	r.row = gtk.NewListBoxRow()
	col := gtk.NewBox(gtk.OrientationVertical, 0)
	col.Append(r.box)
	r.sub.SetVisible(false) // counts are announced by the row and shown in Group info
	r.body = gtk.NewBox(gtk.OrientationVertical, 0)
	col.Append(r.body)
	// "View all" starts in the name column of the rows above it. The line
	// is built like a row (its padding from the CSS, an avatar's width,
	// the 16 px gap), so it stays there at every UI scale: a padding
	// alone scales, the gap between avatar and name does not.
	gap := gtk.NewBox(gtk.OrientationHorizontal, 0)
	followUIScale(gap, func(percent int) { gap.SetSizeRequest(scaleSize(communityRowAvatar, percent), -1) })
	all := gtk.NewLabel(i18n.T("View all"))
	all.SetXAlign(0)
	all.SetHExpand(true)
	line := gtk.NewBox(gtk.OrientationHorizontal, 16)
	line.Append(gap)
	line.Append(all)
	more := gtk.NewButton()
	more.SetChild(line)
	more.AddCSSClass("community-more")
	more.SetFocusable(false) // Activating the parent list row already opens this community.
	more.ConnectClicked(func() { communitiesTabOf(h).open(r.c) })
	col.Append(more)
	col.AddCSSClass("community-card")
	r.row.SetChild(col)
	return r
}

// set shows c in the row.
func (r *communityRow) set(c model.Community) {
	r.c = c
	name := strings.TrimSpace(c.Name)
	if name == "" {
		name = i18n.T("Community")
	}
	r.name.SetText(name)
	r.sub.SetText(communitySubtitle(c))
	settingsA11yLabelC(r.row, joinNonEmpty(", ", name, r.sub.Text())) // the row is what AT sees
}

// --- shared tab widgets ---

// tabStatusLabel is a centred, wrapping status text of a sidebar tab.
func tabStatusLabel(text string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.AddCSSClass("tab-status")
	l.SetJustify(gtk.JustifyCenter)
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar)
	return l
}

// tabButton is a green action button of a tab status (Retry, Refresh).
func tabButton(label string, f func()) *gtk.Button {
	b := gtk.NewButtonWithLabel(label)
	b.AddCSSClass("tab-action")
	b.SetHAlign(gtk.AlignCenter)
	b.ConnectClicked(f)
	return b
}

// tabStatusBox stacks children centred at the top of the tab; they scroll
// in a short window (minsize.go).
func tabStatusBox(children ...gtk.Widgetter) *gtk.ScrolledWindow {
	box := gtk.NewBox(gtk.OrientationVertical, 12)
	box.AddCSSClass("tab-status-box")
	box.SetVAlign(gtk.AlignStart)
	box.SetHAlign(gtk.AlignCenter)
	for _, c := range children {
		box.Append(c)
	}
	return vScrollable(box)
}
