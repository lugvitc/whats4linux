package backend

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
)

// mediaIO records the downloads and uploads of a fake client.
type mediaIO struct {
	mu        sync.Mutex
	downloads int
	uploads   [][]byte
	types     []whatsmeow.MediaType
}

// fakeMediaIO makes g's downloads return data (or dlErr) and its uploads
// succeed with a fresh reference (or fail with upErr).
func fakeMediaIO(g *groupFakeWA, data []byte, dlErr, upErr error) *mediaIO {
	io := &mediaIO{}
	g.fakeWA.download = func(context.Context, whatsmeow.DownloadableMessage) ([]byte, error) {
		io.mu.Lock()
		defer io.mu.Unlock()
		io.downloads++
		return data, dlErr
	}
	g.fakeWA.upload = func(_ context.Context, d []byte, mt whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
		io.mu.Lock()
		defer io.mu.Unlock()
		io.uploads = append(io.uploads, d)
		io.types = append(io.types, mt)
		if upErr != nil {
			return whatsmeow.UploadResponse{}, upErr
		}
		sum := sha256.Sum256(d)
		return whatsmeow.UploadResponse{URL: "https://mmg/new", DirectPath: "/v/new", MediaKey: []byte("newkey"),
			FileEncSHA256: []byte("newenc"), FileSHA256: sum[:], FileLength: uint64(len(d))}, nil
	}
	return io
}

func (io *mediaIO) counts() (int, int) {
	io.mu.Lock()
	defer io.mu.Unlock()
	return io.downloads, len(io.uploads)
}

// seedFwdMedia stores their media message id of kind (at: message time) with
// a media row of typ whose key was made at keyAt (zero = unknown).
func seedFwdMedia(t *testing.T, b *Backend, id string, kind model.MessageKind, typ mtypes.MediaType, at, keyAt time.Time, plain []byte) store.Media {
	t.Helper()
	m := theirRow(id, "cap")
	m.Kind, m.At = kind, at
	seedRow(t, b, m)
	sum := sha256.Sum256(plain)
	md := store.Media{Type: int(typ), URL: "https://mmg/old", DirectPath: "/v/old", Mimetype: "image/jpeg",
		MediaKey: []byte("oldkey"), FileSHA256: sum[:], FileEncSHA256: []byte("oldenc"), FileLength: int64(len(plain)),
		Width: 3, Height: 2, Thumbnail: []byte("thumb"), FileName: "f.bin"}
	if !keyAt.IsZero() {
		md.MediaKeyTimestamp = keyAt.Unix()
	}
	if err := b.st().SaveMedia(actDM, id, md); err != nil {
		t.Fatal(err)
	}
	return md
}

