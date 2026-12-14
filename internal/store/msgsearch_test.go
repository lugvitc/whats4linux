package store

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

const searchChat = "chat@g.us"

// searchIDs runs SearchMessages on searchChat and returns the hit IDs.
func searchIDs(t *testing.T, s *Store, q SearchQuery) []string {
	t.Helper()
	got, err := s.SearchMessages(context.Background(), searchChat, q)
	if err != nil {
		t.Fatalf("SearchMessages(%+v): %v", q, err)
	}
	ids := make([]string, 0, len(got))
	for _, m := range got {
		ids = append(ids, m.ID)
	}
	return ids
}

func wantIDs(t *testing.T, name string, got []string, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: got %q, want %q", name, got, want)
	}
}

func TestSearchMessagesFoldsUnicode(t *testing.T) {
	s := newTestStore(t)
	for i, text := range []string{
		"STRASSE am See", // ß folds to ss
		"ⱥpfel",          // U+2C65 folds with Ⱥ (U+023A, longer in UTF-8)
		"Kelvin 5 K",     // KELVIN SIGN K folds with k
		"İstanbul",       // dotted capital I
		"Cafe\u0301",     // decomposed é
		"plain hello",
	} {
		mustSave(t, s, msg(searchChat, string(rune('a'+i)), int64(10+i), text))
	}
	cases := []struct {
		term string
		want []string
	}{
		{"straße", []string{"a"}},
		{"Ⱥpfel", []string{"b"}},
		{"kelvin 5 k", []string{"c"}},
		{"İstanbul", []string{"d"}},
		{"café", []string{"e"}}, // composed term, decomposed text
		{"CAFÉ", []string{"e"}},
		{"cafe", nil}, // the accent is not ignored
		{"  HELLO  ", []string{"f"}},
		{"zzz", nil},
	}
	for _, c := range cases {
		wantIDs(t, c.term, searchIDs(t, s, SearchQuery{Term: c.term}), c.want...)
	}
}

func TestSearchMessagesChatAndDateBounds(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(searchChat, "t100", 100, "hello"))
	mustSave(t, s, msg(searchChat, "t150", 150, "hello"))
	mustSave(t, s, msg(searchChat, "t200", 200, "hello"))
	mustSave(t, s, msg("other@g.us", "x150", 150, "hello"))
	at := func(sec int64) time.Time { return time.Unix(sec, 0) }
	cases := []struct {
		name string
		q    SearchQuery
		want []string
	}{
		{"no bounds", SearchQuery{Term: "hello"}, []string{"t200", "t150", "t100"}},
		{"from inclusive", SearchQuery{Term: "hello", From: at(150)}, []string{"t200", "t150"}},
		{"before exclusive", SearchQuery{Term: "hello", Before: at(200)}, []string{"t150", "t100"}},
		{"both", SearchQuery{Term: "hello", From: at(100), Before: at(200)}, []string{"t150", "t100"}},
		{"from only, no term", SearchQuery{From: at(200)}, []string{"t200"}},
		{"before only, no term", SearchQuery{Before: at(101)}, []string{"t100"}},
		{"sub-second from rounds up", SearchQuery{From: at(150).Add(time.Millisecond)}, []string{"t200"}},
		{"sub-second before rounds up", SearchQuery{Before: at(150).Add(time.Millisecond)}, []string{"t150", "t100"}},
		{"pre-1970 from is open", SearchQuery{Term: "hello", From: at(-5)}, []string{"t200", "t150", "t100"}},
	}
	for _, c := range cases {
		wantIDs(t, c.name, searchIDs(t, s, c.q), c.want...)
	}
}

func TestSearchMessagesInvalidRange(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(searchChat, "a", 100, "hello"))
	for name, q := range map[string]SearchQuery{
		"from after before": {Term: "hello", From: time.Unix(200, 0), Before: time.Unix(100, 0)},
		"empty range":       {Term: "hello", From: time.Unix(100, 0), Before: time.Unix(100, 0)},
	} {
		wantIDs(t, name, searchIDs(t, s, q))
	}
}

