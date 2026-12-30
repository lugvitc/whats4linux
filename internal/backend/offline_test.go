package backend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waAdv"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// newPairedOffline is a backend whose device looks paired (own JID 777,
// own LID 778) but which never connects: every network call fails fast
// with "not connected", exercising the paths up to the wire.
func newPairedOffline(t *testing.T) *Backend {
	t.Helper()
	b, _ := newTestBackend(t)
	id := types.JID{User: "777", Device: 3, Server: types.DefaultUserServer}
	b.client().DeviceStore().ID = &id
	b.client().DeviceStore().LID = types.JID{User: "778", Device: 3, Server: types.HiddenUserServer}
	b.client().DeviceStore().PushName = "Me"
	b.client().DeviceStore().Account = &waAdv.ADVSignedDeviceIdentity{Details: []byte{1}, AccountSignature: make([]byte, 64), AccountSignatureKey: make([]byte, 32), DeviceSignature: make([]byte, 64)}
	// Saving creates the per-device stores (contacts, LID map, secrets).
	if err := b.client().DeviceStore().Save(context.Background()); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPairedOfflineIdentity(t *testing.T) {
	b := newPairedOffline(t)
	ctx := context.Background()
	p, err := b.Self(ctx)
	if err != nil || p.JID != "777@s.whatsapp.net" || p.Name != "Me" {
		t.Fatalf("Self %+v %v", p, err)
	}
	if b.ownJID() != "777@s.whatsapp.net" {
		t.Fatalf("ownJID %q", b.ownJID())
	}
	c, err := b.Contact(ctx, "")
	if err != nil || c.JID != "777@s.whatsapp.net" || c.PushName != "Me" {
		t.Fatalf("self contact %+v %v", c, err)
	}
	if list, err := b.Contacts(ctx); err != nil || len(list) != 2 || list[0].PushName != "Five" || list[1].FullName != "Nine Nine" {
		t.Fatalf("Contacts %+v %v", list, err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.Contacts(cctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Contacts with a cancelled ctx: %v", err)
	}
	// After pairing the client's own stores are used (no test override).
	real := backendWithClient(b.client())
	if real.lidMap() == nil || real.contactStore() == nil {
		t.Fatal("stores of a saved device not used")
	}
	// whatsmeow creates them only when the device is saved after pairing:
	// before that they are nil and must not be cached at New.
	fresh, _ := newTestBackend(t)
	unsaved := backendWithClient(fresh.client())
	if unsaved.lidMap() != nil || unsaved.contactStore() != nil {
		t.Fatal("stores of an unsaved device must be nil")
	}
	fresh.client().DeviceStore().ID = b.client().DeviceStore().ID
	fresh.contacts = nil
	if _, err := fresh.Contacts(ctx); !errors.Is(err, ErrNotReady) {
		t.Fatalf("Contacts before the stores exist: %v", err)
	}
	fresh.client().DeviceStore().ID = nil
	if p, err := b.SelfAvatarPath(ctx); err != nil || p != "" {
		t.Fatalf("SelfAvatarPath %q %v", p, err)
	}
	waitTasks(b)
	for in, want := range map[string]string{
		"777:9@s.whatsapp.net": "777@s.whatsapp.net", // our PN on another device
		"778:1@lid":            "777@s.whatsapp.net", // our LID
		"999@s.whatsapp.net":   "",
		"111@lid":              "", // someone else's LID (maps to 999)
	} {
		if got := b.pollVoteSelfJID(jid(in)); got != want {
			t.Errorf("pollVoteSelfJID(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestPairedOfflineSendsFailCleanly(t *testing.T) {
	b := newPairedOffline(t)
	ctx := context.Background()
	b.handleEvent(msgEvent(dm, dm, "q1", false, t0, text("quoted")))
	b.handleEvent(msgEvent(dm, dm, "poll", false, t0, &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{
		Name: proto.String("Q"), Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("a")}}}}))
	drain(b)
	file := filepath.Join(t.TempDir(), "f.jpg")
	if err := os.WriteFile(file, testPNG(t, 2, 2), 0o600); err != nil {
		t.Fatal(err)
	}
	failing := []struct {
		name string
		out  Outgoing
	}{
		{"text", Outgoing{Text: "hi"}},
		{"reply with mention", Outgoing{Text: "hi @999", QuotedID: "q1", Mentions: []string{"999@s.whatsapp.net"}}},
		{"mention only", Outgoing{Text: "hi @999", Mentions: []string{"999@s.whatsapp.net"}}},
		{"poll", Outgoing{Kind: OutPoll, Text: "Q", PollOptions: []string{"a", " ", "b"}}},
		{"image", Outgoing{Kind: OutImage, Path: file, Text: "cap"}},
		{"video", Outgoing{Kind: OutVideo, Path: file}},
		{"audio", Outgoing{Kind: OutAudio, Path: file}},
		{"document", Outgoing{Kind: OutDocument, Path: file}},
		{"sticker", Outgoing{Kind: OutSticker, Path: file}},
	}
	for _, c := range failing {
		if _, err := b.Send(ctx, dm, c.out); err == nil {
			t.Errorf("%s: offline send succeeded", c.name)
		}
	}
	invalid := []struct {
		name string
		chat string
		out  Outgoing
	}{
		{"empty text", dm, Outgoing{Text: "  "}},
		{"too long", dm, Outgoing{Text: string(make([]byte, maxTextBytes+1))}},
		{"bad chat", "@@", Outgoing{Text: "x"}},
		{"missing quote", dm, Outgoing{Text: "x", QuotedID: "nope"}},
		{"poll without options", dm, Outgoing{Kind: OutPoll, Text: "Q", PollOptions: []string{"a"}}},
		{"poll without question", dm, Outgoing{Kind: OutPoll, PollOptions: []string{"a", "b"}}},
		{"missing file", dm, Outgoing{Kind: OutImage, Path: "/nonexistent"}},
		{"unknown kind", dm, Outgoing{Kind: 99, Text: "x"}},
	}
	for _, c := range invalid {
		if _, err := b.Send(ctx, c.chat, c.out); err == nil {
			t.Errorf("%s accepted", c.name)
		}
	}
	if _, err := b.SendText(ctx, dm, "hello"); err == nil {
		t.Error("SendText offline succeeded")
	}
	if err := b.SendReaction(ctx, dm, dm, "q1", "👍"); err == nil {
		t.Error("SendReaction offline succeeded")
	}
	if err := b.SendReaction(ctx, "@@", "", "q1", "👍"); err == nil {
		t.Error("SendReaction to a bad chat accepted")
	}
	if err := b.PinMessage(ctx, group, "q1", true); err == nil {
		t.Error("PinMessage offline succeeded")
	}
	if err := b.PinMessage(ctx, dm, "q1", false); err == nil {
		t.Error("unpin offline succeeded")
	}
	if err := b.PinMessage(ctx, "@@", "q1", false); err == nil {
		t.Error("pin in a bad chat accepted")
	}
	if _, err := b.SendContact(ctx, dm, "Bob", "+1 555"); err == nil {
		t.Error("SendContact offline succeeded")
	}
	if _, err := b.SendContact(ctx, dm, "", ""); err == nil {
		t.Error("empty contact accepted")
	}
	if _, err := b.SendContact(ctx, "@@", "A", "1"); err == nil {
		t.Error("contact to a bad chat accepted")
	}
	if err := b.SendPollVote(ctx, dm, "missing", []string{"a"}); err == nil {
		t.Error("vote on a missing poll accepted")
	}
	if err := b.SendPollVote(ctx, dm, "poll", []string{"a"}); !errors.Is(err, whatsmeow.ErrOriginalMessageSecretNotFound) {
		t.Errorf("vote without message secret: %v", err)
	}
	if err := b.SendChatPresence(ctx, dm, types.ChatPresenceComposing, ""); err == nil {
		t.Error("presence offline succeeded")
	}
	if err := b.SendChatPresence(ctx, "@@", types.ChatPresenceComposing, ""); err == nil {
		t.Error("presence to a bad chat accepted")
	}
	if err := b.MarkRead(ctx, dm, []string{"q1", "missing"}); err == nil {
		t.Error("read receipts offline succeeded")
	}
	if err := b.MarkRead(ctx, "@@", []string{"q1"}); err == nil {
		t.Error("MarkRead of a bad chat accepted")
	}
	if _, err := b.RefreshAvatar(ctx, dm); err == nil {
		t.Error("RefreshAvatar offline succeeded")
	}
	if _, err := b.RefreshAvatar(ctx, "@@"); err == nil {
		t.Error("RefreshAvatar of a bad JID accepted")
	}
	if err := b.requestHistory(ctx, dm, "missing", 10); err == nil {
		t.Error("history from a missing anchor accepted")
	}
	if err := b.requestHistory(ctx, dm, "q1", 10); err == nil {
		t.Error("history request offline succeeded")
	}
	if len(b.historyRequests) != 0 {
		t.Fatal("failed request left a waiter")
	}
	// App-state toggles keep the local change and schedule a resync.
	if err := b.ToggleChatArchive(ctx, dm, true); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	if c := mustChat(t, b, dm); !c.Archived {
		t.Fatal("archive not kept locally")
	}
	// Logout offline: the unlink fails (no socket) but the real session is
	// wiped and reopened empty. Logout now reports the unlink failure.
	if err := b.Logout(ctx); err == nil {
		t.Fatal("Logout offline should report the unlink failure")
	}
	if b.client().DeviceStore().ID != nil {
		t.Fatal("still paired after logout")
	}
	if chats, err := b.ListChats(ctx); err != nil || len(chats) != 0 {
		t.Fatalf("chats after logout %v %v", chats, err)
	}
	if b.vp() == nil || b.cur().container == nil {
		t.Fatal("real session not reopened with calls and session db")
	}
}

func TestPairedOfflineGroupsAndMedia(t *testing.T) {
	b := newPairedOffline(t)
	ctx := context.Background()
	if _, err := b.Groups(ctx); err == nil {
		t.Error("Groups offline succeeded")
	}
	if _, err := b.GroupInfo(ctx, group); err == nil {
		t.Error("GroupInfo offline succeeded")
	}
	if _, err := b.GroupInfo(ctx, dm); err == nil {
		t.Error("GroupInfo of a user accepted")
	}
	if _, err := b.Communities(ctx); err == nil {
		t.Error("Communities refresh offline succeeded")
	}
	b.storeGroup("p@g.us", "", types.EmptyJID, true, false)
	b.storeGroup("s@g.us", "Sub", jid("p@g.us"), false, false)
	if err := b.st().UpsertChat(store.ChatPatch{JID: group}); err != nil {
		t.Fatal(err)
	}
	k := model.ChatGroup
	if err := b.st().UpsertChat(store.ChatPatch{JID: group, Kind: &k}); err != nil {
		t.Fatal(err)
	}
	b.repairGroupNames() // offline: nothing repaired, nothing published
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("repair published %+v", evs)
	}
	d, err := b.CommunityDetails(ctx, "p@g.us")
	if err != nil || d.Name != "Community" || len(d.Groups) != 1 {
		t.Fatalf("offline details %+v %v", d, err)
	}

	// Media download paths stop at the network.
	img := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg"), DirectPath: proto.String("/x"), MediaKey: []byte{1}}}
	doc := &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String("a.pdf"), DirectPath: proto.String("/y"), MediaKey: []byte{1}}}
	lp := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("x"), Title: proto.String("T"),
		ThumbnailDirectPath: proto.String("/z"), MediaKey: []byte{2}}}
	noRef := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("y"), Title: proto.String("T")}}
	b.handleEvent(msgEvent(dm, dm, "img", false, t0, img))
	b.handleEvent(msgEvent(dm, dm, "doc", false, t0, doc))
	b.handleEvent(msgEvent(dm, dm, "lp", false, t0, lp))
	b.handleEvent(msgEvent(dm, dm, "nr", false, t0, noRef))
	for _, id := range []string{"img", "doc"} {
		if _, err := b.DownloadMedia(ctx, dm, id); err == nil {
			t.Errorf("DownloadMedia(%s) offline succeeded", id)
		}
	}
	if _, err := b.DownloadMedia(ctx, dm, "missing"); err == nil {
		t.Error("download of a missing message")
	}
	if err := b.SaveImageTo(ctx, dm, "doc", filepath.Join(t.TempDir(), "x")); err == nil {
		t.Error("SaveImageTo of a document")
	}
	if _, err := b.LinkPreviewImagePath(ctx, dm, "lp"); err == nil {
		t.Error("link preview poster offline succeeded")
	}
	if p, err := b.LinkPreviewImagePath(ctx, dm, "nr"); err != nil || p != "" {
		t.Errorf("preview without poster: %q %v", p, err)
	}
	if _, err := b.LinkPreviewImagePath(ctx, dm, "img"); err == nil {
		t.Error("preview of a message without one")
	}
	// A deleted message has no media any more.
	if err := b.st().MarkDeleted(dm, "img"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.DownloadMedia(ctx, dm, "img"); err == nil {
		t.Error("download of a deleted message")
	}
	// Non-image media saved to <cache>/media; images to the image cache.
	b.handleEvent(&events.Connected{})
	waitTasks(b)
	if evs := ofType(drain(b), model.EventChatListRefresh); len(evs) == 0 {
		t.Error("resync did not publish a refresh")
	}
}

func TestPollVoteForStoredPollFailsDecryptQuietly(t *testing.T) {
	b := newPairedOffline(t)
	poll := &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{Name: proto.String("Q"),
		Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("a")}}}}
	b.handleEvent(msgEvent(group, dm, "P1", false, t0, poll))
	drain(b)
	vote := &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{PollCreationMessageKey: mkey("P1"),
		Vote: &waE2E.PollEncValue{EncPayload: []byte{1}, EncIV: []byte{2}}}}
	b.handleEvent(msgEvent(group, "778@lid", "v1", false, t0.Add(time.Second), vote))
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("undecryptable vote published %+v", evs)
	}
	if votes, _ := b.st().PollVotes(group, "P1"); len(votes) != 0 {
		t.Fatalf("undecryptable vote stored %+v", votes)
	}
	nb := &Backend{}
	nb.handlePollVote(nil, converted{}) // no client: ignored
}
