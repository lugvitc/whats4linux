package gtkui

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestChatKindAndFallbackName(t *testing.T) {
	for jid, kind := range map[string]model.ChatKind{
		"1@g.us": model.ChatGroup, "2@newsletter": model.ChatNewsletter,
		"status@broadcast": model.ChatBroadcast, "91987@s.whatsapp.net": model.ChatDirect, "9@lid": model.ChatDirect,
	} {
		if got := chatKindOf(jid); got != kind {
			t.Errorf("chatKindOf(%q) = %v", jid, got)
		}
	}
	for jid, want := range map[string]string{
		"919876543210@s.whatsapp.net":   "+919876543210",
		"919876543210:3@s.whatsapp.net": "+919876543210",
		"123456789@lid":                 "123456789",
		"120363025550000001@g.us":       "120363025550000001",
		"@g.us":                         "@g.us",
		"weird":                         "weird",
	} {
		if got := jidFallbackName(jid); got != want {
			t.Errorf("jidFallbackName(%q) = %q, want %q", jid, got, want)
		}
	}
	c := transientChat(model.Chat{ID: "1@g.us", Unread: 4})
	if c.Kind != model.ChatGroup || c.Name != "1" || c.Unread != 0 {
		t.Fatalf("transientChat %+v", c)
	}
	c = transientChat(model.Chat{ID: "1@g.us", Name: "Sub", Kind: model.ChatCommunity, ParentJID: "p@g.us"})
	if c.Kind != model.ChatCommunity || c.Name != "Sub" || c.ParentJID != "p@g.us" {
		t.Fatalf("caller's values kept: %+v", c)
	}
}

func TestChatListTransient(t *testing.T) {
	l := newChatList()
	var m fakeStringList
	l.set(testChats())
	m.sync(t, l)

	if l.addTransient(model.Chat{ID: "a@s.whatsapp.net"}) {
		t.Fatal("known chat added as transient")
	}
	if !l.addTransient(model.Chat{ID: "x@newsletter", Name: "News"}) {
		t.Fatal("not added")
	}
	if l.addTransient(model.Chat{ID: "x@newsletter"}) {
		t.Fatal("added twice")
	}
	if _, ok := l.selectChat("x@newsletter"); !ok {
		t.Fatal("transient chat not selectable")
	}
	m.sync(t, l)
	if !slices.Contains(m.ids, "x@newsletter") || !l.isTransient("x@newsletter") {
		t.Fatalf("not shown: %v", m.ids)
	}
	c, _ := l.chat("x@newsletter")
	if c.Kind != model.ChatNewsletter {
		t.Fatalf("kind %v", c.Kind)
	}

	// A backend refresh without it keeps the selected transient entry.
	l.set(testChats())
	m.sync(t, l)
	if !slices.Contains(m.ids, "x@newsletter") {
		t.Fatal("selected transient dropped by a refresh")
	}
	// Renaming it.
	if c, ok := l.renameTransient("x@newsletter", "Daily News"); !ok || c.Name != "Daily News" {
		t.Fatalf("rename %+v %v", c, ok)
	}
	if _, ok := l.renameTransient("a@s.whatsapp.net", "x"); ok {
		t.Fatal("renamed a real chat")
	}

	// Selecting another chat drops it.
	l.selectChat("a@s.whatsapp.net")
	m.sync(t, l)
	if slices.Contains(m.ids, "x@newsletter") || l.isTransient("x@newsletter") {
		t.Fatalf("transient kept after leaving it: %v", m.ids)
	}

	// A refresh that carries it makes it a real chat.
	l.addTransient(model.Chat{ID: "y@s.whatsapp.net"})
	l.selectChat("y@s.whatsapp.net")
	withY := append(testChats(), model.Chat{ID: "y@s.whatsapp.net", Name: "Yara", LastAt: chatT0})
	l.set(withY)
	if l.isTransient("y@s.whatsapp.net") {
		t.Fatal("still transient after the backend listed it")
	}
	if c, _ := l.chat("y@s.whatsapp.net"); c.Name != "Yara" {
		t.Fatalf("backend value not used: %+v", c)
	}

	// A message makes a transient chat real.
	l.addTransient(model.Chat{ID: "z@s.whatsapp.net"})
	l.selectChat("z@s.whatsapp.net")
	l.apply(model.Event{Type: model.EventNewMessage, Message: &model.Message{ID: "1", ChatID: "z@s.whatsapp.net", FromMe: true, At: chatT0}})
	if l.isTransient("z@s.whatsapp.net") {
		t.Fatal("transient after a message")
	}
	l.selectChat("a@s.whatsapp.net")
	if _, ok := l.chat("z@s.whatsapp.net"); !ok {
		t.Fatal("real chat dropped")
	}

	// A refresh drops an unselected transient entry; reset forgets all.
	l.addTransient(model.Chat{ID: "u@s.whatsapp.net"})
	l.set(testChats())
	if _, ok := l.chat("u@s.whatsapp.net"); ok {
		t.Fatal("unselected transient kept by a refresh")
	}
	l.addTransient(model.Chat{ID: "v@s.whatsapp.net"})
	l.reset()
	if l.transient != nil {
		t.Fatal("reset kept transient entries")
	}
	l.dropTransientExcept("") // no-op without entries
}

