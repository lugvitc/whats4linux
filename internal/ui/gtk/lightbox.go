package gtkui

// The lightbox root is a GtkOverlay with the "dialog" accessible role
// (construct-only; gotk4 has no g_object_new with properties for a
// built-in type).

// #cgo pkg-config: gtk4
// #include <gtk/gtk.h>
// #include <stdint.h>
//
// // Keep the viewer's pixel allocation entirely under GTK ownership.
// // Count actual backing buffers, including those still held by a frame.
// static gint w4l_picture_buffers;
// static void w4l_free_picture(gpointer pixels) {
//     g_free(pixels);
//     g_atomic_int_dec_and_test(&w4l_picture_buffers);
// }
// static int w4l_live_pictures(void) {
//     return g_atomic_int_get(&w4l_picture_buffers);
// }
// static void w4l_show_picture(uintptr_t picture, int w, int h, int stride, const void *src) {
//     gsize size = (gsize)stride * h;
//     gpointer pixels = g_memdup2(src, size);
//     g_atomic_int_inc(&w4l_picture_buffers);
//     GBytes *bytes = g_bytes_new_with_free_func(pixels, size, w4l_free_picture, pixels);
//     GdkTexture *tex = gdk_memory_texture_new(w, h, GDK_MEMORY_R8G8B8A8_PREMULTIPLIED, bytes, stride);
//     g_bytes_unref(bytes);
//     gtk_picture_set_paintable(GTK_PICTURE((gpointer)picture), GDK_PAINTABLE(tex));
//     g_object_unref(tex);
// }
//
// static gpointer w4l_lightbox_root(void) {
// 	return g_object_new(GTK_TYPE_OVERLAY, "accessible-role", GTK_ACCESSIBLE_ROLE_DIALOG, NULL);
// }
import "C"

