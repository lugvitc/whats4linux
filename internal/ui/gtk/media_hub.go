package gtkui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	mediaHubTabID = "media-hub"
	mediaHubOrder = 60
	mediaHubPage  = 60
)

var (
	iconMediaHubDoc  = iconDef{24, "M14 2H6c-1.1 0-2 .9-2 2v16c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2V8l-6-6zm4 18H6V4h7v5h5v11z"}
	iconMediaHubPlay = iconDef{24, "M8 5v14l11-7z"}
	iconMediaSort    = iconDef{24, "M4 18a.97.97 0 0 1-.71-.29A.97.97 0 0 1 3 17c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29h4c.28 0 .52.1.71.29.2.19.29.43.29.71 0 .28-.1.52-.29.71A.94.94 0 0 1 8 18H4Zm0-5a.97.97 0 0 1-.71-.29A.97.97 0 0 1 3 12c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29h10c.28 0 .52.1.71.29.2.19.29.43.29.71 0 .28-.1.52-.29.71A.94.94 0 0 1 14 13H4Zm0-5a.97.97 0 0 1-.71-.29A.97.97 0 0 1 3 7c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29h16c.28 0 .52.1.71.29.2.19.29.43.29.71 0 .28-.1.52-.29.71A.94.94 0 0 1 20 8H4Z"}
	iconMediaCheck   = iconDef{24, "m10.6 13.4-2.15-2.15a.95.95 0 0 0-.7-.28.95.95 0 0 0-.97.97c0 .3.09.53.27.71L9.9 15.5a.96.96 0 0 0 1.4 0l5.65-5.65a.95.95 0 0 0 .28-.7.95.95 0 0 0-.98-.97.96.96 0 0 0-.7.27L10.6 13.4ZM5 21c-.55 0-1.02-.2-1.41-.59-.4-.39-.59-.86-.59-1.41V5c0-.55.2-1.02.59-1.41C3.98 3.19 4.45 3 5 3h14c.55 0 1.02.2 1.41.59.4.39.59.86.59 1.41v14c0 .55-.2 1.02-.59 1.41-.39.4-.86.59-1.41.59H5Zm0-2h14V5H5v14Z"}
	iconMediaPrev    = iconDef{24, "m10.8 12 3.9 3.9c.18.18.28.42.28.7a.95.95 0 0 1-.97.97.95.95 0 0 1-.71-.27l-4.6-4.6a.88.88 0 0 1-.21-.32 1.1 1.1 0 0 1 0-.75.88.88 0 0 1 .21-.33l4.6-4.6a.95.95 0 0 1 .7-.27c.28 0 .52.09.7.27.18.18.28.42.28.7 0 .28-.1.52-.28.7L10.8 12Z"}
	iconMediaNext    = iconDef{24, "M12.6 12 8.7 8.1a.95.95 0 0 1-.27-.7c0-.28.09-.52.27-.7a.95.95 0 0 1 .7-.27c.28 0 .52.09.7.27l4.6 4.6c.1.1.17.2.21.32a1.2 1.2 0 0 1 0 .76.88.88 0 0 1-.21.32l-4.6 4.6a.95.95 0 0 1-.7.27.95.95 0 0 1-.7-.27.95.95 0 0 1-.27-.7c0-.28.09-.52.27-.7l3.9-3.9Z"}
	iconMediaChat    = iconDef{24, "M3 9 .94 5.53A1 1 0 0 1 1.79 4h17.54C20.81 4 22 5.2 22 6.67v10.66c0 1.48-1.2 2.67-2.67 2.67H5.67A2.67 2.67 0 0 1 3 17.33V9Zm2-.55L3.53 6h15.8c.37 0 .67.3.67.67v10.66c0 .37-.3.67-.67.67H5.67a.67.67 0 0 1-.67-.67V8.45ZM7 10a1 1 0 0 1 1-1h9a1 1 0 1 1 0 2H8a1 1 0 0 1-1-1Zm0 4a1 1 0 0 1 1-1h6a1 1 0 1 1 0 2H8a1 1 0 0 1-1-1Z"}
	iconMediaReply   = iconDef{24, "m6.83 12 2.9 2.9c.2.2.3.43.28.7a1 1 0 0 1-.31.7c-.2.18-.43.28-.7.29a.92.92 0 0 1-.7-.29l-4.6-4.6a.96.96 0 0 1 0-1.4l4.6-4.6a.93.93 0 0 1 .69-.28c.27 0 .51.1.71.28.2.2.3.44.3.71 0 .28-.1.51-.3.71L6.83 10H16c1.38 0 2.56.49 3.54 1.46A4.82 4.82 0 0 1 21 15v3c0 .28-.1.52-.29.71A.94.94 0 0 1 20 19a.97.97 0 0 1-.71-.29A.97.97 0 0 1 19 18v-3c0-.83-.3-1.54-.88-2.13A2.9 2.9 0 0 0 16 12H6.83Z"}
	iconMediaStar    = iconDef{24, "M12 17.27 18.18 21l-1.64-7.03L22 9.24l-7.19-.62L12 2 9.19 8.62 2 9.24l5.45 4.73L5.82 21 12 17.27Z"}
	iconMediaForward = iconDef{24, "M19.18 11 15.3 7.12a.97.97 0 0 1-.3-.7c0-.28.1-.52.3-.72.2-.18.44-.28.71-.28.28 0 .5.1.69.28l4.6 4.6c.1.1.17.2.21.32a1.2 1.2 0 0 1 0 .76.88.88 0 0 1-.21.32l-4.6 4.6a.9.9 0 0 1-.7.29c-.27-.01-.5-.1-.7-.29a1 1 0 0 1-.31-.7.87.87 0 0 1 .29-.7l3.9-3.9Zm-6 1H7c-.83 0-1.54.3-2.13.88A2.9 2.9 0 0 0 4 15v3c0 .28-.1.52-.29.71A.94.94 0 0 1 3 19a.97.97 0 0 1-.71-.29A.97.97 0 0 1 2 18v-3c0-1.38.49-2.56 1.46-3.54A4.82 4.82 0 0 1 7 10h6.18L10.3 7.12a.97.97 0 0 1-.3-.7c0-.28.1-.52.3-.72.2-.18.44-.28.71-.28.28 0 .5.1.69.28l4.6 4.6c.1.1.17.2.21.32a1.2 1.2 0 0 1 0 .76.88.88 0 0 1-.21.32l-4.6 4.6a.9.9 0 0 1-.7.29c-.27-.01-.5-.1-.7-.29a1 1 0 0 1-.31-.7.87.87 0 0 1 .29-.7l2.9-2.9Z"}
	iconMediaDL      = iconDef{24, "M12 15.57a1.1 1.1 0 0 1-.38-.06.88.88 0 0 1-.32-.21l-3.6-3.6a.92.92 0 0 1-.29-.7 1.03 1.03 0 0 1 1-1.01c.28-.01.52.08.71.29L11 12.14V5c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29.28 0 .52.1.71.29.2.19.29.43.29.71v7.15l1.88-1.88c.2-.2.43-.3.7-.28a1.02 1.02 0 0 1 1 1.01c.02.27-.08.5-.28.7l-3.6 3.6a.8.8 0 0 1-.32.21 1.1 1.1 0 0 1-.38.06ZM6 20c-.55 0-1.02-.2-1.41-.59-.4-.39-.59-.86-.59-1.41v-2c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29.28 0 .52.1.71.29.2.19.29.43.29.71v2h12v-2c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29.28 0 .52.1.71.29.2.19.29.43.29.71v2c0 .55-.2 1.02-.59 1.41-.39.4-.86.59-1.41.59H6Z"}
)

