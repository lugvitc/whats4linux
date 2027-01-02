package gtkui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The chat info panel is a stack of pages: the info page, and sub-pages
// (all members, the gallery, the disappearing-messages choice) pushed on
// top with an in-body back row. Sections of the info page come from
// built-ins and from registerInfoSection (M5 U2 registers the gallery).

// infoNav pushes and pops sub-pages of the info panel. Main thread only.
type infoNav interface {
	Push(title string, body gtk.Widgetter, onPop func()) // sub-page with an in-body back row
	Pop()
}

// infoSection is one block of the info page.
type infoSection interface {
	Root() gtk.Widgetter
	Refresh() // group/contact info reloaded
	Close()   // panel closed: cancel work, drop references
}

// infoSectionSpec registers a section of the info page. A spec whose ID
// is a built-in's replaces it (U2's "media" replaces the "No media
// available" placeholder). New may return nil: no section for this chat.
type infoSectionSpec struct {
	ID    string
	Order int // built-ins: profile 0, about/description 10, media slot 20, mute 30, members 40, actions 50
	New   func(h *Host, chat model.Chat, nav infoNav) infoSection
}

// Built-in section IDs and orders.
const (
	infoSecProfile = "profile"
	infoSecAbout   = "about"
	infoSecMedia   = "media"
	infoSecMute    = "mute"
	infoSecMembers = "members"
	infoSecActions = "actions"
)

// infoSections holds the registered sections, in (Order, ID) order.
var infoSections []infoSectionSpec

// registerInfoSection adds a section to the chat info page. Init only:
// it panics after the UI started (the extension registry froze), and on
// an empty ID, a duplicate ID or a nil New.
func registerInfoSection(s infoSectionSpec) {
	if extensionsFrozen() {
		panic(fmt.Sprintf("gtkui: info section %q registered after the UI started", s.ID))
	}
	if strings.TrimSpace(s.ID) == "" {
		panic("gtkui: info section with an empty ID")
	}
	if s.New == nil {
		panic(fmt.Sprintf("gtkui: info section %q has a nil New", s.ID))
	}
	if slices.ContainsFunc(infoSections, func(o infoSectionSpec) bool { return o.ID == s.ID }) {
		panic(fmt.Sprintf("gtkui: duplicate info section %q", s.ID))
	}
	infoSections = insertOrdered(infoSections, s, infoSectionKey)
}

func infoSectionKey(s infoSectionSpec) (int, string) { return s.Order, s.ID }

// mergeInfoSections returns builtins and registered merged in (Order, ID)
// order; a registered spec with a built-in's ID replaces the built-in.
func mergeInfoSections(builtins, registered []infoSectionSpec) []infoSectionSpec {
	var out []infoSectionSpec
	for _, b := range builtins {
		if !slices.ContainsFunc(registered, func(r infoSectionSpec) bool { return r.ID == b.ID }) {
			out = insertOrdered(out, b, infoSectionKey)
		}
	}
	for _, r := range registered {
		out = insertOrdered(out, r, infoSectionKey)
	}
	return out
}

// infoNavStack implements infoNav with a gtk.Stack. Escape pops a
// sub-page (the side panel closes only from the info page).
type infoNavStack struct {
	stack   *gtk.Stack
	pages   []infoNavPage // [0] is the info page
	leavers *stackLeavers // popped pages sliding out
	seq     int
	title   []string // titles of the pushed pages (tests, screenshots)
}

type infoNavPage struct {
	name   string
	widget gtk.Widgetter
	onPop  func()
}

func newInfoNavStack(root gtk.Widgetter) *infoNavStack {
	n := &infoNavStack{stack: gtk.NewStack()}
	n.stack.AddCSSClass("info-nav")
	n.stack.SetVExpand(true)
	n.stack.SetHExpand(true)
	n.stack.AddNamed(root, "info")
	n.leavers = newStackLeavers(n.stack, nil)
	n.pages = []infoNavPage{{name: "info", widget: root}}
	n.stack.AddController(newShortcuts("Escape", func() bool {
		if len(n.pages) < 2 {
			return false
		}
		n.Pop()
		return true
	}))
	return n
}

// Push shows body under a back row titled title; onPop (optional) runs
// once when the page is popped or the panel closes.
func (n *infoNavStack) Push(title string, body gtk.Widgetter, onPop func()) {
	if n == nil || body == nil {
		return
	}
	back := gtk.NewButton()
	back.AddCSSClass("info-nav-back")
	back.SetTooltipText(i18n.T("Back"))
	setAccessibleLabel(back, i18n.T("Back"))
	back.SetChild(newIcon(iconGoBack, backIconSize, ""))
	back.ConnectClicked(n.Pop)

	label := gtk.NewLabel(title)
	label.AddCSSClass("info-nav-title")
	label.SetXAlign(0)
	label.SetHExpand(true)
	label.SetEllipsize(pango.EllipsizeEnd)

	row := gtk.NewBox(gtk.OrientationHorizontal, 12)
	row.AddCSSClass("info-nav-row")
	row.Append(back)
	row.Append(label)

	page := gtk.NewBox(gtk.OrientationVertical, 0)
	page.AddCSSClass("info-subpage")
	page.AddCSSClass(drawerPageClass) // slides over the page below
	page.Append(row)
	gtk.BaseWidget(body).SetVExpand(true)
	page.Append(body)

	n.seq++
	name := fmt.Sprintf("sub-%d", n.seq)
	n.stack.AddNamed(page, name)
	// The sub-page slides in from the right over the page below, which
	// stays put; a pop slides it back out (as full pages, pages.go).
	n.stack.SetTransitionType(gtk.StackTransitionTypeOverLeft)
	n.stack.SetTransitionDuration(motionPage)
	n.stack.SetVisibleChildName(name)
	n.pages = append(n.pages, infoNavPage{name: name, widget: page, onPop: onPop})
	n.title = append(n.title, title)
	back.GrabFocus()
}

// Pop removes the top sub-page (never the info page).
func (n *infoNavStack) Pop() {
	if n == nil || len(n.pages) < 2 {
		return
	}
	top := n.pages[len(n.pages)-1]
	n.pages = n.pages[:len(n.pages)-1]
	n.title = n.title[:len(n.title)-1]
	n.stack.SetTransitionType(gtk.StackTransitionTypeUnderRight)
	n.stack.SetTransitionDuration(motionExit(motionPage))
	n.stack.SetVisibleChildName(n.pages[len(n.pages)-1].name)
	n.leavers.leave(top.widget) // removed once it has slid out
	if top.onPop != nil {
		safeCall("info page pop", top.onPop)
	}
}

// depth is the number of pushed sub-pages.
func (n *infoNavStack) depth() int { return len(n.pages) - 1 }

// popAll pops every sub-page, top first (panel closed).
func (n *infoNavStack) popAll() {
	for n.depth() > 0 {
		n.Pop()
	}
}
