package gtkui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	glibv2 "github.com/diamondburned/gotk4/pkg/glib/v2"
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
	iconMediaHubDoc     = iconDef{24, "M14 2H6c-1.1 0-2 .9-2 2v16c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2V8l-6-6zm4 18H6V4h7v5h5v11z"}
	iconMediaHubPlay    = iconDef{24, "M8 5v14l11-7z"}
	iconMediaSort       = iconDef{24, "M4 18a.97.97 0 0 1-.71-.29A.97.97 0 0 1 3 17c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29h4c.28 0 .52.1.71.29.2.19.29.43.29.71 0 .28-.1.52-.29.71A.94.94 0 0 1 8 18H4Zm0-5a.97.97 0 0 1-.71-.29A.97.97 0 0 1 3 12c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29h10c.28 0 .52.1.71.29.2.19.29.43.29.71 0 .28-.1.52-.29.71A.94.94 0 0 1 14 13H4Zm0-5a.97.97 0 0 1-.71-.29A.97.97 0 0 1 3 7c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29h16c.28 0 .52.1.71.29.2.19.29.43.29.71 0 .28-.1.52-.29.71A.94.94 0 0 1 20 8H4Z"}
	iconMediaCheck      = iconDef{24, "m10.6 13.4-2.15-2.15a.95.95 0 0 0-.7-.28.95.95 0 0 0-.97.97c0 .3.09.53.27.71L9.9 15.5a.96.96 0 0 0 1.4 0l5.65-5.65a.95.95 0 0 0 .28-.7.95.95 0 0 0-.98-.97.96.96 0 0 0-.7.27L10.6 13.4ZM5 21c-.55 0-1.02-.2-1.41-.59-.4-.39-.59-.86-.59-1.41V5c0-.55.2-1.02.59-1.41C3.98 3.19 4.45 3 5 3h14c.55 0 1.02.2 1.41.59.4.39.59.86.59 1.41v14c0 .55-.2 1.02-.59 1.41-.39.4-.86.59-1.41.59H5Zm0-2h14V5H5v14Z"}
	iconMediaChevronDn  = iconDef{24, "M7.41 8.59 12 13.17l4.59-4.58L18 10l-6 6-6-6 1.41-1.41z"}
	iconMediaChat       = iconDef{24, "M3 9 .94 5.53A1 1 0 0 1 1.79 4h17.54C20.81 4 22 5.2 22 6.67v10.66c0 1.48-1.2 2.67-2.67 2.67H5.67A2.67 2.67 0 0 1 3 17.33V9Zm2-.55L3.53 6h15.8c.37 0 .67.3.67.67v10.66c0 .37-.3.67-.67.67H5.67a.67.67 0 0 1-.67-.67V8.45ZM7 10a1 1 0 0 1 1-1h9a1 1 0 1 1 0 2H8a1 1 0 0 1-1-1Zm0 4a1 1 0 0 1 1-1h6a1 1 0 1 1 0 2H8a1 1 0 0 1-1-1Z"}
	iconMediaStar       = iconDef{24, "M12 17.27 18.18 21l-1.64-7.03L22 9.24l-7.19-.62L12 2 9.19 8.62 2 9.24l5.45 4.73L5.82 21 12 17.27Z"}
	iconMediaForward    = iconDef{24, "M19.18 11 15.3 7.12a.97.97 0 0 1-.3-.7c0-.28.1-.52.3-.72.2-.18.44-.28.71-.28.28 0 .5.1.69.28l4.6 4.6c.1.1.17.2.21.32a1.2 1.2 0 0 1 0 .76.88.88 0 0 1-.21.32l-4.6 4.6a.9.9 0 0 1-.7.29c-.27-.01-.5-.1-.7-.29a1 1 0 0 1-.31-.7.87.87 0 0 1 .29-.7l3.9-3.9Zm-6 1H7c-.83 0-1.54.3-2.13.88A2.9 2.9 0 0 0 4 15v3c0 .28-.1.52-.29.71A.94.94 0 0 1 3 19a.97.97 0 0 1-.71-.29A.97.97 0 0 1 2 18v-3c0-1.38.49-2.56 1.46-3.54A4.82 4.82 0 0 1 7 10h6.18L10.3 7.12a.97.97 0 0 1-.3-.7c0-.28.1-.52.3-.72.2-.18.44-.28.71-.28.28 0 .5.1.69.28l4.6 4.6c.1.1.17.2.21.32a1.2 1.2 0 0 1 0 .76.88.88 0 0 1-.21.32l-4.6 4.6a.9.9 0 0 1-.7.29c-.27-.01-.5-.1-.7-.29a1 1 0 0 1-.31-.7.87.87 0 0 1 .29-.7l2.9-2.9Z"}
	iconMediaDL         = iconDef{24, "M12 15.57a1.1 1.1 0 0 1-.38-.06.88.88 0 0 1-.32-.21l-3.6-3.6a.92.92 0 0 1-.29-.7 1.03 1.03 0 0 1 1-1.01c.28-.01.52.08.71.29L11 12.14V5c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29.28 0 .52.1.71.29.2.19.29.43.29.71v7.15l1.88-1.88c.2-.2.43-.3.7-.28a1.02 1.02 0 0 1 1 1.01c.02.27-.08.5-.28.7l-3.6 3.6a.8.8 0 0 1-.32.21 1.1 1.1 0 0 1-.38.06ZM6 20c-.55 0-1.02-.2-1.41-.59-.4-.39-.59-.86-.59-1.41v-2c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29.28 0 .52.1.71.29.2.19.29.43.29.71v2h12v-2c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29.28 0 .52.1.71.29.2.19.29.43.29.71v2c0 .55-.2 1.02-.59 1.41-.39.4-.86.59-1.41.59H6Z"}
	iconMediaHubDelete  = iconDef{24, "M6 19c0 1.1.9 2 2 2h8c1.1 0 2-.9 2-2V7H6v12zM19 4h-3.5l-1-1h-5l-1 1H5v2h14V4z"}
	iconMediaHubOpenExt = iconDef{24, "M19 19H5V5h7V3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14c1.1 0 2-.9 2-2v-7h-2v7zM14 3v2h3.59l-9.83 9.83 1.41 1.41L19 6.41V10h2V3h-7z"}
)

