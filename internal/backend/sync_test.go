package backend

import (
	"context"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestLIDChatMergedWhenPNArrives(t *testing.T) {
	b, _ := newTestBackend(t)
	unknown := newFakeLIDs() // mapping not known yet
	b.lids = unknown
	b.handleEvent(msgEvent("111@lid", "111@lid", "a", false, t0, text("from lid")))
	if _, err := b.st().Chat("111@lid"); err != nil {
		t.Fatalf("LID chat not stored under the LID: %v", err)
	}
	drain(b)
	// whatsmeow learns the mapping; the next message arrives on the PN chat.
	b.lids = newFakeLIDs("111", "999")
	b.handleEvent(msgEvent("999@s.whatsapp.net", "999@s.whatsapp.net", "b", false, t0.Add(time.Second), text("from pn")))
	evs := drain(b)
	if len(ofType(evs, model.EventChatListRefresh)) != 1 || len(ofType(evs, model.EventNewMessage)) != 1 {
		t.Fatalf("events %+v", evs)
	}
	if _, err := b.st().Chat("111@lid"); err == nil {
		t.Fatal("LID chat still present")
	}
	if c := mustChat(t, b, "999@s.whatsapp.net"); c.Unread != 2 || c.LastMessage != "from pn" {
		t.Fatalf("merged chat %+v", c)
	}
	if m := mustMsg(t, b, "999@s.whatsapp.net", "a"); m.SenderID != "999@s.whatsapp.net" {
		t.Fatalf("sender not rewritten: %+v", m)
	}
	// A failing merge is logged and keeps tracking the chat.
	if b.mergeLIDChat("222@lid", "1@s.whatsapp.net") {
		t.Fatal("untracked chat merged")
	}
	b.chatMu.Lock()
	b.lidChats[""] = true
	b.chatMu.Unlock()
	if b.mergeLIDChat("", "1@s.whatsapp.net") {
		t.Fatal("invalid merge reported success")
	}
}

func TestLIDPassOnConnected(t *testing.T) {
	b, _ := newTestBackend(t)
	b.lids = newFakeLIDs()
	b.handleEvent(msgEvent("111@lid", "111@lid", "a", false, t0, text("dm")))
	b.handleEvent(msgEvent(group, "111@lid", "g1", false, t0, text("group")))
	b.handleEvent(msgEvent(group, "333@lid", "g2", false, t0.Add(time.Second), text("unknown")))
	drain(b)
	b.lids = newFakeLIDs("111", "999")
	b.handleEvent(&events.Connected{})
	waitTasks(b)
	if _, err := b.st().Chat("111@lid"); err == nil {
		t.Fatal("LID chat not merged")
	}
	if m := mustMsg(t, b, group, "g1"); m.SenderID != "999@s.whatsapp.net" {
		t.Fatalf("group sender not rewritten: %+v", m)
	}
	if m := mustMsg(t, b, group, "g2"); m.SenderID != "333@lid" {
		t.Fatalf("unknown LID rewritten: %+v", m)
	}
	if len(ofType(drain(b), model.EventChatListRefresh)) == 0 {
		t.Fatal("no refresh after the LID pass")
	}
	// A second pass has nothing to do.
	b.runLIDPass()
	if evs := ofType(drain(b), model.EventChatListRefresh); len(evs) != 0 {
		t.Fatalf("idle pass published %+v", evs)
	}
}

func TestChatKindsAndGroups(t *testing.T) {
	b, _ := newTestBackend(t)
	b.storeGroup("parent@g.us", "Club", jid("x@g.us").ToNonAD(), true, false)
	b.storeGroup("parent@g.us", "", typesEmpty(), true, false) // empty name keeps "Club"
	b.storeGroup("ann@g.us", "Club", jid("parent@g.us"), false, true)
	b.storeGroup("sub@g.us", "Chess", jid("parent@g.us"), false, false)
	if c := mustChat(t, b, "parent@g.us"); c.Kind != model.ChatCommunity || !c.IsParent || c.Name != "Club" {
		t.Fatalf("parent %+v", c)
	}
	if c := mustChat(t, b, "sub@g.us"); c.ParentJID != "parent@g.us" || c.Kind != model.ChatGroup {
		t.Fatalf("sub %+v", c)
	}
	// Kinds from the first message of a session.
	b.handleEvent(msgEvent("1@newsletter", "1@newsletter", "n", false, t0, text("post")))
	b.handleEvent(msgEvent("status@broadcast", dm, "s", false, t0, text("status")))
	b.handleEvent(msgEvent("parent@g.us", dm, "p", false, t0, text("in parent")))
	if c := mustChat(t, b, "1@newsletter"); c.Kind != model.ChatNewsletter {
		t.Fatalf("newsletter kind %v", c.Kind)
	}
	if c := mustChat(t, b, "status@broadcast"); c.Kind != model.ChatBroadcast {
		t.Fatalf("broadcast kind %v", c.Kind)
	}
	if c := mustChat(t, b, "parent@g.us"); c.Kind != model.ChatCommunity {
		t.Fatalf("parent kind overwritten: %v", c.Kind)
	}

	ctx := context.Background()
	list, err := b.Communities(ctx)
	if err != nil || len(list) != 1 || list[0].GroupCount != 1 || list[0].Name != "Club" { // announcements not counted
		t.Fatalf("communities %+v %v", list, err)
	}
	d, err := b.CommunityDetails(ctx, "parent@g.us")
	if err != nil || d.Name != "Club" || d.Announcement == nil || d.Announcement.Name != "Announcements" ||
		len(d.Groups) != 1 || d.Groups[0].Name != "Chess" {
		t.Fatalf("details %+v %v", d, err)
	}
	if _, err := b.CommunityDetails(ctx, dm); err == nil {
		t.Fatal("non-group community accepted")
	}
	// ListChats hides channels, broadcasts and message-less chats.
	chats, err := b.ListChats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chats {
		if c.Kind == model.ChatNewsletter || c.Kind == model.ChatBroadcast || c.LastAt.IsZero() {
			t.Errorf("listed %+v", c)
		}
	}
	if len(chats) != 1 || chats[0].ID != "parent@g.us" || chats[0].LastSender != "Five" {
		t.Fatalf("chats %+v", chats)
	}
	channels, err := b.ListChannels(ctx)
	if err != nil || len(channels) != 1 || channels[0].Name != "Channel" { // unnamed: never the number
		t.Fatalf("channels %+v %v", channels, err)
	}
	// Offline Communities returns what is stored, even when empty.
	b2, _ := newTestBackend(t)
	if l, err := b2.Communities(ctx); err != nil || len(l) != 0 {
		t.Fatalf("empty communities %+v %v", l, err)
	}
}

func TestListChatsNames(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent("999@s.whatsapp.net", "999@s.whatsapp.net", "1", false, t0, text("a")))
	b.handleEvent(msgEvent("444@s.whatsapp.net", "444@s.whatsapp.net", "2", false, t0, text("b")))
	b.handleEvent(msgEvent(group, "444@s.whatsapp.net", "3", false, t0, text("c")))
	b.handleEvent(msgEvent("888@lid", "888@lid", "4", false, t0, text("d")))
	pinned := t0
	if err := b.st().UpsertChat(store.ChatPatch{JID: "e@s.whatsapp.net", PinnedAt: &pinned}); err != nil {
		t.Fatal(err)
	}
	chats, err := b.ListChats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]model.Chat{}
	for _, c := range chats {
		got[c.ID] = c
	}
	if got["999@s.whatsapp.net"].Name != "Nine Nine" || got["444@s.whatsapp.net"].Name != "+444" ||
		got[group].Name != "123-456" || got[group].LastSender != "+444" || got["888@lid"].Name != "888" {
		t.Fatalf("names %+v", got)
	}
	if _, ok := got["e@s.whatsapp.net"]; !ok {
		t.Fatal("pinned empty chat hidden")
	}
}

