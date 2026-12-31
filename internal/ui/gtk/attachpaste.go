package gtkui

import (
	"context"
	"log"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// Pasting into the composer (React ChatDetail.tsx onPaste): an image on
// the clipboard wins over its text and is staged as a PNG written to the
// outbox off the main thread; copied files are staged like a drop. Plain
// text pastes as usual. Outbox files older than a day are purged at
// startup.

// outboxMaxAge is how long a temp outbox file may outlive its send.
const outboxMaxAge = 24 * time.Hour

// attachPasteStartup purges the outbox and hooks the composer's paste.
func attachPasteStartup(h *Host) {
	go func() {
		dir, err := outboxPath()
		if err == nil {
			err = purgeOutbox(dir, outboxMaxAge, time.Now())
		}
		if err != nil {
			log.Printf("attach: purge outbox: %v", err)
		}
	}()
	v := h.ComposerView()
	if v == nil {
		return
	}
	if win := h.Window(); win != nil {
		keys := gtk.NewEventControllerKey()
		keys.SetPropagationPhase(gtk.PhaseCapture)
		keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
			if !attachPasteShortcut(keyval, state) || h.chatCovered() {
				return false
			}
			return attachPaste(h, win.Clipboard())
		})
		win.AddController(keys)
	}
	v.ConnectPasteClipboard(func() {
		if attachPaste(h, attachClipboardOf(v)) {
			v.StopEmission("paste-clipboard")
		}
	})
}

func attachPasteShortcut(keyval uint, state gdk.ModifierType) bool {
	return ((keyval == gdk.KEY_v || keyval == gdk.KEY_V) && state&gdk.ControlMask != 0 && state&gdk.ShiftMask == 0) ||
		(keyval == gdk.KEY_Insert && state&gdk.ShiftMask != 0)
}

// attachClipboardOf is the clipboard a paste reads (a seam for tests).
var attachClipboardOf = func(v *gtk.TextView) *gdk.Clipboard { return v.Clipboard() }

// attachPasteImageMimes are the image formats that make a paste an image.
var attachPasteImageMimes = []string{"image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/tiff"}

// attachPaste stages the clipboard's picture (or copied files) in the
// open chat; true means it took the paste (the text is not inserted).
func attachPaste(h *Host, clip *gdk.Clipboard) bool {
	c := attachCtlOf(h)
	if c == nil || clip == nil {
		return false
	}
	chatID := c.Open()
	if !c.CanStage(chatID) {
		return false
	}
	formats := clip.Formats()
	switch {
	case attachHasImage(formats):
		clip.ReadTextureAsync(context.Background(), func(res gio.AsyncResulter) {
			tex, err := clip.ReadTextureFinish(res)
			if err != nil || tex == nil {
				log.Printf("attach: paste image: %v", err)
				h.Toast(i18n.T("The pasted picture can't be read"))
				return
			}
			attachStageTexture(h, chatID, tex)
		})
		return true
	case formats.ContainGType(gdk.GTypeFileList) || formats.ContainMIMEType("text/uri-list"):
		clip.ReadValueAsync(context.Background(), gdk.GTypeFileList, int(coreglib.PriorityDefault), func(res gio.AsyncResulter) {
			var files []*gio.File
			if val, err := clip.ReadValueFinish(res); err == nil && val != nil {
				if fl, ok := val.GoValue().(*gdk.FileList); ok {
					files = fileListFiles(fl)
				}
			}
			pasteText := attachPrefetchText(h, clip) // links, not local files: paste them as text
			if len(files) == 0 {
				pasteText()
				return
			}
			c.stageResolvedOr(chatID, func() []string { return gfilePaths(files) }, false, pasteText)
		})
		return true
	}
	return false
}

// attachPrefetchText starts reading the clipboard's text now (while the
// paste's content is surely there) and returns insert, which puts the
// text into the composer once both the read finished and insert was
// called. Main thread only.
func attachPrefetchText(h *Host, clip *gdk.Clipboard) (insert func()) {
	var text string
	read, wanted := false, false
	put := func() {
		if read && wanted && text != "" {
			h.ComposerInsert(text)
			text = ""
		}
	}
	clip.ReadTextAsync(context.Background(), func(res gio.AsyncResulter) {
		if t, err := clip.ReadTextFinish(res); err == nil {
			text = t
		}
		read = true
		put()
	})
	return func() { wanted = true; put() }
}

// attachHasImage reports whether formats offer a picture.
func attachHasImage(formats *gdk.ContentFormats) bool {
	if formats == nil {
		return false
	}
	if formats.ContainGType(gdk.GTypeTexture) {
		return true
	}
	for _, m := range attachPasteImageMimes {
		if formats.ContainMIMEType(m) {
			return true
		}
	}
	return false
}

// fileListFiles are fl's files (no I/O; their paths are resolved off the
// main thread with gfilePaths, as GVfs files may block).
func fileListFiles(fl *gdk.FileList) []*gio.File {
	if fl == nil {
		return nil
	}
	return fl.Files()
}

// maxGLPastePixels caps non-memory textures (e.g. GL/DMABuf) whose download
// may need to run on the main/render thread.
const maxGLPastePixels = 4096 * 4096

// isMemoryTexture reports whether tex is backed by CPU memory and safe to
// download on a worker goroutine without a GL context.
func isMemoryTexture(tex gdk.Texturer) bool {
	if _, ok := tex.(*gdk.MemoryTexture); ok {
		return true
	}
	return gdk.BaseTexture(tex).Type().Name() == "GdkMemoryTexture"
}

// attachStageTexture downloads tex's pixels (refusing > maxPastePixels, or
// > maxGLPastePixels for non-memory textures) and stages them as a PNG in
// chatID. Memory textures are downloaded off the main thread; non-memory
// textures (such as GL textures) stay on the main thread for render-thread
// safety.
func attachStageTexture(h *Host, chatID string, tex gdk.Texturer) {
	c := attachCtlOf(h)
	if c == nil || tex == nil || !c.CanStage(chatID) {
		return
	}
	t := gdk.BaseTexture(tex)
	w, ht := t.Width(), t.Height()
	pixels := int64(w) * int64(ht)
	if w <= 0 || ht <= 0 || pixels > maxPastePixels {
		h.Toast(attachErrorText(errAttachTooLarge))
		return
	}
	mem := isMemoryTexture(tex)
	if !mem && pixels > maxGLPastePixels {
		h.Toast(attachErrorText(errAttachTooLarge))
		return
	}
	dl := gdk.NewTextureDownloader(tex)
	dl.SetFormat(gdk.MemoryR8G8B8A8Premultiplied)
	// A controller built without post/run (tests, bare Host) has no
	// main-thread poster or worker starter: stay on the calling thread
	// instead of dereferencing a nil func.
	if mem && c.deps.post != nil && c.deps.run != nil {
		post, run := c.deps.post, c.deps.run
		keep := tex // keep the C texture alive until the worker downloads it
		run(func() {
			_ = keep
			stride, bytes := dl.DownloadBytes()
			if bytes == nil {
				post(func() { h.Toast(i18n.T("The pasted picture can't be read")) })
				return
			}
			pix := bytes.Data()
			post(func() { c.StagePixels(chatID, w, ht, int(stride), pix) })
		})
		return
	}
	stride, bytes := dl.DownloadBytes()
	if bytes == nil {
		h.Toast(i18n.T("The pasted picture can't be read"))
		return
	}
	c.StagePixels(chatID, w, ht, int(stride), bytes.Data())
}