const (
	mediaFilterAll     = "all"
	mediaFilterPhotos  = "photos"
	mediaFilterVideos  = "videos"
	mediaFilterGIFs    = "gifs"
	mediaFilterMine    = "mine"
	mediaFilterOthers  = "others"
	mediaFilterStarred = "starred"
)

const (
	mediaSortNewest  = "newest"
	mediaSortOldest  = "oldest"
	mediaSortLargest = "largest"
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
	sortMode   string
	filter     string
	query      string
	selectMode bool
	selected   map[string]bool
	msgs       []model.Message
	hasMore    bool
	loading    bool

	scrim      *gtk.Box
	card       *gtk.Box
	win        *gtk.Window
	ov         *gtk.Overlay
	winKeys    *gtk.EventControllerKey
	scrimKeys  *gtk.EventControllerKey
	winSignals []glib.SignalHandle
	prevFocus  *gtk.Widget
	savedFocus []pollFocusSave

	tabButtons   map[model.GalleryKind]*gtk.Button
	bodyStack    *gtk.Stack
	grid         *gtk.FlowBox
	list         *gtk.Box
	moreBtn      *gtk.Button
	emptyLbl     *gtk.Label
	toolbar      *gtk.Box
	searchBox    *gtk.Entry
	sortBtn      *gtk.Button
	sortPop      *gtk.Popover
	sortChecks   map[string]*gtk.Label
	selectBtn    *gtk.Button
	filterBtns   map[string]*gtk.Button
	selBar       *gtk.Box
	selCount     *gtk.Label
	selAllBtn    *gtk.Button
	selDLBtn     *gtk.Button
	selStarBtn   *gtk.Button
	selFwdBtn    *gtk.Button
	selDelBtn    *gtk.Button
	drawerInfo   *gtk.Label
	viewer       *gtk.Box
	chatNames    map[string]string
	loadedChatNm bool
}

func newMediaHubTab(h *Host) *mediaHubTab {
	t := &mediaHubTab{
		h:          h,
		kind:       model.GalleryMedia,
		sortMode:   mediaSortNewest,
		filter:     mediaFilterAll,
		selected:   make(map[string]bool),
		tabButtons: make(map[model.GalleryKind]*gtk.Button),
		filterBtns: make(map[string]*gtk.Button),
		sortChecks: make(map[string]*gtk.Label),
		chatNames:  make(map[string]string),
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
	t.closeOverlay()
}

func (t *mediaHubTab) Filter(q string) {
	t.query = strings.TrimSpace(q)
	if t.searchBox != nil && t.searchBox.Text() != q {
		t.searchBox.SetText(q)
	}
	t.render()
}

// --- Dedicated 88% Overlay on pollRootOverlay (allows Forward / Confirm dialogs above it) ---

func (t *mediaHubTab) openOverlay() {
	if t.h == nil || t.scrim != nil {
		return
	}
	ov := pollRootOverlay(t.h)
	win := t.h.Window()
	if ov == nil || win == nil {
		return
	}

	t.ov = ov
	t.win = win
	t.card = t.buildOverlayCard()
	t.card.SetHExpand(true)
	t.card.SetVExpand(true)
	t.card.SetHAlign(gtk.AlignFill)
	t.card.SetVAlign(gtk.AlignFill)

	scrim := gtk.NewBox(gtk.OrientationVertical, 0)
	scrim.AddCSSClass("poll-modal-scrim")
	scrim.AddCSSClass("media-hub-scrim")
	scrim.SetHExpand(true)
	scrim.SetVExpand(true)
	scrim.Append(t.card)
	t.scrim = scrim

	t.applyOverlaySize()
	onResize := func() {
		t.applyOverlaySize()
		glibv2.IdleAdd(func() {
			if t.scrim != nil {
				t.applyOverlaySize()
			}
		})
	}
	for _, prop := range []string{"default-width", "default-height", "maximized", "fullscreened"} {
		t.winSignals = append(t.winSignals, win.NotifyProperty(prop, onResize))
	}

	click := gtk.NewGestureClick()
	click.ConnectPressed(func(_ int, x, y float64) {
		if t.scrim == nil || t.card == nil {
			return
		}
		picked := t.scrim.Pick(x, y, gtk.PickDefault)
		if picked == nil || pollSameWidget(picked, t.scrim) {
			t.closeOverlay()
		}
	})
	scrim.AddController(click)

	t.scrimKeys = gtk.NewEventControllerKey()
	t.scrimKeys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		return t.handleKey(keyval, state)
	})
	scrim.AddController(t.scrimKeys)

	t.winKeys = gtk.NewEventControllerKey()
	t.winKeys.SetPropagationPhase(gtk.PhaseCapture)
	t.winKeys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		// Let viewer or child dialogs (Forward, Confirm) handle their own keys.
		if t.viewer != nil || t.hasModalAbove() {
			return false
		}
		if t.focusInside() {
			return false
		}
		if keyval == gdk.KEY_Escape {
			return t.handleEscape()
		}
		if keyval == gdk.KEY_Tab || keyval == gdk.KEY_ISO_Left_Tab || keyval == gdk.KEY_KP_Tab {
			t.card.ChildFocus(gtk.DirTabForward)
			return true
		}
		return false
	})
	win.AddController(t.winKeys)

	if f := win.Focus(); f != nil {
		t.prevFocus = gtk.BaseWidget(f)
	}
	t.savedFocus = t.savedFocus[:0]
	for c := ov.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		w := gtk.BaseWidget(c)
		t.savedFocus = append(t.savedFocus, pollFocusSave{w, w.CanFocus()})
		w.SetCanFocus(false)
	}

	ov.AddOverlay(scrim)
	t.card.GrabFocus()
	t.loadChatNames()

	if len(t.msgs) == 0 && !t.loading {
		t.load(true)
	} else {
		t.render()
	}
}

