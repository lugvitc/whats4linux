// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	glibv2 "github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// attachBackend is a stub backend that also sends media.
type attachBackend struct {
	*stubBackend
	*recSender
}

// attachEnv is a lone chat view with the attachment extensions.
type attachEnv struct {
	c      *Context
	v      *ChatView
	h      *Host
	b      *attachBackend
	toasts []string
}

func newAttachEnv(t *testing.T, withMedia bool, extra ...func()) *attachEnv {
	t.Helper()
	testUI(t)
	withCacheDir(t)
	isolateExtensions(t)
	registerAttachExtensions()
	for _, f := range extra {
		f()
	}
	e := &attachEnv{b: &attachBackend{stubBackend: &stubBackend{}, recSender: &recSender{}}}
	var b model.Backend = e.b.stubBackend
	if withMedia {
		b = e.b
	}
	e.c = mediaContext(b)
	e.c.Toast = func(s string) { e.toasts = append(e.toasts, s) }
	e.v = NewChatView(e.c)
	e.h = e.c.host()
	showInWindow(t, e.v.Root)
	t.Cleanup(func() { // leave nothing pending for attachPendingAny
		if c := e.ctl(); c != nil {
			c.Reset()
			c.SetChat("")
		}
	})
	return e
}

func (e *attachEnv) ctl() *attachCtl { return attachCtlOf(e.h) }

func (e *attachEnv) staged() (stagedItem, bool) {
	it, _, _, ok := e.ctl().Staged(e.ctl().Open())
	return it, ok
}

// attachMenuLabels lists the attach menu's visible entries.
func attachMenuLabels(k *composer) []string {
	var out []string
	for _, en := range k.attachItems {
		if en.button.Visible() {
			l := gtk.BaseWidget(gtk.BaseWidget(en.button.Child()).LastChild()).Cast().(*gtk.Label)
			out = append(out, l.Text())
		}
	}
	return out
}

func TestAttachMenu(t *testing.T) {
	// M6 registers Poll and Contact; they follow ours.
	e := newAttachEnv(t, true, registerPollExtensions, registerContactShareExtensions)
	k := e.v.input
	if k.attach == nil || k.attach.Visible() {
		t.Fatal("attach button visible without a chat")
	}
	var ids []string
	for _, en := range k.attachItems {
		ids = append(ids, en.item.ID)
	}
	if !slices.Equal(ids, []string{"photos", "document", "poll", "contact"}) {
		t.Fatalf("order %v", ids)
	}
	e.v.Open(chatA)
	if !k.attach.Visible() {
		t.Fatal("attach button hidden")
	}
	// The stub backend has no polls or contact sharing.
	if got := attachMenuLabels(k); !slices.Equal(got, []string{"Photos & videos", "Document"}) {
		t.Fatalf("items %v", got)
	}
	e.v.Open(model.Chat{ID: "1@newsletter", Kind: model.ChatNewsletter})
	if k.attach.Visible() {
		t.Fatalf("channel shows %v", attachMenuLabels(k))
	}

	// No media service: the entries hide.
	e2 := newAttachEnv(t, false)
	e2.v.Open(chatA)
	if e2.v.input.attach.Visible() {
		t.Fatal("attach without a media service")
	}
}

func TestFileDialogStages(t *testing.T) {
	e := newAttachEnv(t, true)
	dir := t.TempDir()
	img := writeFile(t, dir, "photo.png", pngBytes(t, 4, 3))
	prev := attachChooseFile
	t.Cleanup(func() { attachChooseFile = prev })
	var asked []bool
	pick, chosen := img, true
	attachChooseFile = func(h *Host, document bool, cb func([]*gio.File)) {
		asked = append(asked, document)
		if !chosen {
			cb(nil)
			return
		}
		cb(gfiles(pick))
	}
	e.v.Open(chatA)
	click := func(id string) {
		for _, en := range e.v.input.attachItems {
			if en.item.ID == id {
				en.button.Emit("clicked")
			}
		}
	}
	click("photos")
	pumpUntil(t, "batch", func() bool { b := attachmentBatchOf(e.h).cur; return b != nil && len(b.files) == 1 })
	b := attachmentBatchOf(e.h).cur
	if b.files[0].item.Att.Kind != model.KindImage || b.files[0].item.Att.Path != img ||
		b.count.Text() != "1" || !slices.Equal(asked, []bool{false}) {
		t.Fatalf("batch %+v asked %v", b.files, asked)
	}
	if e.ctl().preview.root.Visible() {
		t.Fatal("old preview card still shown")
	}
	click("document")
	pumpUntil(t, "document", func() bool { return len(b.files) == 2 })
	if b.files[1].item.Att.Kind != model.KindDocument || b.count.Text() != "2" {
		t.Fatal("document was not added to the batch")
	}
	// Cancelled: nothing changes; a non-local pick toasts.
	chosen = false
	click("photos")
	pumpFor(50 * time.Millisecond)
	if len(b.files) != 2 {
		t.Fatal("cancel changed the batch")
	}
	pick, chosen = "", true
	click("photos")
	pumpUntil(t, "toast", func() bool { return len(e.toasts) == 1 })
	if e.toasts[0] != "Only local files can be attached" {
		t.Fatalf("toast %q", e.toasts[0])
	}
	b.closedByHost() // this isolated ChatView has no full-page host
}

