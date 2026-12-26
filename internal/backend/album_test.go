package backend

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

func albumPhoto(t *testing.T) model.AlbumItem {
	p := upFile(t, t.TempDir(), "screenshot.png", encodePNG(t, image.NewRGBA(image.Rect(0, 0, 680, 261))))
	return model.AlbumItem{Context: context.Background(), Attachment: model.Attachment{Kind: model.KindImage, Path: p}}
}

func TestAlbumWireAndHistory(t *testing.T) {
	b, fk, cap := newUploadBackend(t)
	photo := albumPhoto(t)
	last := photo
	last.Attachment.Caption = "test"
	var ids []string
	send := fk.send
	fk.send = func(ctx context.Context, chat types.JID, msg *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		ids = append(ids, extra.ID)
		return send(ctx, chat, msg, extra)
	}
	res := b.SendAlbum(context.Background(), mchat, []model.AlbumItem{photo, photo, last}, model.SendOptions{})
	if len(cap.sent) != 4 || len(res) != 3 {
		t.Fatalf("album: sent %d results %+v", len(cap.sent), res)
	}
	parent := cap.sent[0].GetAlbumMessage()
	if parent.GetExpectedImageCount() != 3 || parent.GetExpectedVideoCount() != 0 || ids[0] == "" {
		t.Fatalf("header %v", parent)
	}
	if storedCount(t, b, mchat) != 3 {
		t.Fatal("header leaked into timeline")
	}
	for i, r := range res {
		if r.Err != nil || r.Message.ID != ids[i+1] || r.Message.Media == nil || r.Message.Media.AlbumID != ids[0] || r.Message.Media.State != model.MediaReady {
			t.Fatalf("child %d %v %+v", i, r.Err, r.Message.Media)
		}
		wire, err := proto.Marshal(cap.sent[i+1])
		if err != nil {
			t.Fatal(err)
		}
		var msg waE2E.Message
		if err = proto.Unmarshal(wire, &msg); err != nil {
			t.Fatal(err)
		}
		a := msg.GetMessageContextInfo().GetMessageAssociation()
		k := a.GetParentMessageKey()
		if a.GetAssociationType() != waE2E.MessageAssociation_MEDIA_ALBUM || !k.GetFromMe() || k.GetRemoteJID() != mchat || k.GetID() != ids[0] {
			t.Fatalf("association %v", a)
		}
		thumb := msg.GetImageMessage().GetJPEGThumbnail()
		img, err := jpeg.Decode(bytes.NewReader(thumb))
		if err != nil || !bytes.HasPrefix(thumb, []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00")) || img.Bounds().Dx() > 96 || img.Bounds().Dy() > 40 {
			t.Fatalf("preview bytes=%d err=%v", len(thumb), err)
		}
		if (i == 2) != (msg.GetImageMessage().GetCaption() == "test") {
			t.Fatalf("caption at %d", i)
		}
		md, err := b.st().Media(mchat, r.Message.ID)
		if err != nil || md.AlbumID != ids[0] {
			t.Fatal("album missing in history")
		}
		// History keeps the sharp preview of the upload, not the wire's.
		if kept, err := jpeg.DecodeConfig(bytes.NewReader(md.Thumbnail)); err != nil || kept.Width != 320 {
			t.Fatalf("kept preview %+v, %v", kept, err)
		}
		if _, err := os.Stat(r.Message.Media.LocalPath); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAlbumHeaderFailure(t *testing.T) {
	b, fk, _ := newUploadBackend(t)
	photo := albumPhoto(t)
	failed := errors.New("album rejected")
	sends := 0
	fk.send = func(_ context.Context, _ types.JID, msg *waE2E.Message, _ whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		sends++
		if msg.GetAlbumMessage() == nil {
			t.Fatal("sent a child after the album was rejected")
		}
		return whatsmeow.SendResponse{}, failed
	}
	res := b.SendAlbum(context.Background(), mchat, []model.AlbumItem{photo, photo}, model.SendOptions{})
	if sends != 1 || storedCount(t, b, mchat) != 0 || len(res) != 2 || !errors.Is(res[0].Err, failed) || !errors.Is(res[1].Err, failed) {
		t.Fatalf("sends=%d results=%+v", sends, res)
	}
}

func TestAlbumPartialAndCancelled(t *testing.T) {
	b, _, cap := newUploadBackend(t)
	photo := albumPhoto(t)
	cancelled := photo
	cancelled.Context = model.WithUpload(cancelled.Context, new(rejectUpload))
	missing := photo
	missing.Attachment.Path += "-missing"
	video := model.AlbumItem{Context: context.Background(), Attachment: model.Attachment{Kind: model.KindVideo, Path: upFile(t, t.TempDir(), "x.mp4", testMP4("mp42"))}}
	res := b.SendAlbum(context.Background(), mchat, []model.AlbumItem{photo, missing, cancelled, video}, model.SendOptions{})
	if len(cap.sent) != 3 || res[0].Err != nil || res[1].Err == nil || !errors.Is(res[2].Err, context.Canceled) || res[3].Err != nil {
		t.Fatalf("%d sent: %+v", len(cap.sent), res)
	}
	h := cap.sent[0].GetAlbumMessage()
	if h.GetExpectedImageCount() != 1 || h.GetExpectedVideoCount() != 1 {
		t.Fatal("wrong album counts")
	}
	res = b.SendAlbum(context.Background(), mchat, []model.AlbumItem{photo, cancelled}, model.SendOptions{})
	if len(cap.sent) != 4 || res[0].Err != nil || cap.sent[3].GetImageMessage() == nil || cap.sent[3].GetMessageContextInfo().GetMessageAssociation() != nil {
		t.Fatal("single survivor not standalone")
	}
}

type failedUpload struct {
	rejectUpload
	errs []error
}

func (o *failedUpload) Fail(err error)        { o.errs = append(o.errs, err) }
func (o *failedUpload) BeginSend(string) bool { return true }

// The owner of a file that an album goes on without hears so before the
// others are sent, once, and not when it cancelled the file itself.
func TestAlbumReportsFailedFiles(t *testing.T) {
	b, _, cap := newUploadBackend(t)
	watched := func(it model.AlbumItem) (model.AlbumItem, *failedUpload) {
		o := new(failedUpload)
		it.Context = model.WithUpload(context.Background(), o)
		return it, o
	}
	good, goodSeen := watched(albumPhoto(t))
	missing, missingSeen := watched(albumPhoto(t))
	missing.Attachment.Path += "-missing"
	document, documentSeen := watched(albumPhoto(t))
	document.Attachment.Kind = model.KindDocument
	stopped, stoppedSeen := watched(albumPhoto(t))
	ctx, cancel := context.WithCancel(stopped.Context)
	cancel()
	stopped.Context = ctx
	bare := missing
	bare.Context = context.Background() // nobody listens
	res := b.SendAlbum(context.Background(), mchat, []model.AlbumItem{missing, document, stopped, bare, good}, model.SendOptions{})
	if len(cap.sent) != 1 || len(goodSeen.errs) != 0 || len(stoppedSeen.errs) != 0 || len(missingSeen.errs) != 1 || len(documentSeen.errs) != 1 || !errors.Is(documentSeen.errs[0], model.ErrInvalid) {
		t.Fatalf("%d sent, told %v %v %v %v", len(cap.sent), goodSeen.errs, stoppedSeen.errs, missingSeen.errs, documentSeen.errs)
	}
	for i, r := range res[:4] {
		if r.Err == nil {
			t.Errorf("file %d has no error", i)
		}
	}
}