func (t *mediaHubTab) hasModalAbove() bool {
	if t.h == nil {
		return false
	}
	if forwardStateOf(t.h).dialog != nil {
		return true
	}
	if hubOf(t.h).confirm != nil {
		return true
	}
	if pollStateOf(t.h).modal != nil {
		return true
	}
	return false
}

func (t *mediaHubTab) focusInside() bool {
	if t.win == nil || t.scrim == nil {
		return false
	}
	f := t.win.Focus()
	if f == nil {
		return false
	}
	w := gtk.BaseWidget(f)
	return pollSameWidget(w, t.scrim) || w.IsAncestor(t.scrim)
}

func (t *mediaHubTab) handleKey(keyval uint, state gdk.ModifierType) bool {
	if t.viewer != nil || t.hasModalAbove() {
		return false
	}
	if keyval == gdk.KEY_Escape {
		return t.handleEscape()
	}
	if state&(gdk.ControlMask|gdk.AltMask|gdk.SuperMask) != 0 {
		return false
	}
	return false
}

func (t *mediaHubTab) handleEscape() bool {
	if t.selectMode {
		t.setSelectMode(false)
		return true
	}
	t.closeOverlay()
	return true
}

func (t *mediaHubTab) applyOverlaySize() {
	if t.card == nil || t.win == nil {
		return
	}
	w := t.win.Width()
	h := t.win.Height()
	if w <= 0 {
		w = 1200
	}
	if h <= 0 {
		h = 800
	}
	// Target 88% of window width and height (6% margin on each side).
	mx := max(16, (w*6)/100)
	my := max(16, (h*6)/100)
	t.card.SetMarginStart(mx)
	t.card.SetMarginEnd(mx)
	t.card.SetMarginTop(my)
	t.card.SetMarginBottom(my)
}

func (t *mediaHubTab) closeOverlay() {
	if t.scrim == nil {
		return
	}
	t.closeViewer()
	if t.sortPop != nil {
		t.sortPop.Popdown()
		t.sortPop.Unparent()
		t.sortPop = nil
	}
	if t.win != nil {
		for _, h := range t.winSignals {
			t.win.HandlerDisconnect(h)
		}
		t.winSignals = nil
		if t.winKeys != nil {
			t.win.RemoveController(t.winKeys)
			t.winKeys = nil
		}
	}
	if t.ov != nil {
		t.ov.RemoveOverlay(t.scrim)
	}
	for _, s := range t.savedFocus {
		s.w.SetCanFocus(s.canFocus)
	}
	t.savedFocus = nil
	if p := t.prevFocus; p != nil && p.Root() != nil && p.IsVisible() {
		p.GrabFocus()
	}
	t.prevFocus = nil
	t.scrim = nil
	t.card = nil
	t.ov = nil
	t.win = nil
}

func (t *mediaHubTab) loadChatNames() {
	if t.loadedChatNm || t.h == nil {
		return
	}
	t.loadedChatNm = true
	b, c := t.h.Backend(), t.h.Context()
	go func() {
		chats, err := b.ListChats(ctxOf(c))
		if err != nil {
			return
		}
		names := make(map[string]string, len(chats))
		for _, ch := range chats {
			names[ch.ID] = forwardChatName(ch)
		}
		glibv2.IdleAdd(func() {
			for k, v := range names {
				t.chatNames[k] = v
			}
			if t.scrim != nil {
				t.render()
			}
		})
	}()
}

