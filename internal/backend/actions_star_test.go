package backend

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// starIndex is the index of a patch's only mutation.
func starIndex(t *testing.T, p appstate.PatchInfo) ([]string, bool) {
	t.Helper()
	if len(p.Mutations) != 1 || p.Type != appstate.WAPatchRegularHigh || p.Mutations[0].Version != starVersion {
		t.Fatalf("patch %+v", p)
	}
	return p.Mutations[0].Index, p.Mutations[0].Value.GetStarAction().GetStarred()
}

func updates(evs []model.Event) []model.Event {
	var out []model.Event
	for _, ev := range evs {
		if ev.Type == model.EventMessageUpdate {
			out = append(out, ev)
		}
	}
	return out
}

func TestStarMessage(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	patches := recordDFMPatches(g.fakeWA, nil)
	g.setConnected(true)
	ctx := context.Background()
	seedRow(t, b, theirRow("t1", "star me"))
	drain(b)

	if err := b.StarMessage(ctx, actDM, "t1", true); err != nil {
		t.Fatal(err)
	}
	if m, _ := b.st().Message(actDM, "t1"); !m.Starred {
		t.Fatal("not starred")
	}
	ups := updates(drain(b))
	if len(ups) != 1 || ups[0].Message == nil || !ups[0].Message.Starred || ups[0].ChatID != actDM {
		t.Fatalf("updates %+v", ups)
	}
	ps := patches.all()
	if len(ps) != 1 {
		t.Fatalf("%d patches", len(ps))
	}
	idx, starred := starIndex(t, ps[0])
	if fmt.Sprint(idx) != fmt.Sprint([]string{appstate.IndexStar, actDM, "t1", "0", "0"}) || !starred || !ps[0].Timestamp.Equal(t0) {
		t.Fatalf("index %v starred %v at %v", idx, starred, ps[0].Timestamp)
	}

	// Starred twice: no event, the patch is sent again (idempotent on the
	// other devices).
	if err := b.StarMessage(ctx, actDM, "t1", true); err != nil {
		t.Fatal(err)
	}
	if ups := updates(drain(b)); len(ups) != 0 {
		t.Fatalf("second star published %+v", ups)
	}

	if err := b.StarMessage(ctx, actDM, "t1", false); err != nil {
		t.Fatal(err)
	}
	if m, _ := b.st().Message(actDM, "t1"); m.Starred {
		t.Fatal("still starred")
	}
	ps = patches.all()
	if _, starred := starIndex(t, ps[len(ps)-1]); starred {
		t.Fatal("unstar patch starred")
	}
	if ups := updates(drain(b)); len(ups) != 1 || ups[0].Message.Starred {
		t.Fatalf("unstar updates %+v", ups)
	}
}

func TestStarMessageIndexes(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	patches := recordDFMPatches(g.fakeWA, nil)
	g.setConnected(true)
	ctx := context.Background()
	seedRow(t, b, ownRow(actDM, "own", t0, "mine"))
	grpOwn := ownRow(actGroup, "gown", t0, "group mine")
	seedRow(t, b, grpOwn)
	grpTheirs := model.Message{ID: "gtheirs", ChatID: actGroup, SenderID: actPeer, At: t0, Kind: model.KindText, Text: "x", Status: model.StatusRead}
	seedRow(t, b, grpTheirs)
	for _, k := range []struct {
		chat, id string
		want     []string
	}{
		{actDM, "own", []string{appstate.IndexStar, actDM, "own", "1", "0"}},
		{actGroup, "gown", []string{appstate.IndexStar, actGroup, "gown", "1", "0"}},
	} {
		if err := b.StarMessage(ctx, k.chat, k.id, true); err != nil {
			t.Fatal(err)
		}
		ps := patches.all()
		if idx, _ := starIndex(t, ps[len(ps)-1]); fmt.Sprint(idx) != fmt.Sprint(k.want) {
			t.Fatalf("%s: index %v", k.id, idx)
		}
	}
	if err := b.StarMessage(ctx, actGroup, "gtheirs", true); err != nil {
		t.Fatal(err)
	}
	ps := patches.all()
	if idx, _ := starIndex(t, ps[len(ps)-1]); idx[3] != "0" || idx[4] == "0" || idx[4] == "" {
		t.Fatalf("group sender index %v", idx)
	}
}

