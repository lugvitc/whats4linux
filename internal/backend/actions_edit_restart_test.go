package backend

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
)

func TestEditInterruptedByCloseResumesAfterRestart(t *testing.T) {
	dir := t.TempDir()
	open := func(fk *fakeWA) *Backend {
		t.Helper()
		b, err := newBackendWithClient(Options{ConfigDir: filepath.Join(dir, "config"), CacheDir: filepath.Join(dir, "cache"), Log: waLog.Noop}, fk)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	fk := newFakeWA().pair()
	fk.setConnected(false)
	b := open(fk)
	old := ownRow(actDM, "edit-on-close", time.Now().Add(-time.Minute), "old")
	old.Entities = []model.Entity{{Type: textfmt.Italic, Offset: 0, Length: 3}}
	seedRow(t, b, old)
	fk.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{}, whatsmeow.ErrNotConnected
	}
	if _, err := b.EditMessage(context.Background(), actDM, "edit-on-close", "new"); !errors.Is(err, model.ErrUnconfirmed) {
		t.Fatalf("initial edit: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}

	fk = newFakeWA().pair()
	fk.setConnected(false)
	b = open(fk)
	defer b.Close()
	if m, err := b.st().Message(actDM, "edit-on-close"); err != nil || m.Text != "old" || m.Edited || len(m.Entities) != 1 || m.Entities[0].Type != textfmt.Italic {
		t.Fatalf("interrupted edit displayed as sent: %+v %v", m, err)
	}
	var sends int
	fk.send = func(_ context.Context, to types.JID, msg *waE2E.Message, _ whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		sends++
		if to.String() != actDM || msg.GetEditedMessage() == nil {
			t.Fatalf("wrong replay: %s %+v", to, msg)
		}
		return whatsmeow.SendResponse{}, nil
	}
	fk.setConnected(true)
	b.resendEdits()
	if m, err := b.st().Message(actDM, "edit-on-close"); err != nil || m.Text != "new" || !m.Edited || sends != 1 {
		t.Fatalf("edit not recovered: %+v, sends %d, err %v", m, sends, err)
	}
	if _, err := b.st().PendingEdit(actDM, "edit-on-close"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("sent edit still queued: %v", err)
	}
}