func TestAttachmentBatchCaptionsAndSend(t *testing.T) {
	testUI(t)
	e := newAttachEnv(t, true)
	e.v.Open(chatA)
	dir := t.TempDir()
	first := writeFile(t, dir, "one.png", pngBytes(t, 3, 3))
	second := writeFile(t, dir, "two.png", pngBytes(t, 3, 3))
	openAttachmentBatch(e.ctl(), chatA.ID, []stagedItem{
		imageItem(first, false), imageItem(second, false),
	})
	b := attachmentBatchOf(e.h).cur
	if b == nil || len(b.files) != 2 || b.count.Text() != "2" {
		t.Fatal("batch preview missing files")
	}
	if b.send != e.v.input.send {
		t.Fatal("batch did not reuse the chat send button")
	}
	b.input.setText("first caption")
	b.selectFile(1)
	b.input.setText("second caption")
	b.selectFile(0)
	if b.input.displayText() != "first caption" {
		t.Fatal("caption did not follow its file")
	}
	if !b.key(gdk.KEY_Return, 0) {
		t.Fatal("Enter did not send attachments")
	}
	pumpUntil(t, "batch send", func() bool { return len(e.b.all()) == 2 && b.closed && len(e.v.ctl.uploads) == 0 })
	sends := e.b.all()
	if sends[0].att.Path != first || sends[0].att.Caption != "first caption" ||
		sends[1].att.Path != second || sends[1].att.Caption != "second caption" {
		t.Fatalf("sends %+v", sends)
	}
	b.closedByHost()
}

// Exercise the app's paste signal and upload path together. A standalone
// ChatView normally uses the single-file card instead of the batch editor.
func TestAttachmentBatchPasteInApp(t *testing.T) {
	withCacheDir(t)
	runUISteps(t, m4Fake(t, 20*time.Millisecond), Options{SelectChat: fake.GroupChatID}, steps(
		stepLoaded,
		uiStep{"paste into draft", func(u *ui) bool {
			k := u.chatView.input
			if k.chat.ID != fake.GroupChatID || !u.chatView.Loaded() || !k.members.loaded {
				return false
			}
			k.buf.InsertAtCursor("Look here ")
			tex := memTexture(16, 12, [4]byte{20, 90, 150, 255})
			k.view.Clipboard().SetContent(gdk.NewContentProviderForValue(textureValue(tex)))
			k.view.Emit("paste-clipboard")
			return true
		}},
		uiStep{"type in caption", func(u *ui) bool {
			k := u.chatView.input
			if k.batch == nil || !k.view.IsFocus() {
				return false
			}
			if !k.batch.files[0].item.Temp || k.displayText() != "Look here " {
				failf("pasted picture caption %q", k.displayText())
			}
			k.buf.InsertAtCursor("@me")
			return true
		}},
		uiStep{"mention and send", func(u *ui) bool {
			k := u.chatView.input
			if !k.popup.visible() {
				return false
			}
			if !u.handleTab(gdk.KEY_Tab, 0, 0) || k.displayText() != "Look here @Meera Aunty " {
				failf("mention in caption %q", k.displayText())
				return true
			}
			if !u.handleTab(gdk.KEY_Tab, 0, 0) || !k.view.IsFocus() || k.displayText() != "Look here @Meera Aunty " {
				failf("Tab left or edited the caption")
			}
			k.batch.send.Emit("clicked")
			return true
		}},
		uiStep{"sent photo", func(u *ui) bool {
			v := u.chatView
			if v.input.batch != nil || len(v.ctl.uploads) != 0 || len(v.ctl.msgs) == 0 {
				return false
			}
			last := v.ctl.msgs[len(v.ctl.msgs)-1]
			if !last.FromMe || last.Kind != model.KindImage {
				return false
			}
			if len(last.Entities) != 1 || v.input.text() != "" {
				failf("sent caption %q entities %v, draft %q", last.Text, last.Entities, v.input.text())
			}
			return true
		}},
	)...)
}

