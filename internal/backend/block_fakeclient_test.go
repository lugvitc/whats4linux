package backend

import (
	"context"
	"sync"
	"testing"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// blockFakeWA adds the blocklist methods (waBlockClient) to fakeWA.
type blockFakeWA struct {
	*fakeWA

	bmu     sync.Mutex
	get     func(ctx context.Context, dhash string) (*types.Blocklist, error)
	update  func(ctx context.Context, jid types.JID, action events.BlocklistChangeAction, dhash string) (*types.Blocklist, error)
	updates []blockUpdateCall
}

type blockUpdateCall struct {
	JID    string
	Action events.BlocklistChangeAction
	DHash  string
}

var _ waBlockClient = (*blockFakeWA)(nil)

func (f *blockFakeWA) GetBlocklist(ctx context.Context, dhash string) (*types.Blocklist, error) {
	f.record("GetBlocklist")
	f.bmu.Lock()
	get := f.get
	f.bmu.Unlock()
	if get != nil {
		return get(ctx, dhash)
	}
	return &types.Blocklist{}, nil
}

func (f *blockFakeWA) UpdateBlocklist(ctx context.Context, jid types.JID, action events.BlocklistChangeAction, dhash string) (*types.Blocklist, error) {
	f.record("UpdateBlocklist")
	f.bmu.Lock()
	f.updates = append(f.updates, blockUpdateCall{jid.String(), action, dhash})
	update := f.update
	f.bmu.Unlock()
	if update != nil {
		return update(ctx, jid, action, dhash)
	}
	return nil, nil
}

func (f *blockFakeWA) setGet(g func(ctx context.Context, dhash string) (*types.Blocklist, error)) {
	f.bmu.Lock()
	f.get = g
	f.bmu.Unlock()
}

func (f *blockFakeWA) updateCalls() []blockUpdateCall {
	f.bmu.Lock()
	defer f.bmu.Unlock()
	return append([]blockUpdateCall(nil), f.updates...)
}

// blockList builds a blocklist from LID/PN pairs ("" = absent).
func blockList(dhash string, pairs ...string) *types.Blocklist {
	bl := &types.Blocklist{DHash: dhash}
	for i := 0; i+1 < len(pairs); i += 2 {
		it := types.BlocklistItem{Active: true}
		if pairs[i] != "" {
			it.LID = jid(pairs[i])
		}
		if pairs[i+1] != "" {
			it.PN = jid(pairs[i+1])
		}
		bl.Items = append(bl.Items, it)
	}
	return bl
}

// newBlockFake is a backend on a paired, connected blockFakeWA whose
// blocklist initially holds list.
func newBlockFake(t *testing.T, list *types.Blocklist) (*Backend, *blockFakeWA) {
	t.Helper()
	b, fk := newPairedFake(t)
	bf := &blockFakeWA{fakeWA: fk}
	bf.get = func(context.Context, string) (*types.Blocklist, error) { return list, nil }
	setClient(b, bf)
	drain(b)
	return b, bf
}
