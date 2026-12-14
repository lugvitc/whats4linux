package fake

import (
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// The "live" scenario is the default fixture plus scripted live events for
// screenshots of the chat view: when a chat's newest page is first fetched,
// history sync reports 42%, the family group gets two members typing (kept
// alive), and in Alice's chat her newest message is edited, the one before
// it deleted, and she types.
const (
	liveDelay   = 50 * time.Millisecond // after the first fetch
	liveRefresh = 3 * time.Second       // typing presence repeat
	liveEdited  = "Actually make it *7:30*, the table is booked then"
)

// liveOnOpenLocked starts the scripted events of chatID once. Caller holds b.mu.
func (b *Backend) liveOnOpenLocked(chatID string) {
	if b.opts.Scenario != "live" || b.closed || b.liveStarted[chatID] {
		return
	}
	var typers []string
	switch chatID {
	case GroupChatID:
		typers = []string{direct(100000 + 1*100 + 0), direct(100000 + 1*100 + 1)}
	case AliceChatID:
		typers = []string{AliceChatID}
	default:
		return
	}
	if b.liveStarted == nil {
		b.liveStarted = map[string]bool{}
	}
	b.liveStarted[chatID] = true
	b.wg.Add(1)
	go b.liveLoop(chatID, typers)
}

func (b *Backend) liveLoop(chatID string, typers []string) {
	defer b.wg.Done()
	t := time.NewTimer(liveDelay)
	defer t.Stop()
	first := true
	for {
		select {
		case <-b.done:
			return
		case <-t.C:
		}
		b.mu.Lock()
		if first {
			b.emitLocked(model.Event{Type: model.EventHistorySync, Progress: 42})
			if chatID == AliceChatID {
				b.liveEditDeleteLocked(chatID)
			}
			first = false
		}
		for _, s := range typers {
			b.emitLocked(model.Event{Type: model.EventTyping, ChatID: chatID, SenderID: s, Typing: true})
		}
		b.mu.Unlock()
		t.Reset(liveRefresh)
	}
}

// liveEditDeleteLocked edits the newest incoming text message of chatID and
// deletes the incoming message before it. Caller holds b.mu.
func (b *Backend) liveEditDeleteLocked(chatID string) {
	msgs := b.msgs[chatID]
	done := 0
	for i := len(msgs) - 1; i >= 0 && done < 2; i-- {
		m := &msgs[i]
		if m.FromMe || m.Deleted {
			continue
		}
		if done == 0 {
			m.Kind, m.Edited, m.Forwarded, m.Card = model.KindText, true, false, nil // forwards cannot be edited
			m.Text, m.Entities = textfmt.Parse(liveEdited, nil)
			cp := *m
			b.emitLocked(model.Event{Type: model.EventMessageUpdate, ChatID: chatID, MessageIDs: []string{m.ID}, Message: &cp})
		} else {
			m.Deleted, m.Text, m.Entities, m.Card = true, "", nil, nil
			b.emitLocked(model.Event{Type: model.EventMessageDeleted, ChatID: chatID, MessageIDs: []string{m.ID}})
		}
		done++
	}
}
