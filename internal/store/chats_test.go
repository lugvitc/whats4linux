package store

import (
	"context"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func chatByID(t *testing.T, s *Store, jid string) model.Chat {
	t.Helper()
	chats, err := s.Chats()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chats {
		if c.ID == jid {
			return c
		}
	}
	t.Fatalf("chat %s not found in %+v", jid, chats)
	return model.Chat{}
}

func TestChatsDerived(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()

	// Group chat with a last message from someone else.
	if err := s.UpsertChat(ChatPatch{JID: "g@g.us", Kind: ptr(model.ChatGroup), Name: ptr("Group")}); err != nil {
		t.Fatal(err)
	}
	gm := msg("g@g.us", "G1", 100, "hello group")
	gm.SenderID = "alice@s.whatsapp.net"
	gm.Kind = model.KindImage
	mustSave(t, s, gm)
	if err := s.TouchChat("g@g.us", "G1", time.Unix(100, 0), true); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchChat("g@g.us", "G1", time.Unix(100, 0), true); err != nil {
		t.Fatal(err)
	}

	// Direct chat, pinned and muted, own last message.
	pinAt := time.Unix(500, 0)
	muteTo := now.Add(time.Hour).Truncate(time.Second)
	if err := s.UpsertChat(ChatPatch{JID: "d@s.whatsapp.net", Kind: ptr(model.ChatDirect), Name: ptr("Dee"), PinnedAt: &pinAt, MutedUntil: &muteTo}); err != nil {
		t.Fatal(err)
	}
	dm := msg("d@s.whatsapp.net", "D1", 50, "mine")
	dm.FromMe = true
	dm.Status = model.StatusRead
	dm.SenderID = "me@s.whatsapp.net"
	mustSave(t, s, dm)
	if err := s.TouchChat("d@s.whatsapp.net", "D1", time.Unix(50, 0), false); err != nil {
		t.Fatal(err)
	}

	// Archived chat, muted forever, expired mute elsewhere.
	if err := s.UpsertChat(ChatPatch{JID: "a@s.whatsapp.net", Archived: ptr(true), MutedUntil: ptr(MuteForever)}); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchChat("a@s.whatsapp.net", "missing", time.Unix(900, 0), false); err != nil {
		t.Fatal(err)
	}
	past := now.Add(-time.Hour).Truncate(time.Second)
	if err := s.UpsertChat(ChatPatch{JID: "e@s.whatsapp.net", MutedUntil: &past}); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchChat("e@s.whatsapp.net", "", time.Unix(200, 0), false); err != nil {
		t.Fatal(err)
	}

	chats, err := s.Chats()
	if err != nil {
		t.Fatal(err)
	}
	order := ""
	for _, c := range chats {
		order += c.ID[:1]
	}
	// Not archived first; pinned first; then by activity; archived last.
	if order != "dega" {
		t.Fatalf("order = %q", order)
	}

	g := chats[2]
	if g.Name != "Group" || g.Kind != model.ChatGroup || g.LastMessage != "hello group" ||
		g.LastKind != model.KindImage || g.LastSender != "alice@s.whatsapp.net" || g.LastFromMe ||
		!g.LastAt.Equal(time.Unix(100, 0)) || g.Unread != 2 || g.Pinned || g.Muted || g.Archived {
		t.Fatalf("group chat: %+v", g)
	}
	d := chats[0]
	if !d.Pinned || !d.PinnedAt.Equal(pinAt) || !d.Muted || !d.MutedUntil.Equal(muteTo) ||
		!d.LastFromMe || d.LastStatus != model.StatusRead || d.LastSender != "" || d.Unread != 0 || d.LastMessage != "mine" {
		t.Fatalf("direct chat: %+v", d)
	}
	a := chats[3]
	if !a.Archived || !a.Muted || !a.MutedUntil.IsZero() || a.LastMessage != "" || !a.LastAt.Equal(time.Unix(900, 0)) || a.Kind != model.ChatDirect {
		t.Fatalf("archived chat: %+v", a)
	}
	e := chats[1]
	if e.Muted || !e.MutedUntil.Equal(past) || e.Pinned || !e.PinnedAt.IsZero() {
		t.Fatalf("expired mute: %+v", e)
	}

	// A deleted last message previews as empty with its kind preserved.
	if err := s.MarkDeleted("g@g.us", "G1"); err != nil {
		t.Fatal(err)
	}
	if g := chatByID(t, s, "g@g.us"); g.LastMessage != "" {
		t.Fatalf("deleted preview: %+v", g)
	}
}

func TestUpsertChatPatch(t *testing.T) {
	s := newTestStore(t)
	if err := s.UpsertChat(ChatPatch{}); err == nil {
		t.Fatal("empty JID must fail")
	}
	// Insert with defaults.
	if err := s.UpsertChat(ChatPatch{JID: "x"}); err != nil {
		t.Fatal(err)
	}
	c := chatByID(t, s, "x")
	if c.Kind != model.ChatDirect || c.Name != "" || c.Pinned || c.Archived || c.Muted || c.Unread != 0 || c.ParentJID != "" {
		t.Fatalf("defaults: %+v", c)
	}
	// Full patch.
	pin := time.Unix(10, 0)
	mute := time.Now().Add(24 * time.Hour).Truncate(time.Second)
	full := ChatPatch{
		JID: "x", Kind: ptr(model.ChatCommunity), Name: ptr("Comm"), ParentJID: ptr("p@g.us"),
		IsParent: ptr(true), IsDefaultSub: ptr(true), Archived: ptr(true), PinnedAt: &pin, MutedUntil: &mute,
	}
	if err := s.UpsertChat(full); err != nil {
		t.Fatal(err)
	}
	c = chatByID(t, s, "x")
	if c.Kind != model.ChatCommunity || c.Name != "Comm" || c.ParentJID != "p@g.us" || !c.IsParent ||
		!c.IsDefaultSub || !c.Archived || !c.Pinned || !c.PinnedAt.Equal(pin) || !c.Muted || !c.MutedUntil.Equal(mute) {
		t.Fatalf("full patch: %+v", c)
	}
	// Partial patch leaves other fields alone.
	if err := s.UpsertChat(ChatPatch{JID: "x", Name: ptr("Renamed")}); err != nil {
		t.Fatal(err)
	}
	c = chatByID(t, s, "x")
	if c.Name != "Renamed" || c.Kind != model.ChatCommunity || !c.Pinned || !c.Archived || !c.Muted {
		t.Fatalf("partial patch: %+v", c)
	}
	// Zero times clear pin and mute; false flags clear.
	zero := time.Time{}
	if err := s.UpsertChat(ChatPatch{JID: "x", PinnedAt: &zero, MutedUntil: &zero, Archived: ptr(false), IsParent: ptr(false), ParentJID: ptr("")}); err != nil {
		t.Fatal(err)
	}
	c = chatByID(t, s, "x")
	if c.Pinned || !c.PinnedAt.IsZero() || c.Muted || !c.MutedUntil.IsZero() || c.Archived || c.IsParent || c.ParentJID != "" {
		t.Fatalf("cleared: %+v", c)
	}
	var pinned any
	if err := s.db.QueryRow(`SELECT pinned_at FROM chats WHERE jid = 'x'`).Scan(&pinned); err != nil || pinned != nil {
		t.Fatalf("unpinned pinned_at = %v, %v; want NULL", pinned, err)
	}
	// Mute forever round-trips as -1.
	if err := s.UpsertChat(ChatPatch{JID: "x", MutedUntil: ptr(MuteForever)}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT muted_until FROM chats WHERE jid = 'x'`); n != -1 {
		t.Fatalf("mute forever stored as %d", n)
	}
	if c := chatByID(t, s, "x"); !c.Muted || !c.MutedUntil.IsZero() {
		t.Fatalf("mute forever: %+v", c)
	}
}

func TestTouchChatUnread(t *testing.T) {
	s := newTestStore(t)
	if err := s.TouchChat("", "1", time.Unix(1, 0), true); err == nil {
		t.Fatal("empty JID must fail")
	}
	mustSave(t, s, msg("c", "1", 10, "first"))
	mustSave(t, s, msg("c", "2", 20, "second"))
	mustSave(t, s, msg("c", "0", 5, "older"))
	// Creates the row when missing.
	if err := s.TouchChat("c", "1", time.Unix(10, 0), true); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchChat("c", "2", time.Unix(20, 0), true); err != nil {
		t.Fatal(err)
	}
	// An older message arriving late counts as unread but does not
	// replace the preview or move activity backwards.
	if err := s.TouchChat("c", "0", time.Unix(5, 0), true); err != nil {
		t.Fatal(err)
	}
	c := chatByID(t, s, "c")
	if c.Unread != 3 || c.LastMessage != "second" || !c.LastAt.Equal(time.Unix(20, 0)) {
		t.Fatalf("after touches: %+v", c)
	}
	// Own message: no unread increment; same timestamp replaces the preview.
	mustSave(t, s, msg("c", "3", 20, "reply"))
	if err := s.TouchChat("c", "3", time.Unix(20, 0), false); err != nil {
		t.Fatal(err)
	}
	c = chatByID(t, s, "c")
	if c.Unread != 3 || c.LastMessage != "reply" {
		t.Fatalf("own message: %+v", c)
	}
	if err := s.ClearUnread("c"); err != nil {
		t.Fatal(err)
	}
	if c := chatByID(t, s, "c"); c.Unread != 0 {
		t.Fatalf("ClearUnread: %+v", c)
	}
	if err := s.ClearUnread("unknown"); err != nil {
		t.Fatalf("ClearUnread unknown chat: %v", err)
	}
	// TouchChat keeps existing metadata.
	if err := s.UpsertChat(ChatPatch{JID: "c", Name: ptr("Cee"), Kind: ptr(model.ChatGroup)}); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchChat("c", "3", time.Unix(30, 0), true); err != nil {
		t.Fatal(err)
	}
	if c := chatByID(t, s, "c"); c.Name != "Cee" || c.Kind != model.ChatGroup || c.Unread != 1 {
		t.Fatalf("metadata after touch: %+v", c)
	}
}

func TestChatsLastEntities(t *testing.T) {
	s := newTestStore(t)
	// Older message with entities, then a newer last message with its own.
	old := msg("a@s.whatsapp.net", "A1", 10, "old bold")
	old.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 4, Length: 4}}
	mustSave(t, s, old)
	last := msg("a@s.whatsapp.net", "A2", 20, "hi https://x.io")
	last.Entities = []model.Entity{
		{Type: textfmt.Italic, Offset: 0, Length: 2},
		{Type: textfmt.URL, Offset: 3, Length: 12, Data: "https://x.io"},
	}
	mustSave(t, s, last)
	if err := s.TouchChat("a@s.whatsapp.net", "A2", time.Unix(20, 0), false); err != nil {
		t.Fatal(err)
	}
	// A plain last message has no entities; a chat without messages neither.
	mustSave(t, s, msg("b@s.whatsapp.net", "B1", 30, "plain"))
	if err := s.TouchChat("b@s.whatsapp.net", "B1", time.Unix(30, 0), false); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertChat(ChatPatch{JID: "c@s.whatsapp.net"}); err != nil {
		t.Fatal(err)
	}

	a := chatByID(t, s, "a@s.whatsapp.net")
	if len(a.LastEntities) != 2 || a.LastEntities[0] != last.Entities[0] || a.LastEntities[1] != last.Entities[1] {
		t.Fatalf("last entities = %+v", a.LastEntities)
	}
	if b := chatByID(t, s, "b@s.whatsapp.net"); b.LastEntities != nil {
		t.Fatalf("plain chat entities = %+v", b.LastEntities)
	}
	if c := chatByID(t, s, "c@s.whatsapp.net"); c.LastEntities != nil {
		t.Fatalf("empty chat entities = %+v", c.LastEntities)
	}
	// Chat (single) loads them too.
	one, err := s.Chat("a@s.whatsapp.net")
	if err != nil || len(one.LastEntities) != 2 {
		t.Fatalf("Chat = %+v, %v", one.LastEntities, err)
	}
	// Query errors surface.
	s.db.Close()
	ctx := context.Background()
	if err := loadLastEntities(ctx, s.db, ``, nil, []model.Chat{{ID: "a@s.whatsapp.net"}}); err == nil {
		t.Fatal("closed db: no error")
	}
	if err := loadLastEntities(ctx, s.db, ``, nil, nil); err != nil {
		t.Fatalf("no chats: %v", err)
	}
	if _, err := s.Chats(); err == nil {
		t.Fatal("closed db: Chats returned no error")
	}
}

// TestChatsSnapshot: a message stored between the chat SELECT and the
// entity SELECT must not mix the old last text with the new entities.
func TestChatsSnapshot(t *testing.T) {
	s := newTestStore(t)
	old := msg("a@s.whatsapp.net", "A1", 10, "old bold")
	old.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 4, Length: 4}}
	mustSave(t, s, old)
	if err := s.TouchChat("a@s.whatsapp.net", "A1", time.Unix(10, 0), false); err != nil {
		t.Fatal(err)
	}
	hooked := false
	s.chatsReadHook = func() {
		if hooked {
			return
		}
		hooked = true
		nw := msg("a@s.whatsapp.net", "A2", 20, "new italic text")
		nw.Entities = []model.Entity{{Type: textfmt.Italic, Offset: 0, Length: 3}, {Type: textfmt.Strike, Offset: 4, Length: 6}}
		mustSave(t, s, nw)
		if err := s.TouchChat("a@s.whatsapp.net", "A2", time.Unix(20, 0), false); err != nil {
			t.Error(err)
		}
	}
	chats, err := s.Chats()
	if err != nil {
		t.Fatal(err)
	}
	if !hooked || len(chats) != 1 {
		t.Fatalf("hooked=%v chats=%d", hooked, len(chats))
	}
	c := chats[0]
	if c.LastMessage != "old bold" || len(c.LastEntities) != 1 || c.LastEntities[0] != old.Entities[0] {
		t.Fatalf("inconsistent snapshot: %q %+v", c.LastMessage, c.LastEntities)
	}
	// The next read sees the new message with its own entities.
	s.chatsReadHook = nil
	c = chatByID(t, s, "a@s.whatsapp.net")
	if c.LastMessage != "new italic text" || len(c.LastEntities) != 2 {
		t.Fatalf("after write: %q %+v", c.LastMessage, c.LastEntities)
	}
}