func TestLiveGroupSenderName(t *testing.T) {
	b, _ := newTestBackend(t)
	for _, tt := range []struct{ sender, want string }{
		{"999@s.whatsapp.net", "Nine Nine"},
		{"111@lid", "Nine Nine"},         // the same contact addressed by its LID
		{"888@s.whatsapp.net", "Pusher"}, // unsaved, keep the profile name
	} {
		b.handleEvent(msgEvent(group, tt.sender, tt.sender, false, t0, text("hi")))
		evs := ofType(drain(b), model.EventNewMessage)
		if len(evs) != 1 || evs[0].Message == nil || evs[0].Message.SenderName != tt.want {
			t.Fatalf("sender %s: want %q, events %+v", tt.sender, tt.want, evs)
		}
	}
}

func TestFetchMessagesFillsSenderNames(t *testing.T) {
	b, _ := newTestBackend(t)
	e := msgEvent(group, "999@s.whatsapp.net", "1", false, t0, text("a"))
	e.Info.PushName = ""
	b.handleEvent(e)
	b.handleEvent(msgEvent(group, "777@s.whatsapp.net", "2", true, t0.Add(time.Second), text("b")))
	msgs, err := b.FetchMessages(context.Background(), group, 50, nil)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("fetch %+v %v", msgs, err)
	}
	if msgs[0].SenderName != "Nine Nine" || msgs[1].SenderName != "" {
		t.Fatalf("sender names %q %q", msgs[0].SenderName, msgs[1].SenderName)
	}
	// Paging past the local start without a connection returns what is stored.
	cur := model.CursorOf(msgs[0])
	older, err := b.FetchMessages(context.Background(), group, 50, &cur)
	if err != nil || len(older) != 0 {
		t.Fatalf("older %+v %v", older, err)
	}
}