func TestAttachmentBatchDraftMentions(t *testing.T) {
	e := newAttachEnv(t, true)
	group := model.Chat{ID: "123@g.us", Kind: model.ChatGroup}
	e.v.Open(group)
	pumpUntil(t, "loaded", e.v.Loaded)
	k := e.v.input
	k.members.show(k, []view.Member{
		{JID: "123@s.whatsapp.net", Name: "Sam"},
		{JID: "456@lid", Name: "Sam"},
	})
	k.setText("Hi @123\n")
	img := imageItem(writeFile(t, t.TempDir(), "one.png", pngBytes(t, 8, 8)), false)
	openAttachmentBatch(e.ctl(), group.ID, []stagedItem{img, img})
	b := attachmentBatchOf(e.h).cur
	if !b.caption.Visible() || k.displayText() != "Hi @Sam\n" {
		t.Fatalf("draft in caption: %q", k.displayText())
	}
	pumpUntil(t, "caption focus", k.view.IsFocus)
	k.buf.InsertAtCursor("@sa")
	pumpUntil(t, "caption suggestions", k.popup.visible)
	if !b.key(gdk.KEY_Escape, 0) || b.asking || b.closed {
		t.Fatal("Escape must dismiss the picker first")
	}
	k.buf.InsertAtCursor(" @sa")
	pumpUntil(t, "second query", k.popup.visible)
	if !b.key(gdk.KEY_Down, 0) || !b.key(gdk.KEY_Return, 0) || b.closed {
		t.Fatal("Enter must pick the member before sending")
	}
	const want = "Hi @123\n@sa @456 "
	if k.text() != want || k.displayText() != "Hi @Sam\n@sa @Sam " {
		t.Fatalf("caption %q, markup %q", k.displayText(), k.text())
	}
	b.selectFile(1)
	if k.displayText() != "" {
		t.Fatal("draft duplicated on second attachment")
	}
	k.setText("another")
	b.selectFile(0)
	if k.text() != want || k.displayText() != "Hi @Sam\n@sa @Sam " {
		t.Fatal("swapping files lost a mention")
	}
	if b.key(gdk.KEY_Return, gdk.ShiftMask) || b.closed {
		t.Fatal("Shift+Enter should insert a newline")
	}
	b.key(gdk.KEY_Return, 0)
	if !b.closed || k.text() != "" || k.batch != nil || k.placeholder.Text() != "Type a message" {
		t.Fatal("sent caption leaked back into chat")
	}
	pumpUntil(t, "uploads", func() bool { return len(e.b.all()) == 2 && len(e.v.ctl.uploads) == 0 })
	sends := e.b.all()
	if sends[0].att.Caption != want || sends[1].att.Caption != "another" {
		t.Fatalf("uploaded captions %q and %q", sends[0].att.Caption, sends[1].att.Caption)
	}
}

func TestAttachmentBatchDiscardDraft(t *testing.T) {
	e := newAttachEnv(t, true)
	e.v.Open(chatA)
	k := e.v.input
	k.setText("original draft")
	img := imageItem(writeFile(t, t.TempDir(), "one.png", pngBytes(t, 8, 8)), false)
	openAttachmentBatch(e.ctl(), chatA.ID, []stagedItem{img})
	b := k.batch
	k.setText("caption edit")
	b.removeAt(0)
	if !b.closed || k.text() != "original draft" {
		t.Fatal("removing the last file lost the draft")
	}
	openAttachmentBatch(e.ctl(), chatA.ID, []stagedItem{img})
	b = k.batch
	k.setText("private caption")
	e.v.Open(chatB)
	if !b.closed || k.text() != "" {
		t.Fatal("attachment escaped into a different chat")
	}
	e.v.Open(chatA)
	if k.text() != "original draft" {
		t.Fatalf("draft after switching: %q", k.text())
	}
}