func TestSearchMessagesSelfAndSenders(t *testing.T) {
	s := newTestStore(t)
	add := func(id, sender string, fromMe bool, ts int64) {
		m := msg(searchChat, id, ts, "hi there")
		m.SenderID, m.FromMe = sender, fromMe
		mustSave(t, s, m)
	}
	add("pn", "123@s.whatsapp.net", false, 1)
	add("dev", "123:7@s.whatsapp.net", false, 2)
	add("lid", "987@lid", false, 3)
	add("other", "555@s.whatsapp.net", false, 4)
	add("own-old", "old-own@s.whatsapp.net", true, 5)
	add("own", "123@s.whatsapp.net", true, 6) // own message stored under a JID equal to a sender's
	wantIDs(t, "self", searchIDs(t, s, SearchQuery{Term: "hi", Self: true}), "own", "own-old")
	wantIDs(t, "self wins over senders", searchIDs(t, s, SearchQuery{Self: true, Senders: []string{"555@s.whatsapp.net"}}), "own", "own-old")
	wantIDs(t, "aliases", searchIDs(t, s, SearchQuery{Term: "hi",
		Senders: []string{"123@s.whatsapp.net", "123:7@s.whatsapp.net", "987@lid"}}), "lid", "dev", "pn")
	wantIDs(t, "one sender, no term", searchIDs(t, s, SearchQuery{Senders: []string{"555@s.whatsapp.net"}}), "other")
	wantIDs(t, "unknown sender", searchIDs(t, s, SearchQuery{Senders: []string{"nobody@s.whatsapp.net"}}))
}

func TestSearchMessagesSkipsHiddenDeletedNotices(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(searchChat, "shown", 1, "needle"))
	hidden := msg(searchChat, "hidden", 2, "needle")
	hidden.Kind = model.KindUnsupported
	mustSave(t, s, hidden)
	notice := msg(searchChat, "notice", 3, "needle")
	notice.Kind, notice.ReplyToID = model.KindPinNotice, "shown"
	mustSave(t, s, notice)
	mustSave(t, s, msg(searchChat, "revoked", 4, "needle"))
	if err := s.MarkDeleted(searchChat, "revoked"); err != nil {
		t.Fatal(err)
	}
	deletedMedia := msg(searchChat, "deleted-media", 5, "")
	deletedMedia.Kind, deletedMedia.Deleted = model.KindImage, true
	mustSave(t, s, deletedMedia)
	wantIDs(t, "term", searchIDs(t, s, SearchQuery{Term: "needle"}), "shown")
	wantIDs(t, "filters only", searchIDs(t, s, SearchQuery{From: time.Unix(1, 0)}), "shown")
}

func TestSearchMessagesEmptyTermListsMedia(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(searchChat, "text", 1, "hello"))
	img := msg(searchChat, "img", 2, "")
	img.Kind = model.KindImage
	mustSave(t, s, img)
	wantIDs(t, "date only", searchIDs(t, s, SearchQuery{From: time.Unix(1, 0)}), "img", "text")
	wantIDs(t, "blank term is no term", searchIDs(t, s, SearchQuery{Term: " \t ", From: time.Unix(1, 0)}), "img", "text")
	wantIDs(t, "term skips media without text", searchIDs(t, s, SearchQuery{Term: "h"}), "text")
	got, err := s.SearchMessages(context.Background(), searchChat, SearchQuery{From: time.Unix(1, 0)})
	if err != nil || len(got) != 2 || got[0].Kind != model.KindImage || got[1].Text != "hello" {
		t.Fatalf("full messages: %+v, %v", got, err)
	}
}

func TestSearchMessagesNoQueryNoRows(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(searchChat, "a", 1, "hello"))
	for name, q := range map[string]SearchQuery{
		"zero":                  {},
		"blank term":            {Term: "   "},
		"limit only":            {Limit: 5},
		"mentions without term": {Mentions: []string{"s@s.whatsapp.net"}},
	} {
		got, err := s.SearchMessages(context.Background(), searchChat, q)
		if err != nil || got != nil {
			t.Errorf("%s: got %+v, %v; want nil, nil", name, got, err)
		}
	}
}

func TestSearchMessagesLimitAndOrder(t *testing.T) {
	s := newTestStore(t)
	// Saved out of ID order within one second: arrival (seq) decides.
	for _, id := range []string{"c", "a", "b"} {
		mustSave(t, s, msg(searchChat, id, 50, "same second"))
	}
	mustSave(t, s, msg(searchChat, "z-old", 10, "same second"))
	wantIDs(t, "newest first, ties by seq", searchIDs(t, s, SearchQuery{Term: "same"}), "b", "a", "c", "z-old")
	wantIDs(t, "limit", searchIDs(t, s, SearchQuery{Term: "same", Limit: 2}), "b", "a")
	for i := 0; i < model.MaxSearchResults+5; i++ {
		mustSave(t, s, msg(searchChat, "bulk"+string(rune('A'+i/26))+string(rune('a'+i%26)), int64(100+i), "bulk row"))
	}
	for name, limit := range map[string]int{"zero": 0, "negative": -3, "too big": model.MaxSearchResults + 1} {
		if got := searchIDs(t, s, SearchQuery{Term: "bulk", Limit: limit}); len(got) != model.MaxSearchResults {
			t.Errorf("limit %s: %d hits, want %d", name, len(got), model.MaxSearchResults)
		}
	}
}

