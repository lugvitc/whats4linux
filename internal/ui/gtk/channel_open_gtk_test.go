// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// chanOpenBackend is the m5 fake with unread channels; it records which
// chats were marked read and can hold the channel list back.
type chanOpenBackend struct {
	*fake.Backend
	mu     sync.Mutex
	read   []string
	unread map[string]int
	muted  string        // a muted channel
	gate   chan struct{} // nil: the channel list answers at once
}

func (b *chanOpenBackend) ListChannels(ctx context.Context) ([]model.Chat, error) {
	if b.gate != nil {
		select {
		case <-b.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	chats, err := b.Backend.ListChannels(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range chats {
		chats[i].Unread = b.unread[chats[i].ID]
		chats[i].Muted = chats[i].Muted || chats[i].ID == b.muted
	}
	return chats, err
}

func (b *chanOpenBackend) MarkRead(ctx context.Context, chatID string, ids []string) error {
	if ids == nil { // the sidebar's call; the chat view's carries message IDs
		b.mu.Lock()
		b.read = append(b.read, chatID)
		delete(b.unread, chatID)
		b.mu.Unlock()
	}
	return b.Backend.MarkRead(ctx, chatID, ids)
}

func (b *chanOpenBackend) reads() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.read)
}

// chanOpenListed fails when the chat list holds a channel or marks a row.
func chanOpenListed(u *ui, when string) {
	l := u.sidebar.list
	for _, id := range slices.Concat(l.shown, fake.M5ChannelIDs) {
		if _, ok := l.chat(id); ok && isChannelID(id) {
			failf("%s: channel %s in the chat list", when, id)
		}
	}
	if len(l.transient) != 0 {
		failf("%s: transient entries %v", when, l.transient)
	}
	if pos := u.sidebar.sel.Selected(); pos != gtk.INVALID_LIST_POSITION {
		failf("%s: row %d selected in the chat list", when, pos)
	}
	for _, r := range u.sidebar.rows {
		if r.root.HasCSSClass("selected") {
			failf("%s: row %s highlighted in the chat list", when, r.id)
		}
	}
}

// Opening a channel is not opening a chat-list row: the list gets no entry
// and highlights none, the chat opened before counts new messages as unread
// again, and the sidebar stays as it was (tab, archive, search text).
func TestChannelOpenLeavesChatList(t *testing.T) {
	setupCommunities(t)
	b := &chanOpenBackend{Backend: newM5(t)}
	contact, channel := fake.M5ContactID, fake.M5ChannelIDs[0]
	msg := func(id string) model.Event {
		return model.Event{Type: model.EventNewMessage, Message: &model.Message{ID: id, ChatID: contact, SenderID: contact, Text: "hi", At: time.Now()}}
	}
	runUISteps(t, b, Options{}, steps(
		patient(stepLoaded, 3),
		stepOpenSlow(contact),
		uiStep{"the open chat's messages are seen", func(u *ui) bool {
			u.sidebar.setWindowFocused(true)
			u.sidebar.Apply(msg("seen"))
			if c, _ := u.sidebar.list.chat(contact); c.Unread != 0 {
				failf("open chat has %d unread", c.Unread)
			}
			return true
		}},
		uiStep{"open a channel", func(u *ui) bool {
			u.c.Host().SelectChatWith(model.Chat{ID: channel, Name: "Tech"})
			if u.chatView.ChatID() != channel || u.sidebar.CurrentTab() != tabChats {
				failf("open %q on tab %q", u.chatView.ChatID(), u.sidebar.CurrentTab())
			}
			chanOpenListed(u, "channel open")
			u.sidebar.Apply(msg("unseen"))
			if c, _ := u.sidebar.list.chat(contact); c.Unread != 1 {
				failf("message to a chat no longer open: %d unread, want 1", c.Unread)
			}
			// A reload of the backend's list keeps the count too.
			c, _ := u.sidebar.list.chat(contact)
			u.sidebar.SetChats(slices.Clone(u.sidebar.list.chats))
			if got, _ := u.sidebar.list.chat(contact); got.Unread != c.Unread {
				failf("reload: %d unread, want %d", got.Unread, c.Unread)
			}
			chanOpenListed(u, "after a reload")
			return true
		}},
		uiStep{"a transient chat goes when a channel opens", func(u *ui) bool {
			u.c.Host().SelectChatWith(model.Chat{ID: "15550009999@s.whatsapp.net", Name: "Stranger"})
			if !u.sidebar.list.isTransient("15550009999@s.whatsapp.net") {
				failf("no transient entry")
			}
			u.c.Host().SelectChatWith(model.Chat{ID: channel, Name: "Tech"})
			chanOpenListed(u, "after a transient chat")
			return true
		}},
		uiStep{"back to the chat", func(u *ui) bool {
			u.sidebar.Select(contact)
			c, _ := u.sidebar.list.chat(contact)
			if u.chatView.ChatID() != contact || c.Unread != 0 || u.sidebar.sel.Selected() != uint(u.sidebar.list.position(contact)) {
				failf("open %q, %d unread, row %d selected", u.chatView.ChatID(), c.Unread, u.sidebar.sel.Selected())
			}
			return true
		}},
		uiStep{"archive and search stay", func(u *ui) bool {
			u.sidebar.list.setArchived(contact, true)
			u.sidebar.refresh()
			u.sidebar.ShowArchived(true)
			u.sidebar.search.SetText("a")
			if !u.sidebar.Archived() {
				failf("archive not shown")
			}
			u.c.Host().SelectChatWith(model.Chat{ID: channel, Name: "Tech"})
			if !u.sidebar.Archived() || u.sidebar.search.Text() != "a" || u.chatView.ChatID() != channel {
				failf("archived %v, search %q, open %q", u.sidebar.Archived(), u.sidebar.search.Text(), u.chatView.ChatID())
			}
			chanOpenListed(u, "archive")
			return true
		}},
	)...)
}

// The Channels tab stays when one of its rows is activated: the highlight
// moves to it, its unread posts are marked read once and its badge goes.
func TestChannelOpenFromTab(t *testing.T) {
	setupCommunities(t)
	ids := fake.M5ChannelIDs
	b := &chanOpenBackend{Backend: newM5(t), unread: map[string]int{ids[0]: 2}}
	check := func(u *ui, open string) {
		tab := chanTab(u)
		if u.chatView.ChatID() != open || u.sidebar.CurrentTab() != channelsTabID {
			failf("open %q on tab %q, want %q on %q", u.chatView.ChatID(), u.sidebar.CurrentTab(), open, channelsTabID)
		}
		for _, id := range ids {
			r := channelRowOf(tab, id)
			if r == nil {
				failf("no row for %s", id)
				return
			}
			if got := r.chat.root.HasCSSClass("selected"); got != (id == open) {
				failf("%s open: row %s highlighted %v", open, id, got)
			}
		}
	}
	runUISteps(t, b, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(channelsTabID),
		patient(stepChanState(tabStateList), 3),
		uiStep{"open an unread channel", func(u *ui) bool {
			r := channelRowOf(chanTab(u), ids[0])
			if r == nil || r.chat.unread != 2 {
				failf("no unread channel row")
				return true
			}
			r.row.Activate()
			check(u, ids[0])
			if r := channelRowOf(chanTab(u), ids[0]); r.chat.unread != 0 {
				failf("badge still shows %d", r.chat.unread)
			}
			if u.chatView.ctl.chat.Unread != 2 {
				failf("the chat view got %d unread, want 2 (its separator and receipts)", u.chatView.ctl.chat.Unread)
			}
			return true
		}},
		uiStep{"marked read", func(u *ui) bool { return slices.Equal(b.reads(), []string{ids[0]}) }},
		uiStep{"another one, then the first again", func(u *ui) bool {
			channelRowOf(chanTab(u), ids[1]).row.Activate()
			check(u, ids[1])
			channelRowOf(chanTab(u), ids[0]).row.Activate()
			check(u, ids[0])
			channelRowOf(chanTab(u), ids[0]).row.Activate() // already open
			check(u, ids[0])
			return true
		}},
		uiStep{"read once", func(u *ui) bool {
			if got := b.reads(); !slices.Equal(got, []string{ids[0]}) {
				failf("marked read %q", got)
			}
			// A chat opened from elsewhere leaves the tab for the chat list.
			u.c.Host().SelectChat(fake.M5ContactID)
			if u.sidebar.CurrentTab() != tabChats || u.chatView.ChatID() != fake.M5ContactID {
				failf("tab %q, open %q", u.sidebar.CurrentTab(), u.chatView.ChatID())
			}
			return true
		}},
	)...)
}

