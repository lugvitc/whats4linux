package gtkui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// --- pure helpers ---

func TestDownloadsDir(t *testing.T) {
	root := t.TempDir()
	xdg := filepath.Join(root, "xdg-dl")
	home := filepath.Join(root, "home")
	homeDL := filepath.Join(home, "Downloads")
	for _, d := range []string{xdg, homeDL} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prevX, prevH := xdgDownloadDir, userHomeDir
	t.Cleanup(func() { xdgDownloadDir, userHomeDir = prevX, prevH })
	set := func(x, h string, herr error) {
		xdgDownloadDir = func() string { return x }
		userHomeDir = func() (string, error) { return h, herr }
	}
	cases := []struct {
		name, xdg, home string
		herr            error
		want            string
	}{
		{"xdg set", xdg + "/", home, nil, xdg},
		{"xdg missing", filepath.Join(root, "nope"), home, nil, homeDL},
		{"xdg relative", "Downloads", home, nil, homeDL},
		{"xdg is a file", writeTemp(t, root, "file", "x"), home, nil, homeDL},
		{"unset", "", home, nil, homeDL},
		{"no Downloads", "", root, nil, root},
		{"no home", "", "", errors.New("no home"), ""},
		{"empty home", "", "", nil, ""},
		{"relative home", "", "rel/home", nil, ""},
	}
	for _, c := range cases {
		set(c.xdg, c.home, c.herr)
		if got := downloadsDir(); got != c.want {
			t.Errorf("%s: downloadsDir() = %q, want %q", c.name, got, c.want)
		}
	}
	// The real getters answer without panicking.
	xdgDownloadDir, userHomeDir = prevX, prevH
	_ = downloadsDir()
}

func writeTemp(t *testing.T, dir, name, data string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDownloadTarget(t *testing.T) {
	dir := "/home/u/Downloads"
	long := strings.Repeat("a", 300) + ".pdf"
	longRunes := strings.Repeat("é", 200) + ".docx" // 400 bytes of 2-byte runes
	oddRunes := strings.Repeat("é", 200) + ".pdf"   // the cut lands inside a rune
	longExt := strings.Repeat("b", 250) + "." + strings.Repeat("x", 20)
	cases := []struct{ in, want string }{
		{"report.pdf", "report.pdf"},
		{"../../etc/passwd", "passwd"},
		{`..\..\windows\evil.exe`, "evil.exe"},
		{"a/b/", "download"},
		{"", "download"},
		{"   ", "download"},
		{"...", "download"},
		{".bashrc", "bashrc"},
		{"  spaced name.txt  ", "spaced name.txt"},
		{"tab\tnew\nline.txt", "tab_new_line.txt"},
		{"del\x7f.txt", "del_.txt"},
		{"invoice\u202efdp.exe", "invoice_fdp.exe"},
		{"zw\u200bj.txt", "zw_j.txt"},
		{"line\u2028sep.txt", "line_sep.txt"},
		{"para\u2029sep.txt", "para_sep.txt"},
		{"bad\xffutf8.txt", "bad_utf8.txt"},
		{`a:b*c?d"e<f>g|h.txt`, "a_b_c_d_e_f_g_h.txt"},
		{"\x00.pdf", "_.pdf"},
	}
	for _, c := range cases {
		got := downloadTarget(dir, c.in)
		if want := filepath.Join(dir, c.want); got != want {
			t.Errorf("downloadTarget(%q) = %q, want %q", c.in, got, want)
		}
	}
	for _, in := range []string{long, longRunes, oddRunes, longExt} {
		got := filepath.Base(downloadTarget(dir, in))
		if len(got) > maxSaveNameBytes || !utf8.ValidString(got) || filepath.Dir(downloadTarget(dir, in)) != dir {
			t.Errorf("long %d bytes → %d bytes %q", len(in), len(got), got)
		}
	}
	if got := filepath.Base(downloadTarget(dir, long)); len(got) != maxSaveNameBytes || !strings.HasSuffix(got, ".pdf") {
		t.Errorf("long name lost its extension: %q", got)
	}
	if got := filepath.Base(downloadTarget(dir, longRunes)); !strings.HasSuffix(got, ".docx") || len(got) > 255 {
		t.Errorf("long rune name %q", got)
	}
	if got := filepath.Base(downloadTarget(dir, longExt)); len(got) != maxSaveNameBytes || strings.HasSuffix(got, strings.Repeat("x", 20)) {
		t.Errorf("long extension kept: %q", got)
	}
	// A name cut to nothing keeps only the extension... never empty.
	if got := capSaveName(strings.Repeat(".", 300)); len(got) > maxSaveNameBytes {
		t.Errorf("dots %d", len(got))
	}
}

func TestIsSavableMedia(t *testing.T) {
	md := &model.Media{State: model.MediaRemote}
	for _, k := range []model.MessageKind{model.KindImage, model.KindVideo, model.KindAudio, model.KindDocument, model.KindSticker} {
		m := model.Message{Kind: k, Media: md}
		if !isSavableMedia(m, true) {
			t.Errorf("kind %v not savable", k)
		}
		if isSavableMedia(m, false) {
			t.Errorf("kind %v savable without a service", k)
		}
	}
	for _, m := range []model.Message{
		{Kind: model.KindText, Media: md},
		{Kind: model.KindText},
		{Kind: model.KindImage},
		{Kind: model.KindImage, Media: md, Deleted: true},
		{Kind: model.KindDeleted, Media: md},
		{Kind: model.KindDocument, Media: &model.Media{State: model.MediaExpired}},
		{Kind: model.KindPoll, Media: md},
	} {
		if isSavableMedia(m, true) {
			t.Errorf("%+v savable", m)
		}
	}
}

// codedErr stands in for a GError.
type codedErr struct {
	quark uint32
	code  int
}

func (e codedErr) Error() string  { return "coded" }
func (e codedErr) Quark() uint32  { return e.quark }
func (e codedErr) ErrorCode() int { return e.code }

func TestDialogDismissed(t *testing.T) {
	dq, iq := uint32(gtk.DialogErrorQuark()), uint32(gio.IOErrorQuark())
	cases := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{errors.New("plain"), false},
		{context.Canceled, true},
		{fmt.Errorf("wrapped: %w", context.Canceled), true},
		{codedErr{dq, int(gtk.DialogErrorDismissed)}, true},
		{codedErr{dq, int(gtk.DialogErrorCancelled)}, true},
		{codedErr{dq, int(gtk.DialogErrorFailed)}, false},
		{codedErr{iq, int(gio.IOErrorCancelled)}, true},
		{codedErr{iq, int(gio.IOErrorNotFound)}, false},
		{codedErr{12345, 2}, false},
	}
	for _, c := range cases {
		if got := dialogDismissed(c.err); got != c.want {
			t.Errorf("dialogDismissed(%v) = %v", c.err, got)
		}
	}
}

