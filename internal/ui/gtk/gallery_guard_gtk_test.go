// GTK display test: a document opened from the gallery's Docs tab goes
// through the open guard (see sidebar_gtk_test.go for why it skips -race).

//go:build !race

package gtkui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// riskyDocBackend serves one document's download as a program: a cached
// ".bin" with an ELF header (what the backend stores for a handler-run
// type).
type riskyDocBackend struct {
	*fake.Backend
	id, path string
}

func (b riskyDocBackend) FetchMedia(ctx context.Context, chatID, messageID string) (model.Media, error) {
	if messageID == b.id {
		return model.Media{State: model.MediaReady, LocalPath: b.path, Mime: "application/pdf"}, nil
	}
	return b.Backend.FetchMedia(ctx, chatID, messageID)
}

func TestGalleryRiskyDocSaved(t *testing.T) {
	setupGallery(t)
	registerMediaSaveExtensions()
	downloads := t.TempDir()
	bin := filepath.Join(t.TempDir(), "abc.bin")
	if err := os.WriteFile(bin, []byte("\x7fELF\x02\x01\x01"), 0o644); err != nil {
		t.Fatal(err)
	}
	var launched []string
	prevLaunch, prevGallery, prevXDG := launchFileFn, galleryLaunchFile, xdgDownloadDir
	launchFileFn = func(_ *gtk.Window, path string, done func(error)) {
		launched = append(launched, path)
		done(nil)
	}
	galleryLaunchFile = func(_ *gtk.Window, path string) { launched = append(launched, path) }
	xdgDownloadDir = func() string { return downloads }
	t.Cleanup(func() { launchFileFn, galleryLaunchFile, xdgDownloadDir = prevLaunch, prevGallery, prevXDG })

	b := riskyDocBackend{Backend: newM5(t), id: "m5-doc-2", path: bin}
	var name string
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPreview,
		stepGalleryPage(model.GalleryDocs),
		uiStep{"docs settled", func(u *ui) bool { return pageOf(u).settled(model.GalleryDocs) }},
		uiStep{"open the risky doc", func(u *ui) bool {
			r := pageOf(u).views[model.GalleryDocs].rowFor["m5-doc-2"]
			if r == nil {
				return false
			}
			n, err := b.MediaFileName(context.Background(), fake.M5GroupID, "m5-doc-2")
			if err != nil {
				failf("name: %v", err)
			}
			name = n
			r.root.Emit("clicked")
			return true
		}},
		uiStep{"saved, not launched", func(u *ui) bool {
			if len(launched) != 0 {
				failf("risky document launched: %v", launched)
			}
			if !strings.HasPrefix(toast(u), "Saved instead of opening ") {
				return false
			}
			if _, err := os.Stat(filepath.Join(downloads, name)); err != nil {
				failf("not saved to Downloads: %v", err)
			}
			return true
		}},
	)...)
}
