package backend

import (
	"context"
	"errors"
	"image"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func mustMsg(t *testing.T, b *Backend, chat, id string) model.Message {
	t.Helper()
	m, err := b.st().Message(chat, id)
	if err != nil {
		t.Fatalf("Message(%s, %s): %v", chat, id, err)
	}
	return m
}

func mustChat(t *testing.T, b *Backend, chat string) model.Chat {
	t.Helper()
	c, err := b.st().Chat(chat)
	if err != nil {
		t.Fatalf("Chat(%s): %v", chat, err)
	}
	return c
}

func TestIncomingMessageStoredAndPublished(t *testing.T) {
	b, rec := newTestBackend(t)
	b.handleEvent(msgEvent(dm, dm, "m1", false, t0, text("hi *there*")))
	evs := ofType(drain(b), model.EventNewMessage)
	if len(evs) != 1 || evs[0].ChatID != dm || evs[0].Message.Text != "hi there" || len(evs[0].Message.Entities) != 1 {
		t.Fatalf("events %+v", evs)
	}
	if got := mustMsg(t, b, dm, "m1"); got.Text != "hi there" || got.Entities[0].Type != 1 {
		t.Fatalf("stored %+v", got)
	}
	c := mustChat(t, b, dm)
	if c.Unread != 1 || c.LastMessage != "hi there" || c.Kind != model.ChatDirect {
		t.Fatalf("chat %+v", c)
	}
	waitTasks(b)
	if rec.count() != 1 {
		t.Fatal("focused window without this chat open did not notify")
	}

	// Duplicate delivery is ignored: no event, no second unread.
	b.handleEvent(msgEvent(dm, dm, "m1", false, t0, text("hi *there*")))
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("duplicate published %+v", evs)
	}
	if c := mustChat(t, b, dm); c.Unread != 1 {
		t.Fatalf("duplicate counted: %d", c.Unread)
	}
}

func TestDuplicateMessageRestoresMissingMedia(t *testing.T) {
	b, _ := newTestBackend(t)
	m := model.Message{ChatID: dm, ID: "missing-media", Kind: model.KindImage, At: t0}
	if err := b.st().SaveMessage(m); err != nil {
		t.Fatal(err)
	}
	md := store.Media{Type: 1, DirectPath: "/media"}
	if _, saved := b.saveNewMsg(converted{msg: m, media: &md}, false); saved {
		t.Fatal("duplicate message saved again")
	}
	if got, err := b.st().Media(dm, m.ID); err != nil || got.DirectPath != md.DirectPath {
		t.Fatalf("missing media was not restored: %+v, %v", got, err)
	}
}

func TestUnreadRules(t *testing.T) {
	b, _ := newTestBackend(t)
	b.SetActiveChat(dm)
	b.handleEvent(msgEvent(dm, dm, "a", false, t0, text("open chat")))
	b.handleEvent(msgEvent(dm, "777@s.whatsapp.net", "b", true, t0.Add(time.Second), text("mine")))
	if c := mustChat(t, b, dm); c.Unread != 0 || !c.LastFromMe {
		t.Fatalf("open chat / own message counted: %+v", c)
	}
	b.SetActiveChat("")
	b.handleEvent(msgEvent(dm, dm, "c", false, t0.Add(2*time.Second), text("closed")))
	if c := mustChat(t, b, dm); c.Unread != 1 {
		t.Fatalf("unread = %d", c.Unread)
	}
	if err := b.MarkRead(context.Background(), dm, []string{"c"}); err != nil {
		t.Fatal(err)
	}
	if c := mustChat(t, b, dm); c.Unread != 0 {
		t.Fatalf("MarkRead left %d", c.Unread)
	}
}