func TestAttachmentBatchPasteAddsFiles(t *testing.T) {
	e := newAttachEnv(t, true)
	e.v.Open(chatA)
	dir := t.TempDir()
	first := writeFile(t, dir, "first.png", pngBytes(t, 2, 2))
	doc := writeFile(t, dir, "notes.pdf", []byte("%PDF-1.4\n"))
	openAttachmentBatch(e.ctl(), chatA.ID, []stagedItem{imageItem(first, false)})
	b := attachmentBatchOf(e.h).cur
	clip := b.root.Clipboard()
	clip.SetContent(gdk.NewContentProviderForValue(textureValue(memTexture(2, 2, [4]byte{255, 0, 0, 255}))))
	if !attachPaste(e.h, clip) {
		t.Fatal("image paste ignored")
	}
	pumpUntil(t, "pasted image added", func() bool { return len(b.files) == 2 })
	if !b.files[1].item.Temp {
		t.Fatal("pasted image missing from batch")
	}
	clip.SetContent(gdk.NewContentProviderForBytes("text/uri-list", glibv2.NewBytes([]byte(gio.NewFileForPath(doc).URI()+"\r\n"))))
	if !attachPaste(e.h, clip) {
		t.Fatal("file paste ignored")
	}
	pumpUntil(t, "pasted file added", func() bool { return len(b.files) == 3 })
	if b.files[2].item.Att.Path != doc {
		t.Fatal("pasted file missing from batch")
	}
	b.close()
}

// memTexture is a w×h texture of one premultiplied colour.
func memTexture(w, h int, px [4]byte) gdk.Texturer {
	pix := make([]byte, w*h*4)
	for i := 0; i < len(pix); i += 4 {
		copy(pix[i:], px[:])
	}
	return gdk.NewMemoryTexture(w, h, gdk.MemoryR8G8B8A8Premultiplied, glibv2.NewBytes(pix), uint(w*4))
}

// textureValue is a GValue of type GdkTexture holding tex.
func textureValue(tex gdk.Texturer) *coreglib.Value {
	v := coreglib.InitValue(gdk.GTypeTexture)
	v.SetObject(coreglib.BaseObject(tex))
	return v
}

// pasteUntil puts content on the (system-wide) clipboard and pastes until
// cond holds: another process on the same display may take the clipboard
// in between, so a few attempts are allowed (the composer text is cleared
// before each).
func pasteUntil(t *testing.T, e *attachEnv, what string, content func() *gdk.ContentProvider, cond func() bool) {
	t.Helper()
	view := e.v.input.view
	for i := 0; i < 5; i++ {
		e.v.input.setText("")
		view.Clipboard().SetContent(content())
		view.Emit("paste-clipboard")
		end := time.Now().Add(1500 * time.Millisecond)
		for time.Now().Before(end) && !cond() {
			pumpFor(10 * time.Millisecond)
		}
		if cond() {
			return
		}
	}
	t.Fatalf("paste never reached: %s", what)
}

func TestPasteImageWins(t *testing.T) {
	e := newAttachEnv(t, true)
	attachPasteStartup(e.h)
	e.v.Open(chatA)
	view := e.v.input.view
	clip := view.Clipboard()

	// Text and a picture: the picture is staged, the text not inserted.
	tex := memTexture(6, 4, [4]byte{0, 0, 255, 255})
	pasteUntil(t, e, "pasted image", func() *gdk.ContentProvider {
		return gdk.NewContentProviderUnion([]*gdk.ContentProvider{
			gdk.NewContentProviderForValue(coreglib.NewValue("pasted words")),
			gdk.NewContentProviderForValue(textureValue(tex)),
		})
	}, func() bool { it, ok := e.staged(); return ok && it.Temp })
	it, _ := e.staged()
	if !it.Temp || it.Att.Mime != "image/png" || it.Att.Kind != model.KindImage || !isOutboxFile(it.Att.Path) {
		t.Fatalf("staged %+v", it)
	}
	pumpFor(100 * time.Millisecond)
	if got := e.v.input.text(); got != "" {
		t.Fatalf("text inserted too: %q", got)
	}
	p := e.ctl().preview
	pumpUntil(t, "thumbnail", func() bool { return p.thumbOK })

	// Text only: a normal paste.
	e.ctl().Remove(chatA.ID)
	pumpUntil(t, "temp removed", func() bool { _, err := os.Stat(it.Att.Path); return os.IsNotExist(err) })
	pasteUntil(t, e, "text pasted", func() *gdk.ContentProvider {
		return gdk.NewContentProviderForValue(coreglib.NewValue("just text"))
	}, func() bool { return e.v.input.text() == "just text" })
	if _, ok := e.staged(); ok {
		t.Fatal("text paste staged something")
	}

	// Copied files are staged like a drop.
	dir := t.TempDir()
	doc := writeFile(t, dir, "notes.pdf", []byte("%PDF-1.4\nx"))
	uriList := func(uris string) *gdk.ContentProvider {
		return gdk.NewContentProviderForBytes("text/uri-list", glibv2.NewBytes([]byte(uris)))
	}
	pasteUntil(t, e, "pasted file", func() *gdk.ContentProvider {
		return uriList(gio.NewFileForPath(doc).URI() + "\r\n")
	}, func() bool { it, _ := e.staged(); return it.Att.Path == doc })
	if it, _ := e.staged(); it.Att.Kind != model.KindDocument || e.v.input.text() != "" {
		t.Fatalf("pasted file %+v text %q", it.Att, e.v.input.text())
	}
	// Links on a uri-list paste as text.
	pasteUntil(t, e, "link pasted", func() *gdk.ContentProvider {
		return gdk.NewContentProviderUnion([]*gdk.ContentProvider{
			uriList("https://example.com/a\r\n"),
			gdk.NewContentProviderForValue(coreglib.NewValue("https://example.com/a")),
		})
	}, func() bool { return e.v.input.text() == "https://example.com/a" })
	if it, _ := e.staged(); it.Att.Path != doc {
		t.Fatal("a link replaced the staged file")
	}
	fl := gdk.NewFileListFromArray([]gio.Filer{gio.NewFileForPath(doc), gio.NewFileForURI("https://example.com/a")})
	if got := gfilePaths(fileListFiles(fl)); !slices.Equal(got, []string{doc, ""}) {
		t.Fatalf("file list %v", got)
	}
	if fileListFiles(nil) != nil || len(gfilePaths([]*gio.File{nil})) != 1 {
		t.Fatal("nil file list")
	}

	// A too-large texture is refused before downloading.
	attachStageTexture(e.h, chatA.ID, memTexture(1, 1, [4]byte{}))
	pumpUntil(t, "tiny texture", func() bool { _, ok := e.staged(); return ok })
	attachStageTexture(e.h, chatA.ID, nil)
	if attachPaste(e.h, nil) || attachHasImage(nil) {
		t.Fatal("nil clipboard")
	}

	// No chat open: the paste is left alone.
	e.v.Open(chatB)
	e.v.Close()
	clip.SetContent(gdk.NewContentProviderForValue(textureValue(tex)))
	if attachPaste(e.h, clip) {
		t.Fatal("paste taken without a chat")
	}
}