func (t *mediaHubTab) buildOverlayCard() *gtk.Box {
	card := gtk.NewBox(gtk.OrientationVertical, 0)
	card.AddCSSClass("media-hub-modal-card")
	card.SetCanFocus(true)

	// Top Header matching WhatsApp Web media-hub-modal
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
	clear(t.tabButtons)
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
	setAccessibleLabel(searchToggle, i18n.T("Search"))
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
	sortBtn.SetTooltipText(t.sortTooltip())
	setAccessibleLabel(sortBtn, i18n.T("Sort"))
	sortBtn.SetCursorFromName("pointer")
	t.sortBtn = sortBtn
	t.sortPop = t.buildSortPopover(sortBtn)
	sortBtn.ConnectClicked(func() {
		t.updateSortChecks()
		showPopover(t.sortPop)
	})
	actions.Append(sortBtn)

	selBtn := gtk.NewButton()
	selBtn.AddCSSClass("header-button")
	selBtn.SetChild(newIcon(iconMediaCheck, 20, ""))
	selBtn.SetTooltipText(i18n.T("Select"))
	setAccessibleLabel(selBtn, i18n.T("Select"))
	selBtn.SetCursorFromName("pointer")
	if t.selectMode {
		selBtn.AddCSSClass("media-hub-action-active")
	}
	selBtn.ConnectClicked(func() { t.setSelectMode(!t.selectMode) })
	t.selectBtn = selBtn
	actions.Append(selBtn)

	closeBtn := gtk.NewButton()
	closeBtn.AddCSSClass("header-button")
	closeBtn.SetChild(newIcon(iconSidePanelClose, 20, ""))
	closeBtn.SetTooltipText(i18n.T("Close"))
	setAccessibleLabel(closeBtn, i18n.T("Close"))
	closeBtn.SetCursorFromName("pointer")
	closeBtn.ConnectClicked(func() { t.closeOverlay() })
	actions.Append(closeBtn)

	header.Append(actions)
	card.Append(header)

	// Toolbar: Search + Filter chips
	toolbar := gtk.NewBox(gtk.OrientationHorizontal, 8)
	toolbar.AddCSSClass("media-hub-toolbar")

	search := gtk.NewEntry()
	search.AddCSSClass("media-hub-search")
	search.SetPlaceholderText(i18n.T("Search sender, caption, filename, URL, or chat…"))
	search.SetText(t.query)
	search.SetHExpand(true)
	search.ConnectChanged(func() {
		t.query = strings.TrimSpace(search.Text())
		t.render()
	})
	t.searchBox = search
	toolbar.Append(search)

	chipsRow := gtk.NewBox(gtk.OrientationHorizontal, 6)
	clear(t.filterBtns)
	filters := []struct{ id, label string }{
		{mediaFilterAll, "All"},
		{mediaFilterPhotos, "Photos"},
		{mediaFilterVideos, "Videos"},
		{mediaFilterGIFs, "GIFs"},
		{mediaFilterMine, "From me"},
		{mediaFilterOthers, "From others"},
		{mediaFilterStarred, "Starred"},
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
		chipsRow.Append(fb)
	}
	toolbar.Append(chipsRow)
	t.toolbar = toolbar
	t.syncFilterChipVisibility()
	card.Append(toolbar)

	// Multi-select bulk action bar
	selBar := gtk.NewBox(gtk.OrientationHorizontal, 8)
	selBar.AddCSSClass("media-hub-selbar")
	selBar.SetVisible(t.selectMode)

	selCount := gtk.NewLabel("")
	selCount.AddCSSClass("media-hub-title")
	selCount.SetXAlign(0)
	selCount.SetHExpand(true)
	t.selCount = selCount
	selBar.Append(selCount)

	selAllBtn := gtk.NewButtonWithLabel(i18n.T("Select all"))
	selAllBtn.AddCSSClass("media-hub-chip")
	selAllBtn.SetCursorFromName("pointer")
	selAllBtn.ConnectClicked(func() { t.toggleSelectAll() })
	t.selAllBtn = selAllBtn
	selBar.Append(selAllBtn)

	selDLBtn := gtk.NewButtonWithLabel(i18n.T("Download"))
	selDLBtn.AddCSSClass("media-hub-chip")
	selDLBtn.SetCursorFromName("pointer")
	selDLBtn.ConnectClicked(func() { t.bulkDownload() })
	t.selDLBtn = selDLBtn
	selBar.Append(selDLBtn)

	selStarBtn := gtk.NewButtonWithLabel(i18n.T("Star"))
	selStarBtn.AddCSSClass("media-hub-chip")
	selStarBtn.SetCursorFromName("pointer")
	selStarBtn.ConnectClicked(func() { t.bulkStar() })
	t.selStarBtn = selStarBtn
	selBar.Append(selStarBtn)

	selFwdBtn := gtk.NewButtonWithLabel(i18n.T("Forward"))
	selFwdBtn.AddCSSClass("media-hub-chip")
	selFwdBtn.SetCursorFromName("pointer")
	selFwdBtn.ConnectClicked(func() { t.bulkForward() })
	t.selFwdBtn = selFwdBtn
	selBar.Append(selFwdBtn)

	selDelBtn := gtk.NewButtonWithLabel(i18n.T("Delete"))
	selDelBtn.AddCSSClass("media-hub-chip")
	selDelBtn.AddCSSClass("danger")
	selDelBtn.SetCursorFromName("pointer")
	selDelBtn.ConnectClicked(func() { t.bulkDelete() })
	t.selDelBtn = selDelBtn
	selBar.Append(selDelBtn)

	doneSel := gtk.NewButtonWithLabel(i18n.T("Done"))
	doneSel.AddCSSClass("media-hub-chip")
	doneSel.AddCSSClass("active")
	doneSel.SetCursorFromName("pointer")
	doneSel.ConnectClicked(func() { t.setSelectMode(false) })
	selBar.Append(doneSel)

	t.selBar = selBar
	t.updateSelBar()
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
	t.grid.AddCSSClass("media-hub-grid")
	t.grid.SetSelectionMode(gtk.SelectionNone)
	t.grid.SetColumnSpacing(10)
	t.grid.SetRowSpacing(10)
	t.grid.SetHomogeneous(true)
	t.grid.SetMinChildrenPerLine(3)
	t.grid.SetMaxChildrenPerLine(8)
	t.grid.SetVAlign(gtk.AlignStart)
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

func (t *mediaHubTab) buildSortPopover(parent gtk.Widgetter) *gtk.Popover {
	pop := guardPopover(gtk.NewPopover())
	pop.SetHasArrow(false)
	pop.SetParent(parent)

	box := gtk.NewBox(gtk.OrientationVertical, 2)
	box.AddCSSClass("media-hub-popover-list")
	clear(t.sortChecks)

	opts := []struct{ id, label string }{
		{mediaSortNewest, "Newest first"},
		{mediaSortOldest, "Oldest first"},
		{mediaSortLargest, "Largest first"},
	}
	for _, o := range opts {
		oid := o.id
		btn := gtk.NewButton()
		btn.AddCSSClass("media-hub-menu-item")
		btn.SetCursorFromName("pointer")
		row := gtk.NewBox(gtk.OrientationHorizontal, 8)
		lbl := gtk.NewLabel(i18n.T(o.label))
		lbl.SetXAlign(0)
		lbl.SetHExpand(true)
		chk := gtk.NewLabel("✓")
		chk.SetVisible(oid == t.sortMode)
		t.sortChecks[oid] = chk
		row.Append(lbl)
		row.Append(chk)
		btn.SetChild(row)
		btn.ConnectClicked(func() {
			t.sortMode = oid
			pop.Popdown()
			t.updateSortChecks()
			if t.sortBtn != nil {
				t.sortBtn.SetTooltipText(t.sortTooltip())
			}
			t.render()
		})
		box.Append(btn)
	}
	pop.SetChild(box)
	return pop
}

func (t *mediaHubTab) updateSortChecks() {
	for id, lbl := range t.sortChecks {
		lbl.SetVisible(id == t.sortMode)
	}
}

func (t *mediaHubTab) sortTooltip() string {
	switch t.sortMode {
	case mediaSortOldest:
		return i18n.T("Sort: Oldest first")
	case mediaSortLargest:
		return i18n.T("Sort: Largest first")
	default:
		return i18n.T("Sort: Newest first")
	}
}

func (t *mediaHubTab) syncFilterChipVisibility() {
	isMedia := t.kind == model.GalleryMedia
	for _, fid := range []string{mediaFilterPhotos, mediaFilterVideos, mediaFilterGIFs} {
		if btn, ok := t.filterBtns[fid]; ok {
			btn.SetVisible(isMedia)
		}
	}
	if !isMedia && (t.filter == mediaFilterPhotos || t.filter == mediaFilterVideos || t.filter == mediaFilterGIFs) {
		t.filter = mediaFilterAll
		for k, b := range t.filterBtns {
			if k == mediaFilterAll {
				b.AddCSSClass("active")
			} else {
				b.RemoveCSSClass("active")
			}
		}
	}
}

func (t *mediaHubTab) setSelectMode(on bool) {
	t.selectMode = on
	if !on {
		clear(t.selected)
	}
	if t.selectBtn != nil {
		if on {
			t.selectBtn.AddCSSClass("media-hub-action-active")
		} else {
			t.selectBtn.RemoveCSSClass("media-hub-action-active")
		}
	}
	if t.selBar != nil {
		t.selBar.SetVisible(on)
	}
	t.updateSelBar()
	t.render()
}

func (t *mediaHubTab) selectedMessages() []model.Message {
	if len(t.selected) == 0 {
		return nil
	}
	out := make([]model.Message, 0, len(t.selected))
	for _, m := range t.msgs {
		if t.selected[m.ID] {
			out = append(out, m)
		}
	}
	return out
}

func (t *mediaHubTab) toggleSelectAll() {
	items := t.filteredMsgs()
	if len(items) == 0 {
		return
	}
	allSelected := true
	for _, m := range items {
		if !t.selected[m.ID] {
			allSelected = false
			break
		}
	}
	if allSelected {
		clear(t.selected)
	} else {
		for _, m := range items {
			t.selected[m.ID] = true
		}
	}
	t.updateSelBar()
	t.render()
}

func (t *mediaHubTab) updateSelBar() {
	n := len(t.selected)
	if t.selCount != nil {
		if n == 1 {
			t.selCount.SetText(i18n.T("1 selected"))
		} else {
			t.selCount.SetText(fmt.Sprintf(i18n.T("%d selected"), n))
		}
	}
	if t.selAllBtn != nil {
		items := t.filteredMsgs()
		allSelected := len(items) > 0
		for _, m := range items {
			if !t.selected[m.ID] {
				allSelected = false
				break
			}
		}
		if allSelected {
			t.selAllBtn.SetLabel(i18n.T("Clear"))
		} else {
			t.selAllBtn.SetLabel(i18n.T("Select all"))
		}
	}
	hasSel := n > 0
	if t.selDLBtn != nil {
		t.selDLBtn.SetVisible(t.kind == model.GalleryMedia || t.kind == model.GalleryDocs)
		t.selDLBtn.SetSensitive(hasSel)
	}
	if t.selStarBtn != nil {
		canUseStar := starrerOf(t.h) != nil
		t.selStarBtn.SetVisible(canUseStar)
		t.selStarBtn.SetSensitive(hasSel)
		if hasSel {
			sel := t.selectedMessages()
			anyUnstarred := slices.ContainsFunc(sel, func(m model.Message) bool { return !m.Starred })
			if anyUnstarred {
				t.selStarBtn.SetLabel(i18n.T("Star"))
			} else {
				t.selStarBtn.SetLabel(i18n.T("Unstar"))
			}
		} else {
			t.selStarBtn.SetLabel(i18n.T("Star"))
		}
	}
	if t.selFwdBtn != nil {
		t.selFwdBtn.SetVisible(forwarderOf(t.h) != nil)
		t.selFwdBtn.SetSensitive(hasSel)
	}
	if t.selDelBtn != nil {
		t.selDelBtn.SetVisible(messageActionsOf(t.h) != nil)
		t.selDelBtn.SetSensitive(hasSel)
	}
}

func (t *mediaHubTab) bulkDownload() {
	sel := t.selectedMessages()
	if len(sel) == 0 || t.h == nil {
		return
	}
	saved := 0
	for _, m := range sel {
		if m.Kind == model.KindImage || m.Kind == model.KindVideo || m.Kind == model.KindDocument || m.Media != nil {
			if saveMediaToDownloads(t.h, model.Chat{ID: m.ChatID}, m) {
				saved++
			}
		}
	}
	if saved == 0 {
		t.h.Toast(i18n.T("No downloadable items selected"))
		return
	}
	if saved == 1 {
		t.h.Toast(i18n.T("Saving 1 item to Downloads…"))
	} else {
		t.h.Toast(fmt.Sprintf(i18n.T("Saving %d items to Downloads…"), saved))
	}
}

func (t *mediaHubTab) bulkStar() {
	sel := t.selectedMessages()
	if len(sel) == 0 || starrerOf(t.h) == nil {
		return
	}
	target := slices.ContainsFunc(sel, func(m model.Message) bool { return !m.Starred })
	changed := 0
	for _, m := range sel {
		if target && !canStar(m) {
			continue
		}
		setStar(t.h, m.ChatID, m, target)
		t.setLocalStar(m.ID, target)
		changed++
	}
	if changed > 0 {
		t.updateSelBar()
		t.render()
	}
}

func (t *mediaHubTab) setLocalStar(msgID string, starred bool) {
	for i := range t.msgs {
		if t.msgs[i].ID == msgID {
			t.msgs[i].Starred = starred
		}
	}
}

func (t *mediaHubTab) bulkForward() {
	sel := t.selectedMessages()
	if len(sel) == 0 || t.h == nil {
		return
	}
	if len(sel) > 1 {
		t.h.Toast(i18n.T("Select one item at a time to forward"))
		return
	}
	m := sel[0]
	openForwardDialog(t.h, model.Chat{ID: m.ChatID}, m)
}

func (t *mediaHubTab) bulkDelete() {
	sel := t.selectedMessages()
	if len(sel) == 0 || t.h == nil {
		return
	}
	ma := messageActionsOf(t.h)
	if ma == nil {
		t.h.Toast(i18n.T("Delete is not available on this backend"))
		return
	}
	title := i18n.T("Delete selected message?")
	if len(sel) > 1 {
		title = fmt.Sprintf(i18n.T("Delete %d selected messages?"), len(sel))
	}
	showConfirm(t.h, confirmSpec{
		Title:       title,
		Body:        i18n.T("Selected messages will be deleted for you."),
		Confirm:     i18n.T("Delete for me"),
		Danger:      true,
		SafeDefault: true,
	}, func(ok, _ bool) {
		if !ok {
			return
		}
		byChat := make(map[string][]string)
		for _, m := range sel {
			if m.ChatID == "" || m.ID == "" {
				continue
			}
			byChat[m.ChatID] = append(byChat[m.ChatID], m.ID)
		}
		c := t.h.Context()
		go func() {
			var deleted []string
			var firstErr error
			for chatID, ids := range byChat {
				ctx, cancel := context.WithTimeout(ctxOf(c), deleteTimeout)
				err := ma.DeleteForMe(ctx, chatID, ids)
				cancel()
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				deleted = append(deleted, ids...)
			}
			glibv2.IdleAdd(func() {
				if len(deleted) > 0 {
					delSet := make(map[string]bool, len(deleted))
					for _, id := range deleted {
						delSet[id] = true
						delete(t.selected, id)
					}
					t.msgs = slices.DeleteFunc(t.msgs, func(m model.Message) bool {
						return delSet[m.ID]
					})
					t.updateSelBar()
					t.render()
				}
				if firstErr != nil {
					t.h.Toast(deleteForMeErrorText(firstErr))
				}
			})
		}()
	})
}

func (t *mediaHubTab) switchKind(k model.GalleryKind) {
	if t.kind == k && len(t.msgs) > 0 {
		return
	}
	t.kind = k
	clear(t.selected)
	for kk, btn := range t.tabButtons {
		if kk == k {
			btn.AddCSSClass("active")
		} else {
			btn.RemoveCSSClass("active")
		}
	}
	t.syncFilterChipVisibility()
	t.updateSelBar()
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
		glibv2.IdleAdd(func() {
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
			t.updateSelBar()
			t.render()
		})
	}()
}

