package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

const (
	bizToolsTabID = "biz-tools"

	bizPageAgent        = "biz-agent"
	bizPageCatalogue    = "biz-catalogue"
	bizPageAdvertise    = "biz-advertise"
	bizPageBroadcasts   = "biz-broadcasts"
	bizPageQuickReplies = "biz-quick-replies"
	bizPageLists        = "biz-lists"
	bizPageAudience     = "biz-audience"
	bizPageHelp         = "biz-help"
)

// Icons for the Business Tools drawer rows (24x24 viewBox).
var (
	iconBizAgent      = iconDef{24, "M12 2l2.4 6.6L21 11l-6.6 2.4L12 20l-2.4-6.6L3 11l6.6-2.4L12 2zm7 12l1 2.5L22.5 18l-2.5 1L19 21.5 18 19l-2.5-1 2.5-1.5L19 14z"}
	iconBizCatalog    = iconDef{24, "M4 4h7v7H4V4zm9 0h7v7h-7V4zM4 13h7v7H4v-7zm9 0h7v7h-7v-7z"}
	iconBizAdvertise  = iconDef{24, "M18 11v2h4v-2h-4zm-2 6.61c.96.71 2.21 1.65 3.2 2.39.4-.53.8-1.07 1.2-1.6-.99-.74-2.24-1.68-3.2-2.4-.4.54-.8 1.08-1.2 1.61zM20.4 5.6c-.4-.53-.8-1.07-1.2-1.6-.99.74-2.24 1.68-3.2 2.4.4.53.8 1.07 1.2 1.6.96-.72 2.21-1.65 3.2-2.4zM4 9c-1.1 0-2 .9-2 2v2c0 1.1.9 2 2 2h1v4h2v-4h1l5 3V6L8 9H4zm11.5 3c0-1.33-.58-2.53-1.5-3.35v6.69c.92-.81 1.5-2.01 1.5-3.34z"}
	iconBizBroadcast  = iconDef{24, "M12 2C6.48 2 2 6.48 2 12c0 2.02.6 3.9 1.63 5.47l1.45-1.45C4.4 14.84 4 13.47 4 12c0-4.42 3.58-8 8-8s8 3.58 8 8c0 1.47-.4 2.84-1.08 4.02l1.45 1.45C21.4 15.9 22 14.02 22 12c0-5.52-4.48-10-10-10zm0 4c-3.31 0-6 2.69-6 6 0 1.19.35 2.3.95 3.24l1.46-1.46C8.15 13.24 8 12.64 8 12c0-2.21 1.79-4 4-4s4 1.79 4 4c0 .64-.15 1.24-.41 1.78l1.46 1.46c.6-.94.95-2.05.95-3.24 0-3.31-2.69-6-6-6zm0 4a2 2 0 1 0 0 4 2 2 0 0 0 0-4z"}
	iconBizQuickReply = iconDef{24, "M7 2v11h3v9l7-12h-4l4-8H7z"}
	iconBizLabel      = iconDef{24, "M17.63 5.84C17.27 5.33 16.67 5 16 5L5 5.01C3.9 5.01 3 5.9 3 7v10c0 1.1.9 1.99 2 1.99L16 19c.67 0 1.27-.33 1.63-.84L22 12l-4.37-6.16zM16 17H5V7h11l3.55 5L16 17z"}
	iconBizAudience   = iconDef{24, "M16 11c1.66 0 2.99-1.34 2.99-3S17.66 5 16 5c-1.66 0-3 1.34-3 3s1.34 3 3 3zm-8 0c1.66 0 2.99-1.34 2.99-3S9.66 5 8 5C6.34 5 5 6.34 5 8s1.34 3 3 3zm0 2c-2.33 0-7 1.17-7 3.5V19h14v-2.5c0-2.33-4.67-3.5-7-3.5zm8 0c-.29 0-.62.02-.97.05 1.16.84 1.97 1.97 1.97 3.45V19h6v-2.5c0-2.33-4.67-3.5-7-3.5z"}
)

type bizToolEntry struct {
	id       string // matches WhatsApp Web data-testid / drawer item ID
	pageID   string // "" opens Settings directly (Business profile)
	title    string
	subtitle string
	icon     iconDef
}

type bizToolSection struct {
	heading string // "" omits heading (bottom section)
	items   []bizToolEntry
}

