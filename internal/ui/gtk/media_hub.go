package gtkui

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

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
	iconMediaCheckmark  = iconDef{24, "M9.55 18 3.85 12.3l1.425-1.425L9.55 15.15l9.175-9.175L20.15 7.4L9.55 18Z"}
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
	mediaSenderAll    = "all"
	mediaSenderYou    = "you"
	mediaSenderOthers = "others"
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
	h            *Host
	root         *gtk.Box // compact sidebar drawer
	kind         model.GalleryKind
	sortMode     string
	senderFilter string
	filter       string
	query        string
	searchOpen   bool
	selectMode   bool
	selected     map[string]bool
	msgs         []model.Message
	hasMore      bool
	loading      bool

	scrim      *gtk.Box
	card       *gtk.Box
	win        *gtk.Window
	ov         *gtk.Overlay
	winKeys    *gtk.EventControllerKey
	scrimKeys  *gtk.EventControllerKey
	winSignals []glib.SignalHandle
	prevFocus  *gtk.Widget
	savedFocus []pollFocusSave

	subLbl       *gtk.Label
	centerStack  *gtk.Stack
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
	sortChecks   map[string]*gtk.Box
	senderChecks map[string]*gtk.Box
	selectBtn    *gtk.Button
	selectLbl    *gtk.Label
	selectIcon   *gtk.Widget
	filterBtns   map[string]*gtk.Button
	selBar       *gtk.Box
	selSizeLbl   *gtk.Label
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
	renderGen    uint64
	thumbCache   map[string]string
	thumbMu      sync.Mutex
	thumbInFly   map[string]bool
	thumbSem     chan struct{}
}

