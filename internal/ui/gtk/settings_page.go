package gtkui

// The settings page (React SettingsScreen.tsx): a full page with a 480 px
// left column — back arrow and "Settings", "Search settings", the profile
// card and the list of screens — and the selected screen on the right
// ("Settings" with a big icon while none is selected). Screens register
// with registerSettingsScreen; a screen may push a nested screen with a
// "Back" button (React nestedScreen). Main thread only.

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/view"
)

// settingsPageID is the FullPage ID of the settings page.
const settingsPageID = "settings"

// settingsPageKey is the Host.Ext key of the open page.
const settingsPageKey = "m6.settings-page"

// Page texts.
const (
	settingsTitle       = "Settings"
	settingsSearchHint  = "Search settings"
	settingsBack        = "Back"
	settingsSelfTimeout = 5 * time.Second
	settingsColumnWidth = 416 // keep the navigation near one third of a laptop window
	settingsColumnMin   = 320 // narrow windows shrink the column to this
	// settingsSearchNatChars is the search box's natural width in
	// characters: wide enough at any font size that the column's natural
	// width reaches settingsColumnWidth.
	settingsSearchNatChars = 120
	settingsNoResults      = "No results"
)

// settingsScreenSpec is one entry of the settings list.
type settingsScreenSpec struct {
	ID                 string  // built-ins: general, account, privacy, chats, notifications, shortcuts, help, logout; T7: advanced
	Label, Description string  // msgids (React text)
	Icon               iconDef // React settings_icons paths
	Order              int     // general 10, account 20, privacy 30, chats 40, notifications 50, shortcuts 60, help 70, advanced 80, logout 90
	Danger             bool
	New                func(sc *settingsCtx) gtk.Widgetter // built each time the item is selected
}

// settingsCtx is what a screen gets.
type settingsCtx struct {
	Host    *Host
	Prefs   *settingsPrefs
	Push    func(title string, body gtk.Widgetter) // nested screen with "Back" (React nestedScreen)
	OnLeave func(f func())                         // cleanup when the screen is left or the page closes

	screen   string                                      // owning screen ID
	addEntry func(e view.SettingsEntry, w gtk.Widgetter) // searchable row (w nil while indexing)
	leave    []func()                                    // this screen's OnLeave registrations
}

// settingsScreenRegistry holds the registered screens.
type settingsScreenRegistry struct {
	specs  []settingsScreenSpec // by (Order, ID)
	frozen bool                 // a page was opened
}

// settingsScreens is the process-wide screen registry (tests swap it).
var settingsScreens = &settingsScreenRegistry{}

// registerSettingsScreen adds a screen (init time). It panics on an empty
// or duplicate ID, a nil New, or after the first page open.
func registerSettingsScreen(s settingsScreenSpec) { settingsScreens.add(s) }

func (r *settingsScreenRegistry) add(s settingsScreenSpec) {
	switch {
	case r.frozen:
		panic(fmt.Sprintf("gtkui: settings screen %q registered after the settings page opened", s.ID))
	case strings.TrimSpace(s.ID) == "":
		panic("gtkui: settings screen with an empty ID")
	case s.New == nil:
		panic(fmt.Sprintf("gtkui: settings screen %q has a nil New", s.ID))
	case slices.ContainsFunc(r.specs, func(o settingsScreenSpec) bool { return o.ID == s.ID }):
		panic(fmt.Sprintf("gtkui: duplicate settings screen %q", s.ID))
	}
	r.specs = insertOrdered(r.specs, s, func(x settingsScreenSpec) (int, string) { return x.Order, x.ID })
}

// spec returns the screen id.
func (r *settingsScreenRegistry) spec(id string) (settingsScreenSpec, bool) {
	i := slices.IndexFunc(r.specs, func(s settingsScreenSpec) bool { return s.ID == id })
	if i < 0 {
		return settingsScreenSpec{}, false
	}
	return r.specs[i], true
}

// settingsNested is a pushed screen.
type settingsNested struct {
	title string
	body  gtk.Widgetter
}

