package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// Profile and Privacy use the navigation column. Reuse the current body
// and scroller handles for search, keyboard navigation and nested pages.
type accountDrawer struct {
	stack              *gtk.Stack
	mainBody, body     *gtk.Box
	mainScroll, scroll *gtk.ScrolledWindow
	title              *gtk.Label
	back               *gtk.Button
	active             bool
}

func (p *settingsPage) accountColumn(navigation gtk.Widgetter) gtk.Widgetter {
	d := &accountDrawer{stack: gtk.NewStack(), body: gtk.NewBox(gtk.OrientationVertical, 0)}
	p.drawer = d
	d.stack.AddNamed(navigation, "settings")
	col := gtk.NewBox(gtk.OrientationVertical, 0)
	col.SetSizeRequest(settingsColumnMin, -1)
	col.AddCSSClass("settings-sidebar")
	col.AddCSSClass("account-drawer")
	head := gtk.NewBox(gtk.OrientationHorizontal, 8)
	head.AddCSSClass("account-head")
	d.back = callsButton(iconGoBack, i18n.T("Back"), "header-button", p.accountBack)
	head.Append(d.back)
	d.title = gtk.NewLabel("")
	d.title.SetXAlign(0)
	d.title.SetEllipsize(pango.EllipsizeEnd)
	head.Append(d.title)
	col.Append(head)
	d.scroll = gtk.NewScrolledWindow()
	d.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	d.scroll.SetVExpand(true)
	d.body.AddCSSClass("account-body")
	d.scroll.SetChild(d.body)
	col.Append(d.scroll)
	d.stack.AddNamed(col, "account")
	d.stack.SetVisibleChildName("settings")
	return d.stack
}

func (p *settingsPage) setDrawer(on bool) {
	d := p.drawer
	if d == nil || d.active == on {
		return
	}
	p.endReveal()
	for w := p.body.FirstChild(); w != nil; w = p.body.FirstChild() {
		p.body.Remove(w)
	}
	d.active = on
	if !on {
		p.body, p.scroll = d.mainBody, d.mainScroll
		d.stack.SetVisibleChildName("settings")
		p.content.SetVisibleChildName("empty")
		return
	}
	p.body, p.scroll = d.body, d.scroll
	d.stack.SetVisibleChildName("account")
	if p.content.ChildByName("account") == nil {
		p.content.AddNamed(p.accountWelcome(), "account")
	}
	p.content.SetVisibleChildName("account")
	d.back.GrabFocus()
}

func (p *settingsPage) accountBack() {
	if p.closed || p.Pop() {
		return
	}
	p.runLeave()
	p.shown = nil
	p.selected = ""
	p.setDrawer(false)
	p.list.UnselectAll()
	p.search.GrabFocus()
}

func (p *settingsPage) accountWelcome() gtk.Widgetter {
	body := gtk.NewBox(gtk.OrientationVertical, 12)
	body.AddCSSClass("account-welcome")
	body.SetHAlign(gtk.AlignCenter)
	body.SetVAlign(gtk.AlignCenter)
	body.Append(callsIllustration())
	title := callsLabel(i18n.T("Voice and video calling"), "settings-empty-title")
	title.SetJustify(gtk.JustifyCenter)
	title.SetXAlign(.5)
	body.Append(title)
	help := callsLabel(i18n.T("Make and receive calls from your desktop."), "settings-row-desc")
	help.SetXAlign(.5)
	help.SetMaxWidthChars(30)
	help.SetJustify(gtk.JustifyCenter)
	body.Append(help)
	if p.h.sidebar != nil && callService(p.h) != nil {
		b := tabButton(i18n.T("Go to Calls"), func() { p.close(); p.h.sidebar.ShowTab(callsTabID) })
		b.SetHAlign(gtk.AlignCenter)
		body.Append(b)
	}
	return body
}

func accountTitle(text string) *gtk.Label {
	l := callsLabel(text, "account-caption")
	l.SetMarginTop(18)
	return l
}

func accountRow(title, desc string, run func()) (*gtk.Button, *gtk.Label) {
	row := gtk.NewBox(gtk.OrientationHorizontal, 8)
	col := gtk.NewBox(gtk.OrientationVertical, 3)
	col.SetHExpand(true)
	col.Append(callsLabel(title, "account-label"))
	sub := callsLabel(desc, "settings-row-desc")
	sub.SetVisible(desc != "")
	col.Append(sub)
	row.Append(col)
	b := gtk.NewButton()
	b.AddCSSClass("account-link")
	b.SetChild(row)
	if run != nil {
		row.Append(newIcon(iconLightboxNext, 16, "settings-link-icon"))
		b.SetCursorFromName("pointer")
		b.ConnectClicked(run)
	}
	return b, sub
}
