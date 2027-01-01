package gtkui

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/nyaruka/phonenumbers"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

var (
	channelGlyph       = iconDef{24, "M12 2a10 10 0 1 1-5 18.66L2 22l1.34-5A10 10 0 0 1 12 2ZM12 10.5a1.5 1.5 0 1 0 0 3a1.5 1.5 0 1 0 0-3ZM7 8a7 7 0 0 0 0 8l1.7-1A5 5 0 0 1 8.7 9ZM17 8l-1.7 1a5 5 0 0 1 0 6l1.7 1a7 7 0 0 0 0-8Z"}
	channelGlyphOps, _ = parseSVGPath(channelGlyph.d)
	channelPlus        = iconDef{24, "M12 2a10 10 0 1 1 0 20a10 10 0 1 1 0-20ZM12 4a8 8 0 1 0 0 16a8 8 0 1 0 0-16ZM11 7h2v4h4v2h-4v4h-2v-4H7v-2h4Z"}
	channelGrid        = iconDef{24, "M3 3h8v8H3ZM5 5v4h4V5ZM13 3h8v8h-8ZM15 5v4h4V5ZM3 13h8v8H3ZM5 15v4h4v-4ZM13 13h8v8h-8ZM15 15v4h4v-4Z"}
	channelRegion      = iconDef{24, "M3 6h18v2H3ZM6 11h12v2H6ZM10 16h4v2h-4Z"}
	channelVerified    = iconDef{24, "M12 1l3 2 4-.1 1 3.5 3 2.3-1 3.3 1 3.3-3 2.3-1 3.5-4-.1-3 2-3-2-4 .1-1-3.5-3-2.3L2 12 1 8.7l3-2.3 1-3.5L9 3ZM10.5 16.4l7-7-1.5-1.5-5.5 5.5-2.6-2.6-1.5 1.5Z"}
)

func channelColorIndex(id string) int {
	var hash uint32
	for _, r := range id {
		hash = hash*31 + uint32(r)
	}
	return int(hash % 5)
}

func channelColor(id string) string {
	return []string{"violet", "rose", "amber", "blue", "green"}[channelColorIndex(id)]
}

func drawChannelAvatar(cr *cairo.Context, w, h int, id string, dark bool) {
	palette := [][2]string{{"#252441", "#ab95ff"}, {"#391923", "#ff5167"}, {"#392c1b", "#ffcc75"}, {"#082e37", "#48d1e7"}, {"#17372a", "#45d586"}}
	pair := palette[channelColorIndex(id)]
	bg, fg := pair[0], pair[1]
	r, g, b := hexRGB(bg)
	if !dark {
		r, g, b = .92, .95, .96
		fg = bg
	}
	radius := float64(min(w, h)) / 2
	cr.SetSourceRGB(r, g, b)
	cr.Arc(radius, radius, radius, 0, 2*math.Pi)
	cr.Fill()
	cr.Translate(radius/2, radius/2)
	r, g, b = hexRGB(fg)
	paintIcon(cr, channelGlyphOps, 24, int(radius), int(radius), [4]float64{r, g, b, 1})
}

const channelDiscoverID = "channel-discover"

// channelBrowser owns navigation and public results. Followed channels are
// still bound by channelsTab and keep receiving events during discovery.
type channelBrowser struct {
	tab                                *channelsTab
	svc                                model.ChannelService
	pages                              *gtk.Stack
	suggest, results, filters, actions *gtk.Box
	menu                               *gtk.MenuButton
	back, regionButton                 *gtk.Button
	scroll, filterBar                  *gtk.ScrolledWindow
	finding, all, changing             bool
	previousSearch, homeSearch, region string
	searchText, view, category         string
	session, listing                   context.CancelFunc
	homeRows, findRows                 []*channelSuggestion
	busy                               map[string]bool
	cached                             model.ChannelPage
	cachedAt                           time.Time
	sections                           map[string]cachedSection
}