// settingsPage is one open settings page.
type settingsPage struct {
	h     *Host
	prefs *settingsPrefs
	specs []settingsScreenSpec

	root      *gtk.Box
	search    *gtk.Text
	list      *gtk.ListBox
	noResults *gtk.Label
	rows      map[string]*gtk.ListBoxRow
	items     []view.SettingsItem

	// Search over individual setting rows (settings_search.go).
	left       *gtk.Stack               // "screens" list or "hits" results
	hits       *gtk.ListBox             // result rows, rebuilt per query
	hitRows    []*gtk.ListBoxRow        // result rows, in order
	entries    []view.SettingsEntry     // every searchable row, built once
	entrySeen  map[string]bool          // entry keys already in entries
	hitWidgets map[string]gtk.Widgetter // row key → widget of the shown screen
	indexBuilt bool                     // entries covers every screen
	probing    bool                     // building screens only to index them
	content    *gtk.Stack
	back       *gtk.Button // nested "Back"
	title      *gtk.Label
	body       *gtk.Box // holds the screen (or the nested one)
	scroll     *gtk.ScrolledWindow

	selfName, selfPhone *gtk.Label
	avatar              *Avatar
	profileDone         bool
	onProfile           []func()

	selected string
	nested   []settingsNested
	leave    []func()
	closed   bool
}

// openSettings shows the settings page (React SettingsScreen; a page
// already open is replaced by a fresh one). h must not be nil.
func openSettings(h *Host) *settingsPage {
	settingsScreens.frozen = true
	p := newSettingsPage(h)
	if h.ext == nil {
		h.ext = map[string]any{}
	}
	h.ext[settingsPageKey] = p
	h.ShowPage(FullPage{ID: settingsPageID, Body: p.root, OnClose: p.closedByHost})
	p.search.GrabFocus()
	p.loadProfile()
	return p
}

// openSettingsPage returns the open settings page (nil = none).
func openSettingsPage(h *Host) *settingsPage {
	p, _ := h.Ext(settingsPageKey, nil).(*settingsPage)
	if p == nil || p.closed {
		return nil
	}
	return p
}

func newSettingsPage(h *Host) *settingsPage {
	p := &settingsPage{
		h:          h,
		prefs:      settingsPrefsOf(h),
		specs:      slices.Clone(settingsScreens.specs),
		rows:       map[string]*gtk.ListBoxRow{},
		entrySeen:  map[string]bool{},
		hitWidgets: map[string]gtk.Widgetter{},
	}
	p.root = gtk.NewBox(gtk.OrientationHorizontal, 0)
	p.root.AddCSSClass("settings-page")
	p.root.SetHExpand(true)
	p.root.SetVExpand(true)
	// GTK has no max-width: a scrolled window caps the column's natural
	// width at settingsColumnWidth; narrow windows shrink it down to 320 px.
	colBox := gtk.NewScrolledWindow()
	colBox.SetHExpand(false) // children's hexpand must not propagate
	// Horizontally EXTERNAL, not NEVER: with NEVER the scrolled window
	// passes the child's natural width through and ignores the max
	// content width. The child is never narrower than its minimum
	// (settingsColumnMin), so nothing is ever scrolled out of view.
	colBox.SetPolicy(gtk.PolicyExternal, gtk.PolicyNever)
	colBox.SetMinContentWidth(settingsColumnMin)
	colBox.SetMaxContentWidth(settingsColumnWidth)
	colBox.SetPropagateNaturalWidth(true)
	colBox.SetChild(p.buildColumn())
	p.root.Append(colBox)
	sep := gtk.NewSeparator(gtk.OrientationVertical)
	sep.AddCSSClass("settings-separator")
	p.root.Append(sep)
	p.root.Append(p.buildContent())
	p.root.AddController(newShortcuts("Escape", p.escape))
	return p
}

