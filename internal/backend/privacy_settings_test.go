package backend

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// privacyWA is a fakeWA with the server's privacy settings.
type privacyWA struct {
	*fakeWA
	pmu      sync.Mutex
	p        types.PrivacySettings
	fetchErr error
	fetches  []bool   // ignoreCache of each fetch
	sets     []string // "category=value" of each successful set
	tries    int
	setErr   func(name types.PrivacySettingType, value types.PrivacySetting, try int) error
	nilReply bool

	// modelCache makes it behave like whatsmeow's client: the cache is a
	// pointer swapped atomically; a fetch without ignoreCache returns it
	// once set; a fresh fetch stores its new struct as the cache and
	// returns that same pointer; SetPrivacySetting copies the cache and
	// stores a new struct; a phone change rewrites the cached struct's
	// fields IN PLACE without a lock (phoneChange), as whatsmeow's
	// notification handler does.
	modelCache bool
	cache      atomic.Pointer[types.PrivacySettings]
}

// phoneChange models a privacy change made on the phone as whatsmeow
// handles its notification: the cache (fetched first when empty) and the
// server get the value, then events.PrivacySettings is dispatched with
// only the Changed flag (NewSettings is never set).
func (w *privacyWA) phoneChange(cat types.PrivacySettingType, v types.PrivacySetting) {
	w.pmu.Lock()
	switch cat {
	case types.PrivacySettingTypeReadReceipts:
		w.p.ReadReceipts = v
	case types.PrivacySettingTypeMessages:
		w.p.Messages = v
	}
	fresh := w.p
	w.pmu.Unlock()
	c := w.cache.Load()
	if c == nil {
		c = &fresh
	} else {
		// In place, unlocked: exactly what whatsmeow does.
		switch cat {
		case types.PrivacySettingTypeReadReceipts:
			c.ReadReceipts = v
		case types.PrivacySettingTypeMessages:
			c.Messages = v
		}
	}
	w.cache.Store(c)
	evt := &events.PrivacySettings{}
	switch cat {
	case types.PrivacySettingTypeReadReceipts:
		evt.ReadReceiptsChanged = true
	case types.PrivacySettingTypeMessages:
		evt.MessagesChanged = true
	default:
		evt.LastSeenChanged = true
	}
	w.fakeWA.emit(evt)
}

func newPrivacyWA(fk *fakeWA) *privacyWA {
	return &privacyWA{fakeWA: fk, p: types.PrivacySettings{
		ReadReceipts: types.PrivacySettingAll, Messages: types.PrivacySettingAll, Defense: types.PrivacySettingOff,
	}}
}

