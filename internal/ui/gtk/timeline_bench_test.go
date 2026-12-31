package gtkui

import (
	"fmt"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func benchTimelineMessages(n int, base time.Time) []model.Message {
	msgs := make([]model.Message, n)
	for i := range msgs {
		msgs[i] = model.Message{
			ID:       fmt.Sprintf("m%06d", i),
			ChatID:   chatA.ID,
			SenderID: "peer@s.whatsapp.net",
			At:       base.Add(time.Duration(i) * time.Second),
			Text:     "hello world",
			Status:   model.StatusSent,
		}
	}
	return msgs
}

func BenchmarkTimelineAppend(b *testing.B) {
	for _, size := range []int{500, 2000} {
		b.Run(fmt.Sprintf("n=%d", size), func(b *testing.B) {
			now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
			base := now.Add(-time.Duration(size+1000) * time.Second)
			initial := benchTimelineMessages(size, base)

			s := &recSurface{}
			c := &Context{
				Now: func() time.Time { return now },
			}
			k := newChatController(c, s)
			k.isOpen = true
			k.chat = chatA
			k.loaded = true
			k.hasMore = true
			k.msgs = initial
			k.publish(updReset)

			// Measure single incoming message append (controller + surface diff/byKey).
			nextAt := initial[len(initial)-1].At.Add(time.Second)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				m := model.Message{
					ID:       fmt.Sprintf("live%08d", i),
					ChatID:   chatA.ID,
					SenderID: "peer@s.whatsapp.net",
					At:       nextAt.Add(time.Duration(i) * time.Second),
					Text:     "new message",
					Status:   model.StatusDelivered,
				}
				k.apply(model.Event{Type: model.EventNewMessage, Message: &m})
				if len(k.msgs) > size+100 {
					// Reset window periodically so N stays close to size.
					b.StopTimer()
					k.msgs = benchTimelineMessages(size, base)
					k.unread = nil
					k.publish(updReset)
					s.rows = s.rows[:0]
					nextAt = k.msgs[len(k.msgs)-1].At.Add(time.Second)
					b.StartTimer()
				}
			}
		})
	}
}

func BenchmarkTimelineStatusUpdate(b *testing.B) {
	for _, size := range []int{500, 2000} {
		b.Run(fmt.Sprintf("n=%d", size), func(b *testing.B) {
			now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
			base := now.Add(-time.Duration(size+1000) * time.Second)
			initial := benchTimelineMessages(size, base)
			targetID := initial[size-1].ID

			s := &recSurface{}
			c := &Context{
				Now: func() time.Time { return now },
			}
			k := newChatController(c, s)
			k.isOpen = true
			k.chat = chatA
			k.loaded = true
			k.hasMore = true
			k.msgs = initial
			k.publish(updReset)

			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				st := model.StatusDelivered
				if i%2 == 1 {
					st = model.StatusRead
				}
				k.apply(model.Event{
					Type:       model.EventMessageStatus,
					ChatID:     chatA.ID,
					MessageIDs: []string{targetID},
					NewStatus:  st,
				})
				if i%2 == 1 {
					// Reset status back to Sent so the next iteration advances again.
					b.StopTimer()
					k.msgs[size-1].Status = model.StatusSent
					k.publish(updReset)
					s.rows = s.rows[:0]
					b.StartTimer()
				}
			}
		})
	}
}

func BenchmarkDiffTimeline(b *testing.B) {
	for _, size := range []int{500, 2000} {
		b.Run(fmt.Sprintf("n=%d", size), func(b *testing.B) {
			now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
			base := now.Add(-time.Duration(size+1000) * time.Second)
			msgs := benchTimelineMessages(size, base)
			oldRows := view.BuildRows(msgs, now)
			curMsgs := append(append([]model.Message(nil), msgs...), model.Message{
				ID:       "live",
				ChatID:   chatA.ID,
				SenderID: "peer@s.whatsapp.net",
				At:       msgs[len(msgs)-1].At.Add(time.Second),
				Text:     "new message",
			})
			curRows := view.BuildRows(curMsgs, now)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = diffTimeline(oldRows, curRows)
			}
		})
	}
}