func newChannelBrowser(t *channelsTab) *channelBrowser {
	d := &channelBrowser{tab: t, pages: gtk.NewStack(), suggest: gtk.NewBox(gtk.OrientationVertical, 0), results: gtk.NewBox(gtk.OrientationVertical, 0)}
	d.svc, _ = t.h.Backend().(model.ChannelService)
	d.pages.SetVhomogeneous(false)
	d.pages.SetHhomogeneous(false)
	d.pages.SetVExpand(true)
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.Append(t.stack)
	box.Append(d.suggest)
	home := channelScroller(box)
	home.SetVExpand(true)
	d.pages.AddNamed(home, "home")
	find := gtk.NewBox(gtk.OrientationVertical, 0)
	find.AddCSSClass(drawerPageClass)
	d.filters = gtk.NewBox(gtk.OrientationHorizontal, 8)
	d.filters.AddCSSClass("channel-filters")
	d.filterBar = gtk.NewScrolledWindow()
	d.filterBar.SetPolicy(gtk.PolicyAutomatic, gtk.PolicyNever)
	d.filterBar.SetChild(d.filters)
	find.Append(d.filterBar)
	d.scroll = channelScroller(d.results)
	d.scroll.SetVExpand(true)
	find.Append(d.scroll)
	d.pages.AddNamed(find, "find")
	return d
}

func (d *channelBrowser) initHeader() {
	s := d.tab.h.sidebar
	d.back = callsButton(iconGoBack, i18n.T("Back"), "header-button", d.goBack)
	s.header.Prepend(d.back)
	d.regionButton = callsButton(channelRegion, i18n.T("Region"), "header-button", d.chooseRegion)
	s.header.Append(d.regionButton)
	d.menu = headerMenuButton(channelPlus, i18n.T("Channel options"), "header-button")
	pop := gtk.NewPopover()
	pop.SetHasArrow(false)
	pop.AddCSSClass("chat-menu")
	d.menu.SetPopover(pop)
	guardMenuButton(d.menu)
	list := gtk.NewBox(gtk.OrientationVertical, 0)
	for _, item := range []struct {
		name string
		icon iconDef
		fn   func()
	}{
		{i18n.T("Create channel"), railChannels, d.create},
		{i18n.T("Find channels"), iconSearch, d.explore},
	} {
		button := gtk.NewButton()
		button.AddCSSClass("channel-menu-item")
		line := gtk.NewBox(gtk.OrientationHorizontal, 10)
		line.Append(newIcon(item.icon, 18, ""))
		line.Append(gtk.NewLabel(item.name))
		button.SetChild(line)
		setAccessibleLabel(button, item.name)
		button.ConnectClicked(func() { d.menu.Popdown(); item.fn() })
		list.Append(button)
	}
	pop.SetChild(list)
	s.header.Append(d.menu)
}

func (d *channelBrowser) show() {
	s := d.tab.h.sidebar
	if s == nil {
		return
	}
	if d.menu == nil {
		d.initHeader()
	}
	d.previousSearch = s.search.Text()
	s.headerMenu.SetVisible(false)
	s.header.AddCSSClass("channel-header")
	settingsA11yLabelC(s.search, i18n.T("Search channels"))
	d.header(false)
	d.setSearch("")
	d.tab.h.CloseSidePanel("")
	if c, ok := d.tab.h.OpenChat(); !ok || c.Kind != model.ChatNewsletter {
		d.welcome()
	}
	if d.svc == nil {
		return
	}
	if d.region == "" {
		d.region = accountRegion(d.tab.h.SelfJID())
	}
	d.loadSuggestions()
}

func accountRegion(id string) string {
	phone, _, _ := strings.Cut(id, "@")
	if n, err := phonenumbers.Parse("+"+phone, ""); err == nil {
		if code := phonenumbers.GetRegionCodeForNumber(n); len(code) == 2 {
			return code
		}
	}
	return ""
}