// buildColumn is the left column (React SettingsScreen Sidebar).
func (p *settingsPage) buildColumn() gtk.Widgetter {
	col := gtk.NewBox(gtk.OrientationVertical, 0)
	col.AddCSSClass("settings-sidebar")
	col.SetSizeRequest(settingsColumnMin, -1)

	head := gtk.NewBox(gtk.OrientationVertical, 4)
	head.AddCSSClass("settings-header")
	top := gtk.NewBox(gtk.OrientationHorizontal, 12)
	top.AddCSSClass("settings-top")
	backBtn := gtk.NewButton()
	backBtn.AddCSSClass("settings-back")
	backBtn.AddCSSClass("header-button")
	backBtn.SetChild(newIcon(iconSettingsBack, 24, ""))
	backBtn.SetTooltipText(i18n.T(settingsBack))
	settingsA11yLabel(backBtn, i18n.T(settingsBack))
	backBtn.ConnectClicked(p.close)
	top.Append(backBtn)
	title := gtk.NewLabel(i18n.T(settingsTitle))
	title.AddCSSClass("settings-title")
	title.SetXAlign(0)
	top.Append(title)
	head.Append(top)

	search := gtk.NewBox(gtk.OrientationHorizontal, 12)
	search.AddCSSClass("search-pill")
	search.Append(newIcon(iconSearch, searchIconSize, "search-icon"))
	p.search = newSearchText()
	p.search.AddCSSClass("search-text")
	p.search.SetMaxLength(256)
	p.search.SetVAlign(gtk.AlignCenter)
	p.search.SetPlaceholderText(i18n.T(settingsSearchHint))
	p.search.SetHExpand(true)
	// The search box asks for a wide natural width, so the column's
	// scrolled window (natural width clamped to 320–416 px) is 416 px
	// wide when there is room; its minimum stays small.
	p.search.SetMaxWidthChars(settingsSearchNatChars)
	p.search.ConnectChanged(func() { p.filter(p.search.Text()) })
	settingsA11yLabel(p.search, i18n.T(settingsSearchHint))
	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(keyval, _ uint, _ gdk.ModifierType) bool {
		if keyval == gdk.KEY_Down || keyval == gdk.KEY_KP_Down {
			return p.focusFirstItem()
		}
		return false
	})
	p.search.AddController(keys)
	search.Append(p.search)
	click := gtk.NewGestureClick()
	click.ConnectPressed(func(int, float64, float64) { p.search.GrabFocus() })
	search.AddController(click)
	head.Append(search)
	col.Append(head)

	col.Append(p.buildProfile())

	p.list = gtk.NewListBox()
	p.list.AddCSSClass("settings-list")
	p.list.SetSelectionMode(gtk.SelectionSingle)
	p.list.SetActivateOnSingleClick(true)
	for _, s := range p.specs {
		p.items = append(p.items, view.SettingsItem{ID: s.ID, Label: i18n.T(s.Label), Description: i18n.T(s.Description), Danger: s.Danger})
		row := p.buildItem(s)
		p.rows[s.ID] = row
		p.list.Append(row)
	}
	// The row's widget name is its screen ID (signal wrappers are new Go
	// values, so rows cannot be looked up by pointer).
	p.list.ConnectRowActivated(func(row *gtk.ListBoxRow) { p.Select(row.Name()) })

	// Search results replace the screen list while a query is typed.
	p.hits = gtk.NewListBox()
	p.hits.AddCSSClass("settings-list")
	p.hits.SetSelectionMode(gtk.SelectionSingle)
	p.hits.SetActivateOnSingleClick(true)
	p.hits.ConnectRowActivated(func(row *gtk.ListBoxRow) { p.revealByKey(row.Name()) })
	p.left = gtk.NewStack()
	p.left.AddNamed(p.list, "screens")
	p.left.AddNamed(p.hits, "hits")
	p.left.SetVisibleChildName("screens")

	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetChild(p.left)
	col.Append(scroll)
	p.noResults = gtk.NewLabel(i18n.T(settingsNoResults))
	p.noResults.AddCSSClass("settings-no-results")
	p.noResults.SetVisible(false)
	col.Append(p.noResults)
	return col
}

// buildItem is one list entry (React SettingsMenuItem).
func (p *settingsPage) buildItem(s settingsScreenSpec) *gtk.ListBoxRow {
	box := gtk.NewBox(gtk.OrientationHorizontal, 16)
	box.AddCSSClass("settings-item")
	icon := newIcon(s.Icon, 24, "settings-item-icon")
	box.Append(icon)
	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	l := gtk.NewLabel(i18n.T(s.Label))
	l.AddCSSClass("settings-item-label")
	l.SetXAlign(0)
	text.Append(l)
	if s.Description != "" {
		d := gtk.NewLabel(i18n.T(s.Description))
		d.AddCSSClass("settings-item-desc")
		d.SetXAlign(0)
		d.SetWrap(true)
		text.Append(d)
	}
	box.Append(text)
	row := gtk.NewListBoxRow()
	row.SetName(s.ID)
	row.AddCSSClass("settings-item-row")
	if s.Danger {
		row.AddCSSClass("danger")
	}
	row.SetChild(box)
	return row
}

