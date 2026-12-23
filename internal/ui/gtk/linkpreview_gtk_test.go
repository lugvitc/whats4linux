// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// linkTestPNG writes a w×h PNG and returns its path.
func linkTestPNG(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	path := filepath.Join(t.TempDir(), "poster.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return path
}

// posterTimers replaces posterAfter: fire runs the pending callbacks.
type posterTimers struct {
	pending []*posterTimer
}

type posterTimer struct {
	f         func()
	cancelled bool
}

func (m *posterTimers) after(_ time.Duration, f func()) func() {
	tm := &posterTimer{f: f}
	m.pending = append(m.pending, tm)
	return func() { tm.cancelled = true }
}

// fire runs and drops every pending, live timer; it returns how many ran.
func (m *posterTimers) fire() int {
	n := 0
	for _, tm := range m.pending {
		if !tm.cancelled {
			tm.f()
			n++
		}
	}
	m.pending = nil
	return n
}

func linkTestPart(w *timelineRow) *linkPreviewPart {
	if w.parts == nil || w.parts.slots[SlotContent] == nil {
		return nil
	}
	p, _ := w.parts.slots[SlotContent].parts["linkpreview"].(*linkPreviewPart)
	return p
}

func linkTestMsg(id string, lp *model.LinkPreview) model.Message {
	return model.Message{ID: id, ChatID: "c@s.whatsapp.net", Kind: model.KindText, Text: "see " + lp.URL,
		At: extT0, Status: model.StatusRead, LinkPreview: lp}
}

// drain runs posted callbacks until none arrives for 100 ms.
func drain(q postQueue) {
	for {
		select {
		case f := <-q:
			f()
		case <-time.After(100 * time.Millisecond):
			return
		}
	}
}

func TestLinkPreviewAboveMessage(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerLinkPreviewExtensions()
	w := newTimelineRow(mediaContext(&stubBackend{}))
	css := newCSSManager(gtk.BaseWidget(w.root).Display(), "", "")
	if err := css.start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(css.stop)
	m := linkTestMsg("card", &model.LinkPreview{
		URL: "https://example.com", Title: "An example", ThumbPath: linkTestPNG(t, 660, 346),
	})
	m.Text += "\n" + strings.Repeat("more text ", 10)
	w.bind(msgRow(m), false)
	p := linkTestPart(w)
	if p == nil {
		t.Fatal("missing preview")
	}
	showInWindow(t, w.root)
	pumpUntil(t, "preview rendered", func() bool { return p.shown && p.image.Width() > 0 })
	if p.image.Width() != 330 || p.image.Height() != 173 {
		t.Fatalf("poster is %dx%d", p.image.Width(), p.image.Height())
	}
	_, bottom, ok := pointIn(p.root, w.text, 0, float64(p.root.Height()))
	if !ok || bottom > 0 || w.text.Text() != m.Text || w.text.Width() > p.image.Width() {
		t.Fatal("preview must sit above the wrapped, selectable message")
	}
	w.bind(msgRow(model.Message{ID: "next", Kind: model.KindText, Text: "plain"}), false)
	if p.root.Visible() || w.row.HasCSSClass("photo-row") {
		t.Fatal("plain text inherited the preview layout")
	}
}

func TestLinkPreviewPart(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerLinkPreviewExtensions()
	timers := &posterTimers{}
	oldAfter, oldOpen := posterAfter, linkPreviewOpen
	var opened []string
	posterAfter = timers.after
	linkPreviewOpen = func(u string) { opened = append(opened, u) }
	t.Cleanup(func() { posterAfter, linkPreviewOpen = oldAfter, oldOpen })

	b := newPinBackend()
	poster := linkTestPNG(t, 300, 200)
	b.link["lazy"] = poster
	q := make(postQueue, 64)
	c := testRowContext()
	c.Backend, c.Post = b, q.post
	w := newTimelineRow(c)

	// Embedded poster: image area, texts, the texture loads off-thread.
	full := linkTestMsg("full", &model.LinkPreview{URL: "https://www.example.com/venues/x", Title: "Harbour Loft",
		Description: "A bright loft", ThumbPath: poster})
	w.bind(msgRow(full), false)
	p := linkTestPart(w)
	if p == nil || !gtk.BaseWidget(p.Root()).Visible() {
		t.Fatal("link preview not shown")
	}
	if p.title.Text() != "Harbour Loft" || p.desc.Text() != "A bright loft" || p.dom.Text() != "example.com" {
		t.Fatalf("texts %q %q %q", p.title.Text(), p.desc.Text(), p.dom.Text())
	}
	if !p.image.Visible() || !p.title.Visible() || !p.desc.Visible() {
		t.Fatal("image area / labels hidden")
	}
	if !p.root.HasTooltip() || p.root.TooltipText() != "https://www.example.com/venues/x" {
		t.Fatalf("tooltip %q", p.root.TooltipText())
	}
	drain(q)
	if !p.shown || p.pic.Paintable() == nil || p.waiting {
		t.Fatal("poster not shown")
	}
	if len(timers.pending) != 0 || b.nlinks() != 0 {
		t.Fatal("embedded poster downloaded")
	}
	// A click (or Enter: the card is a GtkButton) opens the URL with the
	// link opener.
	if !p.root.FocusOnClick() || !p.root.CanFocus() {
		t.Fatal("card not keyboard reachable")
	}
	p.root.Emit("clicked")
	if !slices.Equal(opened, []string{full.LinkPreview.URL}) {
		t.Fatalf("opened %v", opened)
	}

	// No poster at all: no image area, no timer; empty labels hidden.
	plain := linkTestMsg("plain", &model.LinkPreview{URL: "docs.example.org/guide", Title: "Docs"})
	w.bind(msgRow(plain), false)
	if p.image.Visible() || p.desc.Visible() || p.dom.Text() != "docs.example.org" || len(timers.pending) != 0 {
		t.Fatal("plain preview")
	}
	opened = nil
	p.root.Emit("clicked")
	if !slices.Equal(opened, []string{"https://docs.example.org/guide"}) {
		t.Fatalf("schemeless open %v", opened)
	}

	// Hosts are shown safely: punycode for a homograph; nothing for a
	// bidi override (no domain line, no tooltip).
	homo := linkTestMsg("homo", &model.LinkPreview{URL: "https://\u0430pple.com/login", Title: "Sign in"})
	w.bind(msgRow(homo), false)
	if p.dom.Text() != "xn--pple-43d.com" || p.root.TooltipText() != "https://xn--pple-43d.com/login" {
		t.Fatalf("homograph %q %q", p.dom.Text(), p.root.TooltipText())
	}
	bidi := linkTestMsg("bidi", &model.LinkPreview{URL: "https://exa\u202emple.com/", Title: "Bidi"})
	w.bind(msgRow(bidi), false)
	if p.dom.Visible() || p.root.HasTooltip() {
		t.Fatalf("bidi host shown: %q %q", p.dom.Text(), p.root.TooltipText())
	}

	// A reference poster: the area is reserved; unbinding before the delay
	// cancels the request.
	lazy := linkTestMsg("lazy", &model.LinkPreview{URL: "https://example.com/l", Title: "Lazy", HasPoster: true})
	w.bind(msgRow(lazy), false)
	if !p.image.Visible() || p.shown || !p.waiting {
		t.Fatal("poster area not reserved")
	}
	w.bind(msgRow(plain), false)
	if timers.fire() != 0 || b.nlinks() != 0 {
		t.Fatal("fetched after the row was unbound before 200 ms")
	}
	// Bound for the delay: fetched once; the path is remembered.
	w.bind(msgRow(lazy), false)
	if timers.fire() != 1 {
		t.Fatal("timer not armed")
	}
	drain(q)
	if b.nlinks() != 1 {
		t.Fatalf("poster requests %d", b.nlinks())
	}
	// The lone row has no chat view to update; a rebind of the same
	// message (as from a reloaded page) uses the remembered path.
	w.bind(msgRow(plain), false)
	w.bind(msgRow(lazy), false)
	drain(q)
	if !p.shown || len(timers.pending) != 0 || b.nlinks() != 1 {
		t.Fatalf("cached poster: shown %v timers %d requests %d", p.shown, len(timers.pending), b.nlinks())
	}

	// A download in flight is cancelled when its card is unbound.
	b.mu.Lock()
	b.linkGo = make(chan struct{})
	b.mu.Unlock()
	slow := linkTestMsg("slow", &model.LinkPreview{URL: "https://example.com/s", HasPoster: true})
	w.bind(msgRow(slow), false)
	timers.fire()
	pinWaitFor(t, func() bool { return b.nlinks() == 2 })
	w.bind(msgRow(plain), false) // unbind: the download is cancelled
	pinWaitFor(t, func() bool { return len(q) > 0 })
	drain(q)
	st := posterStateOf(p.h)
	if st.inflight[posterKey("c@s.whatsapp.net", "slow")] != nil {
		t.Fatal("download kept after unbind")
	}
	if _, ok := st.paths.Peek(posterKey("c@s.whatsapp.net", "slow")); ok {
		t.Fatal("cancelled download cached")
	}
	b.mu.Lock()
	b.linkGo = nil
	b.mu.Unlock()

	// A failing download leaves the placeholder.
	b.mu.Lock()
	b.linkErr = errors.New("offline")
	b.mu.Unlock()
	failing := linkTestMsg("failing", &model.LinkPreview{URL: "https://example.com/f", HasPoster: true})
	w.bind(msgRow(failing), false)
	timers.fire()
	drain(q)
	if !p.image.Visible() || p.shown || p.waiting {
		t.Fatal("failed poster: placeholder expected")
	}

	// HasPoster without a usable poster ("" path): the area collapses on
	// the next bind.
	b.mu.Lock()
	b.linkErr = nil
	b.mu.Unlock()
	none := linkTestMsg("none", &model.LinkPreview{URL: "https://example.com/n", HasPoster: true})
	w.bind(msgRow(none), false)
	timers.fire()
	drain(q)
	w.bind(msgRow(plain), false)
	w.bind(msgRow(none), false)
	if p.image.Visible() || len(timers.pending) != 0 {
		t.Fatal("empty poster still reserves the area")
	}

	// An unreadable poster file collapses the poster area.
	broken := linkTestMsg("broken", &model.LinkPreview{URL: "https://example.com/b", ThumbPath: filepath.Join(t.TempDir(), "missing.jpg")})
	w.bind(msgRow(broken), false)
	drain(q)
	if p.image.Visible() || p.shown || p.waiting {
		t.Fatal("missing poster file: area not collapsed")
	}

	// Huge and invalid texts are cleaned; a message without a preview
	// hides the part; a click while unbound does nothing.
	odd := linkTestMsg("odd", &model.LinkPreview{URL: "::::", Title: "bad\xff", Description: strings.Repeat("word ", 1<<18)})
	w.bind(msgRow(odd), false)
	if p.title.Text() != "bad�" || len(p.desc.Text()) > 4096+len("…") || p.dom.Visible() {
		t.Fatalf("odd texts %q / %d bytes", p.title.Text(), len(p.desc.Text()))
	}
	w.bind(msgRow(model.Message{ID: "t", ChatID: "c@s.whatsapp.net", Text: "hi", At: extT0}), false)
	if gtk.BaseWidget(p.Root()).Visible() || p.bound {
		t.Fatal("part shown without a preview")
	}
	opened = nil
	p.activate()
	if len(opened) != 0 {
		t.Fatal("unbound click opened")
	}
}

// In a full UI the downloaded poster updates the loaded message (a new
// LinkPreview pointer with ThumbPath) and the card shows it.
func TestLinkPreviewPosterUpdatesMessage(t *testing.T) {
	isolateExtensions(t)
	registerLinkPreviewExtensions()
	old := posterDelay
	posterDelay = 10 * time.Millisecond
	t.Cleanup(func() { posterDelay = old })
	poster := linkTestPNG(t, 64, 64)
	b := &linkUIBackend{pinUIBackend: &pinUIBackend{extBackend: newExtBackend()}, path: poster}
	orig := &model.LinkPreview{URL: "https://example.com/a", Title: "A", HasPoster: true}
	msgs := b.msgs["bob@s.whatsapp.net"]
	msgs[len(msgs)-1].LinkPreview = orig
	id := msgs[len(msgs)-1].ID
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("bob@s.whatsapp.net"),
		uiStep{"poster path applied", func(u *ui) bool {
			m, ok := u.c.Host().Message("bob@s.whatsapp.net", id)
			return ok && m.LinkPreview != nil && m.LinkPreview.ThumbPath == poster
		}},
		uiStep{"poster shown", func(u *ui) bool {
			w := u.chatView.bound["m_"+id]
			p := linkTestPart(w)
			return p != nil && p.shown && linkPreviewsSettled(u.c.host())
		}},
		uiStep{"original untouched", func(u *ui) bool {
			if orig.ThumbPath != "" {
				failf("the original preview was mutated")
			}
			return true
		}},
	)...)
}

// linkUIBackend adds model.LinkPreviewer to the pin UI backend.
type linkUIBackend struct {
	*pinUIBackend
	path string
}

func (b *linkUIBackend) LinkPreviewImagePath(context.Context, string, string) (string, error) {
	return b.path, nil
}
