package store

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// hiddenMsg is a legacy "unsupported" row: no text, no payload.
func hiddenMsg(chat, id string, ts int64) model.Message {
	m := msg(chat, id, ts, "")
	m.Kind = model.KindUnsupported
	return m
}

func TestHidden(t *testing.T) {
	cases := []struct {
		name string
		m    model.Message
		want bool
	}{
		{"unsupported", model.Message{Kind: model.KindUnsupported}, true},
		{"revoked unsupported", model.Message{Kind: model.KindUnsupported, Deleted: true}, false},
		{"as displayed revoked", model.Message{Kind: model.KindDeleted, Deleted: true}, false},
		{"text", model.Message{Kind: model.KindText}, false},
		{"empty text", model.Message{}, false},
		{"pin notice", model.Message{Kind: model.KindPinNotice}, false},
		{"unknown future kind", model.Message{Kind: model.MessageKind(999)}, false},
	}
	for _, c := range cases {
		if got := Hidden(c.m); got != c.want {
			t.Errorf("%s: Hidden = %v, want %v", c.name, got, c.want)
		}
	}
}

// Hidden rows are left out of the timeline without shortening pages: every
// page but the last is full, ordering and cursors (including rows sharing a
// second, ordered by Seq) stay correct, and a revoked hidden row shows as
// deleted.
func TestMessagesSkipHiddenAcrossPages(t *testing.T) {
	s := newTestStore(t)
	const chat = "c@s.whatsapp.net"
	// Saved in arrival order: Seq follows the slice. Several rows share a
	// second so the (ts, seq, id) tie-break crosses page boundaries.
	rows := []model.Message{
		hiddenMsg(chat, "h0", 100), // oldest row is hidden
		msg(chat, "v1", 100, "one"),
		hiddenMsg(chat, "h1", 100),
		msg(chat, "v2", 100, "two"),
		msg(chat, "v3", 101, "three"),
		hiddenMsg(chat, "h2", 102),
		hiddenMsg(chat, "h3", 102),
		msg(chat, "v4", 102, "four"),
		msg(chat, "v5", 103, "five"),
		hiddenMsg(chat, "rv", 103), // revoked below: visible as deleted
		msg(chat, "v6", 104, "six"),
		hiddenMsg(chat, "h4", 105), // newest row is hidden
	}
	for _, m := range rows {
		mustSave(t, s, m)
	}
	if err := s.MarkDeleted(chat, "rv"); err != nil {
		t.Fatal(err)
	}
	const want = "v1,v2,v3,v4,v5,rv,v6"
	for _, limit := range []int{1, 2, 3, 4, 7, 200} {
		var all []model.Message
		var cur *model.Cursor
		for range 20 {
			page, err := s.Messages(chat, limit, cur)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range page {
				if Hidden(m) {
					t.Fatalf("limit %d: hidden %s served", limit, m.ID)
				}
			}
			all = append(page, all...)
			if len(page) < limit {
				break
			}
			c := model.CursorOf(page[0])
			cur = &c
		}
		if got := galleryIDs(all); got != want {
			t.Errorf("limit %d: got %s, want %s", limit, got, want)
		}
	}
	page, err := s.Messages(chat, 2, nil)
	if err != nil || galleryIDs(page) != "rv,v6" {
		t.Fatalf("newest page %q %v", galleryIDs(page), err)
	}
	if page[0].Kind != model.KindDeleted {
		t.Errorf("revoked hidden row kind %v, want deleted", page[0].Kind)
	}
	// A cursor given by ID only (no Seq) still resolves, also on a hidden row.
	page, err = s.Messages(chat, 10, &model.Cursor{At: time.Unix(102, 0), ID: "h3"})
	if err != nil || galleryIDs(page) != "v1,v2,v3" {
		t.Fatalf("cursor on hidden row: %q %v", galleryIDs(page), err)
	}
}

func TestMessagesOnlyHidden(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, hiddenMsg("c", "h1", 100))
	mustSave(t, s, hiddenMsg("c", "h2", 101))
	page, err := s.Messages("c", 50, nil)
	if err != nil || len(page) != 0 {
		t.Fatalf("got %v %v, want an empty page", page, err)
	}
}

// touch records a saved message as the chat's newest (like the backend).
func touch(t *testing.T, s *Store, m model.Message) {
	t.Helper()
	if err := s.TouchChat(m.ChatID, m.ID, m.At, false); err != nil {
		t.Fatal(err)
	}
}