func bizToolSections() []bizToolSection {
	return []bizToolSection{
		{
			heading: i18n.T("Grow your business"),
			items: []bizToolEntry{
				{
					id:       "biz-tools-business-ai",
					pageID:   bizPageAgent,
					title:    i18n.T("Meta Business Agent"),
					subtitle: i18n.T("AI agent that replies to customers"),
					icon:     iconBizAgent,
				},
				{
					id:       "biz-tools-biz-profile",
					pageID:   "",
					title:    i18n.T("Business profile"),
					subtitle: i18n.T("Manage address, hours and websites"),
					icon:     railTools,
				},
				{
					id:       "biz-tools-catalog",
					pageID:   bizPageCatalogue,
					title:    i18n.T("Catalogue"),
					subtitle: i18n.T("Show products and services"),
					icon:     iconBizCatalog,
				},
			},
		},
		{
			heading: i18n.T("Reach more customers"),
			items: []bizToolEntry{
				{
					id:       "biz-tools-advertise",
					pageID:   bizPageAdvertise,
					title:    i18n.T("Advertise"),
					subtitle: i18n.T("Create ads on Facebook and Instagram"),
					icon:     iconBizAdvertise,
				},
				{
					id:       "biz-tools-broadcasts-v2",
					pageID:   bizPageBroadcasts,
					title:    i18n.T("Business broadcast"),
					subtitle: i18n.T("Send updates to multiple customers"),
					icon:     iconBizBroadcast,
				},
			},
		},
		{
			heading: i18n.T("Messaging"),
			items: []bizToolEntry{
				{
					id:       "biz-tools-quick-replies",
					pageID:   bizPageQuickReplies,
					title:    i18n.T("Quick replies"),
					subtitle: i18n.T("Reuse frequent messages"),
					icon:     iconBizQuickReply,
				},
				{
					id:       "biz-tools-labels",
					pageID:   bizPageLists,
					title:    i18n.T("Lists"),
					subtitle: i18n.T("Manage people and groups"),
					icon:     iconBizLabel,
				},
			},
		},
		{
			heading: "",
			items: []bizToolEntry{
				{
					id:       "biz-tools-broadcasts",
					pageID:   bizPageAudience,
					title:    i18n.T("Broadcast audience"),
					subtitle: i18n.T("Upload a list of broadcast recipients"),
					icon:     iconBizAudience,
				},
				{
					id:       "biz-tools-help-center",
					pageID:   bizPageHelp,
					title:    i18n.T("Business help centre"),
					subtitle: i18n.T("Get help, contact us"),
					icon:     iconSettingsHelp,
				},
			},
		},
	}
}

func init() { registerBizTools() }

func registerBizTools() {
	registerSidebarTab(SidebarTabSpec{
		ID:    bizToolsTabID,
		Label: "Tools",
		Order: 50,
		New:   newBizToolsTab,
	})
}

type bizToolsTab struct {
	h        *Host
	root     *gtk.Box
	rows     map[string]*gtk.Button
	selected string
}

func newBizToolsTab(h *Host) SidebarTab {
	t := &bizToolsTab{
		h:    h,
		rows: map[string]*gtk.Button{},
	}
	t.build()
	return t
}

func (t *bizToolsTab) build() {
	t.root = gtk.NewBox(gtk.OrientationVertical, 0)
	t.root.AddCSSClass("biz-tools-tab")

	header := gtk.NewBox(gtk.OrientationHorizontal, 8)
	header.AddCSSClass("biz-tools-header")
	title := gtk.NewLabel(i18n.T("Tools"))
	title.AddCSSClass("biz-tools-title")
	title.SetXAlign(0)
	title.SetHExpand(true)
	header.Append(title)
	t.root.Append(header)

	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)

	body := gtk.NewBox(gtk.OrientationVertical, 0)
	body.AddCSSClass("biz-tools-drawer")

	sections := bizToolSections()
	for i, sec := range sections {
		if i > 0 {
			sep := gtk.NewSeparator(gtk.OrientationHorizontal)
			sep.AddCSSClass("biz-tools-divider")
			body.Append(sep)
		}
		secBox := gtk.NewBox(gtk.OrientationVertical, 2)
		secBox.AddCSSClass("biz-tools-section")
		if sec.heading != "" {
			hLbl := gtk.NewLabel(sec.heading)
			hLbl.AddCSSClass("biz-tools-section-heading")
			hLbl.SetXAlign(0)
			secBox.Append(hLbl)
		}
		for _, item := range sec.items {
			it := item
			btn := t.newToolRow(it)
			t.rows[it.id] = btn
			secBox.Append(btn)
		}
		body.Append(secBox)
	}

	scroll.SetChild(body)
	t.root.Append(scroll)
}

func (t *bizToolsTab) newToolRow(it bizToolEntry) *gtk.Button {
	row := gtk.NewBox(gtk.OrientationHorizontal, 14)
	row.AddCSSClass("biz-tools-row-inner")

	iconWrap := newBizIconBox("biz-tools-row-icon", it.icon, 22, "")
	row.Append(iconWrap)

	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)

	title := gtk.NewLabel(it.title)
	title.AddCSSClass("biz-tools-row-title")
	title.SetXAlign(0)
	title.SetEllipsize(pango.EllipsizeEnd)
	text.Append(title)

	sub := gtk.NewLabel(it.subtitle)
	sub.AddCSSClass("biz-tools-row-subtitle")
	sub.SetXAlign(0)
	sub.SetEllipsize(pango.EllipsizeEnd)
	text.Append(sub)

	row.Append(text)

	btn := gtk.NewButton()
	btn.AddCSSClass("biz-tools-row")
	btn.SetName(it.id)
	btn.SetChild(row)
	btn.SetCursorFromName("pointer")
	setAccessibleLabel(btn, it.title)
	btn.ConnectClicked(func() {
		t.selectItem(it)
	})
	return btn
}