// buildProfile is the profile card (React ProfileCard).
func (p *settingsPage) buildProfile() gtk.Widgetter {
	card := gtk.NewBox(gtk.OrientationHorizontal, 16)
	card.AddCSSClass("settings-profile")
	self := p.h.SelfJID()
	p.avatar = NewAvatar(p.h.Context(), self, "", 48)
	card.Append(p.avatar.Root)
	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetVAlign(gtk.AlignCenter)
	p.selfName = gtk.NewLabel("")
	p.selfName.AddCSSClass("settings-profile-name")
	p.selfName.SetXAlign(0)
	p.selfName.SetEllipsize(pango.EllipsizeEnd)
	text.Append(p.selfName)
	p.selfPhone = gtk.NewLabel(view.PhoneLabel(self))
	p.selfPhone.AddCSSClass("settings-profile-phone")
	p.selfPhone.SetXAlign(0)
	text.Append(p.selfPhone)
	card.Append(text)
	return card
}

// loadProfile fetches our name off the main thread.
func (p *settingsPage) loadProfile() {
	b := p.h.Backend()
	c := p.h.Context()
	if b == nil || c == nil || c.Post == nil {
		p.profileLoaded()
		return
	}
	parent := c.Ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, settingsSelfTimeout)
		prof, err := b.Self(ctx)
		cancel()
		c.Post(func() {
			if err == nil && !p.closed {
				p.selfName.SetText(prof.Name)
				if prof.JID != "" {
					p.selfPhone.SetText(view.PhoneLabel(prof.JID))
					p.avatar.Update(prof.JID, prof.Name)
				}
			}
			p.profileLoaded()
		})
	}()
}

// profileLoaded runs the callbacks waiting for the profile card.
func (p *settingsPage) profileLoaded() {
	p.profileDone = true
	fs := p.onProfile
	p.onProfile = nil
	for _, f := range fs {
		f()
	}
}

// whenProfile runs f once the profile card is filled (screenshots).
func (p *settingsPage) whenProfile(f func()) {
	if p.profileDone {
		f()
		return
	}
	p.onProfile = append(p.onProfile, f)
}

// buildContent is the right pane.
func (p *settingsPage) buildContent() gtk.Widgetter {
	p.content = gtk.NewStack()
	// Sibling categories switch almost at once (WhatsApp Web): a quick
	// crossfade, no sideways slide.
	p.content.SetTransitionType(gtk.StackTransitionTypeCrossfade)
	p.content.SetTransitionDuration(motionFast)
	p.content.AddCSSClass("settings-content")
	p.content.SetHExpand(true)
	p.content.SetVExpand(true)

	empty := gtk.NewBox(gtk.OrientationVertical, 16)
	empty.AddCSSClass("settings-empty")
	empty.SetHAlign(gtk.AlignCenter)
	empty.SetVAlign(gtk.AlignCenter)
	empty.Append(newIcon(iconSettingsGear, 80, "settings-empty-icon"))
	l := gtk.NewLabel(i18n.T(settingsTitle))
	l.AddCSSClass("settings-empty-title")
	empty.Append(l)
	p.content.AddNamed(empty, "empty")

	inner := gtk.NewBox(gtk.OrientationVertical, 0)
	inner.AddCSSClass("settings-screen-box")
	p.back = gtk.NewButton()
	p.back.AddCSSClass("settings-nested-back")
	p.back.AddCSSClass("header-button")
	bb := gtk.NewBox(gtk.OrientationHorizontal, 8)
	bb.Append(newIcon(iconSettingsBack, 24, ""))
	bb.Append(gtk.NewLabel(i18n.T(settingsBack)))
	p.back.SetChild(bb)
	p.back.SetHAlign(gtk.AlignStart)
	p.back.SetVisible(false)
	p.back.ConnectClicked(func() { p.Pop() })
	inner.Append(p.back)
	p.title = gtk.NewLabel("")
	p.title.AddCSSClass("settings-screen-title")
	p.title.SetXAlign(0)
	inner.Append(p.title)
	p.body = gtk.NewBox(gtk.OrientationVertical, 0)
	p.body.AddCSSClass("settings-body")
	inner.Append(p.body)
	p.scroll = gtk.NewScrolledWindow()
	p.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	p.scroll.SetChild(inner)
	p.content.AddNamed(p.scroll, "screen")
	p.content.SetVisibleChildName("empty")
	return p.content
}