func newMediaHubTab(h *Host) *mediaHubTab {
	t := &mediaHubTab{
		h:            h,
		kind:         model.GalleryMedia,
		sortMode:     mediaSortNewest,
		senderFilter: mediaSenderAll,
		filter:       mediaFilterAll,
		selected:     make(map[string]bool),
		tabButtons:   make(map[model.GalleryKind]*gtk.Button),
		filterBtns:   make(map[string]*gtk.Button),
		sortChecks:   make(map[string]*gtk.Box),
		senderChecks: make(map[string]*gtk.Box),
		chatNames:    make(map[string]string),
		thumbCache:   make(map[string]string),
		thumbInFly:   make(map[string]bool),
		thumbSem:     make(chan struct{}, 6),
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
	if t.searchOpen {
		t.setSearchOpen(false)
		return true
	}
	if t.selectMode {
		t.setSelectMode(false)
		return true
	}
	t.closeOverlay()
	return true
}

func (t *mediaHubTab) setSearchOpen(open bool) {
	t.searchOpen = open
	if t.centerStack != nil {
		if open {
			t.centerStack.SetVisibleChildName("search")
			if t.searchBox != nil {
				t.searchBox.GrabFocus()
			}
		} else {
			t.centerStack.SetVisibleChildName("tabs")
			if t.query != "" {
				t.query = ""
				if t.searchBox != nil {
					t.searchBox.SetText("")
				}
				t.render()
			}
		}
	}
}

func gallerySubtitleText(k model.GalleryKind) string {
	switch k {
	case model.GalleryDocs:
		return i18n.T("Docs from all chats")
	case model.GalleryLinks:
		return i18n.T("Links from all chats")
	default:
		return i18n.T("Media from all chats")
	}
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
	hSub := gtk.NewLabel(gallerySubtitleText(t.kind))
	hSub.AddCSSClass("media-hub-sub")
	hSub.SetXAlign(0)
	t.subLbl = hSub
	titleCol.Append(hTitle)
	titleCol.Append(hSub)
	header.Append(titleCol)

	// Center stack swaps between tabs and rounded Search pill (matches live WhatsApp Web).
	centerStack := gtk.NewStack()
	centerStack.SetTransitionType(gtk.StackTransitionTypeCrossfade)
	centerStack.SetTransitionDuration(140)
	centerStack.SetVAlign(gtk.AlignCenter)

	tabRow := gtk.NewBox(gtk.OrientationHorizontal, 4)
	tabRow.SetHAlign(gtk.AlignCenter)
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
	centerStack.AddNamed(tabRow, "tabs")

	searchPill := gtk.NewBox(gtk.OrientationHorizontal, 8)
	searchPill.AddCSSClass("media-hub-search-pill")
	searchPill.SetVAlign(gtk.AlignCenter)
	searchPill.SetHAlign(gtk.AlignCenter)
	searchPill.Append(newIcon(iconSearch, 18, "media-hub-search-icon"))
	search := gtk.NewEntry()
	search.AddCSSClass("media-hub-search-input")
	search.SetPlaceholderText(i18n.T("Search by sender or caption"))
	search.SetText(t.query)
	search.SetHExpand(true)
	search.SetSizeRequest(280, -1)
	search.ConnectChanged(func() {
		t.query = strings.TrimSpace(search.Text())
		t.render()
	})
	t.searchBox = search
	searchPill.Append(search)
	clearSearch := gtk.NewButton()
	clearSearch.AddCSSClass("header-button")
	clearSearch.SetChild(newIcon(iconSidePanelClose, 16, ""))
	clearSearch.SetTooltipText(i18n.T("Close search"))
	setAccessibleLabel(clearSearch, i18n.T("Close search"))
	clearSearch.SetCursorFromName("pointer")
	clearSearch.ConnectClicked(func() { t.setSearchOpen(false) })
	searchPill.Append(clearSearch)
	centerStack.AddNamed(searchPill, "search")

	if t.searchOpen || t.query != "" {
		t.searchOpen = true
		centerStack.SetVisibleChildName("search")
	} else {
		centerStack.SetVisibleChildName("tabs")
	}
	t.centerStack = centerStack
	header.Append(centerStack)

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
		t.setSearchOpen(!t.searchOpen)
	})
	actions.Append(searchToggle)

	sortBtn := gtk.NewButton()
	sortBtn.AddCSSClass("header-button")
	sortBtn.SetChild(newIcon(iconMediaSort, 20, ""))
	sortBtn.SetTooltipText(t.sortTooltip())
	setAccessibleLabel(sortBtn, i18n.T("Sort by"))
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
	selBtn.SetTooltipText(i18n.T("Select"))
	setAccessibleLabel(selBtn, i18n.T("Select"))
	selBtn.SetCursorFromName("pointer")
	selIcon := gtk.BaseWidget(newIcon(iconMediaCheck, 20, ""))
	selLbl := gtk.NewLabel(i18n.T("Cancel"))
	selLbl.AddCSSClass("media-hub-cancel-label")
	t.selectIcon = selIcon
	t.selectLbl = selLbl
	if t.selectMode {
		selBtn.AddCSSClass("media-hub-cancel-btn")
		selBtn.SetChild(selLbl)
	} else {
		selBtn.SetChild(selIcon)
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

	// Compact media-type filter chips bar (shown only on Media tab)
	toolbar := gtk.NewBox(gtk.OrientationHorizontal, 6)
	toolbar.AddCSSClass("media-hub-toolbar")

	chipsRow := gtk.NewBox(gtk.OrientationHorizontal, 6)
	clear(t.filterBtns)
	filters := []struct{ id, label string }{
		{mediaFilterAll, "All"},
		{mediaFilterPhotos, "Photos"},
		{mediaFilterVideos, "Videos"},
		{mediaFilterGIFs, "GIFs"},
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

	// Scrollable Grid / List Content
	content := gtk.NewBox(gtk.OrientationVertical, 14)
	content.SetMarginTop(12)
	content.SetMarginBottom(20)
	content.SetMarginStart(16)
	content.SetMarginEnd(16)

	t.bodyStack = gtk.NewStack()
	t.bodyStack.SetVExpand(true)

	t.grid = gtk.NewFlowBox()
	t.grid.AddCSSClass("media-hub-grid")
	t.grid.SetSelectionMode(gtk.SelectionNone)
	t.grid.SetColumnSpacing(10)
	t.grid.SetRowSpacing(10)
	t.grid.SetHomogeneous(true)
	t.grid.SetMinChildrenPerLine(3)
	t.grid.SetMaxChildrenPerLine(5)
	t.grid.SetVAlign(gtk.AlignStart)
	t.bodyStack.AddNamed(t.grid, "grid")

	t.list = gtk.NewBox(gtk.OrientationVertical, 4)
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

	// Bottom multi-select bulk action bar (matches live WhatsApp Web 05_select_mode.png).
	selBar := gtk.NewBox(gtk.OrientationHorizontal, 10)
	selBar.AddCSSClass("media-hub-selbar")
	selBar.SetVisible(t.selectMode)

	selLeft := gtk.NewBox(gtk.OrientationHorizontal, 8)
	selLeft.SetHExpand(true)
	selLeft.SetVAlign(gtk.AlignCenter)

	selDelBtn := gtk.NewButton()
	selDelBtn.AddCSSClass("media-hub-sel-icon-btn")
	selDelBtn.AddCSSClass("danger")
	selDelBtn.SetChild(newIcon(iconMediaHubDelete, 20, ""))
	selDelBtn.SetTooltipText(i18n.T("Delete"))
	setAccessibleLabel(selDelBtn, i18n.T("Delete"))
	selDelBtn.SetCursorFromName("pointer")
	selDelBtn.ConnectClicked(func() { t.bulkDelete() })
	t.selDelBtn = selDelBtn
	selLeft.Append(selDelBtn)

	selSizeLbl := gtk.NewLabel("")
	selSizeLbl.AddCSSClass("media-hub-sel-size")
	selSizeLbl.SetVAlign(gtk.AlignCenter)
	t.selSizeLbl = selSizeLbl
	selLeft.Append(selSizeLbl)

	selAllBtn := gtk.NewButtonWithLabel(i18n.T("Select all"))
	selAllBtn.AddCSSClass("media-hub-chip")
	selAllBtn.SetCursorFromName("pointer")
	selAllBtn.ConnectClicked(func() { t.toggleSelectAll() })
	t.selAllBtn = selAllBtn
	selLeft.Append(selAllBtn)
	selBar.Append(selLeft)

	selCount := gtk.NewLabel("")
	selCount.AddCSSClass("media-hub-sel-count")
	selCount.SetHAlign(gtk.AlignCenter)
	selCount.SetVAlign(gtk.AlignCenter)
	t.selCount = selCount
	selBar.Append(selCount)

	selRight := gtk.NewBox(gtk.OrientationHorizontal, 6)
	selRight.SetHExpand(true)
	selRight.SetHAlign(gtk.AlignEnd)
	selRight.SetVAlign(gtk.AlignCenter)

	selStarBtn := gtk.NewButton()
	selStarBtn.AddCSSClass("media-hub-sel-icon-btn")
	selStarBtn.SetChild(newIcon(iconMediaStar, 20, ""))
	selStarBtn.SetTooltipText(i18n.T("Star"))
	setAccessibleLabel(selStarBtn, i18n.T("Star"))
	selStarBtn.SetCursorFromName("pointer")
	selStarBtn.ConnectClicked(func() { t.bulkStar() })
	t.selStarBtn = selStarBtn
	selRight.Append(selStarBtn)

	selDLBtn := gtk.NewButton()
	selDLBtn.AddCSSClass("media-hub-sel-icon-btn")
	selDLBtn.SetChild(newIcon(iconMediaDL, 20, ""))
	selDLBtn.SetTooltipText(i18n.T("Download"))
	setAccessibleLabel(selDLBtn, i18n.T("Download"))
	selDLBtn.SetCursorFromName("pointer")
	selDLBtn.ConnectClicked(func() { t.bulkDownload() })
	t.selDLBtn = selDLBtn
	selRight.Append(selDLBtn)

	selFwdBtn := gtk.NewButton()
	selFwdBtn.AddCSSClass("media-hub-sel-fwd-btn")
	selFwdBtn.SetChild(newIcon(iconMediaForward, 20, ""))
	selFwdBtn.SetTooltipText(i18n.T("Forward"))
	setAccessibleLabel(selFwdBtn, i18n.T("Forward"))
	selFwdBtn.SetCursorFromName("pointer")
	selFwdBtn.ConnectClicked(func() { t.bulkForward() })
	t.selFwdBtn = selFwdBtn
	selRight.Append(selFwdBtn)

	selBar.Append(selRight)
	t.selBar = selBar
	t.updateSelBar()
	card.Append(selBar)

	return card
}

func (t *mediaHubTab) buildSortPopover(parent gtk.Widgetter) *gtk.Popover {
	pop := guardPopover(gtk.NewPopover())
	pop.SetHasArrow(false)
	pop.SetParent(parent)

	box := gtk.NewBox(gtk.OrientationVertical, 2)
	box.AddCSSClass("media-hub-popover-list")
	clear(t.sortChecks)
	clear(t.senderChecks)

	// Section 1: Sent by (matches live WhatsApp Web 03_sort_menu.png)
	sentHdr := gtk.NewLabel(i18n.T("Sent by"))
	sentHdr.AddCSSClass("media-hub-popover-section")
	sentHdr.SetXAlign(0)
	box.Append(sentHdr)

	senderOpts := []struct{ id, label string }{
		{mediaSenderAll, "All"},
		{mediaSenderYou, "You"},
		{mediaSenderOthers, "Others"},
	}
	for _, o := range senderOpts {
		oid := o.id
		btn := gtk.NewButton()
		btn.AddCSSClass("media-hub-menu-item")
		btn.SetCursorFromName("pointer")
		row := gtk.NewBox(gtk.OrientationHorizontal, 10)
		radio := newMediaRadio(oid == t.senderFilter)
		t.senderChecks[oid] = radio
		lbl := gtk.NewLabel(i18n.T(o.label))
		lbl.SetXAlign(0)
		lbl.SetHExpand(true)
		row.Append(radio)
		row.Append(lbl)
		btn.SetChild(row)
		btn.ConnectClicked(func() {
			t.senderFilter = oid
			pop.Popdown()
			t.updateSortChecks()
			if t.sortBtn != nil {
				t.sortBtn.SetTooltipText(t.sortTooltip())
			}
			t.render()
		})
		box.Append(btn)
	}

	sep := gtk.NewSeparator(gtk.OrientationHorizontal)
	sep.AddCSSClass("media-hub-popover-sep")
	box.Append(sep)

	// Section 2: Sort by
	sortHdr := gtk.NewLabel(i18n.T("Sort by"))
	sortHdr.AddCSSClass("media-hub-popover-section")
	sortHdr.SetXAlign(0)
	box.Append(sortHdr)

	opts := []struct{ id, label string }{
		{mediaSortNewest, "Newest"},
		{mediaSortOldest, "Oldest"},
		{mediaSortLargest, "Largest"},
	}
	for _, o := range opts {
		oid := o.id
		btn := gtk.NewButton()
		btn.AddCSSClass("media-hub-menu-item")
		btn.SetCursorFromName("pointer")
		row := gtk.NewBox(gtk.OrientationHorizontal, 10)
		radio := newMediaRadio(oid == t.sortMode)
		t.sortChecks[oid] = radio
		lbl := gtk.NewLabel(i18n.T(o.label))
		lbl.SetXAlign(0)
		lbl.SetHExpand(true)
		row.Append(radio)
		row.Append(lbl)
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

func newMediaRadio(checked bool) *gtk.Box {
	ring := gtk.NewBox(gtk.OrientationHorizontal, 0)
	ring.AddCSSClass("media-hub-radio")
	ring.SetHAlign(gtk.AlignCenter)
	ring.SetVAlign(gtk.AlignCenter)
	dot := gtk.NewBox(gtk.OrientationHorizontal, 0)
	dot.AddCSSClass("media-hub-radio-dot")
	dot.SetHAlign(gtk.AlignCenter)
	dot.SetVAlign(gtk.AlignCenter)
	dot.SetHExpand(true)
	dot.SetVExpand(true)
	dot.SetVisible(checked)
	ring.Append(dot)
	if checked {
		ring.AddCSSClass("checked")
	}
	return ring
}

func setMediaRadioChecked(ring *gtk.Box, checked bool) {
	if ring == nil {
		return
	}
	if checked {
		ring.AddCSSClass("checked")
	} else {
		ring.RemoveCSSClass("checked")
	}
	if dot := ring.FirstChild(); dot != nil {
		gtk.BaseWidget(dot).SetVisible(checked)
	}
}

func newMediaCheckbox(checked bool, class string) *gtk.Box {
	box := gtk.NewBox(gtk.OrientationHorizontal, 0)
	box.AddCSSClass(class)
	box.SetHAlign(gtk.AlignCenter)
	box.SetVAlign(gtk.AlignCenter)
	mark := newIcon(iconMediaCheckmark, 13, "")
	mark.SetHAlign(gtk.AlignCenter)
	mark.SetVAlign(gtk.AlignCenter)
	mark.SetHExpand(true)
	mark.SetVExpand(true)
	mark.SetVisible(checked)
	box.Append(mark)
	if checked {
		box.AddCSSClass("checked")
	}
	return box
}

func (t *mediaHubTab) updateSortChecks() {
	for id, ring := range t.sortChecks {
		setMediaRadioChecked(ring, id == t.sortMode)
	}
	for id, ring := range t.senderChecks {
		setMediaRadioChecked(ring, id == t.senderFilter)
	}
}

func (t *mediaHubTab) sortTooltip() string {
	switch t.sortMode {
	case mediaSortOldest:
		return i18n.T("Sort: Oldest")
	case mediaSortLargest:
		return i18n.T("Sort: Largest")
	default:
		return i18n.T("Sort: Newest")
	}
}

func (t *mediaHubTab) syncFilterChipVisibility() {
	isMedia := t.kind == model.GalleryMedia
	if t.toolbar != nil {
		t.toolbar.SetVisible(isMedia)
	}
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
			t.selectBtn.AddCSSClass("media-hub-cancel-btn")
			t.selectBtn.SetTooltipText(i18n.T("Cancel"))
			setAccessibleLabel(t.selectBtn, i18n.T("Cancel"))
			if t.selectLbl != nil {
				t.selectBtn.SetChild(t.selectLbl)
			}
		} else {
			t.selectBtn.RemoveCSSClass("media-hub-cancel-btn")
			t.selectBtn.SetTooltipText(i18n.T("Select"))
			setAccessibleLabel(t.selectBtn, i18n.T("Select"))
			if t.selectIcon != nil {
				t.selectBtn.SetChild(t.selectIcon)
			}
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
		t.selCount.SetText(fmt.Sprintf(i18n.T("%d selected"), n))
	}
	if t.selSizeLbl != nil {
		var total int64
		for _, m := range t.selectedMessages() {
			if m.Media != nil && m.Media.Size > 0 {
				total += m.Media.Size
			}
		}
		if total > 0 {
			t.selSizeLbl.SetText(formatBytes(total))
			t.selSizeLbl.SetVisible(true)
		} else {
			t.selSizeLbl.SetText("")
			t.selSizeLbl.SetVisible(false)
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
				t.selStarBtn.SetTooltipText(i18n.T("Star"))
			} else {
				t.selStarBtn.SetTooltipText(i18n.T("Unstar"))
			}
		} else {
			t.selStarBtn.SetTooltipText(i18n.T("Star"))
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

func formatBytes(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%d KB", b/(1<<10))
	default:
		return fmt.Sprintf("%d B", b)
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
	if t.subLbl != nil {
		t.subLbl.SetText(gallerySubtitleText(k))
	}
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
		switch t.senderFilter {
		case mediaSenderYou:
			if !m.FromMe {
				continue
			}
		case mediaSenderOthers:
			if m.FromMe {
				continue
			}
		}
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
	t.renderGen++
	gen := t.renderGen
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
			t.grid.Append(t.newMediaTile(items, idx, msg, gen))
		}
		t.bodyStack.SetVisibleChildName("grid")
		return
	}

	// Single GtkGrid guarantees pixel-exact vertical column alignment across header and all rows.
	tbl := gtk.NewGrid()
	tbl.AddCSSClass("media-hub-table")
	tbl.SetColumnHomogeneous(false)
	tbl.SetColumnSpacing(16)
	tbl.SetRowSpacing(0)
	tbl.SetHExpand(true)

	t.attachTableHeader(tbl, 0)
	rowIdx := 1
	lastBucket := ""
	now := time.Now().Local()
	for _, msg := range items {
		bucket, sub := mediaDateGroup(msg.At, now)
		if bucket != "" && bucket != lastBucket {
			lastBucket = bucket
			tbl.Attach(t.newDateHeader(bucket, sub), 0, rowIdx, 4, 1)
			rowIdx++
		}
		t.attachTableRow(tbl, rowIdx, msg)
		rowIdx++
	}
	t.list.Append(tbl)
	t.bodyStack.SetVisibleChildName("list")
}

func (t *mediaHubTab) attachTableHeader(tbl *gtk.Grid, row int) {
	col1 := i18n.T("Doc")
	col2 := i18n.T("Caption")
	if t.kind == model.GalleryLinks {
		col1 = i18n.T("Link")
		col2 = i18n.T("Message")
	}

	makeHdr := func(text string, expand bool, minW int) *gtk.Label {
		l := gtk.NewLabel(text)
		l.AddCSSClass("media-hub-col-title")
		l.AddCSSClass("media-hub-table-header-cell")
		l.SetXAlign(0)
		l.SetHExpand(expand)
		if minW > 0 {
			l.SetSizeRequest(minW, -1)
		}
		return l
	}

	tbl.Attach(makeHdr(col1, true, 260), 0, row, 1, 1)
	tbl.Attach(makeHdr(col2, true, 200), 1, row, 1, 1)
	tbl.Attach(makeHdr(i18n.T("Sent by"), false, 190), 2, row, 1, 1)
	spacer := gtk.NewBox(gtk.OrientationHorizontal, 0)
	spacer.AddCSSClass("media-hub-table-header-cell")
	spacer.SetSizeRequest(40, -1)
	tbl.Attach(spacer, 3, row, 1, 1)
}

func (t *mediaHubTab) newDateHeader(title, sub string) gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationVertical, 1)
	box.AddCSSClass("media-hub-date-header")
	tLbl := gtk.NewLabel(title)
	tLbl.AddCSSClass("media-hub-date-title")
	tLbl.SetXAlign(0)
	box.Append(tLbl)
	if sub != "" {
		sLbl := gtk.NewLabel(sub)
		sLbl.AddCSSClass("media-hub-date-sub")
		sLbl.SetXAlign(0)
		box.Append(sLbl)
	}
	return box
}

