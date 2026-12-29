// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// docEnv is a display-test Host over a saveSvc; posts run on the GTK
// main loop.
type docEnv struct {
	h        *Host
	c        *Context
	svc      *saveSvc
	dir      string
	toasts   []string
	launched []string
	dialogs  []string
}

func newDocEnv(t *testing.T) *docEnv {
	t.Helper()
	testUI(t)
	isolateExtensions(t)
	registerDocumentPart()
	registerImagePart()
	registerMediaEvents()
	registerMediaSaveExtensions()
	e := &docEnv{dir: t.TempDir()}
	e.svc = &saveSvc{name: "report.pdf", data: []byte("%PDF-1.7 data"),
		fetch: model.Media{State: model.MediaReady, Mime: "application/pdf", LocalPath: writeTemp(t, t.TempDir(), "cache.pdf", "%PDF-1.7")}}
	e.c = &Context{Ctx: context.Background(), Backend: saveBackend{&stubBackend{}, e.svc}, Now: time.Now,
		Dark: func() bool { return false }, Post: func(f func()) { coreglib.IdleAdd(f) },
		Toast: func(s string) { e.toasts = append(e.toasts, s) }}
	e.h = e.c.host()
	mediaSavesFor(e.h).dir = e.dir
	prevD, prevL := saveDialogFn, launchFileFn
	t.Cleanup(func() { saveDialogFn, launchFileFn = prevD, prevL })
	saveDialogFn = func(_ context.Context, _ *gtk.Window, title, folder, name string, done func(string, error)) {
		e.dialogs = append(e.dialogs, title+"|"+folder+"|"+name)
		done("", context.Canceled)
	}
	launchFileFn = func(_ *gtk.Window, path string, done func(error)) {
		e.launched = append(e.launched, path)
		done(nil)
	}
	return e
}

// docTestWidth is the chat width the document card tests lay it out in.
const docTestWidth = 400