func TestForwardReuploadThreshold(t *testing.T) {
	if forwardReuploadAge != 14*24*time.Hour {
		t.Fatalf("forwardReuploadAge %v", forwardReuploadAge)
	}
	now := t0
	md := func(keyAt time.Time) *store.Media {
		m := &store.Media{}
		if !keyAt.IsZero() {
			m.MediaKeyTimestamp = keyAt.Unix()
		}
		return m
	}
	recent, old := now.Add(-time.Hour), now.Add(-forwardReuploadAge)
	cases := []struct {
		name  string
		at    time.Time
		media *store.Media
		want  bool
	}{
		{"no media", old, nil, false},
		{"fresh key", old, md(recent), false},
		{"old key, recent message", recent, md(old), true},
		{"just under", old, md(now.Add(-forwardReuploadAge + time.Second)), false},
		{"exactly at", recent, md(old), true},
		{"no key time, old message", old, md(time.Time{}), true},
		{"no key time, recent message", recent, md(time.Time{}), false},
		{"future key", old, md(now.Add(time.Hour)), false},
		{"channel media", recent, &store.Media{DirectPath: "/d", FileSHA256: sha32(1)}, true},
	}
	for _, c := range cases {
		if got := needsReupload(model.Message{At: c.at}, c.media, now); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// Fresh media keeps its server reference: nothing is downloaded or
// uploaded.
func TestForwardFreshMediaNoReupload(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	io := fakeMediaIO(g, []byte("plain"), nil, nil)
	seedFwdMedia(t, b, "img", model.KindImage, mtypes.MediaTypeImage, t0.Add(-40*24*time.Hour), t0.Add(-24*time.Hour), []byte("plain"))
	if _, err := b.ForwardMessage(context.Background(), actDM, "img", []string{fwdB}); err != nil {
		t.Fatal(err)
	}
	img := sends.last(t).msg.GetImageMessage()
	if img.GetDirectPath() != "/v/old" || string(img.GetMediaKey()) != "oldkey" || img.GetMediaKeyTimestamp() != t0.Add(-24*time.Hour).Unix() {
		t.Fatalf("sent %v", img)
	}
	if d, u := io.counts(); d != 0 || u != 0 {
		t.Fatalf("downloads %d uploads %d", d, u)
	}
}

// Old media is downloaded, uploaded again once and sent to every target
// with the fresh reference; the copies store it.
func TestForwardOldMediaReuploads(t *testing.T) {
	kinds := []struct {
		kind model.MessageKind
		typ  mtypes.MediaType
		want whatsmeow.MediaType
	}{
		{model.KindImage, mtypes.MediaTypeImage, whatsmeow.MediaImage},
		{model.KindVideo, mtypes.MediaTypeVideo, whatsmeow.MediaVideo},
		{model.KindAudio, mtypes.MediaTypeAudio, whatsmeow.MediaAudio},
		{model.KindDocument, mtypes.MediaTypeDocument, whatsmeow.MediaDocument},
		{model.KindSticker, mtypes.MediaTypeSticker, whatsmeow.MediaImage},
	}
	for _, k := range kinds {
		t.Run(fmt.Sprintf("%s/%d", k.want, k.typ), func(t *testing.T) {
			b, g, _, sends := newActionFake(t)
			plain := []byte("the plaintext")
			io := fakeMediaIO(g, plain, nil, nil)
			// No key time: the message time (20 days) decides.
			seedFwdMedia(t, b, "m", k.kind, k.typ, t0.Add(-20*24*time.Hour), time.Time{}, plain)
			out, err := b.ForwardMessage(context.Background(), actDM, "m", []string{fwdB, fwdC})
			if err != nil || len(out) != 2 {
				t.Fatalf("forward %d %v", len(out), err)
			}
			if d, u := io.counts(); d != 1 || u != 1 || string(io.uploads[0]) != string(plain) || io.types[0] != k.want {
				t.Fatalf("downloads %d uploads %d types %v", d, u, io.types)
			}
			for _, s := range sends.all() {
				ref := mediaRef(s.msg)
				if ref == nil || ref.GetDirectPath() != "/v/new" || string(ref.GetMediaKey()) != "newkey" ||
					string(ref.GetFileEncSHA256()) != "newenc" || ref.GetURL() != "https://mmg/new" ||
					ref.GetMediaKeyTimestamp() != t0.Unix() || ref.GetFileLength() != uint64(len(plain)) {
					t.Fatalf("sent %v", s.msg)
				}
			}
			for _, o := range out {
				md, err := b.st().Media(o.ChatID, o.ID)
				if err != nil || md.DirectPath != "/v/new" || string(md.MediaKey) != "newkey" || md.MediaKeyTimestamp != t0.Unix() {
					t.Fatalf("stored copy %+v %v", md, err)
				}
			}
			// The original keeps its own reference.
			if md, _ := b.st().Media(actDM, "m"); md.DirectPath != "/v/old" {
				t.Fatalf("original changed %+v", md)
			}
		})
	}
}

// mediaRefFields are the reference fields of a media sub-message.
type mediaRefFields interface {
	GetURL() string
	GetDirectPath() string
	GetMediaKey() []byte
	GetFileEncSHA256() []byte
	GetFileLength() uint64
	GetMediaKeyTimestamp() int64
}

// mediaRef is the media sub-message of msg (nil without one).
func mediaRef(msg *waE2E.Message) mediaRefFields {
	switch {
	case msg.GetImageMessage() != nil:
		return msg.GetImageMessage()
	case msg.GetVideoMessage() != nil:
		return msg.GetVideoMessage()
	case msg.GetAudioMessage() != nil:
		return msg.GetAudioMessage()
	case msg.GetDocumentMessage() != nil:
		return msg.GetDocumentMessage()
	case msg.GetStickerMessage() != nil:
		return msg.GetStickerMessage()
	}
	return nil
}

// A cached copy whose hash matches is uploaded without downloading; one
// that does not match is ignored.
func TestForwardOldMediaFromCache(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	plain := []byte("cached image bytes")
	io := fakeMediaIO(g, plain, nil, nil)
	seedFwdMedia(t, b, "img", model.KindImage, mtypes.MediaTypeImage, t0.Add(-time.Hour), t0.Add(-30*24*time.Hour), plain)
	if _, err := b.st().SaveImage("img", plain, "image/jpeg", 3, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ForwardMessage(context.Background(), actDM, "img", []string{fwdB}); err != nil {
		t.Fatal(err)
	}
	if d, u := io.counts(); d != 0 || u != 1 || string(io.uploads[0]) != string(plain) {
		t.Fatalf("downloads %d uploads %d", d, u)
	}
	if sends.last(t).msg.GetImageMessage().GetDirectPath() != "/v/new" {
		t.Fatal("not re-uploaded")
	}

	// A document cached in the media directory.
	doc := []byte("%PDF cached")
	md := seedFwdMedia(t, b, "doc", model.KindDocument, mtypes.MediaTypeDocument, t0.Add(-time.Hour), t0.Add(-30*24*time.Hour), doc)
	path := b.cachedMediaFile(actDM, "doc", md, "")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, doc, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB}); err != nil {
		t.Fatal(err)
	}
	if d, u := io.counts(); d != 0 || u != 2 || string(io.uploads[1]) != string(doc) {
		t.Fatalf("doc: downloads %d uploads %d", d, u)
	}
	// A cached file that does not match the hash is downloaded again
	// (into the cache, replacing it).
	if err := os.WriteFile(path, []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	io2 := fakeMediaIO(g, doc, nil, nil)
	if _, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB}); err != nil {
		t.Fatal(err)
	}
	if d, u := io2.counts(); d != 1 || u != 1 || string(io2.uploads[0]) != string(doc) {
		t.Fatalf("mismatch: downloads %d uploads %d", d, u)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(doc) {
		t.Fatalf("cache after download %q %v", got, err)
	}
}

// Expired media (403/404/410 from the CDN) is refused with ErrExpired;
// other failures are returned as they are. Nothing is sent or stored.
func TestForwardOldMediaFailures(t *testing.T) {
	cases := []struct {
		name         string
		dlErr, upErr error
		expired      bool
		offline      bool
	}{
		{"403", whatsmeow.ErrMediaDownloadFailedWith403, nil, true, false},
		{"404", whatsmeow.ErrMediaDownloadFailedWith404, nil, true, false},
		{"410", whatsmeow.ErrMediaDownloadFailedWith410, nil, true, false},
		{"not connected", whatsmeow.ErrNotConnected, nil, false, true},
		{"bad hash", whatsmeow.ErrInvalidMediaSHA256, nil, false, false},
		{"upload", nil, errors.New("upload refused"), false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, g, _, sends := newActionFake(t)
			fakeMediaIO(g, []byte("x"), c.dlErr, c.upErr)
			seedFwdMedia(t, b, "img", model.KindImage, mtypes.MediaTypeImage, t0.Add(-time.Hour), t0.Add(-60*24*time.Hour), []byte("x"))
			out, err := b.ForwardMessage(context.Background(), actDM, "img", []string{fwdB})
			if err == nil || len(out) != 0 || len(sends.all()) != 0 {
				t.Fatalf("out %d sends %d err %v", len(out), len(sends.all()), err)
			}
			if errors.Is(err, model.ErrExpired) != c.expired || errors.Is(err, model.ErrOffline) != c.offline {
				t.Fatalf("err %v", err)
			}
			if msgs, _ := b.st().Messages(fwdB, 10, nil); len(msgs) != 0 {
				t.Fatalf("stored %+v", msgs)
			}
		})
	}
}

