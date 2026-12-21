package gtkui

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/diamondburned/gotk4/pkg/gio/v2"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The attachment controller (M4 Task 7): one per composer, main thread
// only. It owns every chat's staged attachment (attachState), stages
// files (sniffed off the main thread), sends the open chat's attachment
// with the composer text as caption through the composer's send
// interceptor (R-M4-5), and tells the preview card and the Send button
// when something changed.

// attachDeps are the controller's side effects (replaced in tests).
type attachDeps struct {
	service  func() model.MediaService // nil result: the backend sends no media
	ctx      func() context.Context
	post     func(func()) // run on the main thread
	toast    func(string)
	refresh  func()                                     // Host.RefreshSendState
	remove   func(path string)                          // delete a temp file
	sendText func(chatID, text string, done func(bool)) // the text after a caption-less attachment
	run      func(func())                               // start a worker (go f())
}

// attachCtl is one composer's attachment controller.
type attachCtl struct {
	h          *Host
	deps       attachDeps
	open       string                  // the composer's chat ("" = none)
	states     map[string]*attachState // chats with a staged or sending item
	suggestDoc map[string]bool         // the last send failed with "send it as a document"
	gen        int                     // bumped by Reset (logout)
	onChange   func()                  // the preview card's render (nil = none)
	preview    *attachPreview          // the card (nil without GTK)
}

// hostAttachDeps are the real dependencies for h.
func hostAttachDeps(h *Host) attachDeps {
	return attachDeps{
		service: func() model.MediaService {
			s, _ := h.Backend().(model.MediaService)
			return s
		},
		ctx: func() context.Context {
			if c := h.Context(); c != nil && c.Ctx != nil {
				return c.Ctx
			}
			return context.Background()
		},
		post:     hostPost(h),
		toast:    h.Toast,
		refresh:  h.RefreshSendState,
		remove:   removeOutboxFile,
		sendText: func(chatID, text string, done func(bool)) { hostSendText(h, chatID, text, done) },
		run:      func(f func()) { go f() },
	}
}

// removeOutboxFile deletes a temp outbox file off the main thread
// (nothing outside the outbox is ever deleted).
func removeOutboxFile(p string) {
	if !isOutboxFile(p) { // the outbox path is an environment lookup, no I/O
		return
	}
	go func() {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("attach: remove %s: %v", p, err)
		}
	}()
}

// hostSendText sends text to chatID through the chat view's default
// path (only while chatID is open; otherwise the text stays a draft).
func hostSendText(h *Host, chatID, text string, done func(bool)) {
	if h == nil || h.chat == nil || h.chat.ctl.chatID() != chatID {
		done(false)
		return
	}
	if !h.chat.ctl.sendWith(text, model.SendOptions{}, done) {
		done(false)
	}
}

// newAttachCtl makes a controller and tracks it for the send enabler.
func newAttachCtl(h *Host, deps attachDeps) *attachCtl {
	c := &attachCtl{h: h, deps: deps, states: map[string]*attachState{}, suggestDoc: map[string]bool{}}
	trackAttachCtl(c)
	return c
}

// attachCtls are the live controllers (weak: a dropped composer's
// controller goes away with it). The send enabler has no Host.
var attachCtls struct {
	mu   sync.Mutex
	list []weak.Pointer[attachCtl]
}

func trackAttachCtl(c *attachCtl) {
	attachCtls.mu.Lock()
	defer attachCtls.mu.Unlock()
	live := attachCtls.list[:0]
	for _, w := range attachCtls.list {
		if w.Value() != nil {
			live = append(live, w)
		}
	}
	attachCtls.list = append(live, weak.Make(c))
}

// eachAttachCtl calls f for every live controller until f returns true.
func eachAttachCtl(f func(c *attachCtl) bool) {
	attachCtls.mu.Lock()
	list := append([]weak.Pointer[attachCtl](nil), attachCtls.list...)
	attachCtls.mu.Unlock()
	for _, w := range list {
		if c := w.Value(); c != nil && f(c) {
			return
		}
	}
}

