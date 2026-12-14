package backend

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

const searchGroup = "123-456@g.us"

// seedSearch stores a message of chat (incoming from sender unless sender
// is "", which makes it ours).
func seedSearch(t *testing.T, b *Backend, chat, id, sender string, ts int64, text string, ents ...model.Entity) {
	t.Helper()
	m := model.Message{ID: id, ChatID: chat, SenderID: sender, At: time.Unix(ts, 0), Kind: model.KindText,
		Text: text, Entities: ents, Status: model.StatusSent}
	if sender == "" {
		m.SenderID, m.FromMe = "own@s.whatsapp.net", true
	}
	if err := b.st().SaveMessage(m); err != nil {
		t.Fatalf("save %s: %v", id, err)
	}
}

func hitIDs(msgs []model.Message) []string {
	out := []string{}
	for _, m := range msgs {
		out = append(out, m.ID)
	}
	return out
}

func mustSearch(t *testing.T, b *Backend, q model.SearchQuery) []model.Message {
	t.Helper()
	got, err := b.SearchMessages(context.Background(), q)
	if err != nil {
		t.Fatalf("SearchMessages(%+v): %v", q, err)
	}
	return got
}

func TestSearchMessagesSenderAliases(t *testing.T) {
	b, _ := newTestBackend(t) // LID 111 <-> PN 999 "Nine Nine"
	seedSearch(t, b, searchGroup, "pn", "999@s.whatsapp.net", 1, "hello pn")
	seedSearch(t, b, searchGroup, "dev", "999:5@s.whatsapp.net", 2, "hello device")
	seedSearch(t, b, searchGroup, "lid", "111@lid", 3, "hello lid")
	seedSearch(t, b, searchGroup, "five", "555@s.whatsapp.net", 4, "hello five")
	seedSearch(t, b, searchGroup, "own", "", 5, "hello own")
	for _, sender := range []string{"999@s.whatsapp.net", "111@lid", "999:5@s.whatsapp.net"} {
		got := mustSearch(t, b, model.SearchQuery{ChatID: searchGroup, Term: "hello", Sender: sender})
		if ids := hitIDs(got); !reflect.DeepEqual(ids, []string{"lid", "dev", "pn"}) {
			t.Errorf("sender %s: %q", sender, ids)
		}
	}
	got := mustSearch(t, b, model.SearchQuery{ChatID: searchGroup, Sender: model.SenderSelf})
	if ids := hitIDs(got); !reflect.DeepEqual(ids, []string{"own"}) {
		t.Errorf("self: %q", ids)
	}
	got = mustSearch(t, b, model.SearchQuery{ChatID: searchGroup, Sender: "555@s.whatsapp.net"})
	if len(got) != 1 || got[0].SenderName != "Five" {
		t.Errorf("sender names not filled: %+v", got)
	}
	got = mustSearch(t, b, model.SearchQuery{ChatID: searchGroup, Sender: "404@s.whatsapp.net"})
	if len(got) != 0 {
		t.Errorf("unknown sender: %q", hitIDs(got))
	}
	// A LID chat ID is canonicalised like other actions.
	seedSearch(t, b, "999@s.whatsapp.net", "dm", "999@s.whatsapp.net", 6, "direct hello")
	got = mustSearch(t, b, model.SearchQuery{ChatID: "111@lid", Term: "DIRECT"})
	if ids := hitIDs(got); !reflect.DeepEqual(ids, []string{"dm"}) {
		t.Errorf("LID chat: %q", ids)
	}
}

func TestSearchMessagesFiltersAndLimit(t *testing.T) {
	b, _ := newTestBackend(t)
	for i := int64(1); i <= 5; i++ {
		seedSearch(t, b, searchGroup, "m"+string(rune('0'+i)), "555@s.whatsapp.net", i*100, "row")
	}
	got := mustSearch(t, b, model.SearchQuery{ChatID: searchGroup, Term: "row", From: time.Unix(200, 0), Before: time.Unix(500, 0)})
	if ids := hitIDs(got); !reflect.DeepEqual(ids, []string{"m4", "m3", "m2"}) {
		t.Errorf("range: %q", ids)
	}
	got = mustSearch(t, b, model.SearchQuery{ChatID: searchGroup, Term: "row", Limit: 2})
	if ids := hitIDs(got); !reflect.DeepEqual(ids, []string{"m5", "m4"}) {
		t.Errorf("limit: %q", ids)
	}
	got = mustSearch(t, b, model.SearchQuery{ChatID: searchGroup, Term: "row", From: time.Unix(500, 0), Before: time.Unix(200, 0)})
	if len(got) != 0 {
		t.Errorf("inverted range: %q", hitIDs(got))
	}
	if got := mustSearch(t, b, model.SearchQuery{ChatID: searchGroup}); got != nil {
		t.Errorf("empty query: %q", hitIDs(got))
	}
	if got := mustSearch(t, b, model.SearchQuery{ChatID: "777@s.whatsapp.net", Term: "row"}); len(got) != 0 {
		t.Errorf("other chat: %q", hitIDs(got))
	}
}