func TestEditRevokeReactionPin(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(group, dm, "m1", false, t0, text("original")))
	drain(b)

	edit := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: mkey("m1"),
		EditedMessage: &waE2E.Message{Conversation: proto.String("_edited_")},
	}}
	b.handleEvent(msgEvent(group, dm, "e1", false, t0.Add(time.Second), edit))
	evs := drain(b)
	// I2: the chat list preview follows the edit (EventChatUpdate after it).
	if len(evs) != 2 || evs[0].Type != model.EventMessageUpdate || evs[0].Message == nil || evs[0].Message.Text != "edited" || !evs[0].Message.Edited ||
		evs[1].Type != model.EventChatUpdate || evs[1].Chat == nil || evs[1].Chat.LastMessage != "edited" {
		t.Fatalf("edit events %+v", evs)
	}
	// History re-delivery of the original must not undo the edit.
	b.handleEvent(msgEvent(group, dm, "m1", false, t0, text("original")))
	if m := mustMsg(t, b, group, "m1"); m.Text != "edited" || !m.Edited {
		t.Fatalf("edit undone: %+v", m)
	}
	drain(b)

	react := &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: mkey("m1"), Text: proto.String("👍")}}
	b.handleEvent(msgEvent(group, "111@lid", "r1", false, t0, react))
	evs = drain(b)
	if len(evs) != 1 || evs[0].Type != model.EventReaction || evs[0].Emoji != "👍" || evs[0].SenderID != "999@s.whatsapp.net" {
		t.Fatalf("reaction events %+v", evs)
	}
	rs, _ := b.Reactions(group, []string{"m1"})
	if len(rs["m1"]) != 1 || rs["m1"][0].SenderJID != "999@s.whatsapp.net" {
		t.Fatalf("stored reactions %+v", rs)
	}

	week := uint32(604800)
	pin := &waE2E.Message{
		PinInChatMessage:   &waE2E.PinInChatMessage{Key: mkey("m1"), Type: waE2E.PinInChatMessage_PIN_FOR_ALL.Enum()},
		MessageContextInfo: &waE2E.MessageContextInfo{MessageAddOnDurationInSecs: &week},
	}
	b.handleEvent(msgEvent(group, dm, "p1", false, time.Now(), pin))
	// M3: a pin also stores its "pinned a message" notice row (published first).
	if evs := drain(b); len(evs) != 2 || evs[0].Type != model.EventNewMessage || evs[0].Message.Kind != model.KindPinNotice ||
		evs[1].Type != model.EventPinsChanged || evs[1].ChatID != group {
		t.Fatalf("pin events %+v", evs)
	}
	if pins, _ := b.PinnedMessages(group); len(pins) != 1 || pins[0].MessageID != "m1" {
		t.Fatalf("pins %+v", pins)
	}
	// Drop the (newer) notice so the revoke below changes the chat preview.
	if err := b.DeleteForMe(context.Background(), group, []string{"p1"}); err != nil {
		t.Fatal(err)
	}
	drain(b)

	revoke := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: mkey("m1")}}
	b.handleEvent(msgEvent(group, dm, "d1", false, t0, revoke))
	if evs := drain(b); len(evs) != 2 || evs[0].Type != model.EventMessageDeleted || evs[0].MessageIDs[0] != "m1" ||
		evs[1].Type != model.EventChatUpdate || evs[1].Chat == nil || evs[1].Chat.LastKind != model.KindDeleted {
		t.Fatalf("revoke events %+v", evs)
	}
	if m := mustMsg(t, b, group, "m1"); !m.Deleted || m.Text != "" {
		t.Fatalf("not deleted: %+v", m)
	}
	if c := mustChat(t, b, group); c.Kind != model.ChatGroup {
		t.Fatalf("group kind %v", c.Kind)
	}
}