func (d *channelBrowser) header(find bool) {
	d.finding = find
	s := d.tab.h.sidebar
	d.menu.SetVisible(!find && d.svc != nil)
	d.back.SetVisible(find)
	d.regionButton.SetVisible(find)
	setClass(&s.header.Widget, "finding", find)
	if find {
		s.title.SetText(i18n.T("Find channels"))
	} else {
		s.title.SetText(i18n.T("Channels"))
	}
	if d.actions != nil {
		d.actions.SetVisible(!find && d.svc != nil)
	}
}

func (d *channelBrowser) setSearch(q string) {
	d.changing = true
	d.tab.h.sidebar.search.SetText(q)
	d.changing = false
}

func (d *channelBrowser) hide() {
	d.stopListing()
	if d.session != nil {
		d.session()
		d.session = nil
	}
	d.releaseRows(&d.homeRows)
	clearChannelBox(d.suggest)
	d.finding, d.all = false, false
	d.homeSearch, d.searchText = "", ""
	jumpDrawerPage(d.pages, "home")
	s := d.tab.h.sidebar
	if d.menu != nil {
		d.menu.Popdown()
		d.menu.SetVisible(false)
		d.regionButton.SetVisible(false)
		d.back.SetVisible(false)
		s.headerMenu.SetVisible(true)
		s.header.RemoveCSSClass("channel-header")
		s.header.RemoveCSSClass("finding")
		d.setSearch(d.previousSearch)
	}
	d.tab.h.CloseContent(channelDiscoverID)
}

func (d *channelBrowser) reset() {
	if d.tab.shown {
		d.hide()
	}
	d.region, d.previousSearch = "", ""
	d.busy = nil
	d.sections = nil
	d.cached, d.cachedAt = model.ChannelPage{}, time.Time{}
}

func (d *channelBrowser) welcome() {
	col := gtk.NewBox(gtk.OrientationVertical, 0)
	col.SetHAlign(gtk.AlignCenter)
	col.SetVAlign(gtk.AlignCenter)
	col.SetVExpand(true)
	col.Append(newIcon(channelGlyph, 64, "channel-hero-icon"))
	title := callsLabel(i18n.T("Discover channels"), "channel-hero-title")
	title.SetJustify(gtk.JustifyCenter)
	title.SetXAlign(.5)
	col.Append(title)
	text := callsLabel(i18n.T("Entertainment, sports, news, lifestyle, people and more.\nFollow the channels that interest you"), "channel-hero-copy")
	text.SetJustify(gtk.JustifyCenter)
	text.SetXAlign(.5)
	col.Append(text)
	actions := gtk.NewBox(gtk.OrientationHorizontal, 12)
	actions.SetHAlign(gtk.AlignCenter)
	for _, a := range []struct {
		icon  iconDef
		title string
		do    func()
	}{
		{iconNewPlus, i18n.T("Create channel"), d.create},
		{channelGrid, i18n.T("Explore channels"), d.explore},
	} {
		box := gtk.NewBox(gtk.OrientationVertical, 8)
		box.AddCSSClass("channel-action")
		b := callsButton(a.icon, a.title, "calls-action-button", a.do)
		b.SetHAlign(gtk.AlignCenter)
		box.Append(b)
		caption := callsLabel(a.title, "channel-caption")
		caption.SetXAlign(.5)
		caption.SetJustify(gtk.JustifyCenter)
		box.Append(caption)
		actions.Append(box)
	}
	actions.SetVisible(d.svc != nil && !d.finding)
	col.Append(actions)
	page := vScrollable(col)
	page.AddCSSClass("channel-welcome")
	d.tab.h.ShowContent(ContentPage{ID: channelDiscoverID, Body: page, OnClose: func() {
		if d.actions == actions {
			d.actions = nil
		}
	}})
	d.actions = actions
}

func clearChannelBox(b *gtk.Box) {
	for child := b.FirstChild(); child != nil; child = b.FirstChild() {
		b.Remove(child)
	}
}
