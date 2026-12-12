package backend

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

const (
	blkPN  = "999@s.whatsapp.net" // fake LID map: 111@lid <-> 999
	blkLID = "111@lid"
)

func blockCanon(j types.JID) types.JID {
	return canonicalJID(context.Background(), newFakeLIDs("111", "999"), j)
}

func TestBlockSet(t *testing.T) {
	bl := blockList("h1",
		blkLID, blkPN, // PN + LID
		"222@lid", "", // unmapped LID
		"111@lid", "", // mapped LID without PN: same user as the first
		"", "", // empty item
	)
	bl.Items = append(bl.Items, types.BlocklistItem{LID: jid("333:4@lid"), Active: false}) // inactive: still blocked
	set, dhash := blockSet(bl, blockCanon)
	want := map[string]string{
		blkLID: blkPN, blkPN: blkPN,
		"222@lid": "222@lid",
		"333@lid": "333@lid",
	}
	if dhash != "h1" || !reflect.DeepEqual(set, want) {
		t.Fatalf("set %v dhash %q", set, dhash)
	}
	if set, dhash := blockSet(nil, blockCanon); len(set) != 0 || dhash != "" {
		t.Fatalf("nil list: %v %q", set, dhash)
	}
	// PN-only item (PN addressing mode).
	set, _ = blockSet(blockList("", "", "555@s.whatsapp.net"), blockCanon)
	if !reflect.DeepEqual(set, map[string]string{dm: dm}) {
		t.Fatalf("pn only %v", set)
	}
}

func TestBlockDiff(t *testing.T) {
	prev := map[string]string{"222@lid": "222@lid", dm: dm}
	// 222's PN became known: same user, no change; dm unblocked; 777 blocked.
	next := map[string]string{"222@lid": "333@s.whatsapp.net", "333@s.whatsapp.net": "333@s.whatsapp.net", "1@s.whatsapp.net": "1@s.whatsapp.net"}
	got := blockDiff(prev, next)
	want := []blockChange{{JID: "1@s.whatsapp.net", Blocked: true}, {JID: dm}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diff %+v", got)
	}
	if d := blockDiff(nil, nil); d != nil {
		t.Fatalf("empty diff %+v", d)
	}
}

func TestBlockSetStateFn(t *testing.T) {
	set := map[string]string{}
	if !blockSetState(set, blkPN, []string{blkLID, blkPN}, true) || set[blkLID] != blkPN {
		t.Fatalf("block %v", set)
	}
	if blockSetState(set, blkPN, []string{blkPN}, true) {
		t.Fatal("second block changed")
	}
	set["x@lid"] = blkPN // another alias of the same user
	if !blockSetState(set, blkPN, []string{blkLID}, false) || len(set) != 0 {
		t.Fatalf("unblock left %v", set)
	}
	if blockSetState(set, blkPN, []string{blkPN}, false) {
		t.Fatal("second unblock changed")
	}
}

func TestBlockUserJID(t *testing.T) {
	for _, s := range []string{"", "x@@", "@s.whatsapp.net", group, "1@newsletter", "status@broadcast",
		"1@broadcast", "garbage", strings.Repeat("1", 10<<10) + "@s.whatsapp.net", "1@g.us"} {
		if _, err := blockUserJID(s); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%.40q: %v", s, err)
		}
	}
	for in, want := range map[string]string{dm: dm, "555:7@s.whatsapp.net": dm, blkLID: blkLID} {
		if j, err := blockUserJID(in); err != nil || j.String() != want {
			t.Errorf("%q -> %v %v", in, j, err)
		}
	}
}

