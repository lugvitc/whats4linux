package fake

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

const fsChat = "search@g.us"

// seedFake replaces the messages of chat (created if needed) with msgs,
// in timeline order. Seq is the slice position when unset, like the store.
func seedFake(b *Backend, chat string, msgs ...model.Message) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.chats[chat]; !ok {
		b.chats[chat] = &model.Chat{ID: chat, Name: chat, Kind: model.ChatGroup}
		b.order = append(b.order, chat)
	}
	out := make([]model.Message, len(msgs))
	for i, m := range msgs {
		m.ChatID = chat
		if m.Seq == 0 {
			m.Seq = int64(i + 1)
		}
		out[i] = m
	}
	sort.SliceStable(out, func(i, k int) bool { return model.CursorOf(out[i]).Before(model.CursorOf(out[k])) })
	b.msgs[chat] = out
}

func fm(id string, ts int64, text string) model.Message {
	return model.Message{ID: id, SenderID: "s@s.whatsapp.net", At: time.Unix(ts, 0), Kind: model.KindText, Text: text}
}

func fakeHits(t *testing.T, b *Backend, q model.SearchQuery) []string {
	t.Helper()
	if q.ChatID == "" {
		q.ChatID = fsChat
	}
	got, err := b.SearchMessages(context.Background(), q)
	if err != nil {
		t.Fatalf("SearchMessages(%+v): %v", q, err)
	}
	ids := []string{}
	for _, m := range got {
		ids = append(ids, m.ID)
	}
	return ids
}

func wantHits(t *testing.T, name string, got []string, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: got %q, want %q", name, got, want)
	}
}

func newSearchFake(t *testing.T) *Backend {
	t.Helper()
	return newTB(t, Options{Scenario: "empty"})
}

// The cases below mirror internal/store/msgsearch_test.go (parity).

func TestFakeSearchFoldsUnicode(t *testing.T) {
	b := newSearchFake(t)
	var msgs []model.Message
	for i, text := range []string{"STRASSE am See", "ⱥpfel", "Kelvin 5 K", "İstanbul", "Cafe\u0301", "plain hello"} {
		msgs = append(msgs, fm(string(rune('a'+i)), int64(10+i), text))
	}
	seedFake(b, fsChat, msgs...)
	for term, want := range map[string][]string{
		"straße": {"a"}, "Ⱥpfel": {"b"}, "kelvin 5 k": {"c"}, "İstanbul": {"d"},
		"café": {"e"}, "cafe": nil, "  HELLO  ": {"f"},
	} {
		wantHits(t, term, fakeHits(t, b, model.SearchQuery{Term: term}), want...)
	}
}

func TestFakeSearchBoundsSendersAndVisibility(t *testing.T) {
	b := newSearchFake(t)
	own := fm("own", 180, "hello world")
	own.FromMe, own.SenderID = true, selfJID
	hidden := fm("hidden", 190, "hello")
	hidden.Kind = model.KindUnsupported
	notice := fm("notice", 191, "hello")
	notice.Kind = model.KindPinNotice
	deleted := fm("deleted", 192, "")
	deleted.Kind, deleted.Deleted = model.KindDeleted, true
	img := fm("img", 160, "")
	img.Kind = model.KindImage
	dev := fm("dev", 120, "hello device")
	dev.SenderID = "alice:3@s.whatsapp.net"
	alice := fm("alice", 200, "hello alice")
	alice.SenderID = "alice@s.whatsapp.net"
	seedFake(b, fsChat, fm("old", 100, "hello world"), dev, img, own, hidden, notice, deleted, alice)
	seedFake(b, "other@g.us", fm("elsewhere", 150, "hello world"))
	b.SetSenderAliases("alice@s.whatsapp.net", "alice:3@s.whatsapp.net")
	at := func(s int64) time.Time { return time.Unix(s, 0) }
	wantHits(t, "term", fakeHits(t, b, model.SearchQuery{Term: "hello"}), "alice", "own", "dev", "old")
	wantHits(t, "from inclusive", fakeHits(t, b, model.SearchQuery{Term: "hello", From: at(180)}), "alice", "own")
	wantHits(t, "before exclusive", fakeHits(t, b, model.SearchQuery{Term: "hello", Before: at(120)}), "old")
	wantHits(t, "sub-second before", fakeHits(t, b, model.SearchQuery{Term: "hello", Before: at(120).Add(time.Millisecond)}), "dev", "old")
	wantHits(t, "dates only list media", fakeHits(t, b, model.SearchQuery{From: at(150), Before: at(181)}), "own", "img")
	wantHits(t, "inverted range", fakeHits(t, b, model.SearchQuery{Term: "hello", From: at(200), Before: at(100)}))
	wantHits(t, "self", fakeHits(t, b, model.SearchQuery{Sender: model.SenderSelf}), "own")
	wantHits(t, "aliases", fakeHits(t, b, model.SearchQuery{Term: "hello", Sender: "alice@s.whatsapp.net"}), "alice", "dev")
	wantHits(t, "alias as filter", fakeHits(t, b, model.SearchQuery{Sender: "alice:3@s.whatsapp.net"}), "alice", "dev")
	wantHits(t, "unknown chat", fakeHits(t, b, model.SearchQuery{ChatID: "nobody@g.us", Term: "hello"}))
	if got, err := b.SearchMessages(context.Background(), model.SearchQuery{ChatID: fsChat, Term: "  "}); got != nil || err != nil {
		t.Errorf("empty query: %v, %v", got, err)
	}
}

