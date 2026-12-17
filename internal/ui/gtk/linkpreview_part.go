package gtkui

import (
	"context"
	"errors"
	"log"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Link previews (React LinkPreview.tsx): the card under a message's text —
// a fixed 160 px poster area when the preview has a poster, the title (2
// lines), the description (2 lines) and the domain. Click or Enter opens
// the URL. A poster shipped only as a reference is downloaded with
// model.LinkPreviewer once the card stayed bound for 200 ms (one request
// per message in flight, 48 paths remembered); the message is then
// updated with the poster's path. The URL itself is never fetched.

const (
	posterDecodeW     = 576 // poster decode width (cards fill the bubble)
	linkPreviewMinW   = 240 // card minimum width
	linkPreviewImageH = 160 // h-40
	// linkLabelChars caps the labels' natural width, so a card does not
	// widen a short message's bubble much past 288 px.
	linkLabelChars     = 34
	linkTextMax        = 4096 // bytes of title / description kept
	posterCacheEntries = 48
	posterTimeout      = 30 * time.Second
	posterRetryAfter   = time.Minute
	posterConcurrency  = 4
	posterFailedMax    = 256
	posterExtKey       = "m3.linkpreview.posters"
	linkPartsExtKey    = "m3.linkpreview.parts"
	maxPreviewURL      = 64 << 10 // longer URLs show no domain
)

// posterDelay is how long a card must stay bound before its poster is
// requested (React: 200 ms in view).
var posterDelay = 200 * time.Millisecond

// posterAfter runs f on the main loop after d; cancel stops it. Tests
// replace it.
var posterAfter = func(d time.Duration, f func()) (cancel func()) {
	done := false
	id := glib.TimeoutAdd(uint(d/time.Millisecond), func() bool {
		done = true // the source is removed by returning false
		f()
		return false
	})
	return func() {
		if !done {
			done = true
			glib.SourceRemove(id)
		}
	}
}

// linkPreviewOpen opens a card's URL (the app's link opener; tests
// replace it).
var linkPreviewOpen = openLink

func init() { registerLinkPreviewExtensions() }

// registerLinkPreviewExtensions registers the link preview part and the
// "m3-linkpreview" screenshot action (init; tests call it after
// isolateExtensions).
func registerLinkPreviewExtensions() {
	registerBubblePart(BubblePartSpec{ID: "linkpreview", Slot: SlotBelowText, Order: 10, New: newLinkPreviewPart})
	registerScreenshotAction("m3-linkpreview", m3ShotLinkPreview)
}

// previewDomain is the host of rawURL as it may be displayed
// (safeLinkHost: punycode for non-ASCII), without "www." and port; a URL
// without a scheme is read as http. "" when it has no usable host or
// holds a control or format character (bidi override, zero-width).
func previewDomain(rawURL string) string {
	raw := strings.TrimSpace(rawURL)
	if raw == "" || len(raw) > maxPreviewURL || strings.Contains(raw, " ") || hasUnsafeDisplayRune(raw) {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(safeLinkHost(u.Hostname()), "www.")
}

// previewTooltip is the card's tooltip: the URL it opens as safe text
// (safeLinkText), "" (no tooltip) when it cannot be shown safely.
func previewTooltip(rawURL string) string {
	raw := strings.TrimSpace(rawURL)
	if hasUnsafeDisplayRune(raw) {
		return ""
	}
	return safeLinkText(previewOpenURL(raw))
}

// previewOpenURL is the URL a card opens: rawURL, with "https://" added
// when it has no scheme.
func previewOpenURL(rawURL string) string {
	raw := strings.TrimSpace(rawURL)
	if raw != "" && !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	return raw
}

// posterWanted: the preview has a poster that is not on disk yet.
func posterWanted(lp *model.LinkPreview) bool {
	return lp != nil && lp.ThumbPath == "" && lp.HasPoster
}

// posterKey identifies a message's poster.
func posterKey(chatID, id string) string { return chatID + "\x00" + id }

// posterState is a Host's poster downloads. Main thread only.
type posterState struct {
	paths    *lru[string, string] // key → poster path ("" = the preview has none)
	inflight map[string]*posterFetch
	failed   map[string]time.Time // key → last failure (retried after posterRetryAfter)
	sem      chan struct{}        // bounds concurrent downloads
	now      func() time.Time
}

func posterStateOf(h *Host) *posterState {
	return hostExt(h, posterExtKey, func() *posterState {
		return &posterState{
			paths:    newLRU[string, string](posterCacheEntries, posterCacheEntries),
			inflight: map[string]*posterFetch{},
			failed:   map[string]time.Time{},
			sem:      make(chan struct{}, posterConcurrency),
			now:      time.Now,
		}
	})
}

// posterFetch is one in-flight poster download, shared by the cards
// showing that message; the last card to let go cancels it.
type posterFetch struct {
	cancel context.CancelFunc
	refs   int
}

// fetchPoster downloads the poster of chatID/id off the main thread
// (model.LinkPreviewer) unless it is cached or failed less than
// posterRetryAfter ago; a download already in flight is shared. Success
// caches the path and updates the loaded message: ThumbPath set, or
// HasPoster cleared when the preview turned out to have none. A failure
// leaves the placeholder. release (call it on unbind; idempotent) lets
// go of the download: once no card waits for it, it is cancelled, and a
// download still queued for a slot never starts.
func fetchPoster(h *Host, chatID, id string) (release func()) {
	release = func() {}
	lp, ok := h.Backend().(model.LinkPreviewer)
	if !ok || chatID == "" || id == "" {
		return release
	}
	st := posterStateOf(h)
	key := posterKey(chatID, id)
	if _, ok := st.paths.Peek(key); ok {
		return release
	}
	if f := st.inflight[key]; f != nil && f.refs > 0 {
		f.refs++
		return f.releaser()
	}
	// A download every card let go of is cancelled (its result is not
	// posted yet): start a new one rather than join it.
	if at, ok := st.failed[key]; ok && st.now().Sub(at) < posterRetryAfter {
		return release
	}
	base := context.Background()
	if c := h.Context(); c != nil && c.Ctx != nil {
		base = c.Ctx
	}
	ctx, cancel := context.WithCancel(base)
	f := &posterFetch{cancel: cancel, refs: 1}
	st.inflight[key] = f
	post := hostPost(h)
	go func() {
		defer cancel()
		path, err := downloadPoster(ctx, st.sem, lp, chatID, id)
		post(func() { st.fetched(h, f, chatID, id, path, err) })
	}()
	return f.releaser()
}

// releaser is a card's idempotent hold on f.
func (f *posterFetch) releaser() func() {
	done := false
	return func() {
		if done {
			return
		}
		done = true
		if f.refs--; f.refs <= 0 {
			f.cancel()
		}
	}
}

// downloadPoster waits for a download slot of sem and asks lp for the
// poster; a cancelled ctx returns before taking the slot.
func downloadPoster(ctx context.Context, sem chan struct{}, lp model.LinkPreviewer, chatID, id string) (string, error) {
	select {
	case sem <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-sem }()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, posterTimeout)
	defer cancel()
	return lp.LinkPreviewImagePath(cctx, chatID, id)
}

// fetched records the outcome of f (main thread): a cancelled download
// is forgotten, a failure backs off, a path is cached and shown.
func (st *posterState) fetched(h *Host, f *posterFetch, chatID, id, path string, err error) {
	if h.Ext(posterExtKey, nil) != st {
		return // logged out meanwhile
	}
	key := posterKey(chatID, id)
	if st.inflight[key] == f {
		delete(st.inflight, key)
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return // no card waits for it any more
		}
		log.Printf("link preview poster %s/%s: %v", chatID, id, err)
		if len(st.failed) >= posterFailedMax {
			clear(st.failed)
		}
		st.failed[key] = st.now()
		return
	}
	delete(st.failed, key)
	st.paths.Add(key, path, 1)
	h.UpdateMessage(chatID, id, func(m model.Message) model.Message { return withPoster(m, path) })
}