func TestSecretEncryptedEditFromOtherClient(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	seed(t, b, actDM, actOwn, "m1", t0, "original")
	g.decryptSecret = func(context.Context, *events.Message) (*waE2E.Message, error) { return text("fixed"), nil }
	enc := &waE2E.Message{SecretEncryptedMessage: &waE2E.SecretEncryptedMessage{
		SecretEncType: waE2E.SecretEncryptedMessage_MESSAGE_EDIT.Enum(), TargetMessageKey: mkey("m1"),
	}}
	b.handleEvent(msgEvent(actDM, actOwn, "e1", true, t0.Add(time.Second), enc))
	if m := mustMsg(t, b, actDM, "m1"); m.Text != "fixed" || !m.Edited {
		t.Fatalf("stored edit %+v", m)
	}
	if evs := drain(b); len(evs) != 2 || evs[0].Type != model.EventMessageUpdate || evs[0].Message.Text != "fixed" || evs[1].Type != model.EventChatUpdate {
		t.Fatalf("edit events %+v", evs)
	}
	g.decryptSecret = func(context.Context, *events.Message) (*waE2E.Message, error) {
		return nil, errors.New("missing secret")
	}
	b.handleEvent(msgEvent(actDM, actOwn, "e2", true, t0.Add(2*time.Second), enc))
	if m := mustMsg(t, b, actDM, "m1"); m.Text != "fixed" {
		t.Fatalf("failed decrypt changed message %+v", m)
	}
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("failed decrypt published %+v", evs)
	}
}

func TestOperationsOnUnstoredMessagesAreSkipped(t *testing.T) {
	b, _ := newTestBackend(t)
	for _, m := range []*waE2E.Message{
		{ReactionMessage: &waE2E.ReactionMessage{Key: mkey("nope"), Text: proto.String("x")}},
		{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: mkey("nope")}},
		{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: mkey("nope"),
			EditedMessage: text("x")}},
		{PinInChatMessage: &waE2E.PinInChatMessage{Key: mkey("nope"), Type: waE2E.PinInChatMessage_PIN_FOR_ALL.Enum()}},
		{PollUpdateMessage: &waE2E.PollUpdateMessage{PollCreationMessageKey: mkey("nope")}},
		{KeepInChatMessage: &waE2E.KeepInChatMessage{}},
	} {
		b.handleEvent(msgEvent(dm, dm, "op", false, t0, m))
	}
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("events for unstored targets: %+v", evs)
	}
	if ok, _ := b.st().HasMessage(dm, "op"); ok {
		t.Fatal("protocol message stored as a row")
	}
}