// attachCtlOf is h's controller (nil when h has no composer preview).
func attachCtlOf(h *Host) *attachCtl {
	var found *attachCtl
	if h == nil {
		return nil
	}
	eachAttachCtl(func(c *attachCtl) bool {
		if c.h == h {
			found = c
		}
		return found != nil
	})
	return found
}

// attachPendingAny is the send enabler: a composer showing chatID has a
// staged attachment.
func attachPendingAny(chatID string) bool {
	pending := false
	eachAttachCtl(func(c *attachCtl) bool {
		pending = c.open == chatID && c.PendingSend(chatID)
		return pending
	})
	return pending
}

// attachIntercept is the send interceptor.
func attachIntercept(h *Host, req SendRequest, done func(sent bool)) bool {
	c := attachCtlOf(h)
	if c == nil {
		return false
	}
	return c.InterceptSend(req.ChatID, req.Text, req.Opts, done)
}

// service is the backend's MediaService (nil = none).
func (c *attachCtl) service() model.MediaService {
	if c.deps.service == nil {
		return nil
	}
	return c.deps.service()
}

// changed re-renders the card and re-evaluates Send.
func (c *attachCtl) changed() {
	if c.onChange != nil {
		c.onChange()
	}
	if c.deps.refresh != nil {
		c.deps.refresh()
	}
}

func (c *attachCtl) drop(p string) {
	if p != "" && c.deps.remove != nil {
		c.deps.remove(p)
	}
}

// SetChat follows the composer: leaving a chat drops its staged (not
// sending) attachment.
func (c *attachCtl) SetChat(chatID string) {
	if chatID == c.open {
		return
	}
	if c.h != nil && c.h.u != nil {
		if b := attachmentBatchOf(c.h).cur; b != nil && b.chatID == c.open {
			b.close()
		}
	}
	if st := c.states[c.open]; st != nil && !st.Sending() {
		c.drop(st.Remove())
		delete(c.states, c.open)
		delete(c.suggestDoc, c.open)
	}
	c.open = chatID
	if c.onChange != nil {
		c.onChange()
	}
}

// Open is the composer's chat.
func (c *attachCtl) Open() string { return c.open }

// CanStage reports whether chatID accepts a new attachment now (never a
// channel: the backend refuses channel media, and the attach menu hides).
func (c *attachCtl) CanStage(chatID string) bool {
	if !c.accepts(chatID) {
		return false
	}
	st := c.states[chatID]
	return st == nil || !st.Sending()
}

// accepts: chatID is the open chat, not a channel, and media can be sent.
func (c *attachCtl) accepts(chatID string) bool {
	return chatID != "" && chatID == c.open && chatKindOf(chatID) != model.ChatNewsletter && c.service() != nil
}

// Stage stages it in chatID (the open chat). A temp file that is not
// staged (chat switched, channel, sending, no media service) is deleted.
func (c *attachCtl) Stage(chatID string, it stagedItem) bool {
	if !c.accepts(chatID) {
		c.drop(tempOf(it))
		return false
	}
	if c.h != nil {
		if b := attachmentBatchOf(c.h).cur; b != nil && !b.closed && b.chatID == chatID {
			b.files = append(b.files, batchFile{item: it})
			b.selected = len(b.files) - 1
			b.render()
			return true
		}
		if c.h.u != nil {
			openAttachmentBatch(c, chatID, []stagedItem{it})
			return true
		}
	}
	st := c.states[chatID]
	if st == nil {
		st = &attachState{}
		c.states[chatID] = st
	}
	drop, ok := st.Stage(it)
	c.drop(drop)
	if !ok {
		c.deps.toast(i18n.T("Wait until the attachment is sent"))
		return false
	}
	delete(c.suggestDoc, chatID)
	c.changed()
	return true
}

// Remove drops chatID's staged attachment (the card's ✕).
func (c *attachCtl) Remove(chatID string) {
	st := c.states[chatID]
	if st == nil || st.Sending() {
		return
	}
	c.drop(st.Remove())
	delete(c.states, chatID)
	delete(c.suggestDoc, chatID)
	c.changed()
}