// A chat whose preview row is hidden shows its newest visible message
// instead (text, entities, kind, sender, status and time), and sorts by it.
func TestChatsPreviewSkipsHidden(t *testing.T) {
	s := newTestStore(t)
	const g, d = "g@g.us", "d@s.whatsapp.net"
	if err := s.UpsertChat(ChatPatch{JID: g, Kind: ptr(model.ChatGroup)}); err != nil {
		t.Fatal(err)
	}
	old := msg(g, "g0", 80, "older")
	old.SenderID = "bob@s.whatsapp.net"
	vis := msg(g, "g1", 100, "hi *all*")
	vis.SenderID = "alice@s.whatsapp.net"
	vis.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 3, Length: 3}}
	vis.Text = "hi all"
	// Same second as the hidden row's predecessor and saved later: Seq
	// orders the visible fallback among equal timestamps.
	same := msg(g, "g2", 100, "same second, later")
	same.SenderID = "carol@s.whatsapp.net"
	same.Entities = []model.Entity{{Type: textfmt.Italic, Offset: 0, Length: 4}}
	for _, m := range []model.Message{old, vis, same, hiddenMsg(g, "gh1", 300), hiddenMsg(g, "gh2", 300)} {
		mustSave(t, s, m)
		touch(t, s, m)
	}
	// d: visible message at 200, newer than g's visible one but older than
	// g's hidden ones. d must sort first.
	dm := msg(d, "d1", 200, "direct")
	dm.FromMe, dm.Status = true, model.StatusRead
	mustSave(t, s, dm)
	touch(t, s, dm)

	chats, err := s.Chats()
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 2 || chats[0].ID != d || chats[1].ID != g {
		t.Fatalf("order %+v", chats)
	}
	c := chats[1]
	if c.LastMessage != "same second, later" || c.LastKind != model.KindText || c.LastSender != "carol@s.whatsapp.net" ||
		!c.LastAt.Equal(time.Unix(100, 0)) || c.LastFromMe {
		t.Errorf("group preview %+v", c)
	}
	if len(c.LastEntities) != 1 || c.LastEntities[0].Type != textfmt.Italic {
		t.Errorf("group preview entities %+v", c.LastEntities)
	}
	one, err := s.Chat(g)
	if err != nil || one.LastMessage != c.LastMessage || !one.LastAt.Equal(c.LastAt) || len(one.LastEntities) != 1 {
		t.Errorf("Chat(%s) = %+v %v, want %+v", g, one, err, c)
	}
	if chats[0].LastMessage != "direct" || chats[0].LastStatus != model.StatusRead || !chats[0].LastFromMe {
		t.Errorf("direct preview %+v", chats[0])
	}
}

// A chat with nothing but hidden rows reads as a chat without messages
// (zero LastAt, empty preview); its row and unread count are kept.
func TestChatsOnlyHidden(t *testing.T) {
	s := newTestStore(t)
	const d = "d@s.whatsapp.net"
	h := hiddenMsg(d, "h1", 100)
	mustSave(t, s, h)
	touch(t, s, h)
	if err := s.SetUnread(d, 3); err != nil {
		t.Fatal(err)
	}
	c := chatByID(t, s, d)
	if !c.LastAt.IsZero() || c.LastMessage != "" || c.LastKind == model.KindUnsupported || len(c.LastEntities) != 0 {
		t.Errorf("hidden-only chat %+v", c)
	}
	if c.Unread != 3 {
		t.Errorf("unread %d, want the stored 3", c.Unread)
	}
	// A visible message arriving later becomes the preview as usual.
	v := msg(d, "v1", 50, "older but visible")
	mustSave(t, s, v)
	touch(t, s, v) // older than last_activity: the pointer stays on h1
	if c := chatByID(t, s, d); c.LastMessage != "older but visible" || !c.LastAt.Equal(time.Unix(50, 0)) {
		t.Errorf("fallback to the older visible message: %+v", c)
	}
}

