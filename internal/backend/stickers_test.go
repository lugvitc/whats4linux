package backend

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestStickerLibraryHistoryAndSend(t *testing.T) {
	b, fk, cap := newUploadBackend(t)
	ctx := context.Background()
	data := webpAnimated(512, 512)
	up := cap.response(data)
	md := &waHistorySync.StickerMetadata{DirectPath: &up.DirectPath, FileSHA256: up.FileSHA256, FileEncSHA256: up.FileEncSHA256, MediaKey: up.MediaKey, FileLength: &up.FileLength, LastStickerSentTS: proto.Int64(1730000000000)}
	lottie := proto.Clone(md).(*waHistorySync.StickerMetadata)
	lottie.IsLottie = proto.Bool(true)
	lottie.FileSHA256[2] ^= 1
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{RecentStickers: []*waHistorySync.StickerMetadata{md, lottie}, FavoriteStickers: []*waHistorySync.StickerMetadata{md}}})
	all, err := b.Stickers(ctx)
	if err != nil || len(all) != 1 || !all[0].Favorite || all[0].LastSent != 1730000000 {
		t.Fatalf("history %+v: %v", all, err)
	}
	id := all[0].ID
	calls := 0
	fk.download = func(context.Context, whatsmeow.DownloadableMessage) ([]byte, error) { calls++; return data, nil }
	path, err := b.StickerPath(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("different sticker")
	}
	if _, err = b.StickerPath(ctx, id); err != nil || calls != 1 {
		t.Fatalf("not cached: %v %d", err, calls)
	}
	if err = b.SetStickerFavorite(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		msg, err := b.SendMedia(ctx, mchat, model.Attachment{Kind: model.KindSticker, Path: path}, model.SendOptions{})
		if err != nil || msg.Kind != model.KindSticker || !cap.lastSent().GetStickerMessage().GetIsAnimated() || msg.Forwarded {
			t.Fatalf("sent: %v %+v", err, msg)
		}
	}
	all, err = b.Stickers(ctx)
	if err != nil || len(all) != 1 || all[0].ID != id || all[0].Favorite || all[0].LastSent == 0 {
		t.Fatalf("duplicate: %+v %v", all, err)
	}
}

func TestStickerLibraryCachedIncoming(t *testing.T) {
	b, fk, _ := newUploadBackend(t)
	ctx := context.Background()
	data := webpStill()
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:])
	m := model.Message{ID: "incoming", ChatID: mchat, SenderID: mchat, Kind: model.KindSticker, At: t0, Status: model.StatusRead}
	media := store.Media{Type: int(mtypes.MediaTypeSticker), Mimetype: "image/webp", FileSHA256: sum[:]}
	if _, err := b.st().SaveMessageSeqWithMedia(m, media); err != nil {
		t.Fatal(err)
	}
	path, err := b.st().SaveImage(m.ID, data, media.Mimetype, 512, 512)
	if err != nil {
		t.Fatal(err)
	}
	fk.download = func(context.Context, whatsmeow.DownloadableMessage) ([]byte, error) {
		t.Fatal("downloaded cached incoming sticker")
		return nil, nil
	}
	all, err := b.Stickers(ctx)
	if err != nil || len(all) != 1 || all[0] != (model.Sticker{ID: id}) {
		t.Fatalf("received sticker: %+v %v", all, err)
	}
	if got, err := b.StickerPath(ctx, id); err != nil || got != path {
		t.Fatalf("cached path %q, want %q: %v", got, path, err)
	}
	if err := b.st().MarkDeleted(mchat, m.ID); err != nil {
		t.Fatal(err)
	}
	if all, err := b.Stickers(ctx); err != nil || len(all) != 0 {
		t.Fatalf("removed sticker: %+v %v", all, err)
	}
}

func TestStickerLibraryExistingMessages(t *testing.T) {
	b, fk, cap := newUploadBackend(t)
	ctx := context.Background()
	data := webpStill()
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:])
	path := upFile(t, t.TempDir(), "sticker.webp", data)
	msg, err := b.SendMedia(ctx, mchat, model.Attachment{Kind: model.KindSticker, Path: path}, model.SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cap.lastSent().GetStickerMessage() == nil || msg.Kind != model.KindSticker {
		t.Fatal("wrong type")
	}
	all, err := b.Stickers(ctx)
	if err != nil || len(all) != 1 || all[0].ID != id || all[0].Favorite || all[0].LastSent == 0 {
		t.Fatalf("history %+v: %v", all, err)
	}
	fk.download = func(context.Context, whatsmeow.DownloadableMessage) ([]byte, error) {
		t.Fatal("downloaded cached upload")
		return nil, nil
	}
	if _, err := b.StickerPath(ctx, id); err != nil {
		t.Fatal(err)
	}
	index := base64.StdEncoding.EncodeToString(sum[:])
	favorite := func(on bool) {
		b.handleEvent(&events.AppState{Index: []string{appstate.IndexFavoriteSticker, index}, SyncActionValue: &waSyncAction.SyncActionValue{StickerAction: &waSyncAction.StickerAction{IsFavorite: proto.Bool(on)}}})
	}
	favorite(true)
	all, err = b.Stickers(ctx)
	if err != nil || len(all) != 1 || !all[0].Favorite {
		t.Fatal("favorite sync", err, all)
	}
	favorite(false)
	b.handleEvent(&events.AppState{Index: []string{appstate.IndexRemoveRecentSticker, index}, SyncActionValue: &waSyncAction.SyncActionValue{RemoveRecentStickerAction: &waSyncAction.RemoveRecentStickerAction{LastStickerSentTS: &all[0].LastSent}}})
	all, err = b.Stickers(ctx)
	if err != nil || len(all) != 1 || all[0].Favorite || all[0].LastSent != 0 {
		t.Fatal("removal sync", err, all)
	}
	if _, err := b.StickerPath(ctx, "../path"); !errors.Is(err, model.ErrInvalid) {
		t.Fatal(err)
	}
}