func (t *bizToolsTab) selectItem(it bizToolEntry) {
	t.highlight(it.id)
	if it.pageID == "" {
		openSettings(t.h).editProfile()
		return
	}
	showBizPage(t.h, it.pageID)
}

// newBizIconBox returns a fixed-size box with its icon dead-centered without
// propagating hexpand/vexpand to parent rows or columns.
func newBizIconBox(boxClass string, icon iconDef, size int, iconClass string) *gtk.Box {
	wrap := gtk.NewBox(gtk.OrientationHorizontal, 0)
	wrap.AddCSSClass(boxClass)
	wrap.SetHAlign(gtk.AlignCenter)
	wrap.SetVAlign(gtk.AlignCenter)
	wrap.SetHExpand(false)
	wrap.SetVExpand(false)
	cb := gtk.NewCenterBox()
	cb.SetHExpand(true)
	cb.SetVExpand(true)
	ic := newIcon(icon, size, iconClass)
	ic.SetHAlign(gtk.AlignCenter)
	ic.SetVAlign(gtk.AlignCenter)
	cb.SetCenterWidget(ic)
	wrap.Append(cb)
	return wrap
}

func (t *bizToolsTab) highlight(id string) {
	t.selected = id
	for k, btn := range t.rows {
		setClass(&btn.Widget, "selected", k == id && id != "")
	}
}

func (t *bizToolsTab) Root() gtk.Widgetter { return t.root }

func (t *bizToolsTab) Shown() {
	if s := t.h.sidebar; s != nil {
		s.header.SetVisible(false)
		s.searchBar.SetVisible(false)
	}
	if _, ok := t.h.OpenChat(); !ok {
		t.h.ShowContent(ContentPage{ID: bizToolsTabID, Body: newBizToolsWelcome()})
	}
}

func (t *bizToolsTab) Hidden() {
	t.h.CloseContent(bizToolsTabID)
	if s := t.h.sidebar; s != nil {
		s.header.SetVisible(true)
		s.searchBar.SetVisible(true)
	}
}

// Filter ignores the search query: the Tools drawer lists a fixed set of
// entries, so there is nothing to narrow. (statusTab does the same.)
func (t *bizToolsTab) Filter(_ string) {}

// showBizPage displays the right-pane sub-page corresponding to pageID.
func showBizPage(h *Host, pageID string) {
	if h == nil {
		return
	}
	var body gtk.Widgetter
	switch pageID {
	case bizPageAgent:
		body = newBizAgentPage(h)
	case bizPageCatalogue:
		body = newBizCataloguePage(h)
	case bizPageAdvertise:
		body = newBizAdvertisePage(h)
	case bizPageBroadcasts:
		body = newBizBroadcastsPage(h)
	case bizPageQuickReplies:
		body = newBizQuickRepliesPage(h)
	case bizPageLists:
		body = newBizListsPage(h)
	case bizPageAudience:
		body = newBizAudiencePage(h)
	case bizPageHelp:
		body = newBizHelpPage(h)
	default:
		return
	}
	if body != nil {
		h.ShowContent(ContentPage{ID: bizToolsTabID, Body: body})
	}
}

func newBizToolsWelcome() gtk.Widgetter {
	outer := gtk.NewBox(gtk.OrientationVertical, 0)
	outer.AddCSSClass("biz-page")
	outer.AddCSSClass("welcome")
	outer.SetHExpand(true)
	outer.SetVExpand(true)
	outer.SetHAlign(gtk.AlignFill)
	outer.SetVAlign(gtk.AlignFill)

	center := gtk.NewBox(gtk.OrientationVertical, 12)
	center.SetHAlign(gtk.AlignCenter)
	center.SetVAlign(gtk.AlignCenter)
	center.SetVExpand(true)

	icon := newIcon(railTools, 72, "biz-welcome-icon")
	center.Append(icon)

	title := gtk.NewLabel(i18n.T("Business tools"))
	title.AddCSSClass("biz-welcome-title")
	center.Append(title)

	sub := gtk.NewLabel(i18n.T("Select a tool from the left to manage your business presence, broadcasts, ads and messaging."))
	sub.AddCSSClass("biz-welcome-text")
	sub.SetJustify(gtk.JustifyCenter)
	sub.SetWrap(true)
	sub.SetMaxWidthChars(44)
	center.Append(sub)

	outer.Append(center)
	return outer
}
