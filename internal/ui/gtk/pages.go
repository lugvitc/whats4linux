package gtkui

import (
	"fmt"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Full pages cover the whole window (React SettingsScreen.tsx, the status
// story viewer, the lightbox); content pages replace the chat/welcome
// pane (React Communities.tsx CommunityHome) until a chat opens.

// FullPage is a window-sized page above the main page. Body paints its
// own background: the page layer is clear, so a page slides in over the
// window (and the lightbox and dialogs let the window show through).
type FullPage struct {
	ID      string
	Body    gtk.Widgetter
	OnClose func() // Escape closes the top page unless the page consumed it
	// OnRemoved (optional) runs once the closed page's Body has left the
	// layer: after it has slid or faded out, at once when nothing animates
	// (animations off, the layer unmapped). Clear what the page shows here
	// rather than in OnClose, or the page blanks while it fades; release
	// players, downloads and timers in OnClose. It does not run when the
	// Body is shown again before it left.
	OnRemoved func()
	// Fade crossfades the page in and out instead of sliding it: for
	// overlays (dialogs, the media and status viewers) rather than pages
	// one navigates to.
	Fade bool
}

// ContentPage replaces the chat/welcome pane.
type ContentPage struct {
	ID      string
	Body    gtk.Widgetter
	OnClose func() // runs when a chat opens, another content page is shown, or logout
}

// pageHost stacks full pages above the main page. A page slides in from
// the right over what is below (the page under it, or the window: the
// layer's bottom page is an empty, clear base) and slides back out to the
// right; an overlay page (FullPage.Fade) crossfades instead. The layer hides
// once the last page has slid out. Main-thread only.
type pageHost struct {
	layer   *gtk.Stack
	pages   []shownPage // bottom to top
	leavers *stackLeavers
	seq     int
	blocked []*gtk.Widget // the layer's siblings, unfocusable while a page is shown (pages_focus.go)
	// refocus (nil = none) takes the keyboard focus when the last page
	// closed and the widget that had it before the page is gone.
	refocus func()
}

type shownPage struct {
	page FullPage
	name string
	prev *lastFocus // had the focus when the page opened (nil = nothing)
}

// pageBase is the layer's clear bottom page.
const pageBase = "base"

func newPageHost() *pageHost {
	h := &pageHost{layer: gtk.NewStack()}
	h.layer.AddCSSClass("full-page-layer")
	h.layer.SetHExpand(true)
	h.layer.SetVExpand(true)
	h.layer.AddNamed(gtk.NewBox(gtk.OrientationVertical, 0), pageBase)
	h.layer.SetVisibleChildName(pageBase)
	h.layer.SetVisible(false)
	h.leavers = newStackLeavers(h.layer, h.settled)
	return h
}

// show pushes p (a page with the same ID is closed first).
func (h *pageHost) show(p FullPage) {
	h.close(p.ID)
	h.leavers.reclaim(p.Body)
	h.seq++
	name := fmt.Sprintf("page-%d", h.seq)
	h.layer.AddNamed(p.Body, name)
	h.pages = append(h.pages, shownPage{p, name, h.focusBefore()})
	h.trap()
	// Visible (and mapped) before the switch, or the stack does not animate.
	h.layer.SetCanTarget(true)
	h.layer.SetVisible(true)
	kind, ms := pageMotion(p.Fade, true)
	h.layer.SetTransitionType(kind)
	h.layer.SetTransitionDuration(ms)
	h.layer.SetVisibleChildName(name)
	h.leavers.check()
}

// close closes page id ("" = the top page); it reports whether one
// closed. Its OnClose runs once, at once; the top page's widget stays
// until it has slid out (stackLeavers), then OnRemoved runs.
func (h *pageHost) close(id string) bool {
	i := len(h.pages) - 1
	if id != "" {
		for i >= 0 && h.pages[i].page.ID != id {
			i--
		}
	}
	if i < 0 {
		return false
	}
	sp := h.pages[i]
	top := i == len(h.pages)-1
	h.pages = append(h.pages[:i:i], h.pages[i+1:]...)
	if top {
		h.uncover(sp.page.Fade)
	}
	if len(h.pages) == 0 {
		h.untrap() // before OnClose: it may give the focus back itself
	}
	if sp.page.OnClose != nil {
		sp.page.OnClose()
	}
	h.leavers.leaveThen(sp.page.Body, sp.page.OnRemoved)
	h.returnFocus(sp.page.Body, sp.prev)
	return true
}

// uncover slides (or fades) the closed top page out, showing the page
// below it or the clear base (clicks then pass through the layer to the
// window).
func (h *pageHost) uncover(fade bool) {
	below := pageBase
	if n := len(h.pages); n > 0 {
		below = h.pages[n-1].name
	} else {
		h.layer.SetCanTarget(false)
	}
	kind, ms := pageMotion(fade, false)
	h.layer.SetTransitionType(kind)
	h.layer.SetTransitionDuration(ms)
	h.layer.SetVisibleChildName(below)
}

// pageMotion is the transition of a full page opening (or closing): a
// page slides in from the right over what is below and back out; an
// overlay page crossfades, quicker.
func pageMotion(fade, opening bool) (gtk.StackTransitionType, uint) {
	switch {
	case fade && opening:
		return gtk.StackTransitionTypeCrossfade, motionBase
	case fade:
		return gtk.StackTransitionTypeCrossfade, motionExit(motionBase)
	case opening:
		return gtk.StackTransitionTypeOverLeft, motionPage
	default:
		return gtk.StackTransitionTypeUnderRight, motionExit(motionPage)
	}
}

// settled runs when no transition runs and the closed pages are gone:
// with no page left the layer hides.
func (h *pageHost) settled() {
	if len(h.pages) == 0 && h.layer.VisibleChildName() == pageBase {
		h.layer.SetVisible(false)
	}
}

// closeAll closes every page, top first (logout).
func (h *pageHost) closeAll() {
	for h.close("") {
	}
}

// top is the top page's ID ("" = none).
func (h *pageHost) top() string {
	if h == nil || len(h.pages) == 0 {
		return ""
	}
	return h.pages[len(h.pages)-1].page.ID
}

// stackLeavers removes pages that left a stack once its transition has
// ended: removed at once, a page would vanish instead of sliding out (the
// stack draws the old page during the transition). Main-thread only.
type stackLeavers struct {
	stack   *gtk.Stack
	widgets []leaver
	settled func() // after the leavers are removed (nil = nothing)
}

// leaver is a widget waiting to leave the stack.
type leaver struct {
	w       gtk.Widgetter
	removed func() // after w has left the stack (nil = nothing)
}

func newStackLeavers(stack *gtk.Stack, settled func()) *stackLeavers {
	l := &stackLeavers{stack: stack, settled: settled}
	stack.NotifyProperty("transition-running", l.check)
	return l
}

// leave queues w (a page no longer shown) for removal; pointer input
// passes through it meanwhile. Call it after switching the stack's page.
func (l *stackLeavers) leave(w gtk.Widgetter) { l.leaveThen(w, nil) }

// leaveThen is leave, running removed (when not nil) once w has left the
// stack; not when w is reclaimed first. Neither the pointer nor the
// keyboard focus reaches w while it slides out: Tab would walk into a
// page that is going away, and the focus would end on nothing with it.
func (l *stackLeavers) leaveThen(w gtk.Widgetter, removed func()) {
	gtk.BaseWidget(w).SetCanTarget(false)
	gtk.BaseWidget(w).SetCanFocus(false)
	l.widgets = append(l.widgets, leaver{w, removed})
	l.check()
}

// check removes the leavers unless a transition runs: with animations
// off or the stack unmapped, a switch has no transition and they go at
// once.
func (l *stackLeavers) check() {
	if l.stack.TransitionRunning() {
		return
	}
	ws := l.widgets
	l.widgets = nil
	for _, lv := range ws {
		l.remove(lv.w)
		if lv.removed != nil {
			safeCall("page removed", lv.removed)
		}
	}
	if l.settled != nil {
		l.settled()
	}
}

// reclaim removes w now if it is still sliding out (it is shown again):
// its removed callback is dropped, the widget being in use again.
func (l *stackLeavers) reclaim(w gtk.Widgetter) {
	for i, o := range l.widgets {
		if sameObject(o.w, w) {
			l.widgets = append(l.widgets[:i:i], l.widgets[i+1:]...)
			l.remove(w)
			return
		}
	}
}

func (l *stackLeavers) remove(w gtk.Widgetter) {
	base := gtk.BaseWidget(w)
	base.SetCanTarget(true)
	base.SetCanFocus(true)
	if p := base.Parent(); p != nil && sameObject(p, l.stack) {
		l.stack.Remove(w)
	}
}

// contentHost shows a content page in the content stack. Main-thread
// only.
type contentHost struct {
	stack *gtk.Stack
	cur   *ContentPage
	// fallback is the stack page shown when the content page closes.
	fallback func() string
}

const contentExt = "ext"

func (c *contentHost) show(p ContentPage) {
	c.close("")
	c.cur = &p
	c.stack.AddNamed(p.Body, contentExt)
	c.stack.SetVisibleChildName(contentExt)
}

// close removes the content page if its ID is id ("" = any); it reports
// whether one closed.
func (c *contentHost) close(id string) bool {
	if c.cur == nil || (id != "" && c.cur.ID != id) {
		return false
	}
	cur := c.cur
	c.cur = nil
	if c.stack.VisibleChildName() == contentExt && c.fallback != nil {
		c.stack.SetVisibleChildName(c.fallback())
	}
	c.stack.Remove(cur.Body)
	if cur.OnClose != nil {
		cur.OnClose()
	}
	return true
}
