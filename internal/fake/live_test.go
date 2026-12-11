package fake

import (
	"context"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestLiveScenario(t *testing.T) {
	b, err := New(Options{Scenario: "live", Seed: 1, AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := context.Background()
	before, err := b.FetchMessages(ctx, AliceChatID, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Older pages and other chats start nothing; the same chat starts once.
	cur := model.CursorOf(before[0])
	if _, err := b.FetchMessages(ctx, AliceChatID, 10, &cur); err != nil {
		t.Fatal(err)
	}
	if _, err := b.FetchMessages(ctx, direct(3), 10, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := b.FetchMessages(ctx, AliceChatID, 50, nil); err != nil {
		t.Fatal(err)
	}

	got := map[model.EventType][]model.Event{}
	deadline := time.After(5 * time.Second)
	for len(got[model.EventTyping]) == 0 {
		select {
		case ev := <-b.Events():
			got[ev.Type] = append(got[ev.Type], ev)
		case <-deadline:
			t.Fatalf("events so far %v", got)
		}
	}
	if h := got[model.EventHistorySync]; len(h) != 1 || h[0].Progress != 42 {
		t.Fatalf("history %+v", h)
	}
	up, del := got[model.EventMessageUpdate], got[model.EventMessageDeleted]
	if len(up) != 1 || up[0].Message == nil || !up[0].Message.Edited || up[0].Message.Text == "" || len(del) != 1 {
		t.Fatalf("edit %+v delete %+v", up, del)
	}
	if ty := got[model.EventTyping]; ty[0].ChatID != AliceChatID || ty[0].SenderID != AliceChatID || !ty[0].Typing {
		t.Fatalf("typing %+v", ty)
	}
	// The store reflects the edit and the delete.
	after, _ := b.FetchMessages(ctx, AliceChatID, 50, nil)
	byID := map[string]model.Message{}
	for _, m := range after {
		byID[m.ID] = m
	}
	if m := byID[up[0].Message.ID]; !m.Edited || m.Text != up[0].Message.Text {
		t.Fatalf("stored edit %+v", m)
	}
	if m := byID[del[0].MessageIDs[0]]; !m.Deleted || m.Text != "" {
		t.Fatalf("stored delete %+v", m)
	}

	// The group: two members typing, refreshed.
	if _, err := b.FetchMessages(ctx, GroupChatID, 50, nil); err != nil {
		t.Fatal(err)
	}
	senders := map[string]bool{}
	for len(senders) < 2 {
		select {
		case ev := <-b.Events():
			if ev.Type == model.EventTyping && ev.ChatID == GroupChatID {
				senders[ev.SenderID] = true
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("group typers %v", senders)
		}
	}
}

func TestLiveScenarioOnlyWhenLive(t *testing.T) {
	b, err := New(Options{Scenario: "default", Seed: 1, AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.FetchMessages(context.Background(), GroupChatID, 50, nil); err != nil {
		t.Fatal(err)
	}
	if len(b.liveStarted) != 0 {
		t.Fatal("script started outside the live scenario")
	}
	b.Close()
	// A closed live backend starts nothing.
	lb, err := New(Options{Scenario: "live", Seed: 1, AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	lb.Close()
	lb.mu.Lock()
	lb.liveOnOpenLocked(GroupChatID)
	lb.mu.Unlock()
	if len(lb.liveStarted) != 0 {
		t.Fatal("script started on a closed backend")
	}
}
