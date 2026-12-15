package backend

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types/events"
)

// dfmPatchLog records SendAppState calls; err fails them.
type dfmPatchLog struct {
	mu      sync.Mutex
	patches []appstate.PatchInfo
	err     error
}

func (l *dfmPatchLog) all() []appstate.PatchInfo {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]appstate.PatchInfo(nil), l.patches...)
}

func recordDFMPatches(fk *fakeWA, err error) *dfmPatchLog {
	l := &dfmPatchLog{err: err}
	fk.sendAppState = func(_ context.Context, p appstate.PatchInfo) error {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.patches = append(l.patches, p)
		return l.err
	}
	return l
}

func TestDeleteForMeValidation(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	patches := recordDFMPatches(g.fakeWA, nil)
	ctx := context.Background()
	seed(t, b, actDM, actDM, "m1", t0, "x")
	many := make([]string, maxDeleteForMe+1)
	for i := range many {
		many[i] = fmt.Sprintf("id%d", i)
	}
	for _, tc := range []struct {
		name string
		chat string
		ids  []string
		want error
	}{
		{"nil", actDM, nil, model.ErrInvalid},
		{"empty", actDM, []string{}, model.ErrInvalid},
		{"101", actDM, many, model.ErrInvalid},
		{"duplicates", actDM, []string{"m1", "m1"}, model.ErrInvalid},
		{"empty ID", actDM, []string{"m1", ""}, model.ErrInvalid},
		{"huge ID", actDM, []string{strings.Repeat("x", maxMessageIDLen+1)}, model.ErrInvalid},
		{"bad chat", "nope", []string{"m1"}, model.ErrInvalid},
		{"unknown chat", "4321@s.whatsapp.net", []string{"m1"}, model.ErrNotFound},
		{"unknown IDs", actDM, []string{"a", "b"}, model.ErrNotFound},
	} {
		if err := b.DeleteForMe(ctx, tc.chat, tc.ids); !errors.Is(err, tc.want) {
			t.Errorf("%s: DeleteForMe = %v, want %v", tc.name, err, tc.want)
		}
	}
	waitTasks(b)
	if len(patches.all()) != 0 || len(drain(b)) != 0 {
		t.Fatal("rejected delete synced or published")
	}
	if ok, _ := b.st().HasMessage(actDM, "m1"); !ok {
		t.Fatal("message deleted by a rejected call")
	}
	// 100 IDs are fine (unknown ones ignored).
	ids := append(many[:maxDeleteForMe-1:maxDeleteForMe-1], "m1")
	if err := b.DeleteForMe(ctx, actDM, ids); err != nil {
		t.Fatalf("100 IDs: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := b.DeleteForMe(cctx, actDM, []string{"m1"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestDeleteForMe(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	patches := recordDFMPatches(g.fakeWA, nil)
	ctx := context.Background()
	cacheLIDRoster(t, b, g, false)
	seed(t, b, actGroup, actOwn, "o1", t0.Add(-2*time.Minute), "mine")
	seed(t, b, actGroup, actPeer, "g1", t0.Add(-time.Minute), "theirs")
	seed(t, b, actGroup, actPeer, "keep", t0.Add(-3*time.Minute), "kept")
	if err := b.st().ApplyMessagePin(actGroup, "g1", actPeer, true, time.Now(), 0); err != nil {
		t.Fatal(err)
	}
	drain(b)

	if err := b.DeleteForMe(ctx, actGroup, []string{"g1", "unknown", "o1"}); err != nil {
		t.Fatal(err)
	}
	evs := drain(b)
	if len(evs) != 3 || evs[0].Type != model.EventMessageRemoved || !reflect.DeepEqual(evs[0].MessageIDs, []string{"g1", "o1"}) ||
		evs[1].Type != model.EventChatUpdate || evs[1].Chat == nil || evs[1].Chat.LastMessage != "kept" ||
		evs[2].Type != model.EventPinsChanged {
		t.Fatalf("events %+v", evs)
	}
	for _, id := range []string{"g1", "o1"} {
		if ok, _ := b.st().HasMessage(actGroup, id); ok {
			t.Errorf("%s still stored", id)
		}
	}
	waitTasks(b)
	ps := patches.all()
	if len(ps) != 1 || ps[0].Type != appstate.WAPatchRegularHigh || len(ps[0].Mutations) != 2 {
		t.Fatalf("patches %+v", ps)
	}
	want := [][]string{
		{appstate.IndexDeleteMessageForMe, actGroup, "g1", "0", "111@lid"},
		{appstate.IndexDeleteMessageForMe, actGroup, "o1", "1", "0"},
	}
	for i, mu := range ps[0].Mutations {
		a := mu.Value.GetDeleteMessageForMeAction()
		at := []time.Time{t0.Add(-time.Minute), t0.Add(-2 * time.Minute)}[i]
		if !reflect.DeepEqual(mu.Index, want[i]) || mu.Version != 3 || !a.GetDeleteMedia() || a.GetMessageTimestamp() != at.Unix() {
			t.Errorf("mutation %d: %+v %v", i, mu.Index, a)
		}
	}
	// A failed sync keeps the local delete (logged).
	lg := &recordLog{}
	b.log = lg
	patches.mu.Lock()
	patches.err = errors.New("refused")
	patches.mu.Unlock()
	if err := b.DeleteForMe(ctx, actGroup, []string{"keep"}); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	if ok, _ := b.st().HasMessage(actGroup, "keep"); ok || !strings.Contains(logged(lg), "app state sync failed") {
		t.Fatalf("failed sync: stored=%v log %q", ok, logged(lg))
	}
}

func TestDeleteForMeDirectPatch(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	patches := recordDFMPatches(g.fakeWA, nil)
	seed(t, b, actDM, actDM, "d1", t0, "x")
	if err := b.DeleteForMe(context.Background(), actDM, []string{"d1"}); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	ps := patches.all()
	if len(ps) != 1 || !reflect.DeepEqual(ps[0].Mutations[0].Index, []string{appstate.IndexDeleteMessageForMe, actDM, "d1", "0", "0"}) {
		t.Fatalf("direct patch %+v", ps)
	}
}

func TestDeleteForMeOffline(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	patches := recordDFMPatches(g.fakeWA, nil)
	seed(t, b, actDM, actDM, "d1", t0, "x")
	g.setConnected(false)
	if err := b.DeleteForMe(context.Background(), actDM, []string{"d1"}); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	if ok, _ := b.st().HasMessage(actDM, "d1"); ok || len(patches.all()) != 0 || g.count("SendAppState") != 0 {
		t.Fatalf("offline: stored=%v patches %d", ok, len(patches.all()))
	}
	if b.appQ.len() != 1 {
		t.Fatal("offline delete was not queued")
	}
	b.appQ.reset() // a restarted backend has an empty in-memory queue
	g.setConnected(true)
	g.emit(&events.Connected{})
	waitTasks(b)
	if len(patches.all()) != 1 || b.appQ.len() != 0 {
		t.Fatalf("reconnect: sent %d, queued %d", len(patches.all()), b.appQ.len())
	}
	// Disconnected between the delete and the background send: nothing sent.
	before := len(patches.all())
	seed(t, b, actDM, actDM, "d2", t0, "y")
	gate := make(chan struct{})
	b.appQ.flush.Lock()
	go func() {
		<-gate
		g.setConnected(false)
		b.appQ.flush.Unlock()
	}()
	if err := b.DeleteForMe(context.Background(), actDM, []string{"d2"}); err != nil {
		t.Fatal(err)
	}
	close(gate)
	waitTasks(b)
	if len(patches.all()) != before || b.appQ.len() != 1 {
		t.Fatalf("sent after disconnect: %+v", patches.all())
	}
	// Unpaired: a local delete only.
	ub, _ := newTestBackend(t)
	ub.handleEvent(msgEvent(actDM, actDM, "u1", false, t0, text("x")))
	if err := ub.DeleteForMe(context.Background(), actDM, []string{"u1"}); err != nil {
		t.Fatalf("unpaired: %v", err)
	}
	if ok, _ := ub.st().HasMessage(actDM, "u1"); ok {
		t.Fatal("unpaired delete kept the message")
	}
	_ = ub.Close()
	if err := ub.DeleteForMe(context.Background(), actDM, []string{"u1"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestDeleteForMeLastMessage(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	ctx := context.Background()
	seed(t, b, actDM, actDM, "m1", t0.Add(-2*time.Minute), "first")
	seed(t, b, actDM, actDM, "m2", t0.Add(-time.Minute), "second")
	before := mustChat(t, b, actDM)
	if before.LastMessage != "second" {
		t.Fatalf("preview %q", before.LastMessage)
	}
	if err := b.DeleteForMe(ctx, actDM, []string{"m2"}); err != nil {
		t.Fatal(err)
	}
	ups := ofType(drain(b), model.EventChatUpdate)
	if len(ups) != 1 || ups[0].Chat.LastMessage != "first" || !ups[0].Chat.LastAt.Equal(before.LastAt) {
		t.Fatalf("after deleting the last %+v", ups)
	}
	if err := b.DeleteForMe(ctx, actDM, []string{"m1"}); err != nil {
		t.Fatal(err)
	}
	ups = ofType(drain(b), model.EventChatUpdate)
	if len(ups) != 1 || ups[0].Chat.LastMessage != "" {
		t.Fatalf("after deleting all %+v", ups)
	}
	// The chat stays listed and can be read again.
	if c := mustChat(t, b, actDM); c.LastMessage != "" {
		t.Fatalf("chat %+v", c)
	}
	if err := b.DeleteForMe(ctx, actDM, []string{"m1"}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
}

func TestDeleteForMeFromOtherDevice(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	seed(t, b, actPeer, actPeer, "m1", t0, "x")
	seed(t, b, actPeer, actPeer, "m2", t0.Add(time.Second), "y")
	// The other device names the chat by LID (with a device part).
	b.handleEvent(&events.DeleteForMe{ChatJID: jid("111:2@lid"), MessageID: "m2", Timestamp: t0})
	evs := drain(b)
	if len(evs) != 2 || evs[0].Type != model.EventMessageRemoved || evs[0].ChatID != actPeer ||
		!reflect.DeepEqual(evs[0].MessageIDs, []string{"m2"}) || evs[1].Type != model.EventChatUpdate || evs[1].Chat.LastMessage != "x" {
		t.Fatalf("events %+v", evs)
	}
	if ok, _ := b.st().HasMessage(actPeer, "m2"); ok {
		t.Fatal("m2 kept")
	}
	// Unknown messages, empty IDs and empty chats are ignored.
	for _, v := range []*events.DeleteForMe{
		{ChatJID: jid(actPeer), MessageID: "nope"},
		{ChatJID: jid(actPeer), MessageID: ""},
		{MessageID: "m1"},
		{ChatJID: jid(actPeer), MessageID: strings.Repeat("x", maxMessageIDLen+1)},
	} {
		b.handleEvent(v)
	}
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("ignored deletes published %+v", evs)
	}
	if ok, _ := b.st().HasMessage(actPeer, "m1"); !ok {
		t.Fatal("m1 deleted")
	}
	// Full-sync replays apply the same way (nothing sent back).
	b.handleEvent(&events.DeleteForMe{ChatJID: jid(actPeer), MessageID: "m1", FromFullSync: true})
	if evs := ofType(drain(b), model.EventMessageRemoved); len(evs) != 1 {
		t.Fatalf("full sync %+v", evs)
	}
	waitTasks(b)
}

func TestDeleteLocalStoreError(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	seed(t, b, actDM, actDM, "m1", t0, "x")
	lg := &recordLog{}
	b.log = lg
	_ = b.st().Close()
	if got := b.deleteLocal(actDM, []string{"m1"}); got != nil || !strings.Contains(logged(lg), "delete for me") {
		t.Fatalf("deleteLocal on a closed store = %v (log %q)", got, logged(lg))
	}
	if b.isPinned(actDM, "m1") {
		t.Fatal("isPinned on a closed store")
	}
	b.syncDeleteForMe(jid(actDM), nil) // nothing to sync
}