func TestDocumentPartStates(t *testing.T) {
	e := newDocEnv(t)
	p := newDocumentPart(e.h).(*documentPart)
	showInWidth(t, p.Root(), docTestWidth)

	if p.Bind(BubbleBinding{Host: e.h, Msg: docMsg("n", nil)}) {
		t.Fatal("bound without media")
	}
	state := func(md model.Media) {
		t.Helper()
		m := docMsg("d1", &md)
		if !p.Bind(BubbleBinding{Host: e.h, Msg: m}) {
			t.Fatal("bind refused")
		}
	}
	vis := func() string {
		var s []string
		for _, w := range []struct {
			name string
			v    bool
		}{
			{"button", p.button.Visible()},
			{"ring", p.ov.ring.Visible() && p.ov.busy.Visible()}, {"retry", p.ov.retry.Visible()},
			{"expired", p.ov.expired.Visible()}, {"download", p.ov.download.Visible()},
		} {
			if w.v {
				s = append(s, w.name)
			}
		}
		return strings.Join(s, ",")
	}

	state(model.Media{State: model.MediaReady, FileName: "Quarterly_Report_Q3_2026.pdf", Size: 245_760, Mime: "application/pdf"})
	if p.name.Text() != "Quarterly_Report_Q3_2026.pdf" || p.badge.Text() != "PDF" || p.meta.Text() != "PDF · 240 KB" {
		t.Fatalf("labels %q %q %q", p.name.Text(), p.badge.Text(), p.meta.Text())
	}
	if p.name.TooltipText() != p.name.Text() || vis() != "button" {
		t.Fatalf("ready: tooltip %q, visible %q", p.name.TooltipText(), vis())
	}
	state(model.Media{State: model.MediaRemote, FileName: "notes"})
	if p.meta.Text() != "Document" || p.badge.Text() != "FILE" || vis() != "button" {
		t.Fatalf("remote: %q %q %q", p.meta.Text(), p.badge.Text(), vis())
	}
	state(model.Media{State: model.MediaDownloading, Progress: 40, FileName: "a.zip", Size: 3 << 20})
	if vis() != "ring" || p.ov.progress != 40 || p.ov.ring.HasCSSClass("indeterminate") || p.meta.Text() != "ZIP · 3 MB" {
		t.Fatalf("downloading: %q %d", vis(), p.ov.progress)
	}
	state(model.Media{State: model.MediaDownloading, FileName: "a.zip"})
	if vis() != "ring" || !p.ov.ring.HasCSSClass("indeterminate") {
		t.Fatalf("downloading 0: %q", vis())
	}
	state(model.Media{State: model.MediaFailed, FileName: "a.zip"})
	if vis() != "retry" || p.ov.ring.HasCSSClass("indeterminate") {
		t.Fatalf("failed: %q", vis())
	}
	state(model.Media{State: model.MediaExpired, FileName: "a.zip"})
	if vis() != "expired" {
		t.Fatalf("expired: %q", vis())
	}
	// A hostile name: no bidi override reaches the label.
	state(model.Media{State: model.MediaReady, FileName: "invoice\u202efdp.exe"})
	if strings.ContainsRune(p.name.Text(), '\u202e') || p.badge.Text() != "EXE" {
		t.Fatalf("hostile name shown as %q (%q)", p.name.Text(), p.badge.Text())
	}
	// A long name is ellipsized in the middle at the card's width (the
	// bubble's width in a docTestWidth chat, not the window's).
	long := strings.Repeat("Annual_General_Meeting_Minutes_", 4) + "FINAL.pdf"
	state(model.Media{State: model.MediaRemote, FileName: long})
	pumpFor(100 * time.Millisecond) // the new name's layout
	pumpUntil(t, "laid out", func() bool { return p.name.Width() > 0 && p.root.Width() > 0 && p.root.Width() <= docTestWidth })
	if !p.name.Layout().IsEllipsized() {
		t.Fatalf("long name not ellipsized (label %d px, card %d px)", p.name.Width(), p.root.Width())
	}
	// The card does not ask for the name's width either.
	if w, _, _, _ := p.root.Measure(gtk.OrientationHorizontal, -1); w > docTestWidth {
		t.Fatalf("card needs %d px", w)
	}

	// Without a MediaService the save button is hidden.
	plain := (&Context{Backend: &stubBackend{}}).host()
	q := newDocumentPart(plain).(*documentPart)
	q.Bind(BubbleBinding{Host: plain, Msg: docMsg("d", &model.Media{State: model.MediaReady, FileName: "a.pdf"})})
	if q.button.Visible() {
		t.Fatal("save button without a media service")
	}
	q.Unbind()
}

func TestDocumentPreviewRecycle(t *testing.T) {
	e := newDocEnv(t)
	p := newDocumentPart(e.h).(*documentPart)
	useAppCSS(t, p.root)
	showInWidth(t, p.Root(), docTestWidth)
	m := readyDoc("preview", "report.pdf")
	m.Media.ThumbPath = absTestdata(t, "progressive.jpg")
	p.Bind(BubbleBinding{Host: e.h, Msg: m})
	pumpUntil(t, "embedded document preview", func() bool {
		return p.picture.Paintable() != nil && p.preview.Height() > 0
	})
	if !p.root.HasCSSClass("doc-pdf") || p.preview.Height() != 100 {
		t.Fatalf("unexpected PDF preview height %d", p.preview.Height())
	}
	p.Bind(BubbleBinding{Host: e.h, Msg: readyDoc("plain", "plain.svg")})
	if p.picture.Paintable() != nil || p.preview.Visible() || p.root.HasCSSClass("doc-pdf") {
		t.Fatal("previous document's preview or icon survived a rebind")
	}
	p.Unbind()
}

