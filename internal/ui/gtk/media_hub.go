package gtkui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	mediaHubTabID = "media-hub"
	mediaHubOrder = 60
	mediaHubPage  = 50
)

var (
	iconMediaHubDoc  = iconDef{24, "M14 2H6c-1.1 0-2 .9-2 2v16c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2V8l-6-6zm4 18H6V4h7v5h5v11z"}
	iconMediaHubPlay = iconDef{24, "M8 5v14l11-7z"}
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
	page       *gtk.Box // full right-pane Media Hub
	kind       model.GalleryKind
	newest     bool
	query      string
	msgs       []model.Message
	hasMore    bool
	loading    bool
	tabButtons map[model.GalleryKind]*gtk.Button
	bodyStack  *gtk.Stack
	grid       *gtk.FlowBox
	list       *gtk.Box
	moreBtn    *gtk.Button
	emptyLbl   *gtk.Label
	searchBox  *gtk.Entry
	sortBtn    *gtk.Button
	drawerInfo *gtk.Label
}

func newMediaHubTab(h *Host) *mediaHubTab {
	t := &mediaHubTab{
		h:          h,
		kind:       model.GalleryMedia,
		newest:     true,
		tabButtons: make(map[model.GalleryKind]*gtk.Button),
	}

	// Sidebar compact drawer.
	t.root = gtk.NewBox(gtk.OrientationVertical, 8)
	t.root.AddCSSClass("biz-drawer")
	t.root.SetMarginTop(14)
	t.root.SetMarginStart(14)
	t.root.SetMarginEnd(14)
	title := gtk.NewLabel(i18n.T("Media"))
	title.AddCSSClass("media-hub-title")
	title.SetXAlign(0)
	t.root.Append(title)

	sub := gtk.NewLabel(i18n.T("Browse photos, videos, documents and links from all chats."))
	sub.AddCSSClass("media-hub-sub")
	sub.SetWrap(true)
	sub.SetXAlign(0)
	t.root.Append(sub)

	t.drawerInfo = gtk.NewLabel("")
	t.drawerInfo.AddCSSClass("media-hub-row-meta")
	t.drawerInfo.SetXAlign(0)
	t.root.Append(t.drawerInfo)

	for _, k := range []model.GalleryKind{model.GalleryMedia, model.GalleryDocs, model.GalleryLinks} {
		kind := k
		btn := gtk.NewButton()
		btn.AddCSSClass("msg-action")
		btn.SetHasFrame(false)
		btn.SetCursorFromName("pointer")
		row := gtk.NewBox(gtk.OrientationHorizontal, 10)
		followUIScale(row, func(percent int) { row.SetSpacing(scaleSize(10, percent)) })
		var ic iconDef
		switch kind {
		case model.GalleryDocs:
			ic = iconMediaHubDoc
		case model.GalleryLinks:
			ic = iconGalleryLink
		default:
			ic = railMedia
		}
		row.Append(newIcon(ic, 18, "msg-action-icon"))
		lbl := gtk.NewLabel(galleryTabLabel(kind))
		lbl.SetXAlign(0)
		row.Append(lbl)
		btn.SetChild(row)
		btn.ConnectClicked(func() {
			t.switchKind(kind)
			t.showContent()
		})
		t.root.Append(btn)
	}

	t.buildPage()
	return t
}

func (t *mediaHubTab) Root() gtk.Widgetter { return t.root }

func (t *mediaHubTab) Shown() {
	t.showContent()
	if len(t.msgs) == 0 && !t.loading {
		t.load(true)
	}
}

func (t *mediaHubTab) Hidden() {
	if t.h != nil {
		t.h.CloseContent(mediaHubTabID)
	}
}

func (t *mediaHubTab) Filter(q string) {
	t.query = strings.TrimSpace(q)
	if t.searchBox != nil && t.searchBox.Text() != q {
		t.searchBox.SetText(q)
	}
	t.render()
}

func (t *mediaHubTab) showContent() {
	if t.h != nil && t.page != nil {
		t.h.ShowContent(ContentPage{ID: mediaHubTabID, Body: t.page})
	}
}

