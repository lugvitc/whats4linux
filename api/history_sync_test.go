package api

import (
	"context"
	"testing"

	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestHistorySyncCompletesOnlyMatchingOnDemandRequest(t *testing.T) {
	const chat = "123@s.whatsapp.net"
	const otherChat = "456@s.whatsapp.net"
	a := New()
	a.ctx = context.Background()
	waiter := make(chan struct{})
	a.historyRequests[chat] = waiter

	process := func(syncType waHistorySync.HistorySync_HistorySyncType, jid string) {
		a.processHistorySync(&events.HistorySync{Data: &waHistorySync.HistorySync{
			SyncType:      syncType.Enum(),
			Conversations: []*waHistorySync.Conversation{{ID: proto.String(jid)}},
		}})
	}
	process(waHistorySync.HistorySync_RECENT, chat)
	process(waHistorySync.HistorySync_ON_DEMAND, otherChat)
	select {
	case <-waiter:
		t.Fatal("unrelated history sync completed the request")
	default:
	}

	process(waHistorySync.HistorySync_ON_DEMAND, chat)
	select {
	case <-waiter:
	default:
		t.Fatal("matching on-demand result did not complete the request")
	}
	if _, ok := a.historyRequests[chat]; ok {
		t.Fatal("completed request is still registered")
	}
}