import (
	"context"
	"log"
	"runtime"
	"slices"
	"time"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Lightbox (Lightbox.tsx, M4 Task 6): a full page over the window with
// the picture or video of one message. Escape, × and a click on the
// backdrop close it; a click on the picture toggles fit ↔ 1.5×; ←/→ and
// the side buttons move to older/newer media of the chat (MediaGallery);
// +/−/0, Ctrl+scroll and pinch zoom; dragging pans a zoomed picture.
// Full pictures are decoded off the main thread (shared decode budget)
// into textures only the lightbox holds; closing drops them, cancels its
// decodes and the downloads it started, and releases the video.

const lightboxPageID = "lightbox"

// lightboxVideo is an inline player for a downloaded video (M4 Task 4's
// mediaStream behind a GtkVideo/GtkPicture). Release stops it and frees
// the stream; the lightbox calls it when it moves on or closes.
type lightboxVideo interface {
	Widget() gtk.Widgetter
	TogglePlay()
	Release()
}

// lightboxPlayer creates the inline player (path is a downloaded file,
// gif loops muted). nil until the player task sets it: videos then show
// their poster with a play button that opens the file in the desktop's
// video player.
var lightboxPlayer func(h *Host, path string, gif bool) lightboxVideo

// lightboxLaunch opens msg's downloaded video externally through the
// executable guard (launchMediaFile → checkAndLaunch; tests replace it).
var lightboxLaunch = func(h *Host, chat model.Chat, msg model.Message, path string) {
	launchMediaFile(h, chat, msg, path)
}

func init() {
	setMediaViewer(openLightbox)
	registerLightbox()
}

// registerLightbox registers the lightbox's event handlers, the chat
// watcher and the screenshot actions (init; tests call it after
// isolateExtensions). The viewer hook itself is set once, in init.
func registerLightbox() {
	registerEventHandler(model.EventMediaProgress, "lightbox.progress", onLightboxProgress)
	registerEventHandler(model.EventMessageDeleted, "lightbox.deleted", onLightboxRemoved)
	registerEventHandler(model.EventMessageRemoved, "lightbox.removed", onLightboxRemoved)
	registerChatBanner(ChatBannerSpec{ID: "lightbox.chatwatch", Order: 10000, New: newLightboxChatWatch})
	registerLightboxShots()
}

// lightboxSlot is the open lightbox of a session.
type lightboxSlot struct{ cur *lightbox }

func lightboxSlotOf(h *Host) *lightboxSlot {
	return hostExt(h, "m4.lightbox", func() *lightboxSlot { return &lightboxSlot{} })
}

// openLightbox shows msg of chat in the lightbox (the media viewer hook).
// A message without media is ignored. Main thread only.
func openLightbox(h *Host, chat model.Chat, msg model.Message) {
	if h == nil || msg.Media == nil || msg.ID == "" {
		return
	}
	if chat.ID == "" {
		chat.ID = msg.ChatID
	}
	slot := lightboxSlotOf(h)
	if old := slot.cur; old != nil {
		old.close()
	}
	lb := newLightbox(h, chat, msg)
	if win := h.Window(); win != nil {
		lb.restoreFocus = win.Focus() // given back on close
	}
	h.ShowPage(FullPage{ID: lightboxPageID, Body: lb.root, Fade: true, OnClose: lb.release, OnRemoved: lb.clearItem})
	lb.page = h.u != nil
	slot.cur = lb
}

// openLightboxFor opens msg (a message of chatID the caller already has,
// e.g. a chat-info gallery tile) in the lightbox.
func openLightboxFor(h *Host, chatID string, msg model.Message) {
	openLightbox(h, lightboxChat(h, chatID), msg)
}

// openLightboxByID opens message msgID of chatID: the loaded message when
// the chat shows it, else it is looked up in the chat's media gallery
// off the main thread (a toast says when it cannot be found). done
// (optional) reports whether the lightbox opened.
func openLightboxByID(h *Host, chatID, msgID string, done func(bool)) {
	if done == nil {
		done = func(bool) {}
	}
	if h == nil || chatID == "" || msgID == "" {
		done(false)
		return
	}
	if m, ok := h.Message(chatID, msgID); ok && m.Media != nil {
		openLightboxFor(h, chatID, m)
		done(true)
		return
	}
	gal, ok := h.Backend().(model.MediaGallery)
	if !ok || gal == nil {
		done(false)
		return
	}
	ctx := lightboxCtx(h)
	post := hostPost(h)
	go func() {
		m, err := findGalleryMessage(ctx, gal, chatID, msgID)
		post(func() {
			if err != nil || m.Media == nil {
				if err != nil && ctx.Err() == nil {
					log.Printf("lightbox %s/%s: %v", chatID, msgID, err)
				}
				if ctx.Err() == nil {
					h.Toast(i18n.T("Couldn't find this message in the chat"))
				}
				done(false)
				return
			}
			openLightboxFor(h, chatID, m)
			done(true)
		})
	}()
}

// findGalleryMessage pages the chat's media gallery for msgID (at most
// navScanMax pages). Runs off the main thread.
func findGalleryMessage(ctx context.Context, gal model.MediaGallery, chatID, msgID string) (model.Message, error) {
	var before *model.Cursor
	for range navScanMax {
		page, err := gal.ChatGallery(ctx, chatID, model.GalleryMedia, navPageSize, before)
		if err != nil {
			return model.Message{}, err
		}
		if i := slices.IndexFunc(page, func(m model.Message) bool { return m.ID == msgID }); i >= 0 {
			return page[i], nil
		}
		if len(page) < navPageSize {
			break
		}
		c := model.CursorOf(page[len(page)-1])
		before = &c
	}
	return model.Message{}, model.ErrNotFound
}

// lightboxChat is the chat value for chatID (the open chat's when it is
// that one).
func lightboxChat(h *Host, chatID string) model.Chat {
	if c, ok := h.OpenChat(); ok && c.ID == chatID {
		return c
	}
	return model.Chat{ID: chatID}
}

// lightboxCtx is the session context (cancelled at shutdown).
func lightboxCtx(h *Host) context.Context {
	if c := h.Context(); c != nil && c.Ctx != nil {
		return c.Ctx
	}
	return context.Background()
}

// lightbox is one open lightbox. Main thread only.
type lightbox struct {
	h        *Host
	chat     model.Chat
	msg      model.Message // shown
	nav      *mediaNav
	gal      model.MediaGallery // nil: no arrows
	openChat string             // the chat open under the lightbox when it opened

	ctx      context.Context // cancelled on release
	cancel   context.CancelFunc
	post     func(func())
	loader   *mediaLoader // uncached full pictures; nil after release
	page     bool         // shown with Host.ShowPage
	closed   bool
	onClosed func() // tests

	// widgets
	root      *gtk.Overlay
	sw        *gtk.ScrolledWindow
	fixed     *gtk.Fixed
	pic       *gtk.Picture
	name      *gtk.Label
	when      *gtk.Label
	save      *gtk.Button
	gotoMsg   *gtk.Button // "Go to message" (lightbox_goto.go)
	closeBtn  *gtk.Button
	prev      *gtk.Button // older
	next      *gtk.Button // newer
	busy      *gtk.Box
	transfer  *mediaOverlay
	fetching  bool
	spinner   *gtk.Spinner
	progress  *gtk.Label
	status    *gtk.Box
	statusMsg *gtk.Label
	retry     *gtk.Button
	play      *gtk.Button
	caption   *gtk.Label
	videoSlot *gtk.Box
	bar       *gtk.Box
	layer     *gtk.Widget   // the full-page layer while shown
	blocked   []*gtk.Widget // widgets made unfocusable while shown

	restoreFocus gtk.Widgetter // the window's focus when the lightbox opened

	// the shown item
	gen       uint64
	tickets   []func()
	tex       *cachedTexture // metadata only for full pictures; GTK owns the pixels
	full      bool           // tex is the full picture
	fullDone  bool           // the full picture is shown or failed for good
	fullPath  string         // the file the full picture was decoded from
	fullBox   [2]int         // the decode box of the full picture (0: none)
	thumbDone bool           // the thumbnail lookup finished
	startedDL bool           // this lightbox started the download of the item
	video     lightboxVideo

	// layout and zoom
	z        zoomState
	vw, vh   int // viewport at the last layout
	fw, fh   int // fitted picture size at the last layout
	px, py   float64
	dragZ    zoomState
	pinchZ   zoomState
	relayout coreglib.SourceHandle // pending idle relayout (0 = none)
	redecode coreglib.SourceHandle // pending re-decode of the full picture (0 = none)

	olderBusy, newerBusy bool // gallery requests in flight
}

// installPicture runs on the GTK thread only for a decode with a live ticket.
// Let GtkPicture and the renderer hold the only references to the full
// texture. Wrapping it or its GBytes in Go would postpone release until GC.
// The loader returns only the dimensions and cost for zoom and diagnostics.
func (lb *lightbox) installPicture(d decodeResult) cachedTexture {
	img := d.Img // full-resolution requests are always stills
	if img.W <= 0 || img.H <= 0 || img.Stride < 4*img.W || len(img.Pix)/img.Stride < img.H {
		return cachedTexture{}
	}
	C.w4l_show_picture(C.uintptr_t(nativeOf(lb.pic)), C.int(img.W), C.int(img.H),
		C.int(img.Stride), unsafe.Pointer(&img.Pix[0]))
	runtime.KeepAlive(lb.pic)
	return cachedTexture{W: img.W, H: img.H, Cost: img.Bytes()}
}

func livePictureBuffers() int { return int(C.w4l_live_pictures()) }

func newLightbox(h *Host, chat model.Chat, msg model.Message) *lightbox {
	lb := &lightbox{h: h, chat: chat, msg: msg, nav: newMediaNav(msg), post: hostPost(h), z: fitZoom()}
	if c, ok := h.OpenChat(); ok {
		lb.openChat = c.ID
	}
	if g, ok := h.Backend().(model.MediaGallery); ok && g != nil {
		lb.gal = g
	}
	lb.ctx, lb.cancel = context.WithCancel(lightboxCtx(h))
	lb.loader = newMediaLoaderCtx(lb.post, decodeRequestCtx, lb.installPicture)
	lb.loader.workers, lb.loader.maxPending = 1, 2
	// Only the displayed picture owns the full decode. Navigating or
	// replacing it on zoom drops that reference, even before close.
	lb.loader.cache = nil
	lb.build()
	lb.show(msg)
	lb.pageNav()
	return lb
}

// newLightboxRoot is a GtkOverlay with the dialog accessible role.
func newLightboxRoot() *gtk.Overlay {
	obj := coreglib.Take(unsafe.Pointer(C.w4l_lightbox_root()))
	if ov, ok := obj.Cast().(*gtk.Overlay); ok {
		return ov
	}
	return gtk.NewOverlay() // not reached: the type is a GtkOverlay
}

// Icons (Material, as WhatsApp Web's viewer).
var (
	iconLightboxClose = iconDef{24, "M19 6.41 17.59 5 12 10.59 6.41 5 5 6.41 10.59 12 5 17.59 6.41 19 12 13.41 17.59 19 19 17.59 13.41 12z"}
	iconLightboxPrev  = iconDef{24, "M15.41 7.41 14 6l-6 6 6 6 1.41-1.41L10.83 12z"}
	iconLightboxNext  = iconDef{24, "M10 6 8.59 7.41 13.17 12l-4.58 4.59L10 18l6-6z"}
	iconLightboxPlay  = iconDef{24, "M8 5v14l11-7z"}
)

// lightboxButton is an icon-only button with a tooltip and the same
// accessible label.
func lightboxButton(icon iconDef, size int, label, class string, f func()) *gtk.Button {
	b := gtk.NewButton()
	b.SetChild(newIcon(icon, size, "lightbox-icon"))
	b.AddCSSClass(class)
	b.SetTooltipText(label)
	b.SetFocusOnClick(false) // a click keeps the focus on the lightbox (its keys)
	b.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(label)})
	b.ConnectClicked(f)
	return b
}

