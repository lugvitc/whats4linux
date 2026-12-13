package backend

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

func TestBlankName(t *testing.T) {
	for _, s := range []string{"", " ", "\t\n", "\u200b", "\u200e\u200f", "\u2063", "\ufe0f", " \u00a0\u200d ", "\x00\x01",
		"\u3164", "\u115f\u1160", "\uffa0", "\u2800\u2800", " \u3164\u200b"} {
		if !blankName(s) {
			t.Errorf("blankName(%q) = false", s)
		}
	}
	for _, s := range []string{".", "a", " b ", "\u200bx", "😀", "\ufffd", "-", "\u3164a", "\u2801", "\uac00"} {
		if blankName(s) {
			t.Errorf("blankName(%q) = true", s)
		}
	}
}

func TestResolveChatChannelFallback(t *testing.T) {
	b, _ := newPairedFake(t)
	for _, name := range []string{"", "  ", "\u200b\u200e"} {
		c := b.resolveChat(model.Chat{ID: "120363182952726570@newsletter", Kind: model.ChatNewsletter, Name: name}, nil)
		if c.Name != "Channel" {
			t.Errorf("newsletter %q -> %q", name, c.Name)
		}
	}
	// A real name, even ".", is the channel's.
	if c := b.resolveChat(model.Chat{ID: "1@newsletter", Kind: model.ChatNewsletter, Name: "."}, nil); c.Name != "." {
		t.Errorf("dot -> %q", c.Name)
	}
	// Groups keep their fallback.
	if c := b.resolveChat(model.Chat{ID: "123-456@g.us", Kind: model.ChatGroup}, nil); c.Name != "123-456" {
		t.Errorf("group -> %q", c.Name)
	}
	if c := b.resolveChat(model.Chat{ID: "x", Kind: model.ChatNewsletter}, nil); c.Name != "Channel" {
		t.Errorf("bad JID -> %q", c.Name)
	}
}

