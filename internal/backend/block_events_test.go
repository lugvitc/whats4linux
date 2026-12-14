package backend

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

func blockChg(j string, a events.BlocklistChangeAction) events.BlocklistChange {
	return events.BlocklistChange{JID: jid(j), Action: a}
}

func blockEvents(b *Backend) []string {
	var out []string
	for _, e := range ofType(drain(b), model.EventBlockChanged) {
		s := "-" + e.JID
		if e.Enabled {
			s = "+" + e.JID
		}
		out = append(out, s)
	}
	return out
}

func loadBlocks(t *testing.T, b *Backend) {
	t.Helper()
	if _, err := b.IsBlocked(context.Background(), dm); err != nil {
		t.Fatal(err)
	}
}

func TestBlocklistHookChanges(t *testing.T) {
	b, _ := newBlockFake(t, blockList("h1", blkLID, blkPN))
	loadBlocks(t, b)
	b.handleEvent(&events.Blocklist{DHash: "h2", PrevDHash: "h1", Changes: []events.BlocklistChange{
		blockChg(dm, events.BlocklistChangeActionBlock),
		blockChg(blkLID, events.BlocklistChangeActionBlock), // already blocked as its PN
		blockChg("222@s.whatsapp.net", events.BlocklistChangeActionUnblock),
		blockChg("333@s.whatsapp.net", "weird"),
		{Action: events.BlocklistChangeActionBlock}, // no JID
	}})
	if got := strings.Join(blockEvents(b), " "); got != "+"+dm {
		t.Fatalf("events %q", got)
	}
	c := b.blocks()
	c.mu.Lock()
	dhash := c.dhash
	c.mu.Unlock()
	if dhash != "h2" {
		t.Fatalf("dhash %q", dhash)
	}
	b.handleEvent(&events.Blocklist{DHash: "h3", Changes: []events.BlocklistChange{blockChg(blkLID, events.BlocklistChangeActionUnblock)}})
	if got := strings.Join(blockEvents(b), " "); got != "-"+blkPN {
		t.Fatalf("unblock events %q", got)
	}
	if got, _ := b.IsBlocked(context.Background(), blkPN); got {
		t.Fatal("still blocked")
	}
	// Unrelated events are ignored.
	b.handleEvent(&events.Connected{})
	b.handleEvent(&struct{}{})
	if got := blockEvents(b); len(got) != 0 {
		t.Fatalf("unrelated events %v", got)
	}
}

func TestBlocklistHookBeforeLoad(t *testing.T) {
	b, bf := newBlockFake(t, blockList("h1"))
	b.handleEvent(&events.Blocklist{DHash: "h2", PrevDHash: "zz", Changes: []events.BlocklistChange{
		blockChg(blkLID, events.BlocklistChangeActionBlock),
		blockChg(dm, events.BlocklistChangeActionUnblock),
	}})
	if got := strings.Join(blockEvents(b), " "); got != "+"+blkPN+" -"+dm {
		t.Fatalf("events %q", got)
	}
	b.handleEvent(&events.Blocklist{Action: events.BlocklistActionModify})
	waitTasks(b)
	if b.blocks().isLoaded() || bf.count("GetBlocklist") != 0 {
		t.Fatal("hook loaded the list")
	}
}