func TestIsBlockedLoadsOnce(t *testing.T) {
	b, bf := newBlockFake(t, nil)
	release := make(chan struct{})
	var fetches atomic.Int32
	bf.setGet(func(ctx context.Context, dhash string) (*types.Blocklist, error) {
		fetches.Add(1)
		if dhash != "" {
			t.Errorf("dhash %q", dhash)
		}
		<-release
		return blockList("h1", blkLID, blkPN), nil
	})
	ctx := context.Background()
	var wg sync.WaitGroup
	results := make([]bool, 16)
	errs := make([]error, 16)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			target := blkPN
			if i%2 == 1 {
				target = blkLID
			}
			results[i], errs[i] = b.IsBlocked(ctx, target)
		}()
	}
	close(release)
	wg.Wait()
	for i := range results {
		if errs[i] != nil || !results[i] {
			t.Fatalf("call %d: %v %v", i, results[i], errs[i])
		}
	}
	if n := fetches.Load(); n != 1 {
		t.Fatalf("%d fetches", n)
	}
	if got, err := b.IsBlocked(ctx, dm); err != nil || got {
		t.Fatalf("dm blocked=%v %v", got, err)
	}
	if bf.count("GetBlocklist") != 1 {
		t.Fatal("cache not used")
	}
	if evs := ofType(drain(b), model.EventBlockChanged); len(evs) != 0 {
		t.Fatalf("first load published %+v", evs)
	}
}

func TestIsBlockedOffline(t *testing.T) {
	b, bf := newBlockFake(t, blockList("h", "", dm))
	ctx := context.Background()
	bf.setConnected(false)
	if _, err := b.IsBlocked(ctx, dm); !errors.Is(err, ErrNotReady) {
		t.Fatalf("offline before load: %v", err)
	}
	if bf.count("GetBlocklist") != 0 {
		t.Fatal("fetched while offline")
	}
	bf.setConnected(true)
	if got, err := b.IsBlocked(ctx, dm); err != nil || !got {
		t.Fatalf("online: %v %v", got, err)
	}
	bf.setConnected(false)
	if got, err := b.IsBlocked(ctx, dm); err != nil || !got {
		t.Fatalf("offline after load: %v %v", got, err)
	}
	// Unpaired: not ready; a loaded cache still answers.
	bf.dev.ID = nil
	if got, err := b.IsBlocked(ctx, dm); err != nil || !got {
		t.Fatalf("unpaired after load: %v %v", got, err)
	}
	nb, _ := newFakeBackend(t, newFakeWA())
	if _, err := nb.IsBlocked(ctx, dm); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired: %v", err)
	}
}

func TestIsBlockedErrors(t *testing.T) {
	ctx := context.Background()
	b, bf := newBlockFake(t, nil)
	if _, err := b.IsBlocked(ctx, group); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("group: %v", err)
	}
	boom := errors.New("boom")
	bf.setGet(func(context.Context, string) (*types.Blocklist, error) { return nil, boom })
	if _, err := b.IsBlocked(ctx, dm); !errors.Is(err, boom) {
		t.Fatalf("fetch error: %v", err)
	}
	bf.setGet(func(context.Context, string) (*types.Blocklist, error) { return nil, nil })
	if _, err := b.IsBlocked(ctx, dm); !errors.Is(err, errNoBlocklist) {
		t.Fatalf("nil list: %v", err)
	}
	if b.blocks().isLoaded() {
		t.Fatal("failed fetch marked loaded")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.IsBlocked(cctx, dm); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	// A caller waiting for another loader gives up with its context.
	c := b.blocks()
	c.load <- struct{}{}
	wctx, wcancel := context.WithCancel(ctx)
	go wcancel()
	if _, err := b.IsBlocked(wctx, dm); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting loader: %v", err)
	}
	<-c.load
	// Without blocklist support.
	plain, _ := newPairedFake(t)
	if _, err := plain.IsBlocked(ctx, dm); !errors.Is(err, model.ErrUnsupported) {
		t.Fatalf("unsupported: %v", err)
	}
	_ = b.Close()
	if _, err := b.IsBlocked(ctx, dm); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestSetBlocked(t *testing.T) {
	ctx := context.Background()
	b, bf := newBlockFake(t, blockList("h1", blkLID, blkPN))
	bf.update = func(_ context.Context, j types.JID, action events.BlocklistChangeAction, dhash string) (*types.Blocklist, error) {
		if action == events.BlocklistChangeActionBlock {
			return blockList("h2", blkLID, blkPN, "", j.String()), nil
		}
		return blockList("h3"), nil
	}
	if err := b.SetBlocked(ctx, dm, true); err != nil {
		t.Fatal(err)
	}
	evs := ofType(drain(b), model.EventBlockChanged)
	if len(evs) != 1 || evs[0].JID != dm || !evs[0].Enabled {
		t.Fatalf("block events %+v", evs)
	}
	if calls := bf.updateCalls(); len(calls) != 1 || calls[0] != (blockUpdateCall{dm, events.BlocklistChangeActionBlock, "h1"}) {
		t.Fatalf("update calls %+v", calls)
	}
	if got, _ := b.IsBlocked(ctx, dm); !got {
		t.Fatal("not blocked after SetBlocked")
	}
	// Already blocked: no network, no event (by either form).
	if err := b.SetBlocked(ctx, dm, true); err != nil {
		t.Fatal(err)
	}
	if err := b.SetBlocked(ctx, blkLID, true); err != nil {
		t.Fatal(err)
	}
	if n := len(bf.updateCalls()); n != 1 {
		t.Fatalf("%d updates for no-ops", n)
	}
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("no-op events %+v", evs)
	}
	// Unblock by LID: sent as the canonical PN; both users unblocked by the returned list.
	if err := b.SetBlocked(ctx, blkLID, false); err != nil {
		t.Fatal(err)
	}
	calls := bf.updateCalls()
	if last := calls[len(calls)-1]; last != (blockUpdateCall{blkPN, events.BlocklistChangeActionUnblock, "h2"}) {
		t.Fatalf("unblock call %+v", last)
	}
	evs = ofType(drain(b), model.EventBlockChanged)
	if fmt.Sprintf("%s %v %s %v %d", evs[0].JID, evs[0].Enabled, evs[1].JID, evs[1].Enabled, len(evs)) != dm+" false "+blkPN+" false 2" {
		t.Fatalf("unblock events %+v", evs)
	}
	// Unblocking a user that is not blocked: no-op.
	if err := b.SetBlocked(ctx, "1@s.whatsapp.net", false); err != nil || len(bf.updateCalls()) != 2 {
		t.Fatalf("unblock no-op: %v", err)
	}
}

