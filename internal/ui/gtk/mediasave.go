package gtkui

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Saving and opening media (M4 Task 5, R-M4-3 and R-M4-7). The bubble's
// download buttons save into the XDG Downloads folder under the suggested
// name and ask with a save dialog only on a name clash (React
// DownloadImageToFile); "Save as…" in the message menu always asks.
// Documents open with the desktop's handler (GtkFileLauncher, which uses
// the OpenURI portal when sandboxed) unless they look executable: those
// are saved instead. Every backend call and file access runs off the main
// thread; the UI goes through FetchMedia before it touches a LocalPath.

const (
	maxSaveNameBytes = 255 // longest file name on Linux file systems
	riskyHeadBytes   = 512 // bytes of a document sniffed before opening it
	fallbackSaveName = "download"
)

// Seams for tests: the Downloads folder lookup, the save dialog and the
// file launcher never reach a portal in tests.
var (
	xdgDownloadDir = func() string { return glib.GetUserSpecialDir(glib.UserDirectoryDownload) }
	userHomeDir    = os.UserHomeDir
	isDirectory    = func(p string) bool {
		fi, err := os.Stat(p)
		return err == nil && fi.IsDir()
	}
	// saveDialogFn asks for a destination (GtkFileDialog.Save, GTK 4.10);
	// done gets the chosen path or an error (dismissal included).
	saveDialogFn = showSaveDialog
	// launchFileFn opens path with the desktop's default application
	// (GtkFileLauncher, GTK 4.10); done gets the launch error.
	launchFileFn = launchFile
)

// errSaveClash: the destination appeared between the check and the save.
var errSaveClash = errors.New("gtkui: save destination exists")

// errNoSaveDir: neither the Downloads folder nor a home directory exists.
var errNoSaveDir = errors.New("gtkui: no downloads folder")

// errNotLocal: the dialog chose a location without a local path.
var errNotLocal = errors.New("gtkui: chosen file has no local path")

// downloadsDir is the XDG Downloads folder, else $HOME/Downloads, else the
// home directory ("" without one). Blocking I/O (Stat): never on the main
// thread.
func downloadsDir() string {
	if d := xdgDownloadDir(); d != "" && filepath.IsAbs(d) && isDirectory(d) {
		return filepath.Clean(d)
	}
	home, err := userHomeDir()
	if err != nil || home == "" || !filepath.IsAbs(home) {
		return ""
	}
	home = filepath.Clean(home)
	if d := filepath.Join(home, "Downloads"); isDirectory(d) {
		return d
	}
	return home
}

// downloadTarget joins dir and a sanitised suggested name: its last path
// element without separators, control and format characters or leading
// dots, valid UTF-8, at most 255 bytes with the extension kept; "" becomes
// "download". Pure.
func downloadTarget(dir, suggested string) string {
	return filepath.Join(dir, safeSaveName(suggested))
}

// safeSaveName is downloadTarget's name rule (same as the backend's
// mediaDownloadName). Pure.
func safeSaveName(name string) string {
	name = sanitizeSaveName(lastPathElem(name))
	if name == "" {
		name = fallbackSaveName
	}
	return capSaveName(name)
}

// lastPathElem is the part after the last '/' or '\'.
func lastPathElem(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		return name[i+1:]
	}
	return name
}

// sanitizeSaveName maps control, format (bidi overrides and isolates,
// zero-width marks) and reserved characters to '_', repairs invalid UTF-8
// and trims surrounding spaces and leading dots. Pure.
func sanitizeSaveName(name string) string {
	name = strings.ToValidUTF8(name, "_")
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || unicode.IsControl(r) || r == utf8.RuneError ||
			unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return '_'
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		}
		return r
	}, name)
	name = strings.TrimLeft(strings.TrimSpace(name), ".")
	return strings.TrimSpace(name)
}

// capSaveName cuts name to 255 bytes on a rune boundary, keeping an
// extension of at most 16 bytes. Pure.
func capSaveName(name string) string {
	if len(name) <= maxSaveNameBytes {
		return name
	}
	ext := filepath.Ext(name)
	if len(ext) > 16 {
		ext = ""
	}
	stem := name[:len(name)-len(ext)]
	limit := maxSaveNameBytes - len(ext)
	for limit > 0 && !utf8.RuneStart(stem[limit]) {
		limit--
	}
	return stem[:limit] + ext
}

