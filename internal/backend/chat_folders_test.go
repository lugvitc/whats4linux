package backend

import (
	"context"
	"testing"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestChatFolderSync(t *testing.T) {
	b, client := newPairedFake(t)
	group := types.NewJID("12345", types.GroupServer)
	associate := func(full, on bool) {
		b.handleEvent(&events.LabelAssociationChat{LabelID: "8", JID: group, FromFullSync: full, Action: &waSyncAction.LabelAssociationAction{Labeled: proto.Bool(on)}})
	}
	edit := func(id, name string, full, deleted bool) {
		b.handleEvent(&events.LabelEdit{LabelID: id, FromFullSync: full, Action: &waSyncAction.LabelEditAction{Name: proto.String(name), Deleted: proto.Bool(deleted), Type: waSyncAction.LabelEditAction_CUSTOM.Enum()}})
	}
	loads := 0
	client.fetchAppState = func(_ context.Context, name appstate.WAPatchName) error {
		if name != appstate.WAPatchRegular {
			t.Fatalf("wrong collection %s", name)
		}
		loads++
		associate(true, true)
		edit("8", "Travel", true, false)
		edit("9", "Family", true, false)
		if len(b.ChatFolders().Custom) != 0 {
			t.Fatal("partially loaded snapshot visible")
		}
		b.handleEvent(&events.AppStateSyncComplete{Name: name})
		return nil
	}
	b.loadChatFolders()
	b.loadChatFolders()
	got := b.ChatFolders()
	if loads != 1 || len(got.Custom) != 2 || !got.Custom[0].Chats[group.String()] {
		t.Fatalf("loads=%d folders=%+v", loads, got)
	}
	b.handleEvent(&events.AppState{SyncActionValue: &waSyncAction.SyncActionValue{
		FavoritesAction: &waSyncAction.FavoritesAction{Favorites: []*waSyncAction.FavoritesAction_Favorite{{ID: proto.String(group.String())}}},
	}})
	if !b.ChatFolders().Favorites[group.String()] {
		t.Fatal("favourites missing")
	}
	associate(false, false)
	edit("8", "Trips", false, false)
	edit("9", "Family", false, true)
	after := b.ChatFolders()
	if len(after.Custom) != 1 || after.Custom[0].Name != "Trips" || len(after.Custom[0].Chats) != 0 || !got.Custom[0].Chats[group.String()] {
		t.Fatalf("live update or snapshot isolation: %+v", after)
	}
}