const (
	mediaFilterAll    = "all"
	mediaFilterPhotos = "photos"
	mediaFilterVideos = "videos"
	mediaFilterMine   = "mine"
	mediaFilterOthers = "others"
)

func init() {
	registerSidebarTab(SidebarTabSpec{
		ID:    mediaHubTabID,
		Label: "Media",
		Order: mediaHubOrder,
		New:   func(h *Host) SidebarTab { return newMediaHubTab(h) },
	})
}

type mediaHubTab struct {
	h          *Host
	root       *gtk.Box // compact sidebar drawer
	kind       model.GalleryKind
	newest     bool
	filter     string
	query      string
	selectMode bool
	selected   map[string]bool
	msgs       []model.Message
	hasMore    bool
	loading    bool

	modal      *pollModal
	tabButtons map[model.GalleryKind]*gtk.Button
	bodyStack  *gtk.Stack
	grid       *gtk.FlowBox
	list       *gtk.Box
	moreBtn    *gtk.Button
	emptyLbl   *gtk.Label
	toolbar    *gtk.Box
	searchBox  *gtk.Entry
	sortBtn    *gtk.Button
	selectBtn  *gtk.Button
	filterBtns map[string]*gtk.Button
	selBar     *gtk.Box
	selCount   *gtk.Label
	drawerInfo *gtk.Label
	viewer     *gtk.Box
}