func (t *mediaHubTab) filteredMsgs() []model.Message {
	q := strings.ToLower(t.query)
	out := make([]model.Message, 0, len(t.msgs))
	for _, m := range t.msgs {
		isGIF := m.Kind == model.KindVideo && m.Media != nil && m.Media.GIF
		switch t.filter {
		case mediaFilterPhotos:
			if t.kind == model.GalleryMedia && m.Kind != model.KindImage {
				continue
			}
		case mediaFilterVideos:
			if t.kind == model.GalleryMedia && (m.Kind != model.KindVideo || isGIF) {
				continue
			}
		case mediaFilterGIFs:
			if t.kind == model.GalleryMedia && !isGIF {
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
		case mediaFilterStarred:
			if !m.Starred {
				continue
			}
		}
		if q != "" {
			var b strings.Builder
			b.WriteString(m.SenderName)
			b.WriteByte(' ')
			b.WriteString(m.Text)
			b.WriteByte(' ')
			b.WriteString(m.ChatID)
			if cn := t.chatNames[m.ChatID]; cn != "" {
				b.WriteByte(' ')
				b.WriteString(cn)
			}
			if m.FileName != "" {
				b.WriteByte(' ')
				b.WriteString(m.FileName)
			}
			if m.Media != nil && m.Media.FileName != "" {
				b.WriteByte(' ')
				b.WriteString(m.Media.FileName)
			}
			if link, _, ok := galleryLink(m); ok {
				b.WriteByte(' ')
				b.WriteString(link)
			}
			if m.LinkPreview != nil {
				b.WriteByte(' ')
				b.WriteString(m.LinkPreview.URL)
				b.WriteByte(' ')
				b.WriteString(m.LinkPreview.Title)
			}
			if !strings.Contains(strings.ToLower(b.String()), q) {
				continue
			}
		}
		out = append(out, m)
	}

	switch t.sortMode {
	case mediaSortOldest:
		slices.Reverse(out)
	case mediaSortLargest:
		slices.SortStableFunc(out, func(a, b model.Message) int {
			var sa, sb int64
			if a.Media != nil {
				sa = a.Media.Size
			}
			if b.Media != nil {
				sb = b.Media.Size
			}
			if sa > sb {
				return -1
			}
			if sa < sb {
				return 1
			}
			return b.At.Compare(a.At)
		})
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
		if t.query != "" || t.filter != mediaFilterAll {
			t.emptyLbl.SetText(i18n.T("No matching items found"))
		} else {
			t.emptyLbl.SetText(galleryEmptyText(t.kind))
		}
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

func (t *mediaHubTab) displaySender(m model.Message) string {
	if s := strings.TrimSpace(m.SenderName); s != "" {
		return s
	}
	if m.FromMe {
		return i18n.T("You")
	}
	if cn := t.chatNames[m.ChatID]; cn != "" {
		return cn
	}
	if !m.At.IsZero() {
		return m.At.Local().Format("2 Jan")
	}
	return m.ChatID
}

func (t *mediaHubTab) buildItemMenuPopover(parent gtk.Widgetter, m model.Message, includeOpenLink bool, link string) *gtk.Popover {
	pop := guardPopover(gtk.NewPopover())
	pop.SetHasArrow(false)
	pop.SetParent(parent)

	box := gtk.NewBox(gtk.OrientationVertical, 2)
	box.AddCSSClass("media-hub-popover-list")

	addItem := func(ic iconDef, label string, fn func()) {
		btn := gtk.NewButton()
		btn.AddCSSClass("media-hub-menu-item")
		btn.SetCursorFromName("pointer")
		row := gtk.NewBox(gtk.OrientationHorizontal, 10)
		row.Append(newIcon(ic, 16, ""))
		lbl := gtk.NewLabel(i18n.T(label))
		lbl.SetXAlign(0)
		row.Append(lbl)
		btn.SetChild(row)
		btn.ConnectClicked(func() {
			pop.Popdown()
			fn()
		})
		box.Append(btn)
	}

	if includeOpenLink && link != "" {
		addItem(iconMediaHubOpenExt, "Open link", func() {
			openLink(link)
		})
	}
	addItem(iconMediaChat, "Go to message", func() {
		t.closeOverlay()
		if t.h != nil {
			t.h.JumpToMessage(m.ChatID, m.ID, nil)
		}
	})
	if starrerOf(t.h) != nil && (m.Starred || canStar(m)) {
		starLabel := "Star"
		if m.Starred {
			starLabel = "Unstar"
		}
		addItem(iconMediaStar, starLabel, func() {
			next := !m.Starred
			setStar(t.h, m.ChatID, m, next)
			t.setLocalStar(m.ID, next)
			t.updateSelBar()
			t.render()
		})
	}
	if forwarderOf(t.h) != nil {
		addItem(iconMediaForward, "Forward", func() {
			openForwardDialog(t.h, model.Chat{ID: m.ChatID}, m)
		})
	}
	if m.Kind == model.KindImage || m.Kind == model.KindVideo || m.Kind == model.KindDocument || m.Media != nil {
		addItem(iconMediaDL, "Download", func() {
			saveMediaToDownloads(t.h, model.Chat{ID: m.ChatID}, m)
		})
	}

	pop.SetChild(box)
	return pop
}

func (t *mediaHubTab) newMediaTile(items []model.Message, idx int, m model.Message) gtk.Widgetter {
	frame := gtk.NewAspectFrame(0.5, 0.5, 1.0, false)
	frame.AddCSSClass("media-hub-tile-frame")
	if t.selected[m.ID] {
		frame.AddCSSClass("selected")
	}

	ov := gtk.NewOverlay()
	ov.SetHExpand(true)
	ov.SetVExpand(true)

	btn := gtk.NewButton()
	btn.AddCSSClass("media-hub-tile")
	btn.SetCursorFromName("pointer")
	btn.SetHExpand(true)
	btn.SetVExpand(true)

	if m.Media != nil && m.Media.ThumbPath != "" {
		pic := gtk.NewPictureForFilename(m.Media.ThumbPath)
		pic.SetContentFit(gtk.ContentFitCover)
		pic.SetCanShrink(true)
		pic.SetHExpand(true)
		pic.SetVExpand(true)
		btn.SetChild(pic)
	} else {
		bg := gtk.NewBox(gtk.OrientationVertical, 6)
		bg.AddCSSClass("media-hub-tile-placeholder")
		bg.SetVAlign(gtk.AlignFill)
		bg.SetHAlign(gtk.AlignFill)
		bg.SetHExpand(true)
		bg.SetVExpand(true)
		ic := railMedia
		if m.Kind == model.KindVideo {
			ic = iconMediaHubPlay
		}
		glyph := newIcon(ic, 34, "msg-action-icon")
		glyph.SetHAlign(gtk.AlignCenter)
		glyph.SetVAlign(gtk.AlignCenter)
		glyph.SetVExpand(true)
		bg.Append(glyph)
		btn.SetChild(bg)
	}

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
	ov.SetChild(btn)

	// Top-left badges: VIDEO / GIF + optional Star indicator
	isGIF := m.Kind == model.KindVideo && m.Media != nil && m.Media.GIF
	if m.Kind == model.KindVideo || m.Starred {
		badgeRow := gtk.NewBox(gtk.OrientationHorizontal, 4)
		badgeRow.AddCSSClass("media-hub-tile-badge-row")
		badgeRow.SetHAlign(gtk.AlignStart)
		badgeRow.SetVAlign(gtk.AlignStart)
		badgeRow.SetCanTarget(false)
		if isGIF {
			b := gtk.NewLabel(i18n.T("GIF"))
			b.AddCSSClass("media-hub-tile-badge")
			badgeRow.Append(b)
		} else if m.Kind == model.KindVideo {
			label := i18n.T("VIDEO")
			if dur := galleryDuration(m.Media); dur != "" {
				label = label + " · " + dur
			}
			b := gtk.NewLabel(label)
			b.AddCSSClass("media-hub-tile-badge")
			badgeRow.Append(b)
		}
		if m.Starred {
			st := newIcon(iconMediaStar, 12, "media-hub-tile-star")
			badgeRow.Append(st)
		}
		ov.AddOverlay(badgeRow)
	}

	// Top-right: checkbox circle in select mode, else chevron context menu button
	if t.selectMode {
		chk := gtk.NewLabel("")
		chk.AddCSSClass("media-hub-tile-check")
		if t.selected[m.ID] {
			chk.SetText("✓")
			chk.AddCSSClass("checked")
		}
		chk.SetHAlign(gtk.AlignEnd)
		chk.SetVAlign(gtk.AlignStart)
		chk.SetCanTarget(false)
		ov.AddOverlay(chk)
	} else {
		menuBtn := gtk.NewButton()
		menuBtn.AddCSSClass("media-hub-tile-menu-btn")
		menuBtn.SetChild(newIcon(iconMediaChevronDn, 16, ""))
		menuBtn.SetTooltipText(i18n.T("More options"))
		setAccessibleLabel(menuBtn, i18n.T("More options"))
		menuBtn.SetCursorFromName("pointer")
		menuBtn.SetHAlign(gtk.AlignEnd)
		menuBtn.SetVAlign(gtk.AlignStart)
		var pop *gtk.Popover
		menuBtn.ConnectClicked(func() {
			if pop == nil {
				pop = t.buildItemMenuPopover(menuBtn, m, false, "")
			}
			showPopover(pop)
		})
		ov.AddOverlay(menuBtn)
	}

	// Bottom gradient overlay with sender + caption
	capBox := gtk.NewBox(gtk.OrientationVertical, 1)
	capBox.AddCSSClass("media-hub-tile-caption")
	capBox.SetVAlign(gtk.AlignEnd)
	capBox.SetHAlign(gtk.AlignFill)
	capBox.SetCanTarget(false)

	sLbl := gtk.NewLabel(t.displaySender(m))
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

	frame.SetChild(ov)
	return frame
}

func (t *mediaHubTab) newListRow(m model.Message) gtk.Widgetter {
	card := gtk.NewBox(gtk.OrientationHorizontal, 6)
	card.AddCSSClass("media-hub-row-card")
	if t.selected[m.ID] {
		card.AddCSSClass("selected")
	}

	btn := gtk.NewButton()
	btn.AddCSSClass("media-hub-row")
	btn.SetCursorFromName("pointer")
	btn.SetHExpand(true)

	row := gtk.NewBox(gtk.OrientationHorizontal, 12)
	followUIScale(row, func(percent int) { row.SetSpacing(scaleSize(12, percent)) })

	if t.selectMode {
		chk := gtk.NewLabel("")
		chk.AddCSSClass("media-hub-row-check")
		chk.SetVAlign(gtk.AlignCenter)
		if t.selected[m.ID] {
			chk.SetText("✓")
			chk.AddCSSClass("checked")
		}
		row.Append(chk)
	}

	isLinks := t.kind == model.GalleryLinks
	link, host, hasLink := "", "", false
	if isLinks {
		link, host, hasLink = galleryLink(m)
	}

	// Leading icon badge
	iconBox := gtk.NewBox(gtk.OrientationVertical, 1)
	iconBox.AddCSSClass("media-hub-row-icon-box")
	iconBox.SetHAlign(gtk.AlignCenter)
	iconBox.SetVAlign(gtk.AlignCenter)
	ic := iconMediaHubDoc
	if isLinks {
		ic = iconGalleryLink
	}
	glyph := newIcon(ic, 20, "")
	glyph.SetHAlign(gtk.AlignCenter)
	iconBox.Append(glyph)
	if !isLinks {
		if ext := galleryDocExt(galleryDocName(m)); ext != "" {
			extLbl := gtk.NewLabel(ext)
			extLbl.AddCSSClass("media-hub-row-ext")
			extLbl.SetHAlign(gtk.AlignCenter)
			iconBox.Append(extLbl)
		}
	}
	row.Append(iconBox)

	// Text column
	col := gtk.NewBox(gtk.OrientationVertical, 2)
	col.SetHExpand(true)
	col.SetVAlign(gtk.AlignCenter)

	sender := t.displaySender(m)
	if !isLinks {
		name := galleryDocName(m)
		tLbl := gtk.NewLabel(name)
		tLbl.AddCSSClass("media-hub-row-title")
		tLbl.SetXAlign(0)
		tLbl.SetEllipsize(pango.EllipsizeEnd)
		col.Append(tLbl)

		meta := galleryDocSubtitle(m)
		if sender != "" {
			if meta != "" {
				meta = sender + " · " + meta
			} else {
				meta = sender
			}
		}
		mLbl := gtk.NewLabel(meta)
		mLbl.AddCSSClass("media-hub-row-meta")
		mLbl.SetXAlign(0)
		mLbl.SetEllipsize(pango.EllipsizeEnd)
		col.Append(mLbl)
	} else {
		headline := strings.TrimSpace(m.Text)
		if hasLink {
			headline = galleryLinkTitle(m, link)
		} else if headline == "" {
			headline = galleryTabLabel(t.kind)
		}
		tLbl := gtk.NewLabel(headline)
		tLbl.AddCSSClass("media-hub-row-title")
		tLbl.SetXAlign(0)
		tLbl.SetEllipsize(pango.EllipsizeEnd)
		col.Append(tLbl)

		if hasLink {
			uLbl := gtk.NewLabel(safeLinkText(link))
			uLbl.AddCSSClass("media-hub-row-url")
			uLbl.SetXAlign(0)
			uLbl.SetEllipsize(pango.EllipsizeEnd)
			col.Append(uLbl)
		}

		var metaParts []string
		if host != "" {
			metaParts = append(metaParts, host)
		}
		if sender != "" {
			metaParts = append(metaParts, sender)
		}
		if !m.At.IsZero() {
			metaParts = append(metaParts, m.At.Local().Format("2 Jan 2006"))
		}
		mLbl := gtk.NewLabel(strings.Join(metaParts, " · "))
		mLbl.AddCSSClass("media-hub-row-meta")
		mLbl.SetXAlign(0)
		mLbl.SetEllipsize(pango.EllipsizeEnd)
		col.Append(mLbl)
	}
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
		if isLinks && hasLink {
			openLink(link)
			return
		}
		if !isLinks {
			if saveMediaToDownloads(t.h, model.Chat{ID: m.ChatID}, m) {
				return
			}
		}
		t.closeOverlay()
		if t.h != nil {
			t.h.JumpToMessage(m.ChatID, m.ID, nil)
		}
	})
	card.Append(btn)

	// Right-side row actions (non-select mode)
	if !t.selectMode {
		right := gtk.NewBox(gtk.OrientationHorizontal, 2)
		right.SetVAlign(gtk.AlignCenter)

		if m.Starred {
			st := newIcon(iconMediaStar, 15, "starred-icon")
			st.SetMarginEnd(4)
			right.Append(st)
		}

		moreBtn := gtk.NewButton()
		moreBtn.AddCSSClass("header-button")
		moreBtn.SetChild(newIcon(iconMediaChevronDn, 18, ""))
		moreBtn.SetTooltipText(i18n.T("More options"))
		setAccessibleLabel(moreBtn, i18n.T("More options"))
		moreBtn.SetCursorFromName("pointer")
		var pop *gtk.Popover
		moreBtn.ConnectClicked(func() {
			if pop == nil {
				pop = t.buildItemMenuPopover(moreBtn, m, isLinks && hasLink, link)
			}
			showPopover(pop)
		})
		right.Append(moreBtn)
		card.Append(right)
	}

	return card
}