// Unnamed channels are looked up at most once per channelListTTL each,
// with a bounded wait; a name that arrives is stored.
func TestListChannelsNameLookupsPaced(t *testing.T) {
	b, fk := newPairedFake(t)
	kn := model.ChatNewsletter
	blank := "\u200b"
	for _, p := range []store.ChatPatch{
		{JID: "1@newsletter", Kind: &kn},
		{JID: "2@newsletter", Kind: &kn, Name: &blank},
	} {
		if err := b.st().UpsertChat(p); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Unix(1_800_000_000, 0)
	var mu sync.Mutex
	b.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	var deadlines []bool
	answer := "" // changed between listings only
	fk.newsletter = func(ctx context.Context, j types.JID) (*types.NewsletterMetadata, error) {
		_, ok := ctx.Deadline()
		mu.Lock()
		deadlines = append(deadlines, ok)
		mu.Unlock()
		if answer == "" {
			return &types.NewsletterMetadata{}, nil // suspended channels come back nameless
		}
		m := &types.NewsletterMetadata{}
		m.ThreadMeta.Name.Text = answer + j.User
		return m, nil
	}
	names := func() map[string]string {
		t.Helper()
		list, err := b.ListChannels(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, c := range list {
			out[c.ID] = c.Name
		}
		return out
	}
	if got := names(); got["1@newsletter"] != "Channel" || got["2@newsletter"] != "Channel" {
		t.Fatalf("names %v", got)
	}
	if n := fk.count("GetNewsletterInfo"); n != 2 {
		t.Fatalf("lookups %d", n)
	}
	for _, ok := range deadlines {
		if !ok {
			t.Fatal("lookup without a deadline")
		}
	}
	names() // within the TTL: no new lookups
	if n := fk.count("GetNewsletterInfo"); n != 2 {
		t.Fatalf("lookups within TTL %d", n)
	}
	mu.Lock()
	now = now.Add(channelListTTL)
	mu.Unlock()
	answer = "Name "
	if got := names(); got["1@newsletter"] != "Name 1" || got["2@newsletter"] != "Name 2" {
		t.Fatalf("names after TTL %v", got)
	}
	if c := mustChat(t, b, "2@newsletter"); c.Name != "Name 2" {
		t.Fatalf("stored %q", c.Name)
	}
	names() // named now: no lookups
	if n := fk.count("GetNewsletterInfo"); n != 4 {
		t.Fatalf("lookups %d", n)
	}
	// A failure is retried after the TTL too.
	empty := ""
	if err := b.st().UpsertChat(store.ChatPatch{JID: "3@newsletter", Kind: &kn, Name: &empty}); err != nil {
		t.Fatal(err)
	}
	fk.newsletter = func(context.Context, types.JID) (*types.NewsletterMetadata, error) { return nil, errors.New("gone") }
	names()
	names()
	if n := fk.count("GetNewsletterInfo"); n != 5 {
		t.Fatalf("lookups after failure %d", n)
	}
}

func TestStoreChannelMetaKeepsNameOverBlank(t *testing.T) {
	b, _ := newPairedFake(t)
	meta := &types.NewsletterMetadata{ID: types.NewJID("9", types.NewsletterServer)}
	meta.ThreadMeta.Name.Text = "Real"
	if id := b.storeChannelMeta(meta); id != "9@newsletter" {
		t.Fatalf("id %q", id)
	}
	meta.ThreadMeta.Name.Text = "\u200b "
	b.storeChannelMeta(meta)
	if c := mustChat(t, b, "9@newsletter"); c.Name != "Real" {
		t.Fatalf("name %q", c.Name)
	}
}

func TestFetchChannelNameEdges(t *testing.T) {
	b, fk := newPairedFake(t)
	if got := b.fetchChannelName(context.Background(), fk, "1.2.3@s.whatsapp.net"); got != "" {
		t.Fatalf("bad JID -> %q", got)
	}
	if n := fk.count("GetNewsletterInfo"); n != 0 {
		t.Fatalf("looked up a bad JID: %d", n)
	}
	fk.newsletter = func(context.Context, types.JID) (*types.NewsletterMetadata, error) { return nil, nil }
	if got := b.fetchChannelName(context.Background(), fk, "5@newsletter"); got != "" {
		t.Fatalf("nil info -> %q", got)
	}
	fk.newsletter = func(context.Context, types.JID) (*types.NewsletterMetadata, error) {
		m := &types.NewsletterMetadata{}
		m.ThreadMeta.Name.Text = "Late \xff"
		return m, nil
	}
	breakStore(t, b)
	if got := b.fetchChannelName(context.Background(), fk, "5@newsletter"); got != "Late \ufffd" {
		t.Fatalf("store failure -> %q", got) // still shown, valid UTF-8
	}
}

// unnamedChannels stores n channels without a name: "1@newsletter"….
func unnamedChannels(t *testing.T, b *Backend, n int) []string {
	t.Helper()
	kn := model.ChatNewsletter
	var ids []string
	for i := 1; i <= n; i++ {
		id := strconv.Itoa(i) + "@newsletter"
		if err := b.st().UpsertChat(store.ChatPatch{JID: id, Kind: &kn}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

// At most channelNameWorkers lookups run at once.
func TestChannelNameLookupsBounded(t *testing.T) {
	b, fk := newPairedFake(t)
	ids := unnamedChannels(t, b, 7)
	var mu sync.Mutex
	running, peak := 0, 0
	fk.newsletter = func(_ context.Context, j types.JID) (*types.NewsletterMetadata, error) {
		mu.Lock()
		running++
		peak = max(peak, running)
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
		m := &types.NewsletterMetadata{}
		m.ThreadMeta.Name.Text = "N" + j.User
		return m, nil
	}
	list, err := b.ListChannels(context.Background())
	if err != nil || len(list) != len(ids) {
		t.Fatalf("%v %v", list, err)
	}
	for _, c := range list {
		if c.Name != "N"+strings.TrimSuffix(c.ID, "@newsletter") {
			t.Fatalf("name %q of %s", c.Name, c.ID)
		}
	}
	if peak > channelNameWorkers || peak < 2 || fk.count("GetNewsletterInfo") != len(ids) {
		t.Fatalf("peak %d, lookups %d", peak, fk.count("GetNewsletterInfo"))
	}
}

// The lookups share one budget; the ones it cuts short (and the ones it
// never started) keep no slot, unlike answered ones.
func TestChannelNameLookupsBudget(t *testing.T) {
	old := channelNamesBudget
	channelNamesBudget = 100 * time.Millisecond
	t.Cleanup(func() { channelNamesBudget = old })
	b, fk := newPairedFake(t)
	unnamedChannels(t, b, 5)
	fk.newsletter = func(ctx context.Context, j types.JID) (*types.NewsletterMetadata, error) {
		if j.User == "1" {
			return &types.NewsletterMetadata{}, nil // answered: nameless
		}
		<-ctx.Done() // hangs until the budget ends
		return nil, ctx.Err()
	}
	start := time.Now()
	if _, err := b.ListChannels(context.Background()); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("listing took %v", d)
	}
	st := channelsOf(b.cur())
	now := b.clock()
	if st.nameDue("1@newsletter", now) {
		t.Fatal("answered lookup gave its slot back")
	}
	for _, id := range []string{"2@newsletter", "3@newsletter", "4@newsletter", "5@newsletter"} {
		if !st.nameDue(id, now) {
			t.Fatalf("%s: cut-short lookup kept its slot", id)
		}
	}
}

// A caller that already gave up starts no lookup and takes no slot.
func TestChannelNameLookupsCancelledCaller(t *testing.T) {
	b, fk := newPairedFake(t)
	ids := unnamedChannels(t, b, 2)
	fk.newsletter = func(context.Context, types.JID) (*types.NewsletterMetadata, error) {
		t.Error("lookup with a cancelled caller")
		return nil, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	st := channelsOf(b.cur())
	if got := b.fetchChannelNames(ctx, fk, st, ids); len(got) != 0 {
		t.Fatalf("names %v", got)
	}
	for _, id := range ids {
		if !st.nameDue(id, b.clock()) {
			t.Fatalf("%s: slot taken", id)
		}
	}
	// nameUndue only gives back the slot it was given.
	now := b.clock()
	st.nameUndue("1@newsletter", now.Add(-time.Hour))
	if st.nameDue("1@newsletter", now) {
		t.Fatal("slot given back for another lookup time")
	}
}
