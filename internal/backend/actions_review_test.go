package backend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types"
)

// Review fixes (T3): LID participant keys without a cached roster, pin
// trimming, atomic notices, delete-for-me retry, media clean-up, unread.

func TestActionsFetchRosterForLIDKeys(t *testing.T) {
	ctx := context.Background()
	lid := func(context.Context, types.JID) (*types.GroupInfo, error) { return lidGroupInfo(false), nil }

	// React: no roster cached → fetched → LID participant.
	b, g, _, sends := newActionFake(t)
	seed(t, b, actGroup, actPeer, "g1", time.Now(), "theirs")
	g.groupInfo = lid
	if err := b.React(ctx, actGroup, "g1", "👍"); err != nil {
		t.Fatal(err)
	}
	if k := sends.last(t).msg.GetReactionMessage().GetKey(); k.GetParticipant() != "111@lid" || g.count("GetGroupInfo") != 1 {
		t.Fatalf("react key %v (fetches %d)", k, g.count("GetGroupInfo"))
	}
	// A fresh roster is reused (no second fetch); own messages need none.
	if err := b.PinMessage(ctx, actGroup, "g1", true); err != nil {
		t.Fatal(err)
	}
	if k := sends.last(t).msg.GetPinInChatMessage().GetKey(); k.GetParticipant() != "111@lid" || g.count("GetGroupInfo") != 1 {
		t.Fatalf("pin key %v (fetches %d)", k, g.count("GetGroupInfo"))
	}

	// Pin on a fresh backend: fetched for the pin itself.
	b2, g2, _, sends2 := newActionFake(t)
	seed(t, b2, actGroup, actPeer, "g1", time.Now(), "theirs")
	g2.groupInfo = lid
	if err := b2.PinMessage(ctx, actGroup, "g1", true); err != nil {
		t.Fatal(err)
	}
	if k := sends2.last(t).msg.GetPinInChatMessage().GetKey(); k.GetParticipant() != "111@lid" {
		t.Fatalf("fresh pin key %v", k)
	}

	// DeleteForMe: the patch (built in the background) names the LID.
	b3, g3, _, _ := newActionFake(t)
	patches := recordDFMPatches(g3.fakeWA, nil)
	seed(t, b3, actGroup, actPeer, "g1", t0, "theirs")
	g3.groupInfo = lid
	if err := b3.DeleteForMe(ctx, actGroup, []string{"g1"}); err != nil {
		t.Fatal(err)
	}
	waitTasks(b3)
	ps := patches.all()
	if len(ps) != 1 || ps[0].Mutations[0].Index[4] != "111@lid" || g3.count("GetGroupInfo") != 1 {
		t.Fatalf("delete-for-me patch %+v", ps)
	}
}

func TestTargetParticipantFallbacks(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	ctx := context.Background()
	group := jid(actGroup)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, errors.New("offline") }
	// No roster: the local LID store, else the phone number.
	if p := b.targetParticipant(ctx, group, actPeer); p != "111@lid" {
		t.Fatalf("LID store fallback %q", p)
	}
	if p := b.targetParticipant(ctx, group, "555@s.whatsapp.net"); p != "555@s.whatsapp.net" {
		t.Fatalf("PN fallback %q", p)
	}
	for _, s := range []string{"4242@lid", "garbage"} {
		if p := b.lidOf(s); p != s {
			t.Fatalf("lidOf(%q) = %q", s, p)
		}
	}
	// Direct chats never fetch.
	if p := b.targetParticipant(ctx, jid(actDM), actDM); p != actDM {
		t.Fatalf("direct %q", p)
	}
	// A stale cached roster still decides when the refetch fails.
	b2, g2, clk, _ := newActionFake(t)
	cacheLIDRoster(t, b2, g2, false)
	clk.add(rosterMaxAge + time.Minute)
	g2.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, errors.New("offline") }
	if p := b2.targetParticipant(ctx, group, actPeer); p != "111@lid" {
		t.Fatalf("stale roster %q", p)
	}
	// A PN-addressed group keeps the phone number even with a LID known.
	b3, g3, _, _ := newActionFake(t)
	g3.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return pnGroupInfo(), nil }
	if p := b3.targetParticipant(ctx, group, actPeer); p != actPeer {
		t.Fatalf("PN group %q", p)
	}
	b.ctx = nil
	if p := b.lidOf(actPeer); p != "111@lid" {
		t.Fatalf("lidOf without ctx %q", p)
	}
}

func TestPinTrimKeepsThree(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	ctx := context.Background()
	now := time.Now()
	for i, id := range []string{"a", "b", "c", "d"} {
		seed(t, b, actDM, actDM, id, now.Add(time.Duration(i)*time.Second), id)
	}
	// Pins in one second order by (pinned_at, message ID): a is the oldest.
	for _, id := range []string{"a", "b", "c", "d"} {
		if err := b.PinMessage(ctx, actDM, id, true); err != nil {
			t.Fatal(err)
		}
	}
	pins, _ := b.st().PinnedMessages(actDM)
	if len(pins) != 3 || pins[0].MessageID != "b" {
		t.Fatalf("stored pins %+v", pins)
	}
	// An incoming fourth pin trims too.
	seed(t, b, actDM, actDM, "e", now.Add(5*time.Second), "e")
	b.handleEvent(msgEvent(actDM, actDM, "pe", false, now.Add(10*time.Second), pinEvent("e", true)))
	pins, _ = b.st().PinnedMessages(actDM)
	if len(pins) != 3 || pins[2].MessageID != "e" {
		t.Fatalf("after incoming pin %+v", pins)
	}
	// A closed store is ignored.
	_ = b.st().Close()
	b.trimPins(actDM)
}