// withPoster returns m with a new LinkPreview carrying path ("" clears
// HasPoster: the preview has no usable poster). m is not mutated.
func withPoster(m model.Message, path string) model.Message {
	if m.LinkPreview == nil {
		return m
	}
	lp := *m.LinkPreview
	if path == "" {
		lp.HasPoster = false
	} else {
		lp.ThumbPath = path
	}
	m.LinkPreview = &lp
	return m
}

// linkPreviewPart is the preview card of one timeline row.
type linkPreviewPart struct {
	h     *Host
	root  *gtk.Button
	image *gtk.Overlay // the fixed poster area
	pic   *gtk.Picture
	title *gtk.Label
	desc  *gtk.Label
	dom   *gtk.Label

	bound   bool
	gen     uint64
	chatID  string
	msgID   string
	url     string
	path    string // poster file shown or loading ("" = placeholder)
	shown   bool   // the poster texture shows
	waiting bool   // a poster is expected (timer, download or decode pending)
	stop    []func()
}

func newLinkPreviewPart(h *Host) BubblePart {
	p := &linkPreviewPart{h: h}
	p.title = previewLabel("link-preview-title", 2)
	p.desc = previewLabel("link-preview-desc", 2)
	p.dom = previewLabel("link-preview-domain", 1)

	area := gtk.NewBox(gtk.OrientationVertical, 0)
	area.AddCSSClass("link-preview-poster")
	area.SetSizeRequest(-1, linkPreviewImageH)
	p.pic = gtk.NewPicture()
	p.pic.SetCanShrink(true)
	p.pic.SetContentFit(gtk.ContentFitCover)
	p.pic.SetAlternativeText("")
	p.image = gtk.NewOverlay()
	p.image.SetOverflow(gtk.OverflowHidden)
	p.image.SetChild(area)
	p.image.AddOverlay(p.pic)
	p.image.SetMeasureOverlay(p.pic, false) // the poster never resizes the card

	body := gtk.NewBox(gtk.OrientationVertical, 0)
	body.AddCSSClass("link-preview-body")
	body.Append(p.title)
	body.Append(p.desc)
	body.Append(p.dom)

	card := gtk.NewBox(gtk.OrientationVertical, 0)
	card.Append(p.image)
	card.Append(body)

	p.root = gtk.NewButton()
	p.root.AddCSSClass("link-preview")
	// The card fills the bubble's width (WhatsApp Web), not React's 288 px
	// cap: GTK measures a start-aligned height-for-width widget's width
	// for its allocated height, where a wrapping label (ellipsizing
	// forced off) asks for the width that fits its whole text in that
	// height. A clamping layout manager would need a gotk4 subclass, which
	// neither v0.3.1 nor v0.4.1 can create with LayoutManagerOverrides
	// (v0.4.1 panics in instance init: it asserts the parent's overrides
	// to ObjectOverrides); a C GtkCustomLayout like chatlayout.go would do.
	p.root.SetSizeRequest(linkPreviewMinW, -1)
	p.root.SetOverflow(gtk.OverflowHidden)
	p.root.SetChild(card)
	p.root.ConnectClicked(p.activate)

	return p
}