// A text forward never touches media.
func TestForwardOldTextNoMediaIO(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	io := fakeMediaIO(g, nil, nil, nil)
	m := theirRow("t", "old text")
	m.At = t0.Add(-100 * 24 * time.Hour)
	seedRow(t, b, m)
	if _, err := b.ForwardMessage(context.Background(), actDM, "t", []string{fwdB}); err != nil {
		t.Fatal(err)
	}
	if d, u := io.counts(); d != 0 || u != 0 {
		t.Fatalf("downloads %d uploads %d", d, u)
	}
}

// Media of a type that cannot be uploaded is refused; an unreadable cache
// file falls back to the download.
func TestForwardOldMediaOddCases(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	io := fakeMediaIO(g, []byte("dl"), nil, nil)
	m := theirRow("odd", "")
	m.Kind, m.At = model.KindDocument, t0.Add(-30*24*time.Hour)
	seedRow(t, b, m)
	if err := b.st().SaveMedia(actDM, "odd", store.Media{Type: 99, DirectPath: "/v/x", MediaKey: []byte("k")}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ForwardMessage(context.Background(), actDM, "odd", []string{fwdB}); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("odd type: %v", err)
	}
	if d, u := io.counts(); d != 0 || u != 0 || len(sends.all()) != 0 {
		t.Fatalf("odd type: downloads %d uploads %d sends %d", d, u, len(sends.all()))
	}

	doc := []byte("dl")
	md := seedFwdMedia(t, b, "doc", model.KindDocument, mtypes.MediaTypeDocument, t0.Add(-time.Hour), t0.Add(-30*24*time.Hour), doc)
	path := b.cachedMediaFile(actDM, "doc", md, "")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, doc, 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err == nil {
		t.Skip("running with permissions that read mode-0 files")
	}
	if _, err := b.ForwardMessage(context.Background(), actDM, "doc", []string{fwdB}); err != nil {
		t.Fatal(err)
	}
	if d, u := io.counts(); d != 1 || u != 1 {
		t.Fatalf("unreadable cache: downloads %d uploads %d", d, u)
	}
}