func (lb *lightbox) build() {
	lb.pic = gtk.NewPicture()
	lb.pic.SetCanShrink(true)
	lb.pic.SetContentFit(gtk.ContentFitContain)
	lb.pic.AddCSSClass("lightbox-picture")
	lb.fixed = gtk.NewFixed()
	lb.fixed.Put(lb.pic, 0, 0)
	lb.sw = gtk.NewScrolledWindow()
	lb.sw.SetPolicy(gtk.PolicyExternal, gtk.PolicyExternal) // no scrollbars, size independent of the picture
	lb.sw.SetKineticScrolling(false)                        // no deceleration ticks
	lb.sw.SetChild(lb.fixed)
	lb.sw.SetHExpand(true)
	lb.sw.SetVExpand(true)
	lb.sw.AddCSSClass("lightbox-stage")
	lb.sw.HAdjustment().ConnectChanged(lb.adjChanged)
	lb.sw.VAdjustment().ConnectChanged(lb.adjChanged)
	lb.installGestures()

	lb.videoSlot = gtk.NewBox(gtk.OrientationVertical, 0)
	lb.videoSlot.AddCSSClass("lightbox-video")
	lb.videoSlot.SetVisible(false)

	lb.root = newLightboxRoot()
	lb.root.AddCSSClass("lightbox")
	lb.root.SetHExpand(true)
	lb.root.SetVExpand(true)
	lb.root.SetFocusable(true)
	lb.root.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyModal},
		[]coreglib.Value{*coreglib.NewValue(i18n.T("Media viewer")), *coreglib.NewValue(true)})
	lb.root.SetChild(lb.sw)

	lb.buildBar()
	lb.prev = lightboxButton(iconLightboxPrev, 28, i18n.T("Previous"), "lightbox-nav", func() { lb.step(true) })
	lb.prev.SetHAlign(gtk.AlignStart)
	lb.prev.SetVAlign(gtk.AlignCenter)
	lb.next = lightboxButton(iconLightboxNext, 28, i18n.T("Next"), "lightbox-nav", func() { lb.step(false) })
	lb.next.SetHAlign(gtk.AlignEnd)
	lb.next.SetVAlign(gtk.AlignCenter)

	lb.spinner = gtk.NewSpinner()
	lb.spinner.SetSizeRequest(36, 36)
	lb.progress = gtk.NewLabel("")
	lb.progress.AddCSSClass("lightbox-progress")
	lb.busy = gtk.NewBox(gtk.OrientationVertical, 8)
	lb.busy.AddCSSClass("lightbox-busy")
	lb.transfer = newMediaOverlay(nil, func() {
		if lb.fetching {
			mediaDownloadsFor(lb.h).Cancel(lb.chat.ID, lb.msg.ID)
		}
	})
	lb.busy.Append(lb.transfer.Root())
	lb.busy.Append(lb.spinner)
	lb.busy.Append(lb.progress)
	lb.busy.SetHAlign(gtk.AlignCenter)
	lb.busy.SetVAlign(gtk.AlignCenter)
	lb.busy.SetCanTarget(true)
	lb.busy.SetVisible(false)

	lb.statusMsg = gtk.NewLabel("")
	lb.statusMsg.AddCSSClass("lightbox-status-text")
	lb.retry = gtk.NewButtonWithLabel(i18n.T("Retry"))
	lb.retry.AddCSSClass("lightbox-retry")
	lb.retry.SetFocusOnClick(false)
	lb.retry.ConnectClicked(lb.reload)
	lb.status = gtk.NewBox(gtk.OrientationVertical, 12)
	lb.status.AddCSSClass("lightbox-status")
	lb.status.Append(lb.statusMsg)
	lb.status.Append(lb.retry)
	lb.status.SetHAlign(gtk.AlignCenter)
	lb.status.SetVAlign(gtk.AlignCenter)
	lb.status.SetVisible(false)

	lb.play = lightboxButton(iconLightboxPlay, 36, i18n.T("Play video"), "lightbox-play", lb.togglePlay)
	lb.play.SetHAlign(gtk.AlignCenter)
	lb.play.SetVAlign(gtk.AlignCenter)
	lb.play.SetVisible(false)

	lb.caption = gtk.NewLabel("")
	lb.caption.AddCSSClass("lightbox-caption")
	lb.caption.SetWrap(true)
	lb.caption.SetMaxWidthChars(80)
	lb.caption.SetLines(3)
	lb.caption.SetEllipsize(pango.EllipsizeEnd)
	lb.caption.SetJustify(gtk.JustifyCenter)
	lb.caption.SetSelectable(false)
	lb.caption.SetHAlign(gtk.AlignCenter)
	lb.caption.SetVAlign(gtk.AlignEnd)
	lb.caption.SetCanTarget(false)

	for _, w := range []gtk.Widgetter{lb.videoSlot, lb.busy, lb.status, lb.play, lb.caption, lb.prev, lb.next, lb.bar} {
		lb.root.AddOverlay(w)
		lb.root.SetMeasureOverlay(w, false)
	}

	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool { return lb.key(keyval, state) })
	lb.root.AddController(keys)
	lb.root.ConnectMap(func() {
		lb.trap()
		lb.root.GrabFocus()
	})
}