// riskyExts are extensions a desktop would run rather than show (R-M4-7,
// plus the backend's executableExts and common script types).
var riskyExts = map[string]bool{
	".desktop": true, ".sh": true, ".bash": true, ".zsh": true, ".csh": true, ".ksh": true, ".fish": true,
	".exe": true, ".msi": true, ".bat": true, ".cmd": true, ".com": true, ".scr": true, ".pif": true,
	".jar": true, ".appimage": true, ".run": true, ".bin": true, ".elf": true, ".out": true,
	".py": true, ".pl": true, ".rb": true, ".ps1": true, ".vbs": true, ".lnk": true, ".so": true,
}

// riskyMimes are executable or script media types (lower case, no
// parameters).
var riskyMimes = map[string]bool{
	"application/x-executable": true, "application/x-sharedlib": true, "application/x-pie-executable": true,
	"application/x-elf": true, "application/x-msdownload": true, "application/x-msdos-program": true,
	"application/x-ms-dos-executable": true, "application/x-dosexec": true, "application/x-msi": true,
	"application/vnd.microsoft.portable-executable": true, "application/x-shellscript": true,
	"application/x-sh": true, "application/x-csh": true, "text/x-shellscript": true, "text/x-sh": true,
	"application/x-desktop": true, "application/x-appimage": true, "application/vnd.appimage": true,
	"application/x-iso9660-appimage": true, "application/java-archive": true, "application/x-java-archive": true,
	"application/x-python": true, "text/x-python": true, "text/x-script.python": true, "application/x-perl": true,
	"text/x-perl": true, "application/x-ruby": true, "application/x-bat": true, "application/x-ms-shortcut": true,
}

// riskyToOpen reports executable-looking documents (R-M4-7): a risky
// extension or media type (case-insensitive), or content that starts like
// a program (ELF, PE "MZ", a "#!" script, a desktop entry). Pure.
func riskyToOpen(fileName, mime string, head []byte) bool {
	if riskyExts[strings.ToLower(filepath.Ext(lastPathElem(fileName)))] {
		return true
	}
	base, _, _ := strings.Cut(mime, ";")
	if riskyMimes[strings.ToLower(strings.TrimSpace(base))] {
		return true
	}
	return riskyHead(head)
}

// riskyHead reports program-like content.
func riskyHead(head []byte) bool {
	switch {
	case len(head) >= 4 && string(head[:4]) == "\x7fELF",
		len(head) >= 2 && string(head[:2]) == "MZ",
		len(head) >= 2 && string(head[:2]) == "#!":
		return true
	}
	text := strings.TrimLeft(strings.TrimPrefix(string(head), "\ufeff"), " \t\r\n")
	return strings.HasPrefix(text, "[Desktop Entry]")
}

// isSavableMedia reports whether "Save as…" applies to m: an image,
// video, audio, document or sticker with media that has not expired, not
// deleted, with a MediaService. Pure.
func isSavableMedia(m model.Message, hasService bool) bool {
	if !hasService || m.Deleted || m.Media == nil || m.Media.State == model.MediaExpired {
		return false
	}
	switch m.Kind {
	case model.KindImage, model.KindVideo, model.KindAudio, model.KindDocument, model.KindSticker:
		return true
	}
	return false
}

// dialogDismissed reports a dialog or launcher closed by the user (or
// cancelled): no toast for those.
func dialogDismissed(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return err != nil
	}
	var ge interface {
		Quark() uint32
		ErrorCode() int
	}
	if !errors.As(err, &ge) {
		return false
	}
	switch {
	case ge.Quark() == uint32(gtk.DialogErrorQuark()):
		return ge.ErrorCode() == int(gtk.DialogErrorDismissed) || ge.ErrorCode() == int(gtk.DialogErrorCancelled)
	case ge.Quark() == uint32(gio.IOErrorQuark()):
		return ge.ErrorCode() == int(gio.IOErrorCancelled)
	}
	return false
}

// --- registration ---

func init() { registerMediaSave() }

// registerMediaSave registers the saver hook, "Save as…" and the logout
// handler (init; tests call it after isolateExtensions, see
// registerMediaSaveExtensions).
func registerMediaSave() {
	setMediaSaver(saveToDownloads)
	registerMediaSaveExtensions()
}