func TestStarMessageOfflineQueued(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	patches := recordDFMPatches(g.fakeWA, nil)
	g.setConnected(false)
	seedRow(t, b, theirRow("t1", "x"))
	if err := b.StarMessage(context.Background(), actDM, "t1", true); err != nil {
		t.Fatal(err)
	}
	if m, _ := b.st().Message(actDM, "t1"); !m.Starred || len(patches.all()) != 0 || b.appQ.len() != 1 {
		t.Fatalf("offline: starred %v patches %d queued %d", m.Starred, len(patches.all()), b.appQ.len())
	}
	// Unstarring meanwhile replaces the queued change.
	if err := b.StarMessage(context.Background(), actDM, "t1", false); err != nil {
		t.Fatal(err)
	}
	if b.appQ.len() != 1 {
		t.Fatalf("queued %d", b.appQ.len())
	}
	g.setConnected(true)
	if !b.flushAppState(context.Background()) {
		t.Fatal("flush failed")
	}
	if ps := patches.all(); len(ps) != 1 {
		t.Fatalf("%d patches", len(ps))
	} else if _, starred := starIndex(t, ps[0]); starred {
		t.Fatal("stale star sent")
	}
}

func TestStarMessageRejects(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	ctx := context.Background()
	del := theirRow("del", "x")
	del.Deleted = true
	seedRow(t, b, del)
	notice := theirRow("pn", "")
	notice.Kind = model.KindPinNotice
	seedRow(t, b, notice)
	for _, id := range []string{"del", "pn"} {
		if err := b.StarMessage(ctx, actDM, id, true); !errors.Is(err, model.ErrNotAllowed) {
			t.Errorf("%s: %v", id, err)
		}
		if err := b.StarMessage(ctx, actDM, id, false); err != nil {
			t.Errorf("unstar %s: %v", id, err)
		}
	}
	if err := b.StarMessage(ctx, actDM, "missing", true); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	if err := b.StarMessage(ctx, actDM, "", true); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("empty id: %v", err)
	}
	if err := b.StarMessage(ctx, "", "x", true); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("empty chat: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := b.StarMessage(cctx, actDM, "del", false); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if _, err := b.StarredMessages(cctx, ""); !errors.Is(err, context.Canceled) {
		t.Errorf("list cancelled: %v", err)
	}
	if _, err := b.StarredMessages(ctx, "bad jid"); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("list bad chat: %v", err)
	}
	seedRow(t, b, theirRow("ok", "x"))
	breakStore(t, b)
	if err := b.StarMessage(ctx, actDM, "ok", true); err == nil {
		t.Error("star on a broken store")
	}
	if _, err := b.StarredMessages(ctx, ""); err == nil {
		t.Error("list on a broken store")
	}
}

func starEvent(chat types.JID, id string, star bool, at time.Time) *events.Star {
	return &events.Star{ChatJID: chat, MessageID: id, Timestamp: at,
		Action: &waSyncAction.StarAction{Starred: proto.Bool(star)}}
}