// SetKind switches the staged item's kind (sticker toggle, "Send as
// document").
func (c *attachCtl) SetKind(chatID string, k model.MessageKind) {
	if st := c.states[chatID]; st != nil && st.SetKind(k) {
		delete(c.suggestDoc, chatID)
		c.changed()
	}
}

// Staged is chatID's item, whether it is being sent, and whether the
// last send asked for a document.
func (c *attachCtl) Staged(chatID string) (it stagedItem, sending, suggestDoc, ok bool) {
	st := c.states[chatID]
	if st == nil {
		return stagedItem{}, false, false, false
	}
	it, ok = st.Staged()
	return it, st.Sending(), c.suggestDoc[chatID], ok
}

// PendingSend reports whether Send is enabled by a staged attachment
// (even with an empty text).
func (c *attachCtl) PendingSend(chatID string) bool {
	st := c.states[chatID]
	if st == nil || st.Sending() || c.service() == nil {
		return false
	}
	_, ok := st.Staged()
	return ok
}

// captionless kinds drop the caption (the backend ignores it); the text
// follows as its own message instead of being lost.
func captionless(k model.MessageKind) bool { return k == model.KindAudio || k == model.KindSticker }

// maxCaptionBytes is the backend's caption limit (maxTextBytes).
const maxCaptionBytes = 65536

// captionTooLong reports whether markup, sent as k's caption, exceeds the
// backend's limit (blank captions are dropped, caption-less kinds send
// the text as its own message).
func captionTooLong(k model.MessageKind, markup string) bool {
	return !captionless(k) && len(markup) > maxCaptionBytes && strings.TrimSpace(markup) != ""
}

// InterceptSend sends chatID's staged attachment with markup as caption
// and opts (a reply's quote): BeginSend → SendMedia off the main thread →
// Finish and done on the main thread. A failure toasts and keeps the item
// staged (done(false) keeps the text). Not handled without a staged item
// or a MediaService.
func (c *attachCtl) InterceptSend(chatID, markup string, opts model.SendOptions, done func(ok bool)) bool {
	st := c.states[chatID]
	svc := c.service()
	if st == nil || svc == nil || chatID == "" {
		return false
	}
	if it, ok := st.Staged(); ok && !st.Sending() && captionTooLong(it.Att.Kind, markup) {
		c.deps.toast(i18n.T("The caption is too long"))
		done(false) // the text and the attachment stay
		return true
	}
	att, ok := st.BeginSend(markup)
	if !ok {
		return false
	}
	if opts.QuotedID != "" {
		c.h.MarkSent(chatID)
	}
	follow := ""
	if captionless(att.Kind) {
		if strings.TrimSpace(markup) != "" {
			follow = markup
		}
		att.Caption = ""
	}
	gen := c.gen
	ctx := c.deps.ctx()
	c.changed()
	c.deps.run(func() {
		m, err := svc.SendMedia(ctx, chatID, att, opts)
		c.deps.post(func() { c.sendDone(gen, chatID, st, ctx, m, err, follow, done) })
	})
	return true
}

// sendDone ends a send on the main thread.
func (c *attachCtl) sendDone(gen int, chatID string, st *attachState, ctx context.Context, m model.Message, err error, follow string, done func(bool)) {
	if gen != c.gen || c.states[chatID] != st {
		// Logged out meanwhile: nothing of it is shown any more. Reset
		// kept the uploaded temp file until now (the upload read it).
		c.drop(st.Finish(true))
		done(false)
		return
	}
	ok := err == nil || m.ID != "" // stored as failed counts as sent (M2)
	if err != nil {
		log.Printf("attach %s: send: %v", chatID, err)
		if ctx.Err() == nil {
			c.deps.toast(sendMediaErrorText(err))
		}
		if !ok && suggestsDocument(err) {
			c.suggestDoc[chatID] = true
		}
	}
	c.drop(st.Finish(ok))
	if _, staged := st.Staged(); !staged {
		delete(c.states, chatID)
		delete(c.suggestDoc, chatID)
	}
	c.changed()
	switch {
	case !ok:
		done(false)
	case follow != "":
		c.deps.sendText(chatID, follow, done)
	default:
		done(true)
	}
}