func TestDocLabels(t *testing.T) {
	if got := docDisplayName(model.Message{Media: &model.Media{FileName: "../x/Report\u202e.pdf"}}); got != "Report_.pdf" {
		t.Errorf("display %q", got)
	}
	if got := docDisplayName(model.Message{FileName: "msg.txt", Media: &model.Media{}}); got != "msg.txt" {
		t.Errorf("message name %q", got)
	}
	if got := docDisplayName(model.Message{Media: &model.Media{FileName: "..."}}); got != "Document" {
		t.Errorf("empty %q", got)
	}
	if got := docDisplayName(model.Message{}); got != "Document" {
		t.Errorf("no media %q", got)
	}
	cases := []struct {
		md    *model.Media
		badge string
		want  string
	}{
		{&model.Media{Size: 2 << 20}, "PDF", "PDF · 2 MB"},
		{&model.Media{Size: 1536}, "FILE", "2 KB"},
		{&model.Media{}, "DOCX", "DOCX"},
		{&model.Media{Size: -5}, "", "Document"},
		{&model.Media{Size: 3277}, "SVG", "SVG · 3 KB"},
		{&model.Media{Size: 7475}, "SVG", "SVG · 7 KB"},
		{nil, "ZIP", "ZIP"},
	}
	for _, c := range cases {
		if got := docMeta(c.md, c.badge); got != c.want {
			t.Errorf("docMeta(%+v, %q) = %q, want %q", c.md, c.badge, got, c.want)
		}
	}
	if got := mediaDisplayName(model.Message{}, "a/b.pdf"); got != "b.pdf" {
		t.Errorf("display %q", got)
	}
	if got := mediaDisplayName(model.Message{Media: &model.Media{FileName: "own.txt"}}, ""); got != "own.txt" {
		t.Errorf("own %q", got)
	}
	if got := mediaDisplayName(model.Message{}, ".."); got != "media" {
		t.Errorf("fallback %q", got)
	}
	if got := mediaDisplayName(model.Message{}, strings.Repeat("n", 400)); len(got) != maxSaveNameBytes {
		t.Errorf("long %d", len(got))
	}
}

func TestReadHead(t *testing.T) {
	dir := t.TempDir()
	p := writeTemp(t, dir, "f", strings.Repeat("x", 2*openSniffBytes))
	if b, err := readHead(p, openSniffBytes); err != nil || len(b) != openSniffBytes {
		t.Fatalf("head %d %v", len(b), err)
	}
	if _, err := readHead(dir, 10); err == nil {
		t.Fatal("directory read")
	}
	if _, err := readHead(filepath.Join(dir, "missing"), 10); err == nil {
		t.Fatal("missing read")
	}
	empty := writeTemp(t, dir, "e", "")
	if b, err := readHead(empty, 10); err != nil || len(b) != 0 {
		t.Fatalf("empty %q %v", b, err)
	}
}

func TestRemoveIfEmpty(t *testing.T) {
	dir := t.TempDir()
	e := writeTemp(t, dir, "e", "")
	full := writeTemp(t, dir, "f", "data")
	removeIfEmpty(e)
	removeIfEmpty(full)
	removeIfEmpty(filepath.Join(dir, "missing"))
	removeIfEmpty(dir)
	if _, err := os.Stat(e); !os.IsNotExist(err) {
		t.Fatal("empty placeholder kept")
	}
	if _, err := os.Stat(full); err != nil {
		t.Fatal("non-empty file removed")
	}
}

// --- save flows (Host without widgets; posted callbacks run on the test goroutine) ---

// saveSvc is a scriptable model.MediaService.
type saveSvc struct {
	mu        sync.Mutex
	name      string
	nameErr   error
	fetch     model.Media
	fetchErr  error
	fetchGate chan struct{}
	saveErr   error
	saveHook  func(dest string) // runs before the copy
	data      []byte
	fetches   int
	saves     []string
}

func (s *saveSvc) FetchMedia(ctx context.Context, _, _ string) (model.Media, error) {
	s.mu.Lock()
	s.fetches++
	gate, md, err := s.fetchGate, s.fetch, s.fetchErr
	s.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return model.Media{}, ctx.Err()
		}
	}
	return md, err
}

func (s *saveSvc) MediaThumbnail(context.Context, string, string) (string, error) { return "", nil }