func TestDocumentRecycle(t *testing.T) {
	e := newDocEnv(t)
	row := newTimelineRow(e.c)
	showInWindow(t, row.root)
	a := readyDoc("a", "first.pdf")
	a.At = time.Unix(100, 0)
	b := docMsg("b", &model.Media{State: model.MediaRemote, FileName: "second.docx", Size: 1024})
	b.At = time.Unix(200, 0)
	b.Text = "the caption"
	doc := func() *documentPart { return row.parts.slots[SlotContent].parts["media.document"].(*documentPart) }

	row.bind(msgRow(a), false)
	if doc().name.Text() != "first.pdf" || !doc().Root().(*gtk.Box).Visible() {
		t.Fatal("a not shown")
	}
	row.bind(msgRow(b), false)
	if doc().name.Text() != "second.docx" || doc().meta.Text() != "DOCX · 1 KB" || doc().msg.ID != "b" {
		t.Fatalf("b: %q %q", doc().name.Text(), doc().meta.Text())
	}
	if n := len(hostExt(e.h, "m4.doc.parts", func() docParts { return docParts{} })); n != 1 {
		t.Fatalf("%d tracked parts", n)
	}
	// Only ready documents count for the screenshot action.
	if _, _, ok := readyDocument(e.h); ok {
		t.Fatal("remote document counted as ready")
	}
	row.bind(msgRow(a), false)
	if _, m, ok := readyDocument(e.h); !ok || m.ID != "a" {
		t.Fatal("ready document not found")
	}
	// A text message unbinds the card.
	row.bind(msgRow(model.Message{ID: "t", ChatID: a.ChatID, Kind: model.KindText, Text: "hi"}), false)
	if doc().bound || doc().Root().(*gtk.Box).Visible() {
		t.Fatal("card still bound for a text message")
	}
	if n := len(hostExt(e.h, "m4.doc.parts", func() docParts { return docParts{} })); n != 0 {
		t.Fatalf("%d tracked parts after unbind", n)
	}
	// Actions on an unbound card do nothing.
	doc().save()
	doc().download()
	doc().cancel()
	doc().activate()
	pumpFor(50 * time.Millisecond)
	if len(e.toasts) != 0 || e.svc.fetches != 0 {
		t.Fatalf("unbound card acted: %v %d", e.toasts, e.svc.fetches)
	}
}

func TestDocumentActions(t *testing.T) {
	e := newDocEnv(t)
	p := newDocumentPart(e.h).(*documentPart)
	showInWindow(t, p.Root())
	bind := func(m model.Message) {
		t.Helper()
		if !p.Bind(BubbleBinding{Host: e.h, Msg: m}) {
			t.Fatal("bind refused")
		}
	}

	// Ready: a click on the card opens it (after FetchMedia).
	bind(readyDoc("d1", "report.pdf"))
	p.activate()
	pumpUntil(t, "launched", func() bool { return len(e.launched) == 1 })
	if e.launched[0] != e.svc.fetch.LocalPath {
		t.Fatalf("launched %v", e.launched)
	}
	// The round button saves into Downloads.
	p.button.Activate()
	pumpUntil(t, "saved", func() bool { return len(e.toasts) == 1 })
	if e.toasts[0] != "Downloaded: report.pdf" {
		t.Fatalf("toasts %v", e.toasts)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "report.pdf")); err != nil {
		t.Fatal(err)
	}

	// Remote: a click downloads (no chat open: not opened afterwards).
	gate := make(chan struct{})
	e.svc.mu.Lock()
	e.svc.fetchGate = gate
	e.svc.mu.Unlock()
	bind(docMsg("d2", &model.Media{State: model.MediaRemote, FileName: "b.pdf"}))
	p.activate()
	if !mediaDownloadsFor(e.h).Downloading(p.chat.ID, "d2") {
		t.Fatal("remote click did not download")
	}
	// The ring's cancel.
	bind(docMsg("d2", &model.Media{State: model.MediaDownloading, Progress: 40, FileName: "b.pdf"}))
	p.ov.busy.Activate() // GtkButton emits clicked after its press animation
	pumpUntil(t, "cancelled", func() bool { return !mediaDownloadsFor(e.h).Downloading(p.chat.ID, "d2") })
	// Failed: the retry button and a card click retry.
	bind(docMsg("d3", &model.Media{State: model.MediaFailed, FileName: "c.pdf"}))
	p.ov.retry.Activate()
	pumpUntil(t, "retried", func() bool { return mediaDownloadsFor(e.h).Downloading(p.chat.ID, "d3") })
	mediaDownloadsFor(e.h).Cancel(p.chat.ID, "d3")
	p.activate()
	if !mediaDownloadsFor(e.h).Downloading(p.chat.ID, "d3") {
		t.Fatal("card click on a failed document did not retry")
	}
	// Remote via the overlay's download callback (not shown for documents,
	// but wired): starts too.
	bind(docMsg("d4", &model.Media{State: model.MediaRemote, FileName: "d.pdf"}))
	p.download()
	if !mediaDownloadsFor(e.h).Downloading(p.chat.ID, "d4") {
		t.Fatal("download did not start")
	}
	// Downloading and Expired cards ignore clicks.
	bind(docMsg("d5", &model.Media{State: model.MediaExpired, FileName: "e.pdf"}))
	p.activate()
	if mediaDownloadsFor(e.h).Downloading(p.chat.ID, "d5") {
		t.Fatal("expired document downloaded")
	}
	close(gate)
	mediaDownloadsFor(e.h).CancelAll()
	pumpFor(50 * time.Millisecond)
	// Keyboard: Enter on the card activates it.
	if !activationKey(0xff0d, 0) {
		t.Fatal("Enter does not activate")
	}
	p.Unbind()
}