func TestSearchMentionedNames(t *testing.T) {
	b, _ := newTestBackend(t)
	b.lids = newFakeLIDs("111", "999", "333", "444")
	b.contacts = fakeContacts{
		"999@s.whatsapp.net": {FullName: "Nine Nine"},
		"777@s.whatsapp.net": {PushName: "Ⱥlice"},
		"333@lid":            {PushName: "Bob Builder"}, // known only under the LID
		"888@s.whatsapp.net": {BusinessName: "Acme Store"},
		"666@s.whatsapp.net": {FullName: "Mom", PushName: "Jane"}, // the shown name is the full name
	}
	mention := func(id string, ts int64, jid string) {
		seedSearch(t, b, searchGroup, id, "555@s.whatsapp.net", ts, "hi @1 there",
			model.Entity{Type: textfmt.Mention, Offset: 3, Length: 2, Data: jid})
	}
	mention("nine-pn", 1, "999@s.whatsapp.net")
	mention("nine-lid", 2, "111@lid") // stored before the LID mapping was known
	mention("bob-pn", 3, "444@s.whatsapp.net")
	mention("bob-lid", 4, "333@lid")
	mention("alice", 5, "777@s.whatsapp.net")
	mention("acme", 6, "888@s.whatsapp.net")
	mention("mom", 7, "666@s.whatsapp.net")
	seedSearch(t, b, searchGroup, "said-nine", "555@s.whatsapp.net", 8, "nine lives")
	cases := []struct {
		term string
		want []string
	}{
		{"nine", []string{"said-nine", "nine-lid", "nine-pn"}},
		{"BUILDER", []string{"bob-lid", "bob-pn"}},
		{"ⱥli", []string{"alice"}},
		{"acme", []string{"acme"}},
		{"mom", []string{"mom"}},
		{"jane", nil},
		{"there", []string{"mom", "acme", "alice", "bob-lid", "bob-pn", "nine-lid", "nine-pn"}},
	}
	for _, c := range cases {
		got := hitIDs(mustSearch(t, b, model.SearchQuery{ChatID: searchGroup, Term: c.term}))
		if c.want == nil {
			c.want = []string{}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: %q, want %q", c.term, got, c.want)
		}
	}
	// Names are resolved per search, never stored.
	b.contacts = fakeContacts{"999@s.whatsapp.net": {FullName: "Renamed"}}
	if got := hitIDs(mustSearch(t, b, model.SearchQuery{ChatID: searchGroup, Term: "nine"})); !reflect.DeepEqual(got, []string{"said-nine"}) {
		t.Errorf("after rename: %q", got)
	}
	if got := hitIDs(mustSearch(t, b, model.SearchQuery{ChatID: searchGroup, Term: "renamed"})); !reflect.DeepEqual(got, []string{"nine-lid", "nine-pn"}) {
		t.Errorf("new name: %q", got)
	}
	// Without a contact store, or when it fails, text still matches.
	for name, cs := range map[string]contactSource{"none": nil, "failing": errContacts{}} {
		b.contacts = cs
		if got := hitIDs(mustSearch(t, b, model.SearchQuery{ChatID: searchGroup, Term: "nine"})); !reflect.DeepEqual(got, []string{"said-nine"}) {
			t.Errorf("%s contact store: %q", name, got)
		}
	}
}

func TestSearchSendersCanonicalDedup(t *testing.T) {
	b, _ := newTestBackend(t)
	b.lids = newFakeLIDs("111", "999", "333", "444")
	b.contacts = fakeContacts{
		"999@s.whatsapp.net": {FullName: "Nine Nine"},
		"333@lid":            {PushName: "Bob"},
	}
	seedSearch(t, b, searchGroup, "a", "999@s.whatsapp.net", 1, "x")
	seedSearch(t, b, searchGroup, "b", "own@s.whatsapp.net", 2, "x")
	seedSearch(t, b, searchGroup, "c", "", 3, "x")
	seedSearch(t, b, searchGroup, "d", "444@s.whatsapp.net", 4, "x")
	seedSearch(t, b, searchGroup, "e", "222@lid", 5, "x")
	seedSearch(t, b, searchGroup, "f", "999:3@s.whatsapp.net", 6, "x")
	seedSearch(t, b, searchGroup, "g", "111@lid", 7, "x")
	got, err := b.SearchSenders(context.Background(), searchGroup)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.SearchSender{
		{JID: "999@s.whatsapp.net", Name: "Nine Nine"},
		{JID: "222@lid"},
		{JID: "444@s.whatsapp.net", Name: "Bob"}, // name of the LID contact
		{JID: model.SenderSelf, Self: true},
		{JID: "own@s.whatsapp.net"}, // an incoming row from that JID is someone else
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SearchSenders =\n%+v\nwant\n%+v", got, want)
	}
	if got, err := b.SearchSenders(context.Background(), "777@s.whatsapp.net"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty chat: %+v, %v", got, err)
	}
	b.contacts = nil
	got, err = b.SearchSenders(context.Background(), searchGroup)
	if err != nil || got[0].Name != "" || got[0].JID != "999@s.whatsapp.net" {
		t.Fatalf("no contact store: %+v, %v", got, err)
	}
}