func newMediaHubTab(h *Host) *mediaHubTab {
	t := &mediaHubTab{
		h:          h,
		kind:       model.GalleryMedia,
		newest:     true,
		filter:     mediaFilterAll,
		selected:   make(map[string]bool),
		tabButtons: make(map[model.GalleryKind]*gtk.Button),
		filterBtns: make(map[string]*gtk.Button),
	}

	// Sidebar compact launcher drawer.
	t.root = gtk.NewBox(gtk.OrientationVertical, 8)
	t.root.SetMarginTop(14)
	t.root.SetMarginStart(14)
	t.root.SetMarginEnd(14)

	title := gtk.NewLabel(i18n.T("Media"))
	title.AddCSSClass("media-hub-title")
	title.SetXAlign(0)
	t.root.Append(title)

	sub := gtk.NewLabel(i18n.T("Open the Media Hub overlay to browse photos, videos, documents and links from all chats."))
	sub.AddCSSClass("media-hub-sub")
	sub.SetWrap(true)
	sub.SetXAlign(0)
	t.root.Append(sub)

	t.drawerInfo = gtk.NewLabel("")
	t.drawerInfo.AddCSSClass("media-hub-row-meta")
	t.drawerInfo.SetXAlign(0)
	t.root.Append(t.drawerInfo)

	openBtn := gtk.NewButtonWithLabel(i18n.T("Open Media Hub"))
	openBtn.AddCSSClass("media-hub-chip")
	openBtn.AddCSSClass("active")
	openBtn.SetCursorFromName("pointer")
	openBtn.ConnectClicked(func() { t.openOverlay() })
	t.root.Append(openBtn)

	return t
}

func (t *mediaHubTab) Root() gtk.Widgetter { return t.root }

func (t *mediaHubTab) Shown() {
	t.openOverlay()
}

func (t *mediaHubTab) Hidden() {
	t.closeViewer()
	if t.modal != nil {
		t.modal.close()
	}
}

func (t *mediaHubTab) Filter(q string) {
	t.query = strings.TrimSpace(q)
	if t.searchBox != nil && t.searchBox.Text() != q {
		t.searchBox.SetText(q)
	}
	t.render()
}

func (t *mediaHubTab) openOverlay() {
	if t.h == nil || t.modal != nil {
		return
	}
	card := t.buildOverlayCard()
	t.modal = pollShowModal(t.h, "media-hub-scrim", card, func() {
		t.closeViewer()
		t.modal = nil
	})
	if len(t.msgs) == 0 && !t.loading {
		t.load(true)
	} else {
		t.render()
	}
}