func webMsg(id, remote string, fromMe bool, ts int64, m *waE2E.Message) *waHistorySync.HistorySyncMsg {
	return &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
		Key:              &waCommon.MessageKey{ID: proto.String(id), RemoteJID: proto.String(remote), FromMe: proto.Bool(fromMe)},
		Message:          m,
		MessageTimestamp: proto.Uint64(uint64(ts)),
		Status:           waWeb.WebMessageInfo_READ.Enum(),
	}}
}

func TestHistorySyncStoresOnlyNewMessages(t *testing.T) {
	b, _ := newTestBackend(t)
	// Live: m1 arrives and is edited.
	b.handleEvent(msgEvent(dm, dm, "m1", false, t0, text("v1")))
	if err := b.st().EditMessage(dm, "m1", "v2", nil); err != nil {
		t.Fatal(err)
	}
	drain(b)
	edit := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key: mkey("m0"), EditedMessage: text("old *edited*")}}
	hs := &events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT.Enum(),
		Progress: proto.Uint32(40),
		Conversations: []*waHistorySync.Conversation{
			{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{
				webMsg("m1", dm, false, t0.Unix(), text("v1")),       // stored: untouched
				webMsg("m0", dm, false, t0.Unix()-60, text("older")), // new
				webMsg("e0", dm, false, t0.Unix()-30, edit),          // edit of m0
				{Message: nil},
				webMsg("x", dm, false, t0.Unix(), nil),
			}},
			{ID: proto.String(group), Name: proto.String("History Group")},
			{ID: proto.String("@@")},
		},
	}}
	b.handleEvent(hs)
	evs := drain(b)
	if p := ofType(evs, model.EventHistorySync); len(p) != 1 || p[0].Progress != 40 {
		t.Fatalf("progress %+v", evs)
	}
	if len(ofType(evs, model.EventChatListRefresh)) != 1 || len(ofType(evs, model.EventNewMessage)) != 0 {
		t.Fatalf("history events %+v", evs)
	}
	if m := mustMsg(t, b, dm, "m1"); m.Text != "v2" || !m.Edited {
		t.Fatalf("history undid an edit: %+v", m)
	}
	if m := mustMsg(t, b, dm, "m0"); m.Text != "old edited" || !m.Edited {
		t.Fatalf("history message / edit: %+v", m)
	}
	if c := mustChat(t, b, group); c.Name != "History Group" || c.Kind != model.ChatGroup {
		t.Fatalf("group from history %+v", c)
	}
	if c := mustChat(t, b, dm); c.Unread != 1 {
		t.Fatalf("history counted unread: %d", c.Unread)
	}
}

func TestHistorySyncCompletesOnlyMatchingOnDemandRequest(t *testing.T) {
	b, _ := newTestBackend(t)
	const other = "456@s.whatsapp.net"
	waiter := make(chan struct{})
	b.historyRequests["999@s.whatsapp.net"] = waiter
	process := func(st waHistorySync.HistorySync_HistorySyncType, id string) {
		b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
			SyncType: st.Enum(), Conversations: []*waHistorySync.Conversation{{ID: proto.String(id)}},
		}})
	}
	process(waHistorySync.HistorySync_RECENT, "999@s.whatsapp.net")
	process(waHistorySync.HistorySync_ON_DEMAND, other)
	select {
	case <-waiter:
		t.Fatal("unrelated history sync completed the request")
	default:
	}
	// The response may name the chat by its LID: it is canonicalised.
	process(waHistorySync.HistorySync_ON_DEMAND, "111@lid")
	select {
	case <-waiter:
	default:
		t.Fatal("matching on-demand result did not complete the request")
	}
	if _, ok := b.historyRequests["999@s.whatsapp.net"]; ok {
		t.Fatal("completed request still registered")
	}
}

func typesEmpty() types.JID { return types.EmptyJID }