// buildBar builds the top bar: sender and time, Go to message, Save
// (when a saver is set) and ×.
func (lb *lightbox) buildBar() {
	lb.name = gtk.NewLabel("")
	lb.name.AddCSSClass("lightbox-name")
	lb.name.SetXAlign(0)
	lb.name.SetEllipsize(pango.EllipsizeEnd)
	lb.when = gtk.NewLabel("")
	lb.when.AddCSSClass("lightbox-when")
	lb.when.SetXAlign(0)
	who := gtk.NewBox(gtk.OrientationVertical, 0)
	who.Append(lb.name)
	who.Append(lb.when)
	who.SetHExpand(true)

	lb.save = lightboxButton(iconMediaDownload, 24, i18n.T("Save"), "lightbox-action", func() {
		if !lb.closed {
			saveMediaToDownloads(lb.h, lb.chat, lb.msg)
		}
	})
	lb.closeBtn = lightboxButton(iconLightboxClose, 28, i18n.T("Close (Esc)"), "lightbox-close", lb.close)

	lb.bar = gtk.NewBox(gtk.OrientationHorizontal, 8)
	lb.bar.AddCSSClass("lightbox-bar")
	lb.bar.SetVAlign(gtk.AlignStart)
	lb.bar.Append(who)
	lb.gotoMsg = lightboxButton(iconLightboxGoto, 24, i18n.T("Go to message"), "lightbox-action", lb.goToMessage)
	lb.bar.Append(lb.gotoMsg)
	lb.bar.Append(lb.save)
	lb.bar.Append(lb.closeBtn)
}