func TestAuxRowsAndThumbnails(t *testing.T) {
	b, _ := newTestBackend(t)
	img := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Caption: proto.String("pic"), Mimetype: proto.String("image/jpeg"), JPEGThumbnail: []byte{0xFF, 0xD8, 1},
		Width: proto.Uint32(10), Height: proto.Uint32(20),
	}}
	b.handleEvent(msgEvent(dm, dm, "i1", false, t0, img))
	poll := &waE2E.Message{PollCreationMessageV3: &waE2E.PollCreationMessage{Name: proto.String("Q?"),
		Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("a")}, {OptionName: proto.String("b")}}}}
	b.handleEvent(msgEvent(dm, dm, "p1", false, t0.Add(time.Second), poll))
	lp := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("https://go.dev"),
		MatchedText: proto.String("https://go.dev"), Title: proto.String("Go"), JPEGThumbnail: []byte{7, 7}}}
	b.handleEvent(msgEvent(dm, dm, "l1", false, t0.Add(2*time.Second), lp))

	p, err := b.ThumbnailPath(dm, "i1")
	if err != nil || p == "" {
		t.Fatalf("ThumbnailPath: %q %v", p, err)
	}
	if data, _ := os.ReadFile(p); string(data) != "\xFF\xD8\x01" {
		t.Fatalf("thumbnail content %q", data)
	}
	if q, _ := b.Poll(dm, "p1"); q.Name != "Q?" || len(q.Options) != 2 {
		t.Fatalf("poll %+v", q)
	}
	card, err := b.LinkPreview(dm, "l1")
	if err != nil || card.Title != "Go" || card.ThumbnailPath == "" {
		t.Fatalf("link preview %+v %v", card, err)
	}
	if p, err := b.LinkPreviewImagePath(context.Background(), dm, "l1"); err != nil || p != card.ThumbnailPath {
		t.Fatalf("LinkPreviewImagePath %q %v", p, err)
	}
	if _, err := b.LinkPreview(dm, "i1"); err == nil {
		t.Fatal("image has no link preview")
	}
	if name := b.SuggestedFileName(dm, "i1", "image/png"); name != "i1.png" {
		t.Fatalf("SuggestedFileName = %q", name)
	}
	if _, err := b.DownloadMedia(context.Background(), dm, "l1"); err == nil {
		t.Fatal("text message has no media")
	}
	if _, err := b.DownloadMedia(context.Background(), dm, "i1"); err == nil {
		t.Fatal("download without login succeeded")
	}
	if b.CachedImagePath("i1") != "" {
		t.Fatal("image not downloaded yet")
	}
	// Generated thumbnail from a cached image when none was embedded.
	sticker := &waE2E.Message{StickerMessage: &waE2E.StickerMessage{Mimetype: proto.String("image/png")}}
	b.handleEvent(msgEvent(dm, dm, "s1", false, t0.Add(3*time.Second), sticker))
	if p, err := b.ThumbnailPath(dm, "s1"); err != nil || p != "" {
		t.Fatalf("thumbnail before download: %q %v", p, err)
	}
	if _, err := b.st().SaveImage("s1", testPNG(t, 64, 32), "image/png", 64, 32); err != nil {
		t.Fatal(err)
	}
	if b.CachedImagePath("s1") == "" {
		t.Fatal("cached image path missing")
	}
	f, err := b.DownloadMedia(context.Background(), dm, "s1")
	if err != nil || f.Path != b.CachedImagePath("s1") || f.Mime != "image/png" {
		t.Fatalf("cached download %+v %v", f, err)
	}
	if p, err := b.ThumbnailPath(dm, "s1"); err != nil || p == "" {
		t.Fatalf("generated thumbnail: %q %v", p, err)
	}
	dest := t.TempDir() + "/out.png"
	if err := b.SaveImageTo(context.Background(), dm, "s1", dest); err != nil {
		t.Fatal(err)
	}
	if err := b.SaveImageTo(context.Background(), dm, "s1", " "); err == nil {
		t.Fatal("blank destination accepted")
	}
	if _, err := b.ThumbnailPath(dm, "missing"); err == nil {
		t.Fatal("thumbnail of a missing message")
	}
	// An undecodable cached image is remembered as "no thumbnail".
	vid := &waE2E.Message{StickerMessage: &waE2E.StickerMessage{Mimetype: proto.String("image/png")}}
	b.handleEvent(msgEvent(dm, dm, "s2", false, t0.Add(4*time.Second), vid))
	if _, err := b.st().SaveImage("s2", []byte("not an image"), "image/png", 1, 1); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if p, err := b.ThumbnailPath(dm, "s2"); err != nil || p != "" {
			t.Fatalf("broken image thumbnail: %q %v", p, err)
		}
	}
}