func (s *saveSvc) SaveMediaAs(ctx context.Context, _, _, dest string) error {
	s.mu.Lock()
	s.saves = append(s.saves, dest)
	err, hook, data := s.saveErr, s.saveHook, s.data
	s.mu.Unlock()
	if hook != nil {
		hook(dest)
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if fi, err := os.Lstat(dest); err == nil && !fi.Mode().IsRegular() {
		return model.ErrInvalid
	}
	return os.WriteFile(dest, data, 0o644)
}

func (s *saveSvc) MediaFileName(context.Context, string, string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.name, s.nameErr
}

func (s *saveSvc) SendMedia(context.Context, string, model.Attachment, model.SendOptions) (model.Message, error) {
	return model.Message{}, nil
}

func (s *saveSvc) savedTo() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.saves)
}

type saveBackend struct {
	*stubBackend
	*saveSvc
}

// saveEnv is a Host over a saveSvc with recorded toasts, dialogs and
// launches; dialogs answer with dialogPath/dialogErr.
type saveEnv struct {
	h        *Host
	svc      *saveSvc
	q        mediaQueue
	dir      string
	toasts   []string
	dialogs  []string // "title|folder|name"
	launched []string

	dialogPath string
	dialogErr  error
	dialogCtx  context.Context // the last dialog's
	launchErr  error
}

func newSaveEnv(t *testing.T) *saveEnv {
	t.Helper()
	isolateExtensions(t)
	registerMediaSaveExtensions()
	e := &saveEnv{q: make(mediaQueue, 64), dir: t.TempDir()}
	e.svc = &saveSvc{name: "report.pdf", data: []byte("%PDF-1.7 data"),
		fetch: model.Media{State: model.MediaReady, LocalPath: writeTemp(t, t.TempDir(), "cache.pdf", "%PDF-1.7"), Mime: "application/pdf"}}
	c := &Context{Ctx: context.Background(), Backend: saveBackend{&stubBackend{}, e.svc},
		Now: time.Now, Dark: func() bool { return false }, Post: e.q.post,
		Toast: func(s string) { e.toasts = append(e.toasts, s) }}
	e.h = c.host()
	mediaSavesFor(e.h).dir = e.dir
	prevD, prevL := saveDialogFn, launchFileFn
	t.Cleanup(func() { saveDialogFn, launchFileFn = prevD, prevL })
	saveDialogFn = func(ctx context.Context, _ *gtk.Window, title, folder, name string, done func(string, error)) {
		e.dialogCtx = ctx
		e.dialogs = append(e.dialogs, title+"|"+folder+"|"+name)
		done(e.dialogPath, e.dialogErr)
	}
	launchFileFn = func(_ *gtk.Window, path string, done func(error)) {
		e.launched = append(e.launched, path)
		done(e.launchErr)
	}
	return e
}

// until runs posted callbacks until cond holds.
func (e *saveEnv) until(t *testing.T, cond func() bool) {
	t.Helper()
	for !cond() {
		e.q.run(t)
	}
}

func docMsg(id string, md *model.Media) model.Message {
	return model.Message{ID: id, ChatID: "c@s.whatsapp.net", Kind: model.KindDocument, Media: md}
}

func readyDoc(id, name string) model.Message {
	return docMsg(id, &model.Media{State: model.MediaReady, FileName: name, Mime: "application/pdf", LocalPath: "/cache/" + name})
}

func TestSaveToDownloadsNoClash(t *testing.T) {
	e := newSaveEnv(t)
	m := readyDoc("d1", "report.pdf")
	saveToDownloads(e.h, model.Chat{}, m) // chat ID taken from the message
	e.until(t, func() bool { return len(e.toasts) > 0 })
	if !slices.Equal(e.toasts, []string{"Downloaded: report.pdf"}) || len(e.dialogs) != 0 {
		t.Fatalf("toasts %v dialogs %v", e.toasts, e.dialogs)
	}
	want := filepath.Join(e.dir, "report.pdf")
	if got := e.svc.savedTo(); !slices.Equal(got, []string{want}) {
		t.Fatalf("saved to %v", got)
	}
	if b, err := os.ReadFile(want); err != nil || string(b) != "%PDF-1.7 data" {
		t.Fatalf("file %q %v", b, err)
	}
	if len(mediaSavesFor(e.h).busy) != 0 || e.svc.fetches != 1 {
		t.Fatalf("busy %v fetches %d", mediaSavesFor(e.h).busy, e.svc.fetches)
	}
	// A hostile suggested name stays inside the folder.
	e.svc.name = "../../../etc/cron.d/evil"
	e.toasts = nil
	saveToDownloads(e.h, model.Chat{ID: "c@s.whatsapp.net"}, readyDoc("d2", "x"))
	e.until(t, func() bool { return len(e.toasts) > 0 })
	if _, err := os.Stat(filepath.Join(e.dir, "evil")); err != nil || e.toasts[0] != "Downloaded: evil" {
		t.Fatalf("hostile name: %v %v", err, e.toasts)
	}
}