// show makes m the shown item.
func (lb *lightbox) show(m model.Message) {
	lb.resetItem()
	lb.msg = m
	lb.z = fitZoom()
	sender := m.SenderName
	switch {
	case m.FromMe:
		sender = i18n.T("You")
	case sender == "":
		if n, ok := lb.h.Name(m.SenderID); ok && n != "" {
			sender = n
		} else if lb.chat.Name != "" && lb.chat.Kind != model.ChatGroup {
			sender = lb.chat.Name
		} else {
			sender = view.PhoneLabel(m.SenderID)
		}
	}
	lb.name.SetText(sender)
	when := ""
	if !m.At.IsZero() {
		when = view.VoteTimeLabel(m.At.Local(), lb.now())
	}
	lb.when.SetText(when)
	caption, _ := view.CaptionRichWithNames(m, lb.h.Name)
	lb.caption.SetText(caption)
	lb.caption.SetVisible(m.Text != "")
	lb.save.SetVisible(mediaSaver != nil && m.Media != nil && m.Media.State != model.MediaExpired)
	what := i18n.T("Photo")
	if m.Kind == model.KindVideo {
		what = i18n.T("Video")
	}
	alt := what + ", " + sender
	if when != "" {
		alt += ", " + when
	}
	lb.pic.SetAlternativeText(alt)
	lb.root.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription}, []coreglib.Value{*coreglib.NewValue(alt)})
	lb.load()
	lb.updateNav()
	lb.layout()
}