// Previews that are not hidden keep their behaviour: a revoked hidden row
// reads as deleted, a missing or NULL preview stays empty with the chat's
// activity time.
func TestChatsPreviewUnchangedCases(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("r", "v", 50, "visible"))
	h := hiddenMsg("r", "h", 100)
	mustSave(t, s, h)
	touch(t, s, h)
	if err := s.MarkDeleted("r", "h"); err != nil {
		t.Fatal(err)
	}
	if c := chatByID(t, s, "r"); c.LastKind != model.KindDeleted || !c.LastAt.Equal(time.Unix(100, 0)) {
		t.Errorf("revoked hidden preview %+v", c)
	}
	mustSave(t, s, msg("n", "v", 50, "visible"))
	if err := s.TouchChat("n", "", time.Unix(70, 0), false); err != nil {
		t.Fatal(err)
	}
	if c := chatByID(t, s, "n"); c.LastMessage != "" || !c.LastAt.Equal(time.Unix(70, 0)) {
		t.Errorf("NULL preview %+v", c)
	}
	if err := s.TouchChat("x", "gone", time.Unix(90, 0), false); err != nil {
		t.Fatal(err)
	}
	if c := chatByID(t, s, "x"); c.LastMessage != "" || !c.LastAt.Equal(time.Unix(90, 0)) {
		t.Errorf("missing preview message %+v", c)
	}
}

// Many chats with hidden previews: each falls back to its own message.
func TestChatsPreviewHiddenMany(t *testing.T) {
	s := newTestStore(t)
	for i := range 30 {
		chat := fmt.Sprintf("c%02d@s.whatsapp.net", i)
		mustSave(t, s, msg(chat, "v", int64(1000+i), fmt.Sprintf("text %d", i)))
		h := hiddenMsg(chat, "h", int64(5000-i)) // hidden order is reversed
		mustSave(t, s, h)
		touch(t, s, h)
	}
	chats, err := s.Chats()
	if err != nil || len(chats) != 30 {
		t.Fatalf("%d chats, %v", len(chats), err)
	}
	for i, c := range chats {
		n := 29 - i // sorted by the visible messages' times, newest first
		if c.ID != fmt.Sprintf("c%02d@s.whatsapp.net", n) || c.LastMessage != fmt.Sprintf("text %d", n) {
			t.Fatalf("chat %d = %s %q", i, c.ID, c.LastMessage)
		}
	}
}

// Gallery pages never contained hidden rows (no media row, no URL entity);
// kept as a guard.
func TestGalleryNeverShowsHidden(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, hiddenMsg("c", "h", 100))
	mustSave(t, s, linkMsg("c", "l", 101, "https://x.example", model.Entity{Type: textfmt.URL, Offset: 0, Length: 17}))
	got, err := s.GalleryMessages("c", []model.MessageKind{model.KindImage, model.KindUnsupported}, true, 50, nil)
	if err != nil || galleryIDs(got) != "l" {
		t.Fatalf("gallery %q %v", galleryIDs(got), err)
	}
}

// OldestBefore names the oldest stored row (hidden ones included) strictly
// before a cursor: the anchor for asking the phone for older history when
// a page runs short because the rows left are hidden.
func TestOldestBefore(t *testing.T) {
	s := newTestStore(t)
	const chat = "c"
	for _, m := range []model.Message{
		hiddenMsg(chat, "h0", 100),
		hiddenMsg(chat, "h1", 100), // same second, later: h0 stays oldest
		msg(chat, "v1", 101, "one"),
		hiddenMsg(chat, "h2", 102),
		msg(chat, "v2", 103, "two"),
	} {
		mustSave(t, s, m)
	}
	v1, err := s.Message(chat, "v1")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		cur  model.Cursor
		want string
	}{
		{"from newest", model.Cursor{At: time.Unix(103, 0), ID: "v2"}, "h0"},
		{"seq cursor", model.CursorOf(v1), "h0"},
		{"id-only cursor", model.Cursor{At: time.Unix(101, 0), ID: "v1"}, "h0"},
		{"hidden-row cursor", model.Cursor{At: time.Unix(100, 0), ID: "h1"}, "h0"},
		{"unknown id", model.Cursor{At: time.Unix(101, 0), ID: "zz"}, "h0"},
		{"future cursor", model.Cursor{At: time.Unix(999, 0)}, "h0"},
	} {
		got, err := s.OldestBefore(chat, c.cur)
		if err != nil || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.want)
		}
	}
	if _, err := s.OldestBefore(chat, model.Cursor{At: time.Unix(100, 0), ID: "h0"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("nothing older: %v", err)
	}
	if _, err := s.OldestBefore("empty", model.Cursor{At: time.Unix(100, 0)}); !errors.Is(err, ErrNotFound) {
		t.Errorf("empty chat: %v", err)
	}
	s.Close()
	if _, err := s.OldestBefore(chat, model.Cursor{At: time.Unix(103, 0), ID: "v2"}); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("closed store: %v", err)
	}
}