// previewLabel is a wrapping label of the card clamped to lines lines.
func previewLabel(class string, lines int) *gtk.Label {
	l := gtk.NewLabel("")
	l.AddCSSClass(class)
	l.SetXAlign(0)
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar)
	l.SetLines(lines)
	l.SetEllipsize(pango.EllipsizeEnd)
	l.SetMaxWidthChars(linkLabelChars)
	return l
}

func (p *linkPreviewPart) Root() gtk.Widgetter { return p.root }

// Bind shows b.Msg's preview card; false (hidden) without one.
func (p *linkPreviewPart) Bind(b BubbleBinding) bool {
	p.Unbind()
	lp := b.Msg.LinkPreview
	if lp == nil {
		return false
	}
	p.bound = true
	p.chatID, p.msgID, p.url = b.Chat.ID, b.Msg.ID, lp.URL
	if p.chatID == "" {
		p.chatID = b.Msg.ChatID
	}
	setPreviewText(p.title, lp.Title)
	setPreviewText(p.desc, lp.Description)
	setPreviewText(p.dom, previewDomain(lp.URL))
	setTooltip(p.root, previewTooltip(lp.URL))
	trackLinkPart(p.h, p, true)
	p.bindPoster(lp)
	return true
}

// bindPoster shows the poster area for lp and loads (or schedules) its
// picture.
func (p *linkPreviewPart) bindPoster(lp *model.LinkPreview) {
	path, area := lp.ThumbPath, lp.ThumbPath != "" || lp.HasPoster
	if posterWanted(lp) {
		if cached, ok := posterStateOf(p.h).paths.Get(posterKey(p.chatID, p.msgID)); ok {
			path, area = cached, cached != "" // downloaded before (a reloaded page)
		}
	}
	p.image.SetVisible(area)
	switch {
	case !area:
	case path != "":
		p.loadPoster(path)
	default:
		p.waiting = true
		gen := p.gen
		p.stop = append(p.stop, posterAfter(posterDelay, func() {
			if gen != p.gen {
				return
			}
			p.waiting = false
			p.stop = append(p.stop, fetchPoster(p.h, p.chatID, p.msgID))
		}))
	}
}

