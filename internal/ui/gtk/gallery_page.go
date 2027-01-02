package gtkui

import (
	"context"
	"errors"
	"log"
	"slices"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The gallery page pushed on the info panel: Media | Links | Docs pill
// tabs, each with its own pager and a virtualised GtkListView of month
// headers and rows (as many square tiles per media row as the width
// holds, galleryGridFit; one link or document per row), loaded on first
// show and paged on scroll. A media tile opens the media viewer
// (WhatsApp), which has "Go to message".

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

// galleryPage is one open gallery page. Main thread only.
type galleryPage struct {
	h    *Host
	chat model.Chat
	gal  model.MediaGallery

	ctx    context.Context // cancelled on close
	cancel context.CancelFunc
	closed bool

	docBusy    map[string]string // documents being fetched: progress text
	docCancels []func()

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
	p := &galleryPage{h: h, chat: chat, gal: gal, docBusy: map[string]string{},
		tabs: map[model.GalleryKind]*gtk.ToggleButton{}, views: map[model.GalleryKind]*galleryTabView{}}
	p.ctx, p.cancel = context.WithCancel(ctxOf(h.c))

	bar := gtk.NewBox(gtk.OrientationHorizontal, 8)
	bar.AddCSSClass("gallery-tabs")
	p.stack = gtk.NewStack()
	p.stack.SetVExpand(true)
	p.stack.SetTransitionType(gtk.StackTransitionTypeNone)
	var first *gtk.ToggleButton
	for _, k := range galleryKinds {
		b := gtk.NewToggleButtonWithLabel(galleryTabLabel(k))
		b.AddCSSClass("folder-chip")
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
	p.root.ConnectMap(func() {
		if v := p.views[p.current]; v != nil {
			v.relabel()
		}
	})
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
		return
	}
	v.relabel()
}

// close cancels every load, thumbnail and document fetch and leaves the
// hub.
func (p *galleryPage) close() {
	if p == nil || p.closed {
		return
	}
	p.closed = true
	p.cancel()
	for _, c := range p.docCancels {
		c()
	}
	p.docCancels = nil
	for _, v := range p.views {
		v.close()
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
		if inGalleryKind(m, k) && p.views[k].pager.insert(m) {
			p.views[k].relayout()
		}
	}
}

// update applies a changed message: it may join or leave a tab (a link
// added or removed by an edit) or show new data (a thumbnail).
func (p *galleryPage) update(m model.Message) {
	if p.closed {
		return
	}
	for _, k := range galleryKinds {
		v := p.views[k]
		in, shown := inGalleryKind(m, k), v.pager.has(m.ID)
		switch {
		case in && shown:
			v.pager.replace(m)
			v.rev[m.ID]++
		case in:
			if !v.pager.insert(m) {
				continue
			}
		case shown:
			v.pager.remove([]string{m.ID})
		default:
			continue
		}
		v.relayout()
	}
}

// mediaChanged applies a download state change of a shown message
// (EventMediaProgress): a new thumbnail rebinds it, a document download
// shows its progress.
func (p *galleryPage) mediaChanged(id string, md *model.Media) {
	if p.closed || md == nil {
		return
	}
	if _, busy := p.docBusy[id]; busy && md.State == model.MediaDownloading {
		text := i18n.T("Downloading…")
		if md.Progress > 0 {
			text = i18n.Tf("Downloading… %d%%", md.Progress)
		}
		p.docBusy[id] = text
		p.views[model.GalleryDocs].refreshBusy(id)
	}
	for _, k := range galleryKinds {
		v := p.views[k]
		i := slices.IndexFunc(v.pager.items, func(m model.Message) bool { return m.ID == id })
		if i < 0 {
			continue
		}
		old := v.pager.items[i]
		if !galleryMediaChanged(old.Media, md) {
			continue
		}
		old.Media = md
		p.update(old)
	}
}

// remove drops revoked or removed messages from every tab.
func (p *galleryPage) remove(ids []string) {
	if p.closed {
		return
	}
	for _, k := range galleryKinds {
		if p.views[k].pager.remove(ids) {
			p.views[k].relayout()
		}
	}
}

// settled reports whether tab k finished its first load and the shared
// loader has no thumbnail work left (screenshots, tests).
func (p *galleryPage) settled(k model.GalleryKind) bool {
	v := p.views[k]
	return p.current == k && v.pager.started && !v.pager.loading &&
		mediaLoaderFor(p.h).Idle() && mediaDownloadsFor(p.h).Settled() && v.tilesSettled()
}

// tilesSettled reports that no on-screen tile is still loading (its
// backend steps wait for timers the loader and downloads do not count).
func (v *galleryTabView) tilesSettled() bool {
	for _, c := range v.cells {
		for _, t := range c.tiles {
			if t.bound && t.root.Mapped() && t.state == galleryThumbLoading {
				return false
			}
		}
	}
	return true
}

// now is the UI clock.
func (p *galleryPage) now() time.Time {
	if p.h.c != nil && p.h.c.Now != nil {
		return p.h.c.Now()
	}
	return time.Now()
}

// openDoc fetches a document through the shared downloads (FetchMedia,
// so an evicted file is downloaded again) and hands it to the desktop.
// A second click while it downloads does nothing; the row shows a
// spinner and the progress.
func (p *galleryPage) openDoc(m model.Message) {
	if p.closed || m.ID == "" {
		return
	}
	if _, busy := p.docBusy[m.ID]; busy {
		return
	}
	d := mediaDownloadsFor(p.h)
	if !d.Available() {
		p.h.Toast(i18n.T("Download not available"))
		return
	}
	p.docBusy[m.ID] = ""
	p.views[model.GalleryDocs].refreshBusy(m.ID)
	p.docCancels = append(p.docCancels, d.Fetch(p.chat.ID, m.ID, func(md model.Media, err error) {
		delete(p.docBusy, m.ID)
		if p.closed {
			return
		}
		p.views[model.GalleryDocs].refreshBusy(m.ID)
		switch {
		case errors.Is(err, model.ErrExpired):
			p.h.Toast(i18n.T("This document is no longer available"))
		case err != nil || md.LocalPath == "":
			if err != nil {
				log.Printf("gallery document %s: %v", m.ID, err)
			}
			p.h.Toast(i18n.T("Couldn't download the document"))
		default:
			// Same rule as a document bubble: only an inert type is
			// launched; anything else is saved to Downloads (openguard.go).
			checkAndLaunch(p.h, p.chat, m, md, func(error) {})
		}
	}))
}

// --- one tab -----------------------------------------------------------

// galleryCell is one list item widget: a month header or a row (3 media
// tiles, or one link or document row).
type galleryCell struct {
	v      *galleryTabView
	root   *gtk.Box
	header *gtk.Label
	line   *gtk.Box
	tiles  []*galleryTile
	row    *galleryRow
}

// galleryTabView is one tab: status (loading / empty / error / items),
// the virtualised list and a footer for the next page.
type galleryTabView struct {
	p     *galleryPage
	kind  model.GalleryKind
	pager galleryPager
	shown bool

	root    *gtk.Stack
	spinner *gtk.Spinner
	scroll  *gtk.ScrolledWindow
	list    *gtk.ListView
	store   *gtk.StringList
	keys      []string                            // the store's keys
	byKey     map[string]galleryGridRow           // row of each key
	rev       map[string]int                      // in-place changes per message
	month     int                                 // galleryMonthKey of the layout
	monthSet  map[string]bool                     // month labels present in keys
	tailMonth string                              // last month header in keys
	layoutVer uint64                              // bumped on every layout update
	cells     map[uintptr]*galleryCell            // set-up list items
	created int                                 // cells built (tests: virtualisation)
	missing int                                 // binds without a row (tests)
	geom    func() (value, upper, size float64) // nil: the adjustment (tests replace it)
	rowFor  map[string]*galleryRow              // bound link/document rows by message ID

	footer      *gtk.Box
	moreSpinner *gtk.Spinner
	moreError   *gtk.Box

	// Media grid: tiles per row and their side (galleryGridFit of the
	// list's visible width: the horizontal adjustment's page, so a classic
	// scrollbar is accounted for); fitQueued: a refit is posted;
	// redecodeStop: the debounced re-decode after a resize.
	cols, side   int
	width        int
	fitQueued    bool
	redecodeStop func()
}

// galleryRedecodeDelay debounces re-decoding tiles at a new size while
// the panel is resized.
const galleryRedecodeDelay = 300 * time.Millisecond

// galleryCellPad is the horizontal margin of a list cell.
const galleryCellPad = 12

func newGalleryTabView(p *galleryPage, k model.GalleryKind) *galleryTabView {
	v := &galleryTabView{p: p, kind: k, byKey: map[string]galleryGridRow{}, rev: map[string]int{},
		cells: map[uintptr]*galleryCell{}, rowFor: map[string]*galleryRow{},
		cols: galleryGridColumns, side: galleryTileSide}
	if k == model.GalleryLinks {
		v.pager.accept = func(m model.Message) bool { return inGalleryKind(m, model.GalleryLinks) }
	}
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

	v.store = gtk.NewStringList(nil)
	factory := gtk.NewSignalListItemFactory()
	factory.ConnectSetup(v.setupCell)
	factory.ConnectBind(v.bindCell)
	factory.ConnectUnbind(v.unbindCell)
	factory.ConnectTeardown(func(obj *coreglib.Object) {
		if c := v.cells[obj.Native()]; c != nil {
			c.unbind()
		}
		delete(v.cells, obj.Native())
	})
	v.list = gtk.NewListView(gtk.NewNoSelection(v.store), &factory.ListItemFactory)
	v.list.AddCSSClass("gallery-list")
	v.scroll = gtk.NewScrolledWindow()
	v.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	if k == model.GalleryMedia {
		// The tiles are sized from the list's width (fit): they must not
		// set its minimum width too, or every fit widens the panel and
		// the next fit widens the tiles (a feedback loop).
		v.scroll.SetPolicy(gtk.PolicyExternal, gtk.PolicyAutomatic)
	}
	v.scroll.SetVExpand(true)
	v.scroll.SetChild(v.list)
	adj := v.scroll.VAdjustment()
	adj.ConnectValueChanged(v.maybeMore)
	adj.ConnectChanged(v.maybeMore) // after layout: the content may not fill the view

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
	items := gtk.NewBox(gtk.OrientationVertical, 0)
	if k == model.GalleryMedia {
		// The list's visible width (set on every allocation; excludes a
		// classic scrollbar) is the width the grid fits its columns to.
		hadj := v.scroll.HAdjustment()
		hadj.ConnectChanged(func() { v.resized(int(hadj.PageSize())) })
	}
	items.Append(v.scroll)
	items.Append(v.footer)

	v.root = gtk.NewStack()
	v.root.SetTransitionType(gtk.StackTransitionTypeNone)
	v.root.AddNamed(v.spinner, "loading")
	v.root.AddNamed(empty, "empty")
	v.root.AddNamed(errBox, "error")
	v.root.AddNamed(items, "items")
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

func (v *galleryTabView) close() {
	if v.redecodeStop != nil {
		v.redecodeStop()
		v.redecodeStop = nil
	}
	v.spinner.Stop()
	v.moreSpinner.Stop()
	for _, c := range v.cells {
		c.unbind()
	}
}

// maybeMore loads the next page once the view is scrolled past the
// threshold (or the content does not fill it).
func (v *galleryTabView) maybeMore() {
	if v.p.closed || !v.shown || !v.pager.started || v.pager.done || v.pager.loading || v.moreError.Visible() {
		return
	}
	value, upper, size := v.viewport()
	if upper <= 0 || size <= 0 {
		return // not laid out yet: the adjustment's "changed" calls back
	}
	if value+size >= galleryScrollThreshold*upper {
		v.load()
	}
}

// viewport is the list's scroll position, content height and view
// height (geom stands in for the layout in tests: the list view owns its
// adjustment and resets it while it has no allocation).
func (v *galleryTabView) viewport() (value, upper, size float64) {
	if v.geom != nil {
		return v.geom()
	}
	adj := v.scroll.VAdjustment()
	return adj.Value(), adj.Upper(), adj.PageSize()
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
	accept := v.pager.accept
	ver := v.layoutVer
	now := p.now()
	month := galleryMonthKey(now)
	per := 1
	if v.kind == model.GalleryMedia {
		per = v.cols
	}
	prevLen := len(v.keys)
	tailMonth := v.tailMonth
	var tailItems []model.Message
	var tailRev map[string]int
	if prevLen > 0 {
		if lastRow, ok := v.byKey[v.keys[prevLen-1]]; ok && len(lastRow.Items) > 0 && len(lastRow.Items) < per {
			tailItems = slices.Clone(lastRow.Items)
			for _, m := range tailItems {
				if n := v.rev[m.ID]; n > 0 {
					if tailRev == nil {
						tailRev = make(map[string]int, len(tailItems))
					}
					tailRev[m.ID] = n
				}
			}
		}
	}
	ctx, cancel := context.WithTimeout(p.ctx, galleryLoadTimeout)
	go func() {
		defer cancel()
		msgs, err := gal.ChatGallery(ctx, id, kind, galleryPageSize, before)
		var patch galleryPagePatch
		if err == nil {
			patch = galleryPreparePage(msgs, accept, now, per, prevLen, tailMonth, tailItems, tailRev)
		}
		post(func() { v.loaded(gen, msgs, patch, ver, month, err) })
	}()
}

// loaded applies a finished page (main thread); stale pages are dropped.
func (v *galleryTabView) loaded(gen int, msgs []model.Message, patch galleryPagePatch, ver uint64, month int, err error) {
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
	added := v.pager.loaded(gen, msgs, galleryPageSize)
	if v.canApplyPatch(patch, ver, month, len(added)) {
		v.applyPatch(patch, month)
	} else {
		v.relayout()
	}
	// The adjustment's "changed" signal pages on after layout; a page that
	// laid out nothing new (all rejected) needs this nudge.
	if post := v.p.h.c.Post; post != nil {
		post(v.maybeMore)
	}
}

// canApplyPatch reports whether patch can be spliced directly without
// rebuilding the whole layout.
func (v *galleryTabView) canApplyPatch(patch galleryPagePatch, ver uint64, month, addedCount int) bool {
	if !patch.ok || v.layoutVer != ver || galleryMonthKey(v.p.now()) != month || addedCount != patch.accepted ||
		len(v.keys) != patch.pos+patch.removed {
		return false
	}
	for _, l := range patch.newMonths {
		if v.monthSet[l] {
			return false
		}
	}
	return true
}

// applyPatch splices a precomputed page patch into the list model in
// O(len(patch.rows)) time (main thread).
func (v *galleryTabView) applyPatch(patch galleryPagePatch, month int) {
	v.layoutVer++
	v.month = month
	if len(patch.rows) > 0 {
		if patch.removed == 1 {
			delete(v.byKey, v.keys[patch.pos])
			v.keys = append(v.keys[:patch.pos], patch.keys...)
		} else {
			v.keys = append(v.keys, patch.keys...)
		}
		for i, r := range patch.rows {
			v.byKey[patch.keys[i]] = r
		}
		if v.monthSet == nil {
			v.monthSet = map[string]bool{}
		}
		for _, l := range patch.newMonths {
			v.monthSet[l] = true
		}
		v.tailMonth = patch.tailMonth
		v.store.Splice(uint(patch.pos), uint(patch.removed), patch.keys)
	}
	if len(v.pager.items) == 0 && v.pager.done {
		v.setStatus("empty")
	} else {
		v.setStatus("items")
	}
}

// relabel lays the list out again when the month changed since the last
// layout ("This month" moves on).
func (v *galleryTabView) relabel() {
	if v.pager.started && galleryMonthKey(v.p.now()) != v.month {
		v.relayout()
	}
}

// relayout rebuilds the rows from the pager and splices the changes into
// the list model.
func (v *galleryTabView) relayout() {
	// Bump before the started check: a fit() changing the columns before
	// the first page lands must invalidate a patch prepared with the
	// old perRow, even though there is nothing to rebuild yet.
	v.layoutVer++
	if !v.pager.started {
		return
	}
	now := v.p.now()
	v.month = galleryMonthKey(now)
	per := 1
	if v.kind == model.GalleryMedia {
		per = v.cols
	}
	rows := galleryRows(v.pager.items, now, per)
	keys := make([]string, len(rows))
	byKey := make(map[string]galleryGridRow, len(rows))
	monthSet := map[string]bool{}
	tailMonth := ""
	for i, r := range rows {
		keys[i] = r.key(v.rev)
		byKey[keys[i]] = r
		if r.Header != "" {
			monthSet[r.Header] = true
			tailMonth = r.Header
		}
	}
	sp := galleryDiff(v.keys, keys)
	v.keys, v.byKey = keys, byKey
	v.monthSet, v.tailMonth = monthSet, tailMonth
	if !sp.empty() {
		v.store.Splice(uint(sp.pos), uint(sp.removed), sp.added)
	}
	if len(v.pager.items) == 0 && v.pager.done {
		v.setStatus("empty")
	} else {
		v.setStatus("items")
	}
}

// refreshBusy updates the bound row of document id.
func (v *galleryTabView) refreshBusy(id string) {
	r := v.rowFor[id]
	if r == nil {
		return
	}
	text, busy := v.p.docBusy[id]
	r.setBusy(busy, text)
}

func (v *galleryTabView) setupCell(obj *coreglib.Object) {
	item := listItem(obj)
	if item == nil {
		return
	}
	item.SetActivatable(false)
	item.SetFocusable(false)
	c := &galleryCell{v: v}
	c.header = gtk.NewLabel("")
	c.header.AddCSSClass("gallery-month")
	c.header.SetXAlign(0)
	c.line = gtk.NewBox(gtk.OrientationHorizontal, galleryTileGap)
	c.line.AddCSSClass("gallery-line")
	c.line.SetMarginBottom(galleryTileGap) // rows have no padding (info-gallery.css)
	p := v.p
	if v.kind == model.GalleryMedia {
		c.ensureTiles(v.cols)
	} else {
		c.row = newGalleryRow(v.kind, func(r *galleryRow) {
			if r.kind == model.GalleryLinks {
				openChatLink(p.h, r.link, galleryOpenURI)
				return
			}
			p.openDoc(r.m)
		})
		c.row.root.SetHExpand(true)
		c.line.Append(c.row.root)
	}
	c.root = gtk.NewBox(gtk.OrientationVertical, 0)
	c.root.AddCSSClass("gallery-cell")
	c.root.SetMarginStart(galleryCellPad)
	c.root.SetMarginEnd(galleryCellPad)
	c.root.Append(c.header)
	c.root.Append(c.line)
	item.SetChild(c.root)
	v.cells[obj.Native()] = c
	v.created++
}

func (v *galleryTabView) bindCell(obj *coreglib.Object) {
	item := listItem(obj)
	c := v.cells[obj.Native()]
	if item == nil || c == nil {
		return
	}
	so := stringObject(item.Item())
	if so == nil {
		return
	}
	r, ok := v.byKey[so.String()]
	if !ok {
		// The model and the rows disagree (cannot happen while relayout
		// owns both): hide the cell instead of showing stale content.
		log.Printf("gallery %s tab %d: no row for list key %q", v.p.chat.ID, v.kind, so.String())
		c.unbindItems()
		c.root.SetVisible(false)
		v.missing++
		return
	}
	c.bind(r)
}

func (v *galleryTabView) unbindCell(obj *coreglib.Object) {
	if c := v.cells[obj.Native()]; c != nil {
		c.unbind()
	}
}

// bind shows row r.
func (c *galleryCell) bind(r galleryGridRow) {
	v := c.v
	h, chatID := v.p.h, v.p.chat.ID
	c.root.SetVisible(true)
	c.header.SetVisible(r.Header != "")
	c.line.SetVisible(r.Header == "")
	if r.Header != "" {
		c.header.SetText(r.Header)
		c.unbindItems()
		return
	}
	if v.kind == model.GalleryMedia {
		c.ensureTiles(len(r.Items))
	}
	for i, t := range c.tiles {
		if i < len(r.Items) {
			t.bind(h, chatID, r.Items[i])
		} else {
			t.unbind()
			t.root.SetVisible(false)
		}
	}
	if c.row != nil && len(r.Items) > 0 {
		m := r.Items[0]
		if c.row.bound && c.row.m.ID != m.ID && v.rowFor[c.row.m.ID] == c.row {
			delete(v.rowFor, c.row.m.ID)
		}
		c.row.bind(h, chatID, m)
		v.rowFor[m.ID] = c.row
		v.refreshBusy(m.ID)
	}
}

func (c *galleryCell) unbind() { c.unbindItems() }

// ensureTiles gives a media cell at least n tiles, all of the grid's
// current side.
func (c *galleryCell) ensureTiles(n int) {
	v := c.v
	for len(c.tiles) < n {
		t := newGalleryTile(v.side, func(m model.Message) { openGalleryMedia(v.p.h, v.p.chat.ID, m) })
		t.root.SetVisible(false)
		c.tiles = append(c.tiles, t)
		c.line.Append(t.root)
	}
	for _, t := range c.tiles {
		t.setSide(v.side)
	}
}

// resized fits the grid to a new width (the adjustment's "changed";
// applied from the main loop, not during the allocation that reported
// it).
func (v *galleryTabView) resized(width int) {
	if width <= 0 || width == v.width {
		return
	}
	v.width = width
	if v.fitQueued || v.p.h.c.Post == nil {
		return
	}
	v.fitQueued = true
	v.p.h.c.Post(func() {
		v.fitQueued = false
		v.fit(v.width)
	})
}

// fit sets the columns and tile side for a list width px wide; a change of
// columns lays the rows out again.
func (v *galleryTabView) fit(width int) {
	if v.p.closed || width <= 0 {
		return
	}
	cols, side := galleryGridFit(width - 2*galleryCellPad)
	if cols == v.cols && side == v.side {
		return
	}
	relayout := cols != v.cols
	v.cols, v.side = cols, side
	for _, c := range v.cells {
		for _, t := range c.tiles {
			t.setSide(side)
		}
	}
	if relayout {
		v.relayout()
	}
	// Pictures decoded at the old size are scaled until the resize
	// settles, then decoded again at the new size.
	if v.redecodeStop != nil {
		v.redecodeStop()
	}
	v.redecodeStop = galleryAfter(galleryRedecodeDelay, func() {
		v.redecodeStop = nil
		v.redecode()
	})
}

// galleryAfter runs f once on the main loop after d (tests replace it).
var galleryAfter = glibAfter

// redecode loads the shown pictures of bound tiles again at the current
// side.
func (v *galleryTabView) redecode() {
	if v.p.closed {
		return
	}
	for _, c := range v.cells {
		for _, t := range c.tiles {
			t.redecode()
		}
	}
}

func (c *galleryCell) unbindItems() {
	for _, t := range c.tiles {
		t.unbind()
	}
	if c.row != nil {
		if id := c.row.m.ID; id != "" && c.v.rowFor[id] == c.row {
			delete(c.v.rowFor, id)
		}
		c.row.unbind()
	}
}
