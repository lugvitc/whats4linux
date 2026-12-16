package backend

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// setLocalReadReceipts stores the local read-receipt setting as v (a bool,
// or any other value to model a wrong type; nil removes the key).
func setLocalReadReceipts(t *testing.T, v any) {
	t.Helper()
	if err := settings.Update(func(m map[string]any) {
		if v == nil {
			delete(m, keyReadReceipts)
		} else {
			m[keyReadReceipts] = v
		}
	}); err != nil {
		t.Fatal(err)
	}
}

// newStatusViewedBackend is a paired, connected backend (settings in a
// temp dir with no file: the read-receipt setting unknown) with statuses
// s1 and s2 from 555 and our own status.
func newStatusViewedBackend(t *testing.T) (*Backend, *fakeWA) {
	t.Helper()
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, fk := newPairedFake(t)
	b.now = func() time.Time { return t0.Add(time.Hour) }
	b.handleEvent(msgEvent(statusChatJID, "555@s.whatsapp.net", "s1", false, t0, text("one")))
	b.handleEvent(msgEvent(statusChatJID, "555@s.whatsapp.net", "s2", false, t0.Add(time.Minute), text("two")))
	b.handleEvent(msgEvent(statusChatJID, ownPN, "mine", true, t0, text("mine")))
	return b, fk
}

func receiptSummary(rs []fakeReceipt) []string {
	var out []string
	for _, r := range rs {
		out = append(out, fmt.Sprintf("%v %s %s %s", r.ids, r.chat, r.sender, r.rtype))
	}
	return out
}

func TestStatusViewFromLinkedDevice(t *testing.T) {
	b, fk := newStatusViewedBackend(t)
	defer b.Close()
	ctx := context.Background()
	drain(b)
	b.handleEvent(&events.Receipt{MessageSource: types.MessageSource{Chat: types.StatusBroadcastJID, IsFromMe: true},
		MessageIDs: []string{"s1"}, Type: types.ReceiptTypeReadSelf})
	if evs := drain(b); len(evs) != 1 || evs[0].Type != model.EventStatusViewed || !slices.Equal(evs[0].MessageIDs, []string{"s1"}) {
		t.Fatalf("linked-device status event %+v", evs)
	}
	gs, err := b.StatusUpdates(ctx)
	if err != nil || len(gs) != 1 || !slices.Equal(gs[0].Viewed, []string{"s1"}) {
		t.Fatalf("linked-device views %+v: %v", gs, err)
	}
	if err := b.MarkStatusViewed(ctx, "", "s1"); err != nil || len(fk.sentReceipts()) != 0 {
		t.Fatalf("viewed status sent another receipt: %v", err)
	}

	// A receipt can arrive before the matching status history.
	b.handleEvent(&events.Receipt{MessageSource: types.MessageSource{Chat: types.StatusBroadcastJID},
		MessageIDs: []string{"s3"}, Type: types.ReceiptTypeReadSelf})
	b.handleEvent(msgEvent(statusChatJID, "555@s.whatsapp.net", "s3", false, t0.Add(2*time.Minute), text("three")))
	gs, err = b.StatusUpdates(ctx)
	if err != nil || len(gs) != 1 || !slices.Equal(gs[0].Viewed, []string{"s1", "s3"}) {
		t.Fatalf("early linked-device view %+v: %v", gs, err)
	}
}