func (w *privacyWA) TryFetchPrivacySettings(ctx context.Context, ignoreCache bool) (*types.PrivacySettings, error) {
	w.pmu.Lock()
	defer w.pmu.Unlock()
	w.fetches = append(w.fetches, ignoreCache)
	if c := w.cache.Load(); w.modelCache && !ignoreCache && c != nil {
		return c, nil // whatsmeow hands out its cache pointer
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if w.fetchErr != nil {
		return nil, w.fetchErr
	}
	if w.nilReply {
		return nil, nil
	}
	p := w.p
	if w.modelCache {
		w.cache.Store(&p) // the returned struct IS the new cache
	}
	return &p, nil
}

func (w *privacyWA) SetPrivacySetting(ctx context.Context, name types.PrivacySettingType, value types.PrivacySetting) (types.PrivacySettings, error) {
	w.pmu.Lock()
	defer w.pmu.Unlock()
	w.tries++
	if err := ctx.Err(); err != nil {
		return types.PrivacySettings{}, err
	}
	if w.setErr != nil {
		if err := w.setErr(name, value, w.tries); err != nil {
			return types.PrivacySettings{}, err
		}
	}
	switch name {
	case types.PrivacySettingTypeReadReceipts:
		w.p.ReadReceipts = value
	case types.PrivacySettingTypeMessages:
		w.p.Messages = value
	}
	w.sets = append(w.sets, string(name)+"="+string(value))
	if w.modelCache {
		c := w.p
		w.cache.Store(&c)
	}
	return w.p, nil
}

func (w *privacyWA) setLog() []string {
	w.pmu.Lock()
	defer w.pmu.Unlock()
	return slices.Clone(w.sets)
}

// m6sTestPrivacy is a backend on a paired, connected client with privacy
// settings.
func m6sTestPrivacy(t *testing.T) (*Backend, *privacyWA) {
	t.Helper()
	b, fk := newPairedFake(t)
	pw := newPrivacyWA(fk)
	setClient(b, pw)
	return b, pw
}

func TestPrivacyFrom(t *testing.T) {
	P := func(rr, msg types.PrivacySetting) types.PrivacySettings {
		return types.PrivacySettings{ReadReceipts: rr, Messages: msg, Defense: types.PrivacySettingOnStandard}
	}
	for _, c := range []struct {
		p     types.PrivacySettings
		st    privacyState
		known bool
	}{
		{P("all", "all"), privacyState{true, false}, true},
		{P("none", "contacts"), privacyState{false, true}, true},
		{P("all", "contacts"), privacyState{true, true}, true},
		{P("", "all"), privacyState{false, false}, false},
		{P("all", ""), privacyState{true, false}, false},
		{P("contacts", "none"), privacyState{false, false}, false},
		{types.PrivacySettings{}, privacyState{}, false},
	} {
		st, known := privacyFrom(c.p)
		if st != c.st || known != c.known {
			t.Errorf("%+v → %+v %v, want %+v %v", c.p, st, known, c.st, c.known)
		}
	}
	// Defense never drives BlockUnknown.
	if st, _ := privacyFrom(types.PrivacySettings{ReadReceipts: "all", Messages: "all", Defense: "on_standard"}); st.BlockUnknown {
		t.Error("defense on_standard read as block unknown")
	}
	// privacyMerge keeps stored values for unknown categories.
	base := privacyState{ReadReceipts: false, BlockUnknown: true}
	if got := privacyMerge(types.PrivacySettings{ReadReceipts: "all"}, base); got != (privacyState{true, true}) {
		t.Errorf("merge %+v", got)
	}
	if got := privacyMerge(types.PrivacySettings{Messages: "all"}, base); got != (privacyState{false, false}) {
		t.Errorf("merge %+v", got)
	}
	if got := privacyMerge(types.PrivacySettings{}, base); got != base {
		t.Errorf("merge %+v", got)
	}
	for _, c := range []struct {
		cat  types.PrivacySettingType
		on   bool
		want types.PrivacySetting
	}{
		{types.PrivacySettingTypeReadReceipts, true, "all"},
		{types.PrivacySettingTypeReadReceipts, false, "none"},
		{types.PrivacySettingTypeMessages, true, "contacts"},
		{types.PrivacySettingTypeMessages, false, "all"},
	} {
		if got := privacyValue(c.cat, c.on); got != c.want {
			t.Errorf("value %s %v = %s", c.cat, c.on, got)
		}
	}
	if privacyOf(model.Settings{ReadReceipts: true}) != (privacyState{ReadReceipts: true}) {
		t.Error("privacyOf")
	}
}

func TestFetchPrivacy(t *testing.T) {
	ctx := context.Background()
	base := privacyState{ReadReceipts: true}
	// Not logged in, offline, no privacy API.
	b0, _ := newFakeBackend(t, newFakeWA())
	if _, err := b0.fetchPrivacy(ctx, base); !errors.Is(err, ErrNotReady) {
		t.Errorf("unpaired %v", err)
	}
	b1, fk1 := newPairedFake(t)
	if _, err := b1.fetchPrivacy(ctx, base); !errors.Is(err, model.ErrUnsupported) {
		t.Errorf("no privacy API %v", err)
	}
	fk1.setConnected(false)
	if _, err := b1.fetchPrivacy(ctx, base); !errors.Is(err, ErrNotReady) {
		t.Errorf("offline %v", err)
	}
	if _, err := backendWithClient(nil).privacyClientOf(); !errors.Is(err, ErrNotReady) {
		t.Errorf("no client %v", err)
	}

	b, pw := m6sTestPrivacy(t)
	pw.p.ReadReceipts, pw.p.Messages = "none", "contacts"
	st, err := b.fetchPrivacy(ctx, base)
	if err != nil || st != (privacyState{false, true}) {
		t.Fatalf("fetch %+v %v", st, err)
	}
	if len(pw.fetches) != 1 || !pw.fetches[0] {
		t.Fatalf("fetch must bypass the cache: %v", pw.fetches)
	}
	pw.fetchErr = errors.New("iq timeout")
	if st, err := b.fetchPrivacy(ctx, base); err == nil || st != base {
		t.Fatalf("error %+v %v", st, err)
	}
	pw.fetchErr, pw.nilReply = nil, true
	if _, err := b.fetchPrivacy(ctx, base); err == nil {
		t.Fatal("nil reply accepted")
	}
	// The fetch is bounded.
	pw.nilReply = false
	old := privacyFetchTimeout
	privacyFetchTimeout = time.Nanosecond
	defer func() { privacyFetchTimeout = old }()
	time.Sleep(time.Millisecond)
	if _, err := b.fetchPrivacy(ctx, base); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout %v", err)
	}
}