func mediaDateGroup(at, now time.Time) (string, string) {
	if at.IsZero() {
		return "", ""
	}
	lt := at.Local()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	yestStart := todayStart.AddDate(0, 0, -1)
	weekStart := todayStart.AddDate(0, 0, -7)
	switch {
	case !lt.Before(todayStart):
		return "", ""
	case !lt.Before(yestStart):
		return i18n.T("Yesterday"), lt.Format("2 January 2006")
	case !lt.Before(weekStart):
		return i18n.T("Last week"), fmt.Sprintf("%s–%s", weekStart.Format("2"), yestStart.AddDate(0, 0, -1).Format("2 January 2006"))
	default:
		return lt.Format("January 2006"), ""
	}
}

func mediaSmartTimestamp(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	lt := at.Local()
	now := time.Now().Local()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	yestStart := todayStart.AddDate(0, 0, -1)
	timeStr := strings.ToLower(lt.Format("3:04 PM"))
	switch {
	case !lt.Before(todayStart):
		return fmt.Sprintf(i18n.T("Today at %s"), timeStr)
	case !lt.Before(yestStart):
		return fmt.Sprintf(i18n.T("Yesterday at %s"), timeStr)
	default:
		return fmt.Sprintf("%s at %s", lt.Format("2 Jan 2006"), timeStr)
	}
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

func (t *mediaHubTab) bestThumbPath(m model.Message) string {
	// Images: always show full-resolution / 720p LocalPath directly instead of low-res JPEGThumbnail.
	if m.Kind == model.KindImage {
		if m.Media != nil && m.Media.LocalPath != "" {
			if _, err := os.Stat(m.Media.LocalPath); err == nil {
				return m.Media.LocalPath
			}
		}
		t.thumbMu.Lock()
		cached := t.thumbCache[m.ID]
		t.thumbMu.Unlock()
		if cached != "" && (m.Media == nil || cached != m.Media.ThumbPath) {
			if _, err := os.Stat(cached); err == nil {
				return cached
			}
		}
		return ""
	}
	// Videos: prefer cached or embedded thumbnail.
	t.thumbMu.Lock()
	cached := t.thumbCache[m.ID]
	t.thumbMu.Unlock()
	if cached != "" {
		if _, err := os.Stat(cached); err == nil {
			return cached
		}
	}
	if m.Media != nil && m.Media.ThumbPath != "" {
		if _, err := os.Stat(m.Media.ThumbPath); err == nil {
			return m.Media.ThumbPath
		}
	}
	return ""
}

func (t *mediaHubTab) hasHiResThumb(m model.Message) bool {
	if m.Media == nil {
		return false
	}
	if m.Kind == model.KindImage && m.Media.LocalPath != "" {
		if _, err := os.Stat(m.Media.LocalPath); err == nil {
			return true
		}
	}
	t.thumbMu.Lock()
	cached := t.thumbCache[m.ID]
	t.thumbMu.Unlock()
	if cached != "" && cached != m.Media.ThumbPath {
		if _, err := os.Stat(cached); err == nil {
			return true
		}
	}
	return false
}

func (t *mediaHubTab) fetchTileThumbAsync(m model.Message, btn *gtk.Button, gen uint64) {
	if t.h == nil || m.ChatID == "" || m.ID == "" {
		return
	}
	svc, ok := t.h.Backend().(model.MediaService)
	if !ok {
		return
	}
	t.thumbMu.Lock()
	if t.thumbInFly[m.ID] {
		t.thumbMu.Unlock()
		return
	}
	t.thumbInFly[m.ID] = true
	t.thumbMu.Unlock()

	c := t.h.c
	go func() {
		defer func() {
			t.thumbMu.Lock()
			delete(t.thumbInFly, m.ID)
			t.thumbMu.Unlock()
		}()
		t.thumbSem <- struct{}{}
		defer func() { <-t.thumbSem }()

		ctx, cancel := context.WithTimeout(ctxOf(c), 15*time.Second)
		defer cancel()
		var path string
		isFull := false
		// For images, fetch full-resolution file so tiles render crisp (256-512px+) instead of tiny JPEGThumbnail.
		if m.Kind == model.KindImage {
			if md, ferr := svc.FetchMedia(ctx, m.ChatID, m.ID); ferr == nil && md.LocalPath != "" {
				path = md.LocalPath
				isFull = true
			}
		}
		if path == "" {
			if tp, err := svc.MediaThumbnail(ctx, m.ChatID, m.ID); err == nil && tp != "" {
				path = tp
			}
		}
		if path == "" {
			return
		}
		if _, err := os.Stat(path); err != nil {
			return
		}
		t.thumbMu.Lock()
		t.thumbCache[m.ID] = path
		t.thumbMu.Unlock()

		glibv2.IdleAdd(func() {
			for i := range t.msgs {
				if t.msgs[i].ID == m.ID && t.msgs[i].Media != nil {
					cp := *t.msgs[i].Media
					if isFull {
						cp.LocalPath = path
						cp.State = model.MediaReady
					} else if cp.ThumbPath == "" {
						cp.ThumbPath = path
					}
					t.msgs[i].Media = &cp
					break
				}
			}
			if t.renderGen != gen || btn.Root() == nil {
				return
			}
			pic := gtk.NewPictureForFilename(path)
			pic.SetContentFit(gtk.ContentFitCover)
			pic.SetCanShrink(true)
			pic.SetHExpand(true)
			pic.SetVExpand(true)
			pic.SetHAlign(gtk.AlignFill)
			pic.SetVAlign(gtk.AlignFill)
			btn.SetChild(pic)
		})
	}()
}

func (t *mediaHubTab) currentTileSize() int {
	w := 1200
	if t.win != nil && t.win.Width() > 0 {
		w = t.win.Width()
	}
	cardW := (w*88)/100 - 52
	if cardW < 540 {
		cardW = 540
	}
	cols := 5
	if cardW < 920 {
		cols = 4
	}
	if cardW < 700 {
		cols = 3
	}
	sz := (cardW - (cols-1)*10) / cols
	if sz < 168 {
		sz = 168
	}
	return sz
}

func (t *mediaHubTab) newMediaTile(items []model.Message, idx int, m model.Message, gen uint64) gtk.Widgetter {
	sz := t.currentTileSize()
	frame := gtk.NewAspectFrame(0.5, 0.5, 1.0, false)
	frame.AddCSSClass("media-hub-tile-frame")
	frame.SetHAlign(gtk.AlignFill)
	frame.SetVAlign(gtk.AlignFill)
	frame.SetOverflow(gtk.OverflowHidden)
	frame.SetSizeRequest(sz, sz)
	if t.selected[m.ID] {
		frame.AddCSSClass("selected")
	}

	ov := gtk.NewOverlay()
	ov.SetHExpand(true)
	ov.SetVExpand(true)
	ov.SetHAlign(gtk.AlignFill)
	ov.SetVAlign(gtk.AlignFill)
	ov.SetOverflow(gtk.OverflowHidden)

	btn := gtk.NewButton()
	btn.AddCSSClass("media-hub-tile")
	btn.SetCursorFromName("pointer")
	btn.SetHExpand(true)
	btn.SetVExpand(true)
	btn.SetHAlign(gtk.AlignFill)
	btn.SetVAlign(gtk.AlignFill)
	btn.SetOverflow(gtk.OverflowHidden)
	btn.SetSizeRequest(sz, sz)

	if path := t.bestThumbPath(m); path != "" {
		pic := gtk.NewPictureForFilename(path)
		pic.SetContentFit(gtk.ContentFitCover)
		pic.SetCanShrink(true)
		pic.SetHExpand(true)
		pic.SetVExpand(true)
		pic.SetHAlign(gtk.AlignFill)
		pic.SetVAlign(gtk.AlignFill)
		btn.SetChild(pic)
		// Upgrade embedded low-res ThumbPath to full-resolution image in the background.
		if m.Kind == model.KindImage && !t.hasHiResThumb(m) {
			t.fetchTileThumbAsync(m, btn, gen)
		}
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
		glyph := newIcon(ic, 38, "msg-action-icon")
		glyph.SetHAlign(gtk.AlignCenter)
		glyph.SetVAlign(gtk.AlignCenter)
		glyph.SetVExpand(true)
		bg.Append(glyph)
		btn.SetChild(bg)
		t.fetchTileThumbAsync(m, btn, gen)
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

	// Top-left checkbox in select mode (matches live WhatsApp Web 05_select_mode.png).
	if t.selectMode {
		chk := newMediaCheckbox(t.selected[m.ID], "media-hub-tile-check")
		chk.SetHAlign(gtk.AlignStart)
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

	// Bottom gradient overlay with sender name only (no caption clutter).
	capBox := gtk.NewBox(gtk.OrientationVertical, 0)
	capBox.AddCSSClass("media-hub-tile-caption")
	capBox.SetVAlign(gtk.AlignEnd)
	capBox.SetHAlign(gtk.AlignFill)
	capBox.SetCanTarget(false)

	sLbl := gtk.NewLabel(t.displaySender(m))
	sLbl.AddCSSClass("media-hub-tile-sender")
	sLbl.SetXAlign(0)
	sLbl.SetEllipsize(pango.EllipsizeEnd)
	capBox.Append(sLbl)

	ov.AddOverlay(capBox)

	frame.SetChild(ov)
	return frame
}

func (t *mediaHubTab) openDocExternal(m model.Message) {
	if t.h == nil {
		return
	}
	chat := model.Chat{ID: m.ChatID}
	if m.Media != nil && m.Media.State == model.MediaReady && m.Media.LocalPath != "" {
		if _, err := os.Stat(m.Media.LocalPath); err == nil {
			checkAndLaunch(t.h, chat, m, *m.Media, func(error) {})
			return
		}
	}
	svc, ok := t.h.Backend().(model.MediaService)
	if !ok || m.ChatID == "" || m.ID == "" {
		saveMediaToDownloads(t.h, chat, m)
		return
	}
	name := galleryDocName(m)
	t.h.Toast(fmt.Sprintf(i18n.T("Opening %s…"), name))
	c := t.h.c
	go func() {
		ctx, cancel := context.WithTimeout(ctxOf(c), 30*time.Second)
		got, err := svc.FetchMedia(ctx, m.ChatID, m.ID)
		cancel()
		glibv2.IdleAdd(func() {
			if err != nil || got.LocalPath == "" {
				t.h.Toast(fmt.Sprintf(i18n.T("Couldn't open %s"), name))
				return
			}
			checkAndLaunch(t.h, chat, m, got, func(error) {})
		})
	}()
}

func (t *mediaHubTab) attachTableRow(tbl *gtk.Grid, rowIdx int, m model.Message) {
	isLinks := t.kind == model.GalleryLinks
	link, host, hasLink := "", "", false
	if isLinks {
		link, host, hasLink = galleryLink(m)
	}
	selected := t.selected[m.ID]

	onActivate := func() {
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
			t.openDocExternal(m)
			return
		}
		t.closeOverlay()
		if t.h != nil {
			t.h.JumpToMessage(m.ChatID, m.ID, nil)
		}
	}

	attachClick := func(w *gtk.Box) {
		w.AddCSSClass("media-hub-cell")
		if selected {
			w.AddCSSClass("selected")
		}
		w.SetCursorFromName("pointer")
		g := gtk.NewGestureClick()
		g.ConnectPressed(func(_ int, _, _ float64) { onActivate() })
		w.AddController(g)
	}

	// Column 0: checkbox + fixed 44x44 icon/badge + title/filename + size/host
	col1 := gtk.NewBox(gtk.OrientationHorizontal, 12)
	col1.SetHomogeneous(false)
	col1.SetHExpand(true)
	col1.SetHAlign(gtk.AlignFill)
	col1.SetVAlign(gtk.AlignFill)
	col1.SetSizeRequest(260, -1)
	attachClick(col1)

	chk := newMediaCheckbox(selected, "media-hub-row-check")
	chk.SetSizeRequest(20, 20)
	chk.SetHExpand(false)
	chk.SetVExpand(false)
	chk.SetHAlign(gtk.AlignStart)
	chk.SetVAlign(gtk.AlignCenter)
	col1.Append(chk)

	iconBox := gtk.NewBox(gtk.OrientationVertical, 0)
	iconBox.AddCSSClass("media-hub-row-icon-box")
	if !isLinks && strings.EqualFold(galleryDocExt(galleryDocName(m)), "PDF") {
		iconBox.AddCSSClass("pdf")
	}
	iconBox.SetSizeRequest(44, 44)
	iconBox.SetHExpand(false)
	iconBox.SetVExpand(false)
	iconBox.SetHAlign(gtk.AlignStart)
	iconBox.SetVAlign(gtk.AlignCenter)

	iconInner := gtk.NewBox(gtk.OrientationVertical, 2)
	iconInner.SetHAlign(gtk.AlignCenter)
	iconInner.SetVAlign(gtk.AlignCenter)
	iconInner.SetHExpand(false)
	iconInner.SetVExpand(true)

	ic := iconMediaHubDoc
	if isLinks {
		ic = iconGalleryLink
	}
	glyph := newIcon(ic, 20, "")
	glyph.SetHAlign(gtk.AlignCenter)
	glyph.SetVAlign(gtk.AlignCenter)
	iconInner.Append(glyph)
	if !isLinks {
		if ext := galleryDocExt(galleryDocName(m)); ext != "" {
			extLbl := gtk.NewLabel(ext)
			extLbl.AddCSSClass("media-hub-row-ext")
			extLbl.SetHAlign(gtk.AlignCenter)
			extLbl.SetVAlign(gtk.AlignCenter)
			extLbl.SetMaxWidthChars(4)
			extLbl.SetEllipsize(pango.EllipsizeEnd)
			iconInner.Append(extLbl)
		}
	}
	iconBox.Append(iconInner)
	col1.Append(iconBox)

	nameCol := gtk.NewBox(gtk.OrientationVertical, 2)
	nameCol.SetHExpand(true)
	nameCol.SetHAlign(gtk.AlignFill)
	nameCol.SetVAlign(gtk.AlignCenter)
	if !isLinks {
		tLbl := gtk.NewLabel(galleryDocName(m))
		tLbl.AddCSSClass("media-hub-row-title")
		tLbl.SetXAlign(0)
		tLbl.SetMaxWidthChars(30)
		tLbl.SetEllipsize(pango.EllipsizeEnd)
		nameCol.Append(tLbl)

		if sub := galleryDocSubtitle(m); sub != "" {
			mLbl := gtk.NewLabel(sub)
			mLbl.AddCSSClass("media-hub-row-meta")
			mLbl.SetXAlign(0)
			mLbl.SetMaxWidthChars(30)
			mLbl.SetEllipsize(pango.EllipsizeEnd)
			nameCol.Append(mLbl)
		}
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
		tLbl.SetMaxWidthChars(30)
		tLbl.SetEllipsize(pango.EllipsizeEnd)
		nameCol.Append(tLbl)

		subText := host
		if subText == "" && hasLink {
			subText = safeLinkText(link)
		}
		if subText != "" {
			uLbl := gtk.NewLabel(subText)
			uLbl.AddCSSClass("media-hub-row-meta")
			uLbl.SetXAlign(0)
			uLbl.SetMaxWidthChars(30)
			uLbl.SetEllipsize(pango.EllipsizeEnd)
			nameCol.Append(uLbl)
		}
	}
	col1.Append(nameCol)
	tbl.Attach(col1, 0, rowIdx, 1, 1)

	// Column 1: Caption / Message
	col2 := gtk.NewBox(gtk.OrientationHorizontal, 0)
	col2.SetHExpand(true)
	col2.SetHAlign(gtk.AlignFill)
	col2.SetVAlign(gtk.AlignFill)
	col2.SetSizeRequest(200, -1)
	attachClick(col2)

	captionText := strings.Join(strings.Fields(m.Text), " ")
	if isLinks && captionText != "" && captionText == strings.TrimSpace(link) {
		captionText = ""
	}
	capLbl := gtk.NewLabel(i18n.T("No caption"))
	capLbl.AddCSSClass("media-hub-row-caption-empty")
	if captionText != "" {
		capLbl.SetText(fmt.Sprintf("\"%s\"", captionText))
		capLbl.RemoveCSSClass("media-hub-row-caption-empty")
		capLbl.AddCSSClass("media-hub-row-caption")
	}
	capLbl.SetXAlign(0)
	capLbl.SetVAlign(gtk.AlignCenter)
	capLbl.SetHExpand(true)
	capLbl.SetWrap(true)
	capLbl.SetWrapMode(pango.WrapWordChar)
	capLbl.SetMaxWidthChars(30)
	capLbl.SetEllipsize(pango.EllipsizeEnd)
	capLbl.SetLines(2)
	col2.Append(capLbl)
	tbl.Attach(col2, 1, rowIdx, 1, 1)

	// Column 2: Sent by (avatar + sender name + smart timestamp)
	col3 := gtk.NewBox(gtk.OrientationHorizontal, 8)
	col3.SetHExpand(false)
	col3.SetHAlign(gtk.AlignFill)
	col3.SetVAlign(gtk.AlignFill)
	col3.SetSizeRequest(190, -1)
	attachClick(col3)

	sender := t.displaySender(m)
	if t.h != nil {
		av := NewAvatar(t.h.c, m.SenderID, sender, 28)
		gtk.BaseWidget(av.Root).SetVAlign(gtk.AlignCenter)
		col3.Append(av.Root)
	}
	sentMeta := gtk.NewBox(gtk.OrientationVertical, 1)
	sentMeta.SetVAlign(gtk.AlignCenter)
	sentMeta.SetHExpand(true)
	sName := gtk.NewLabel(sender)
	sName.AddCSSClass("media-hub-row-sender")
	sName.SetXAlign(0)
	sName.SetMaxWidthChars(18)
	sName.SetEllipsize(pango.EllipsizeEnd)
	sentMeta.Append(sName)
	if ts := mediaSmartTimestamp(m.At); ts != "" {
		sTime := gtk.NewLabel(ts)
		sTime.AddCSSClass("media-hub-row-meta")
		sTime.SetXAlign(0)
		sTime.SetMaxWidthChars(20)
		sTime.SetEllipsize(pango.EllipsizeEnd)
		sentMeta.Append(sTime)
	}
	col3.Append(sentMeta)
	tbl.Attach(col3, 2, rowIdx, 1, 1)

	// Column 3: Trailing actions
	col4 := gtk.NewBox(gtk.OrientationHorizontal, 2)
	col4.AddCSSClass("media-hub-cell")
	if selected {
		col4.AddCSSClass("selected")
	}
	col4.SetHExpand(false)
	col4.SetHAlign(gtk.AlignEnd)
	col4.SetVAlign(gtk.AlignFill)
	col4.SetSizeRequest(40, -1)

	if !t.selectMode {
		if m.Starred {
			st := newIcon(iconMediaStar, 14, "starred-icon")
			st.SetMarginEnd(2)
			col4.Append(st)
		}
		moreBtn := gtk.NewButton()
		moreBtn.AddCSSClass("header-button")
		moreBtn.SetChild(newIcon(iconMediaChevronDn, 18, ""))
		moreBtn.SetTooltipText(i18n.T("More options"))
		setAccessibleLabel(moreBtn, i18n.T("More options"))
		moreBtn.SetCursorFromName("pointer")
		moreBtn.SetVAlign(gtk.AlignCenter)
		var pop *gtk.Popover
		moreBtn.ConnectClicked(func() {
			if pop == nil {
				pop = t.buildItemMenuPopover(moreBtn, m, isLinks && hasLink, link)
			}
			showPopover(pop)
		})
		col4.Append(moreBtn)
	}
	tbl.Attach(col4, 3, rowIdx, 1, 1)
}