func TestImageCornerSaves(t *testing.T) {
	e := newDocEnv(t)
	if mediaSaver == nil {
		t.Fatal("init did not set the media saver")
	}
	p := newImagePart(e.h).(*mediaPart)
	showInWindow(t, p.Root())
	m := model.Message{ID: "i1", ChatID: "c@s.whatsapp.net", Kind: model.KindImage,
		Media: &model.Media{Mime: "image/png", Width: 64, Height: 48, State: model.MediaRemote}}
	e.svc.name = "IMG-20261212-WA-i1.png"
	p.Bind(BubbleBinding{Host: e.h, Msg: m})
	if !p.corner.Visible() {
		t.Fatal("image download corner hidden although a saver is set")
	}
	p.corner.Activate()
	pumpUntil(t, "saved", func() bool { return len(e.toasts) == 1 })
	if e.toasts[0] != "Downloaded: IMG-20261212-WA-i1.png" {
		t.Fatalf("toasts %v", e.toasts)
	}
	p.Unbind()
}

func TestDownloadToastShot(t *testing.T) {
	e := newDocEnv(t)
	var errs []error
	downloadToastShot(e.h, func(err error) { errs = append(errs, err) })
	if len(errs) != 1 || errs[0] == nil {
		t.Fatal("no error without a document")
	}
	p := newDocumentPart(e.h).(*documentPart)
	showInWindow(t, p.Root())
	p.Bind(BubbleBinding{Host: e.h, Msg: readyDoc("d1", "report.pdf")})
	mediaSavesFor(e.h).dir = ""
	downloadToastShot(e.h, func(err error) { errs = append(errs, err) })
	pumpUntil(t, "toast", func() bool { return len(errs) == 2 })
	if errs[1] != nil || !slices.Equal(e.toasts, []string{"Downloaded: report.pdf"}) {
		t.Fatalf("shot: %v %v", errs, e.toasts)
	}
	if mediaSavesFor(e.h).dir != "" {
		t.Fatal("override kept")
	}
	saved := e.svc.savedTo()
	if len(saved) != 1 || !strings.Contains(saved[0], "w4l-download-toast-") {
		t.Fatalf("saved to %v", saved)
	}
	pumpUntil(t, "temp folder removed", func() bool {
		_, err := os.Stat(filepath.Dir(saved[0]))
		return os.IsNotExist(err)
	})
	// Without a media service.
	plain := (&Context{Backend: &stubBackend{}}).host()
	q := newDocumentPart(plain).(*documentPart)
	q.Bind(BubbleBinding{Host: plain, Msg: readyDoc("d1", "report.pdf")})
	downloadToastShot(plain, func(err error) { errs = append(errs, err) })
	if len(errs) != 3 || errs[2] == nil {
		t.Fatal("no error without a media service")
	}
	q.Unbind()
}

