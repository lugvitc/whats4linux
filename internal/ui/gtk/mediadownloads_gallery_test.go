package gtkui

import (
	"context"
	"errors"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// A thumbnail miss memoised before the download (a bubble asked while the
// image was remote) must not hide the thumbnail the backend can generate
// once the file is downloaded (real account: gallery tiles stayed grey).
func TestDownloadsThumbnailMissForgottenAfterDownload(t *testing.T) {
	svc := newRecMedia()
	d, q, _, _, _ := newTestDownloads(svc)
	d.Thumbnail("c", "a", func(string) {})
	q.run(t)
	if _, n := svc.counts(); n != 1 {
		t.Fatalf("%d lookups", n)
	}
	svc.fetchRes["a"] = model.Media{State: model.MediaReady, LocalPath: "/a.jpg"}
	svc.thumbRes["a"] = "/thumb-a.jpg"
	d.Start("c", "a")
	q.run(t)
	got := ""
	d.Thumbnail("c", "a", func(p string) { got = p })
	q.run(t)
	if _, n := svc.counts(); n != 2 || got != "/thumb-a.jpg" {
		t.Fatalf("lookups %d, got %q", n, got)
	}
	// A failed download keeps the memo.
	svc.fetchErr["b"] = errors.New("net")
	d.Thumbnail("c", "b", func(string) {})
	q.run(t)
	d.Start("c", "b")
	q.run(t)
	d.Thumbnail("c", "b", func(string) {})
	if _, n := svc.counts(); n != 3 {
		t.Fatalf("failed download dropped the memo (%d lookups)", n)
	}
}

func TestDownloadsAutoFetch(t *testing.T) {
	svc := newRecMedia()
	ready := model.Media{State: model.MediaReady, LocalPath: "/f.jpg"}
	svc.fetchRes["m1"] = ready
	d, q, tm, _, _ := newTestDownloads(svc)

	// Cancelled before the delay: no fetch, no callback.
	called := 0
	stop := d.AutoFetch("c", "m1", func(model.Media, error) { called++ })
	stop()
	stop() // idempotent
	tm.fire()
	q.none(t)
	if n, _ := svc.counts(); n != 0 || called != 0 {
		t.Fatalf("cancelled auto fetch ran (%d fetches, %d calls)", n, called)
	}

	// Fired: one fetch, the callback gets the result.
	var got model.Media
	d.AutoFetch("c", "m1", func(md model.Media, err error) {
		if err != nil {
			t.Errorf("err %v", err)
		}
		got = md
	})
	tm.fire()
	q.run(t)
	if got != ready {
		t.Fatalf("got %+v", got)
	}
	// A fresh result is delivered at once.
	got = model.Media{}
	d.AutoFetch("c", "m1", func(md model.Media, _ error) { got = md })
	if got != ready {
		t.Fatalf("recent result not reused: %+v", got)
	}

	// Cancelled after the start: the waiter is dropped and the auto
	// download is cancelled once nothing holds it.
	svc.setGate(make(chan struct{}))
	stop = d.AutoFetch("c", "m2", func(model.Media, error) { called++ })
	tm.fire()
	waitFor(t, func() bool { n, _ := svc.counts(); return n == 2 })
	if !d.Downloading("c", "m2") {
		t.Fatal("not started")
	}
	stop()
	d.dropUnheld(mediaKey{"c", "m2"})
	q.run(t)
	if called != 0 || svc.cancelled != 1 || d.Downloading("c", "m2") {
		t.Fatalf("calls %d, cancelled %d", called, svc.cancelled)
	}

	// Joining a manual download keeps it manual (not dropped).
	d.Start("c", "m3")
	d.AutoFetch("c", "m3", func(model.Media, error) {})
	tm.fire()
	d.dropUnheld(mediaKey{"c", "m3"})
	if !d.Downloading("c", "m3") {
		t.Fatal("manual download dropped")
	}
	close(svc.gateCh())
	q.run(t)

	// Without a service: nothing.
	nd := newMediaDownloads(nil, context.Background(), func(func()) {})
	nd.AutoFetch("c", "x", func(model.Media, error) { t.Error("called") })()
}