func TestSavePinNoticeConcurrent(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	seed(t, b, actDM, actDM, "m1", t0, "x")
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b.savePinNotice(actDM, "n1", actDM, "m1", t0, true)
		}()
	}
	wg.Wait()
	if n := len(notices(t, b, actDM)); n != 1 {
		t.Fatalf("%d notices", n)
	}
	if evs := ofType(drain(b), model.EventNewMessage); len(evs) != 1 {
		t.Fatalf("%d EventNewMessage", len(evs))
	}
}

func TestDeleteForMeRetryAfterResync(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	var mu sync.Mutex
	calls := 0
	g.sendAppState = func(context.Context, appstate.PatchInfo) error {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 1 {
			return errors.New("conflict")
		}
		return nil
	}
	seed(t, b, actDM, actDM, "d1", t0, "x")
	lg := &recordLog{}
	b.log = lg
	if err := b.DeleteForMe(context.Background(), actDM, []string{"d1"}); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	if calls != 2 || g.count("FetchAppState") == 0 || strings.Contains(logged(lg), "deleted here only") {
		t.Fatalf("retry: calls %d fetches %d log %q", calls, g.count("FetchAppState"), logged(lg))
	}
	// Disconnected before the background send: nothing sent, nothing logged as failure.
	seed(t, b, actDM, actDM, "d2", t0, "y")
	b.appQ.flush.Lock()
	if err := b.DeleteForMe(context.Background(), actDM, []string{"d2"}); err != nil {
		t.Fatal(err)
	}
	g.setConnected(false)
	b.appQ.flush.Unlock()
	waitTasks(b)
	if calls != 2 {
		t.Fatalf("sent while disconnected: %d", calls)
	}
}

func TestDeleteForMeUnreadAndMedia(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	ctx := context.Background()
	seed(t, b, actDM, actDM, "u1", t0, "one")
	seed(t, b, actDM, actDM, "u2", t0.Add(time.Second), "two")
	if c := mustChat(t, b, actDM); c.Unread != 2 {
		t.Fatalf("unread %d", c.Unread)
	}
	sha := []byte("0123456789abcdef0123456789abcdef")
	if err := b.st().SaveMedia(actDM, "u2", store.Media{Type: 1, Mimetype: "image/jpeg", FileSHA256: sha}); err != nil {
		t.Fatal(err)
	}
	write := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	thumb := b.thumbCachePath(actDM, "u2")
	media, _ := b.mediaCachePath(sha, "image/jpeg", "")
	keyed := b.mediaKeyedPath(actDM, "u2", "image/jpeg", "")
	for _, p := range []string{thumb, media, keyed} {
		write(p)
	}
	drain(b)
	if err := b.DeleteForMe(ctx, actDM, []string{"u2"}); err != nil {
		t.Fatal(err)
	}
	ups := ofType(drain(b), model.EventChatUpdate)
	if len(ups) != 1 || ups[0].Chat.Unread != 1 {
		t.Fatalf("chat updates %+v", ups)
	}
	for _, p := range []string{thumb, media, keyed} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s kept: %v", p, err)
		}
	}
	// A download shared with a forwarded copy stays.
	seed(t, b, actPeer, actPeer, "f1", t0, "fwd")
	seed(t, b, actDM, actDM, "u3", t0.Add(2*time.Second), "three")
	for _, k := range [][2]string{{actPeer, "f1"}, {actDM, "u3"}} {
		if err := b.st().SaveMedia(k[0], k[1], store.Media{Type: 1, Mimetype: "image/jpeg", FileSHA256: sha}); err != nil {
			t.Fatal(err)
		}
	}
	write(media)
	if err := b.DeleteForMe(ctx, actDM, []string{"u3"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(media); err != nil {
		t.Fatalf("shared download removed: %v", err)
	}
	// A path that cannot be removed is logged (a non-empty directory).
	lg := &recordLog{}
	b.log = lg
	seed(t, b, actDM, actDM, "u4", t0.Add(3*time.Second), "four")
	write(filepath.Join(b.thumbCachePath(actDM, "u4"), "child"))
	if err := b.DeleteForMe(ctx, actDM, []string{"u4"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logged(lg), "remove cached") {
		t.Fatalf("log %q", logged(lg))
	}
	// Without cache dirs nothing is touched.
	b.paths.thumbs, b.paths.media = "", ""
	b.removeCachedMedia(actDM, store.DeleteResult{Removed: []string{"x"}, Media: []store.DeletedMedia{{MessageID: "x", FileSHA256: sha}}})
}
