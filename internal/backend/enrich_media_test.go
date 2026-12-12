package backend

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

// countSummaries wraps mediaSummaries to count the queries.
func countSummaries(t *testing.T, fail error) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	orig := mediaSummaries
	mediaSummaries = func(st *store.Store, chatID string, ids []string) (map[string]store.MediaSummary, error) {
		n.Add(1)
		if fail != nil {
			return nil, fail
		}
		return orig(st, chatID, ids)
	}
	t.Cleanup(func() { mediaSummaries = orig })
	return &n
}

func TestEnrichMediaRegistered(t *testing.T) {
	enrichMu.RLock()
	_, ok := enrichers["media"]
	enrichMu.RUnlock()
	if !ok {
		t.Fatal("media enricher not registered")
	}
}

func TestEnrichMedia(t *testing.T) {
	b, _ := newMediaBackend(t)
	queries := countSummaries(t, nil)
	// Ready image via image_index, with a thumbnail file.
	seedMedia(t, b, "img", model.KindImage, store.Media{Mimetype: "image/png", Width: 4, Height: 3, FileLength: 70, Thumbnail: []byte{1}})
	png := testPNG(t, 4, 3)
	imgPath, _ := b.st().SaveImage("img", png, "image/png", 4, 3)
	if err := writeFileAtomic(b.thumbCachePath(mchat, "img"), []byte{1}); err != nil {
		t.Fatal(err)
	}
	// Remote sticker (thumbnail blob, but no thumbnail file yet).
	seedMedia(t, b, "stk", model.KindSticker, store.Media{Width: 512, Height: 512, Thumbnail: []byte{1}})
	// Ready video in the media dir; duration and size from the probe.
	seedMedia(t, b, "vid", model.KindVideo, store.Media{Mimetype: "video/mp4", FileSHA256: sha32(1), GifPlayback: true})
	vidPath, _ := b.mediaCachePath(sha32(1), "video/mp4", "")
	_ = os.MkdirAll(filepath.Dir(vidPath), 0o700)
	vid := mp4File("isom", mvhdV0(1000, 2500), trak(tkhd(0, 320, 240), bmffBox("mdia", hdlr("vide"))))
	if err := os.WriteFile(vidPath, vid, 0o600); err != nil {
		t.Fatal(err)
	}
	// Voice note: duration from the row, not downloaded.
	seedMedia(t, b, "ptt", model.KindAudio, store.Media{Mimetype: "audio/ogg; codecs=opus", Seconds: 7, PTT: true, FileLength: 4096})
	// Plain audio with an opus mime is not a voice note (ptt decides).
	seedMedia(t, b, "song", model.KindAudio, store.Media{Mimetype: "audio/ogg; codecs=opus"})
	// Document: remote, size from file_length, name from the row.
	seedMedia(t, b, "doc", model.KindDocument, store.Media{Mimetype: "application/pdf", FileName: "a.pdf", FileLength: 123456})
	// Session states.
	seedMedia(t, b, "dl", model.KindVideo, store.Media{FileSHA256: sha32(2)})
	seedMedia(t, b, "failed", model.KindVideo, store.Media{FileSHA256: sha32(3)})
	seedMedia(t, b, "expired", model.KindVideo, store.Media{FileSHA256: sha32(4)})
	seedMedia(t, b, "noref", model.KindVideo, store.Media{DirectPath: "-"})
	ms := b.mediaFor()
	ms.inflight[mediaKey{mchat, "dl"}] = &download{done: make(chan struct{}), progress: 42}
	ms.failed[mediaKey{mchat, "failed"}] = true
	ms.expired[mediaKey{mchat, "expired"}] = true
	// A cached file beats a stale failure.
	seedMedia(t, b, "healed", model.KindDocument, store.Media{FileSHA256: sha32(5), Mimetype: "text/plain"})
	healed, _ := b.mediaCachePath(sha32(5), "text/plain", "")
	_ = os.WriteFile(healed, []byte("ok"), 0o600)
	ms.failed[mediaKey{mchat, "healed"}] = true
	// An image_index row whose file vanished is not ready.
	seedMedia(t, b, "vanished", model.KindImage, store.Media{Mimetype: "image/gif"})
	vanishedPath, _ := b.st().SaveImage("vanished", []byte("GIF89a-unique"), "image/gif", 1, 1)
	// Messages without media.
	seedMessage(t, b, model.Message{ID: "text", ChatID: mchat, SenderID: "5@s.whatsapp.net", At: t0, Text: "hi"})
	seedMessage(t, b, model.Message{ID: "norow", ChatID: mchat, SenderID: "5@s.whatsapp.net", At: t0, Kind: model.KindImage})

	ids := []string{"img", "stk", "vid", "ptt", "song", "doc", "dl", "failed", "expired", "noref", "healed", "vanished", "text", "norow", "del"}
	msgs := make([]model.Message, len(ids))
	for i, id := range ids {
		msgs[i] = model.Message{ID: id, ChatID: mchat, Kind: model.KindVideo}
		if m, err := b.st().Message(mchat, id); err == nil {
			msgs[i] = m
		}
	}
	msgs[len(msgs)-1] = model.Message{ID: "del", ChatID: mchat, Kind: model.KindImage, Deleted: true}
	// Simulate the image's file disappearing after the batch read finds it gone.
	_ = os.Remove(vanishedPath)

	b.enrich(mchat, msgs)
	if queries.Load() != 1 {
		t.Fatalf("%d MediaSummaries queries for one page", queries.Load())
	}
	got := map[string]*model.Media{}
	for _, m := range msgs {
		got[m.ID] = m.Media
	}
	for _, id := range []string{"text", "norow", "del"} {
		if got[id] != nil {
			t.Errorf("%s: media %+v", id, got[id])
		}
	}
	check := func(id string, ok bool) {
		t.Helper()
		if !ok {
			t.Errorf("%s: %+v", id, got[id])
		}
	}
	m := got["img"]
	check("img", m != nil && m.State == model.MediaReady && m.LocalPath == imgPath && m.Size == int64(len(png)) &&
		m.ThumbPath == b.thumbCachePath(mchat, "img") && m.Mime == "image/png" && m.Width == 4)
	m = got["stk"]
	check("stk", m != nil && m.State == model.MediaRemote && m.ThumbPath == "" && m.Mime == "image/webp" && m.Width == 512)
	m = got["vid"]
	check("vid", m != nil && m.State == model.MediaReady && m.LocalPath == vidPath && m.Duration == 2500*time.Millisecond &&
		m.Width == 320 && m.Height == 240 && m.GIF && m.Size == int64(len(vid)))
	m = got["ptt"]
	check("ptt", m != nil && m.Voice && m.Duration == 7*time.Second && m.State == model.MediaRemote && m.Size == 4096)
	check("song", got["song"] != nil && !got["song"].Voice)
	m = got["doc"]
	check("doc", m != nil && m.Size == 123456 && m.FileName == "a.pdf" && m.State == model.MediaRemote && m.LocalPath == "")
	check("dl", got["dl"] != nil && got["dl"].State == model.MediaDownloading && got["dl"].Progress == 42)
	check("failed", got["failed"] != nil && got["failed"].State == model.MediaFailed)
	check("expired", got["expired"] != nil && got["expired"].State == model.MediaExpired)
	check("noref", got["noref"] != nil && got["noref"].State == model.MediaExpired)
	check("healed", got["healed"] != nil && got["healed"].State == model.MediaReady && got["healed"].LocalPath == healed)
	check("vanished", got["vanished"] != nil && got["vanished"].State == model.MediaRemote)

	// Pages without media kinds run no query.
	b.enrich(mchat, []model.Message{{ID: "text", Kind: model.KindText}})
	if queries.Load() != 1 {
		t.Fatal("query for a page without media")
	}
	// A page whose media messages have no rows: no image lookup, no media.
	page := []model.Message{{ID: "norow", Kind: model.KindImage}}
	b.enrich(mchat, page)
	if page[0].Media != nil {
		t.Fatal("media without row")
	}
}

func TestEnrichMediaErrors(t *testing.T) {
	b, _ := newMediaBackend(t)
	seedMedia(t, b, "img", model.KindImage, store.Media{})
	countSummaries(t, errors.New("db gone"))
	msgs := []model.Message{{ID: "img", Kind: model.KindImage}}
	enrichMedia(b, mchat, msgs)
	if msgs[0].Media != nil {
		t.Fatal("media attached despite the error")
	}
	// The image lookup failing still attaches the row's media.
	mediaSummaries = func(st *store.Store, chatID string, ids []string) (map[string]store.MediaSummary, error) {
		return map[string]store.MediaSummary{"img": {Type: int(mediaTypeOf(model.KindImage)), CanDownload: true}}, nil
	}
	breakStore(t, b)
	enrichMedia(b, mchat, msgs)
	if msgs[0].Media == nil || msgs[0].Media.State != model.MediaRemote {
		t.Fatalf("media %+v", msgs[0].Media)
	}
	// No store at all.
	nb := backendWithClient(nil)
	enrichMedia(nb, mchat, msgs)
}
