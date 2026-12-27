package gtkui

import (
	"strconv"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// membersPage is the full member list of a group: a search entry over a
// virtualised list (only the visible rows exist, so 1024 members cost a
// screenful of widgets). Main thread only.
type membersPage struct {
	owner    *chatInfoPanel
	h        *Host
	avatars  *Context
	root     *gtk.Box
	entry    *gtk.SearchEntry
	ids      *gtk.StringList // indices into shown
	list     *gtk.ListView
	empty    *gtk.Label
	all      []model.Member
	shown    []model.Member
	self     string
	rows     map[uintptr]*memberRow
	rowItems map[uintptr]int // bound row → index into shown
}

// newMembersPage builds the members page for ms (sorted by the caller);
// focusSearch focuses the search entry once shown.
func newMembersPage(h *Host, ms []model.Member, selfJID string, focusSearch bool) gtk.Widgetter {
	var c *Context
	if h != nil {
		c = limitedAvatarContext(h.c, ctxOf(h.c))
	}
	return buildMembersPage(h, c, ms, selfJID, focusSearch).root
}

func buildMembersPage(h *Host, avatars *Context, ms []model.Member, selfJID string, focusSearch bool) *membersPage {
	p := &membersPage{h: h, avatars: avatars, rows: map[uintptr]*memberRow{}, rowItems: map[uintptr]int{}}
	p.entry = gtk.NewSearchEntry()
	p.entry.AddCSSClass("members-search-entry")
	p.entry.SetPlaceholderText(i18n.T("Search members"))
	p.entry.SetMarginStart(16)
	p.entry.SetMarginEnd(16)
	p.entry.SetMarginTop(12)
	p.entry.SetMarginBottom(8)
	p.entry.ConnectSearchChanged(p.filter)

	p.ids = gtk.NewStringList(nil)
	factory := gtk.NewSignalListItemFactory()
	factory.ConnectSetup(p.setupRow)
	factory.ConnectBind(p.bindRow)
	factory.ConnectUnbind(func(obj *coreglib.Object) { delete(p.rowItems, obj.Native()) })
	factory.ConnectTeardown(func(obj *coreglib.Object) {
		if r := p.rows[obj.Native()]; r != nil {
			r.release()
		}
		delete(p.rows, obj.Native())
		delete(p.rowItems, obj.Native())
	})
	sel := gtk.NewSingleSelection(p.ids)
	p.list = gtk.NewListView(sel, &factory.ListItemFactory)
	atActivatableListView(p.list, sel) // AT-SPI selection opens a row (a11y_nav.go)
	p.list.AddCSSClass("members-list")
	p.list.SetSingleClickActivate(true)
	p.list.SetTabBehavior(gtk.ListTabItem) // Tab leaves the list; arrows move between members
	p.list.ConnectActivate(func(pos uint) {
		// A list activation (AT-SPI) may name our own row, which input
		// cannot activate.
		if i := int(pos); i < len(p.shown) && p.shown[i].JID != p.self {
			openMember(p.h, p.shown[i])
		}
	})
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetChild(p.list)

	p.empty = gtk.NewLabel(i18n.T("No members found"))
	p.empty.AddCSSClass("info-muted")
	p.empty.AddCSSClass("members-empty")
	p.empty.SetVisible(false)

	p.root = gtk.NewBox(gtk.OrientationVertical, 0)
	p.root.AddCSSClass("members-page")
	p.root.Append(p.entry)
	p.root.Append(p.empty)
	p.root.Append(scroll)
	p.setMembers(ms, selfJID)
	if focusSearch {
		p.root.ConnectMap(func() { p.entry.GrabFocus() })
	}
	return p
}

// setMembers replaces the members (keeping the query).
func (p *membersPage) setMembers(ms []model.Member, self string) {
	p.all, p.self = ms, self
	p.filter()
}

// filter shows the members matching the search text.
func (p *membersPage) filter() {
	p.shown = view.FilterMembers(p.all, p.entry.Text())
	ids := make([]string, len(p.shown))
	for i := range ids {
		ids[i] = strconv.Itoa(i)
	}
	p.ids.Splice(0, p.ids.NItems(), ids)
	p.empty.SetVisible(len(p.shown) == 0)
}

func (p *membersPage) setupRow(obj *coreglib.Object) {
	item := listItem(obj)
	if item == nil {
		return
	}
	r := newMemberRow(p.avatars)
	r.enableManagement(p.owner)
	item.SetSelectable(false) // arrows move the focus only (atActivatableListView)
	item.SetChild(r.root)
	p.rows[obj.Native()] = r
}

func (p *membersPage) bindRow(obj *coreglib.Object) {
	item := listItem(obj)
	r := p.rows[obj.Native()]
	if item == nil || r == nil {
		return
	}
	so := stringObject(item.Item())
	if so == nil {
		return
	}
	i, err := strconv.Atoi(so.String())
	if err != nil || i < 0 || i >= len(p.shown) {
		return
	}
	m := p.shown[i]
	r.bind(m, p.self)
	r.bindManagement(p.owner, m, p.self)
	setListItemActivatable(item, m.JID != p.self)
	item.SetAccessibleLabel(r.a11y) // the list item is what AT sees
	p.rowItems[obj.Native()] = i
}

// pictureChanged reloads the bound rows showing jid.
func (p *membersPage) pictureChanged(jid string) {
	for _, r := range p.rows {
		if r.jid == jid {
			r.avatar.Reload()
		}
	}
}

// release forgets every row's avatar job (page popped).
func (p *membersPage) release() {
	for _, r := range p.rows {
		r.release()
	}
}

// boundRows is the number of rows with a member (tests).
func (p *membersPage) boundRows() int { return len(p.rowItems) }