func TestSearchInvalidChat(t *testing.T) {
	b, _ := newTestBackend(t)
	ctx := context.Background()
	long := strings.Repeat("1", maxJIDLen) + "@s.whatsapp.net"
	for _, chat := range []string{"", "@", "x@@", long} {
		if _, err := b.SearchMessages(ctx, model.SearchQuery{ChatID: chat, Term: "x"}); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("SearchMessages(%.20q): %v", chat, err)
		}
		if _, err := b.SearchSenders(ctx, chat); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("SearchSenders(%.20q): %v", chat, err)
		}
		if _, _, _, err := b.MessagesAround(ctx, chat, "id", 5); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("MessagesAround(%.20q): %v", chat, err)
		}
		if _, _, err := b.MessagesAfter(ctx, chat, 5, model.Cursor{}); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("MessagesAfter(%.20q): %v", chat, err)
		}
	}
	bad := map[string]model.SearchQuery{
		"long term":       {ChatID: searchGroup, Term: strings.Repeat("ß", model.MaxSearchTermRunes+1)},
		"invalid term":    {ChatID: searchGroup, Term: "a\xff"},
		"bad sender":      {ChatID: searchGroup, Sender: "x@@"},
		"server only":     {ChatID: searchGroup, Sender: "@s.whatsapp.net"},
		"long sender":     {ChatID: searchGroup, Sender: long},
		"long term empty": {ChatID: searchGroup, Term: strings.Repeat("a", model.MaxSearchTermRunes+1), Sender: model.SenderSelf},
	}
	for name, q := range bad {
		if _, err := b.SearchMessages(ctx, q); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
	if got := mustSearch(t, b, model.SearchQuery{ChatID: searchGroup, Term: "  " + strings.Repeat("ß", model.MaxSearchTermRunes) + " "}); len(got) != 0 {
		t.Errorf("max term: %q", hitIDs(got))
	}
	for _, id := range []string{"", strings.Repeat("x", maxMessageIDLen+1)} {
		if _, _, _, err := b.MessagesAround(ctx, searchGroup, id, 5); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("MessagesAround id %.10q: %v", id, err)
		}
	}
}