func TestSaveToDownloadsClashOpensDialog(t *testing.T) {
	e := newSaveEnv(t)
	existing := writeTemp(t, e.dir, "report.pdf", "mine")
	e.dialogErr = codedErr{uint32(gtk.DialogErrorQuark()), int(gtk.DialogErrorDismissed)}
	saveToDownloads(e.h, model.Chat{}, readyDoc("d1", "report.pdf"))
	e.until(t, func() bool { return len(e.dialogs) > 0 })
	if want := "File already exists. Save as…|" + e.dir + "|report.pdf"; e.dialogs[0] != want {
		t.Fatalf("dialog %q, want %q", e.dialogs[0], want)
	}
	// Dismissed: nothing written, no toast, no fetch.
	if len(e.svc.savedTo()) != 0 || len(e.toasts) != 0 || e.svc.fetches != 0 {
		t.Fatalf("wrote before the choice: %v %v %d", e.svc.savedTo(), e.toasts, e.svc.fetches)
	}
	if b, _ := os.ReadFile(existing); string(b) != "mine" {
		t.Fatal("existing file changed")
	}
	// A chosen path saves there.
	e.dialogErr = nil
	e.dialogPath = filepath.Join(e.dir, "report (1).pdf")
	saveToDownloads(e.h, model.Chat{}, readyDoc("d1", "report.pdf"))
	e.until(t, func() bool { return len(e.toasts) > 0 })
	if e.toasts[0] != "Downloaded: report (1).pdf" || !slices.Equal(e.svc.savedTo(), []string{e.dialogPath}) {
		t.Fatalf("toasts %v saves %v", e.toasts, e.svc.savedTo())
	}
	// A symlink at the target counts as a clash too (Lstat).
	os.Remove(existing)
	if err := os.Symlink("/etc/passwd", existing); err != nil {
		t.Fatal(err)
	}
	e.dialogs, e.dialogErr = nil, context.Canceled
	saveToDownloads(e.h, model.Chat{}, readyDoc("d1", "report.pdf"))
	e.until(t, func() bool { return len(e.dialogs) > 0 })
	if fi, err := os.Lstat(existing); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink replaced")
	}
}

func TestSaveToDownloadsLateClash(t *testing.T) {
	e := newSaveEnv(t)
	target := filepath.Join(e.dir, "report.pdf")
	gate := make(chan struct{})
	e.svc.fetchGate = gate
	e.dialogErr = context.Canceled
	saveToDownloads(e.h, model.Chat{}, readyDoc("d1", "report.pdf"))
	waitFor(t, func() bool { e.svc.mu.Lock(); defer e.svc.mu.Unlock(); return e.svc.fetches == 0 })
	e.q.run(t) // name looked up, no clash: fetch starts
	waitFor(t, func() bool { e.svc.mu.Lock(); defer e.svc.mu.Unlock(); return e.svc.fetches == 1 })
	// Another program creates the file while we download.
	writeTemp(t, e.dir, "report.pdf", "theirs")
	close(gate)
	e.until(t, func() bool { return len(e.dialogs) > 0 })
	if b, _ := os.ReadFile(target); string(b) != "theirs" || len(e.svc.savedTo()) != 0 {
		t.Fatalf("overwrote a new file: %q %v", b, e.svc.savedTo())
	}
}

func TestSaveErrors(t *testing.T) {
	e := newSaveEnv(t)
	m := readyDoc("d1", "report.pdf")

	e.svc.nameErr = model.ErrNotFound
	saveToDownloads(e.h, model.Chat{}, m)
	e.until(t, func() bool { return len(e.toasts) > 0 })
	if e.toasts[0] != "Couldn't save report.pdf" {
		t.Fatalf("name error toast %v", e.toasts)
	}

	e.svc.nameErr, e.toasts = nil, nil
	e.svc.fetchErr = model.ErrExpired
	saveToDownloads(e.h, model.Chat{}, m)
	e.until(t, func() bool { return len(e.toasts) > 0 })
	if e.toasts[0] != "Media expired" {
		t.Fatalf("expired toast %v", e.toasts)
	}

	// SaveMediaAs fails: toast, the reserved placeholder is removed.
	e.svc.fetchErr, e.toasts = nil, nil
	e.svc.saveErr = errors.New("disk full")
	saveToDownloads(e.h, model.Chat{}, m)
	e.until(t, func() bool { return len(e.toasts) > 0 })
	if e.toasts[0] != "Couldn't save report.pdf" {
		t.Fatalf("save error toast %v", e.toasts)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "report.pdf")); !os.IsNotExist(err) {
		t.Fatal("placeholder left behind")
	}

	// The reservation itself fails (folder gone): toast.
	e.svc.saveErr, e.toasts = nil, nil
	mediaSavesFor(e.h).dir = filepath.Join(e.dir, "gone")
	saveToDownloads(e.h, model.Chat{}, m)
	e.until(t, func() bool { return len(e.toasts) > 0 })
	if e.toasts[0] != "Couldn't save report.pdf" {
		t.Fatalf("reserve error toast %v", e.toasts)
	}
	if len(mediaSavesFor(e.h).busy) != 0 {
		t.Fatal("busy after errors")
	}

	// No Downloads folder at all.
	mediaSavesFor(e.h).dir = ""
	prevX, prevH := xdgDownloadDir, userHomeDir
	t.Cleanup(func() { xdgDownloadDir, userHomeDir = prevX, prevH })
	xdgDownloadDir = func() string { return "" }
	userHomeDir = func() (string, error) { return "", errors.New("none") }
	e.toasts = nil
	saveToDownloads(e.h, model.Chat{}, m)
	e.until(t, func() bool { return len(e.toasts) > 0 })
	if e.toasts[0] != "Couldn't save report.pdf" {
		t.Fatalf("no folder toast %v", e.toasts)
	}
}

func TestSaveCancelAndBusy(t *testing.T) {
	e := newSaveEnv(t)
	gate := make(chan struct{})
	e.svc.fetchGate = gate
	m := readyDoc("d1", "report.pdf")
	var ends []error
	r, ok := newSaveRequest(e.h, model.Chat{}, m, downloadedToast)
	if !ok {
		t.Fatal("no request")
	}
	r.after = func(err error) { ends = append(ends, err) }
	r.toDownloads()
	// A second click while saving is ignored.
	saveToDownloads(e.h, model.Chat{}, m)
	e.q.run(t)
	waitFor(t, func() bool { e.svc.mu.Lock(); defer e.svc.mu.Unlock(); return e.svc.fetches == 1 })
	select {
	case f := <-e.q:
		t.Fatalf("second save posted %p", f)
	case <-time.After(20 * time.Millisecond):
	}
	// The ring's cancel cancels the download: silent end.
	mediaDownloadsFor(e.h).Cancel(m.ChatID, m.ID)
	e.until(t, func() bool { return len(ends) > 0 })
	if !errors.Is(ends[0], context.Canceled) || len(e.toasts) != 0 || len(mediaSavesFor(e.h).busy) != 0 {
		t.Fatalf("ends %v toasts %v", ends, e.toasts)
	}
	close(gate)
}