func TestDropRules(t *testing.T) {
	e := newAttachEnv(t, true)
	dir := t.TempDir()
	img := writeFile(t, dir, "a.png", pngBytes(t, 2, 2))
	pdf := writeFile(t, dir, "b.pdf", []byte("%PDF-1.4\nx"))
	sub := filepath.Join(dir, "folder")
	os.Mkdir(sub, 0o755)

	// No chat open: nothing accepted.
	if attachDropAllowed(e.h) || attachDropFiles(e.h, gfiles(img)) || attachDropTexture(e.h, memTexture(1, 1, [4]byte{})) {
		t.Fatal("drop accepted without a chat")
	}
	e.v.Open(chatA)
	if !attachDropAllowed(e.h) {
		t.Fatal("drop refused")
	}
	// The highlight.
	setDropActive(e.h, true)
	if !e.h.ChatArea().HasCSSClass(dropActiveClass) {
		t.Fatal("no highlight")
	}
	setDropActive(e.h, false)
	if e.h.ChatArea().HasCSSClass(dropActiveClass) {
		t.Fatal("highlight stuck")
	}
	// One file.
	if !attachDropFiles(e.h, gfiles(pdf)) {
		t.Fatal("file refused")
	}
	pumpUntil(t, "pdf", func() bool { it, _ := e.staged(); return it.Att.Path == pdf })
	if it, _ := e.staged(); it.Att.Kind != model.KindDocument || it.Att.FileName != "b.pdf" {
		t.Fatalf("pdf %+v", it.Att)
	}
	// Several: all valid files open together, while the folder is reported.
	attachDropFiles(e.h, gfiles(sub, img, pdf))
	pumpUntil(t, "batch", func() bool { b := attachmentBatchOf(e.h).cur; return b != nil && len(b.files) == 3 })
	b := attachmentBatchOf(e.h).cur
	if b.files[0].item.Att.Path != pdf || b.files[1].item.Att.Path != img || b.files[2].item.Att.Path != pdf {
		t.Fatalf("batch files: %+v", b.files)
	}
	b.closedByHost() // this isolated ChatView has no full-page host
	// A folder alone.
	attachDropFiles(e.h, gfiles(sub))
	pumpUntil(t, "folder toast", func() bool { return len(e.toasts) == 2 })
	if !slices.Equal(e.toasts, []string{"Folders can't be sent", "Folders can't be sent"}) {
		t.Fatalf("toasts %v", e.toasts)
	}
	if attachDropFiles(e.h, nil) {
		t.Fatal("empty drop accepted")
	}
	// A picture.
	if !attachDropTexture(e.h, memTexture(3, 3, [4]byte{255, 0, 0, 255})) {
		t.Fatal("texture refused")
	}
	pumpUntil(t, "texture", func() bool { it, _ := e.staged(); return it.Temp })
	if !attachDropValue(e.h, textureValue(memTexture(2, 2, [4]byte{}))) {
		t.Fatal("texture value refused")
	}
	if !attachDropValue(e.h, coreglib.NewValue(memTexture(2, 2, [4]byte{}))) {
		t.Fatal("GObject-typed texture value refused")
	}
	if attachDropValue(e.h, nil) || attachDropValue(e.h, coreglib.NewValue("text")) {
		t.Fatal("odd values accepted")
	}
	// Startup adds the controllers to the chat area and the composer.
	attachDropStartup(e.h)
	attachDropStartup(&Host{})
	attachPasteStartup(&Host{c: e.c})
}