func (lb *lightbox) now() time.Time {
	if c := lb.h.Context(); c != nil && c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// resetItem cancels everything the shown item started and clears it.
func (lb *lightbox) resetItem() {
	lb.stopItem()
	lb.clearItem()
}

// stopItem cancels everything the shown item started: loads, downloads,
// the player (its poster shows again in its place). What it shows stays.
func (lb *lightbox) stopItem() {
	lb.gen++
	for _, c := range lb.tickets {
		c()
	}
	lb.tickets = nil
	if lb.video != nil {
		v := lb.video
		lb.video = nil
		safeCall("lightbox video release", v.Release)
		lb.videoSlot.SetVisible(false)
		for c := lb.videoSlot.FirstChild(); c != nil; c = lb.videoSlot.FirstChild() {
			lb.videoSlot.Remove(c)
		}
		lb.sw.SetVisible(true)
	}
	lb.fetching = false
	lb.cancelOwnDownload()
	lb.cancelRedecode()
	lb.setBusy(false, 0)
}

// clearItem clears what the shown item shows (the page's OnRemoved: a
// closed lightbox keeps its picture while it fades out).
func (lb *lightbox) clearItem() {
	lb.setThumbnail(nil)
	lb.fullDone, lb.thumbDone = false, false
	lb.status.SetVisible(false)
	lb.setShown(&lb.play.Widget, false)
	lb.fullPath, lb.fullBox = "", [2]int{}
}

// cancelOwnDownload cancels the download this lightbox started for the
// shown item unless a bubble shows it.
func (lb *lightbox) cancelOwnDownload() {
	if !lb.startedDL {
		return
	}
	lb.startedDL = false
	d := mediaDownloadsFor(lb.h)
	k := mediaKey{lb.chat.ID, lb.msg.ID}
	if d.Downloading(k.chat, k.msg) && !d.Held(k.chat, k.msg) {
		d.stopDownload(k.chat, k.msg, false)
	}
}

// step moves to the next older (←) or newer (→) item.
func (lb *lightbox) step(older bool) {
	if lb.closed {
		return
	}
	var m model.Message
	var ok bool
	if older {
		m, ok = lb.nav.Older()
	} else {
		m, ok = lb.nav.Newer()
	}
	if !ok {
		return
	}
	lb.show(m)
	lb.pageNav()
}

// updateNav shows the side buttons that can move (none without a
// gallery).
func (lb *lightbox) updateNav() {
	lb.setShown(&lb.prev.Widget, lb.gal != nil && lb.nav.HasOlder())
	lb.setShown(&lb.next.Widget, lb.gal != nil && lb.nav.HasNewer())
}

// setShown shows or hides w; hiding the focused widget (a side button
// reached with Tab and pressed to the end) gives the focus back to the
// lightbox, so its keys keep working.
func (lb *lightbox) setShown(w *gtk.Widget, on bool) {
	if !on && w.IsFocus() && lb.root.Mapped() {
		w.SetVisible(false)
		lb.root.GrabFocus()
		return
	}
	w.SetVisible(on)
}

// pageNav asks the gallery for older/newer neighbours when the shown
// item nears an end of what is kept.
func (lb *lightbox) pageNav() {
	if lb.gal == nil || lb.closed {
		return
	}
	gal, ctx, chatID := lb.gal, lb.ctx, lb.chat.ID
	if c, ok := lb.nav.NeedOlder(); ok && !lb.olderBusy {
		lb.olderBusy = true
		go func() {
			page, err := gal.ChatGallery(ctx, chatID, model.GalleryMedia, navPageSize, c)
			lb.post(func() {
				lb.olderBusy = false
				if lb.closed {
					return
				}
				if err != nil {
					log.Printf("lightbox gallery %s: %v", chatID, err)
					lb.nav.SetEnd(true) // no retry loop; reopening the lightbox retries
				} else {
					lb.nav.AddPageFrom(page, true, len(page) < navPageSize, *c) // dropped: asked again below
				}
				lb.updateNav()
				lb.pageNav()
			})
		}()
	}
	if c, ok := lb.nav.NeedNewer(); ok && !lb.newerBusy {
		lb.newerBusy = true
		above := *c
		go func() {
			fetch := func(before *model.Cursor) ([]model.Message, error) {
				return gal.ChatGallery(ctx, chatID, model.GalleryMedia, navPageSize, before)
			}
			newer, top, err := scanNewer(fetch, above, navPageSize, navPageSize, navScanMax)
			lb.post(func() {
				lb.newerBusy = false
				if lb.closed {
					return
				}
				if err != nil {
					if ctx.Err() == nil {
						log.Printf("lightbox gallery %s: %v", chatID, err)
					}
					lb.nav.SetEnd(false)
				} else {
					lb.nav.AddPageFrom(newer, false, top, above) // dropped: asked again below
				}
				lb.updateNav()
				lb.pageNav()
			})
		}()
	}
}

// key handles the lightbox keys: Escape, ←/→, +/−/0 and Space.
func (lb *lightbox) key(keyval uint, state gdk.ModifierType) bool {
	if lb.closed || state&gdk.AltMask != 0 {
		return false
	}
	switch keyval {
	case gdk.KEY_Escape:
		lb.close()
	case gdk.KEY_Left, gdk.KEY_KP_Left:
		lb.step(true)
	case gdk.KEY_Right, gdk.KEY_KP_Right:
		lb.step(false)
	case gdk.KEY_plus, gdk.KEY_equal, gdk.KEY_KP_Add:
		lb.zoomCentre(zoomStep)
	case gdk.KEY_minus, gdk.KEY_underscore, gdk.KEY_KP_Subtract:
		lb.zoomCentre(1 / zoomStep)
	case gdk.KEY_0, gdk.KEY_KP_0:
		lb.setZoom(fitZoom())
	case gdk.KEY_space:
		if lb.msg.Kind != model.KindVideo || lb.focusOnButton() {
			return false
		}
		lb.togglePlay()
	default:
		return false
	}
	return true
}

// focusOnButton reports whether a button inside the lightbox has the
// focus (Space activates it instead).
func (lb *lightbox) focusOnButton() bool {
	r := lb.root.Root()
	if r == nil {
		return false
	}
	_, ok := r.Focus().(*gtk.Button)
	return ok
}

// close closes the lightbox (its page when shown as one).
func (lb *lightbox) close() {
	if lb.closed {
		return
	}
	if lb.page {
		lb.h.ClosePage(lightboxPageID) // runs release (OnClose)
	}
	lb.release()
}

// release frees everything (idempotent): tickets, the video, the
// downloads it started, pending gallery requests and the focus trap. The
// shown picture goes when the page has faded out (clearItem, OnRemoved),
// at once without a page.
func (lb *lightbox) release() {
	if lb.closed {
		return
	}
	lb.stopItem()
	if !lb.page {
		lb.clearItem()
	}
	lb.closed = true
	lb.cancel()
	lb.loader = nil
	noteHeapDrop()
	if lb.relayout != 0 {
		coreglib.SourceRemove(lb.relayout)
		lb.relayout = 0
	}
	lb.cancelRedecode()
	lb.untrap()
	lb.giveBackFocus()
	if s := lightboxSlotOf(lb.h); s.cur == lb {
		s.cur = nil
	}
	callIf(lb.onClosed)
}

// giveBackFocus returns the focus to the widget that had it when the
// lightbox opened, while it is still shown and focusable.
func (lb *lightbox) giveBackFocus() {
	if lb.restoreFocus == nil {
		return
	}
	w := gtk.BaseWidget(lb.restoreFocus)
	lb.restoreFocus = nil
	if w.Mapped() && w.Focusable() && w.CanFocus() && w.Sensitive() {
		w.GrabFocus()
	}
}

// trap makes the full-page layer transparent (the backdrop dims the
// chat) and every other overlay child unfocusable, so Tab stays inside.
func (lb *lightbox) trap() {
	p := lb.root.Parent()
	if p == nil || lb.layer != nil || lb.closed {
		return
	}
	lb.layer = gtk.BaseWidget(p)
	lb.layer.AddCSSClass("lightbox-layer")
	ov := lb.layer.Parent()
	if ov == nil {
		return
	}
	self := coreglib.InternObject(lb.layer).Native()
	for c := gtk.BaseWidget(ov).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		w := gtk.BaseWidget(c)
		if coreglib.InternObject(w).Native() == self || !w.CanFocus() {
			continue
		}
		w.SetCanFocus(false)
		lb.blocked = append(lb.blocked, w)
	}
}