func TestSaveLogoutCancels(t *testing.T) {
	e := newSaveEnv(t)
	started := make(chan struct{})
	release := make(chan struct{})
	e.svc.saveHook = func(string) { close(started); <-release }
	saveToDownloads(e.h, model.Chat{}, readyDoc("d1", "report.pdf"))
	e.q.run(t) // name → fetch
	e.q.run(t) // fetch result → save goroutine
	<-started
	onMediaSaveLogout(e.h, model.Event{Type: model.EventLoggedOut})
	close(release)
	e.q.run(t)
	if len(e.toasts) != 0 {
		t.Fatalf("toast after logout cancel: %v", e.toasts)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "report.pdf")); !os.IsNotExist(err) {
		t.Fatal("placeholder left after cancel")
	}
	onMediaSaveLogout(nil, model.Event{}) // nil Host: inert
}

// The save dialog runs on the session's context: logout closes it.
func TestSaveDialogEndsAtLogout(t *testing.T) {
	e := newSaveEnv(t)
	e.dialogErr = context.Canceled
	saveAsDialog(e.h, model.Chat{}, readyDoc("d1", "report.pdf"), e.dir, "report.pdf")
	if e.dialogCtx == nil || e.dialogCtx.Err() != nil {
		t.Fatalf("dialog ctx %v", e.dialogCtx)
	}
	onMediaSaveLogout(e.h, model.Event{Type: model.EventLoggedOut})
	if !errors.Is(e.dialogCtx.Err(), context.Canceled) {
		t.Fatal("logout did not end the dialog's context")
	}
}

func TestAskDownloadLocation(t *testing.T) {
	e := newSaveEnv(t)
	prefs := e.h.Prefs()
	prefs.AskDownloadLocation = true
	e.h.ApplyPrefs(prefs)
	m := readyDoc("d1", "report.pdf")
	e.dialogErr = context.Canceled
	saveToDownloads(e.h, model.Chat{}, m)
	saveToDownloads(e.h, model.Chat{}, m)
	e.until(t, func() bool { return len(e.dialogs) > 0 })
	if len(e.toasts) != 0 || e.svc.fetches != 0 || len(e.svc.savedTo()) != 0 || len(mediaSavesFor(e.h).busy) != 0 {
		t.Fatal("dismissed download fetched, saved, notified or remained busy")
	}
	e.dialogErr = nil
	e.dialogPath = filepath.Join(e.dir, "renamed.pdf")
	saveToDownloads(e.h, model.Chat{}, m)
	e.until(t, func() bool { return len(e.toasts) > 0 })
	if len(e.dialogs) != 2 || !slices.Equal(e.svc.savedTo(), []string{e.dialogPath}) {
		t.Fatalf("dialogs %v, saved %v", e.dialogs, e.svc.savedTo())
	}
}

func TestSaveAsFlows(t *testing.T) {
	e := newSaveEnv(t)
	m := readyDoc("d1", "report.pdf")
	// "Save as…": the suggested name and folder, then the dialog.
	e.dialogPath = filepath.Join(e.dir, "chosen.pdf")
	saveAsMedia(e.h, model.Chat{}, m)
	e.until(t, func() bool { return len(e.toasts) > 0 })
	if want := "Save as|" + e.dir + "|report.pdf"; !slices.Equal(e.dialogs, []string{want}) {
		t.Fatalf("dialogs %v", e.dialogs)
	}
	if e.toasts[0] != "Downloaded: chosen.pdf" || !slices.Equal(e.svc.savedTo(), []string{e.dialogPath}) {
		t.Fatalf("toasts %v saves %v", e.toasts, e.svc.savedTo())
	}
	// A location without a local path.
	e.dialogPath, e.toasts = "", nil
	saveAsDialog(e.h, model.Chat{}, m, e.dir, "x.pdf")
	if len(e.toasts) != 1 || e.toasts[0] != "Couldn't save x.pdf" {
		t.Fatalf("non-local toasts %v", e.toasts)
	}
	// A dialog failure (not a dismissal).
	e.dialogErr, e.toasts = errors.New("portal down"), nil
	saveAsDialog(e.h, model.Chat{}, m, e.dir, "x.pdf")
	if len(e.toasts) != 1 || e.toasts[0] != "Couldn't save x.pdf" {
		t.Fatalf("dialog error toasts %v", e.toasts)
	}
	// The Downloads folder from the desktop when no override is set.
	prevX := xdgDownloadDir
	t.Cleanup(func() { xdgDownloadDir = prevX })
	xdgDownloadDir = func() string { return e.dir }
	mediaSavesFor(e.h).dir = ""
	e.dialogErr, e.dialogs = context.Canceled, nil
	saveAsMedia(e.h, model.Chat{}, m)
	e.until(t, func() bool { return len(e.dialogs) > 0 })
	if want := "Save as|" + e.dir + "|report.pdf"; e.dialogs[0] != want {
		t.Fatalf("xdg dialog %v", e.dialogs)
	}
	// Name lookup failure.
	e.dialogErr, e.toasts, e.dialogs = nil, nil, nil
	e.svc.nameErr = errors.New("gone")
	saveAsMedia(e.h, model.Chat{}, m)
	e.until(t, func() bool { return len(e.toasts) > 0 })
	if e.toasts[0] != "Couldn't save report.pdf" || len(e.dialogs) != 0 {
		t.Fatalf("name error %v %v", e.toasts, e.dialogs)
	}
	// Without media or a service: nothing.
	saveAsMedia(e.h, model.Chat{}, model.Message{ID: "t"})
	saveAsDialog(e.h, model.Chat{}, model.Message{ID: "t"}, "", "")
	saveToDownloads(e.h, model.Chat{}, model.Message{ID: "t"})
	plain := (&Context{Backend: &stubBackend{}}).host()
	saveToDownloads(plain, model.Chat{}, m)
	saveAsMedia(plain, model.Chat{}, m)
	if len(e.dialogs) != 0 {
		t.Fatal("dialog without media")
	}
}