func TestChatSwitchDropsStaged(t *testing.T) {
	e := newAttachEnv(t, true)
	e.v.Open(chatA)
	attachStageTexture(e.h, chatA.ID, memTexture(2, 2, [4]byte{0, 0, 0, 255}))
	pumpUntil(t, "staged", func() bool { _, ok := e.staged(); return ok })
	it, _ := e.staged()
	e.v.Open(chatB)
	if _, ok := e.staged(); ok || e.ctl().preview.root.Visible() {
		t.Fatal("staged item followed the chat switch")
	}
	pumpUntil(t, "temp deleted", func() bool { _, err := os.Stat(it.Att.Path); return os.IsNotExist(err) })
	e.v.Open(chatA)
	if _, ok := e.staged(); ok {
		t.Fatal("staged item came back")
	}
	// Logout resets.
	attachStageTexture(e.h, chatA.ID, memTexture(2, 2, [4]byte{0, 0, 0, 255}))
	pumpUntil(t, "staged again", func() bool { _, ok := e.staged(); return ok })
	setDropActive(e.h, true)
	for _, eh := range extensions.events[model.EventLoggedOut] {
		eh.fn(e.h, model.Event{Type: model.EventLoggedOut})
	}
	if _, ok := e.staged(); ok || e.h.ChatArea().HasCSSClass(dropActiveClass) {
		t.Fatal("logout kept the attachment")
	}
}

func TestWebpStickerToggle(t *testing.T) {
	e := newAttachEnv(t, true)
	e.v.Open(chatA)
	attachDropFiles(e.h, gfiles(absTestdata(t, "still.webp")))
	pumpUntil(t, "webp", func() bool { _, ok := e.staged(); return ok })
	p := e.ctl().preview
	pumpUntil(t, "thumbnail", func() bool { return p.thumbOK })
	if !p.toggle.Visible() || p.toggle.Label() != "Send as sticker" {
		t.Fatalf("toggle %v %q", p.toggle.Visible(), p.toggle.Label())
	}
	p.toggle.Emit("clicked")
	if it, _ := e.staged(); it.Att.Kind != model.KindSticker || p.toggle.Label() != "Send as image" || p.icon.Visible() {
		t.Fatalf("sticker %+v %q", it.Att, p.toggle.Label())
	}
	p.toggle.Emit("clicked")
	if it, _ := e.staged(); it.Att.Kind != model.KindImage {
		t.Fatal("back to image")
	}
	// A PNG has no toggle; clicking a hidden toggle does nothing.
	attachDropFiles(e.h, gfiles(writeFile(t, t.TempDir(), "a.png", pngBytes(t, 2, 2))))
	pumpUntil(t, "png", func() bool { it, _ := e.staged(); return it.Att.Mime == "image/png" })
	if p.toggle.Visible() {
		t.Fatal("png toggle")
	}
	p.onToggle()
	if it, _ := e.staged(); it.Att.Kind != model.KindImage {
		t.Fatal("png toggled")
	}
	// An undecodable picture keeps the file row.
	bad := writeFile(t, t.TempDir(), "bad.png", append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 40)...))
	attachDropFiles(e.h, gfiles(bad))
	pumpUntil(t, "bad", func() bool { it, _ := e.staged(); return it.Att.Path == bad })
	pumpFor(200 * time.Millisecond)
	if p.thumbOK || !p.icon.Visible() || !p.remove.Visible() {
		t.Fatal("broken picture card")
	}
}

