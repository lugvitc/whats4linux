package backend

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestReportChat(t *testing.T) {
	ctx := context.Background()
	b, fk := newPairedFake(t)
	b.handleEvent(msgEvent(dm, dm, "r1", false, t0, text("spam")))
	b.handleEvent(msgEvent(group, dm, "r2", false, t0, text("spam")))
	b.handleEvent(msgEvent(blkPN, blkPN, "r3", false, t0, text("spam")))
	for _, chat := range []string{dm, group, blkLID} {
		if err := b.ReportChat(ctx, chat); !errors.Is(err, model.ErrUnsupported) {
			t.Fatalf("%s: %v", chat, err)
		}
	}
	if n := fk.count("SendMessage"); n != 0 {
		t.Fatalf("report sent %d messages", n)
	}
}

func TestReportChatInvalid(t *testing.T) {
	ctx := context.Background()
	b, _ := newPairedFake(t)
	for _, s := range []string{"", "x@@", "1@newsletter", "status@broadcast", "1@broadcast", "@g.us",
		strings.Repeat("1", 10<<10) + "@g.us"} {
		if err := b.ReportChat(ctx, s); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%.40q: %v", s, err)
		}
	}
	if err := b.ReportChat(ctx, "42@s.whatsapp.net"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown chat: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := b.ReportChat(cctx, dm); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	breakStore(t, b)
	if err := b.ReportChat(ctx, dm); err == nil || errors.Is(err, model.ErrUnsupported) || errors.Is(err, model.ErrNotFound) {
		t.Fatalf("broken store: %v", err)
	}
	_ = b.Close()
	if err := b.ReportChat(ctx, dm); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}
