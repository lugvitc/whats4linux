package gtkui

import (
	"os"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Viewer-only icon definitions (prefixed with viewer* to avoid colliding with media_hub.go).
var (
	viewerIconPrev        = iconDef{24, "m10.8 12 3.9 3.9c.18.18.28.42.28.7a.95.95 0 0 1-.97.97.95.95 0 0 1-.71-.27l-4.6-4.6a.88.88 0 0 1-.21-.32 1.1 1.1 0 0 1 0-.75.88.88 0 0 1 .21-.33l4.6-4.6a.95.95 0 0 1 .7-.27c.28 0 .52.09.7.27.18.18.28.42.28.7 0 .28-.1.52-.28.7L10.8 12Z"}
	viewerIconNext        = iconDef{24, "M12.6 12 8.7 8.1a.95.95 0 0 1-.27-.7c0-.28.09-.52.27-.7a.95.95 0 0 1 .7-.27c.28 0 .52.09.7.27l4.6 4.6c.1.1.17.2.21.32a1.2 1.2 0 0 1 0 .76.88.88 0 0 1-.21.32l-4.6 4.6a.95.95 0 0 1-.7.27.95.95 0 0 1-.7-.27.95.95 0 0 1-.27-.7c0-.28.09-.52.27-.7l3.9-3.9Z"}
	viewerIconChat        = iconDef{24, "M3 9 .94 5.53A1 1 0 0 1 1.79 4h17.54C20.81 4 22 5.2 22 6.67v10.66c0 1.48-1.2 2.67-2.67 2.67H5.67A2.67 2.67 0 0 1 3 17.33V9Zm2-.55L3.53 6h15.8c.37 0 .67.3.67.67v10.66c0 .37-.3.67-.67.67H5.67a.67.67 0 0 1-.67-.67V8.45ZM7 10a1 1 0 0 1 1-1h9a1 1 0 1 1 0 2H8a1 1 0 0 1-1-1Zm0 4a1 1 0 0 1 1-1h6a1 1 0 1 1 0 2H8a1 1 0 0 1-1-1Z"}
	viewerIconReply       = iconDef{24, "m6.83 12 2.9 2.9c.2.2.3.43.28.7a1 1 0 0 1-.31.7c-.2.18-.43.28-.7.29a.92.92 0 0 1-.7-.29l-4.6-4.6a.96.96 0 0 1 0-1.4l4.6-4.6a.93.93 0 0 1 .69-.28c.27 0 .51.1.71.28.2.2.3.44.3.71 0 .28-.1.51-.3.71L6.83 10H16c1.38 0 2.56.49 3.54 1.46A4.82 4.82 0 0 1 21 15v3c0 .28-.1.52-.29.71A.94.94 0 0 1 20 19a.97.97 0 0 1-.71-.29A.97.97 0 0 1 19 18v-3c0-.83-.3-1.54-.88-2.13A2.9 2.9 0 0 0 16 12H6.83Z"}
	viewerIconStar        = iconDef{24, "M12 17.27 18.18 21l-1.64-7.03L22 9.24l-7.19-.62L12 2 9.19 8.62 2 9.24l5.45 4.73L5.82 21 12 17.27Z"}
	viewerIconStarOutline = iconDef{24, "M22 9.24l-7.19-.62L12 2 9.19 8.63 2 9.24l5.46 4.73L5.82 21 12 17.27 18.18 21l-1.63-7.03L22 9.24zM12 15.4l-3.76 2.27 1-4.28-3.32-2.88 4.38-.38L12 6.1l1.71 4.04 4.38.38-3.32 2.88 1 4.28L12 15.4z"}
	viewerIconForward     = iconDef{24, "M19.18 11 15.3 7.12a.97.97 0 0 1-.3-.7c0-.28.1-.52.3-.72.2-.18.44-.28.71-.28.28 0 .5.1.69.28l4.6 4.6c.1.1.17.2.21.32a1.2 1.2 0 0 1 0 .76.88.88 0 0 1-.21.32l-4.6 4.6a.9.9 0 0 1-.7.29c-.27-.01-.5-.1-.7-.29a1 1 0 0 1-.31-.7.87.87 0 0 1 .29-.7l3.9-3.9Zm-6 1H7c-.83 0-1.54.3-2.13.88A2.9 2.9 0 0 0 4 15v3c0 .28-.1.52-.29.71A.94.94 0 0 1 3 19a.97.97 0 0 1-.71-.29A.97.97 0 0 1 2 18v-3c0-1.38.49-2.56 1.46-3.54A4.82 4.82 0 0 1 7 10h6.18L10.3 7.12a.97.97 0 0 1-.3-.7c0-.28.1-.52.3-.72.2-.18.44-.28.71-.28.28 0 .5.1.69.28l4.6 4.6c.1.1.17.2.21.32a1.2 1.2 0 0 1 0 .76.88.88 0 0 1-.21.32l-4.6 4.6a.9.9 0 0 1-.7.29c-.27-.01-.5-.1-.7-.29a1 1 0 0 1-.31-.7.87.87 0 0 1 .29-.7l2.9-2.9Z"}
	viewerIconDL          = iconDef{24, "M12 15.57a1.1 1.1 0 0 1-.38-.06.88.88 0 0 1-.32-.21l-3.6-3.6a.92.92 0 0 1-.29-.7 1.03 1.03 0 0 1 1-1.01c.28-.01.52.08.71.29L11 12.14V5c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29.28 0 .52.1.71.29.2.19.29.43.29.71v7.15l1.88-1.88c.2-.2.43-.3.7-.28a1.02 1.02 0 0 1 1 1.01c.02.27-.08.5-.28.7l-3.6 3.6a.8.8 0 0 1-.32.21 1.1 1.1 0 0 1-.38.06ZM6 20c-.55 0-1.02-.2-1.41-.59-.4-.39-.59-.86-.59-1.41v-2c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29.28 0 .52.1.71.29.2.19.29.43.29.71v2h12v-2c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29.28 0 .52.1.71.29.2.19.29.43.29.71v2c0 .55-.2 1.02-.59 1.41-.39.4-.86.59-1.41.59H6Z"}
	viewerIconPlay        = iconDef{24, "M8 5v14l11-7z"}
	viewerIconImage       = iconDef{24, "M21 19V5c0-1.1-.9-2-2-2H5c-1.1 0-2 .9-2 2v14c0 1.1.9 2 2 2h14c1.1 0 2-.9 2-2zM8.5 13.5l2.5 3.01L14.5 12l4.5 6H5l3.5-4.5z"}
	viewerIconClose       = iconDef{24, "M18.3 5.71a1 1 0 0 0-1.41 0L12 10.59 7.11 5.7A1 1 0 0 0 5.7 7.11L10.59 12 5.7 16.89a1 1 0 1 0 1.41 1.41L12 13.41l4.89 4.89a1 1 0 0 0 1.41-1.41L13.41 12l4.89-4.89a1 1 0 0 0 0-1.4Z"}
)

// closeViewer removes the active full-screen Media Viewer overlay, if any.
func (t *mediaHubTab) closeViewer() {
	if t == nil {
		return
	}
	if t.viewerCancel != nil {
		t.viewerCancel()
		t.viewerCancel = nil
	}
	if t.viewer == nil {
		return
	}
	if ov := pollRootOverlay(t.h); ov != nil {
		ov.RemoveOverlay(t.viewer)
	}
	t.viewer = nil
}

// openViewer opens the full-screen Media Viewer overlay (matching WhatsApp Web's
// media-viewer-modal) starting at startIdx within items.
func (t *mediaHubTab) openViewer(items []model.Message, startIdx int) {
	if t == nil || t.h == nil || len(items) == 0 {
		return
	}
	ov := pollRootOverlay(t.h)
	if ov == nil {
		return
	}
	t.closeViewer()

	// Copy slice so star toggles and async media path updates stay isolated cleanly.
	list := make([]model.Message, len(items))
	copy(list, items)

	idx := startIdx
	if idx < 0 || idx >= len(list) {
		idx = 0
	}

	root := gtk.NewBox(gtk.OrientationVertical, 0)
	root.AddCSSClass("media-viewer-overlay")
	root.SetHExpand(true)
	root.SetVExpand(true)
	root.SetFocusable(true)

	// --- Top header bar ---
	header := gtk.NewBox(gtk.OrientationHorizontal, 10)
	header.AddCSSClass("media-viewer-header")

	initSenderID, initSenderName := viewerSender(t.h, list[idx])
	avatar := NewAvatar(t.h.c, initSenderID, initSenderName, 40)
	header.Append(avatar.Root)

	infoCol := gtk.NewBox(gtk.OrientationVertical, 1)
	infoCol.SetHExpand(true)
	infoCol.SetVAlign(gtk.AlignCenter)
	senderLbl := gtk.NewLabel(initSenderName)
	senderLbl.AddCSSClass("media-viewer-sender")
	senderLbl.SetXAlign(0)
	senderLbl.SetEllipsize(pango.EllipsizeEnd)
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
		b.SetTooltipText(tip)
		setAccessibleLabel(b, tip)
		b.SetCursorFromName("pointer")
		b.ConnectClicked(fn)
		return b
	}

	jumpToMsg := func(m model.Message) {
		t.closeViewer()
		t.closeOverlay()
		t.h.JumpToMessage(m.ChatID, m.ID, nil)
	}

	header.Append(makeBtn(viewerIconChat, i18n.T("Go to message"), func() {
		jumpToMsg(list[idx])
	}))
	header.Append(makeBtn(viewerIconReply, i18n.T("Reply"), func() {
		jumpToMsg(list[idx])
	}))

	var starBtn *gtk.Button
	updateStarBtn := func(starred bool) {
		if starBtn == nil {
			return
		}
		if starred {
			starBtn.SetChild(newIcon(viewerIconStar, 20, ""))
			starBtn.SetTooltipText(i18n.T("Unstar"))
			setAccessibleLabel(starBtn, i18n.T("Unstar"))
		} else {
			starBtn.SetChild(newIcon(viewerIconStarOutline, 20, ""))
			starBtn.SetTooltipText(i18n.T("Star"))
			setAccessibleLabel(starBtn, i18n.T("Star"))
		}
	}
	starBtn = makeBtn(viewerIconStarOutline, i18n.T("Star"), func() {
		cur := idx
		m := list[cur]
		next := !m.Starred
		if starrerOf(t.h) == nil {
			return
		}
		setStar(t.h, m.ChatID, m, next)
		list[cur].Starred = next
		if cur >= 0 && cur < len(items) && items[cur].ID == m.ID {
			items[cur].Starred = next
		}
		t.setLocalStar(m.ChatID, m.ID, next)
		updateStarBtn(next)
	})
	header.Append(starBtn)

	header.Append(makeBtn(viewerIconForward, i18n.T("Forward"), func() {
		m := list[idx]
		openForwardDialog(t.h, model.Chat{ID: m.ChatID}, m)
	}))
	header.Append(makeBtn(viewerIconDL, i18n.T("Download"), func() {
		m := list[idx]
		saveMediaToDownloads(t.h, model.Chat{ID: m.ChatID}, m)
	}))
	header.Append(makeBtn(viewerIconClose, i18n.T("Close"), func() {
		t.closeViewer()
	}))
	root.Append(header)

	// --- Center stage: Prev | Media Preview | Next ---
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
	captionLbl.SetWrapMode(pango.WrapWordChar)
	captionLbl.SetLines(2)
	captionLbl.SetEllipsize(pango.EllipsizeEnd)
	captionLbl.SetJustify(gtk.JustifyCenter)
	captionLbl.SetMaxWidthChars(80)
	captionLbl.SetHAlign(gtk.AlignCenter)

	stripBox := gtk.NewBox(gtk.OrientationHorizontal, 8)
	stripBox.SetHAlign(gtk.AlignCenter)
	stripBtns := make([]*gtk.Button, 0, len(list))

	var prevBtn, nextBtn *gtk.Button
	var loadGen uint64
	var activeCancels []func()
	var stripCancels []func()
	cancelActive := func() {
		for _, c := range activeCancels {
			if c != nil {
				c()
			}
		}
		activeCancels = nil
	}
	t.viewerCancel = func() {
		cancelActive()
		for _, c := range stripCancels {
			if c != nil {
				c()
			}
		}
		stripCancels = nil
	}

	clearMediaFrame := func() {
		for c := mediaFrame.FirstChild(); c != nil; {
			next := gtk.BaseWidget(c).NextSibling()
			mediaFrame.Remove(c)
			c = next
		}
	}

	setMediaWidget := func(w gtk.Widgetter) {
		clearMediaFrame()
		mediaFrame.Append(w)
	}

	showTexture := func(tex gdk.Texturer) {
		pic := gtk.NewPictureForPaintable(texPaintable(tex))
		pic.SetContentFit(gtk.ContentFitContain)
		pic.SetHExpand(true)
		pic.SetVExpand(true)
		setMediaWidget(pic)
	}

	loadFileIntoStage := func(chatID, path string, gen uint64) {
		l := mediaLoaderFor(t.h)
		req := imageRequest{ChatID: chatID, Path: path, W: 1280, H: 720, Scale: 1, Fit: fitContain}
		if cached, ok := l.Cached(req); ok {
			showTexture(cached.Tex)
			return
		}
		activeCancels = append(activeCancels, l.Load(req, func(tex cachedTexture, err error) {
			if err != nil || t.viewer != root || loadGen != gen {
				return
			}
			showTexture(tex.Tex)
		}))
	}

	showPlaceholder := func(m model.Message) {
		ic := viewerIconImage
		if m.Kind == model.KindVideo {
			ic = viewerIconPlay
		}
		ph := gtk.NewBox(gtk.OrientationVertical, 8)
		ph.SetHAlign(gtk.AlignCenter)
		ph.SetVAlign(gtk.AlignCenter)
		ph.Append(newIcon(ic, 72, ""))
		if m.Media != nil && m.Media.FileName != "" {
			lbl := gtk.NewLabel(m.Media.FileName)
			lbl.AddCSSClass("media-viewer-time")
			lbl.SetEllipsize(pango.EllipsizeEnd)
			lbl.SetMaxWidthChars(40)
			ph.Append(lbl)
		}
		setMediaWidget(ph)
	}

	renderViewer := func() {
		cancelActive()
		loadGen++
		gen := loadGen
		cur := idx
		m := list[cur]

		sID, sName := viewerSender(t.h, m)
		avatar.Update(sID, sName)
		senderLbl.SetText(sName)
		timeLbl.SetText(viewerFormatTime(m.At, hostNow(t.h)))
		updateStarBtn(m.Starred)

		prevBtn.SetSensitive(cur > 0)
		nextBtn.SetSensitive(cur < len(list)-1)

		// Choose the best immediately available file path (decoded off-main-thread via mediaLoaderFor).
		immediatePath := ""
		needRemote := false
		if m.Media != nil {
			if m.Kind == model.KindImage && m.Media.State == model.MediaReady && viewerFileExists(m.Media.LocalPath) {
				immediatePath = m.Media.LocalPath
			} else if viewerFileExists(m.Media.ThumbPath) {
				immediatePath = m.Media.ThumbPath
				if m.Kind == model.KindImage {
					needRemote = true
				}
			} else {
				needRemote = true
			}
		}

		if immediatePath != "" {
			loadFileIntoStage(m.ChatID, immediatePath, gen)
		} else {
			showPlaceholder(m)
		}

		if needRemote && m.ChatID != "" && m.ID != "" {
			dl := mediaDownloadsFor(t.h)
			if m.Kind == model.KindImage && dl.Available() {
				activeCancels = append(activeCancels, dl.Fetch(m.ChatID, m.ID, func(md model.Media, err error) {
					if err != nil || md.LocalPath == "" || t.viewer != root || loadGen != gen {
						return
					}
					if cur >= 0 && cur < len(list) && list[cur].Media != nil {
						cp := *list[cur].Media
						cp.LocalPath = md.LocalPath
						cp.State = model.MediaReady
						list[cur].Media = &cp
					}
					loadFileIntoStage(m.ChatID, md.LocalPath, gen)
				}))
			} else if immediatePath == "" {
				activeCancels = append(activeCancels, dl.Thumbnail(m.ChatID, m.ID, func(tp string) {
					if tp == "" || t.viewer != root || loadGen != gen {
						return
					}
					if cur >= 0 && cur < len(list) && list[cur].Media != nil {
						cp := *list[cur].Media
						if cp.ThumbPath == "" {
							cp.ThumbPath = tp
						}
						list[cur].Media = &cp
					}
					loadFileIntoStage(m.ChatID, tp, gen)
				}))
			}
		}

		txt := strings.Join(strings.Fields(m.Text), " ")
		captionLbl.SetText(txt)
		captionLbl.SetVisible(txt != "")

		for i, sb := range stripBtns {
			if i == cur {
				sb.AddCSSClass("active")
			} else {
				sb.RemoveCSSClass("active")
			}
		}
	}

	prevBtn = gtk.NewButton()
	prevBtn.AddCSSClass("media-viewer-nav")
	prevBtn.SetChild(newIcon(viewerIconPrev, 24, ""))
	prevBtn.SetTooltipText(i18n.T("Previous"))
	setAccessibleLabel(prevBtn, i18n.T("Previous"))
	prevBtn.SetVAlign(gtk.AlignCenter)
	prevBtn.SetCursorFromName("pointer")
	prevBtn.ConnectClicked(func() {
		if idx > 0 {
			idx--
			renderViewer()
		}
	})

	nextBtn = gtk.NewButton()
	nextBtn.AddCSSClass("media-viewer-nav")
	nextBtn.SetChild(newIcon(viewerIconNext, 24, ""))
	nextBtn.SetTooltipText(i18n.T("Next"))
	setAccessibleLabel(nextBtn, i18n.T("Next"))
	nextBtn.SetVAlign(gtk.AlignCenter)
	nextBtn.SetCursorFromName("pointer")
	nextBtn.ConnectClicked(func() {
		if idx < len(list)-1 {
			idx++
			renderViewer()
		}
	})

	stage.Append(prevBtn)
	stage.Append(mediaFrame)
	stage.Append(nextBtn)
	root.Append(stage)

	capScroll := gtk.NewScrolledWindow()
	capScroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	capScroll.SetPropagateNaturalHeight(true)
	capScroll.SetMaxContentHeight(96)
	capScroll.SetChild(captionLbl)
	root.Append(capScroll)

	// --- Bottom filmstrip ---
	for i, item := range list {
		target := i
		tb := gtk.NewButton()
		tb.AddCSSClass("media-viewer-thumb")
		tb.SetSizeRequest(56, 56)
		tb.SetOverflow(gtk.OverflowHidden)
		tb.SetCursorFromName("pointer")

		thumbOv := gtk.NewOverlay()
		thumbOv.SetOverflow(gtk.OverflowHidden)
		ic := viewerIconImage
		if item.Kind == model.KindVideo {
			ic = viewerIconPlay
		}
		ph := gtk.NewBox(gtk.OrientationVertical, 0)
		ph.SetHAlign(gtk.AlignCenter)
		ph.SetVAlign(gtk.AlignCenter)
		ph.SetSizeRequest(56, 56)
		ph.Append(newIcon(ic, 20, ""))
		thumbOv.SetChild(ph)

		stripJob := startGalleryThumb(
			t.h,
			item.ChatID,
			item,
			112,
			func(tex gdk.Texturer) {
				if thumbOv.Root() == nil {
					return
				}
				p := gtk.NewPictureForPaintable(texPaintable(tex))
				p.SetContentFit(gtk.ContentFitCover)
				p.SetCanShrink(true)
				p.SetHAlign(gtk.AlignFill)
				p.SetVAlign(gtk.AlignFill)
				p.SetSizeRequest(56, 56)
				thumbOv.SetChild(p)
			},
			nil,
			nil,
			func() bool { return tb.Mapped() },
		)
		tb.ConnectMap(func() { stripJob.resume() })
		stripCancels = append(stripCancels, stripJob.stop)

		if badge := viewerBadgeText(item); badge != "" {
			lbl := gtk.NewLabel(badge)
			lbl.AddCSSClass("media-hub-tile-badge")
			lbl.SetHAlign(gtk.AlignStart)
			lbl.SetVAlign(gtk.AlignStart)
			thumbOv.AddOverlay(lbl)
		}

		tb.SetChild(thumbOv)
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

	// --- Keyboard navigation (Left / Right / Escape) ---
	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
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
			if idx < len(list)-1 {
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
	root.GrabFocus()
}

func viewerSender(h *Host, m model.Message) (id, name string) {
	if m.FromMe {
		if h != nil {
			id = h.SelfJID()
		}
		return id, i18n.T("You")
	}
	id = m.SenderID
	if id == "" {
		id = m.ChatID
	}
	if h != nil {
		if n, ok := h.Name(id); ok && strings.TrimSpace(n) != "" {
			return id, n
		}
	}
	if s := strings.TrimSpace(m.SenderName); s != "" {
		return id, s
	}
	return id, jidFallbackName(id)
}

func viewerFormatTime(at, now time.Time) string {
	loc := at.Local()
	nloc := now.Local()
	ly, lm, ld := loc.Date()
	ny, nm, nd := nloc.Date()
	clock := view.Clock(loc)
	if ly == ny && lm == nm && ld == nd {
		return i18n.Tf("Today at %s", clock)
	}
	yday := nloc.AddDate(0, 0, -1)
	yy, ym, yd := yday.Date()
	if ly == yy && lm == ym && ld == yd {
		return i18n.Tf("Yesterday at %s", clock)
	}
	return i18n.Tf("%s at %s", view.Date(loc), clock)
}

func viewerBadgeText(m model.Message) string {
	if m.Kind != model.KindVideo {
		return ""
	}
	if m.Media != nil && m.Media.GIF {
		return i18n.T("GIF")
	}
	return i18n.T("VIDEO")
}

func viewerFileExists(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func viewerPost(h *Host, fn func()) {
	if h != nil && h.c != nil && h.c.Post != nil {
		h.c.Post(fn)
		return
	}
	glib.IdleAdd(fn)
}