// registerMediaSaveExtensions is registerMediaSave without the global
// saver hook (which may be set only once per process).
func registerMediaSaveExtensions() {
	registerMessageAction(MessageAction{
		ID: "media.saveas", Label: "Save as…", Icon: &iconMediaDownload, Order: 60,
		Visible: func(a MessageActionCtx) bool {
			_, ok := mediaService(a.Host)
			return isSavableMedia(a.Msg, ok)
		},
		Activate: func(a MessageActionCtx) { saveAsMedia(a.Host, a.Chat, a.Msg) },
	})
	registerEventHandler(model.EventLoggedOut, "media.save.logout", onMediaSaveLogout)
	registerScreenshotAction("download-toast", downloadToastShot)
}

// --- per-session state ---

// mediaSaves is one session's save state (main thread).
type mediaSaves struct {
	ctx    context.Context // cancelled at logout
	cancel context.CancelFunc
	busy   map[mediaKey]bool // saves in progress (a second click is ignored)
	dir    string            // destination folder override ("" = downloadsDir)
}

func mediaSavesFor(h *Host) *mediaSaves {
	return hostExt(h, "m4.media.saves", func() *mediaSaves {
		base := context.Background()
		if c := h.Context(); c != nil && c.Ctx != nil {
			base = c.Ctx
		}
		ctx, cancel := context.WithCancel(base)
		return &mediaSaves{ctx: ctx, cancel: cancel, busy: map[mediaKey]bool{}}
	})
}

// onMediaSaveLogout cancels the session's saves.
func onMediaSaveLogout(h *Host, _ model.Event) {
	if s, ok := h.Ext("m4.media.saves", nil).(*mediaSaves); ok {
		s.cancel()
	}
}

// saveRequest is one save of one message's media.
type saveRequest struct {
	h       *Host
	chat    model.Chat
	msg     model.Message
	svc     model.MediaService
	s       *mediaSaves
	success func(name string) string // toast text on success
	after   func(err error)          // optional: runs last (main thread)
}

func (r *saveRequest) key() mediaKey { return mediaKey{r.chat.ID, r.msg.ID} }

func downloadedToast(name string) string { return i18n.Tf("Downloaded: %s", name) }

func savedInsteadToast(name string) string { return i18n.Tf("Saved instead of opening %s", name) }

// newSaveRequest prepares a save; false without media or a MediaService.
func newSaveRequest(h *Host, chat model.Chat, msg model.Message, success func(string) string) (*saveRequest, bool) {
	if msg.Media == nil || msg.ID == "" {
		return nil, false
	}
	svc, ok := mediaService(h)
	if !ok {
		log.Printf("save media %s: backend cannot save media", msg.ID)
		return nil, false
	}
	if chat.ID == "" {
		chat.ID = msg.ChatID
	}
	return &saveRequest{h: h, chat: chat, msg: msg, svc: svc, s: mediaSavesFor(h), success: success}, true
}

// saveToDownloads (the media saver hook) saves msg's media into the
// Downloads folder: off the main thread MediaFileName → target; an
// existing target opens the save dialog ("File already exists. Save as…",
// React) without writing; else FetchMedia (through the download
// coordinator, so the bubble shows progress and a click cancels) and
// SaveMediaAs; toast "Downloaded: <name>" or "Couldn't save <name>".
// Main thread entry.
func saveToDownloads(h *Host, chat model.Chat, msg model.Message) {
	if r, ok := newSaveRequest(h, chat, msg, downloadedToast); ok {
		r.toDownloads()
	}
}

// toDownloads runs saveToDownloads for r.
func (r *saveRequest) toDownloads() {
	k := r.key()
	if r.s.busy[k] {
		return
	}
	r.s.busy[k] = true
	ctx, dirOverride, post := r.s.ctx, r.s.dir, hostPost(r.h)
	go func() {
		name, err := r.svc.MediaFileName(ctx, k.chat, k.msg)
		dir := dirOverride
		if dir == "" {
			dir = downloadsDir()
		}
		var target string
		clash := false
		if err == nil && dir == "" {
			err = errNoSaveDir
		}
		if err == nil {
			target = downloadTarget(dir, name)
			_, lerr := os.Lstat(target)
			clash = lerr == nil
		}
		post(func() {
			switch {
			case err != nil:
				r.fail(err, mediaDisplayName(r.msg, name))
			case clash:
				delete(r.s.busy, k)
				r.dialog(i18n.T("File already exists. Save as…"), dir, filepath.Base(target))
			default:
				r.fetchAndSave(target, true)
			}
		})
	}()
}