func (t *mediaHubTab) buildOverlayCard() gtk.Widgetter {
	card := gtk.NewBox(gtk.OrientationVertical, 0)
	card.AddCSSClass("media-hub-modal-card")
	card.SetSizeRequest(920, 620)

	// Top Header matching WhatsApp Web Media Hub
	header := gtk.NewBox(gtk.OrientationHorizontal, 14)
	header.AddCSSClass("media-hub-header")

	titleCol := gtk.NewBox(gtk.OrientationVertical, 2)
	titleCol.SetHExpand(true)
	hTitle := gtk.NewLabel(i18n.T("Media"))
	hTitle.AddCSSClass("media-hub-title")
	hTitle.SetXAlign(0)
	hSub := gtk.NewLabel(i18n.T("Media from all chats"))
	hSub.AddCSSClass("media-hub-sub")
	hSub.SetXAlign(0)
	titleCol.Append(hTitle)
	titleCol.Append(hSub)
	header.Append(titleCol)

	tabRow := gtk.NewBox(gtk.OrientationHorizontal, 4)
	tabRow.SetVAlign(gtk.AlignEnd)
	for _, k := range []model.GalleryKind{model.GalleryMedia, model.GalleryDocs, model.GalleryLinks} {
		kind := k
		btn := gtk.NewButtonWithLabel(galleryTabLabel(kind))
		btn.AddCSSClass("media-hub-tab")
		btn.SetCursorFromName("pointer")
		if kind == t.kind {
			btn.AddCSSClass("active")
		}
		btn.ConnectClicked(func() { t.switchKind(kind) })
		t.tabButtons[kind] = btn
		tabRow.Append(btn)
	}
	header.Append(tabRow)

	actions := gtk.NewBox(gtk.OrientationHorizontal, 6)
	actions.SetHExpand(true)
	actions.SetHAlign(gtk.AlignEnd)
	actions.SetVAlign(gtk.AlignCenter)

	searchToggle := gtk.NewButton()
	searchToggle.AddCSSClass("header-button")
	searchToggle.SetChild(newIcon(iconSearch, 20, ""))
	searchToggle.SetTooltipText(i18n.T("Search"))
	searchToggle.SetCursorFromName("pointer")
	searchToggle.ConnectClicked(func() {
		if t.toolbar != nil {
			vis := !t.toolbar.Visible()
			t.toolbar.SetVisible(vis)
			if vis && t.searchBox != nil {
				t.searchBox.GrabFocus()
			}
		}
	})
	actions.Append(searchToggle)

	sortBtn := gtk.NewButton()
	sortBtn.AddCSSClass("header-button")
	sortBtn.SetChild(newIcon(iconMediaSort, 20, ""))
	sortBtn.SetTooltipText(i18n.T("Sort: Newest first"))
	sortBtn.SetCursorFromName("pointer")
	sortBtn.ConnectClicked(func() {
		t.newest = !t.newest
		if t.newest {
			sortBtn.SetTooltipText(i18n.T("Sort: Newest first"))
		} else {
			sortBtn.SetTooltipText(i18n.T("Sort: Oldest first"))
		}
		t.render()
	})
	t.sortBtn = sortBtn
	actions.Append(sortBtn)

	selBtn := gtk.NewButton()
	selBtn.AddCSSClass("header-button")
	selBtn.SetChild(newIcon(iconMediaCheck, 20, ""))
	selBtn.SetTooltipText(i18n.T("Select"))
	selBtn.SetCursorFromName("pointer")
	selBtn.ConnectClicked(func() { t.setSelectMode(!t.selectMode) })
	t.selectBtn = selBtn
	actions.Append(selBtn)

	closeBtn := gtk.NewButton()
	closeBtn.AddCSSClass("header-button")
	closeBtn.SetChild(newIcon(iconSidePanelClose, 20, ""))
	closeBtn.SetTooltipText(i18n.T("Close"))
	closeBtn.SetCursorFromName("pointer")
	closeBtn.ConnectClicked(func() {
		if t.modal != nil {
			t.modal.close()
		}
	})
	actions.Append(closeBtn)
	header.Append(actions)
	card.Append(header)

	// Toolbar: Search + Filter chips (visible by default so Search/Filter are one click away!)
	toolbar := gtk.NewBox(gtk.OrientationHorizontal, 10)
	toolbar.AddCSSClass("media-hub-toolbar")

	search := gtk.NewEntry()
	search.AddCSSClass("media-hub-search")
	search.SetPlaceholderText(i18n.T("Search sender, caption, filename, or URL…"))
	search.SetHExpand(true)
	search.ConnectChanged(func() {
		t.query = strings.TrimSpace(search.Text())
		t.render()
	})
	t.searchBox = search
	toolbar.Append(search)

	filters := []struct{ id, label string }{
		{mediaFilterAll, "All"},
		{mediaFilterPhotos, "Photos"},
		{mediaFilterVideos, "Videos"},
		{mediaFilterMine, "From me"},
		{mediaFilterOthers, "From others"},
	}
	for _, f := range filters {
		fid := f.id
		fb := gtk.NewButtonWithLabel(i18n.T(f.label))
		fb.AddCSSClass("media-hub-chip")
		fb.SetCursorFromName("pointer")
		if fid == t.filter {
			fb.AddCSSClass("active")
		}
		fb.ConnectClicked(func() {
			t.filter = fid
			for k, b := range t.filterBtns {
				if k == fid {
					b.AddCSSClass("active")
				} else {
					b.RemoveCSSClass("active")
				}
			}
			t.render()
		})
		t.filterBtns[fid] = fb
		toolbar.Append(fb)
	}
	t.toolbar = toolbar
	card.Append(toolbar)

	// Multi-select bulk bar
	selBar := gtk.NewBox(gtk.OrientationHorizontal, 8)
	selBar.AddCSSClass("media-hub-toolbar")
	selBar.SetVisible(false)
	selCount := gtk.NewLabel("0 selected")
	selCount.AddCSSClass("media-hub-title")
	selCount.SetXAlign(0)
	selCount.SetHExpand(true)
	t.selCount = selCount
	selBar.Append(selCount)

	clearSel := gtk.NewButtonWithLabel(i18n.T("Clear"))
	clearSel.AddCSSClass("media-hub-chip")
	clearSel.SetCursorFromName("pointer")
	clearSel.ConnectClicked(func() {
		clear(t.selected)
		t.updateSelBar()
		t.render()
	})
	selBar.Append(clearSel)

	doneSel := gtk.NewButtonWithLabel(i18n.T("Done"))
	doneSel.AddCSSClass("media-hub-chip")
	doneSel.AddCSSClass("active")
	doneSel.SetCursorFromName("pointer")
	doneSel.ConnectClicked(func() { t.setSelectMode(false) })
	selBar.Append(doneSel)
	t.selBar = selBar
	card.Append(selBar)

	// Scrollable Grid / List Content
	content := gtk.NewBox(gtk.OrientationVertical, 14)
	content.SetMarginTop(14)
	content.SetMarginBottom(20)
	content.SetMarginStart(18)
	content.SetMarginEnd(18)

	t.bodyStack = gtk.NewStack()
	t.bodyStack.SetVExpand(true)

	t.grid = gtk.NewFlowBox()
	t.grid.SetSelectionMode(gtk.SelectionNone)
	t.grid.SetColumnSpacing(10)
	t.grid.SetRowSpacing(10)
	t.grid.SetHomogeneous(true)
	t.grid.SetMinChildrenPerLine(3)
	t.grid.SetMaxChildrenPerLine(6)
	t.bodyStack.AddNamed(t.grid, "grid")

	t.list = gtk.NewBox(gtk.OrientationVertical, 8)
	t.bodyStack.AddNamed(t.list, "list")

	t.emptyLbl = gtk.NewLabel(galleryEmptyText(t.kind))
	t.emptyLbl.AddCSSClass("media-hub-sub")
	t.emptyLbl.SetHAlign(gtk.AlignCenter)
	t.emptyLbl.SetVAlign(gtk.AlignCenter)
	t.emptyLbl.SetMarginTop(80)
	t.bodyStack.AddNamed(t.emptyLbl, "empty")

	content.Append(t.bodyStack)

	t.moreBtn = gtk.NewButtonWithLabel(i18n.T("Load more"))
	t.moreBtn.AddCSSClass("media-hub-chip")
	t.moreBtn.SetHAlign(gtk.AlignCenter)
	t.moreBtn.SetCursorFromName("pointer")
	t.moreBtn.SetVisible(false)
	t.moreBtn.ConnectClicked(func() { t.load(false) })
	content.Append(t.moreBtn)

	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetChild(content)
	card.Append(scroll)

	return card
}

