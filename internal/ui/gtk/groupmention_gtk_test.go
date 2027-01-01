// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// Bubbles, quotes and the chat list name a mentioned group: as our own list
// does, else as the message says, else by its number. A new name reaches
// them without moving the chat or losing the selected text.
func TestGroupMentionNamesShown(t *testing.T) {
	const (
		chat    = "grp@g.us"
		ours    = "120363000000000021@g.us"
		theirs  = "120363000000000022@g.us"
		unknown = "120363000000000023@g.us"
	)
	b := newExtBackend()
	msg := func(id, jid, sent string) model.Message {
		text, ents := textfmt.Parse("ask *@"+jid+"* first", nil)
		if sent != "" {
			ents = append(ents, model.Entity{Type: textfmt.GroupName, Offset: len("ask "), Length: len("@" + jid), Data: sent})
		}
		return model.Message{ID: id, ChatID: chat, SenderID: "alice@s.whatsapp.net", SenderName: "Alice", Kind: model.KindText,
			Text: text, Entities: ents, Status: model.StatusRead}
	}
	msgs := mkMsgs(chat, 30, extT0.Add(-time.Hour), "gr")
	for _, m := range []model.Message{msg("theirs", theirs, "Book club"), msg("unknown", unknown, ""), msg("ours", ours, "Old name")} {
		m.At = extT0.Add(time.Duration(len(msgs)) * time.Second)
		msgs = append(msgs, m)
	}
	reply := msg("reply", theirs, "Book club")
	reply.Quote = &model.Quote{MessageID: "theirs", SenderID: reply.SenderID, Kind: model.KindText, Text: reply.Text, Entities: reply.Entities}
	reply.Text, reply.Entities, reply.ReplyToID, reply.At = "yes", nil, "theirs", extT0.Add(time.Minute)
	b.msgs[chat] = append(msgs, reply)
	last := msg("last", ours, "Old name")
	for i := range b.chats {
		if b.chats[i].ID == chat {
			b.chats[i].LastMessage, b.chats[i].LastSender, b.chats[i].LastEntities = last.Text, "Alice", last.Entities
		}
	}
	oursChat := model.Chat{ID: ours, Name: "Parents", Kind: model.ChatGroup, LastAt: extT0.Add(-3 * time.Hour)}
	b.chats = append(b.chats, oursChat)

	shown := func(u *ui, want map[string]string) bool {
		for id, text := range want {
			w := u.chatView.bound["m_"+id]
			if w == nil || w.text.Text() != text {
				return false
			}
		}
		return true
	}
	preview := func(u *ui) string {
		for _, r := range u.sidebar.rows {
			if r.id == chat {
				return r.preview.Text()
			}
		}
		return ""
	}
	var at float64
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"chat list", func(u *ui) bool { return preview(u) == "Alice: ask @Parents first" }},
		stepOpen(chat),
		uiStep{"bubbles", func(u *ui) bool {
			return shown(u, map[string]string{"theirs": "ask @Book club first", "unknown": "ask @120363000000000023 first",
				"ours": "ask @Parents first"})
		}},
		uiStep{"quote", func(u *ui) bool {
			p := quoteTestPart(u.chatView.bound["m_reply"])
			return quoteTestShown(p) && p.view.snippet.Text() == "ask @Book club first"
		}},
		uiStep{"select and scroll up a little", func(u *ui) bool {
			u.chatView.bound["m_theirs"].text.SelectRegion(0, 5)
			u.chatView.adj.SetValue(u.chatView.adj.Value() - 60)
			at = u.chatView.adj.Value()
			return true
		}},
		uiStep{"renamed", func(u *ui) bool {
			c := oursChat
			c.Name = "Parents 7B"
			u.handle(model.Event{Type: model.EventChatUpdate, ChatID: ours, Chat: &c})
			return true
		}},
		uiStep{"new name everywhere", func(u *ui) bool {
			return preview(u) == "Alice: ask @Parents 7B first" && shown(u, map[string]string{"ours": "ask @Parents 7B first"})
		}},
		uiStep{"nothing moved", func(u *ui) bool {
			if start, end, ok := u.chatView.bound["m_theirs"].text.SelectionBounds(); !ok || start != 0 || end != 5 {
				failf("selection %d-%d %v", start, end, ok)
			}
			if got := u.chatView.adj.Value(); got != at {
				failf("scrolled from %v to %v", at, got)
			}
			return true
		}},
	)...)
}