func TestNotifications(t *testing.T) {
	b, rec := newTestBackend(t)
	b.SetWindowFocused(false)
	b.handleEvent(msgEvent(dm, dm, "n1", false, t0, text("ping")))
	waitTasks(b)
	if rec.count() != 1 || rec.calls[0] != [2]string{"Five", "ping"} {
		t.Fatalf("notifications %+v", rec.calls)
	}
	// Muted, archived, own, poll and channel messages stay quiet.
	if err := b.st().UpsertChat(store.ChatPatch{JID: group, MutedUntil: &store.MuteForever}); err != nil {
		t.Fatal(err)
	}
	archived := true
	if err := b.st().UpsertChat(store.ChatPatch{JID: "556@s.whatsapp.net", Archived: &archived}); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(msgEvent(group, dm, "n2", false, t0, text("muted")))
	b.handleEvent(msgEvent("556@s.whatsapp.net", "556@s.whatsapp.net", "n3", false, t0, text("archived")))
	b.handleEvent(msgEvent(dm, "777@s.whatsapp.net", "n4", true, t0, text("mine")))
	b.handleEvent(msgEvent("1@newsletter", "1@newsletter", "n5", false, t0, text("channel")))
	b.handleEvent(msgEvent(dm, dm, "n6", false, t0, &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{Name: proto.String("q")}}))
	waitTasks(b)
	if rec.count() != 1 {
		t.Fatalf("unexpected notifications %+v", rec.calls)
	}
	// The default sink publishes EventNotify with chat and message IDs.
	b.notify = func(ev model.Event) { b.publish(ev) }
	drain(b)
	b.handleEvent(msgEvent(dm, dm, "n7", false, t0, text("x")))
	if evs := ofType(drain(b), model.EventNotify); len(evs) != 1 || evs[0].ChatID != dm ||
		evs[0].Notification == nil || evs[0].Notification.MessageID != "n7" || evs[0].Notification.ChatID != dm {
		t.Fatalf("notify events %+v", evs)
	}

	withSettings(t)
	if err := b.SetNotificationsEnabled(false); err != nil {
		t.Fatal(err)
	}
	if evs := ofType(drain(b), model.EventNotificationsToggled); len(evs) != 1 || evs[0].Enabled {
		t.Fatalf("toggle events %+v", evs)
	}
	if b.NotificationsEnabled() {
		t.Fatal("switch not persisted")
	}
	b.notify = rec.notify
	// With the switch off the message is still announced (the UI plays
	// the incoming sound and hides the banner, T8).
	b.handleEvent(msgEvent(dm, dm, "n8", false, t0, text("quiet")))
	waitTasks(b)
	if rec.count() != 2 {
		t.Fatalf("switch off: %d notifications, want 2 (sound only)", rec.count())
	}
	tray := &fakeTray{}
	b.tray = tray
	if !b.trayCommandHandler(trayCmdGetNotifState) {
		t.Fatal("state query rejected")
	}
	if !b.trayCommandHandler(trayCmdToggleNotifications) || !b.NotificationsEnabled() {
		t.Fatal("tray toggle failed")
	}
	if !b.trayCommandHandler(trayCmdGetNotifState) {
		t.Fatal("state query rejected")
	}
	if want := []string{trayNotifStateOff, trayNotifStateOn, trayNotifStateOn}; !reflect.DeepEqual(tray.sent, want) {
		t.Fatalf("tray got %q, want %q", tray.sent, want)
	}
	// Without a UI handler the window commands are accepted and dropped.
	for _, c := range []string{trayCmdShow, trayCmdHide, trayCmdQuit} {
		if !b.trayCommandHandler(c) {
			t.Errorf("%s rejected", c)
		}
	}
	var got []model.WindowCommand
	b.SetWindowHandler(func(c model.WindowCommand) { got = append(got, c) })
	for _, c := range []string{trayCmdShow, trayCmdHide, trayCmdQuit} {
		if !b.trayCommandHandler(c) {
			t.Errorf("%s rejected", c)
		}
	}
	if want := []model.WindowCommand{model.WindowShow, model.WindowHide, model.WindowQuit}; !reflect.DeepEqual(got, want) {
		t.Fatalf("window commands = %v, want %v", got, want)
	}
	b.SetWindowHandler(nil)
	b.trayCommandHandler(trayCmdShow)
	if len(got) != 3 {
		t.Fatal("removed handler still called")
	}
	if b.trayCommandHandler("bogus") {
		t.Error("unknown command accepted")
	}
}

// withSettings points app_settings.json at a temp dir for the test.
func withSettings(t *testing.T) {
	t.Helper()
	orig := misc.ConfigDir
	misc.ConfigDir = t.TempDir()
	settings.LoadSettings()
	t.Cleanup(func() {
		_ = settings.SetNotificationsEnabled(true)
		_ = settings.CloseSettings()
		misc.ConfigDir = orig
	})
}