func (t *mediaHubTab) setSelectMode(on bool) {
	t.selectMode = on
	if !on {
		clear(t.selected)
	}
	if t.selBar != nil {
		t.selBar.SetVisible(on)
	}
	t.updateSelBar()
	t.render()
}

func (t *mediaHubTab) updateSelBar() {
	if t.selCount == nil {
		return
	}
	n := len(t.selected)
	if n == 1 {
		t.selCount.SetText(i18n.T("1 selected"))
	} else {
		t.selCount.SetText(fmt.Sprintf(i18n.T("%d selected"), n))
	}
}

func (t *mediaHubTab) switchKind(k model.GalleryKind) {
	if t.kind == k && len(t.msgs) > 0 {
		return
	}
	t.kind = k
	clear(t.selected)
	t.updateSelBar()
	for kk, btn := range t.tabButtons {
		if kk == k {
			btn.AddCSSClass("active")
		} else {
			btn.RemoveCSSClass("active")
		}
	}
	t.load(true)
}

func (t *mediaHubTab) load(reset bool) {
	if t.loading || t.h == nil {
		return
	}
	gal, ok := t.h.Backend().(model.GlobalMediaGallery)
	if !ok {
		if t.emptyLbl != nil {
			t.emptyLbl.SetText(i18n.T("Media Hub is not available on this backend"))
			t.bodyStack.SetVisibleChildName("empty")
		}
		return
	}
	var before *model.Cursor
	if !reset && len(t.msgs) > 0 {
		last := t.msgs[len(t.msgs)-1]
		before = &model.Cursor{At: last.At, ID: last.ID, Seq: last.Seq}
	}
	kind := t.kind
	t.loading = true
	if t.moreBtn != nil {
		t.moreBtn.SetSensitive(false)
	}
	go func() {
		msgs, err := gal.GlobalGallery(ctxOf(t.h.c), kind, mediaHubPage, before)
		glib.IdleAdd(func() {
			t.loading = false
			if t.moreBtn != nil {
				t.moreBtn.SetSensitive(true)
			}
			if kind != t.kind {
				return
			}
			if err != nil {
				t.h.Toast(fmt.Sprintf(i18n.T("Could not load media: %v"), err))
				return
			}
			if reset {
				t.msgs = msgs
			} else {
				t.msgs = append(t.msgs, msgs...)
			}
			t.hasMore = len(msgs) >= mediaHubPage
			t.render()
		})
	}()
}

func (t *mediaHubTab) filteredMsgs() []model.Message {
	q := strings.ToLower(t.query)
	out := make([]model.Message, 0, len(t.msgs))
	for _, m := range t.msgs {
		switch t.filter {
		case mediaFilterPhotos:
			if t.kind == model.GalleryMedia && m.Kind != model.KindImage {
				continue
			}
		case mediaFilterVideos:
			if t.kind == model.GalleryMedia && m.Kind != model.KindVideo {
				continue
			}
		case mediaFilterMine:
			if !m.FromMe {
				continue
			}
		case mediaFilterOthers:
			if m.FromMe {
				continue
			}
		}
		if q != "" {
			hay := strings.ToLower(m.SenderName + " " + m.Text + " " + m.ChatID)
			if m.Media != nil {
				hay += " " + strings.ToLower(m.Media.FileName)
			}
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, m)
	}
	if !t.newest {
		slices.Reverse(out)
	}
	return out
}