// The type is explicit and fails closed: "read" only when the stored
// setting is true. The fake MarkRead consults GetPrivacySettings like
// whatsmeow and gets the zero value of a failed fetch, so an implicit
// type would go out as "read".
func TestMarkStatusViewedReceiptType(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T)
		want  types.ReceiptType
	}{
		{"on", func(t *testing.T) { setLocalReadReceipts(t, true) }, types.ReceiptTypeRead},
		{"off", func(t *testing.T) { setLocalReadReceipts(t, false) }, types.ReceiptTypeReadSelf},
		{"missing key", func(t *testing.T) {}, types.ReceiptTypeReadSelf},
		{"removed key", func(t *testing.T) { setLocalReadReceipts(t, true); setLocalReadReceipts(t, nil) }, types.ReceiptTypeReadSelf},
		{"wrong type", func(t *testing.T) { setLocalReadReceipts(t, "yes") }, types.ReceiptTypeReadSelf},
		{"corrupt file", func(t *testing.T) {
			path := m6sTestSettings(t)
			if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
				t.Fatal(err)
			}
			settings.LoadSettings()
		}, types.ReceiptTypeReadSelf},
		{"empty file", func(t *testing.T) {
			path := m6sTestSettings(t)
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			settings.LoadSettings()
		}, types.ReceiptTypeReadSelf},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, fk := newStatusViewedBackend(t)
			c.setup(t)
			ctx := context.Background()
			if err := b.MarkStatusViewed(ctx, "555@s.whatsapp.net", "s1"); err != nil {
				t.Fatal(err)
			}
			wantR := []string{fmt.Sprintf("[s1] status@broadcast 555@s.whatsapp.net %s", c.want)}
			if got := receiptSummary(fk.sentReceipts()); !slices.Equal(got, wantR) {
				t.Fatalf("receipts %q, want %q", got, wantR)
			}
			if fk.privacyReads == 0 {
				t.Fatal("the fake did not model whatsmeow's privacy lookup")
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

// A successful privacy fetch stores the read-receipt value when the file
// has none (LoadSettings, and the sync after every connect), so receipts
// on become "read" once known; a server without the category stores
// nothing.
func TestReadReceiptsLearnedFromServer(t *testing.T) {
	for _, c := range []struct {
		name   string
		server types.PrivacySetting
		want   types.ReceiptType
		stored any
	}{
		{"on", types.PrivacySettingAll, types.ReceiptTypeRead, true},
		{"off", types.PrivacySettingNone, types.ReceiptTypeReadSelf, false},
		{"unreported", "", types.ReceiptTypeReadSelf, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, fk := newStatusViewedBackend(t)
			pw := newPrivacyWA(fk)
			pw.p.ReadReceipts = c.server
			setClient(b, pw)
			if _, err := b.LoadSettings(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := settings.Snapshot()[keyReadReceipts]; got != c.stored {
				t.Fatalf("stored %v, want %v", got, c.stored)
			}
			if err := b.MarkStatusViewed(context.Background(), "", "s1"); err != nil {
				t.Fatal(err)
			}
			if rs := fk.sentReceipts(); len(rs) != 1 || rs[0].rtype != c.want {
				t.Fatalf("receipts %q", receiptSummary(rs))
			}
		})
	}
	// The sync runs by itself after a connect.
	b, fk := newStatusViewedBackend(t)
	pw := newPrivacyWA(fk)
	setClient(b, pw)
	b.handleEvent(&events.Connected{})
	waitFor(t, func() bool { v, ok := settings.Snapshot()[keyReadReceipts].(bool); return ok && v })
}

// Saving other settings never stores the default of an unknown
// read-receipt setting; turning receipts off stores false.
func TestSaveSettingsKeepsReadReceiptsUnknown(t *testing.T) {
	b, fk := newStatusViewedBackend(t)
	setClient(b, newPrivacyWA(fk))
	ctx := context.Background()
	s, err := b.LoadSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// LoadSettings learned "all" from the server: forget it again (a sync
	// that failed).
	setLocalReadReceipts(t, nil)
	s.ReadReceipts = true
	s.Theme = "dark"
	if err := b.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	if _, ok := settings.Snapshot()[keyReadReceipts]; ok {
		t.Fatal("the default read-receipt value was stored")
	}
	s.ReadReceipts = false
	if err := b.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	if v, ok := settings.Snapshot()[keyReadReceipts].(bool); !ok || v {
		t.Fatalf("turned off: %v %v", v, ok)
	}
}

// Chat read receipts fail closed too.
func TestChatReadReceiptsFailClosed(t *testing.T) {
	b, fk := newStatusViewedBackend(t)
	ctx := context.Background()
	b.handleEvent(msgEvent(dm, dm, "c1", false, t0, text("a")))
	b.handleEvent(msgEvent(dm, dm, "c2", false, t0, text("b")))
	if err := b.MarkRead(ctx, dm, []string{"c1"}); err != nil {
		t.Fatal(err)
	}
	setLocalReadReceipts(t, true)
	if err := b.MarkRead(ctx, dm, []string{"c2"}); err != nil {
		t.Fatal(err)
	}
	rs := fk.sentReceipts()
	if len(rs) != 2 || rs[0].rtype != types.ReceiptTypeReadSelf || rs[1].rtype != types.ReceiptTypeRead {
		t.Fatalf("receipts %q", receiptSummary(rs))
	}
}

// A concurrent toggle never lets a receipt disagree with the setting in
// force while it is sent (settingsSvcMu spans the type and the send).
func TestStatusReceiptConcurrentToggle(t *testing.T) {
	b, fk := newStatusViewedBackend(t)
	pw := newPrivacyWA(fk)
	setClient(b, pw)
	ctx := context.Background()
	s, err := b.LoadSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const n = 40
	for i := range n {
		b.handleEvent(msgEvent(statusChatJID, "555@s.whatsapp.net", fmt.Sprint("t", i), false, t0, text("x")))
	}
	var mismatches atomic.Int32
	fk.mu.Lock()
	fk.onReceipt = func(final types.ReceiptType) {
		time.Sleep(time.Millisecond) // widen the window
		if (final == types.ReceiptTypeRead) != readReceiptsKnownOn() {
			mismatches.Add(1)
		}
	}
	fk.mu.Unlock()
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for on := false; ; on = !on {
			select {
			case <-stop:
				return
			default:
			}
			s.ReadReceipts = on
			if err := b.SaveSettings(ctx, s); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	for i := range n {
		if err := b.MarkStatusViewed(ctx, "", fmt.Sprint("t", i)); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
	if m := mismatches.Load(); m != 0 {
		t.Fatalf("%d receipts disagreed with the setting", m)
	}
	if len(fk.sentReceipts()) != n {
		t.Fatalf("%d receipts", len(fk.sentReceipts()))
	}
}

// The receipt answers in the addressing the status arrived in.
func TestStatusReceiptAddressing(t *testing.T) {
	b, fk := newStatusViewedBackend(t)
	setLocalReadReceipts(t, true)
	ctx := context.Background()
	// LID-addressed (the fake LID map: 111@lid ↔ 999@s.whatsapp.net).
	b.handleEvent(msgEvent(statusChatJID, "111@lid", "l1", false, t0, text("lid")))
	m, err := b.st().Message(statusChatJID, "l1")
	if err != nil || m.SenderID != "999@s.whatsapp.net" {
		t.Fatalf("stored sender %q %v", m.SenderID, err)
	}
	// A poster from before the LID→PN merge still matches.
	if err := b.MarkStatusViewed(ctx, "111@lid", "l1"); err != nil {
		t.Fatal(err)
	}
	// PN-addressed.
	if err := b.MarkStatusViewed(ctx, "555@s.whatsapp.net", "s1"); err != nil {
		t.Fatal(err)
	}
	// No addressing recorded (stored before schema v5): the stored sender.
	b.handleEvent(msgEvent(statusChatJID, "111@lid", "l2", false, t0, text("lid")))
	if _, err := b.st().PruneStatusMeta(t0.Add(48 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := b.MarkStatusViewed(ctx, "", "l2"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"[l1] status@broadcast 111@lid read",
		"[s1] status@broadcast 555@s.whatsapp.net read",
		"[l2] status@broadcast 999@s.whatsapp.net read",
	}
	if got := receiptSummary(fk.sentReceipts()); !slices.Equal(got, want) {
		t.Fatalf("receipts %q", got)
	}
	// Another account's poster is refused.
	if err := b.MarkStatusViewed(ctx, "555@s.whatsapp.net", "l1"); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("wrong poster: %v", err)
	}
}

func TestMarkStatusViewedRules(t *testing.T) {
	b, fk := newStatusViewedBackend(t)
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
	if err := b.MarkStatusViewed(ctx, "not a jid@@", "s1"); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("bad poster: %v", err)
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

	// Cancelled context; closed.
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

func TestOwnStatusViewerReceipts(t *testing.T) {
	b, _ := newStatusViewedBackend(t)
	defer b.Close()
	who := types.NewJID("555", types.DefaultUserServer)
	b.handleEvent(&events.Receipt{MessageSource: types.MessageSource{Chat: types.StatusBroadcastJID, Sender: who}, Type: types.ReceiptTypeRead, Timestamp: t0.Add(time.Minute), MessageIDs: []string{"mine"}})
	info, err := b.MessageInfoOf(context.Background(), statusChatJID, "mine")
	if err != nil || len(info.Recipients) != 1 || info.Recipients[0].JID != who.String() || info.Recipients[0].ReadAt.IsZero() {
		t.Fatalf("viewers %v: %v", info.Recipients, err)
	}
}
