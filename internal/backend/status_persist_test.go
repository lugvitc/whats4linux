package backend

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

// openStatusBackend opens a paired, connected backend on dir (reopening the
// same dir models a restart).
func openStatusBackend(t *testing.T, dir string) (*Backend, *fakeWA) {
	t.Helper()
	fk := newFakeWA().pair()
	fk.setConnected(true)
	b, err := newBackendWithClient(Options{ConfigDir: filepath.Join(dir, "config"), CacheDir: filepath.Join(dir, "cache"), Log: waLog.Noop}, fk)
	if err != nil {
		t.Fatal(err)
	}
	b.lids = newFakeLIDs("111", "999")
	b.now = func() time.Time { return t0.Add(time.Hour) }
	return b, fk
}

// M5 integration (schema v5): viewed updates and the received addressing
// survive a restart: the rings stay grey and a store-only status is
// answered in the addressing it arrived in.
func TestStatusViewsPersistAcrossRestart(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	setLocalReadReceipts(t, true)
	dir := t.TempDir()
	b, _ := openStatusBackend(t, dir)
	ctx := context.Background()
	b.handleEvent(msgEvent(statusChatJID, "555@s.whatsapp.net", "s1", false, t0, text("one")))
	b.handleEvent(msgEvent(statusChatJID, "555@s.whatsapp.net", "s2", false, t0.Add(time.Minute), text("two")))
	b.handleEvent(msgEvent(statusChatJID, "111@lid", "l1", false, t0, text("lid")))
	if err := b.MarkStatusViewed(ctx, "", "s1"); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}

	b2, fk2 := openStatusBackend(t, dir)
	defer b2.Close()
	gs, err := b2.StatusUpdates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	viewed := map[string][]string{}
	for _, g := range gs {
		viewed[g.SenderID] = g.Viewed
	}
	if !slices.Equal(viewed["555@s.whatsapp.net"], []string{"s1"}) || len(viewed["999@s.whatsapp.net"]) != 0 {
		t.Fatalf("viewed after restart %v", viewed)
	}
	// Known only from the store now: still answered as 111@lid.
	if err := b2.MarkStatusViewed(ctx, "", "l1"); err != nil {
		t.Fatal(err)
	}
	if got := receiptSummary(fk2.sentReceipts()); !slices.Equal(got, []string{"[l1] status@broadcast 111@lid read"}) {
		t.Fatalf("receipts after restart %q", got)
	}
	gs, _ = b2.StatusUpdates(ctx)
	for _, g := range gs {
		if g.SenderID == "999@s.whatsapp.net" && !slices.Equal(g.Viewed, []string{"l1"}) {
			t.Fatalf("lid group viewed %v", g.Viewed)
		}
	}
}

// A recorded sender that no longer canonicalises to the stored sender (or
// does not parse) is ignored: the stored sender answers.
func TestStatusParticipantMismatch(t *testing.T) {
	b, fk := newStatusViewedBackend(t)
	setLocalReadReceipts(t, false)
	ctx := context.Background()
	if err := b.st().SetStatusSender("s1", "777@s.whatsapp.net", t0); err != nil {
		t.Fatal(err)
	}
	if err := b.st().SetStatusSender("s2", "garbage@@", t0); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"s1", "s2"} {
		if err := b.MarkStatusViewed(ctx, "", id); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"[s1] status@broadcast 555@s.whatsapp.net read-self", "[s2] status@broadcast 555@s.whatsapp.net read-self"}
	if got := receiptSummary(fk.sentReceipts()); !slices.Equal(got, want) {
		t.Fatalf("receipts %q", got)
	}
}

// History sync records the participant of each status inside the window;
// a sender recorded live is kept; old, own and keyless entries are skipped.
func TestStatusHistorySenders(t *testing.T) {
	b, _ := newStatusViewedBackend(t)
	now := b.now()
	in := now.Add(-time.Hour).Unix()
	h1 := webMsgFrom("h1", statusChatJID, "111@lid", in, text("hist lid"))
	h2 := webMsg("h2", statusChatJID, false, in, text("participant on the key"))
	h2.Message.Key.Participant = proto.String("444:2@s.whatsapp.net")
	old := webMsgFrom("old", statusChatJID, "111@lid", now.Add(-25*time.Hour).Unix(), text("old"))
	own := webMsg("own", statusChatJID, true, in, text("own"))
	bad := webMsgFrom("bad", statusChatJID, "garbage@@", in, text("bad"))
	noTS := webMsgFrom("nots", statusChatJID, "111@lid", 0, text("no time"))
	noKey := &waHistorySync.HistorySyncMsg{Message: nil}
	emptyID := webMsgFrom("", statusChatJID, "111@lid", in, text("no id"))
	live := webMsgFrom("s1", statusChatJID, "999@s.whatsapp.net", in, text("live already"))
	if err := b.st().SetStatusSender("s1", "555@s.whatsapp.net", now); err != nil {
		t.Fatal(err)
	}
	conv := &waHistorySync.Conversation{ID: proto.String(statusChatJID),
		Messages: []*waHistorySync.HistorySyncMsg{h1, h2, old, own, bad, noTS, noKey, emptyID, live}}
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{conv,
		{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{webMsgFrom("d1", dm, "111@lid", in, text("dm"))}}}}})
	for id, want := range map[string]string{"h1": "111@lid", "h2": "444@s.whatsapp.net", "old": "", "own": "",
		"bad": "", "nots": "", "s1": "555@s.whatsapp.net", "d1": ""} {
		if got, err := b.st().StatusSender(id); err != nil || got != want {
			t.Errorf("sender of %s = %q %v, want %q", id, got, err, want)
		}
	}
	// Direct calls with nothing to do.
	statusHistorySenders(b, nil, conv)
	statusHistorySenders(b, b.cur(), nil)
	statusHistorySenders(b, b.cur(), &waHistorySync.Conversation{ID: proto.String("@@")})
	statusHistorySenders(b, b.cur(), &waHistorySync.Conversation{ID: proto.String(statusChatJID),
		Messages: []*waHistorySync.HistorySyncMsg{{Message: nil}, {}}})
	nokey := webMsgFrom("k", statusChatJID, "111@lid", in, text("x"))
	nokey.Message.Key = &waCommon.MessageKey{}
	statusHistorySenders(b, b.cur(), &waHistorySync.Conversation{ID: proto.String(statusChatJID),
		Messages: []*waHistorySync.HistorySyncMsg{nokey}})
}