// suggestsDocument reports whether the backend refused the file as
// media and suggested a document (T3's ErrInvalid wording).
func suggestsDocument(err error) bool {
	return errors.Is(err, model.ErrInvalid) && strings.Contains(err.Error(), "send it as a document")
}

// sendMediaErrorText is the toast for a failed attachment send.
func sendMediaErrorText(err error) string {
	switch {
	case errors.Is(err, model.ErrOffline):
		return i18n.T("You're offline")
	case errors.Is(err, model.ErrInvalid) && strings.Contains(err.Error(), "caption too long"):
		return i18n.T("The caption is too long")
	case suggestsDocument(err):
		return i18n.T("This file can't be sent as media. Send it as a document.")
	case errors.Is(err, model.ErrUnsupported):
		return i18n.T("Media can't be sent to this chat")
	case errors.Is(err, model.ErrInvalid):
		return i18n.T("This file can't be sent")
	default:
		return i18n.T("Message not sent")
	}
}

// Reset drops everything (logout): staged items and their temp files;
// sends in flight end with done(false) and their temp file is deleted
// only then (sendDone), never while the upload may still read it.
func (c *attachCtl) Reset() {
	c.gen++
	if c.h != nil && c.h.chat != nil {
		c.h.chat.ctl.clearUploads()
	}
	if c.h != nil {
		if b := attachmentBatchOf(c.h).cur; b != nil {
			b.close()
		}
	}
	for id, st := range c.states {
		c.drop(st.Remove()) // "" while sending
		delete(c.states, id)
	}
	clear(c.suggestDoc)
	c.changed()
}

// StagePaths sniffs paths off the main thread and stages valid files in
// chatID: as documents when asDocument, else by MIME. Multiple files
// open the batch editor.
func (c *attachCtl) StagePaths(chatID string, paths []string, asDocument bool) {
	c.stageResolvedOr(chatID, func() []string { return paths }, asDocument, nil)
}

// StageResolved is StagePaths with the paths computed by resolve in the
// worker: GFile.Path of a GVfs file (sftp, smb, mtp) can block on D-Bus,
// so it never runs on the main thread. "" paths are non-local files.
func (c *attachCtl) StageResolved(chatID string, resolve func() []string, asDocument bool) {
	c.stageResolvedOr(chatID, resolve, asDocument, nil)
}

// StageResolvedBatch opens the full attachment editor even for one picked
// file, so more files can be added with the + tile before sending.
func (c *attachCtl) StageResolvedBatch(chatID string, resolve func() []string, asDocument bool) {
	c.stageResolvedWithMode(chatID, resolve, asDocument, nil, true)
}

// gfilePaths resolves files' local paths ("" for a non-local file). It
// may block (GVfs): worker goroutines only. GFile is thread-safe.
func gfilePaths(files []*gio.File) []string {
	paths := make([]string, 0, len(files))
	for _, f := range files {
		p := ""
		if f != nil {
			p = f.Path()
		}
		paths = append(paths, p)
	}
	return paths
}

// stageResolvedOr is StageResolved; when no resolved path is local and
// noLocal is set, noLocal runs on the main thread instead of the error
// toast (a pasted list of links becomes text).
func (c *attachCtl) stageResolvedOr(chatID string, resolve func() []string, asDocument bool, noLocal func()) {
	c.stageResolvedWithMode(chatID, resolve, asDocument, noLocal, false)
}