// TestM4DocumentShots writes the document screenshots (M4 Task 5) into
// $W4L_SHOTS_DIR (skipped without it):
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestM4DocumentShots
//
// m4-documents-*: Leo Park's chat at the bottom (the ready report and the
// remote document with a 120-character name); m4-documents-downloading-*:
// the same with the long-named document downloading at 40 %;
// m4-download-toast-light: after the "download-toast" action saved the
// report into a temporary folder.
func TestM4DocumentShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	testUI(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	downloading := func(h *Host, done func(error)) {
		h.UpdateMessage(fake.M4ChatID, fake.M4MsgDocLongName, func(m model.Message) model.Message {
			md := *m.Media
			md.State, md.Progress = model.MediaDownloading, 40
			m.Media = &md
			return m
		})
		done(nil)
	}
	for _, theme := range []string{"light", "dark"} {
		runDocShot(t, filepath.Join(dir, "m4-documents-"+theme+".png"), theme, nil)
		runDocShot(t, filepath.Join(dir, "m4-documents-downloading-"+theme+".png"), theme, downloading)
	}
	runDocShot(t, filepath.Join(dir, "m4-download-toast-light.png"), "light", downloadToastShot)
}

// runDocShot opens the m4 chat at its bottom, runs act (if any) once the
// media settled and saves the window.
func runDocShot(t *testing.T, path, theme string, act func(h *Host, done func(error))) {
	t.Helper()
	prevAuto := mediaAutoDownload
	mediaAutoDownload = false
	defer func() { mediaAutoDownload = prevAuto }()
	fb, err := fake.New(fake.Options{Scenario: "m4", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()
	app := gtk.NewApplication(AppID+".m4docshots", gio.ApplicationNonUnique)
	exit := 0
	var shotErr error
	app.ConnectActivate(func() {
		u, err := newUI(app, fb, Options{Theme: theme, Page: PageMain, Width: shotW, Height: shotH, SelectChat: fake.M4ChatID}, &exit)
		if err != nil {
			shotErr = err
			app.Quit()
			return
		}
		app.ConnectShutdown(u.shutdown)
		u.window.SetDecorated(false)
		u.window.SetResizable(false)
		u.pages.SetSizeRequest(shotW, shotH)
		h := u.c.host()
		deadline := time.Now().Add(30 * time.Second)
		step, streak := 0, 0
		var settle time.Time
		capture := func() {
			tries := 0
			// The surface holds the pages and the toast overlay.
			u.surface.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
				shotErr = saveWidgetPNG(u.surface, shotW, shotH, path)
				if shotErr != nil && tries < 30 {
					tries++
					u.surface.QueueDraw()
					return true
				}
				app.Quit()
				return false
			})
			u.surface.QueueDraw()
		}
		coreglib.TimeoutAdd(50, func() bool {
			switch {
			case time.Now().After(deadline):
				shotErr = os.ErrDeadlineExceeded
				app.Quit()
				return false
			case step == 0:
				if !u.chatsLoaded || u.chatView.ChatID() != fake.M4ChatID || !u.chatView.Loaded() {
					return true
				}
				step, settle = 1, time.Now().Add(400*time.Millisecond)
				return true
			case step == 1:
				if time.Now().Before(settle) {
					return true
				}
				if mediaReady(h) {
					streak++
				} else {
					streak = 0
				}
				if streak < 3 {
					return true
				}
				step = 2
				if act == nil {
					settle = time.Now().Add(1700 * time.Millisecond)
					return true
				}
				act(h, func(err error) {
					if err != nil {
						shotErr = err
						app.Quit()
						return
					}
					settle = time.Now().Add(700 * time.Millisecond)
					step = 3
				})
				return true
			case step == 2:
				if act != nil || time.Now().Before(settle) {
					return true
				}
			case time.Now().Before(settle):
				return true
			}
			capture()
			return false
		})
	})
	if status := app.Run(nil); status != 0 || exit != 0 {
		t.Fatalf("app exit %d/%d", status, exit)
	}
	if shotErr != nil {
		t.Fatalf("%s: %v", path, shotErr)
	}
	t.Logf("wrote %s", path)
}