func TestReceipts(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(dm, "777@s.whatsapp.net", "o1", true, t0, text("mine")))
	b.handleEvent(msgEvent(dm, dm, "i1", false, t0.Add(time.Second), text("theirs")))
	dropType(drain(b), model.EventReceipt)
	rcpt := func(typ types.ReceiptType, fromMe bool, chat string, ids ...string) *events.Receipt {
		return &events.Receipt{MessageSource: types.MessageSource{Chat: jid(chat), IsFromMe: fromMe}, MessageIDs: ids, Type: typ}
	}
	b.handleEvent(rcpt(types.ReceiptTypeRead, false, dm, "o1"))
	evs := dropType(drain(b), model.EventReceipt)
	if len(evs) != 1 || evs[0].Type != model.EventMessageStatus || evs[0].NewStatus != model.StatusRead || evs[0].MessageIDs[0] != "o1" {
		t.Fatalf("receipt events %+v", evs)
	}
	if m := mustMsg(t, b, dm, "o1"); m.Status != model.StatusRead {
		t.Fatalf("status %v", m.Status)
	}
	// Ignored: our own devices' delivery receipts, unknown types, empty ID
	// lists.
	b.handleEvent(rcpt(types.ReceiptTypeDelivered, true, dm, "o1"))
	b.handleEvent(rcpt(types.ReceiptTypeRetry, false, dm, "o1"))
	b.handleEvent(rcpt(types.ReceiptTypeDelivered, false, dm))
	if evs := dropType(drain(b), model.EventReceipt); len(evs) != 0 {
		t.Fatalf("ignored receipts published %+v", evs)
	}
	// Read on another device clears the unread count.
	if c := mustChat(t, b, dm); c.Unread != 1 {
		t.Fatalf("unread %d", c.Unread)
	}
	b.handleEvent(rcpt(types.ReceiptTypeReadSelf, true, dm, "i1"))
	evs = dropType(drain(b), model.EventReceipt)
	if len(evs) != 1 || evs[0].Type != model.EventChatUpdate || evs[0].Chat == nil || evs[0].Chat.Unread != 0 || evs[0].Chat.Name != "Five" {
		t.Fatalf("read-self events %+v", evs)
	}
	// I1: with read receipts on, the phone reading the chat sends a plain
	// "read" receipt from ourselves: it clears the count the same way.
	b.handleEvent(msgEvent(dm, dm, "i3", false, t0.Add(2*time.Second), text("again")))
	dropType(drain(b), model.EventReceipt)
	if c := mustChat(t, b, dm); c.Unread != 1 {
		t.Fatalf("unread before phone read %d", c.Unread)
	}
	b.handleEvent(rcpt(types.ReceiptTypeRead, true, dm, "i3"))
	evs = dropType(drain(b), model.EventReceipt)
	if len(evs) != 1 || evs[0].Type != model.EventChatUpdate || evs[0].Chat == nil || evs[0].Chat.Unread != 0 {
		t.Fatalf("phone read (receipts on) events %+v", evs)
	}
	if m := mustMsg(t, b, dm, "o1"); m.Status != model.StatusRead {
		t.Fatalf("own read receipt changed our status: %v", m.Status)
	}
	// Receipts for unknown messages, or that do not advance, publish nothing.
	b.handleEvent(rcpt(types.ReceiptTypeDelivered, false, dm, "zz"))
	b.handleEvent(rcpt(types.ReceiptTypeDelivered, false, dm, "o1")) // already read
	if evs := dropType(drain(b), model.EventReceipt); len(evs) != 0 {
		t.Fatalf("no-op receipts published %+v", evs)
	}
	// LID chats are canonicalised.
	b.handleEvent(msgEvent("999@s.whatsapp.net", "777@s.whatsapp.net", "o2", true, t0, text("to nine")))
	dropType(drain(b), model.EventReceipt)
	b.handleEvent(rcpt(types.ReceiptTypeDelivered, false, "111@lid", "o2", "zz"))
	if evs := dropType(drain(b), model.EventReceipt); len(evs) != 1 || evs[0].ChatID != "999@s.whatsapp.net" || !reflect.DeepEqual(evs[0].MessageIDs, []string{"o2"}) {
		t.Fatalf("LID receipt %+v", evs)
	}
}