func TestSearchMessagesCancelled(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(searchChat, "a", 1, "hello"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.SearchMessages(ctx, searchChat, SearchQuery{Term: "hello"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	// Cancelled while scanning: the per-row check stops the loop.
	for i := 0; i < 50; i++ {
		mustSave(t, s, msg(searchChat, "r"+string(rune('a'+i%26))+string(rune('a'+i/26)), int64(10+i), "no match"))
	}
	ctx, cancel = context.WithCancel(context.Background())
	calls := 0
	searchRowHook = func() {
		if calls++; calls == 3 {
			cancel()
		}
	}
	defer func() { searchRowHook = nil }()
	if _, err := s.SearchMessages(ctx, searchChat, SearchQuery{Term: "hello"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled mid-scan: %v", err)
	}
}

func TestSearchMessagesLongTerm(t *testing.T) {
	s := newTestStore(t)
	ok := strings.Repeat("é", model.MaxSearchTermRunes)
	mustSave(t, s, msg(searchChat, "a", 1, "x"+ok+"y"))
	wantIDs(t, "256 runes", searchIDs(t, s, SearchQuery{Term: ok}), "a")
	wantIDs(t, "256 runes plus spaces", searchIDs(t, s, SearchQuery{Term: "  " + ok + "\n"}), "a")
	for name, term := range map[string]string{
		"257 runes":    ok + "é",
		"invalid utf8": "ab\xffcd",
	} {
		if _, err := s.SearchMessages(context.Background(), searchChat, SearchQuery{Term: term}); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
}

func TestSearchMessagesLikeMetachars(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(searchChat, "pct", 1, "50% off"))
	mustSave(t, s, msg(searchChat, "und", 2, "snake_case"))
	mustSave(t, s, msg(searchChat, "bs", 3, `C:\path`))
	mustSave(t, s, msg(searchChat, "quote", 4, `it's "quoted"`))
	mustSave(t, s, msg(searchChat, "plain", 5, "500 offers snakeXcase"))
	wantIDs(t, "%", searchIDs(t, s, SearchQuery{Term: "%"}), "pct")
	wantIDs(t, "0% o", searchIDs(t, s, SearchQuery{Term: "0% o"}), "pct")
	wantIDs(t, "_", searchIDs(t, s, SearchQuery{Term: "e_c"}), "und")
	wantIDs(t, `\`, searchIDs(t, s, SearchQuery{Term: `:\p`}), "bs")
	wantIDs(t, "quotes", searchIDs(t, s, SearchQuery{Term: `'s "q`}), "quote")
}

func TestSearchMessagesInvalidChat(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.SearchMessages(context.Background(), "", SearchQuery{Term: "x"}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("empty chat: %v", err)
	}
	wantIDs(t, "unknown chat", searchIDs(t, s, SearchQuery{Term: "x"}))
}

func TestSearchMessagesDocumentNamesAndPolls(t *testing.T) {
	s := newTestStore(t)
	doc := msg(searchChat, "doc", 1, "see attached")
	doc.Kind = model.KindDocument
	mustSave(t, s, doc)
	mustExec(t, s, `INSERT INTO message_media (chat_jid, message_id, type, file_name) VALUES (?, 'doc', 4, 'Quarterly-REPORT.pdf')`, searchChat)
	img := msg(searchChat, "img", 2, "")
	img.Kind = model.KindImage
	mustSave(t, s, img)
	// Only documents match by file name (an image's stored name is not shown).
	mustExec(t, s, `INSERT INTO message_media (chat_jid, message_id, type, file_name) VALUES (?, 'img', 1, 'report-image.jpg')`, searchChat)
	poll := msg(searchChat, "poll", 3, "Where to eat?")
	poll.Kind = model.KindPoll
	mustSave(t, s, poll)
	if err := s.SavePoll(searchChat, "poll", Poll{Name: "Where to eat?", Options: []string{"Pizzeria Ⱥmore", "Sushi"}}); err != nil {
		t.Fatal(err)
	}
	broken := msg(searchChat, "broken", 4, "Broken poll")
	broken.Kind = model.KindPoll
	mustSave(t, s, broken)
	mustExec(t, s, `INSERT INTO polls (chat_jid, message_id, name, options_json) VALUES (?, 'broken', 'Broken poll', 'not json')`, searchChat)
	notPoll := msg(searchChat, "text-with-poll-row", 5, "unrelated")
	mustSave(t, s, notPoll)
	mustExec(t, s, `INSERT INTO polls (chat_jid, message_id, name, options_json) VALUES (?, 'text-with-poll-row', 'x', '["sushi"]')`, searchChat)

	wantIDs(t, "file name", searchIDs(t, s, SearchQuery{Term: "quarterly-report"}), "doc")
	wantIDs(t, "file name extension", searchIDs(t, s, SearchQuery{Term: ".PDF"}), "doc")
	wantIDs(t, "caption still matches", searchIDs(t, s, SearchQuery{Term: "attached"}), "doc")
	wantIDs(t, "image file name ignored", searchIDs(t, s, SearchQuery{Term: "report-image"}))
	wantIDs(t, "poll question", searchIDs(t, s, SearchQuery{Term: "where to"}), "poll")
	wantIDs(t, "poll option", searchIDs(t, s, SearchQuery{Term: "SUSHI"}), "poll")
	wantIDs(t, "poll option folded", searchIDs(t, s, SearchQuery{Term: "ⱥmore"}), "poll")
	wantIDs(t, "corrupt options keep the question", searchIDs(t, s, SearchQuery{Term: "broken"}), "broken")
	got, err := s.SearchMessages(context.Background(), searchChat, SearchQuery{Term: "quarterly"})
	if err != nil || len(got) != 1 || got[0].FileName != "Quarterly-REPORT.pdf" {
		t.Fatalf("document hit: %+v, %v", got, err)
	}
}

func TestSearchMessagesMentions(t *testing.T) {
	s := newTestStore(t)
	mention := func(id string, ts int64, jid string) {
		m := msg(searchChat, id, ts, "hey @123 look")
		m.Entities = []model.Entity{{Type: textfmt.Mention, Offset: 4, Length: 4, Data: jid}}
		mustSave(t, s, m)
	}
	mention("pn", 1, "123@s.whatsapp.net")
	mention("lid", 2, "987@lid")
	mention("other", 3, "555@s.whatsapp.net")
	bold := msg(searchChat, "bold", 4, "hey @123 look")
	bold.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 3}}
	mustSave(t, s, bold)
	two := msg(searchChat, "two", 5, "@1 and @2")
	two.Entities = []model.Entity{
		{Type: textfmt.Mention, Offset: 0, Length: 2, Data: "1@s.whatsapp.net"},
		{Type: textfmt.Mention, Offset: 7, Length: 2, Data: "987@lid"},
	}
	mustSave(t, s, two)

	q := SearchQuery{Term: "alice", Mentions: []string{"123@s.whatsapp.net", "987@lid"}}
	wantIDs(t, "mentioned JIDs", searchIDs(t, s, q), "two", "lid", "pn")
	wantIDs(t, "no mention list", searchIDs(t, s, SearchQuery{Term: "alice"}))
	wantIDs(t, "text still matches", searchIDs(t, s, SearchQuery{Term: "look", Mentions: []string{"1@s.whatsapp.net"}}), "two", "bold", "other", "lid", "pn")
	q.Senders = []string{"nobody@s.whatsapp.net"}
	wantIDs(t, "sender filter applies to mention hits", searchIDs(t, s, q))
}

func TestMessageSendersOrderAndSelf(t *testing.T) {
	s := newTestStore(t)
	add := func(id, sender string, fromMe bool, ts int64, kind model.MessageKind) {
		m := msg(searchChat, id, ts, "x")
		m.SenderID, m.FromMe, m.Kind = sender, fromMe, kind
		if kind == model.KindPinNotice {
			m.ReplyToID, m.Text = "a1", ""
		}
		mustSave(t, s, m)
	}
	add("a1", "alice@s.whatsapp.net", false, 10, model.KindText)
	add("b1", "bob@s.whatsapp.net", false, 20, model.KindText)
	add("me1", "old-own@s.whatsapp.net", true, 30, model.KindText)
	add("a2", "alice@s.whatsapp.net", false, 40, model.KindText)
	add("me2", "new-own@s.whatsapp.net", true, 15, model.KindText)
	add("hid", "hidden@s.whatsapp.net", false, 50, model.KindUnsupported)
	add("pin", "pinner@s.whatsapp.net", false, 60, model.KindPinNotice)
	add("del", "deleter@s.whatsapp.net", false, 70, model.KindText)
	if err := s.MarkDeleted(searchChat, "del"); err != nil {
		t.Fatal(err)
	}
	add("tie1", "zed@s.whatsapp.net", false, 5, model.KindText)
	add("tie2", "amy@s.whatsapp.net", false, 5, model.KindText)
	add("blank", "", false, 80, model.KindText)
	mustSave(t, s, msg("other@g.us", "o", 90, "x"))

	got, err := s.MessageSenders(context.Background(), searchChat)
	want := []string{"alice@s.whatsapp.net", SelfSender, "bob@s.whatsapp.net", "amy@s.whatsapp.net", "zed@s.whatsapp.net"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("MessageSenders = %q, %v; want %q", got, err, want)
	}
	if got, err := s.MessageSenders(context.Background(), "empty@g.us"); err != nil || len(got) != 0 {
		t.Fatalf("empty chat: %q, %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.MessageSenders(ctx, searchChat); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestSearchClosedStore(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(searchChat, "a", 1, "hello"))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SearchMessages(context.Background(), searchChat, SearchQuery{Term: "hello"}); err == nil {
		t.Error("search on a closed store succeeded")
	}
	if _, err := s.MessageSenders(context.Background(), searchChat); err == nil {
		t.Error("senders on a closed store succeeded")
	}
}

func TestSearchMessagesPollNameOnly(t *testing.T) {
	s := newTestStore(t)
	// A poll whose row text is empty (older rows): the poll table's question matches.
	p := msg(searchChat, "poll", 1, "")
	p.Kind = model.KindPoll
	mustSave(t, s, p)
	if err := s.SavePoll(searchChat, "poll", Poll{Name: "Team lunch?", Options: []string{"Yes", "No"}}); err != nil {
		t.Fatal(err)
	}
	wantIDs(t, "poll name", searchIDs(t, s, SearchQuery{Term: "LUNCH"}), "poll")
}

func TestSearchMessagesCorruptRows(t *testing.T) {
	ctx := context.Background()
	t.Run("scan", func(t *testing.T) {
		s := newTestStore(t)
		mustSave(t, s, msg(searchChat, "a", 1, "hello"))
		mustExec(t, s, `UPDATE messages SET kind = 'x' WHERE id = 'a'`)
		if _, err := s.SearchMessages(ctx, searchChat, SearchQuery{Term: "hello"}); err == nil {
			t.Fatal("corrupt kind: no error")
		}
	})
	t.Run("read back", func(t *testing.T) {
		s := newTestStore(t)
		mustSave(t, s, msg(searchChat, "a", 1, "hello"))
		mustExec(t, s, `UPDATE messages SET status = 'x' WHERE id = 'a'`)
		if _, err := s.SearchMessages(ctx, searchChat, SearchQuery{Term: "hello"}); err == nil {
			t.Fatal("corrupt status: no error")
		}
	})
	t.Run("entities", func(t *testing.T) {
		s := newTestStore(t)
		m := msg(searchChat, "a", 1, "hello")
		m.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 5}}
		mustSave(t, s, m)
		mustExec(t, s, `UPDATE message_entities SET offset = 'x'`)
		if _, err := s.SearchMessages(ctx, searchChat, SearchQuery{Term: "hello"}); err == nil {
			t.Fatal("corrupt entity: no error")
		}
	})
	t.Run("closed during read back", func(t *testing.T) {
		s := newTestStore(t)
		mustSave(t, s, msg(searchChat, "a", 1, "hello"))
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := s.messagesByID(searchChat, []string{"a"}); err == nil {
			t.Fatal("closed store: no error")
		}
	})
	t.Run("vanished rows are skipped", func(t *testing.T) {
		s := newTestStore(t)
		mustSave(t, s, msg(searchChat, "a", 1, "hello"))
		got, err := s.messagesByID(searchChat, []string{"gone", "a"})
		if err != nil || len(got) != 1 || got[0].ID != "a" {
			t.Fatalf("messagesByID = %+v, %v", got, err)
		}
	})
}