// untrap undoes trap.
func (lb *lightbox) untrap() {
	if lb.layer != nil {
		lb.layer.RemoveCSSClass("lightbox-layer")
		lb.layer = nil
	}
	for _, w := range lb.blocked {
		w.SetCanFocus(true)
	}
	lb.blocked = nil
}

// settled reports that the shown item shows what it will show for now
// (screenshot readiness).
func (lb *lightbox) settled() bool {
	if lb.closed || lb.olderBusy || lb.newerBusy || lb.redecode != 0 || (lb.loader != nil && !lb.loader.Idle()) {
		return false
	}
	if lb.msg.Kind == model.KindVideo || lb.msg.Media == nil {
		return lb.thumbDone
	}
	return lb.fullDone && lb.thumbDone
}

// --- events ----------------------------------------------------------

// onLightboxProgress applies a download state change to the open
// lightbox (its neighbours and the shown item's progress).
func onLightboxProgress(h *Host, ev model.Event) {
	lb := lightboxSlotOf(h).cur
	if lb == nil || lb.closed || ev.Media == nil || len(ev.MessageIDs) == 0 || ev.ChatID != lb.chat.ID {
		return
	}
	id := ev.MessageIDs[0]
	if id == lb.msg.ID {
		md := *ev.Media
		lb.msg.Media = &md
		lb.nav.Update(lb.msg)
		if md.State == model.MediaDownloading && !lb.full {
			lb.setBusy(true, md.Progress)
		}
		return
	}
	for _, m := range lb.nav.items {
		if m.ID == id {
			md := *ev.Media
			m.Media = &md
			lb.nav.Update(m)
			return
		}
	}
}

// onLightboxRemoved closes the lightbox when its message is deleted and
// forgets deleted neighbours.
func onLightboxRemoved(h *Host, ev model.Event) {
	lb := lightboxSlotOf(h).cur
	if lb == nil || lb.closed || ev.ChatID != lb.chat.ID {
		return
	}
	for _, id := range ev.MessageIDs {
		if id == lb.msg.ID {
			lb.close()
			return
		}
		lb.nav.Remove(id)
	}
	lb.updateNav()
}

// lightboxChatWatch closes the lightbox when another chat opens under it
// (a notification click) or the chat view closes. It is an invisible
// chat banner: banners hear every chat the view opens.
type lightboxChatWatch struct {
	h    *Host
	root *gtk.Box
}

func newLightboxChatWatch(h *Host) ChatBanner {
	w := &lightboxChatWatch{h: h, root: gtk.NewBox(gtk.OrientationVertical, 0)}
	w.root.SetVisible(false)
	return w
}

func (w *lightboxChatWatch) Root() gtk.Widgetter { return w.root }

func (w *lightboxChatWatch) SetChat(chat model.Chat) {
	if lb := lightboxSlotOf(w.h).cur; lb != nil && chat.ID != lb.openChat {
		lb.close()
	}
}
