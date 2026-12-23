package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// SidePanel is a panel right of the chat view (React ChatInfo.tsx,
// PollVotesSidebar.tsx: "md:w-[400px]"; the header closes it with ×).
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
	root     *gtk.Box
	revealer *gtk.Revealer
	title    *gtk.Label
	scroll   *gtk.ScrolledWindow
	cur      *SidePanel
	area     *gtk.Box // the content area laying the panel out (sidepanel_layout.go)
	// A cover moved the focus from prevFocus (in the content) to
	// coverFocus (in the panel); both nil otherwise (sidepanel_layout.go).
	prevFocus, coverFocus gtk.Widgetter
	// refocus (nil = none) takes the keyboard focus when a panel beside
	// the content starts to close with the focus inside it (see
	// releaseBesideFocus). A covering panel needs none: the content takes
	// it back when it shows again (chatview_map.go).
	refocus func()
	closing *SidePanel
}

// iconSidePanelClose is the header's close mark (×, WhatsApp Web's panel
// close): a back arrow there read like the back arrow of a pushed
// sub-page (chat info members/gallery), which pops only that page.
var iconSidePanelClose = iconDef{24, "M19 6.41 17.59 5 12 10.59 6.41 5 5 6.41 10.59 12 5 17.59 6.41 19 12 13.41 17.59 19 19 17.59 13.41 12z"}

func newSidePanelHost() *sidePanelHost {
	p := &sidePanelHost{}
	back := gtk.NewButton()
	back.AddCSSClass("header-button")
	back.SetTooltipText(i18n.T("Close"))
	back.SetChild(newIcon(iconSidePanelClose, backIconSize, ""))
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
	p.revealer = gtk.NewRevealer()
	p.revealer.SetTransitionType(gtk.RevealerTransitionTypeSlideLeft)
	p.revealer.SetTransitionDuration(motionPage)
	p.revealer.SetChild(p.root)
	p.revealer.NotifyProperty("child-revealed", func() {
		if p.closing != nil && !p.revealer.ChildRevealed() {
			p.finishClose()
		}
	})
	p.root.AddController(newShortcuts("Escape", func() bool { return p.close("") }))
	return p
}

// open shows panel, closing the open one first (its OnClose runs; the
// focus is not handed to the chat: it stays in the panel area).
func (p *sidePanelHost) open(panel SidePanel) {
	p.finishClose()
	p.closeFor("", true)
	p.cur = &panel
	w := panel.Width
	if w <= 0 {
		w = sidePanelWidth
	}
	p.root.SetSizeRequest(w, -1)
	p.title.SetText(i18n.T(panel.Title)) // a msgid; names pass through
	p.scroll.SetChild(panel.Body)
	p.root.SetCanTarget(true)
	p.root.SetCanFocus(true)
	p.root.SetVisible(true)
	p.revealer.SetTransitionDuration(motionPage)
	p.revealer.SetRevealChild(true)
}

// close closes the open panel if its ID is id ("" = any); it reports
// whether one closed. OnClose runs once, after the panel is gone.
func (p *sidePanelHost) close(id string) bool { return p.closeFor(id, false) }

// closeFor is close; replace (another panel opens in its place) keeps
// the keyboard focus from moving to the chat.
func (p *sidePanelHost) closeFor(id string, replace bool) bool {
	if p.cur == nil || (id != "" && p.cur.ID != id) {
		return false
	}
	if !replace {
		p.releaseCoverFocus()
		p.releaseBesideFocus()
	}
	cur := p.cur
	p.cur = nil
	p.closing = cur
	if replace {
		p.finishClose()
		return true
	}
	// Sliding out: neither the pointer nor Tab reaches it any more.
	p.root.SetCanTarget(false)
	p.root.SetCanFocus(false)
	p.revealer.SetTransitionDuration(motionExit(motionPage))
	p.revealer.SetRevealChild(false)
	return true
}

func (p *sidePanelHost) finishClose() {
	cur := p.closing
	if cur == nil {
		return
	}
	// Cleared first: hiding an unmapped revealer (window hidden to the
	// tray, a panel not in a window) notifies child-revealed at once,
	// which re-enters here.
	p.closing = nil
	p.root.SetVisible(false)
	p.scroll.SetChild(nil)
	p.revealer.SetRevealChild(false)
	if cur.OnClose != nil {
		cur.OnClose()
	}
}

// releaseCoverFocus runs as a covering panel starts to close. The content
// shows again at once (sidepanel_layout.go: the panel slides out over
// it), while the panel is still on screen, so a focus the user moved into
// the panel would stay there: it is dropped, and the content takes it back
// as it maps (chatview_map.go). The focus the cover itself moved in is
// left: the content gives it back to where it was (uncoveredContent).
func (p *sidePanelHost) releaseCoverFocus() {
	if !p.overlaid() || !p.hasFocus() {
		return
	}
	win := windowOf(p.root)
	if p.coverFocus != nil && sameObject(win.Focus(), p.coverFocus) {
		return
	}
	win.SetFocus(nil)
}

// releaseBesideFocus runs as a panel beside the content starts to close
// with the keyboard focus inside it. The panel slides out for a while and
// its OnClose runs only then: keys must not reach it meanwhile, nor the
// focus stay on its widgets once hidden. The focus leaves it at once and
// refocus (when set) gives it to the content.
func (p *sidePanelHost) releaseBesideFocus() {
	if p.overlaid() || !p.hasFocus() {
		return
	}
	windowOf(p.root).SetFocus(nil)
	if p.refocus != nil {
		p.refocus()
	}
}

func (p *sidePanelHost) closeNow() {
	p.finishClose()
	p.closeFor("", true)
}

// hasFocus reports whether the window's keyboard focus is in the panel.
func (p *sidePanelHost) hasFocus() bool {
	win := windowOf(p.root)
	if win == nil {
		return false
	}
	f := win.Focus()
	return f != nil && (sameObject(f, p.root) || gtk.BaseWidget(f).IsAncestor(p.root))
}

// id is the open panel's ID ("" = none).
func (p *sidePanelHost) id() string {
	if p == nil || p.cur == nil {
		return ""
	}
	return p.cur.ID
}