func TestApplyPrivacyOnlyChanged(t *testing.T) {
	ctx := context.Background()
	b, pw := m6sTestPrivacy(t)
	on := privacyState{ReadReceipts: true}
	if err := b.applyPrivacy(ctx, on, on); err != nil || len(pw.setLog()) != 0 || len(pw.fetches) != 0 {
		t.Fatalf("unchanged sent something: %v %v", err, pw.setLog())
	}
	// Read receipts only: no support check fetch.
	if err := b.applyPrivacy(ctx, on, privacyState{}); err != nil {
		t.Fatal(err)
	}
	if got := pw.setLog(); !slices.Equal(got, []string{"readreceipts=none"}) || len(pw.fetches) != 0 {
		t.Fatalf("sets %v fetches %v", got, pw.fetches)
	}
	// Block unknown only.
	if err := b.applyPrivacy(ctx, privacyState{}, privacyState{BlockUnknown: true}); err != nil {
		t.Fatal(err)
	}
	if got := pw.setLog(); got[len(got)-1] != "messages=contacts" || len(got) != 2 {
		t.Fatalf("sets %v", got)
	}
	if !pw.fetches[0] {
		// whatsmeow's cached struct is rewritten in place by its
		// notification handler: only a fresh fetch is a private copy.
		t.Fatal("support check must fetch fresh, not read the shared cache")
	}
	// Both: read receipts first.
	if err := b.applyPrivacy(ctx, privacyState{false, true}, privacyState{true, false}); err != nil {
		t.Fatal(err)
	}
	if got := pw.setLog()[2:]; !slices.Equal(got, []string{"readreceipts=all", "messages=all"}) {
		t.Fatalf("order %v", got)
	}
	// Account without the category: refused, nothing sent.
	pw.p.Messages = ""
	n := len(pw.setLog())
	if err := b.applyPrivacy(ctx, privacyState{true, false}, privacyState{false, true}); !errors.Is(err, model.ErrUnsupported) {
		t.Fatalf("no category: %v", err)
	}
	if len(pw.setLog()) != n {
		t.Fatal("sent despite the refusal")
	}
	pw.fetchErr = errors.New("down")
	if err := b.applyPrivacy(ctx, privacyState{}, privacyState{BlockUnknown: true}); err == nil {
		t.Fatal("support check error ignored")
	}
	pw.fetchErr, pw.nilReply = nil, true
	if err := b.applyPrivacy(ctx, privacyState{}, privacyState{BlockUnknown: true}); !errors.Is(err, model.ErrUnsupported) {
		t.Fatalf("nil support reply: %v", err)
	}
	// Offline and without the API.
	pw.fakeWA.setConnected(false)
	if err := b.applyPrivacy(ctx, privacyState{}, on); !errors.Is(err, ErrNotReady) {
		t.Fatalf("offline %v", err)
	}
	b2, _ := newPairedFake(t)
	if err := b2.applyPrivacy(ctx, privacyState{}, on); !errors.Is(err, model.ErrUnsupported) {
		t.Fatalf("no API %v", err)
	}
}