func TestSendClearsComposer(t *testing.T) {
	e := newAttachEnv(t, true, registerQuoteExtensions)
	e.v.Open(chatA)
	k := e.v.input
	attachDropFiles(e.h, gfiles(writeFile(t, t.TempDir(), "a.png", pngBytes(t, 2, 2))))
	pumpUntil(t, "staged", func() bool { _, ok := e.staged(); return ok })
	k.buf.SetText("Look at this")
	rb := replyBarOf(e.h)
	q := model.Quote{MessageID: "quoted", Text: "original"}
	rb.set(chatA.ID, q)
	e.b.recSender.gate = make(chan struct{})
	k.submit()
	if rb.active() || rb.root.Visible() {
		t.Fatal("reply still visible while uploading")
	}
	rb.set(chatA.ID, q)
	p := e.ctl().preview
	if !k.held || k.view.Editable() || k.send.Sensitive() {
		t.Fatal("composer not held while sending")
	}
	if !p.busy.Visible() || !p.spinner.Spinning() || p.remove.Visible() || p.thumbX.Visible() || !p.root.HasCSSClass("sending") {
		t.Fatal("card not in the sending state")
	}
	close(e.b.recSender.gate)
	pumpUntil(t, "sent", func() bool { return !k.held })
	if k.text() != "" || p.root.Visible() || p.spinner.Spinning() {
		t.Fatalf("composer %q card %v", k.text(), p.root.Visible())
	}
	if s := e.b.recSender.all(); len(s) != 1 || s[0].att.Caption != "Look at this" || s[0].chatID != chatA.ID || s[0].opts.QuotedID != q.MessageID {
		t.Fatalf("sent %+v", s)
	}
	if !rb.active() {
		t.Fatal("upload completion cleared a newer reply to the same message")
	}
	// Failure: the text and the attachment stay; "Send as document" when
	// the backend asks for it.
	attachDropFiles(e.h, gfiles(writeFile(t, t.TempDir(), "b.png", pngBytes(t, 2, 2))))
	pumpUntil(t, "staged", func() bool { _, ok := e.staged(); return ok })
	k.buf.SetText("again")
	e.b.recSender.gate = nil
	e.b.recSender.err = context.DeadlineExceeded
	k.submit()
	pumpUntil(t, "failed", func() bool { return !k.held })
	if _, ok := e.staged(); !ok || k.text() != "again" || !k.send.Sensitive() || p.asDoc.Visible() || rb.active() {
		t.Fatal("failure should retain the attachment and text only")
	}
	e.b.recSender.err = &suggestErr{}
	k.submit()
	pumpUntil(t, "suggestion", func() bool { return !k.held && p.asDoc.Visible() })
	p.asDoc.Emit("clicked")
	if it, _ := e.staged(); it.Att.Kind != model.KindDocument || p.asDoc.Visible() {
		t.Fatal("send as document")
	}

	// A sticker has no caption: the text follows as its own message.
	e.b.recSender.err = nil
	e.b.stubBackend.send = func(chatID, text string) (model.Message, error) {
		return model.Message{ID: "t1", ChatID: chatID, FromMe: true, Text: text, At: time.Now()}, nil
	}
	attachDropFiles(e.h, gfiles(absTestdata(t, "still.webp")))
	pumpUntil(t, "webp", func() bool { it, _ := e.staged(); return it.Att.Mime == "image/webp" })
	p.toggle.Emit("clicked")
	k.buf.SetText("after the sticker")
	k.submit()
	pumpUntil(t, "sticker and text", func() bool { return !k.held && k.text() == "" })
	s := e.b.recSender.all()
	if last := s[len(s)-1]; last.att.Kind != model.KindSticker || last.att.Caption != "" {
		t.Fatalf("sticker %+v", last.att)
	}
	e.b.stubBackend.mu.Lock()
	texts := slices.Clone(e.b.stubBackend.sends)
	e.b.stubBackend.mu.Unlock()
	if !slices.Equal(texts, []string{"after the sticker"}) {
		t.Fatalf("texts %v", texts)
	}
	// Switched away meanwhile: the text stays a draft.
	attachDropFiles(e.h, gfiles(absTestdata(t, "still.webp")))
	pumpUntil(t, "webp again", func() bool { _, ok := e.staged(); return ok })
	p.toggle.Emit("clicked")
	k.buf.SetText("draft text")
	e.b.recSender.gate = make(chan struct{})
	k.submit()
	e.v.Open(chatB)
	close(e.b.recSender.gate)
	pumpUntil(t, "sticker sent", func() bool { return len(e.b.recSender.all()) == len(s)+1 })
	pumpFor(100 * time.Millisecond)
	e.v.Open(chatA)
	if k.text() != "draft text" {
		t.Fatalf("draft lost: %q", k.text())
	}
}

