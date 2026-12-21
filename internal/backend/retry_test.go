package backend

import (
	"context"
	"errors"
	"image"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	wasocket "go.mau.fi/whatsmeow/socket"
	"go.mau.fi/whatsmeow/types"
)

func TestRetryUnconfirmedUsesSameID(t *testing.T) {
	b, fk := newPairedFake(t)
	var firstID string
	fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		if firstID == "" {
			firstID = extra.ID
			return whatsmeow.SendResponse{}, wasocket.ErrSocketClosed
		}
		if extra.ID != firstID {
			t.Fatalf("retry changed ID: %s to %s", firstID, extra.ID)
		}
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: t0}, nil
	}
	m, err := b.SendText(context.Background(), dm, "hello")
	if !errors.Is(err, model.ErrUnconfirmed) || m.Status != model.StatusUnconfirmed {
		t.Fatalf("initial send: %+v %v", m, err)
	}
	if err := b.RetryMessage(context.Background(), dm, m.ID); err != nil {
		t.Fatal(err)
	}
	if got := mustMsg(t, b, dm, m.ID); got.Status != model.StatusSent {
		t.Fatalf("retry status: %v", got.Status)
	}
}

func TestRetryFailedForwardSameID(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	seedRow(t, b, theirRow("original", "forward me"))
	var calls int
	var firstID string
	g.fakeWA.send = func(ctx context.Context, to types.JID, msg *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		calls++
		if to.String() != fwdC || msg.GetExtendedTextMessage().GetContextInfo().GetForwardingScore() != 1 {
			t.Fatalf("wrong target or changed score %v %v", to, msg)
		}
		if calls == 1 {
			firstID = extra.ID
			return whatsmeow.SendResponse{}, errors.New("offline")
		}
		if extra.ID != firstID {
			t.Fatalf("retry changed ID %s", extra.ID)
		}
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: t0}, nil
	}
	ctx := context.Background()
	if _, err := b.ForwardMessage(ctx, actDM, "original", []string{fwdC}); err == nil || firstID == "" {
		t.Fatal("expected failed forward")
	}
	if err := b.RetryMessage(ctx, fwdC, firstID); err != nil {
		t.Fatal(err)
	}
	if err := b.RetryMessage(ctx, fwdC, firstID); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatal("allowed duplicate", err)
	}
	rows, err := b.st().Messages(fwdC, 5, nil)
	if err != nil || calls != 2 || len(rows) != 1 || rows[0].Status != model.StatusSent {
		t.Fatalf("rows %+v err %v", rows, err)
	}
}

type rejectUpload struct {
	preview []byte
	id      string
}

func (o *rejectUpload) Preview(data []byte)      { o.preview = data }
func (o *rejectUpload) Progress(int)             {}
func (o *rejectUpload) BeginSend(id string) bool { o.id = id; return false }

func TestUploadCancelledAtHandoff(t *testing.T) {
	b, _, capture := newUploadBackend(t)
	file := upFile(t, t.TempDir(), "a.png", encodePNG(t, image.NewRGBA(image.Rect(0, 0, 32, 32))))
	o := new(rejectUpload)
	_, err := b.SendMedia(model.WithUpload(context.Background(), o), mchat, model.Attachment{Kind: model.KindImage, Path: file}, model.SendOptions{})
	if !errors.Is(err, context.Canceled) || len(o.preview) == 0 || o.id == "" || len(capture.sent) != 0 || storedCount(t, b, mchat) != 0 {
		t.Fatalf("bad handoff %v", err)
	}
}

func TestRetryUploadedPhoto(t *testing.T) {
	b, fk, cap := newUploadBackend(t)
	path := upFile(t, t.TempDir(), "a.png", encodePNG(t, image.NewRGBA(image.Rect(0, 0, 32, 32))))
	orig := fk.send
	fk.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{}, errors.New("failed")
	}
	ctx := context.Background()
	m, err := b.SendMedia(ctx, mchat, model.Attachment{Kind: model.KindImage, Path: path, Caption: "caption"}, model.SendOptions{})
	if err == nil || m.Status != model.StatusFailed {
		t.Fatal("expected failure")
	}
	fk.send = orig
	if err = b.RetryMessage(ctx, mchat, m.ID); err != nil {
		t.Fatal(err)
	}
	if len(cap.sizes) != 1 || len(cap.sent) != 1 || storedCount(t, b, mchat) != 1 {
		t.Fatal("retry uploaded or inserted a duplicate")
	}
	img := cap.sent[0].GetImageMessage()
	if img.GetCaption() != "caption" || len(img.GetJPEGThumbnail()) == 0 {
		t.Fatal("lost photo metadata")
	}
}