func (t *mediaHubTab) render() {
	if t.grid == nil || t.list == nil {
		return
	}
	for c := t.grid.FirstChild(); c != nil; {
		next := gtk.BaseWidget(c).NextSibling()
		t.grid.Remove(c)
		c = next
	}
	for c := t.list.FirstChild(); c != nil; {
		next := gtk.BaseWidget(c).NextSibling()
		t.list.Remove(c)
		c = next
	}

	items := t.filteredMsgs()
	if t.drawerInfo != nil {
		t.drawerInfo.SetText(fmt.Sprintf(i18n.T("%d items loaded"), len(items)))
	}
	if t.moreBtn != nil {
		t.moreBtn.SetVisible(t.hasMore)
	}

	if len(items) == 0 {
		t.emptyLbl.SetText(galleryEmptyText(t.kind))
		t.bodyStack.SetVisibleChildName("empty")
		return
	}

	if t.kind == model.GalleryMedia {
		for idx, msg := range items {
			t.grid.Append(t.newMediaTile(items, idx, msg))
		}
		t.bodyStack.SetVisibleChildName("grid")
		return
	}

	for _, msg := range items {
		t.list.Append(t.newListRow(msg))
	}
	t.bodyStack.SetVisibleChildName("list")
}

func (t *mediaHubTab) newMediaTile(items []model.Message, idx int, m model.Message) gtk.Widgetter {
	btn := gtk.NewButton()
	btn.AddCSSClass("media-hub-tile")
	btn.SetCursorFromName("pointer")
	btn.SetSizeRequest(160, 160)
	if t.selected[m.ID] {
		btn.AddCSSClass("selected")
	}

	ov := gtk.NewOverlay()
	if m.Media != nil && m.Media.ThumbPath != "" {
		pic := gtk.NewPictureForFilename(m.Media.ThumbPath)
		pic.SetContentFit(gtk.ContentFitCover)
		pic.SetSizeRequest(160, 160)
		ov.SetChild(pic)
	} else {
		bg := gtk.NewBox(gtk.OrientationVertical, 6)
		bg.SetVAlign(gtk.AlignCenter)
		bg.SetHAlign(gtk.AlignCenter)
		bg.SetSizeRequest(160, 160)
		ic := railMedia
		if m.Kind == model.KindVideo {
			ic = iconMediaHubPlay
		}
		bg.Append(newIcon(ic, 32, "msg-action-icon"))
		ov.SetChild(bg)
	}

	if m.Kind == model.KindVideo {
		b := gtk.NewLabel(i18n.T("VIDEO"))
		b.AddCSSClass("media-hub-tile-badge")
		b.SetHAlign(gtk.AlignStart)
		b.SetVAlign(gtk.AlignStart)
		ov.AddOverlay(b)
	}

	if t.selectMode && t.selected[m.ID] {
		chk := gtk.NewLabel("✓")
		chk.AddCSSClass("media-hub-tile-check")
		chk.SetHAlign(gtk.AlignEnd)
		chk.SetVAlign(gtk.AlignStart)
		ov.AddOverlay(chk)
	}

	capBox := gtk.NewBox(gtk.OrientationVertical, 1)
	capBox.AddCSSClass("media-hub-tile-caption")
	capBox.SetVAlign(gtk.AlignEnd)
	capBox.SetHAlign(gtk.AlignFill)

	sender := m.SenderName
	if sender == "" {
		if m.FromMe {
			sender = i18n.T("You")
		} else {
			sender = m.At.Local().Format("2 Jan")
		}
	}
	sLbl := gtk.NewLabel(sender)
	sLbl.AddCSSClass("media-hub-tile-sender")
	sLbl.SetXAlign(0)
	sLbl.SetEllipsize(pango.EllipsizeEnd)
	capBox.Append(sLbl)

	if txt := strings.TrimSpace(m.Text); txt != "" {
		cLbl := gtk.NewLabel(txt)
		cLbl.AddCSSClass("media-hub-tile-text")
		cLbl.SetXAlign(0)
		cLbl.SetEllipsize(pango.EllipsizeEnd)
		capBox.Append(cLbl)
	}
	ov.AddOverlay(capBox)
	btn.SetChild(ov)

	btn.ConnectClicked(func() {
		if t.selectMode {
			if t.selected[m.ID] {
				delete(t.selected, m.ID)
			} else {
				t.selected[m.ID] = true
			}
			t.updateSelBar()
			t.render()
			return
		}
		t.openViewer(items, idx)
	})
	return btn
}