func (t *mediaHubTab) buildPage() {
	page := gtk.NewBox(gtk.OrientationVertical, 0)
	page.AddCSSClass("media-hub-page")
	page.SetHExpand(true)
	page.SetVExpand(true)

	// Header matching WhatsApp Web Media Hub: Title+Subtitle | Media Docs Links | Search Sort
	header := gtk.NewBox(gtk.OrientationHorizontal, 16)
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

	controls := gtk.NewBox(gtk.OrientationHorizontal, 8)
	controls.SetHExpand(true)
	controls.SetHAlign(gtk.AlignEnd)
	controls.SetVAlign(gtk.AlignCenter)

	search := gtk.NewEntry()
	search.AddCSSClass("media-hub-search")
	search.SetPlaceholderText(i18n.T("Search media…"))
	search.SetSizeRequest(180, -1)
	search.ConnectChanged(func() {
		t.query = strings.TrimSpace(search.Text())
		t.render()
	})
	t.searchBox = search
	controls.Append(search)

	sortBtn := gtk.NewButtonWithLabel(i18n.T("Newest"))
	sortBtn.AddCSSClass("media-hub-more")
	sortBtn.SetTooltipText(i18n.T("Toggle sort order"))
	sortBtn.SetCursorFromName("pointer")
	sortBtn.ConnectClicked(func() {
		t.newest = !t.newest
		if t.newest {
			sortBtn.SetLabel(i18n.T("Newest"))
		} else {
			sortBtn.SetLabel(i18n.T("Oldest"))
		}
		t.render()
	})
	t.sortBtn = sortBtn
	controls.Append(sortBtn)
	header.Append(controls)

	page.Append(header)

	// Scrollable body.
	content := gtk.NewBox(gtk.OrientationVertical, 16)
	content.SetMarginTop(16)
	content.SetMarginBottom(24)
	content.SetMarginStart(20)
	content.SetMarginEnd(20)

	t.bodyStack = gtk.NewStack()
	t.bodyStack.SetVExpand(true)

	t.grid = gtk.NewFlowBox()
	t.grid.SetSelectionMode(gtk.SelectionNone)
	t.grid.SetColumnSpacing(12)
	t.grid.SetRowSpacing(12)
	t.grid.SetHomogeneous(true)
	t.grid.SetMinChildrenPerLine(2)
	t.grid.SetMaxChildrenPerLine(6)
	t.bodyStack.AddNamed(t.grid, "grid")

	t.list = gtk.NewBox(gtk.OrientationVertical, 8)
	t.bodyStack.AddNamed(t.list, "list")

	t.emptyLbl = gtk.NewLabel(galleryEmptyText(t.kind))
	t.emptyLbl.AddCSSClass("media-hub-sub")
	t.emptyLbl.SetHAlign(gtk.AlignCenter)
	t.emptyLbl.SetVAlign(gtk.AlignCenter)
	t.emptyLbl.SetMarginTop(64)
	t.bodyStack.AddNamed(t.emptyLbl, "empty")

	content.Append(t.bodyStack)

	t.moreBtn = gtk.NewButtonWithLabel(i18n.T("Load more"))
	t.moreBtn.AddCSSClass("media-hub-more")
	t.moreBtn.SetHAlign(gtk.AlignCenter)
	t.moreBtn.SetCursorFromName("pointer")
	t.moreBtn.SetVisible(false)
	t.moreBtn.ConnectClicked(func() { t.load(false) })
	content.Append(t.moreBtn)

	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetChild(content)
	page.Append(scroll)

	t.page = page
}

func (t *mediaHubTab) switchKind(k model.GalleryKind) {
	if t.kind == k && len(t.msgs) > 0 {
		return
	}
	t.kind = k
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
		t.emptyLbl.SetText(i18n.T("Media Hub is not available on this backend"))
		t.bodyStack.SetVisibleChildName("empty")
		return
	}
	var before *model.Cursor
	if !reset && len(t.msgs) > 0 {
		last := t.msgs[len(t.msgs)-1]
		before = &model.Cursor{At: last.At, ID: last.ID, Seq: last.Seq}
	}
	kind := t.kind
	t.loading = true
	t.moreBtn.SetSensitive(false)
	go func() {
		msgs, err := gal.GlobalGallery(ctxOf(t.h.c), kind, mediaHubPage, before)
		glib.IdleAdd(func() {
			t.loading = false
			t.moreBtn.SetSensitive(true)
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
	t.moreBtn.SetVisible(t.hasMore)

	if len(items) == 0 {
		t.emptyLbl.SetText(galleryEmptyText(t.kind))
		t.bodyStack.SetVisibleChildName("empty")
		return
	}

	if t.kind == model.GalleryMedia {
		for _, msg := range items {
			m := msg
			t.grid.Append(t.newMediaTile(m))
		}
		t.bodyStack.SetVisibleChildName("grid")
		return
	}

	for _, msg := range items {
		m := msg
		t.list.Append(t.newListRow(m))
	}
	t.bodyStack.SetVisibleChildName("list")
}

func (t *mediaHubTab) newMediaTile(m model.Message) gtk.Widgetter {
	btn := gtk.NewButton()
	btn.AddCSSClass("media-hub-tile")
	btn.SetCursorFromName("pointer")
	btn.SetSizeRequest(168, 168)

	ov := gtk.NewOverlay()
	bg := gtk.NewBox(gtk.OrientationVertical, 6)
	bg.SetVAlign(gtk.AlignCenter)
	bg.SetHAlign(gtk.AlignCenter)
	bg.SetSizeRequest(168, 168)

	ic := railMedia
	if m.Kind == model.KindVideo {
		ic = iconMediaHubPlay
	}
	bg.Append(newIcon(ic, 32, "msg-action-icon"))
	if m.Media != nil && m.Media.ThumbPath != "" {
		pic := gtk.NewPictureForFilename(m.Media.ThumbPath)
		pic.SetContentFit(gtk.ContentFitCover)
		pic.SetSizeRequest(168, 168)
		ov.SetChild(pic)
	} else {
		ov.SetChild(bg)
	}

	capBox := gtk.NewBox(gtk.OrientationVertical, 2)
	capBox.AddCSSClass("media-hub-tile-caption")
	capBox.SetVAlign(gtk.AlignEnd)
	capBox.SetHAlign(gtk.AlignFill)

	sender := m.SenderName
	if sender == "" {
		if m.FromMe {
			sender = i18n.T("You")
		} else {
			sender = m.At.Local().Format("2 Jan 2006")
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
		if t.h != nil {
			t.h.JumpToMessage(m.ChatID, m.ID, nil)
		}
	})
	return btn
}

func (t *mediaHubTab) newListRow(m model.Message) gtk.Widgetter {
	btn := gtk.NewButton()
	btn.AddCSSClass("media-hub-row")
	btn.SetCursorFromName("pointer")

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
		if t.h != nil {
			t.h.JumpToMessage(m.ChatID, m.ID, nil)
		}
	})
	return btn
}