func TestApplyPrivacyRollback(t *testing.T) {
	ctx := context.Background()
	b, pw := m6sTestPrivacy(t)
	boom := errors.New("boom")
	// The second category fails: the first is restored.
	pw.setErr = func(name types.PrivacySettingType, _ types.PrivacySetting, _ int) error {
		if name == types.PrivacySettingTypeMessages {
			return boom
		}
		return nil
	}
	err := b.applyPrivacy(ctx, privacyState{true, false}, privacyState{false, true})
	if !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	if got := pw.setLog(); !slices.Equal(got, []string{"readreceipts=none", "readreceipts=all"}) {
		t.Fatalf("rollback %v", got)
	}
	if pw.p.ReadReceipts != "all" || pw.p.Messages != "all" {
		t.Fatalf("server left at %+v", pw.p)
	}
	// The first fails: nothing to roll back.
	pw.sets, pw.setErr = nil, func(types.PrivacySettingType, types.PrivacySetting, int) error { return boom }
	if err := b.applyPrivacy(ctx, privacyState{true, false}, privacyState{false, true}); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	if len(pw.setLog()) != 0 {
		t.Fatalf("sets %v", pw.setLog())
	}
	// The rollback itself fails: logged, original error returned.
	pw.tries = 0
	pw.setErr = func(_ types.PrivacySettingType, _ types.PrivacySetting, try int) error {
		if try == 1 {
			return nil
		}
		return boom
	}
	if err := b.applyPrivacy(ctx, privacyState{true, false}, privacyState{false, true}); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	// A cancelled caller context still gets its rollback (own context).
	pw.sets, pw.tries = nil, 0
	pw.p = types.PrivacySettings{ReadReceipts: "all", Messages: "all"}
	cctx, cancel := context.WithCancel(ctx)
	pw.setErr = func(name types.PrivacySettingType, _ types.PrivacySetting, try int) error {
		if try == 1 {
			cancel() // the caller gives up right after the first change
			return nil
		}
		if try == 2 {
			return context.Canceled
		}
		return nil
	}
	if err := b.applyPrivacy(cctx, privacyState{true, false}, privacyState{false, true}); err == nil {
		t.Fatal("cancel ignored")
	}
	if pw.p.ReadReceipts != "all" {
		t.Fatalf("not rolled back after cancel: %+v %v", pw.p, pw.setLog())
	}
}

func TestPrivacyUndo(t *testing.T) {
	b, pw := m6sTestPrivacy(t)
	b.privacyUndo(privacyState{true, false}, privacyState{true, false})
	if len(pw.setLog()) != 0 {
		t.Fatal("undo of nothing sent")
	}
	b.privacyUndo(privacyState{false, true}, privacyState{true, false})
	if got := pw.setLog(); !slices.Equal(got, []string{"readreceipts=all", "messages=all"}) {
		t.Fatalf("undo %v", got)
	}
	pw.fakeWA.setConnected(false)
	b.privacyUndo(privacyState{false, true}, privacyState{true, false}) // logged only
	if len(pw.setLog()) != 2 {
		t.Fatal("undo while offline sent")
	}
}