func TestChatStateEvents(t *testing.T) {
	b, _ := newTestBackend(t)
	now := time.Now()
	b.handleEvent(&events.Mute{JID: jid("111@lid"), Timestamp: now,
		Action: &waSyncAction.MuteAction{Muted: proto.Bool(true), MuteEndTimestamp: proto.Int64(now.Add(time.Hour).UnixMilli())}})
	evs := drain(b)
	if len(evs) != 1 || evs[0].Type != model.EventChatMuted || evs[0].ChatID != "999@s.whatsapp.net" || !evs[0].Muted {
		t.Fatalf("mute events %+v", evs)
	}
	b.handleEvent(&events.Archive{JID: jid(dm), Timestamp: now, Action: &waSyncAction.ArchiveChatAction{Archived: proto.Bool(true)}})
	b.handleEvent(&events.Pin{JID: jid(group), Timestamp: now, Action: &waSyncAction.PinAction{Pinned: proto.Bool(true)}})
	evs = drain(b)
	if len(evs) != 2 || evs[0].Type != model.EventChatUpdate || !evs[0].Chat.Archived || !evs[1].Chat.Pinned {
		t.Fatalf("archive/pin events %+v", evs)
	}
	ctx := context.Background()
	if err := b.ToggleChatPin(ctx, group, false); err != nil {
		t.Fatal(err)
	}
	if err := b.ToggleChatArchive(ctx, dm, false); err != nil {
		t.Fatal(err)
	}
	if err := b.ToggleChatMute(ctx, "111@lid", false); err != nil {
		t.Fatal(err)
	}
	if c := mustChat(t, b, group); c.Pinned {
		t.Fatal("unpin not stored")
	}
	if c := mustChat(t, b, dm); c.Archived {
		t.Fatal("unarchive not stored")
	}
	if c := mustChat(t, b, "999@s.whatsapp.net"); c.Muted {
		t.Fatal("unmute not stored")
	}
	if c, err := b.Chat(ctx, dm); err != nil || c.Name != "Five" {
		t.Fatalf("Chat %+v %v", c, err)
	}
	if _, err := b.Chat(ctx, "nope@s.whatsapp.net"); err == nil {
		t.Fatal("missing chat found")
	}

	b.handleEvent(&events.ChatPresence{MessageSource: types.MessageSource{Chat: jid(group), Sender: jid("111:2@lid")},
		State: types.ChatPresenceComposing})
	b.handleEvent(&events.Disconnected{}) // no supervisor running: nothing to redial
	b.handleEvent(&events.LoggedOut{})    // the reset runs apart from the handler
	b.connWG.Wait()
	evs = drain(b)
	if len(evs) < 2 || evs[len(evs)-2].Type != model.EventTyping || !evs[len(evs)-2].Typing ||
		evs[len(evs)-2].SenderID != "999@s.whatsapp.net" || evs[len(evs)-1].Type != model.EventLoggedOut {
		t.Fatalf("presence/logout events %+v", evs)
	}
}

func TestMutedUntil(t *testing.T) {
	if !mutedUntil(false, 123).IsZero() {
		t.Error("unmuted must be zero")
	}
	if !mutedUntil(true, 0).Equal(store.MuteForever) || !mutedUntil(true, -1).Equal(store.MuteForever) {
		t.Error("forever")
	}
	if got := mutedUntil(true, 1_700_000_000_000); !got.Equal(time.UnixMilli(1_700_000_000_000)) {
		t.Errorf("ms: %v", got)
	}
	if got := mutedUntil(true, 1_700_000_000); !got.Equal(time.Unix(1_700_000_000, 0)) {
		t.Errorf("s: %v", got)
	}
}