// A chat without a list entry (a channel) becomes the open one: nothing is
// shown for it, no row is the open chat's and new messages of the chat
// opened before count as unread, also through a backend refresh.
func TestChatListSelectUnlisted(t *testing.T) {
	l := newChatList()
	var m fakeStringList
	l.set(testChats())
	m.sync(t, l)
	const a, ch = "a@s.whatsapp.net", "x@newsletter"
	unread := func() int { c, _ := l.chat(a); return c.Unread }
	msg := func(id string) model.Event {
		return model.Event{Type: model.EventNewMessage, Message: &model.Message{ID: id, ChatID: a, SenderID: a, At: chatT0}}
	}
	l.selectChat(a)
	l.apply(msg("1"))
	if unread() != 0 {
		t.Fatalf("open chat has %d unread", unread())
	}
	l.addTransient(model.Chat{ID: "s@s.whatsapp.net"})
	l.selectChat("s@s.whatsapp.net")
	l.selectUnlisted(ch)
	m.sync(t, l)
	if len(m.ids) != len(testChats()) || len(l.transient) != 0 || l.position(ch) >= 0 {
		t.Fatalf("shown %v, transient %v", m.ids, l.transient)
	}
	l.selectChat(a)
	m.sync(t, l)
	l.selectUnlisted(ch)
	if !l.dirty(a) {
		t.Fatal("the row left is not rebound without its highlight")
	}
	l.apply(msg("2"))
	if unread() != 1 {
		t.Fatalf("%d unread in the chat left, want 1", unread())
	}
	l.set(l.chats)
	if unread() != 1 {
		t.Fatalf("%d unread after a refresh, want 1", unread())
	}
	if _, ok := l.selectChat(a); !ok || unread() != 0 {
		t.Fatalf("reopened: %v, %d unread", ok, unread())
	}
}

// nameBackend answers the optional lookups used for transient chats.
type nameBackend struct {
	stubBackend
	contact, group string
	channels       []model.Chat
	err            error
}

func (b *nameBackend) ContactName(context.Context, string) (string, error) { return b.contact, b.err }
func (b *nameBackend) GroupDetails(_ context.Context, jid string) (model.GroupInfo, error) {
	return model.GroupInfo{JID: jid, Name: b.group}, b.err
}
func (b *nameBackend) LeaveGroup(context.Context, string) error { return nil }
func (b *nameBackend) ListChannels(context.Context) ([]model.Chat, error) {
	return b.channels, b.err
}

func TestResolveChatName(t *testing.T) {
	ctx := context.Background()
	b := &nameBackend{contact: " Meera ", group: " Family ", channels: []model.Chat{{ID: "n@newsletter", Name: "Daily"}}}
	for jid, want := range map[string]string{
		"1@s.whatsapp.net": "Meera",
		"g@g.us":           "Family",
		"n@newsletter":     "Daily",
	} {
		if got, ok := resolveChatName(ctx, b, jid); !ok || got != want {
			t.Errorf("resolveChatName(%q) = %q %v, want %q", jid, got, ok, want)
		}
	}
	// Unknown channel falls back to the contact name.
	if got, _ := resolveChatName(ctx, b, "other@newsletter"); got != "Meera" {
		t.Fatalf("channel fallback %q", got)
	}
	// Empty group name falls back too.
	b.group = ""
	if got, _ := resolveChatName(ctx, b, "g@g.us"); got != "Meera" {
		t.Fatalf("group fallback %q", got)
	}
	// Phone-number-only names are no names; errors give nothing.
	b.contact = "+91 98765 43210"
	if _, ok := resolveChatName(ctx, b, "1@s.whatsapp.net"); ok {
		t.Fatal("number accepted as a name")
	}
	b.err = errors.New("offline")
	if _, ok := resolveChatName(ctx, b, "g@g.us"); ok {
		t.Fatal("name despite errors")
	}
	if _, ok := resolveChatName(ctx, &stubBackend{}, "1@s.whatsapp.net"); ok {
		t.Fatal("name without capabilities")
	}
}

func TestHostWithoutParts(t *testing.T) {
	var h *Host
	h.Toast("x")
	h.SelectChat("a")
	h.SelectChatWith(model.Chat{ID: "a"})
	h.RefreshOpenChat()
	h.ComposerInsert("x")
	h.ComposerFocus()
	h.MarkSent("a")
	h.RefreshSendState()
	h.OpenSidePanel(SidePanel{})
	h.CloseSidePanel("")
	h.ShowPage(FullPage{})
	h.ClosePage("x")
	h.ShowContent(ContentPage{})
	h.CloseContent("")
	var found []bool
	h.JumpToMessage("a", "b", func(f bool) { found = append(found, f) })
	h.JumpToMessage("a", "b", nil)
	if !slices.Equal(found, []bool{false}) {
		t.Fatalf("jump on a nil host: %v", found)
	}
	if h.Context() != nil || h.Backend() != nil || h.Window() != nil || h.SelfJID() != "" ||
		h.SidePanelID() != "" || h.ChatArea() != nil || h.ComposerView() != nil {
		t.Fatal("nil host returned non-zero values")
	}
	if _, ok := h.Name("x"); ok {
		t.Fatal("name")
	}
	if _, ok := h.OpenChat(); ok {
		t.Fatal("open chat")
	}
	if _, ok := h.Message("a", "b"); ok {
		t.Fatal("message")
	}
	if h.UpdateMessage("a", "b", func(m model.Message) model.Message { return m }) {
		t.Fatal("update")
	}
	if !h.SendOptions("a").IsZero() {
		t.Fatal("options")
	}
	if err := h.SetCSSLayer("", "x"); err == nil {
		t.Fatal("empty layer name accepted")
	}
	if err := h.SetCSSLayer("user", "x {"); err != nil {
		t.Fatalf("no UI: %v", err)
	}

	// A Host of a bare Context has the backend but no widgets.
	b := &stubBackend{}
	c := &Context{Backend: b, Toast: func(string) {}}
	hc := c.Host()
	if hc.Backend() != b || hc.Window() != nil {
		t.Fatal("bare host")
	}
	hc.Toast("hi")
	hc.SelectChat("  ")
	if (*Context)(nil).Host() != nil {
		t.Fatal("nil context host")
	}
}