// filter swaps the left column between the screen list and the individual
// setting rows matching query (the index is built on the first search).
func (p *settingsPage) filter(query string) {
	if strings.TrimSpace(query) == "" {
		p.left.SetVisibleChildName("screens")
		p.noResults.SetVisible(false)
		return
	}
	p.buildIndex()
	matches := view.FilterSettingsEntries(p.entries, query)
	for _, r := range p.hitRows {
		p.hits.Remove(r)
	}
	p.hitRows = p.hitRows[:0]
	for _, e := range matches {
		r := p.buildHit(e)
		p.hits.Append(r)
		p.hitRows = append(p.hitRows, r)
	}
	p.left.SetVisibleChildName("hits")
	p.noResults.SetVisible(len(matches) == 0)
}

// buildIndex builds every screen once, off-screen, to collect its searchable
// rows. The widgets are discarded and their cleanups run at once.
func (p *settingsPage) buildIndex() {
	if p.indexBuilt {
		return
	}
	p.indexBuilt = true
	p.probing = true
	for _, s := range p.specs {
		sc := p.ctxFor(s.ID)
		safeCall("settings index "+s.ID, func() { _ = s.New(sc) })
	}
	p.probing = false
}

// addEntry records a searchable row: its metadata once, and its widget while
// its screen is the shown one (nil while indexing).
func (p *settingsPage) addEntry(e view.SettingsEntry, w gtk.Widgetter) {
	if !p.entrySeen[e.Key] {
		p.entrySeen[e.Key] = true
		p.entries = append(p.entries, e)
	}
	if w != nil && !p.probing && e.Screen == p.selected {
		p.hitWidgets[e.Key] = w
	}
}

// buildHit is one search result: the row title, its screen and description.
func (p *settingsPage) buildHit(e view.SettingsEntry) *gtk.ListBoxRow {
	box := gtk.NewBox(gtk.OrientationHorizontal, 16)
	spec, hasSpec := settingsScreens.spec(e.Screen)
	if hasSpec && spec.Icon.d != "" {
		box.Append(newIcon(spec.Icon, 24, "settings-item-icon"))
	}
	text := gtk.NewBox(gtk.OrientationVertical, 2)
	l := gtk.NewLabel(e.Label)
	l.AddCSSClass("settings-item-label")
	l.SetXAlign(0)
	text.Append(l)
	caption := e.Desc
	if hasSpec {
		if name := i18n.T(spec.Label); caption == "" {
			caption = name
		} else {
			caption = name + " · " + caption
		}
	}
	if caption != "" {
		d := gtk.NewLabel(caption)
		d.AddCSSClass("settings-item-desc")
		d.SetXAlign(0)
		d.SetWrap(true)
		text.Append(d)
	}
	box.Append(text)
	row := gtk.NewListBoxRow()
	row.AddCSSClass("settings-item-row") // same margin, padding and hover as the screen rows
	row.SetName(e.Key)
	row.SetChild(box)
	return row
}

// revealByKey opens the screen of the entry key and highlights its row.
func (p *settingsPage) revealByKey(key string) {
	i := slices.IndexFunc(p.entries, func(e view.SettingsEntry) bool { return e.Key == key })
	if i < 0 {
		return
	}
	p.Select(p.entries[i].Screen)
	w := p.hitWidgets[key]
	if w == nil {
		return
	}
	p.reveal(w)
}

// reveal scrolls w into view and flashes a highlight on it.
func (p *settingsPage) reveal(w gtk.Widgetter) {
	bw := gtk.BaseWidget(w)
	bw.AddCSSClass("settings-search-hit")
	glib.TimeoutAdd(1600, func() bool {
		bw.RemoveCSSClass("settings-search-hit")
		return false
	})
	// Wait for the screen's allocation before reading its position.
	p.body.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		if rect, ok := bw.ComputeBounds(p.scroll); ok && rect != nil {
			adj := p.scroll.VAdjustment()
			adj.SetValue(max(0, float64(rect.Y())-adj.PageSize()/3))
		}
		bw.GrabFocus()
		return false
	})
}