func (c *attachCtl) stageResolvedWithMode(chatID string, resolve func() []string, asDocument bool, noLocal func(), forceBatch bool) {
	if resolve == nil {
		return
	}
	if !c.CanStage(chatID) {
		if c.accepts(chatID) {
			c.deps.toast(i18n.T("Wait until the attachment is sent"))
		}
		return
	}
	gen := c.gen
	c.deps.run(func() {
		paths := resolve()
		local := slices.ContainsFunc(paths, func(p string) bool { return p != "" })
		items := make([]stagedItem, 0, len(paths))
		var firstErr error
		for _, path := range paths {
			mime, size, err := sniffFile(path)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			it := fileItem(attachCandidate{Path: path, Mime: mime, Size: size}, asDocument)
			if !asDocument && mime == "image/gif" {
				// A GIF goes as a video flagged for GIF playback (the only
				// form WhatsApp animates); a failed conversion keeps it as
				// an image.
				if gifItem, err := c.gifAttachment(path); err == nil {
					it = gifItem
				} else {
					log.Printf("gif %s: %v", path, err)
				}
			}
			items = append(items, it)
		}
		c.deps.post(func() {
			if gen != c.gen {
				// The chat switched: drop the temp files made for it.
				for _, it := range items {
					if tmp := tempOf(it); tmp != "" {
						c.drop(tmp)
					}
				}
				return
			}
			if !local && noLocal != nil {
				noLocal()
				return
			}
			if len(items) == 0 {
				c.deps.toast(attachErrorText(firstErr))
				return
			}
			if firstErr != nil {
				c.deps.toast(attachErrorText(firstErr))
			}
			if c.h == nil || c.preview == nil {
				c.Stage(chatID, items[0]) // controller-only tests have no page host
				return
			}
			if len(items) == 1 && !forceBatch && c.h.u == nil && attachmentBatchOf(c.h).cur == nil {
				c.Stage(chatID, items[0])
				return
			}
			openAttachmentBatch(c, chatID, items)
		})
	})
}

// fileItem is the staged item for a sniffed file.
func fileItem(cand attachCandidate, asDocument bool) stagedItem {
	kind := classifyAttachment(cand.Mime)
	if asDocument {
		kind = model.KindDocument
	}
	name := attachDisplayName(cand.Path)
	att := model.Attachment{Kind: kind, Path: cand.Path, Mime: cand.Mime}
	if kind == model.KindDocument {
		att.FileName = name
	}
	return stagedItem{Att: att, Name: name, Size: cand.Size}
}

// gifConvertTimeout bounds one GIF to MP4 conversion.
const gifConvertTimeout = time.Minute

// gifAttachment stages a GIF as a video played back as a GIF (the backend
// sets gif_playback on it): WhatsApp only animates that form. The converted
// MP4 is an outbox temp file. Worker goroutine (FFmpeg).
func (c *attachCtl) gifAttachment(path string) (stagedItem, error) {
	dst, err := writeOutbox(nil, ".mp4")
	if err != nil {
		return stagedItem{}, err
	}
	parent := context.Background()
	if c.deps.ctx != nil {
		parent = c.deps.ctx()
	}
	ctx, cancel := context.WithTimeout(parent, gifConvertTimeout)
	defer cancel()
	if err := misc.GIFToMP4(ctx, path, dst); err != nil {
		os.Remove(dst)
		return stagedItem{}, err
	}
	fi, err := os.Stat(dst)
	if err != nil {
		os.Remove(dst)
		return stagedItem{}, err
	}
	name := strings.TrimSuffix(attachDisplayName(path), filepath.Ext(path)) + ".mp4"
	return stagedItem{
		Att:  model.Attachment{Kind: model.KindVideo, Path: dst, Mime: "video/mp4", GIF: true},
		Temp: true,
		Name: name,
		Size: fi.Size(),
	}, nil
}

// StagePixels encodes downloaded clipboard/drop pixels (R8G8B8A8
// premultiplied) as PNG into the outbox off the main thread and stages
// the image in chatID.
func (c *attachCtl) StagePixels(chatID string, w, h, stride int, pix []byte) {
	if !c.CanStage(chatID) {
		return
	}
	gen := c.gen
	c.deps.run(func() {
		data, err := encodeTexturePNG(w, h, stride, pix)
		var path string
		if err == nil {
			path, err = writeOutbox(data, ".png")
		}
		c.deps.post(func() {
			if err != nil {
				log.Printf("attach: pasted picture: %v", err)
				if gen == c.gen {
					c.deps.toast(attachErrorText(err))
				}
				return
			}
			it := stagedItem{
				Att:  model.Attachment{Kind: model.KindImage, Path: path, Mime: "image/png"},
				Temp: true, Name: i18n.T("Pasted image"), Size: int64(len(data)),
			}
			if gen != c.gen {
				c.drop(path)
				return
			}
			c.Stage(chatID, it)
		})
	})
}