func TestSaveAsAction(t *testing.T) {
	e := newSaveEnv(t)
	var act MessageAction
	for _, a := range extensions.msgActions {
		if a.ID == "media.saveas" {
			act = a
		}
	}
	if act.ID == "" || act.Label != "Save as…" || act.Order != 60 {
		t.Fatalf("action %+v", act)
	}
	vis := func(h *Host, m model.Message) bool { return act.Visible(MessageActionCtx{Host: h, Msg: m}) }
	img := model.Message{ID: "i", ChatID: "c", Kind: model.KindImage, Media: &model.Media{State: model.MediaRemote}}
	if !vis(e.h, img) || !vis(e.h, readyDoc("d", "a.pdf")) {
		t.Fatal("hidden for media")
	}
	if vis(e.h, model.Message{ID: "t", Kind: model.KindText}) {
		t.Fatal("visible for text")
	}
	del := img
	del.Deleted = true
	if vis(e.h, del) {
		t.Fatal("visible for deleted")
	}
	if vis((&Context{Backend: &stubBackend{}}).host(), img) {
		t.Fatal("visible without a media service")
	}
	e.dialogErr = context.Canceled
	act.Activate(MessageActionCtx{Host: e.h, Msg: img})
	e.until(t, func() bool { return len(e.dialogs) > 0 })
	if !strings.HasPrefix(e.dialogs[0], "Save as|") {
		t.Fatalf("dialog %v", e.dialogs)
	}
}

func TestOpenDocumentRisky(t *testing.T) {
	e := newSaveEnv(t)
	for _, c := range []struct {
		name, mime, data string
	}{
		{"install.sh", "application/pdf", "%PDF"},      // name
		{"tool.pdf", "application/x-executable", "x"},  // mime
		{"tool2.pdf", "application/pdf", "\x7fELF..."}, // content
		{"x.jnlp", "", "<jnlp/>"},                      // handler-run type
		{"notes.txt", "text/plain", "[Desktop Entry]"}, // link entry
		{"data.pdf", "", "\x00\x01binary"},             // not a PDF
	} {
		local := writeTemp(t, t.TempDir(), "cache"+filepath.Ext(c.name), c.data)
		e.svc.fetch = model.Media{State: model.MediaReady, LocalPath: local, Mime: c.mime}
		e.svc.name = c.name
		m := docMsg("r-"+c.name+c.mime, &model.Media{State: model.MediaReady, FileName: c.name, Mime: c.mime, LocalPath: local})
		e.toasts = nil
		var end []error
		openDocumentThen(e.h, model.Chat{}, m, func(err error) { end = append(end, err) })
		e.until(t, func() bool { return len(end) > 0 })
		if len(e.launched) != 0 {
			t.Fatalf("%s launched", c.name)
		}
		if !slices.Equal(e.toasts, []string{"Saved instead of opening " + c.name}) || end[0] != nil {
			t.Fatalf("%s: toasts %v end %v", c.name, e.toasts, end)
		}
		if _, err := os.Stat(filepath.Join(e.dir, c.name)); err != nil {
			t.Fatalf("%s not saved: %v", c.name, err)
		}
	}
	// A cache file with a ".bin" name is never launched either.
	bin := writeTemp(t, t.TempDir(), "abc.bin", "data")
	e.svc.fetch = model.Media{State: model.MediaReady, LocalPath: bin}
	e.svc.name = "notes"
	var end []error
	openDocumentThen(e.h, model.Chat{}, docMsg("bin", &model.Media{State: model.MediaReady, LocalPath: bin}), func(err error) { end = append(end, err) })
	e.until(t, func() bool { return len(end) > 0 })
	if len(e.launched) != 0 {
		t.Fatal(".bin launched")
	}
}

func TestOpenDocumentLaunch(t *testing.T) {
	e := newSaveEnv(t)
	local := e.svc.fetch.LocalPath
	m := docMsg("d1", &model.Media{State: model.MediaReady, FileName: "report.pdf", Mime: "application/pdf", LocalPath: "/stale/path.pdf"})
	var end []error
	record := func(err error) { end = append(end, err) }

	openDocumentThen(e.h, model.Chat{}, m, record)
	e.until(t, func() bool { return len(end) == 1 })
	// FetchMedia's path is the one opened (not the bound one).
	if !slices.Equal(e.launched, []string{local}) || len(e.toasts) != 0 || e.svc.fetches != 1 {
		t.Fatalf("launched %v toasts %v fetches %d", e.launched, e.toasts, e.svc.fetches)
	}
	// Dismissed chooser: silent.
	e.launchErr = codedErr{uint32(gtk.DialogErrorQuark()), int(gtk.DialogErrorDismissed)}
	openDocumentThen(e.h, model.Chat{}, m, record)
	e.until(t, func() bool { return len(end) == 2 })
	if len(e.toasts) != 0 || len(e.dialogs) != 0 {
		t.Fatalf("dismissal toasted %v %v", e.toasts, e.dialogs)
	}
	// No app: toast and the Save as dialog.
	e.launchErr = errors.New("no handler")
	e.dialogErr = context.Canceled
	openDocument(e.h, model.Chat{}, m)
	e.until(t, func() bool { return len(e.dialogs) > 0 })
	if !slices.Equal(e.toasts, []string{"No app to open report.pdf"}) || !strings.HasPrefix(e.dialogs[0], "Save as|") {
		t.Fatalf("no app: %v %v", e.toasts, e.dialogs)
	}
}