// fetchAndSave downloads (or confirms) the media through the coordinator,
// then copies it to dest off the main thread. reserve creates dest
// exclusively first (the Downloads path: a file that appeared since the
// check turns into the save dialog instead of being overwritten).
func (r *saveRequest) fetchAndSave(dest string, reserve bool) {
	k := r.key()
	r.s.busy[k] = true
	name := filepath.Base(dest)
	mediaDownloadsFor(r.h).Fetch(k.chat, k.msg, func(_ model.Media, err error) {
		if err != nil {
			r.fail(err, name)
			return
		}
		ctx, post := r.s.ctx, hostPost(r.h)
		go func() {
			err := writeSave(ctx, r.svc, k.chat, k.msg, dest, reserve)
			post(func() {
				if errors.Is(err, errSaveClash) {
					delete(r.s.busy, k)
					r.dialog(i18n.T("File already exists. Save as…"), filepath.Dir(dest), name)
					return
				}
				if err != nil {
					r.fail(err, name)
					return
				}
				delete(r.s.busy, k)
				r.h.Toast(r.success(name))
				r.done(nil)
			})
		}()
	})
}

// writeSave runs SaveMediaAs (blocking).
func writeSave(ctx context.Context, svc model.MediaService, chatID, msgID, dest string, reserve bool) error {
	if reserve {
		f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			return errSaveClash
		}
		if err != nil {
			return err
		}
		f.Close()
	}
	if err := svc.SaveMediaAs(ctx, chatID, msgID, dest); err != nil {
		if reserve {
			removeIfEmpty(dest)
		}
		return err
	}
	return nil
}

// removeIfEmpty removes the placeholder writeSave reserved when the save
// left it empty.
func removeIfEmpty(path string) {
	if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() && fi.Size() == 0 {
		os.Remove(path)
	}
}

// fail ends r with an error: cancellation is silent, an expired media
// toasts "Media expired", anything else "Couldn't save <name>".
func (r *saveRequest) fail(err error, name string) {
	delete(r.s.busy, r.key())
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
	case errors.Is(err, model.ErrExpired):
		r.h.Toast(i18n.T("Media expired"))
	default:
		log.Printf("save media %s/%s: %v", r.chat.ID, r.msg.ID, err)
		r.h.Toast(i18n.Tf("Couldn't save %s", name))
	}
	r.done(err)
}

func (r *saveRequest) done(err error) {
	if r.after != nil {
		r.after(err)
	}
}

// dialog asks for a destination, then saves there (no reservation: the
// dialog confirmed any overwrite). Dismissal is silent.
func (r *saveRequest) dialog(title, folder, name string) {
	saveDialogFn(r.h.Window(), title, folder, name, func(path string, err error) {
		switch {
		case dialogDismissed(err):
			r.done(context.Canceled)
		case err == nil && path == "":
			r.fail(errNotLocal, name)
		case err != nil:
			r.fail(err, name)
		default:
			r.fetchAndSave(path, false)
		}
	})
}

// saveAsDialog opens the save dialog (title "Save as", initial folder and
// name, modal to the window); a chosen path is saved through FetchMedia
// and SaveMediaAs with the same toasts as saveToDownloads.
func saveAsDialog(h *Host, chat model.Chat, msg model.Message, folder, name string) {
	if r, ok := newSaveRequest(h, chat, msg, downloadedToast); ok {
		r.dialog(i18n.T("Save as"), folder, name)
	}
}

// saveAsMedia is the "Save as…" action: off the main thread the suggested
// name and the Downloads folder, then saveAsDialog.
func saveAsMedia(h *Host, chat model.Chat, msg model.Message) {
	r, ok := newSaveRequest(h, chat, msg, downloadedToast)
	if !ok {
		return
	}
	r.asDialog()
}

func (r *saveRequest) asDialog() {
	k := r.key()
	ctx, dirOverride, post := r.s.ctx, r.s.dir, hostPost(r.h)
	go func() {
		name, err := r.svc.MediaFileName(ctx, k.chat, k.msg)
		dir := dirOverride
		if dir == "" {
			dir = downloadsDir()
		}
		post(func() {
			if err != nil {
				r.fail(err, mediaDisplayName(r.msg, name))
				return
			}
			r.dialog(i18n.T("Save as"), dir, safeSaveName(name))
		})
	}()
}

// mediaDisplayName is the name toasts use: the suggested name, else the
// document's own, else "media" (sanitised).
func mediaDisplayName(m model.Message, suggested string) string {
	for _, n := range []string{suggested, mediaFileName(m)} {
		if s := sanitizeSaveName(lastPathElem(n)); s != "" {
			return capSaveName(s)
		}
	}
	return i18n.T("media")
}