func TestIncomingStar(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	seedRow(t, b, theirRow("t1", "x"))
	drain(b)
	b.handleEvent(starEvent(types.NewJID("555", types.DefaultUserServer), "t1", true, t0.Add(-time.Hour)))
	if m, _ := b.st().Message(actDM, "t1"); !m.Starred {
		t.Fatal("incoming star not applied")
	}
	if ups := updates(drain(b)); len(ups) != 1 || !ups[0].Message.Starred {
		t.Fatalf("updates %+v", ups)
	}
	// Replayed by a full sync: nothing changes, nothing is published.
	ev := starEvent(types.NewJID("555", types.DefaultUserServer), "t1", true, t0)
	ev.FromFullSync = true
	b.handleEvent(ev)
	if ups := updates(drain(b)); len(ups) != 0 {
		t.Fatalf("replay published %+v", ups)
	}
	b.handleEvent(starEvent(types.NewJID("555", types.DefaultUserServer), "t1", false, t0))
	if m, _ := b.st().Message(actDM, "t1"); m.Starred {
		t.Fatal("incoming unstar not applied")
	}
	drain(b)

	// A star for a message not stored yet: kept, no event, shown later.
	b.handleEvent(starEvent(types.NewJID("555", types.DefaultUserServer), "later", true, time.Time{}))
	if ups := updates(drain(b)); len(ups) != 0 {
		t.Fatalf("unknown message published %+v", ups)
	}
	seedRow(t, b, theirRow("later", "arrived"))
	if m, _ := b.st().Message(actDM, "later"); !m.Starred {
		t.Fatal("early star lost")
	}
	// A LID chat is stored under its phone number.
	seedRow(t, b, model.Message{ID: "lid1", ChatID: actPeer, SenderID: actPeer, At: t0, Kind: model.KindText, Text: "y", Status: model.StatusRead})
	b.handleEvent(starEvent(types.NewJID("111", types.HiddenUserServer), "lid1", true, t0))
	if m, _ := b.st().Message(actPeer, "lid1"); !m.Starred {
		t.Fatal("LID chat star not canonicalised")
	}
	// Malformed events are ignored.
	b.handleEvent(&events.Star{ChatJID: types.EmptyJID, MessageID: "t1", Action: &waSyncAction.StarAction{}})
	b.handleEvent(&events.Star{ChatJID: types.NewJID("555", types.DefaultUserServer), MessageID: ""})
	b.handleEvent(&events.Star{ChatJID: types.NewJID("555", types.DefaultUserServer), MessageID: "t1"})
	var nilStar *events.Star
	b.handleEvent(nilStar)
}

func TestStarredMessagesList(t *testing.T) {
	b, _, clk, _ := newActionFake(t)
	ctx := context.Background()
	seedRow(t, b, theirRow("a", "first"))
	seedRow(t, b, ownRow(actGroup, "g", t0, "group"))
	if err := b.StarMessage(ctx, actDM, "a", true); err != nil {
		t.Fatal(err)
	}
	clk.add(time.Minute)
	if err := b.StarMessage(ctx, actGroup, "g", true); err != nil {
		t.Fatal(err)
	}
	all, err := b.StarredMessages(ctx, "")
	if err != nil || len(all) != 2 || all[0].ID != "g" || all[1].ID != "a" {
		t.Fatalf("all %+v %v", all, err)
	}
	one, err := b.StarredMessages(ctx, actDM)
	if err != nil || len(one) != 1 || one[0].ID != "a" || !one[0].Starred {
		t.Fatalf("one %+v %v", one, err)
	}
	// The LID form of a chat lists the phone-number chat's stars.
	if lid, err := b.StarredMessages(ctx, "111@lid"); err != nil || len(lid) != 0 {
		t.Fatalf("lid %+v %v", lid, err)
	}
}

// A revoked message loses its star locally, with no star mutation synced
// (every device unstars a revoked message itself), and a star replayed
// later does not come back.
func TestRevokeUnstars(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	patches := recordDFMPatches(g.fakeWA, nil)
	g.setConnected(true)
	seedRow(t, b, theirRow("t1", "star me"))
	b.handleEvent(starEvent(jid(actDM), "t1", true, t0))
	if m, _ := b.st().Message(actDM, "t1"); !m.Starred {
		t.Fatal("not starred")
	}
	ev := msgEvent(actDM, actDM, "r1", false, t0, revokeOf("t1"))
	b.handleEvent(ev)
	m, _ := b.st().Message(actDM, "t1")
	if !m.Deleted || m.Starred {
		t.Fatalf("after revoke %+v", m)
	}
	b.handleEvent(starEvent(jid(actDM), "t1", true, t0))
	if m, _ := b.st().Message(actDM, "t1"); m.Starred {
		t.Fatal("star replayed onto a revoked message")
	}
	if list, err := b.StarredMessages(context.Background(), ""); err != nil || len(list) != 0 {
		t.Fatalf("starred %+v %v", list, err)
	}
	if n := len(patches.all()); n != 0 {
		t.Fatalf("%d star patches synced", n)
	}
}