func TestMessagesAroundEnriched(t *testing.T) {
	b, _ := newTestBackend(t)
	for i := int64(1); i <= 7; i++ {
		seedSearch(t, b, searchGroup, "m"+string(rune('0'+i)), "999@s.whatsapp.net", i, "row")
	}
	for _, id := range []string{"m4", "m5"} {
		if err := b.st().AddReaction(searchGroup, id, "555@s.whatsapp.net", "👍"); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	got, older, newer, err := b.MessagesAround(ctx, searchGroup, "m4", 2)
	if err != nil || !reflect.DeepEqual(hitIDs(got), []string{"m2", "m3", "m4", "m5", "m6"}) || !older || !newer {
		t.Fatalf("window: %q older=%v newer=%v err=%v", hitIDs(got), older, newer, err)
	}
	if got[2].Reactions == nil || len(got[2].Reactions.Items) != 1 || got[2].SenderName != "Nine Nine" {
		t.Fatalf("not enriched: %+v", got[2])
	}
	got, older, newer, err = b.MessagesAround(ctx, "111@lid", "m4", 0) // LID chat → no such chat
	if !errors.Is(err, model.ErrNotFound) || got != nil || older || newer {
		t.Fatalf("other chat: %v", err)
	}
	if _, _, _, err := b.MessagesAround(ctx, searchGroup, "missing", 2); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	after, more, err := b.MessagesAfter(ctx, searchGroup, 2, model.CursorOf(got4(t, b)))
	if err != nil || !reflect.DeepEqual(hitIDs(after), []string{"m5", "m6"}) || !more || after[0].SenderName != "Nine Nine" || after[0].Reactions == nil {
		t.Fatalf("after: %q more=%v err=%v", hitIDs(after), more, err)
	}
	after, more, err = b.MessagesAfter(ctx, searchGroup, 10, model.CursorOf(got4(t, b)))
	if err != nil || len(after) != 3 || more {
		t.Fatalf("after to the end: %q more=%v err=%v", hitIDs(after), more, err)
	}
}

func got4(t *testing.T, b *Backend) model.Message {
	t.Helper()
	m, err := b.st().Message(searchGroup, "m4")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSearchClosedBackend(t *testing.T) {
	b, _ := newTestBackend(t)
	seedSearch(t, b, searchGroup, "a", "999@s.whatsapp.net", 1, "row")
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := b.SearchMessages(ctx, model.SearchQuery{ChatID: searchGroup, Term: "row"}); !errors.Is(err, ErrClosed) {
		t.Errorf("SearchMessages: %v", err)
	}
	if _, err := b.SearchSenders(ctx, searchGroup); !errors.Is(err, ErrClosed) {
		t.Errorf("SearchSenders: %v", err)
	}
	if _, _, _, err := b.MessagesAround(ctx, searchGroup, "a", 5); !errors.Is(err, ErrClosed) {
		t.Errorf("MessagesAround: %v", err)
	}
	if _, _, err := b.MessagesAfter(ctx, searchGroup, 5, model.Cursor{}); !errors.Is(err, ErrClosed) {
		t.Errorf("MessagesAfter: %v", err)
	}
}

func TestSearchCancelledAndStoreErrors(t *testing.T) {
	b, _ := newTestBackend(t)
	seedSearch(t, b, searchGroup, "a", "999@s.whatsapp.net", 1, "row")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.SearchMessages(ctx, model.SearchQuery{ChatID: searchGroup, Term: "row"}); !errors.Is(err, context.Canceled) {
		t.Errorf("SearchMessages cancelled: %v", err)
	}
	if _, err := b.SearchSenders(ctx, searchGroup); !errors.Is(err, context.Canceled) {
		t.Errorf("SearchSenders cancelled: %v", err)
	}
	if _, _, _, err := b.MessagesAround(ctx, searchGroup, "a", 5); !errors.Is(err, context.Canceled) {
		t.Errorf("MessagesAround cancelled: %v", err)
	}
	if _, _, err := b.MessagesAfter(ctx, searchGroup, 5, model.Cursor{}); !errors.Is(err, context.Canceled) {
		t.Errorf("MessagesAfter cancelled: %v", err)
	}
	breakStore(t, b)
	bg := context.Background()
	for name, q := range map[string]model.SearchQuery{
		"term":   {ChatID: searchGroup, Term: "row"},
		"sender": {ChatID: searchGroup, Sender: "999@s.whatsapp.net"},
	} {
		if _, err := b.SearchMessages(bg, q); err == nil {
			t.Errorf("SearchMessages %s on a broken store succeeded", name)
		}
	}
	if _, err := b.SearchSenders(bg, searchGroup); err == nil {
		t.Error("SearchSenders on a broken store succeeded")
	}
	if _, _, _, err := b.MessagesAround(bg, searchGroup, "a", 5); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Errorf("MessagesAround on a broken store: %v", err)
	}
	if _, _, err := b.MessagesAfter(bg, searchGroup, 5, model.Cursor{}); err == nil {
		t.Error("MessagesAfter on a broken store succeeded")
	}
}

func TestSearchNoTextInLogs(t *testing.T) {
	b, _ := newTestBackend(t)
	lg := &recLog{}
	b.log = lg
	b.contacts = errContacts{} // a failure that is logged
	const secretText, secretTerm = "SECRET-BODY-4711", "secret-body"
	seedSearch(t, b, searchGroup, "a", "999@s.whatsapp.net", 1, secretText)
	if got := mustSearch(t, b, model.SearchQuery{ChatID: searchGroup, Term: secretTerm}); len(got) != 1 {
		t.Fatalf("hits: %q", hitIDs(got))
	}
	if _, err := b.SearchSenders(context.Background(), searchGroup); err != nil {
		t.Fatal(err)
	}
	breakStore(t, b)
	_, _ = b.SearchMessages(context.Background(), model.SearchQuery{ChatID: searchGroup, Term: secretTerm})
	if !lg.has("WARN", "contact names") {
		t.Fatalf("contact failure not logged: %q", lg.lines)
	}
	lg.mu.Lock()
	defer lg.mu.Unlock()
	for _, l := range lg.lines {
		low := strings.ToLower(l)
		if strings.Contains(low, strings.ToLower(secretTerm)) || strings.Contains(low, "4711") {
			t.Errorf("log leaks search text: %q", l)
		}
	}
}