func (t *mediaHubTab) newListRow(m model.Message) gtk.Widgetter {
	btn := gtk.NewButton()
	btn.AddCSSClass("media-hub-row")
	btn.SetCursorFromName("pointer")
	if t.selected[m.ID] {
		btn.AddCSSClass("selected")
	}

	row := gtk.NewBox(gtk.OrientationHorizontal, 12)
	followUIScale(row, func(percent int) { row.SetSpacing(scaleSize(12, percent)) })
	ic := iconMediaHubDoc
	if t.kind == model.GalleryLinks {
		ic = iconGalleryLink
	}
	row.Append(newIcon(ic, 20, "msg-action-icon"))

	col := gtk.NewBox(gtk.OrientationVertical, 2)
	col.SetHExpand(true)
	headline := strings.TrimSpace(m.Text)
	if m.Media != nil && m.Media.FileName != "" {
		headline = m.Media.FileName
	}
	if headline == "" {
		headline = galleryTabLabel(t.kind)
	}
	tLbl := gtk.NewLabel(headline)
	tLbl.AddCSSClass("media-hub-row-title")
	tLbl.SetXAlign(0)
	tLbl.SetEllipsize(pango.EllipsizeEnd)
	col.Append(tLbl)

	sender := m.SenderName
	if sender == "" && m.FromMe {
		sender = i18n.T("You")
	}
	meta := m.At.Local().Format("2 Jan 2006")
	if sender != "" {
		meta = sender + " · " + meta
	}
	mLbl := gtk.NewLabel(meta)
	mLbl.AddCSSClass("media-hub-row-meta")
	mLbl.SetXAlign(0)
	col.Append(mLbl)
	row.Append(col)

	btn.SetChild(row)
	btn.ConnectClicked(func() {
		if t.selectMode {
			if t.selected[m.ID] {
				delete(t.selected, m.ID)
			} else {
				t.selected[m.ID] = true
			}
			t.updateSelBar()
			t.render()
			return
		}
		if t.modal != nil {
			t.modal.close()
		}
		if t.h != nil {
			t.h.JumpToMessage(m.ChatID, m.ID, nil)
		}
	})
	return btn
}

// --- Full-screen Media Viewer Overlay (media-viewer-modal) ---

func (t *mediaHubTab) closeViewer() {
	if t.viewer == nil {
		return
	}
	if ov := pollRootOverlay(t.h); ov != nil {
		ov.RemoveOverlay(t.viewer)
	}
	t.viewer = nil
}

