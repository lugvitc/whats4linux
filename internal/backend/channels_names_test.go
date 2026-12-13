package backend

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

func TestBlankName(t *testing.T) {
	for _, s := range []string{"", " ", "\t\n", "​", "‎‏", "⁣", "️", "  ‍ ", "\x00\x01"} {
		if !blankName(s) {
			t.Errorf("blankName(%q) = false", s)
		}
	}
	for _, s := range []string{".", "a", " b ", "​x", "😀", "�", "-"} {
		if blankName(s) {
			t.Errorf("blankName(%q) = true", s)
		}
	}
}

func TestResolveChatChannelFallback(t *testing.T) {
	b, _ := newPairedFake(t)
	for _, name := range []string{"", "  ", "​‎"} {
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
	blank := "​"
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
	answer := ""
	fk.newsletter = func(ctx context.Context, j types.JID) (*types.NewsletterMetadata, error) {
		_, ok := ctx.Deadline()
		deadlines = append(deadlines, ok)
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
	if got := b.fetchChannelName(context.Background(), fk, "5@newsletter"); got != "Late �" {
		t.Fatalf("store failure -> %q", got) // still shown, valid UTF-8
	}
}
