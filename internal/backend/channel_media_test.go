package backend

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
)

const testChannel = "120363000000000009@newsletter"

// Channel media is not encrypted: it comes without a key. It loads like
// any other and is not called expired.
func TestChannelMediaLoads(t *testing.T) {
	b, fc := newMediaBackend(t)
	ctx := context.Background()
	png, clip := testPNG(t, 2, 2), bytes.Repeat([]byte("v"), 50)
	fc.script("/m1/v/photo", png)
	fc.script("/m1/v/clip", clip)
	fc.fail("/m1/v/old", whatsmeow.ErrMediaDownloadFailedWith403)
	sum := func(data []byte) []byte { s := sha256.Sum256(data); return s[:] }
	b.handleEvent(msgEvent(testChannel, testChannel, "photo", false, t0, &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		DirectPath: proto.String("/m1/v/photo"), Mimetype: proto.String("image/png"), FileSHA256: sum(png), FileLength: proto.Uint64(uint64(len(png)))}}))
	b.handleEvent(msgEvent(testChannel, testChannel, "clip", false, t0, &waE2E.Message{VideoMessage: &waE2E.VideoMessage{
		DirectPath: proto.String("/m1/v/clip"), Mimetype: proto.String("video/mp4"), FileSHA256: sum(clip), FileLength: proto.Uint64(50), Seconds: proto.Uint32(3)}}))
	b.handleEvent(msgEvent(testChannel, testChannel, "old", false, t0, &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		DirectPath: proto.String("/m1/v/old"), Mimetype: proto.String("image/png"), FileSHA256: sha32(9)}}))
	states := func() map[string]model.MediaState {
		msgs, err := b.FetchMessages(ctx, testChannel, 10, nil)
		if err != nil || len(msgs) != 3 {
			t.Fatalf("%d messages: %v", len(msgs), err)
		}
		out := map[string]model.MediaState{}
		for _, m := range msgs {
			out[m.ID] = m.Media.State
		}
		return out
	}
	for id, st := range states() {
		if st != model.MediaRemote {
			t.Errorf("%s: state %v before the download", id, st)
		}
	}
	for _, id := range []string{"photo", "clip"} {
		if md, err := b.FetchMedia(ctx, testChannel, id); err != nil || md.State != model.MediaReady || !exists(md.LocalPath) {
			t.Errorf("%s: %+v %v", id, md, err)
		}
	}
	fc.mu.Lock()
	for path, ref := range fc.refs {
		if ref.enc != nil || ref.key != nil || len(ref.sum) != sha256.Size {
			t.Errorf("%s: asked for as encrypted media: %+v", path, ref)
		}
	}
	fc.mu.Unlock()
	// Refused by the server: this one is gone.
	if _, err := b.FetchMedia(ctx, testChannel, "old"); !errors.Is(err, model.ErrExpired) {
		t.Errorf("old: %v", err)
	}
	if st := states(); st["photo"] != model.MediaReady || st["clip"] != model.MediaReady || st["old"] != model.MediaExpired {
		t.Errorf("states %v", st)
	}
}

func seedChannelMedia(t *testing.T, b *Backend, id string, kind model.MessageKind, plain []byte) {
	t.Helper()
	seedRow(t, b, model.Message{ID: id, ChatID: testChannel, SenderID: testChannel, At: t0.Add(-time.Hour), Kind: kind, Status: model.StatusRead})
	sum := sha256.Sum256(plain)
	md := store.Media{Type: int(mediaTypeOf(kind)), DirectPath: "/m1/v/" + id, Mimetype: "image/webp", FileSHA256: sum[:], FileLength: int64(len(plain))}
	if err := b.st().SaveMedia(testChannel, id, md); err != nil {
		t.Fatal(err)
	}
}

// Others expect encrypted media: a photo forwarded from a channel is
// uploaded again, however new it is.
func TestForwardChannelMedia(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	io := fakeMediaIO(g, []byte("plain"), nil, nil)
	seedChannelMedia(t, b, "img", model.KindImage, []byte("plain"))
	if _, err := b.ForwardMessage(context.Background(), testChannel, "img", []string{fwdB}); err != nil {
		t.Fatal(err)
	}
	img := sends.last(t).msg.GetImageMessage()
	if img.GetDirectPath() != "/v/new" || string(img.GetMediaKey()) != "newkey" || string(img.GetFileEncSHA256()) != "newenc" {
		t.Fatalf("sent %v", img)
	}
	if d, u := io.counts(); d != 1 || u != 1 {
		t.Fatalf("%d downloads, %d uploads", d, u)
	}
	// Without a path there is nothing to forward.
	seedRow(t, b, model.Message{ID: "gone", ChatID: testChannel, SenderID: testChannel, At: t0, Kind: model.KindImage, Status: model.StatusRead})
	if err := b.st().SaveMedia(testChannel, "gone", store.Media{Type: int(mtypes.MediaTypeImage), FileSHA256: sha32(1)}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ForwardMessage(context.Background(), testChannel, "gone", []string{fwdB}); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("without a path: %v", err)
	}
}

// A sticker seen in a channel can be sent from the sticker picker.
func TestStickerFromChannel(t *testing.T) {
	b, fk, _ := newUploadBackend(t)
	data := webpStill()
	sum := sha256.Sum256(data)
	seedChannelMedia(t, b, "stk", model.KindSticker, data)
	fk.download = func(_ context.Context, m whatsmeow.DownloadableMessage) ([]byte, error) {
		if m.GetDirectPath() != "/m1/v/stk" || m.GetMediaKey() != nil || m.GetFileEncSHA256() != nil {
			t.Errorf("asked for %q with key %v", m.GetDirectPath(), m.GetMediaKey())
		}
		return data, nil
	}
	if path, err := b.StickerPath(context.Background(), hex.EncodeToString(sum[:])); err != nil || !exists(path) {
		t.Fatalf("%q %v", path, err)
	}
}