func TestOpenDocumentErrors(t *testing.T) {
	e := newSaveEnv(t)
	m := docMsg("d1", &model.Media{State: model.MediaReady, FileName: "report.pdf"})
	var end []error
	record := func(err error) { end = append(end, err) }
	// Not ready / no media / no ID: nothing.
	openDocumentThen(e.h, model.Chat{}, docMsg("r", &model.Media{State: model.MediaRemote}), record)
	openDocumentThen(e.h, model.Chat{}, docMsg("n", nil), record)
	openDocumentThen(e.h, model.Chat{}, docMsg("", &model.Media{State: model.MediaReady}), record)
	if len(end) != 0 || e.svc.fetches != 0 {
		t.Fatal("opened a document that is not ready")
	}
	// FetchMedia fails.
	e.svc.fetchErr = errors.New("network")
	openDocumentThen(e.h, model.Chat{}, m, record)
	e.until(t, func() bool { return len(end) == 1 })
	if !slices.Equal(e.toasts, []string{"Couldn't open report.pdf"}) {
		t.Fatalf("fetch error toasts %v", e.toasts)
	}
	// The cached file vanished between FetchMedia and the sniff.
	e.svc.fetchErr, e.toasts = nil, nil
	e.svc.fetch = model.Media{State: model.MediaReady, LocalPath: filepath.Join(t.TempDir(), "gone.pdf")}
	mediaDownloadsFor(e.h).CancelAll() // forget the cached result
	openDocumentThen(e.h, model.Chat{}, m, record)
	e.until(t, func() bool { return len(end) == 2 })
	if !slices.Equal(e.toasts, []string{"Couldn't open report.pdf"}) || len(e.launched) != 0 {
		t.Fatalf("missing file toasts %v launched %v", e.toasts, e.launched)
	}
	// Cancelled fetch: silent.
	e.toasts = nil
	gate := make(chan struct{})
	e.svc.fetchGate = gate
	mediaDownloadsFor(e.h).CancelAll()
	openDocumentThen(e.h, model.Chat{}, m, record)
	waitFor(t, func() bool { return mediaDownloadsFor(e.h).Downloading(m.ChatID, m.ID) })
	mediaDownloadsFor(e.h).Cancel(m.ChatID, m.ID)
	e.until(t, func() bool { return len(end) == 3 })
	if len(e.toasts) != 0 {
		t.Fatalf("cancel toasted %v", e.toasts)
	}
	close(gate)
}

func TestOpenDocumentWithoutService(t *testing.T) {
	isolateExtensions(t)
	q := make(mediaQueue, 8)
	var toasts []string
	h := (&Context{Backend: &stubBackend{}, Post: q.post, Toast: func(s string) { toasts = append(toasts, s) }}).host()
	prevL := launchFileFn
	t.Cleanup(func() { launchFileFn = prevL })
	var launched []string
	launchFileFn = func(_ *gtk.Window, p string, done func(error)) { launched = append(launched, p); done(nil) }
	local := writeTemp(t, t.TempDir(), "a.pdf", "%PDF-1.7")
	var end []error
	record := func(err error) { end = append(end, err) }
	// Nor does the player's launcher (lightbox, video bubble).
	launchMediaFile(h, model.Chat{}, docMsg("v", &model.Media{State: model.MediaReady, LocalPath: local, FileName: "a.pdf"}), local)
	if len(launched) != 0 || !slices.Equal(toasts, []string{"Couldn't open a.pdf"}) {
		t.Fatalf("launchMediaFile without service: launched %v toasts %v", launched, toasts)
	}
	toasts = nil
	// No coordinator: the bound LocalPath (not from FetchMedia) is never
	// launched.
	openDocumentThen(h, model.Chat{}, docMsg("d", &model.Media{State: model.MediaReady, LocalPath: local, FileName: "a.pdf"}), record)
	if len(launched) != 0 || !slices.Equal(toasts, []string{"Couldn't open a.pdf"}) || len(end) != 1 || !errors.Is(end[0], errors.ErrUnsupported) {
		t.Fatalf("launched %v toasts %v end %v", launched, toasts, end)
	}
	// The guard itself, given a fetched file: a safe one launches...
	toasts = nil
	checkAndLaunch(h, model.Chat{}, docMsg("d", nil), model.Media{LocalPath: local, Mime: "application/pdf"}, record)
	q.run(t)
	if !slices.Equal(launched, []string{local}) || len(end) != 2 {
		t.Fatalf("safe: launched %v", launched)
	}
	// ...an unsafe one cannot be saved without a service: toast.
	sh := writeTemp(t, t.TempDir(), "x.sh", "#!/bin/sh")
	checkAndLaunch(h, model.Chat{}, docMsg("s", &model.Media{FileName: "x.sh"}), model.Media{LocalPath: sh}, record)
	q.run(t)
	if len(launched) != 1 || !slices.Equal(toasts, []string{"Couldn't open x.sh"}) || len(end) != 3 || !errors.Is(end[2], errNotSafeToOpen) {
		t.Fatalf("unsafe without service: %v %v %v", launched, toasts, end)
	}
}