// Persisted views and senders are pruned with the window, at most once per
// statusPruneEvery per session (and again when the clock went backwards).
func TestStatusMetaPrune(t *testing.T) {
	b, _ := newStatusViewedBackend(t)
	ctx := context.Background()
	now := t0.Add(time.Hour + statusPruneEvery) // past the hooks' prune at setup
	b.now = func() time.Time { return now }
	st := b.st()
	_ = st.MarkStatusViewed("ancient", now.Add(-48*time.Hour))
	_ = st.SetStatusSender("ancient", "1@lid", now.Add(-48*time.Hour))
	if _, err := b.StatusUpdates(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := st.StatusViewed([]string{"ancient"}); v["ancient"] {
		t.Fatal("old view kept")
	}
	if raw, _ := st.StatusSender("ancient"); raw != "" {
		t.Fatal("old sender kept")
	}
	// Within statusPruneEvery: no prune.
	_ = st.MarkStatusViewed("ancient2", now.Add(-48*time.Hour))
	now = now.Add(statusPruneEvery / 2)
	_, _ = b.StatusUpdates(ctx)
	if v, _ := st.StatusViewed([]string{"ancient2"}); !v["ancient2"] {
		t.Fatal("pruned twice within the interval")
	}
	now = now.Add(statusPruneEvery)
	_, _ = b.StatusUpdates(ctx)
	if v, _ := st.StatusViewed([]string{"ancient2"}); v["ancient2"] {
		t.Fatal("not pruned after the interval")
	}
	// The clock went backwards: prune again.
	_ = st.MarkStatusViewed("ancient3", now.Add(-72*time.Hour))
	now = now.Add(-time.Hour)
	_, _ = b.StatusUpdates(ctx)
	if v, _ := st.StatusViewed([]string{"ancient3"}); v["ancient3"] {
		t.Fatal("not pruned after the clock went back")
	}
}

// Store failures while persisting are logged; the receipt still follows
// the session rules.
func TestStatusPersistStoreFailures(t *testing.T) {
	b, fk := newStatusViewedBackend(t)
	setLocalReadReceipts(t, true)
	execStore(t, b, `DROP TABLE status_views`)
	execStore(t, b, `DROP TABLE status_senders`)
	ctx := context.Background()
	if err := b.MarkStatusViewed(ctx, "", "s1"); err != nil {
		t.Fatal(err)
	}
	if got := receiptSummary(fk.sentReceipts()); !slices.Equal(got, []string{"[s1] status@broadcast 555@s.whatsapp.net read"}) {
		t.Fatalf("receipts %q", got)
	}
	gs, err := b.StatusUpdates(ctx)
	if err != nil || len(gs) != 1 || !slices.Equal(gs[0].Viewed, []string{"s1"}) {
		t.Fatalf("session views without the table %+v %v", gs, err)
	}
	// The hook still announces a live status without its sender record.
	drain(b)
	b.handleEvent(msgEvent(statusChatJID, "111@lid", "l9", false, t0, text("lid")))
	if evs := ofType(drain(b), model.EventStatusUpdate); len(evs) != 1 {
		t.Fatalf("status events %+v", evs)
	}
	// And the receipt falls back to the stored sender.
	if err := b.MarkStatusViewed(ctx, "", "l9"); err != nil {
		t.Fatal(err)
	}
	if got := receiptSummary(fk.sentReceipts()); got[len(got)-1] != "[l9] status@broadcast 999@s.whatsapp.net read" {
		t.Fatalf("receipts %q", got)
	}
}

// Offline receipt failures match model.ErrOffline (the UI's retry/offline
// test); other send errors do not.
func TestStatusReceiptOfflineError(t *testing.T) {
	b, fk := newStatusViewedBackend(t)
	ctx := context.Background()
	fk.setConnected(false)
	if err := b.MarkStatusViewed(ctx, "", "s1"); !errors.Is(err, model.ErrOffline) {
		t.Fatalf("disconnected: %v", err)
	}
	fk.setConnected(true)
	errs := []error{whatsmeow.ErrIQTimedOut, errors.New("boom")}
	fk.markRead = func(context.Context, []types.MessageID, types.JID, types.JID) error {
		e := errs[0]
		errs = errs[1:]
		return e
	}
	if err := b.MarkStatusViewed(ctx, "", "s1"); !errors.Is(err, model.ErrOffline) || !errors.Is(err, whatsmeow.ErrIQTimedOut) {
		t.Fatalf("timeout: %v", err)
	}
	if err := b.MarkStatusViewed(ctx, "", "s1"); err == nil || errors.Is(err, model.ErrOffline) {
		t.Fatalf("other error: %v", err)
	}
}

// M5 review: the status tables stay bounded with the Status tab never
// shown — live statuses and history imports prune (throttled per session).
func TestStatusMetaPrunedWithoutTheTab(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, _ := newPairedFake(t)
	now := t0
	b.now = func() time.Time { return now }
	st := b.st()
	for i := range 5 {
		id := fmt.Sprintf("old%d", i)
		_ = st.SetStatusSender(id, "1@lid", now.Add(-48*time.Hour))
		_ = st.MarkStatusViewed(id, now.Add(-48*time.Hour))
	}
	// A live status (no StatusUpdates call anywhere) prunes.
	b.handleEvent(msgEvent(statusChatJID, "555@s.whatsapp.net", "live1", false, now, text("x")))
	if raw, _ := st.StatusSender("old0"); raw != "" {
		t.Fatal("live status did not prune old senders")
	}
	if v, _ := st.StatusViewed([]string{"old1"}); v["old1"] {
		t.Fatal("live status did not prune old views")
	}
	if raw, _ := st.StatusSender("live1"); raw != "555@s.whatsapp.net" {
		t.Fatalf("live sender %q", raw)
	}
	// Throttled: within the interval nothing more is pruned...
	_ = st.SetStatusSender("old9", "1@lid", now.Add(-48*time.Hour))
	now = now.Add(time.Minute)
	b.handleEvent(msgEvent(statusChatJID, "555@s.whatsapp.net", "live2", false, now, text("y")))
	if raw, _ := st.StatusSender("old9"); raw == "" {
		t.Fatal("pruned twice within the interval")
	}
	// ...and a history import after it prunes too.
	now = now.Add(statusPruneEvery)
	in := now.Add(-time.Hour).Unix()
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{
		{ID: proto.String(statusChatJID), Messages: []*waHistorySync.HistorySyncMsg{webMsgFrom("h1", statusChatJID, "111@lid", in, text("h"))}},
	}}})
	if raw, _ := st.StatusSender("old9"); raw != "" {
		t.Fatal("history import did not prune")
	}
	b.pruneStatusMeta(nil, now) // nothing to do
}

