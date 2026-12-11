package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/cache"
	"github.com/lugvitc/whats4linux/internal/misc"
	messageStore "github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

func newMediaTestAPI(t *testing.T) *Api {
	t.Helper()
	oldConfigDir := misc.ConfigDir
	misc.ConfigDir = t.TempDir()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Cleanup(func() { misc.ConfigDir = oldConfigDir })

	store, err := messageStore.NewMessageStore()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	imageCache, err := cache.NewImageCache()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = imageCache.Close() })

	chat, _ := types.ParseJID("123@s.whatsapp.net")
	sender, _ := types.ParseJID("456@s.whatsapp.net")
	info := types.MessageInfo{
		ID:        "text-only",
		Timestamp: time.Now(),
		MessageSource: types.MessageSource{
			Chat: chat, Sender: sender,
		},
	}
	if err := store.InsertMessage(
		&info,
		&waE2E.Message{Conversation: proto.String("hello")},
		"hello",
	); err != nil {
		t.Fatal(err)
	}

	return &Api{
		ctx:          context.Background(),
		messageStore: store,
		imageCache:   imageCache,
	}
}

func TestMediaMethodsRejectMessagesWithoutMedia(t *testing.T) {
	a := newMediaTestAPI(t)

	if _, err := a.GetCachedImage("text-only"); err == nil || !strings.Contains(err.Error(), "no downloadable image") {
		t.Fatalf("GetCachedImage error = %v, want no downloadable image", err)
	}
	if _, err := a.DownloadMedia("123@s.whatsapp.net", "text-only"); err == nil || !strings.Contains(err.Error(), "no downloadable media") {
		t.Fatalf("DownloadMedia error = %v, want no downloadable media", err)
	}
	if _, _, _, _, err := a.downloadMedia(nil); err == nil {
		t.Fatal("downloadMedia(nil) returned no error")
	}
}

func TestMediaMethodsHandleUninitialisedAPI(t *testing.T) {
	a := &Api{}

	if a.GetLinkPreview("message") != nil {
		t.Fatal("GetLinkPreview returned a preview without a message store")
	}
	if a.GetLinkPreviewImage("message") != "" {
		t.Fatal("GetLinkPreviewImage returned data without a message store")
	}
	if a.GetVideoThumbnail("message") != "" {
		t.Fatal("GetVideoThumbnail returned data without a message store")
	}
	if _, err := a.DownloadMedia("chat", "message"); err == nil {
		t.Fatal("DownloadMedia returned no error without a message store")
	}
	if _, err := a.GetCachedImage("message"); err == nil {
		t.Fatal("GetCachedImage returned no error without an image cache")
	}
	if _, err := a.GetCachedAvatar("123@s.whatsapp.net", false); err == nil {
		t.Fatal("GetCachedAvatar returned no error without an image cache")
	}
	if a.GetImageThumbnail("message") != "" {
		t.Fatal("GetImageThumbnail returned data without a message store")
	}
}

func TestGetCachedImageRejectsNonImageCacheEntry(t *testing.T) {
	a := newMediaTestAPI(t)
	if _, err := a.imageCache.SaveImage("doc-1", []byte("%PDF-1.4 hello"), "application/pdf", 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := a.GetCachedImage("doc-1"); err == nil {
		t.Fatal("GetCachedImage accepted a cached PDF")
	}
}

func TestDownloadImageToFile(t *testing.T) {
	a := newMediaTestAPI(t)
	png := []byte("\x89PNG\r\n\x1a\nfake")
	if _, err := a.imageCache.SaveImage("img-1", png, "image/png", 1, 1); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "out.png")
	if err := a.DownloadImageToFile("img-1", dest); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != string(png) {
		t.Fatalf("written %q, %v", got, err)
	}

	for _, bad := range []string{"", "   "} {
		if err := a.DownloadImageToFile("img-1", bad); err == nil {
			t.Errorf("dest %q accepted", bad)
		}
	}
	if err := a.DownloadImageToFile("img-1", filepath.Join(t.TempDir(), "missing-dir", "x.png")); err == nil {
		t.Error("write into a missing directory succeeded")
	}
	if err := a.DownloadImageToFile("text-only", dest); err == nil {
		t.Error("message without an image accepted")
	}
	if err := (&Api{}).DownloadImageToFile("img-1", dest); err == nil {
		t.Error("uninitialised API accepted")
	}
}

func TestSuggestedImageFileName(t *testing.T) {
	a := newMediaTestAPI(t)
	if got := a.SuggestedImageFileName("text-only", "image/png"); got != "text-only.png" {
		t.Fatalf("got %q", got)
	}
	if got := (&Api{}).SuggestedImageFileName("../x", "image/jpeg"); strings.Contains(got, "..") || strings.Contains(got, "/") {
		t.Fatalf("unsafe name %q", got)
	}
}