func TestPictureEventRemovesAvatar(t *testing.T) {
	b, _ := newTestBackend(t)
	if _, err := b.st().SaveAvatar(dm, testPNG(t, 4, 4), "image/png"); err != nil {
		t.Fatal(err)
	}
	if p, err := b.AvatarPath(context.Background(), dm); err != nil || p == "" {
		t.Fatalf("cached avatar %q %v", p, err)
	}
	b.handleEvent(&events.Picture{JID: jid(dm), Remove: true})
	waitTasks(b)
	if evs := drain(b); len(evs) != 1 || evs[0].Type != model.EventPictureUpdate || evs[0].JID != dm {
		t.Fatalf("picture events %+v", evs)
	}
	// Not cached any more: "" now, a background fetch is attempted once
	// (offline it fails quietly).
	for range 2 {
		if p, err := b.AvatarPath(context.Background(), dm); err != nil || p != "" {
			t.Fatalf("removed avatar %q %v", p, err)
		}
	}
	waitTasks(b)
	b.refreshAvatar("", false)
	b.handleEvent(&events.Picture{JID: jid(dm)})
	waitTasks(b)
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("offline refresh published %+v", evs)
	}
}

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	return encodePNG(t, image.NewRGBA(image.Rect(0, 0, w, h)))
}

func TestAutoUnarchiveOnIncomingMessage(t *testing.T) {
	b, _ := newTestBackend(t)
	at := time.Unix(1700000000, 0)
	b.handleEvent(&events.Archive{JID: jid(dm), Timestamp: at, Action: &waSyncAction.ArchiveChatAction{Archived: proto.Bool(true)}})
	set := func(enabled bool) {
		b.handleEvent(&events.UnarchiveChatsSetting{Timestamp: at, Action: &waSyncAction.UnarchiveChatsSetting{UnarchiveChats: &enabled}})
	}
	set(true)
	b.handleEvent(msgEvent(dm, dm, "old", false, at.Add(-time.Second), text("delayed")))
	if !mustChat(t, b, dm).Archived {
		t.Fatal("delayed message undid archive")
	}
	set(false)
	b.handleEvent(msgEvent(dm, dm, "keep", false, at.Add(time.Second), text("keep")))
	if !mustChat(t, b, dm).Archived {
		t.Fatal("Keep chats archived ignored")
	}
	set(true)
	drain(b)
	b.handleEvent(msgEvent(dm, dm, "new", false, at.Add(2*time.Second), text("new")))
	if mustChat(t, b, dm).Archived {
		t.Fatal("new incoming message left chat archived with auto-unarchive enabled")
	}
	updates := ofType(drain(b), model.EventChatUpdate)
	if len(updates) != 1 || updates[0].Chat.Archived {
		t.Fatalf("chat updates: %+v", updates)
	}
}

func TestAutoUnarchivePairingSkipsHistoryAndOwnMessages(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(&events.Archive{JID: jid(dm), Timestamp: t0, Action: &waSyncAction.ArchiveChatAction{Archived: proto.Bool(true)}})
	sync := syncOf(waHistorySync.HistorySync_INITIAL_BOOTSTRAP,
		conversation(dm, webMsg("history", dm, false, t0.Unix()+1, text("history"))))
	sync.Data.GlobalSettings = &waHistorySync.GlobalSettings{AutoUnarchiveChats: proto.Bool(true)}
	b.handleEvent(sync)
	b.handleEvent(msgEvent(dm, dm, "own", true, t0.Add(2*time.Second), text("own")))
	if !mustChat(t, b, dm).Archived {
		t.Fatal("history or own message moved archived chat")
	}
	b.handleEvent(msgEvent(dm, dm, "incoming", false, t0.Add(3*time.Second), text("incoming")))
	if mustChat(t, b, dm).Archived {
		t.Fatal("pairing preference did not apply to incoming message")
	}
}
