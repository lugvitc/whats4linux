package gtkui

import (
	"context"
	"log"
	"slices"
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
	v.ConnectPasteClipboard(func() {
		if attachPaste(h, attachClipboardOf(v)) {
			v.StopEmission("paste-clipboard")
		}
	})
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
			var paths []string
			if val, err := clip.ReadValueFinish(res); err == nil && val != nil {
				if fl, ok := val.GoValue().(*gdk.FileList); ok {
					paths = fileListPaths(fl)
				}
			}
			if !slices.ContainsFunc(paths, func(p string) bool { return p != "" }) {
				attachPasteText(h, clip) // links, not local files: paste them as text
				return
			}
			c.StagePaths(chatID, paths, false)
		})
		return true
	}
	return false
}

// attachPasteText inserts the clipboard's text (the paste the file-list
// check took over turned out to be plain links).
func attachPasteText(h *Host, clip *gdk.Clipboard) {
	clip.ReadTextAsync(context.Background(), func(res gio.AsyncResulter) {
		if text, err := clip.ReadTextFinish(res); err == nil && text != "" {
			h.ComposerInsert(text)
		}
	})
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

// fileListPaths are the local paths of fl ("" for a non-local file).
func fileListPaths(fl *gdk.FileList) []string {
	if fl == nil {
		return nil
	}
	files := fl.Files()
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Path())
	}
	return paths
}

// attachStageTexture downloads tex's pixels (refusing > 50 MP) and stages
// them as a PNG in chatID (encoding and writing off the main thread).
func attachStageTexture(h *Host, chatID string, tex gdk.Texturer) {
	c := attachCtlOf(h)
	if c == nil || tex == nil {
		return
	}
	t := gdk.BaseTexture(tex)
	w, ht := t.Width(), t.Height()
	if w <= 0 || ht <= 0 || int64(w)*int64(ht) > maxPastePixels {
		h.Toast(attachErrorText(errAttachTooLarge))
		return
	}
	dl := gdk.NewTextureDownloader(tex)
	dl.SetFormat(gdk.MemoryR8G8B8A8Premultiplied)
	stride, bytes := dl.DownloadBytes()
	if bytes == nil {
		h.Toast(i18n.T("The pasted picture can't be read"))
		return
	}
	c.StagePixels(chatID, w, ht, int(stride), bytes.Data())
}