// A channel opened by JID alone (a jump to one of its posts) opens with what
// the Channels tab knows of it: named at once, muted, and with its unread
// posts, which are marked read. Without that its badge went, but came back
// with the next reload.
func TestChannelOpenByJIDUsesTab(t *testing.T) {
	setupCommunities(t)
	id := fake.M5ChannelIDs[0]
	b := &chanOpenBackend{Backend: newM5(t), unread: map[string]int{id: 2}, muted: id}
	runUISteps(t, b, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(channelsTabID),
		patient(stepChanState(tabStateList), 3),
		uiStep{"by JID", func(u *ui) bool {
			want := chanTab(u).shownCs[slices.IndexFunc(chanTab(u).shownCs, func(c model.Chat) bool { return c.ID == id })]
			u.c.Host().SelectChat(id)
			chat, _ := u.c.Host().OpenChat()
			if chat.Name != want.Name || u.chatView.name.Text() != want.Name || !chat.Muted || chat.Unread != 2 {
				failf("opened as %+v, header %q", chat, u.chatView.name.Text())
			}
			if r := channelRowOf(chanTab(u), id); r.chat.unread != 0 || !r.chat.root.HasCSSClass("selected") {
				failf("row: %d unread, highlighted %v", r.chat.unread, r.chat.root.HasCSSClass("selected"))
			}
			return true
		}},
		uiStep{"marked read", func(u *ui) bool { return slices.Equal(b.reads(), []string{id}) }},
	)...)
}