func (t *mediaHubTab) openViewer(items []model.Message, startIdx int) {
	if t.h == nil || len(items) == 0 {
		return
	}
	ov := pollRootOverlay(t.h)
	if ov == nil {
		return
	}
	t.closeViewer()

	idx := startIdx
	if idx < 0 || idx >= len(items) {
		idx = 0
	}

	root := gtk.NewBox(gtk.OrientationVertical, 0)
	root.AddCSSClass("media-viewer-overlay")
	root.SetHExpand(true)
	root.SetVExpand(true)

	// Header bar: Sender+Time | Go to message, Reply, Star, Forward, Download, Close
	header := gtk.NewBox(gtk.OrientationHorizontal, 10)
	header.AddCSSClass("media-viewer-header")

	infoCol := gtk.NewBox(gtk.OrientationVertical, 1)
	infoCol.SetHExpand(true)
	senderLbl := gtk.NewLabel("")
	senderLbl.AddCSSClass("media-viewer-sender")
	senderLbl.SetXAlign(0)
	timeLbl := gtk.NewLabel("")
	timeLbl.AddCSSClass("media-viewer-time")
	timeLbl.SetXAlign(0)
	infoCol.Append(senderLbl)
	infoCol.Append(timeLbl)
	header.Append(infoCol)

	makeBtn := func(ic iconDef, tip string, fn func()) *gtk.Button {
		b := gtk.NewButton()
		b.AddCSSClass("media-viewer-btn")
		b.SetChild(newIcon(ic, 20, ""))
		b.SetTooltipText(i18n.T(tip))
		setAccessibleLabel(b, i18n.T(tip))
		b.SetCursorFromName("pointer")
		b.ConnectClicked(fn)
		return b
	}

	header.Append(makeBtn(iconMediaChat, "Go to message", func() {
		m := items[idx]
		t.closeViewer()
		if t.modal != nil {
			t.modal.close()
		}
		t.h.JumpToMessage(m.ChatID, m.ID, nil)
	}))
	header.Append(makeBtn(iconMediaReply, "Reply", func() {
		m := items[idx]
		t.closeViewer()
		if t.modal != nil {
			t.modal.close()
		}
		t.h.JumpToMessage(m.ChatID, m.ID, nil)
	}))
	header.Append(makeBtn(iconMediaStar, "Star", func() {
		m := items[idx]
		if st := starrerOf(t.h); st != nil {
			setStar(t.h, m.ChatID, m, true)
		} else {
			t.h.Toast(i18n.T("Starred"))
		}
	}))
	header.Append(makeBtn(iconMediaForward, "Forward", func() {
		t.h.Toast(i18n.T("Open message in chat to forward"))
	}))
	header.Append(makeBtn(iconMediaDL, "Download", func() {
		t.h.Toast(i18n.T("Open message in chat to download full file"))
	}))
	header.Append(makeBtn(iconSidePanelClose, "Close", func() {
		t.closeViewer()
	}))
	root.Append(header)

	// Center stage: Prev | Media | Next
	stage := gtk.NewBox(gtk.OrientationHorizontal, 16)
	stage.SetVExpand(true)
	stage.SetMarginStart(16)
	stage.SetMarginEnd(16)
	stage.SetMarginTop(12)
	stage.SetMarginBottom(8)

	mediaFrame := gtk.NewBox(gtk.OrientationVertical, 8)
	mediaFrame.SetHExpand(true)
	mediaFrame.SetVExpand(true)
	mediaFrame.SetHAlign(gtk.AlignCenter)
	mediaFrame.SetVAlign(gtk.AlignCenter)

	captionLbl := gtk.NewLabel("")
	captionLbl.AddCSSClass("media-viewer-caption")
	captionLbl.SetWrap(true)
	captionLbl.SetJustify(gtk.JustifyCenter)
	captionLbl.SetMaxWidthChars(80)

	stripBox := gtk.NewBox(gtk.OrientationHorizontal, 8)
	stripBox.SetHAlign(gtk.AlignCenter)
	var stripBtns []*gtk.Button

	var renderViewer func()
	renderViewer = func() {
		m := items[idx]
		s := m.SenderName
		if s == "" {
			if m.FromMe {
				s = i18n.T("You")
			} else {
				s = m.ChatID
			}
		}
		senderLbl.SetText(s)
		timeLbl.SetText(m.At.Local().Format("2 Jan 2006 at 3:04 pm"))

		for c := mediaFrame.FirstChild(); c != nil; {
			next := gtk.BaseWidget(c).NextSibling()
			mediaFrame.Remove(c)
			c = next
		}
		if m.Media != nil && m.Media.ThumbPath != "" {
			pic := gtk.NewPictureForFilename(m.Media.ThumbPath)
			pic.SetContentFit(gtk.ContentFitContain)
			pic.SetHExpand(true)
			pic.SetVExpand(true)
			mediaFrame.Append(pic)
		} else {
			ic := railMedia
			if m.Kind == model.KindVideo {
				ic = iconMediaHubPlay
			}
			ph := newIcon(ic, 72, "")
			mediaFrame.Append(ph)
		}
		txt := strings.TrimSpace(m.Text)
		captionLbl.SetText(txt)
		captionLbl.SetVisible(txt != "")

		for i, sb := range stripBtns {
			if i == idx {
				sb.AddCSSClass("active")
			} else {
				sb.RemoveCSSClass("active")
			}
		}
	}

	prevBtn := gtk.NewButton()
	prevBtn.AddCSSClass("media-viewer-nav")
	prevBtn.SetChild(newIcon(iconMediaPrev, 24, ""))
	prevBtn.SetVAlign(gtk.AlignCenter)
	prevBtn.SetCursorFromName("pointer")
	prevBtn.ConnectClicked(func() {
		if idx > 0 {
			idx--
			renderViewer()
		}
	})

	nextBtn := gtk.NewButton()
	nextBtn.AddCSSClass("media-viewer-nav")
	nextBtn.SetChild(newIcon(iconMediaNext, 24, ""))
	nextBtn.SetVAlign(gtk.AlignCenter)
	nextBtn.SetCursorFromName("pointer")
	nextBtn.ConnectClicked(func() {
		if idx < len(items)-1 {
			idx++
			renderViewer()
		}
	})

	stage.Append(prevBtn)
	stage.Append(mediaFrame)
	stage.Append(nextBtn)
	root.Append(stage)
	root.Append(captionLbl)

	// Bottom filmstrip
	for i, item := range items {
		target := i
		tb := gtk.NewButton()
		tb.AddCSSClass("media-viewer-thumb")
		tb.SetSizeRequest(56, 56)
		tb.SetCursorFromName("pointer")
		if item.Media != nil && item.Media.ThumbPath != "" {
			p := gtk.NewPictureForFilename(item.Media.ThumbPath)
			p.SetContentFit(gtk.ContentFitCover)
			p.SetSizeRequest(56, 56)
			tb.SetChild(p)
		} else {
			tb.SetChild(newIcon(railMedia, 20, ""))
		}
		tb.ConnectClicked(func() {
			idx = target
			renderViewer()
		})
		stripBtns = append(stripBtns, tb)
		stripBox.Append(tb)
	}
	stripScroll := gtk.NewScrolledWindow()
	stripScroll.AddCSSClass("media-viewer-strip")
	stripScroll.SetPolicy(gtk.PolicyAutomatic, gtk.PolicyNever)
	stripScroll.SetChild(stripBox)
	root.Append(stripScroll)

	// Keyboard nav (Left, Right, Escape)
	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(keyval, _ uint, _ gdk.ModifierType) bool {
		switch keyval {
		case gdk.KEY_Escape:
			t.closeViewer()
			return true
		case gdk.KEY_Left:
			if idx > 0 {
				idx--
				renderViewer()
			}
			return true
		case gdk.KEY_Right:
			if idx < len(items)-1 {
				idx++
				renderViewer()
			}
			return true
		}
		return false
	})
	root.AddController(keys)

	renderViewer()
	t.viewer = root
	ov.AddOverlay(root)
}
