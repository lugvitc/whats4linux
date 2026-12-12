package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// SidePanel is a panel right of the chat view (React ChatInfo.tsx,
// PollVotesSidebar.tsx: "md:w-[400px]" with a back-arrow header).
type SidePanel struct {
	ID, Title string
	Body      gtk.Widgetter
	Width     int    // 0 = 400 px (React ChatInfo/PollVotesSidebar md:w-[400px])
	OnClose   func() // runs once: close button, Escape, replaced, chat switched, logout
}

// sidePanelWidth is the default panel width.
const sidePanelWidth = 400

// sidePanelHost renders the open side panel. Main-thread only.
type sidePanelHost struct {
	root   *gtk.Box
	title  *gtk.Label
	scroll *gtk.ScrolledWindow
	cur    *SidePanel
}

func newSidePanelHost() *sidePanelHost {
	p := &sidePanelHost{}
	back := gtk.NewButton()
	back.AddCSSClass("side-panel-close")
	back.SetTooltipText(i18n.T("Close"))
	back.SetChild(newIcon(iconGoBack, backIconSize, ""))
	back.ConnectClicked(func() { p.close("") })

	p.title = gtk.NewLabel("")
	p.title.AddCSSClass("side-panel-title")
	p.title.SetXAlign(0)
	p.title.SetHExpand(true)
	p.title.SetEllipsize(pango.EllipsizeEnd)

	header := gtk.NewBox(gtk.OrientationHorizontal, 16)
	header.AddCSSClass("side-panel-header")
	header.Append(back)
	header.Append(p.title)

	p.scroll = gtk.NewScrolledWindow()
	p.scroll.AddCSSClass("side-panel-body")
	p.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	p.scroll.SetVExpand(true)

	p.root = gtk.NewBox(gtk.OrientationVertical, 0)
	p.root.AddCSSClass("side-panel")
	p.root.Append(header)
	p.root.Append(p.scroll)
	p.root.SetVisible(false)
	p.root.AddController(newShortcuts("Escape", func() bool { return p.close("") }))
	return p
}

// open shows panel, closing the open one first (its OnClose runs).
func (p *sidePanelHost) open(panel SidePanel) {
	p.close("")
	p.cur = &panel
	w := panel.Width
	if w <= 0 {
		w = sidePanelWidth
	}
	p.root.SetSizeRequest(w, -1)
	p.title.SetText(i18n.T(panel.Title)) // a msgid; names pass through
	p.scroll.SetChild(panel.Body)
	p.root.SetVisible(true)
}

// close closes the open panel if its ID is id ("" = any); it reports
// whether one closed. OnClose runs once, after the panel is gone.
func (p *sidePanelHost) close(id string) bool {
	if p.cur == nil || (id != "" && p.cur.ID != id) {
		return false
	}
	cur := p.cur
	p.cur = nil
	p.root.SetVisible(false)
	p.scroll.SetChild(nil)
	if cur.OnClose != nil {
		cur.OnClose()
	}
	return true
}

// id is the open panel's ID ("" = none).
func (p *sidePanelHost) id() string {
	if p == nil || p.cur == nil {
		return ""
	}
	return p.cur.ID
}