func TestFakeSearchLimitOrderAndText(t *testing.T) {
	b := newSearchFake(t)
	var msgs []model.Message
	for _, id := range []string{"c", "a", "b"} { // one second: Seq (slice order) decides
		msgs = append(msgs, fm(id, 50, "same second"))
	}
	msgs = append(msgs, fm("pct", 1, "50% off"), fm("und", 2, "snake_case"), fm("bs", 3, `C:\path`))
	for i := 0; i < model.MaxSearchResults+3; i++ {
		msgs = append(msgs, fm(fmt.Sprintf("bulk%03d", i), int64(100+i), "bulk row"))
	}
	seedFake(b, fsChat, msgs...)
	wantHits(t, "ties by seq", fakeHits(t, b, model.SearchQuery{Term: "same"}), "b", "a", "c")
	wantHits(t, "limit", fakeHits(t, b, model.SearchQuery{Term: "same", Limit: 2}), "b", "a")
	for _, limit := range []int{0, -1, model.MaxSearchResults + 1} {
		if got := fakeHits(t, b, model.SearchQuery{Term: "bulk", Limit: limit}); len(got) != model.MaxSearchResults {
			t.Errorf("limit %d: %d hits", limit, len(got))
		}
	}
	wantHits(t, "%", fakeHits(t, b, model.SearchQuery{Term: "0% o"}), "pct")
	wantHits(t, "_", fakeHits(t, b, model.SearchQuery{Term: "e_c"}), "und")
	wantHits(t, `\`, fakeHits(t, b, model.SearchQuery{Term: `:\p`}), "bs")
}

func TestFakeSearchDocumentsPollsAndMentions(t *testing.T) {
	b := newSearchFake(t)
	doc := fm("doc", 1, "see attached")
	doc.Kind, doc.FileName = model.KindDocument, "Quarterly-REPORT.pdf"
	media := fm("doc2", 2, "")
	media.Kind, media.Media = model.KindDocument, &model.Media{FileName: "minutes.odt"}
	img := fm("img", 3, "")
	img.Kind, img.FileName = model.KindImage, "report-image.jpg"
	poll := fm("poll", 4, "")
	poll.Kind, poll.Poll = model.KindPoll, &model.Poll{Question: "Where to eat?", Options: []string{"Pizzeria Ⱥmore", "Sushi"}}
	mention := fm("mention", 5, "hey @123 look")
	mention.Entities = []model.Entity{{Type: textfmt.Mention, Offset: 4, Length: 4, Data: "123@s.whatsapp.net"}}
	lidMention := fm("lid-mention", 6, "hey @987")
	lidMention.Entities = []model.Entity{{Type: textfmt.Mention, Offset: 4, Length: 4, Data: "987@lid"}}
	bold := fm("bold", 7, "hey @123 look")
	bold.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 3}}
	seedFake(b, fsChat, doc, media, img, poll, mention, lidMention, bold)
	b.mu.Lock()
	b.x.names["123@s.whatsapp.net"] = "Ⱥlice Example"
	b.mu.Unlock()
	b.SetSenderAliases("123@s.whatsapp.net", "987@lid")
	wantHits(t, "file name", fakeHits(t, b, model.SearchQuery{Term: "quarterly-report"}), "doc")
	wantHits(t, "media file name", fakeHits(t, b, model.SearchQuery{Term: "MINUTES"}), "doc2")
	wantHits(t, "image name ignored", fakeHits(t, b, model.SearchQuery{Term: "report-image"}))
	wantHits(t, "poll question", fakeHits(t, b, model.SearchQuery{Term: "where to"}), "poll")
	wantHits(t, "poll option", fakeHits(t, b, model.SearchQuery{Term: "ⱥmore"}), "poll")
	wantHits(t, "mentioned name", fakeHits(t, b, model.SearchQuery{Term: "Ⱥlice EX"}), "lid-mention", "mention")
	wantHits(t, "unknown name", fakeHits(t, b, model.SearchQuery{Term: "bob"}))
}

func TestFakeSearchErrors(t *testing.T) {
	b := newSearchFake(t)
	seedFake(b, fsChat, fm("a", 1, "hello"))
	ctx := context.Background()
	for name, q := range map[string]model.SearchQuery{
		"no chat":      {Term: "x"},
		"long chat":    {ChatID: strings.Repeat("1", 2000) + "@g.us", Term: "x"},
		"long term":    {ChatID: fsChat, Term: strings.Repeat("é", model.MaxSearchTermRunes+1)},
		"invalid term": {ChatID: fsChat, Term: "a\xff"},
		"bad sender":   {ChatID: fsChat, Sender: "nobody"},
		"no user":      {ChatID: fsChat, Sender: "@s.whatsapp.net"},
	} {
		if _, err := b.SearchMessages(ctx, q); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
	wantHits(t, "max term", fakeHits(t, b, model.SearchQuery{Term: strings.Repeat("é", model.MaxSearchTermRunes)}))
	if _, err := b.SearchMessages(cancelled(), model.SearchQuery{ChatID: fsChat, Term: "hello"}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled search: %v", err)
	}
	if _, err := b.SearchSenders(cancelled(), fsChat); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled senders: %v", err)
	}
	if _, err := b.SearchSenders(ctx, ""); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("senders without chat: %v", err)
	}
	boom := errors.New("boom")
	b.FailSearch(boom)
	if _, err := b.SearchMessages(ctx, model.SearchQuery{ChatID: fsChat, Term: "hello"}); !errors.Is(err, boom) {
		t.Errorf("FailSearch search: %v", err)
	}
	if _, err := b.SearchSenders(ctx, fsChat); !errors.Is(err, boom) {
		t.Errorf("FailSearch senders: %v", err)
	}
	if _, _, _, err := b.MessagesAround(ctx, fsChat, "a", 1); err != nil {
		t.Errorf("FailSearch must not fail windows: %v", err)
	}
	b.FailSearch(nil)
	wantHits(t, "after FailSearch(nil)", fakeHits(t, b, model.SearchQuery{Term: "hello"}), "a")
	b.FailWindow(boom)
	if _, _, _, err := b.MessagesAround(ctx, fsChat, "a", 1); !errors.Is(err, boom) {
		t.Errorf("FailWindow around: %v", err)
	}
	if _, _, err := b.MessagesAfter(ctx, fsChat, 5, model.Cursor{}); !errors.Is(err, boom) {
		t.Errorf("FailWindow after: %v", err)
	}
	b.FailWindow(nil)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SearchMessages(ctx, model.SearchQuery{ChatID: fsChat, Term: "hello"}); !errors.Is(err, ErrClosed) {
		t.Errorf("closed search: %v", err)
	}
	if _, err := b.SearchSenders(ctx, fsChat); !errors.Is(err, ErrClosed) {
		t.Errorf("closed senders: %v", err)
	}
	if _, _, _, err := b.MessagesAround(ctx, fsChat, "a", 1); !errors.Is(err, ErrClosed) {
		t.Errorf("closed around: %v", err)
	}
	if _, _, err := b.MessagesAfter(ctx, fsChat, 5, model.Cursor{}); !errors.Is(err, ErrClosed) {
		t.Errorf("closed after: %v", err)
	}
}

func TestFakeSearchSenders(t *testing.T) {
	b := newSearchFake(t)
	add := func(id, sender string, ts int64) model.Message {
		m := fm(id, ts, "x")
		m.SenderID, m.FromMe = sender, sender == selfJID
		return m
	}
	hidden := add("h", "hidden@s.whatsapp.net", 60)
	hidden.Kind = model.KindUnsupported
	del := add("d", "deleter@s.whatsapp.net", 70)
	del.Deleted, del.Kind = true, model.KindDeleted
	seedFake(b, fsChat,
		add("a1", "alice@s.whatsapp.net", 10), add("b1", "bob@s.whatsapp.net", 20), add("me1", selfJID, 30),
		add("a2", "alice:2@s.whatsapp.net", 40), add("x", "", 45), hidden, del)
	b.SetSenderAliases("alice@s.whatsapp.net", "alice:2@s.whatsapp.net")
	b.mu.Lock()
	b.x.names["alice@s.whatsapp.net"] = "Alice"
	b.mu.Unlock()
	got, err := b.SearchSenders(context.Background(), fsChat)
	want := []model.SearchSender{
		{JID: "alice@s.whatsapp.net", Name: "Alice"},
		{JID: model.SenderSelf, Self: true},
		{JID: "bob@s.whatsapp.net"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("SearchSenders = %+v, %v; want %+v", got, err, want)
	}
	if got, err := b.SearchSenders(context.Background(), "nobody@g.us"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("unknown chat: %+v, %v", got, err)
	}
}

func TestFakeMessagesAroundAndAfter(t *testing.T) {
	b := newSearchFake(t)
	var msgs []model.Message
	for i := 0; i < 200; i++ { // one second: Seq orders them
		msgs = append(msgs, fm(fmt.Sprintf("m%03d", i), 1000, "x"))
	}
	hidden := fm("hidden", 999, "")
	hidden.Kind = model.KindUnsupported
	msgs = append(msgs, hidden, fm("first", 5, "x"))
	seedFake(b, fsChat, msgs...)
	ctx := context.Background()
	got, older, newer, err := b.MessagesAround(ctx, fsChat, "m100", 25)
	if err != nil || len(got) != 51 || got[0].ID != "m075" || got[25].ID != "m100" || got[50].ID != "m125" || !older || !newer {
		t.Fatalf("centre: %d older=%v newer=%v err=%v", len(got), older, newer, err)
	}
	got, _, newer, err = b.MessagesAround(ctx, fsChat, "m001", 3)
	if err != nil || got[0].ID != "first" || got[1].ID != "m000" || len(got) != 6 || !newer {
		t.Fatalf("near the start (hidden skipped): %+v %v", got, err)
	}
	got, older, newer, err = b.MessagesAround(ctx, fsChat, "m199", 0) // default radius
	if err != nil || len(got) != model.DefaultWindowRadius+1 || !older || newer {
		t.Fatalf("at the end: %d older=%v newer=%v err=%v", len(got), older, newer, err)
	}
	if got, _, _, _ := b.MessagesAround(ctx, fsChat, "m100", 500); len(got) != 101 {
		t.Fatalf("radius cap: %d", len(got))
	}
	for _, id := range []string{"missing", "hidden"} {
		if _, _, _, err := b.MessagesAround(ctx, fsChat, id, 5); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if _, _, _, err := b.MessagesAround(ctx, "nobody@g.us", "m1", 5); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("unknown chat: %v", err)
	}
	if _, _, _, err := b.MessagesAround(ctx, fsChat, "", 5); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("empty id: %v", err)
	}
	if _, _, _, err := b.MessagesAround(ctx, "", "m1", 5); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("empty chat: %v", err)
	}
	if _, _, _, err := b.MessagesAround(cancelled(), fsChat, "m1", 5); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled around: %v", err)
	}
	target := msgOf(t, b, fsChat, "m100")
	after, more, err := b.MessagesAfter(ctx, fsChat, 2, model.CursorOf(target))
	if err != nil || len(after) != 2 || after[0].ID != "m101" || after[1].ID != "m102" || !more {
		t.Fatalf("after: %+v more=%v err=%v", after, more, err)
	}
	after, more, err = b.MessagesAfter(ctx, fsChat, 0, model.CursorOf(msgOf(t, b, fsChat, "m198")))
	if err != nil || len(after) != 1 || after[0].ID != "m199" || more {
		t.Fatalf("limit 0 clamps to 1: %+v more=%v err=%v", after, more, err)
	}
	if after, _, _ := b.MessagesAfter(ctx, fsChat, 1000, model.Cursor{}); len(after) != maxFetchLimit {
		t.Fatalf("limit cap: %d", len(after))
	}
	if after, more, err := b.MessagesAfter(ctx, "nobody@g.us", 5, model.Cursor{}); err != nil || len(after) != 0 || more {
		t.Fatalf("unknown chat: %+v %v %v", after, more, err)
	}
	if _, _, err := b.MessagesAfter(ctx, "", 5, model.Cursor{}); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("empty chat: %v", err)
	}
	if _, _, err := b.MessagesAfter(cancelled(), fsChat, 5, model.Cursor{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled after: %v", err)
	}
}