func TestSetBlockedServerOmitsList(t *testing.T) {
	ctx := context.Background()
	b, bf := newBlockFake(t, blockList("h1", "", "1@s.whatsapp.net"))
	// nil list (hash matched): only the requested change, hash forgotten.
	if err := b.SetBlocked(ctx, dm, true); err != nil {
		t.Fatal(err)
	}
	c := b.blocks()
	c.mu.Lock()
	dhash, n := c.dhash, len(c.set)
	c.mu.Unlock()
	if dhash != "" || n != 2 {
		t.Fatalf("dhash %q, %d entries", dhash, n)
	}
	// A returned list that lacks the target still records the change.
	bf.update = func(context.Context, types.JID, events.BlocklistChangeAction, string) (*types.Blocklist, error) {
		return blockList("h9", "", "1@s.whatsapp.net", "", dm), nil
	}
	if err := b.SetBlocked(ctx, "2@s.whatsapp.net", true); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.IsBlocked(ctx, "2@s.whatsapp.net"); !got {
		t.Fatal("target missing from the cache")
	}
	evs := ofType(drain(b), model.EventBlockChanged)
	if len(evs) != 2 || evs[0].JID != dm || evs[1].JID != "2@s.whatsapp.net" {
		t.Fatalf("events %+v", evs)
	}
}

func TestSetBlockedInvalid(t *testing.T) {
	ctx := context.Background()
	b, bf := newBlockFake(t, nil)
	for _, s := range []string{group, "1@newsletter", "status@broadcast", "", "x@@",
		strings.Repeat("9", 10<<10) + "@s.whatsapp.net", "777@s.whatsapp.net", "777:3@s.whatsapp.net", "778@lid"} {
		if err := b.SetBlocked(ctx, s, true); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%.40q: %v", s, err)
		}
	}
	if bf.count("GetBlocklist")+bf.count("UpdateBlocklist") != 0 {
		t.Fatal("network for invalid input")
	}
}