// mediaFileName is the document's own name ("" when unknown).
func mediaFileName(m model.Message) string {
	if m.Media != nil && m.Media.FileName != "" {
		return m.Media.FileName
	}
	return m.FileName
}

// --- opening documents ---

// openDocument opens a ready document: FetchMedia first (the backend
// keeps or re-downloads the cached file), then off the main thread the
// first bytes are sniffed; an executable-looking document (riskyToOpen) is
// saved to Downloads instead ("Saved instead of opening <name>"), anything
// else goes to GtkFileLauncher. No app for it → "No app to open <name>"
// and the Save as dialog.
func openDocument(h *Host, chat model.Chat, msg model.Message) {
	openDocumentThen(h, chat, msg, nil)
}

func openDocumentThen(h *Host, chat model.Chat, msg model.Message, after func(error)) {
	md := msg.Media
	if md == nil || md.State != model.MediaReady || msg.ID == "" {
		return
	}
	if chat.ID == "" {
		chat.ID = msg.ChatID
	}
	finish := func(err error) {
		if after != nil {
			after(err)
		}
	}
	d := mediaDownloadsFor(h)
	if !d.Available() {
		checkAndLaunch(h, chat, msg, *md, finish)
		return
	}
	d.Fetch(chat.ID, msg.ID, func(got model.Media, err error) {
		if err != nil || got.LocalPath == "" {
			if err == nil || !errors.Is(err, context.Canceled) {
				log.Printf("open document %s/%s: %v", chat.ID, msg.ID, err)
				h.Toast(i18n.Tf("Couldn't open %s", mediaDisplayName(msg, "")))
			}
			finish(err)
			return
		}
		checkAndLaunch(h, chat, msg, got, finish)
	})
}

// checkAndLaunch sniffs got's file off the main thread, then saves or
// launches it.
func checkAndLaunch(h *Host, chat model.Chat, msg model.Message, got model.Media, finish func(error)) {
	path, post := got.LocalPath, hostPost(h)
	name := mediaDisplayName(msg, "")
	go func() {
		head, err := readHead(path, riskyHeadBytes)
		post(func() {
			if err != nil {
				log.Printf("open document %s/%s: %v", chat.ID, msg.ID, err)
				h.Toast(i18n.Tf("Couldn't open %s", name))
				finish(err)
				return
			}
			if riskyToOpen(mediaFileName(msg), got.Mime, head) || riskyToOpen(path, "", nil) {
				r, ok := newSaveRequest(h, chat, msg, savedInsteadToast)
				if !ok {
					h.Toast(i18n.Tf("Couldn't open %s", name))
					finish(errors.ErrUnsupported)
					return
				}
				r.after = finish
				r.toDownloads()
				return
			}
			launchFileFn(h.Window(), path, func(err error) {
				if err != nil && !dialogDismissed(err) {
					log.Printf("open document %s/%s: %v", chat.ID, msg.ID, err)
					h.Toast(i18n.Tf("No app to open %s", name))
					saveAsMedia(h, chat, msg)
				}
				finish(err)
			})
		})
	}()
}

// readHead reads up to n bytes of path (regular files only).
func readHead(path string, n int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil {
		return nil, err
	} else if !fi.Mode().IsRegular() {
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrInvalid}
	}
	return io.ReadAll(io.LimitReader(f, int64(n)))
}

// --- GTK seams ---

// showSaveDialog is the GtkFileDialog save dialog.
func showSaveDialog(win *gtk.Window, title, folder, name string, done func(path string, err error)) {
	d := gtk.NewFileDialog()
	d.SetTitle(title)
	d.SetModal(true)
	if name != "" {
		d.SetInitialName(name)
	}
	if folder != "" {
		d.SetInitialFolder(gio.NewFileForPath(folder))
	}
	d.Save(context.Background(), win, func(res gio.AsyncResulter) {
		f, err := d.SaveFinish(res)
		if err != nil || f == nil {
			done("", err)
			return
		}
		done(f.Path(), nil)
	})
}

// launchFile is the GtkFileLauncher launch (no "always ask").
func launchFile(win *gtk.Window, path string, done func(error)) {
	l := gtk.NewFileLauncher(gio.NewFileForPath(path))
	l.SetAlwaysAsk(false)
	l.Launch(context.Background(), win, func(res gio.AsyncResulter) {
		done(l.LaunchFinish(res))
	})
}
