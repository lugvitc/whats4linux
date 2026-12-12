package gtkui

import (
	"context"
	"errors"
	"image"
	"log"
	"slices"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The gallery page pushed on the info panel: Media | Links | Docs pill
// tabs, each with its own pager and month-sectioned list (media in a
// 3-column square grid), loaded on first show and paged on scroll.

// galleryScrollThreshold loads the next page past 80 % of the content.
const galleryScrollThreshold = 0.8

// galleryKinds are the tabs in order.
var galleryKinds = []model.GalleryKind{model.GalleryMedia, model.GalleryLinks, model.GalleryDocs}

// galleryTabLabel names a tab.
func galleryTabLabel(k model.GalleryKind) string {
	switch k {
	case model.GalleryLinks:
		return i18n.T("Links")
	case model.GalleryDocs:
		return i18n.T("Docs")
	}
	return i18n.T("Media")
}

// galleryTabID is the stack page name of a tab (not translated).
func galleryTabID(k model.GalleryKind) string {
	switch k {
	case model.GalleryLinks:
		return "links"
	case model.GalleryDocs:
		return "docs"
	}
	return "media"
}

// galleryEmptyText is a tab's empty state.
func galleryEmptyText(k model.GalleryKind) string {
	switch k {
	case model.GalleryLinks:
		return i18n.T("No links")
	case model.GalleryDocs:
		return i18n.T("No documents")
	}
	return i18n.T("No media")
}

// galleryOpenURI opens an http(s) link (tests replace it).
var galleryOpenURI = openLink

// galleryLaunchFile opens a downloaded file with the desktop's default
// application (GtkFileLauncher, GTK 4.10; tests replace it).
var galleryLaunchFile = func(win *gtk.Window, path string) {
	l := gtk.NewFileLauncher(gio.NewFileForPath(path))
	l.Launch(context.Background(), win, func(res gio.AsyncResulter) {
		if err := l.LaunchFinish(res); err != nil {
			log.Printf("open document: %v", err)
		}
	})
}

// galleryPage is one open gallery page. Main thread only.
type galleryPage struct {
	h    *Host
	chat model.Chat
	gal  model.MediaGallery
	ms   model.MediaService // nil: no downloads, ThumbPath thumbnails only

	ctx    context.Context // cancelled on close
	cancel context.CancelFunc
	queue  *thumbQueue
	closed bool

	root    *gtk.Box
	tabs    map[model.GalleryKind]*gtk.ToggleButton
	stack   *gtk.Stack
	views   map[model.GalleryKind]*galleryTabView
	current model.GalleryKind
}

// newGalleryPage builds the page showing tab start; nil when the backend
// cannot page a gallery. It joins the Host's gallery hub until close.
func newGalleryPage(h *Host, chat model.Chat, start model.GalleryKind) *galleryPage {
	if h == nil {
		return nil
	}
	gal, ok := h.Backend().(model.MediaGallery)
	if !ok {
		return nil
	}
	if !slices.Contains(galleryKinds, start) {
		start = model.GalleryMedia
	}
	p := &galleryPage{h: h, chat: chat, gal: gal, tabs: map[model.GalleryKind]*gtk.ToggleButton{},
		views: map[model.GalleryKind]*galleryTabView{}}
	p.ms, _ = h.Backend().(model.MediaService)
	p.ctx, p.cancel = context.WithCancel(ctxOf(h.c))
	p.queue = newThumbQueue(p.ctx, h.c.Post, maxThumbWorkers)

	bar := gtk.NewBox(gtk.OrientationHorizontal, 8)
	bar.AddCSSClass("gallery-tabs")
	p.stack = gtk.NewStack()
	p.stack.SetVExpand(true)
	p.stack.SetTransitionType(gtk.StackTransitionTypeNone)
	var first *gtk.ToggleButton
	for _, k := range galleryKinds {
		b := gtk.NewToggleButtonWithLabel(galleryTabLabel(k))
		b.AddCSSClass("gallery-tab")
		if first == nil {
			first = b
		} else {
			b.SetGroup(first)
		}
		b.ConnectToggled(func() {
			if b.Active() {
				p.show(k)
			}
		})
		bar.Append(b)
		p.tabs[k] = b
		v := newGalleryTabView(p, k)
		p.views[k] = v
		p.stack.AddNamed(v.root, galleryTabID(k))
	}
	p.root = gtk.NewBox(gtk.OrientationVertical, 0)
	p.root.AddCSSClass("gallery-page")
	p.root.Append(bar)
	p.root.Append(p.stack)
	p.current = -1
	p.tabs[start].SetActive(true)
	if p.current != start { // SetActive on the already active first tab emits nothing
		p.show(start)
	}
	g := galleryHubOf(h)
	g.pages = append(g.pages, p)
	return p
}

// show switches to tab k, loading it on first show.
func (p *galleryPage) show(k model.GalleryKind) {
	if p.closed {
		return
	}
	p.current = k
	v := p.views[k]
	p.stack.SetVisibleChild(v.root)
	if !v.shown {
		v.shown = true
		v.load()
	}
}

// close cancels every load and thumbnail job and leaves the hub.
func (p *galleryPage) close() {
	if p == nil || p.closed {
		return
	}
	p.closed = true
	p.cancel()
	p.queue.close()
	for _, v := range p.views {
		v.spinner.Stop()
		v.moreSpinner.Stop()
	}
	g := galleryHubOf(p.h)
	g.pages = slices.DeleteFunc(g.pages, func(o *galleryPage) bool { return o == p })
	dropGalleryHub(p.h)
}

// newMessage adds a live message to the tabs it belongs to.
func (p *galleryPage) newMessage(m model.Message) {
	if p.closed {
		return
	}
	for _, k := range galleryKinds {
		if inGalleryKind(m, k) {
			p.views[k].prepend(m)
		}
	}
}

// remove drops revoked or removed messages from every tab.
func (p *galleryPage) remove(ids []string) {
	if p.closed {
		return
	}
	for _, k := range galleryKinds {
		p.views[k].remove(ids)
	}
}

// settled reports whether tab k finished its first load and its
// thumbnails (screenshots, tests).
func (p *galleryPage) settled(k model.GalleryKind) bool {
	v := p.views[k]
	return p.current == k && v.pager.started && !v.pager.loading &&
		p.queue.running == 0 && len(p.queue.pending) == 0
}

// now is the UI clock.
func (p *galleryPage) now() time.Time {
	if p.h.c != nil && p.h.c.Now != nil {
		return p.h.c.Now()
	}
	return time.Now()
}

// openDoc downloads (or reuses) a document off the main thread, then
// hands the file to the desktop.
func (p *galleryPage) openDoc(m model.Message) {
	if p.closed {
		return
	}
	ms := p.ms
	if ms == nil || p.h.c.Post == nil {
		p.h.Toast(i18n.T("Download not available"))
		return
	}
	ctx, id, post := p.ctx, p.chat.ID, p.h.c.Post
	go func() {
		md, err := ms.FetchMedia(ctx, id, m.ID)
		post(func() {
			if p.closed {
				return
			}
			switch {
			case errors.Is(err, model.ErrExpired):
				p.h.Toast(i18n.T("This document is no longer available"))
			case err != nil || md.LocalPath == "":
				if err != nil {
					log.Printf("gallery document %s: %v", m.ID, err)
				}
				p.h.Toast(i18n.T("Couldn't download the document"))
			default:
				galleryLaunchFile(p.h.Window(), md.LocalPath)
			}
		})
	}()
}

// --- one tab -----------------------------------------------------------

// galleryMonth is one month section of a tab.
type galleryMonth struct {
	label string
	root  *gtk.Box // header + container
	grid  *gtk.FlowBox
	list  *gtk.Box
	count int
}

func (mo *galleryMonth) add(w gtk.Widgetter, top bool) {
	switch {
	case mo.grid != nil && top:
		mo.grid.Insert(w, 0)
	case mo.grid != nil:
		mo.grid.Insert(w, -1)
	case top:
		mo.list.Prepend(w)
	default:
		mo.list.Append(w)
	}
	mo.count++
}

func (mo *galleryMonth) drop(w gtk.Widgetter) {
	if mo.grid != nil {
		mo.grid.Remove(w)
	} else {
		mo.list.Remove(w)
	}
	mo.count--
}

// galleryItem is the widget of one loaded message.
type galleryItem struct {
	root  gtk.Widgetter
	month *galleryMonth
	tile  *galleryTile // media
	row   *galleryRow  // links, docs
}

// galleryTabView is one tab: status (loading / empty / error / items),
// month sections and a footer for the next page.
type galleryTabView struct {
	p     *galleryPage
	kind  model.GalleryKind
	pager galleryPager
	shown bool

	root    *gtk.Stack
	spinner *gtk.Spinner
	scroll  *gtk.ScrolledWindow
	content *gtk.Box
	months  []*galleryMonth
	items   map[string]*galleryItem

	footer      *gtk.Box
	moreSpinner *gtk.Spinner
	moreError   *gtk.Box
}

func newGalleryTabView(p *galleryPage, k model.GalleryKind) *galleryTabView {
	v := &galleryTabView{p: p, kind: k, items: map[string]*galleryItem{}}
	v.spinner = gtk.NewSpinner()
	v.spinner.SetSizeRequest(32, 32)
	v.spinner.SetHAlign(gtk.AlignCenter)
	v.spinner.SetVAlign(gtk.AlignCenter)

	empty := gtk.NewLabel(galleryEmptyText(k))
	empty.AddCSSClass("info-muted")
	empty.AddCSSClass("gallery-empty")
	empty.SetVAlign(gtk.AlignCenter)

	errLabel := gtk.NewLabel(i18n.T("Couldn't load media"))
	errLabel.AddCSSClass("info-muted")
	retry := gtk.NewButtonWithLabel(i18n.T("Retry"))
	retry.AddCSSClass("gallery-retry")
	retry.SetHAlign(gtk.AlignCenter)
	retry.ConnectClicked(v.load)
	errBox := gtk.NewBox(gtk.OrientationVertical, 12)
	errBox.SetVAlign(gtk.AlignCenter)
	errBox.Append(errLabel)
	errBox.Append(retry)

	v.content = gtk.NewBox(gtk.OrientationVertical, 0)
	v.content.AddCSSClass("gallery-content")
	v.moreSpinner = gtk.NewSpinner()
	v.moreSpinner.SetSizeRequest(24, 24)
	v.moreSpinner.SetVisible(false)
	moreLabel := gtk.NewLabel(i18n.T("Couldn't load more"))
	moreLabel.AddCSSClass("info-muted")
	moreRetry := gtk.NewButtonWithLabel(i18n.T("Retry"))
	moreRetry.AddCSSClass("gallery-retry")
	moreRetry.ConnectClicked(v.load)
	v.moreError = gtk.NewBox(gtk.OrientationHorizontal, 8)
	v.moreError.SetHAlign(gtk.AlignCenter)
	v.moreError.Append(moreLabel)
	v.moreError.Append(moreRetry)
	v.moreError.SetVisible(false)
	v.footer = gtk.NewBox(gtk.OrientationVertical, 0)
	v.footer.AddCSSClass("gallery-footer")
	v.footer.Append(v.moreSpinner)
	v.footer.Append(v.moreError)
	body := gtk.NewBox(gtk.OrientationVertical, 0)
	body.Append(v.content)
	body.Append(v.footer)

	v.scroll = gtk.NewScrolledWindow()
	v.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	v.scroll.SetVExpand(true)
	v.scroll.SetChild(body)
	adj := v.scroll.VAdjustment()
	adj.ConnectValueChanged(v.maybeMore)
	adj.ConnectChanged(v.maybeMore)

	v.root = gtk.NewStack()
	v.root.SetTransitionType(gtk.StackTransitionTypeNone)
	v.root.AddNamed(v.spinner, "loading")
	v.root.AddNamed(empty, "empty")
	v.root.AddNamed(errBox, "error")
	v.root.AddNamed(v.scroll, "items")
	v.root.SetVisibleChildName("loading")
	return v
}

// status names the visible state (tests).
func (v *galleryTabView) status() string { return v.root.VisibleChildName() }

func (v *galleryTabView) setStatus(name string) {
	v.root.SetVisibleChildName(name)
	if name == "loading" {
		v.spinner.Start()
	} else {
		v.spinner.Stop()
	}
}

// maybeMore loads the next page once the view is scrolled past the
// threshold (or the content does not fill it).
func (v *galleryTabView) maybeMore() {
	if v.p.closed || !v.shown || !v.pager.started || v.pager.done || v.pager.loading || v.moreError.Visible() {
		return
	}
	adj := v.scroll.VAdjustment()
	upper, size := adj.Upper(), adj.PageSize()
	if upper <= 0 || size <= 0 {
		return
	}
	if adj.Value()+size >= galleryScrollThreshold*upper {
		v.load()
	}
}

// load requests the next page off the main thread.
func (v *galleryTabView) load() {
	p := v.p
	if p.closed || p.h.c.Post == nil {
		return
	}
	before, gen, ok := v.pager.next()
	if !ok {
		return
	}
	if v.pager.started {
		v.moreError.SetVisible(false)
		v.moreSpinner.SetVisible(true)
		v.moreSpinner.Start()
	} else {
		v.setStatus("loading")
	}
	gal, id, kind, post := p.gal, p.chat.ID, v.kind, p.h.c.Post
	ctx, cancel := context.WithTimeout(p.ctx, galleryLoadTimeout)
	go func() {
		defer cancel()
		msgs, err := gal.ChatGallery(ctx, id, kind, galleryPageSize, before)
		post(func() { v.loaded(gen, msgs, err) })
	}()
}

// loaded applies a finished page (main thread); stale pages are dropped.
func (v *galleryTabView) loaded(gen int, msgs []model.Message, err error) {
	if v.p.closed || gen != v.pager.gen || !v.pager.loading {
		return
	}
	v.moreSpinner.Stop()
	v.moreSpinner.SetVisible(false)
	if err != nil {
		v.pager.failed(gen)
		log.Printf("gallery %s tab %d: %v", v.p.chat.ID, v.kind, err)
		if v.pager.started {
			v.moreError.SetVisible(true)
		} else {
			v.setStatus("error")
		}
		return
	}
	for _, m := range v.pager.loaded(gen, msgs, galleryPageSize) {
		v.add(m, false)
	}
	v.syncStatus()
	v.maybeMore()
}

// syncStatus shows the items, or the empty text when there are none.
func (v *galleryTabView) syncStatus() {
	if !v.pager.started {
		return
	}
	if len(v.pager.items) == 0 && v.pager.done {
		v.setStatus("empty")
	} else {
		v.setStatus("items")
	}
}

// prepend shows a live message on top (only once the tab has loaded).
func (v *galleryTabView) prepend(m model.Message) {
	if v.pager.prepend(m) {
		v.add(m, true)
		v.syncStatus()
	}
}

// remove drops the widgets of ids (and months left empty).
func (v *galleryTabView) remove(ids []string) {
	if !v.pager.remove(ids) {
		return
	}
	for _, id := range ids {
		it := v.items[id]
		if it == nil {
			continue
		}
		delete(v.items, id)
		it.month.drop(it.root)
		if it.month.count == 0 {
			v.content.Remove(it.month.root)
			v.months = slices.DeleteFunc(v.months, func(mo *galleryMonth) bool { return mo == it.month })
		}
	}
	v.syncStatus()
}

// add builds m's widget in its month, at the bottom (paging) or the top
// (live messages).
func (v *galleryTabView) add(m model.Message, top bool) {
	if v.items[m.ID] != nil {
		return
	}
	it := v.newItem(m)
	if it == nil {
		return
	}
	label := galleryMonthLabel(m.At, v.p.now())
	var mo *galleryMonth
	switch {
	case top && len(v.months) > 0 && v.months[0].label == label:
		mo = v.months[0]
	case !top && len(v.months) > 0 && v.months[len(v.months)-1].label == label:
		mo = v.months[len(v.months)-1]
	default:
		mo = v.newMonth(label, top)
	}
	it.month = mo
	mo.add(it.root, top)
	v.items[m.ID] = it
}

func (v *galleryTabView) newMonth(label string, top bool) *galleryMonth {
	mo := &galleryMonth{label: label}
	head := gtk.NewLabel(label)
	head.AddCSSClass("gallery-month")
	head.SetXAlign(0)
	mo.root = gtk.NewBox(gtk.OrientationVertical, 0)
	mo.root.Append(head)
	if v.kind == model.GalleryMedia {
		mo.grid = gtk.NewFlowBox()
		mo.grid.AddCSSClass("gallery-grid")
		mo.grid.SetSelectionMode(gtk.SelectionNone)
		mo.grid.SetHomogeneous(true)
		mo.grid.SetMinChildrenPerLine(3)
		mo.grid.SetMaxChildrenPerLine(3)
		mo.grid.SetColumnSpacing(4)
		mo.grid.SetRowSpacing(4)
		mo.grid.SetHAlign(gtk.AlignStart)
		mo.root.Append(mo.grid)
	} else {
		mo.list = gtk.NewBox(gtk.OrientationVertical, 0)
		mo.list.AddCSSClass("gallery-list")
		mo.root.Append(mo.list)
	}
	if top {
		v.content.Prepend(mo.root)
		v.months = slices.Insert(v.months, 0, mo)
	} else {
		v.content.Append(mo.root)
		v.months = append(v.months, mo)
	}
	return mo
}

// newItem builds the tile or row of m and queues its thumbnail.
func (v *galleryTabView) newItem(m model.Message) *galleryItem {
	p := v.p
	chatID := p.chat.ID
	switch v.kind {
	case model.GalleryMedia:
		t := newGalleryTile(m, galleryTileSide, func() { galleryJump(p.h, chatID, m.ID) })
		queueThumb(p.queue, p.ms, chatID, m, galleryTileSide, func(img *image.RGBA) { t.setThumb(img) })
		return &galleryItem{root: t.root, tile: t}
	case model.GalleryLinks:
		link, host, ok := galleryLink(m)
		if !ok {
			return nil
		}
		r := newGalleryLinkRow(m, link, host, func() { galleryOpenURI(link) })
		if m.LinkPreview != nil && m.LinkPreview.ThumbPath != "" {
			queueThumb(p.queue, nil, chatID, m, galleryRowThumb, func(img *image.RGBA) { r.setThumb(img) })
		}
		return &galleryItem{root: r.root, row: r}
	}
	r := newGalleryDocRow(m, func() { p.openDoc(m) })
	return &galleryItem{root: r.root, row: r}
}