// M5 review: a view is persisted only once its receipt went out, so a
// failed receipt is retried after a restart; a persisted view never gets
// a second receipt.
func TestStatusViewPersistedAfterReceipt(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	setLocalReadReceipts(t, true)
	dir := t.TempDir()
	b, fk := openStatusBackend(t, dir)
	ctx := context.Background()
	b.handleEvent(msgEvent(statusChatJID, "555@s.whatsapp.net", "s1", false, t0, text("one")))
	b.handleEvent(msgEvent(statusChatJID, "555@s.whatsapp.net", "s2", false, t0, text("two")))
	fk.markRead = func(_ context.Context, ids []types.MessageID, _, _ types.JID) error {
		if ids[0] == "s1" {
			return errors.New("send failed")
		}
		return nil
	}
	if err := b.MarkStatusViewed(ctx, "", "s1"); err == nil {
		t.Fatal("send error swallowed")
	}
	if err := b.MarkStatusViewed(ctx, "", "s2"); err != nil {
		t.Fatal(err)
	}
	if v, _ := b.st().StatusViewed([]string{"s1", "s2"}); v["s1"] || !v["s2"] {
		t.Fatalf("persisted %v", v)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	b2, fk2 := openStatusBackend(t, dir)
	defer b2.Close()
	for _, id := range []string{"s1", "s2", "s1"} {
		if err := b2.MarkStatusViewed(ctx, "", id); err != nil {
			t.Fatal(err)
		}
	}
	if got := receiptSummary(fk2.sentReceipts()); !slices.Equal(got, []string{"[s1] status@broadcast 555@s.whatsapp.net read"}) {
		t.Fatalf("receipts after restart %q", got)
	}
	gs, _ := b2.StatusUpdates(ctx)
	if len(gs) != 1 || !slices.Equal(gs[0].Viewed, []string{"s1", "s2"}) {
		t.Fatalf("viewed %+v", gs)
	}
}
