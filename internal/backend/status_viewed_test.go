package backend

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	"go.mau.fi/whatsmeow/types"
)

// privacyFailWA is a fake client whose privacy fetch always fails (as
// whatsmeow's GetPrivacySettings would, returning a zero value): the
// receipt type must not depend on it.
type privacyFailWA struct {
	*fakeWA
	fetches atomic.Int32
}

func (p *privacyFailWA) TryFetchPrivacySettings(context.Context, bool) (*types.PrivacySettings, error) {
	p.fetches.Add(1)
	return nil, errors.New("privacy fetch failed")
}

func (p *privacyFailWA) SetPrivacySetting(context.Context, types.PrivacySettingType, types.PrivacySetting) (types.PrivacySettings, error) {
	return types.PrivacySettings{}, errors.New("no")
}

// setLocalReadReceipts saves the local read-receipt setting.
func setLocalReadReceipts(t *testing.T, on bool) {
	t.Helper()
	s := model.DefaultSettings()
	s.ReadReceipts = on
	if err := settings.SaveSettings(settingsToMap(nil, s)); err != nil {
		t.Fatal(err)
	}
	if got := settingsFromMap(settings.Snapshot()).ReadReceipts; got != on {
		t.Fatalf("setting not applied: %v", got)
	}
}

// newStatusViewedBackend is a paired, connected backend with statuses s1
// and s2 from 555 and our own status, on a client whose privacy fetch
// fails.
func newStatusViewedBackend(t *testing.T) (*Backend, *fakeWA, *privacyFailWA) {
	t.Helper()
	m6sTestSettings(t)
	b, fk := newPairedFake(t)
	b.now = func() time.Time { return t0.Add(time.Hour) }
	b.handleEvent(msgEvent(statusChatJID, "555@s.whatsapp.net", "s1", false, t0, text("one")))
	b.handleEvent(msgEvent(statusChatJID, "555@s.whatsapp.net", "s2", false, t0.Add(time.Minute), text("two")))
	b.handleEvent(msgEvent(statusChatJID, ownPN, "mine", true, t0, text("mine")))
	pf := &privacyFailWA{fakeWA: fk}
	setClient(b, pf)
	return b, fk, pf
}

func receiptSummary(rs []fakeReceipt) []string {
	var out []string
	for _, r := range rs {
		out = append(out, fmt.Sprintf("%v %s %s %v", r.ids, r.chat, r.sender, r.rtypes))
	}
	return out
}

func TestMarkStatusViewedReceiptType(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprint("readReceipts=", on), func(t *testing.T) {
			b, fk, pf := newStatusViewedBackend(t)
			setLocalReadReceipts(t, on)
			ctx := context.Background()
			if err := b.MarkStatusViewed(ctx, "555@s.whatsapp.net", "s1"); err != nil {
				t.Fatal(err)
			}
			want := "read-self"
			if on {
				want = "read"
			}
			// Explicit type, to status@broadcast, participant = poster.
			wantR := []string{fmt.Sprintf("[s1] status@broadcast 555@s.whatsapp.net [%s]", want)}
			if got := receiptSummary(fk.sentReceipts()); !slices.Equal(got, wantR) {
				t.Fatalf("receipts %q, want %q", got, wantR)
			}
			if pf.fetches.Load() != 0 {
				t.Fatal("the receipt type consulted the server's privacy settings")
			}
			// Once per update and session.
			if err := b.MarkStatusViewed(ctx, "555@s.whatsapp.net", "s1"); err != nil {
				t.Fatal(err)
			}
			if n := len(fk.sentReceipts()); n != 1 {
				t.Fatalf("%d receipts after a second view", n)
			}
		})
	}
}

func TestMarkStatusViewedRules(t *testing.T) {
	b, fk, _ := newStatusViewedBackend(t)
	setLocalReadReceipts(t, true)
	ctx := context.Background()

	// Our own status: recorded, never a receipt.
	if err := b.MarkStatusViewed(ctx, ownPN, "mine"); err != nil {
		t.Fatal(err)
	}
	if n := len(fk.sentReceipts()); n != 0 {
		t.Fatalf("own status got %d receipts", n)
	}
	// Bad input.
	if err := b.MarkStatusViewed(ctx, "555@s.whatsapp.net", ""); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("empty id: %v", err)
	}
	if err := b.MarkStatusViewed(ctx, "999@s.whatsapp.net", "s1"); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("wrong poster: %v", err)
	}
	if err := b.MarkStatusViewed(ctx, "555@s.whatsapp.net", "nope"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown status: %v", err)
	}
	if n := len(fk.sentReceipts()); n != 0 {
		t.Fatalf("bad input sent %d receipts", n)
	}

	// Offline: nothing sent, an error; once connected a later view sends.
	fk.setConnected(false)
	if err := b.MarkStatusViewed(ctx, "", "s1"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("offline: %v", err)
	}
	fk.setConnected(true)
	// A failed send is returned; the next view retries, then never again.
	fails := 1
	fk.markRead = func(context.Context, []types.MessageID, types.JID, types.JID) error {
		if fails > 0 {
			fails--
			return errors.New("send failed")
		}
		return nil
	}
	if err := b.MarkStatusViewed(ctx, "", "s1"); err == nil {
		t.Fatal("send error swallowed")
	}
	for range 3 {
		if err := b.MarkStatusViewed(ctx, "555@s.whatsapp.net", "s1"); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(fk.sentReceipts()); n != 2 { // the failed one and the retry
		t.Fatalf("%d receipts, want 2", n)
	}

	// StatusUpdates reports what was viewed (s1, not s2; own statuses are
	// not listed).
	gs, err := b.StatusUpdates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(gs) != 1 || !slices.Equal(gs[0].Viewed, []string{"s1"}) {
		t.Fatalf("groups %+v", gs)
	}
	if err := b.MarkStatusViewed(ctx, "", "s2"); err != nil {
		t.Fatal(err)
	}
	if gs, _ := b.StatusUpdates(ctx); !slices.Equal(gs[0].Viewed, []string{"s1", "s2"}) {
		t.Fatalf("viewed %v", gs[0].Viewed)
	}

	// Logged out: ErrNotReady; closed: ErrClosed; cancelled context.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := b.MarkStatusViewed(cctx, "", "s2"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	_ = b.Close()
	if err := b.MarkStatusViewed(ctx, "", "s2"); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestMarkStatusViewedNotPaired(t *testing.T) {
	m6sTestSettings(t)
	b, _ := newTestBackend(t)
	b.now = func() time.Time { return t0.Add(time.Hour) }
	b.handleEvent(msgEvent(statusChatJID, "555@s.whatsapp.net", "s1", false, t0, text("one")))
	err := b.MarkStatusViewed(context.Background(), "", "s1")
	if !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired: %v", err)
	}
}

func TestStatusViewedCap(t *testing.T) {
	v := newStatusViewed()
	if !v.view("a") || v.view("a") {
		t.Fatal("claim once")
	}
	v.release("a")
	if !v.view("a") {
		t.Fatal("released claim")
	}
	for i := range statusSeenCap {
		v.view(fmt.Sprint(i))
	}
	if v.viewed["a"] || v.sent["a"] || len(v.viewed) != statusSeenCap || len(v.order) != statusSeenCap {
		t.Fatalf("cap: %d %d", len(v.viewed), len(v.order))
	}
	if got := v.viewedOf([]model.Message{{ID: "0"}, {ID: "a"}, {ID: "5"}}); !slices.Equal(got, []string{"0", "5"}) {
		t.Fatalf("viewedOf %v", got)
	}
}