func TestBlocklistHookModifyDiff(t *testing.T) {
	b, bf := newBlockFake(t, blockList("h1", blkLID, blkPN))
	loadBlocks(t, b)
	bf.setGet(func(context.Context, string) (*types.Blocklist, error) {
		return blockList("h2", "", dm, "111@lid", ""), nil // 999 stays (as its LID), 555 added
	})
	b.handleEvent(&events.Blocklist{Action: events.BlocklistActionModify, DHash: "h2"})
	waitTasks(b)
	if got := strings.Join(blockEvents(b), " "); got != "+"+dm {
		t.Fatalf("modify events %q", got)
	}
	// Hash mismatch: the changes apply, then a refetch fixes the rest.
	bf.setGet(func(context.Context, string) (*types.Blocklist, error) {
		return blockList("h9", "", "1@s.whatsapp.net"), nil
	})
	b.handleEvent(&events.Blocklist{DHash: "h5", PrevDHash: "h4", Changes: []events.BlocklistChange{
		blockChg("2@s.whatsapp.net", events.BlocklistChangeActionBlock)}})
	waitTasks(b)
	want := "+2@s.whatsapp.net +1@s.whatsapp.net -2@s.whatsapp.net -555@s.whatsapp.net -999@s.whatsapp.net"
	if got := strings.Join(blockEvents(b), " "); got != want {
		t.Fatalf("mismatch events %q", got)
	}
	c := b.blocks()
	c.mu.Lock()
	dhash := c.dhash
	c.mu.Unlock()
	if dhash != "h9" {
		t.Fatalf("dhash %q", dhash)
	}
	// Matching previous hash: no refetch.
	n := bf.count("GetBlocklist")
	b.handleEvent(&events.Blocklist{DHash: "h10", PrevDHash: "h9"})
	waitTasks(b)
	if bf.count("GetBlocklist") != n {
		t.Fatal("refetched on a matching hash")
	}
}

func TestBlocklistRefetchFailures(t *testing.T) {
	b, bf := newBlockFake(t, blockList("h1", "", dm))
	lg := &recordLog{Logger: waLog.Noop}
	b.log = lg
	loadBlocks(t, b)
	bf.setGet(func(context.Context, string) (*types.Blocklist, error) { return nil, errors.New("down") })
	b.handleEvent(&events.Blocklist{Action: events.BlocklistActionModify})
	waitTasks(b)
	bf.setGet(func(context.Context, string) (*types.Blocklist, error) { return nil, nil })
	b.handleEvent(&events.Blocklist{Action: events.BlocklistActionModify})
	waitTasks(b)
	if got := blockEvents(b); len(got) != 0 {
		t.Fatalf("events after failed refetch %v", got)
	}
	if got, _ := b.IsBlocked(context.Background(), dm); !got {
		t.Fatal("failed refetch cleared the cache")
	}
	if l := logged(lg); !strings.Contains(l, "down") || !strings.Contains(l, errNoBlocklist.Error()) {
		t.Fatalf("log %q", l)
	}
	// Client without blocklist support: refetch does nothing.
	c := b.blocks()
	setClient(b, bf.fakeWA)
	b.handleEvent(&events.Blocklist{Action: events.BlocklistActionModify})
	waitTasks(b)
	c.mu.Lock()
	busy := c.refetching
	c.mu.Unlock()
	if busy {
		t.Fatal("refetch flag stuck")
	}
}

func TestBlocklistRefetchCoalesces(t *testing.T) {
	b, bf := newBlockFake(t, blockList("h1"))
	loadBlocks(t, b)
	gate := make(chan struct{})
	entered := make(chan struct{}, 4)
	bf.setGet(func(context.Context, string) (*types.Blocklist, error) {
		entered <- struct{}{}
		<-gate
		return blockList("h2", "", dm), nil
	})
	s := b.cur()
	c := b.blocks()
	b.refetchBlocklist(s, c)
	<-entered
	b.refetchBlocklist(s, c) // folded into one more run
	b.refetchBlocklist(s, c)
	close(gate)
	waitTasks(b)
	if n := bf.count("GetBlocklist"); n != 3 { // load + first run + one folded run
		t.Fatalf("%d fetches", n)
	}
	if got := strings.Join(blockEvents(b), " "); got != "+"+dm {
		t.Fatalf("events %q", got)
	}
	// A replaced session: the run does nothing.
	b.blocklistRefetchOnce(&session{}, c)
	if bf.count("GetBlocklist") != 3 {
		t.Fatal("refetched for another session")
	}
	// Closing backend: nothing starts and the flag is reset.
	markClosing(b)
	b.refetchBlocklist(s, c)
	c.mu.Lock()
	busy := c.refetching
	c.mu.Unlock()
	if busy {
		t.Fatal("flag set without a task")
	}
	// op refused (closing) inside the run.
	b.blocklistRefetchOnce(s, c)
	if bf.count("GetBlocklist") != 3 {
		t.Fatal("refetched while closing")
	}
}