func TestOpenWhenReady(t *testing.T) {
	e := newSaveEnv(t)
	m := docMsg("d1", &model.Media{State: model.MediaRemote, FileName: "report.pdf"})
	// No open chat (component Host): downloaded, not opened.
	openWhenReady(e.h, model.Chat{ID: m.ChatID}, m)
	e.q.run(t)
	if e.svc.fetches != 1 || len(e.launched) != 0 {
		t.Fatalf("fetches %d launched %v", e.svc.fetches, e.launched)
	}
	// A failed download opens nothing.
	e.svc.fetchErr = errors.New("x")
	mediaDownloadsFor(e.h).CancelAll()
	openWhenReady(e.h, model.Chat{ID: m.ChatID}, m)
	e.q.run(t)
	if len(e.launched) != 0 {
		t.Fatal("opened after an error")
	}
	// Its chat open: the finished download opens the loaded (newest) copy.
	e.svc.fetchErr = nil
	cur := m
	cur.Text = "edited"
	ctl := newChatController(e.h.c, &recSurface{})
	ctl.isOpen, ctl.chat, ctl.msgs = true, model.Chat{ID: m.ChatID}, []model.Message{cur}
	e.h.chat = &ChatView{ctl: ctl}
	openWhenReady(e.h, model.Chat{ID: m.ChatID}, m)
	e.until(t, func() bool { return len(e.launched) == 1 })
	if e.launched[0] != e.svc.fetch.LocalPath {
		t.Fatalf("launched %v", e.launched)
	}
	// Not loaded in the open chat: the bound copy is used.
	openWhenReady(e.h, model.Chat{ID: m.ChatID}, docMsg("d9", m.Media))
	e.until(t, func() bool { return len(e.launched) == 2 })
	// Another chat open by the time it finishes: not opened.
	e.h.chat.ctl.chat.ID = "other@s.whatsapp.net"
	openWhenReady(e.h, model.Chat{ID: m.ChatID}, docMsg("d8", m.Media)) // not cached: a real fetch
	e.q.run(t)
	if len(e.launched) != 2 {
		t.Fatalf("opened in another chat: %v", e.launched)
	}
}

// TestReadHeadFIFO: a FIFO at a cached path is refused at once instead of
// blocking the launch goroutine until a writer appears.
func TestReadHeadFIFO(t *testing.T) {
	p := filepath.Join(t.TempDir(), "pipe.pdf")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skip("mkfifo:", err)
	}
	done := make(chan error, 1)
	go func() { _, err := readHead(p, 64); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, fs.ErrInvalid) {
			t.Fatalf("fifo: %v", err)
		}
	case <-time.After(3 * time.Second):
		if f, err := os.OpenFile(p, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
		t.Fatal("readHead blocked on a FIFO")
	}
}

func sizedDoc(id, name string, size int64) model.Message {
	m := readyDoc(id, name)
	m.Media.Size = size
	return m
}

// The same file already in Downloads (same size): a toast, no dialog, no save.
func TestSaveToDownloadsAlreadyThere(t *testing.T) {
	e := newSaveEnv(t)
	writeTemp(t, e.dir, "report.pdf", "12345")
	var after []error
	r, _ := newSaveRequest(e.h, model.Chat{}, sizedDoc("d1", "report.pdf", 5), downloadedToast)
	r.after = func(err error) { after = append(after, err) }
	r.toDownloads()
	e.until(t, func() bool { return len(e.toasts) > 0 })
	if !slices.Equal(e.toasts, []string{"Already in Downloads"}) || len(e.dialogs) != 0 ||
		len(e.svc.savedTo()) != 0 || e.svc.fetches != 0 {
		t.Fatalf("toasts %v dialogs %v saves %v", e.toasts, e.dialogs, e.svc.savedTo())
	}
	if len(mediaSavesFor(e.h).busy) != 0 || len(after) != 1 || after[0] != nil {
		t.Fatalf("busy %v after %v", mediaSavesFor(e.h).busy, after)
	}
}

// A different size, an unknown size or a non-regular file still asks.
func TestSaveToDownloadsDifferentFileAsks(t *testing.T) {
	for name, size := range map[string]int64{"other size": 99, "unknown size": 0} {
		t.Run(name, func(t *testing.T) {
			e := newSaveEnv(t)
			writeTemp(t, e.dir, "report.pdf", "12345")
			e.dialogErr = context.Canceled
			saveToDownloads(e.h, model.Chat{}, sizedDoc("d1", "report.pdf", size))
			e.until(t, func() bool { return len(e.dialogs) > 0 })
			if len(e.toasts) != 0 {
				t.Fatalf("toasts %v", e.toasts)
			}
		})
	}
	t.Run("directory", func(t *testing.T) {
		e := newSaveEnv(t)
		if err := os.Mkdir(filepath.Join(e.dir, "report.pdf"), 0o755); err != nil {
			t.Fatal(err)
		}
		e.dialogErr = context.Canceled
		saveToDownloads(e.h, model.Chat{}, sizedDoc("d1", "report.pdf", 0))
		e.until(t, func() bool { return len(e.dialogs) > 0 })
	})
}

// Dismissals and errors of the save dialog are logged, not toasted silently.
func TestSaveDialogLogsOutcome(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	e := newSaveEnv(t)
	e.dialogErr = codedErr{uint32(gtk.DialogErrorQuark()), int(gtk.DialogErrorDismissed)}
	r, _ := newSaveRequest(e.h, model.Chat{}, readyDoc("d1", "a.pdf"), downloadedToast)
	r.dialog("t", e.dir, "a.pdf")
	if !strings.Contains(buf.String(), "save dialog c@s.whatsapp.net/d1: dismissed") {
		t.Fatalf("dismissal not logged: %q", buf.String())
	}
	buf.Reset()
	e.dialogErr = errors.New("portal down")
	r.dialog("t", e.dir, "a.pdf")
	if !strings.Contains(buf.String(), "portal down") {
		t.Fatalf("error not logged: %q", buf.String())
	}
}
