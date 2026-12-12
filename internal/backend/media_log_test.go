package backend

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
)

// Real account (2026-12-12): "Download image" on an image already in the
// cache saved it to ~/Downloads (the file is there, 23:22) without a
// single log line, so the report "does nothing" could not be checked
// from the log. Saves and expired downloads are now logged.

func TestSaveMediaAsLogsOutcome(t *testing.T) {
	b, fc := newMediaBackend(t)
	lg := &recLog{}
	b.log = lg
	ctx := context.Background()
	fc.script("/img", []byte("jpeg"))
	seedMedia(t, b, "img", model.KindDocument, store.Media{Mimetype: "image/jpeg", FileSHA256: sha32(7)})
	dest := filepath.Join(t.TempDir(), "img.jpg")
	if err := b.SaveMediaAs(ctx, mchat, "img", dest); err != nil {
		t.Fatal(err)
	}
	if !lg.has("INFO", "saved media img to "+dest) {
		t.Fatalf("success not logged: %v", lg.lines)
	}
	// A failure is logged with its cause.
	if err := b.SaveMediaAs(ctx, mchat, "img", "relative.jpg"); !errors.Is(err, model.ErrInvalid) {
		t.Fatal(err)
	}
	if !lg.has("WARN", "save media img") || !lg.has("WARN", "absolute path") {
		t.Fatalf("failure not logged: %v", lg.lines)
	}
	// A cancelled save is not an error worth a warning.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	n := len(lg.lines)
	_ = b.SaveMediaAs(cctx, mchat, "img", dest)
	if len(lg.lines) != n {
		t.Fatalf("cancellation logged: %v", lg.lines[n:])
	}
}

func TestExpiredDownloadLogged(t *testing.T) {
	b, fc := newMediaBackend(t)
	lg := &recLog{}
	b.log = lg
	fc.fail("/gone", whatsmeow.ErrMediaDownloadFailedWith410)
	seedMedia(t, b, "gone", model.KindImage, store.Media{FileSHA256: sha32(9)})
	if _, err := b.FetchMedia(context.Background(), mchat, "gone"); !errors.Is(err, model.ErrExpired) {
		t.Fatal(err)
	}
	if !lg.has("INFO", "media download gone: expired") {
		t.Fatalf("expiry not logged: %v", lg.lines)
	}
}
