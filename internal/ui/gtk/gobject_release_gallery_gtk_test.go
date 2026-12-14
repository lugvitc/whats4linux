// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"runtime"
	"sync/atomic"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// TestGalleryCellsFreed guards the gallery's list cells against the row
// leak of gobject_release.go: their callbacks capture only their own
// widgets, so cells torn down while scrolling and all cells of a closed
// page are freed without releaseGoHandlers.
func TestGalleryCellsFreed(t *testing.T) {
	setupGallery(t)
	stub := newGalleryStub(newM5(t), fake.M5GroupID, 3000, 0, 0)
	var finalized, collected, widgets, widgetsFreed atomic.Int32
	tracked := map[uintptr]bool{}
	track := func(v *galleryTabView) {
		for _, c := range v.cells {
			k := coreglib.InternObject(c.root).Native()
			if tracked[k] {
				continue
			}
			tracked[k] = true
			watchFinalize(c.root, &finalized)
			widgets.Add(int32(watchTree(c.root, &widgetsFreed)))
			runtime.AddCleanup(c, func(int) { collected.Add(1) }, 0)
		}
	}
	runUISteps(t, stub, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPreview,
		stepGalleryPage(model.GalleryMedia),
		uiStep{"scroll to the end, tracking cells", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			track(v)
			if v.pager.done && !v.pager.loading {
				return true
			}
			if !v.pager.loading {
				scrollToBottom(v)
				v.maybeMore()
			}
			return false
		}},
		uiStep{"torn-down cells freed", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			torn := int32(len(tracked) - len(v.cells))
			collectGarbage(func() bool { return finalized.Load() >= torn && collected.Load() >= torn })
			t.Logf("scrolled: %d cells, %d torn down: %d finalized, %d collected", len(tracked), torn, finalized.Load(), collected.Load())
			if finalized.Load() < torn || collected.Load() < torn {
				failf("torn-down cells leak: %d/%d finalized, %d/%d collected", finalized.Load(), torn, collected.Load(), torn)
			}
			return true
		}},
		uiStep{"close", func(u *ui) bool { u.c.Host().CloseSidePanel(chatInfoPanelID); return true }},
		uiStep{"closed page's cells freed", func(u *ui) bool {
			n := int32(len(tracked))
			collectGarbage(func() bool {
				return finalized.Load() == n && collected.Load() == n && widgetsFreed.Load() == widgets.Load()
			})
			t.Logf("closed: %d/%d cells finalized, %d collected, %d/%d widgets", finalized.Load(), n, collected.Load(), widgetsFreed.Load(), widgets.Load())
			if finalized.Load() < n-1 || collected.Load() < n-1 || widgetsFreed.Load() < widgets.Load()*95/100 {
				failf("closed gallery leaks: %d/%d cells, %d/%d widgets", finalized.Load(), n, widgetsFreed.Load(), widgets.Load())
			}
			return true
		}},
	)...)
}