// A channel opened by JID alone is named in the background, as a chat-list
// entry is; opened again it keeps that name, and a name that arrives after
// another chat was opened changes nothing.
func TestChannelOpenByJIDIsNamed(t *testing.T) {
	setupChatInfo(t)
	b := &chanOpenBackend{Backend: newM5(t), gate: make(chan struct{})}
	first, second := fake.M5ChannelIDs[0], fake.M5ChannelIDs[1]
	const name = "Tech Daily \U0001F4F0"
	var contactName string
	runUISteps(t, b, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"late name of a channel left", func(u *ui) bool {
			u.c.Host().SelectChat(second)
			if got := u.chatView.name.Text(); got != jidFallbackName(second) {
				failf("name before the lookup %q", got)
			}
			u.c.Host().SelectChat(fake.M5ContactID)
			contactName = u.chatView.name.Text()
			close(b.gate)
			return true
		}},
		uiStep{"by JID", func(u *ui) bool { u.c.Host().SelectChat(first); return true }},
		patient(uiStep{"named", func(u *ui) bool { return u.chatView.name.Text() == name }}, 3),
		uiStep{"again by JID", func(u *ui) bool {
			u.c.Host().SelectChat(first)
			chat, _ := u.c.Host().OpenChat()
			if u.chatView.name.Text() != name || chat.Name != name {
				failf("reopened as %q (%q)", u.chatView.name.Text(), chat.Name)
			}
			if contactName == "" || contactName == name {
				failf("contact shown as %q", contactName)
			}
			u.c.Host().SelectChat(fake.M5ContactID)
			if got := u.chatView.name.Text(); got != contactName {
				failf("contact named %q, want %q", got, contactName)
			}
			return true
		}},
	)...)
}

// The open channel has no chat-list value to follow, so the chat view's own
// follows its mute and name: the header menu offers Unmute after a mute.
func TestChannelOpenFollowsUpdates(t *testing.T) {
	setupChatInfo(t)
	b := &channelMuter{Backend: newM5(t)}
	id := fake.M5ChannelIDs[0]
	menuHas := func(u *ui, label string) bool {
		chat, _ := u.c.Host().OpenChat()
		return slices.ContainsFunc(chatHeaderMenuItems(u.c.Host(), chat), func(i chatHeaderMenuItem) bool { return i.label == i18n.T(label) })
	}
	until := time.Now().Add(time.Hour)
	runUISteps(t, b, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"open", func(u *ui) bool {
			h := u.c.Host()
			h.SelectChatWith(model.Chat{ID: id, Name: "Tech"})
			if !menuHas(u, "Mute notifications") {
				failf("no mute item")
			}
			u.handle(model.Event{Type: model.EventChatMuted, ChatID: id, Muted: true})
			if chat, _ := h.OpenChat(); !chat.Muted || !chat.MutedUntil.IsZero() || !menuHas(u, "Unmute notifications") {
				failf("after a mute: %+v", chat)
			}
			u.handle(model.Event{Type: model.EventChatMuted, ChatID: id})
			if chat, _ := h.OpenChat(); chat.Muted || !menuHas(u, "Mute notifications") {
				failf("after an unmute: %+v", chat)
			}
			u.handle(model.Event{Type: model.EventChatMuted, ChatID: id, Muted: true, Chat: &model.Chat{ID: id, Name: "Tech", Muted: true, MutedUntil: until}})
			if chat, _ := h.OpenChat(); !chat.Muted || !chat.MutedUntil.Equal(until) {
				failf("after a timed mute: %+v", chat)
			}
			u.handle(model.Event{Type: model.EventChatUpdate, ChatID: id, Chat: &model.Chat{ID: id, Name: "Tech Weekly", Kind: model.ChatNewsletter}})
			if chat, _ := h.OpenChat(); chat.Name != "Tech Weekly" || chat.Muted || u.chatView.name.Text() != "Tech Weekly" {
				failf("after an update: %+v, header %q", chat, u.chatView.name.Text())
			}
			// Nothing of another channel, and no name lost to an update without one.
			u.handle(model.Event{Type: model.EventChatMuted, ChatID: fake.M5ChannelIDs[1], Muted: true})
			u.handle(model.Event{Type: model.EventChatUpdate, ChatID: fake.M5ChannelIDs[1], Chat: &model.Chat{ID: fake.M5ChannelIDs[1], Name: "Other", Muted: true}})
			u.handle(model.Event{Type: model.EventChatUpdate, ChatID: id, Chat: &model.Chat{ID: id}})
			u.handle(model.Event{Type: model.EventChatUpdate, ChatID: id})
			if chat, _ := h.OpenChat(); chat.Name != "Tech Weekly" || chat.Muted {
				failf("after unrelated events: %+v", chat)
			}
			return true
		}},
	)...)
}