// suggestErr is the backend asking for a document.
type suggestErr struct{}

func (*suggestErr) Error() string { return "backend: invalid input: x (send it as a document)" }
func (*suggestErr) Is(err error) bool {
	return err == model.ErrInvalid
}

// gfiles are GFiles for paths ("" = a non-local file).
func gfiles(paths ...string) []*gio.File {
	files := make([]*gio.File, 0, len(paths))
	for _, p := range paths {
		if p == "" {
			files = append(files, gio.NewFileForURI("https://example.com/not-local"))
			continue
		}
		files = append(files, gio.NewFileForPath(p))
	}
	return files
}

func TestUploadBubbleProgressCancelAndQuote(t *testing.T) {
	e := newAttachEnv(t, true, registerQuoteExtensions, registerImagePart)
	e.v.Open(chatA)
	pumpUntil(t, "loaded", e.v.Loaded)
	gate := make(chan struct{})
	e.b.gate = gate
	first := writeFile(t, t.TempDir(), "one.png", pngBytes(t, 32, 32))
	rb := replyBarOf(e.h)
	rb.set(chatA.ID, model.Quote{MessageID: "quoted", Text: "original"})
	openAttachmentBatch(e.ctl(), chatA.ID, []stagedItem{imageItem(first, false), imageItem(first, false)})
	b := attachmentBatchOf(e.h).cur
	b.input.setText("first")
	b.sendAll()
	k := e.v.ctl
	if !b.closed || e.v.input.held || rb.active() || len(k.uploads) != 2 {
		t.Fatal("upload did not take ownership")
	}
	j := k.uploads[0]
	if j.msg.Status != model.StatusPending || j.msg.Text != "first" || j.msg.Quote == nil {
		t.Fatalf("bad pending row %+v", j.msg)
	}
	j.attempt.Progress(47)
	pumpUntil(t, "progress", func() bool { return j.progress == 47 && len(j.bound) == 1 })
	var overlay *mediaOverlay
	for overlay = range j.bound {
		if overlay.root.Visible() {
			t.Fatal("a ring at once")
		}
	}
	pumpUntil(t, "visible ring", func() bool {
		return overlay.progress == 47 && overlay.busy.Visible() && overlay.ring.Visible()
	})
	if !overlay.busy.Activate() {
		t.Fatal("cancel button inactive")
	}
	pumpUntil(t, "cancel and advance", func() bool { return len(k.uploads) == 1 && len(e.b.all()) == 2 })
	if k.uploads[0] == j || len(k.msgs) != 0 {
		t.Fatal("cancel left a stored row")
	}
	for _, s := range e.b.all() {
		if s.opts.QuotedID != "quoted" {
			t.Fatal("lost quote")
		}
	}
	close(gate)
	pumpUntil(t, "finished", func() bool { return len(k.uploads) == 0 })
}

func TestUploadBubbleRetryAndHandoff(t *testing.T) {
	e := newAttachEnv(t, true)
	e.v.Open(chatA)
	pumpUntil(t, "loaded", e.v.Loaded)
	e.b.err = os.ErrInvalid
	it := imageItem(writeFile(t, t.TempDir(), "failed.png", pngBytes(t, 12, 12)), false)
	k := e.v.ctl
	k.queueUploads(e.ctl(), []batchFile{{item: it}}, model.SendOptions{})
	j := k.uploads[0]
	pumpUntil(t, "retryable", func() bool { return j.msg.Status == model.StatusFailed })
	gate := make(chan struct{})
	e.b.recSender.mu.Lock()
	e.b.gate = gate
	e.b.err = nil
	e.b.recSender.mu.Unlock()
	j.retry()
	j.retry()
	a := j.attempt
	if !a.BeginSend("real-id") {
		t.Fatal("handoff rejected")
	}
	pumpUntil(t, "delivery handoff", func() bool { return j.remoteID == "real-id" })
	j.stop()
	if len(k.uploads) != 1 {
		t.Fatal("cancel after send")
	}
	m := model.Message{ID: "real-id", ChatID: chatA.ID, FromMe: true, Status: model.StatusPending}
	k.apply(model.Event{Type: model.EventNewMessage, ChatID: chatA.ID, Message: &m})
	if len(k.withUploads()) != 1 {
		t.Fatal("pending echo duplicated")
	}
	close(gate)
	pumpUntil(t, "ack", func() bool { return len(k.uploads) == 0 })
	if len(e.b.all()) != 2 {
		t.Fatal("duplicate retry")
	}
}
