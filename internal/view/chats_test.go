package view

import (
	"reflect"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func at(h int) time.Time { return time.Date(2026, 1, 1, h, 0, 0, 0, time.UTC) }

func cids(cs []model.Chat) []string {
	out := []string{}
	for _, c := range cs {
		out = append(out, c.ID)
	}
	return out
}

func TestSortChats(t *testing.T) {
	in := []model.Chat{
		{ID: "a", LastAt: at(1)},
		{ID: "b", LastAt: at(5)},
		{ID: "p1", Pinned: true, LastAt: at(2)},
		{ID: "p2", Pinned: true, LastAt: at(9)},
		{ID: "t1", LastAt: at(3)},
		{ID: "t2", LastAt: at(3)},
	}
	orig := append([]model.Chat(nil), in...)
	got := SortChats(in)
	if want := []string{"p2", "p1", "b", "t1", "t2", "a"}; !reflect.DeepEqual(cids(got), want) {
		t.Fatalf("got %v want %v", cids(got), want)
	}
	if !reflect.DeepEqual(in, orig) {
		t.Fatal("input mutated")
	}
	if g := SortChats(nil); g == nil || len(g) != 0 {
		t.Error("nil -> empty non-nil")
	}
}

func TestFilterChats(t *testing.T) {
	in := []model.Chat{{ID: "1", Name: "ALIce"}, {ID: "2", Name: "çelik"}, {ID: "3", Name: "Bob"}, {ID: "4", Name: "İstanbul"}}
	orig := append([]model.Chat(nil), in...)
	if got := FilterChats(in, ""); len(got) != 4 {
		t.Error("empty -> all")
	}
	if got := FilterChats(in, "ali"); !reflect.DeepEqual(cids(got), []string{"1"}) {
		t.Errorf("ali: %v", cids(got))
	}
	if got := FilterChats(in, "ÇEL"); !reflect.DeepEqual(cids(got), []string{"2"}) {
		t.Errorf("ÇEL: %v", cids(got))
	}
	if got := FilterChats(in, "lıc"); len(got) != 0 {
		t.Errorf("unexpected: %v", cids(got))
	}
	// Lowercasing İ changes byte length; must still be safe and match.
	if got := FilterChats(in, "stan"); !reflect.DeepEqual(cids(got), []string{"4"}) {
		t.Errorf("stan: %v", cids(got))
	}
	got := FilterChats(in, "zzz")
	if got == nil || len(got) != 0 {
		t.Errorf("no match must be empty non-nil: %#v", got)
	}
	if !reflect.DeepEqual(in, orig) {
		t.Fatal("mutated")
	}
	all := FilterChats(in, "")
	all[0].Name = "x"
	if in[0].Name == "x" {
		t.Error("aliasing on empty query")
	}
}

func TestApplyNewMessage(t *testing.T) {
	chats := []model.Chat{
		{ID: "pin", Pinned: true, LastAt: at(1)},
		{ID: "a", Name: "A", LastAt: at(2), Unread: 1},
		{ID: "b", Name: "B", LastAt: at(3)},
	}
	orig := append([]model.Chat(nil), chats...)
	m := model.Message{ID: "m", ChatID: "a", SenderName: "Zed", At: at(8), Kind: model.KindImage, Text: "cap", Status: model.StatusDelivered}
	got := ApplyNewMessage(chats, m, "", "A")
	if !reflect.DeepEqual(cids(got), []string{"pin", "a", "b"}) {
		t.Fatalf("order %v", cids(got))
	}
	a := got[1]
	if a.LastMessage != "cap" || a.LastKind != model.KindImage || a.LastSender != "Zed" || a.LastFromMe ||
		a.LastStatus != model.StatusDelivered || !a.LastAt.Equal(at(8)) || a.Unread != 2 || a.Name != "A" {
		t.Errorf("updated: %+v", a)
	}
	if !reflect.DeepEqual(chats, orig) {
		t.Fatal("input mutated")
	}
	// open chat: no unread
	if g := ApplyNewMessage(chats, m, "a", "A"); g[1].Unread != 1 {
		t.Errorf("open chat unread %d", g[1].Unread)
	}
	// from me: no unread
	mm := m
	mm.FromMe = true
	if g := ApplyNewMessage(chats, mm, "", "A"); g[1].Unread != 1 || !g[1].LastFromMe {
		t.Errorf("fromMe: %+v", g[1])
	}
	// unknown direct + group
	d := ApplyNewMessage(chats, model.Message{ID: "n", ChatID: "9@s.whatsapp.net", Text: "hi", At: at(9)}, "", "Nine")
	if d[1].ID != "9@s.whatsapp.net" || d[1].Name != "Nine" || d[1].Kind != model.ChatDirect || d[1].Unread != 1 {
		t.Errorf("new direct: %+v", d[1])
	}
	g := ApplyNewMessage(chats, model.Message{ID: "n", ChatID: "1@g.us", At: at(9)}, "", "Grp")
	if g[1].Kind != model.ChatGroup || len(g) != 4 {
		t.Errorf("new group: %+v", g)
	}
	// unknown chat that is open: inserted with 0 unread
	o := ApplyNewMessage(nil, model.Message{ID: "n", ChatID: "x", At: at(9)}, "x", "X")
	if len(o) != 1 || o[0].Unread != 0 {
		t.Errorf("open new: %+v", o)
	}
}

func TestApplyStatusMutedClearUnread(t *testing.T) {
	chats := []model.Chat{
		{ID: "a", LastFromMe: true, LastStatus: model.StatusSent, Unread: 3},
		{ID: "b", LastFromMe: false, LastStatus: model.StatusSent, Unread: 2},
	}
	orig := append([]model.Chat(nil), chats...)

	if g := ApplyStatus(chats, "a", model.StatusRead); g[0].LastStatus != model.StatusRead {
		t.Error("upgrade")
	}
	if g := ApplyStatus(chats, "a", model.StatusPending); g[0].LastStatus != model.StatusSent {
		t.Error("downgrade")
	}
	if g := ApplyStatus(chats, "b", model.StatusRead); g[1].LastStatus != model.StatusSent {
		t.Error("not from me")
	}
	if g := ApplyStatus(chats, "zz", model.StatusRead); !reflect.DeepEqual(g, chats) {
		t.Error("unknown chat")
	}
	if g := ApplyMuted(chats, "b", true); !g[1].Muted || g[0].Muted {
		t.Error("muted")
	}
	if g := ApplyMuted(ApplyMuted(chats, "b", true), "b", false); g[1].Muted {
		t.Error("unmute")
	}
	if g := ClearUnread(chats, "a"); g[0].Unread != 0 || g[1].Unread != 2 {
		t.Error("clear")
	}
	if !reflect.DeepEqual(chats, orig) {
		t.Fatal("input mutated")
	}
	if g := ApplyStatus(nil, "a", model.StatusRead); g == nil {
		t.Error("nil input should give non-nil")
	}
}

func TestApplyStatusFailed(t *testing.T) {
	chats := []model.Chat{
		{ID: "p", LastFromMe: true, LastStatus: model.StatusPending},
		{ID: "r", LastFromMe: true, LastStatus: model.StatusRead},
	}
	if g := ApplyStatus(chats, "p", model.StatusFailed); g[0].LastStatus != model.StatusFailed {
		t.Error("pending should fail")
	}
	if g := ApplyStatus(chats, "r", model.StatusFailed); g[1].LastStatus != model.StatusRead {
		t.Error("read must not become failed")
	}
	if g := ApplyStatus(chats, "r", model.StatusPlayed); g[1].LastStatus != model.StatusPlayed {
		t.Error("played upgrades read")
	}
}