func TestSetBlockedErrorKeepsCache(t *testing.T) {
	ctx := context.Background()
	b, bf := newBlockFake(t, blockList("h1", "", "1@s.whatsapp.net"))
	boom := errors.New("boom")
	bf.update = func(context.Context, types.JID, events.BlocklistChangeAction, string) (*types.Blocklist, error) {
		return nil, boom
	}
	if err := b.SetBlocked(ctx, dm, true); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	if got, _ := b.IsBlocked(ctx, dm); got {
		t.Fatal("cache changed on error")
	}
	if got, _ := b.IsBlocked(ctx, "1@s.whatsapp.net"); !got {
		t.Fatal("cache lost on error")
	}
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("events on error %+v", evs)
	}
}

func TestSetBlockedStates(t *testing.T) {
	ctx := context.Background()
	// Offline before the first load.
	b, bf := newBlockFake(t, nil)
	bf.setConnected(false)
	if err := b.SetBlocked(ctx, dm, true); !errors.Is(err, ErrNotReady) {
		t.Fatalf("offline: %v", err)
	}
	// Load fails.
	bf.setConnected(true)
	bf.setGet(func(context.Context, string) (*types.Blocklist, error) { return nil, errors.New("down") })
	if err := b.SetBlocked(ctx, dm, true); err == nil || bf.count("UpdateBlocklist") != 0 {
		t.Fatalf("load error: %v", err)
	}
	// Cancelled context.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := b.SetBlocked(cctx, dm, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	// Unpaired.
	nb, _ := newFakeBackend(t, newFakeWA())
	if err := nb.SetBlocked(ctx, dm, true); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired: %v", err)
	}
	// No blocklist support.
	plain, _ := newPairedFake(t)
	if err := plain.SetBlocked(ctx, dm, true); !errors.Is(err, model.ErrUnsupported) {
		t.Fatalf("unsupported: %v", err)
	}
	// Closed.
	_ = b.Close()
	if err := b.SetBlocked(ctx, dm, true); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestBlockCachePerSession(t *testing.T) {
	ctx := context.Background()
	b, _ := newBlockFake(t, blockList("h1", "", dm))
	b.newSession = func() (*session, error) {
		nf := &blockFakeWA{fakeWA: newFakeWA().pair()}
		nf.setConnected(true)
		return b.openTestSession(nf)
	}
	if got, _ := b.IsBlocked(ctx, dm); !got {
		t.Fatal("not blocked")
	}
	old := b.cur()
	if err := b.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	if b.blocks() == blocksOf(old) || b.blocks().isLoaded() {
		t.Fatal("new session sees the old blocklist")
	}
	if blocksOf(old).isLoaded() {
		t.Fatal("closed session kept its blocklist")
	}
	if got, err := b.IsBlocked(ctx, dm); err != nil || got {
		t.Fatalf("new account: %v %v", got, err)
	}
}

func TestBlockConcurrent(t *testing.T) {
	ctx := context.Background()
	b, bf := newBlockFake(t, blockList("h1"))
	bf.update = func(_ context.Context, j types.JID, action events.BlocklistChangeAction, _ string) (*types.Blocklist, error) {
		return nil, nil
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			target := fmt.Sprintf("%d@s.whatsapp.net", 100+i%4)
			_ = b.SetBlocked(ctx, target, i%2 == 0)
			_, _ = b.IsBlocked(ctx, target)
			b.handleEvent(&events.Blocklist{Changes: []events.BlocklistChange{{JID: jid(target), Action: events.BlocklistChangeActionUnblock}}})
		}()
	}
	wg.Wait()
	waitTasks(b)
}

func TestBlockDiffSorted(t *testing.T) {
	next := map[string]string{"3@lid": "3@lid", "1@lid": "1@lid", "2@lid": "2@lid"}
	got := blockDiff(nil, next)
	if len(got) != 3 || got[0].JID != "1@lid" || got[2].JID != "3@lid" {
		t.Fatalf("diff %+v", got)
	}
}

func TestBlockIsSelf(t *testing.T) {
	b, fk := newPairedFake(t)
	if !b.isSelf(fk, "x", []string{"778@lid"}) || !b.isSelf(fk, "777@s.whatsapp.net", nil) {
		t.Fatal("own JIDs not recognised")
	}
	bare := newFakeWA() // no ID, no LID
	if b.isSelf(bare, "777@s.whatsapp.net", []string{"778@lid"}) {
		t.Fatal("unpaired device has an identity")
	}
}
