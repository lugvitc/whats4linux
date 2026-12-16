package gtkui

import (
	"fmt"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Full pages cover the whole window (React SettingsScreen.tsx, the status
// story viewer, the lightbox); content pages replace the chat/welcome
// pane (React Communities.tsx CommunityHome) until a chat opens.

// FullPage is a window-sized page above the main page.
type FullPage struct {
	ID      string
	Body    gtk.Widgetter
	OnClose func() // Escape closes the top page unless the page consumed it
}

// ContentPage replaces the chat/welcome pane.
type ContentPage struct {
	ID      string
	Body    gtk.Widgetter
	OnClose func() // runs when a chat opens, another content page is shown, or logout
}

// pageHost stacks full pages above the main page. Main-thread only.
type pageHost struct {
	layer *gtk.Stack
	pages []shownPage // bottom to top
	seq   int
}

type shownPage struct {
	page FullPage
	name string
}

func newPageHost() *pageHost {
	h := &pageHost{layer: gtk.NewStack()}
	h.layer.AddCSSClass("full-page-layer")
	h.layer.SetHExpand(true)
	h.layer.SetVExpand(true)
	h.layer.SetVisible(false)
	repeatEntrance(h.layer)
	return h
}

// show pushes p (a page with the same ID is closed first).
func (h *pageHost) show(p FullPage) {
	h.close(p.ID)
	h.seq++
	name := fmt.Sprintf("page-%d", h.seq)
	h.layer.AddNamed(p.Body, name)
	h.layer.SetTransitionType(gtk.StackTransitionTypeSlideLeft)
	h.layer.SetTransitionDuration(180)
	h.layer.SetVisibleChildName(name)
	h.pages = append(h.pages, shownPage{p, name})
	h.layer.SetVisible(true)
}

// close removes page id ("" = the top page); it reports whether one
// closed. Its OnClose runs once, after it is gone.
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
	h.pages = append(h.pages[:i:i], h.pages[i+1:]...)
	h.layer.Remove(sp.page.Body)
	if n := len(h.pages); n > 0 {
		h.layer.SetTransitionType(gtk.StackTransitionTypeSlideRight)
		h.layer.SetVisibleChildName(h.pages[n-1].name)
	} else {
		h.layer.SetVisible(false)
	}
	if sp.page.OnClose != nil {
		sp.page.OnClose()
	}
	return true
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