// focusFirstItem moves the keyboard focus from the search box to the
// first shown item (Down arrow); it reports whether there was one.
func (p *settingsPage) focusFirstItem() bool {
	if p.left.VisibleChildName() == "hits" {
		if len(p.hitRows) > 0 {
			return p.hitRows[0].GrabFocus()
		}
		return false
	}
	for _, s := range p.specs {
		if row := p.rows[s.ID]; row.Visible() {
			return row.GrabFocus()
		}
	}
	return false
}

// visibleItems lists the IDs of the shown items, in order (tests).
func (p *settingsPage) visibleItems() []string {
	var out []string
	for _, s := range p.specs {
		if p.rows[s.ID].Visible() {
			out = append(out, s.ID)
		}
	}
	return out
}

// Select shows screen id (an unknown ID is ignored).
func (p *settingsPage) Select(id string) bool {
	spec, ok := settingsScreens.spec(id)
	if !ok || p.closed {
		return false
	}
	p.runLeave()
	p.nested = nil
	p.selected = id
	clear(p.hitWidgets) // the previous screen's widgets are gone
	if row := p.rows[id]; row != nil {
		p.list.SelectRow(row)
	}
	sc := p.ctxFor(id)
	var w gtk.Widgetter
	safeCall("settings screen "+id, func() { w = spec.New(sc) })
	p.leave = sc.leave
	p.setBody(i18n.T(spec.Label), w, false)
	p.content.SetVisibleChildName("screen")
	return true
}

// ctx is the screen context of the current selection.
func (p *settingsPage) ctx() *settingsCtx { return p.ctxFor(p.selected) }

// ctxFor is the screen context of a screen being built.
func (p *settingsPage) ctxFor(screen string) *settingsCtx {
	sc := &settingsCtx{
		Host: p.h, Prefs: p.prefs, Push: p.push,
		screen: screen, addEntry: p.addEntry,
	}
	sc.OnLeave = func(f func()) {
		if p.probing {
			f() // indexing: the throwaway widgets' handlers stop at once
			return
		}
		sc.leave = append(sc.leave, f)
	}
	return sc
}

// push shows a nested screen with "Back".
func (p *settingsPage) push(title string, body gtk.Widgetter) {
	if p.closed || p.selected == "" {
		return
	}
	p.nested = append(p.nested, settingsNested{title: title, body: body})
	p.setBody(title, body, true)
}

// Pop leaves the nested screen; it reports whether one was shown.
func (p *settingsPage) Pop() bool {
	if len(p.nested) == 0 {
		return false
	}
	p.nested = p.nested[:len(p.nested)-1]
	if n := len(p.nested); n > 0 {
		p.setBody(p.nested[n-1].title, p.nested[n-1].body, true)
		return true
	}
	// Rebuild the screen (its widgets were replaced).
	id := p.selected
	p.selected = ""
	p.Select(id)
	return true
}

// setBody replaces the shown screen.
func (p *settingsPage) setBody(title string, w gtk.Widgetter, nested bool) {
	for c := p.body.FirstChild(); c != nil; c = p.body.FirstChild() {
		p.body.Remove(c)
	}
	if w != nil {
		p.body.Append(w)
	}
	p.title.SetText(title)
	p.title.SetVisible(!nested)
	p.back.SetVisible(nested)
	p.scroll.VAdjustment().SetValue(0)
}

// Nested reports whether a nested screen is shown.
func (p *settingsPage) Nested() bool { return len(p.nested) > 0 }

// Selected is the selected screen ("" = none).
func (p *settingsPage) Selected() string { return p.selected }

// escape clears the search, else pops a nested screen, else closes the page.
func (p *settingsPage) escape() bool {
	if p.search.Text() != "" {
		p.search.SetText("")
		return true
	}
	if p.Pop() {
		return true
	}
	p.close()
	return true
}

// close closes the page.
func (p *settingsPage) close() { p.h.ClosePage(settingsPageID) }

// closedByHost is the FullPage OnClose: the page is gone (back, Escape,
// replaced, logout).
func (p *settingsPage) closedByHost() {
	if p.closed {
		return
	}
	p.closed = true
	p.runLeave()
	if p.h.ext[settingsPageKey] == p {
		delete(p.h.ext, settingsPageKey)
	}
}

// runLeave runs the current screen's cleanups.
func (p *settingsPage) runLeave() {
	fs := p.leave
	p.leave = nil
	for i, f := range fs {
		safeCall(fmt.Sprintf("settings leave %d", i), f)
	}
}