// loadPoster decodes path off the main thread (media loader) and shows
// it; an unreadable file collapses the poster area.
func (p *linkPreviewPart) loadPoster(path string) {
	p.path, p.waiting = path, true
	gen := p.gen
	req := imageRequest{ChatID: p.chatID, Path: path, W: posterDecodeW, H: linkPreviewImageH, Scale: max(p.pic.ScaleFactor(), 1), Fit: fitCover}
	p.stop = append(p.stop, mediaLoaderFor(p.h).Load(req, func(t cachedTexture, err error) {
		if gen != p.gen {
			return
		}
		p.waiting = false
		if err != nil || t.Tex == nil {
			if err != nil {
				log.Printf("link preview poster %s: %v", p.msgID, err)
			}
			p.image.SetVisible(false)
			return
		}
		p.pic.SetPaintable(texPaintable(t.Tex))
		p.shown = true
	}))
}

// Unbind cancels the poster timer and load and drops the picture.
func (p *linkPreviewPart) Unbind() {
	p.gen++
	for _, c := range p.stop {
		c()
	}
	p.stop = nil
	if p.bound {
		trackLinkPart(p.h, p, false)
	}
	p.bound, p.waiting, p.shown = false, false, false
	p.chatID, p.msgID, p.url, p.path = "", "", "", ""
	p.pic.SetPaintable(nil)
}

// activate opens the card's URL.
func (p *linkPreviewPart) activate() {
	if p.bound && p.url != "" {
		openChatLink(p.h, previewOpenURL(p.url), linkPreviewOpen)
	}
}

// setPreviewText sets l to s (invalid UTF-8 replaced, cut to
// linkTextMax bytes; hidden when blank).
func setPreviewText(l *gtk.Label, s string) {
	s = previewText(s)
	l.SetText(s)
	l.SetVisible(s != "")
}

// previewText is a sender-supplied title or description as shown: valid
// UTF-8 without bidi embedding/override/isolate marks (they could reorder
// what the card shows) or other control characters, on one line (the
// label wraps it), at most linkTextMax bytes.
func previewText(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069,
			r == 0x200E, r == 0x200F, r == 0x061C, unicode.IsControl(r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD"))
	return oneLine(s, linkTextMax)
}

// setTooltip sets w's tooltip to s; "" removes it.
func setTooltip(w gtk.Widgetter, s string) {
	b := gtk.BaseWidget(w)
	b.SetTooltipText(s)
	b.SetHasTooltip(s != "")
}

// linkParts tracks the bound cards of a session (screenshot readiness).
type linkParts map[*linkPreviewPart]struct{}

func trackLinkPart(h *Host, p *linkPreviewPart, bound bool) {
	parts := hostExt(h, linkPartsExtKey, func() linkParts { return linkParts{} })
	if bound {
		parts[p] = struct{}{}
	} else {
		delete(parts, p)
	}
}

// linkPreviewsSettled reports that no visible card waits for its poster
// (a pending download counts as waiting).
func linkPreviewsSettled(h *Host) bool {
	st := posterStateOf(h)
	for p := range hostExt(h, linkPartsExtKey, func() linkParts { return linkParts{} }) {
		if !p.root.Mapped() {
			continue
		}
		if p.waiting || st.inflight[posterKey(p.chatID, p.msgID)] != nil {
			return false
		}
	}
	return true
}

// m3ShotLinkPreview (--show m3-linkpreview) opens the m3 direct chat and
// waits until every visible link preview shows its final poster.
func m3ShotLinkPreview(h *Host, done func(error)) {
	h.SelectChat(m3ShotDirectID)
	waitShot(h, m3ShotTimeout, func() bool {
		return mediaLoaderFor(h).Idle() && linkPreviewsSettled(h)
	}, "m3-linkpreview: previews still loading", done)
}
