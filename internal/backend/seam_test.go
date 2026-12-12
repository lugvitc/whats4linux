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
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

// breakStore closes the data store so every later store call fails.
func breakStore(t *testing.T, b *Backend) {
	t.Helper()
	if err := b.st().Close(); err != nil {
		t.Fatal(err)
	}
}

// markClosing makes isClosing report true without running Close.
func markClosing(b *Backend) {
	b.taskMu.Lock()
	b.closing = true
	b.taskMu.Unlock()
}

func TestNewBackendWithClientRegistersAndRemovesHandler(t *testing.T) {
	fk := newFakeWA()
	dir := t.TempDir()
	b, err := newBackendWithClient(Options{ConfigDir: filepath.Join(dir, "c"), CacheDir: filepath.Join(dir, "k")}, fk)
	if err != nil {
		t.Fatal(err)
	}
	if fk.handlerCount() != 1 || b.vp() != nil || b.cur().container != nil {
		t.Fatalf("handlers %d voip %v container %v", fk.handlerCount(), b.vp(), b.cur().container)
	}
	// Events reach the backend through the registered handler.
	fk.emit(msgEvent(dm, dm, "h1", false, t0, text("via handler")))
	if _, err := b.st().Message(dm, "h1"); err != nil {
		t.Fatalf("handler not registered: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if fk.handlerCount() != 0 || fk.count("Disconnect") == 0 {
		t.Fatalf("Close left handlers %d, disconnects %d", fk.handlerCount(), fk.count("Disconnect"))
	}
}

func TestNewBackendWithClientErrors(t *testing.T) {
	if _, err := newBackendWithClient(Options{}, newFakeWA()); err == nil {
		t.Fatal("empty options accepted")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newBackendWithClient(Options{ConfigDir: filepath.Join(file, "c"), CacheDir: filepath.Join(dir, "k")}, newFakeWA()); err == nil {
		t.Fatal("config dir under a file accepted")
	}
	// data.db that is not a database: the store fails to open.
	cfg := filepath.Join(dir, "cfg")
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, dataDBName), []byte("this is not a sqlite database at all, definitely not"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newBackendWithClient(Options{ConfigDir: cfg, CacheDir: filepath.Join(dir, "k2")}, newFakeWA()); err == nil {
		t.Fatal("garbage data.db accepted")
	}
}

func TestChatCachesPrimedOnOpen(t *testing.T) {
	dir := t.TempDir()
	opts := Options{ConfigDir: filepath.Join(dir, "c"), CacheDir: filepath.Join(dir, "k"), Log: waLog.Noop}
	b, err := newBackendWithClient(opts, newFakeWA())
	if err != nil {
		t.Fatal(err)
	}
	b.handleEvent(msgEvent("222@lid", "222@lid", "l1", false, t0, text("lid chat")))
	b.storeGroup("p@g.us", "Parent", types.EmptyJID, true, false)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	b2, err := newBackendWithClient(opts, newFakeWA())
	if err != nil {
		t.Fatal(err)
	}
	defer b2.Close()
	if !b2.lidChats["222@lid"] || !b2.parents["p@g.us"] {
		t.Fatalf("caches not primed: lid %v parents %v", b2.lidChats, b2.parents)
	}
	breakStore(t, b2)
	b2.loadChatCaches() // logged, nothing primed
}

func TestNewBareDefaultsLogger(t *testing.T) {
	b := newBare(paths{}, nil)
	defer b.cancel()
	if b.log == nil {
		t.Fatal("nil logger kept")
	}
	if err := b.Login(context.Background()); !errors.Is(err, ErrNotReady) {
		t.Fatalf("Login without a client: %v", err)
	}
}

func TestLoginWithFakeClient(t *testing.T) {
	// Paired: logged_in at once, then the supervisor dials in the background.
	b, fk := newPairedFake(t)
	fk.setConnected(false)
	if err := b.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return fk.count("ConnectContext") == 1 })
	if evs := ofType(drain(b), model.EventStatus); len(evs) < 2 || evs[0].Status != model.LoginLoggedIn || evs[1].Status != model.LoginConnecting {
		t.Fatalf("paired login events %+v", evs)
	}
	// Closing: ErrClosed, nothing announced.
	markClosing(b)
	if err := b.Login(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("Login while closing: %v", err)
	}
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("announced after close: %+v", evs)
	}

	// Unpaired: the QR flow cannot start its consumer once closing.
	fq := newFakeWA()
	bq, _ := newFakeBackend(t, fq)
	fq.connect = func(context.Context) error { markClosing(bq); return nil }
	if err := bq.Login(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("QR login closed mid-connect: %v", err)
	}
	bq.lifecycleMu.Lock()
	running := bq.qrRunning
	bq.lifecycleMu.Unlock()
	if running {
		t.Fatal("QR flow left marked running")
	}
	if evs := drain(bq); len(evs) != 0 {
		t.Fatalf("closing QR login announced %+v", evs)
	}
}

func TestLogout(t *testing.T) {
	b, fk := newPairedFake(t)
	b.newSession = func() (*session, error) { return b.openTestSession(newFakeWA()) }
	if err := b.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fk.count("Logout") != 1 {
		t.Fatal("device not unlinked")
	}
	if evs := ofType(drain(b), model.EventLoggedOut); len(evs) != 1 || evs[0].Status != model.LoginLoggedOut {
		t.Fatalf("logout events %+v", evs)
	}
	// Logged out now: a second Logout has nothing to do.
	if err := b.Logout(context.Background()); !errors.Is(err, ErrNotReady) {
		t.Fatalf("second logout: %v", err)
	}
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := b.Logout(cctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("logout with a cancelled ctx: %v", err)
	}
	nb, _ := newFakeBackend(t, newFakeWA())
	if err := nb.Logout(context.Background()); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired logout: %v", err)
	}
}

// onDemand builds the on-demand history sync event the phone answers with.
func onDemand(chat string, msgs ...*waHistorySync.HistorySyncMsg) *events.HistorySync {
	return &events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType:      waHistorySync.HistorySync_ON_DEMAND.Enum(),
		Conversations: []*waHistorySync.Conversation{{ID: proto.String(chat), Messages: msgs}},
	}}
}

func TestFetchMessagesOnDemandHistory(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	b.handleEvent(msgEvent(dm, dm, "m2", false, t0, text("two")))
	b.handleEvent(msgEvent(dm, dm, "m3", false, t0.Add(time.Second), text("three")))
	drain(b)
	m3 := mustMsg(t, b, dm, "m3")
	var reqs []*waE2E.Message
	fk.sendPeer = func(_ context.Context, msg *waE2E.Message) (whatsmeow.SendResponse, error) {
		reqs = append(reqs, msg)
		// The phone answers before the request returns.
		fk.emit(onDemand(dm, webMsg("m1", dm, false, t0.Unix()-60, text("one"))))
		return whatsmeow.SendResponse{}, nil
	}
	cur := model.CursorOf(m3)
	got, err := b.FetchMessages(ctx, dm, 10, &cur)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "m1" || got[1].ID != "m2" || got[0].SenderName != "Five" {
		t.Fatalf("page %+v", got)
	}
	if len(reqs) != 1 {
		t.Fatalf("requests %d", len(reqs))
	}
	// The anchor is the oldest local message of the page (m2).
	req := reqs[0].GetProtocolMessage().GetPeerDataOperationRequestMessage().GetHistorySyncOnDemandRequest()
	if req.GetOldestMsgID() != "m2" || req.GetOnDemandMsgCount() != 9 {
		t.Fatalf("request %+v", req)
	}
	// Nothing local before the cursor: the cursor itself anchors.
	m1 := mustMsg(t, b, dm, "m1")
	cur = model.CursorOf(m1)
	fk.sendPeer = func(_ context.Context, msg *waE2E.Message) (whatsmeow.SendResponse, error) {
		reqs = append(reqs, msg)
		fk.emit(onDemand(dm))
		return whatsmeow.SendResponse{}, nil
	}
	if got, err := b.FetchMessages(ctx, dm, 10, &cur); err != nil || len(got) != 0 {
		t.Fatalf("empty older page %+v %v", got, err)
	}
	if id := reqs[1].GetProtocolMessage().GetPeerDataOperationRequestMessage().GetHistorySyncOnDemandRequest().GetOldestMsgID(); id != "m1" {
		t.Fatalf("anchor %q", id)
	}
	// A full local page, no cursor or no connection: no request.
	cur = model.CursorOf(m3)
	if _, err := b.FetchMessages(ctx, dm, 1, &cur); err != nil {
		t.Fatal(err)
	}
	if _, err := b.FetchMessages(ctx, dm, 10, nil); err != nil {
		t.Fatal(err)
	}
	fk.setConnected(false)
	if _, err := b.FetchMessages(ctx, dm, 10, &cur); err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 2 {
		t.Fatalf("unexpected requests: %d", len(reqs))
	}
}

func TestFetchMessagesHistoryFailures(t *testing.T) {
	b, fk := newPairedFake(t)
	b.handleEvent(msgEvent(dm, dm, "m1", false, t0, text("one")))
	b.handleEvent(msgEvent(dm, dm, "m2", false, t0.Add(time.Second), text("two")))
	drain(b)
	cur := model.CursorOf(mustMsg(t, b, dm, "m2"))

	// A request that fails to send: logged, the local page is returned.
	fk.sendPeer = func(context.Context, *waE2E.Message) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{}, errors.New("socket closed")
	}
	if got, err := b.FetchMessages(context.Background(), dm, 10, &cur); err != nil || len(got) != 1 {
		t.Fatalf("send failure: %+v %v", got, err)
	}
	if len(b.historyRequests) != 0 {
		t.Fatal("failed request left a waiter")
	}

	// No answer: the bounded wait ends without an error.
	old := historyTimeout
	historyTimeout = 20 * time.Millisecond
	t.Cleanup(func() { historyTimeout = old })
	fk.sendPeer = nil
	start := time.Now()
	if got, err := b.FetchMessages(context.Background(), dm, 10, &cur); err != nil || len(got) != 1 {
		t.Fatalf("timeout: %+v %v", got, err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("timeout not honoured")
	}

	// The caller gives up: its context error is returned.
	ctx, cancel := context.WithCancel(context.Background())
	fk.sendPeer = func(context.Context, *waE2E.Message) (whatsmeow.SendResponse, error) {
		cancel()
		return whatsmeow.SendResponse{}, context.Canceled
	}
	if _, err := b.FetchMessages(ctx, dm, 10, &cur); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled fetch: %v", err)
	}
	if _, err := b.FetchMessages(ctx, dm, 10, &cur); !errors.Is(err, context.Canceled) {
		t.Fatalf("fetch with a done context: %v", err)
	}

	// A second request for the same chat waits for the first one's answer.
	historyTimeout = time.Minute
	release := make(chan struct{})
	sent := make(chan struct{})
	fk.sendPeer = func(context.Context, *waE2E.Message) (whatsmeow.SendResponse, error) {
		close(sent)
		<-release
		return whatsmeow.SendResponse{}, nil
	}
	first := make(chan error, 1)
	go func() { first <- b.requestHistory(context.Background(), dm, "m1", 5) }()
	<-sent
	second := make(chan error, 1)
	go func() { second <- b.requestHistory(context.Background(), dm, "m1", 5) }()
	for {
		b.historyMu.Lock()
		_, pending := b.historyRequests[dm]
		b.historyMu.Unlock()
		if pending {
			break
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(10 * time.Millisecond) // the second caller is waiting now
	fk.emit(onDemand(dm))
	close(release)
	for _, ch := range []chan error{first, second} {
		if err := <-ch; err != nil {
			t.Fatalf("shared request: %v", err)
		}
	}
	if fk.count("SendPeerMessage") != 4 {
		t.Fatalf("second caller sent its own request: %d", fk.count("SendPeerMessage"))
	}

	// Close while waiting: ErrClosed.
	fk.sendPeer = func(context.Context, *waE2E.Message) (whatsmeow.SendResponse, error) {
		b.cancel()
		return whatsmeow.SendResponse{}, nil
	}
	if _, err := b.FetchMessages(context.Background(), dm, 10, &cur); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed during the wait: %v", err)
	}
}

func TestRequestHistoryClosedDuringTimeout(t *testing.T) {
	b, fk := newPairedFake(t)
	b.handleEvent(msgEvent(dm, dm, "m1", false, t0, text("one")))
	// The backend context ends together with the request context.
	ctx, cancel := context.WithCancel(context.Background())
	fk.sendPeer = func(context.Context, *waE2E.Message) (whatsmeow.SendResponse, error) {
		b.cancel()
		cancel()
		return whatsmeow.SendResponse{}, nil
	}
	if err := b.requestHistory(ctx, dm, "m1", 5); !errors.Is(err, ErrClosed) {
		t.Fatalf("got %v", err)
	}
}

func TestFetchMessagesStoreErrors(t *testing.T) {
	b, fk := newPairedFake(t)
	b.handleEvent(msgEvent(dm, dm, "m1", false, t0, text("one")))
	b.handleEvent(msgEvent(dm, dm, "m2", false, t0.Add(time.Second), text("two")))
	cur := model.CursorOf(mustMsg(t, b, dm, "m2"))
	// The re-read after a successful request fails.
	fk.sendPeer = func(context.Context, *waE2E.Message) (whatsmeow.SendResponse, error) {
		fk.emit(onDemand(dm))
		breakStore(t, b)
		return whatsmeow.SendResponse{}, nil
	}
	if _, err := b.FetchMessages(context.Background(), dm, 10, &cur); err == nil {
		t.Fatal("re-read error swallowed")
	}
	if _, err := b.FetchMessages(context.Background(), dm, 10, nil); err == nil {
		t.Fatal("store error swallowed")
	}
}

func TestSendMediaUploads(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	img := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(img, testPNG(t, 4, 3), 0o600); err != nil {
		t.Fatal(err)
	}
	var sent []*waE2E.Message
	fk.send = func(_ context.Context, _ types.JID, m *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		sent = append(sent, m)
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: t0}, nil
	}
	var kinds []whatsmeow.MediaType
	fk.upload = func(_ context.Context, data []byte, mt whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
		kinds = append(kinds, mt)
		return whatsmeow.UploadResponse{URL: "https://mmg.example/u", DirectPath: "/u", MediaKey: []byte{9},
			FileEncSHA256: []byte{8}, FileSHA256: []byte{7}, FileLength: uint64(len(data))}, nil
	}
	cases := []Outgoing{
		{Kind: OutImage, Path: img, Text: "cap", Mime: "image/png"},
		{Kind: OutVideo, Path: img, Text: "vid"},
		{Kind: OutAudio, Path: img},
		{Kind: OutDocument, Path: img, Text: "doc"},
		{Kind: OutDocument, Path: img, FileName: "  report.pdf "},
		{Kind: OutSticker, Path: img, QuotedID: ""},
	}
	var msgs []model.Message
	for _, out := range cases {
		m, err := b.Send(ctx, dm, out)
		if err != nil {
			t.Fatalf("%d: %v", out.Kind, err)
		}
		if m.Status != model.StatusSent {
			t.Fatalf("%d: status %v", out.Kind, m.Status)
		}
		msgs = append(msgs, m)
	}
	want := []whatsmeow.MediaType{whatsmeow.MediaImage, whatsmeow.MediaVideo, whatsmeow.MediaAudio,
		whatsmeow.MediaDocument, whatsmeow.MediaDocument, whatsmeow.MediaImage}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("upload %d type %v, want %v", i, kinds[i], want[i])
		}
	}
	if im := sent[0].GetImageMessage(); im.GetCaption() != "cap" || im.GetMimetype() != "image/png" || im.GetURL() != "https://mmg.example/u" ||
		im.GetDirectPath() != "/u" || im.GetFileLength() == 0 {
		t.Fatalf("image %+v", im)
	}
	if sent[1].GetVideoMessage().GetMimetype() != "video/mp4" || sent[2].GetAudioMessage().GetMimetype() != "audio/ogg; codecs=opus" {
		t.Fatal("default mimes not applied")
	}
	if sent[3].GetDocumentMessage().GetFileName() != "photo.png" || sent[4].GetDocumentMessage().GetFileName() != "report.pdf" {
		t.Fatalf("document names %q %q", sent[3].GetDocumentMessage().GetFileName(), sent[4].GetDocumentMessage().GetFileName())
	}
	if sent[5].GetStickerMessage().GetMimetype() != "image/webp" {
		t.Fatal("sticker mime")
	}
	// The sent image is cached for the UI.
	if p := b.CachedImagePath(msgs[0].ID); p == "" {
		t.Fatal("sent image not cached")
	}
	// Upload failure: nothing stored or sent.
	fk.upload = func(context.Context, []byte, whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
		return whatsmeow.UploadResponse{}, errors.New("media conn")
	}
	n := len(sent)
	if _, err := b.Send(ctx, dm, Outgoing{Kind: OutImage, Path: img}); err == nil {
		t.Fatal("upload error swallowed")
	}
	if len(sent) != n {
		t.Fatal("sent after a failed upload")
	}
}

func TestSendPathsWithFakeClient(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	b.handleEvent(msgEvent(group, dm, "g1", false, t0, text("in group")))
	drain(b)
	var to []types.JID
	var msgs []*waE2E.Message
	fk.send = func(_ context.Context, chat types.JID, m *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		to, msgs = append(to, chat), append(msgs, m)
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: time.Now()}, nil
	}
	poll, err := b.Send(ctx, group, Outgoing{Kind: OutPoll, Text: " Lunch? ", PollOptions: []string{"pizza", " ", "sushi"}, SelectableCount: 1})
	if err != nil || poll.Kind != model.KindPoll {
		t.Fatalf("poll %+v %v", poll, err)
	}
	if pc := msgs[0].GetPollCreationMessageV3(); pc == nil && msgs[0].GetPollCreationMessage() == nil {
		t.Fatalf("not a poll creation: %+v", msgs[0])
	}
	reply, err := b.Send(ctx, group, Outgoing{Text: "re", QuotedID: "g1"})
	if err != nil {
		t.Fatal(err)
	}
	ci := msgs[1].GetExtendedTextMessage().GetContextInfo()
	if ci.GetStanzaID() != "g1" || ci.GetParticipant() != dm || ci.GetQuotedMessage().GetConversation() != "in group" || reply.Status != model.StatusSent {
		t.Fatalf("reply context %+v", ci)
	}
	// Reaction to someone else's message names them; "" names ourselves.
	if err := b.SendReaction(ctx, group, dm, "g1", "❤"); err != nil {
		t.Fatal(err)
	}
	if k := msgs[2].GetReactionMessage().GetKey(); k.GetID() != "g1" || k.GetParticipant() != dm {
		t.Fatalf("reaction key %+v", k)
	}
	if err := b.SendReaction(ctx, group, "", reply.ID, "👍"); err != nil {
		t.Fatal(err)
	}
	if k := msgs[3].GetReactionMessage().GetKey(); !k.GetFromMe() {
		t.Fatalf("own reaction key %+v", k)
	}
	rs, err := b.Reactions(group, []string{"g1"})
	if err != nil || len(rs["g1"]) != 1 || rs["g1"][0].Emoji != "❤" {
		t.Fatalf("stored reactions %+v %v", rs, err)
	}
	// Group pin of someone else's message names the participant.
	if err := b.SetMessagePinned(ctx, group, dm, "g1", false, true); err != nil {
		t.Fatal(err)
	}
	if k := msgs[4].GetPinInChatMessage().GetKey(); k.GetParticipant() != dm || msgs[4].GetPinInChatMessage().GetType() != waE2E.PinInChatMessage_PIN_FOR_ALL {
		t.Fatalf("pin %+v", msgs[4].GetPinInChatMessage())
	}
	if pins, err := b.PinnedMessages(group); err != nil || len(pins) != 1 {
		t.Fatalf("pins %+v %v", pins, err)
	}
	if evs := ofType(drain(b), model.EventPinsChanged); len(evs) != 1 {
		t.Fatalf("pin events %+v", evs)
	}
	// Send errors of reactions and pins are returned.
	fk.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{}, errors.New("down")
	}
	if err := b.SetMessagePinned(ctx, group, dm, "g1", false, false); err == nil {
		t.Fatal("pin send error swallowed")
	}
	// Storing the outcome may fail after a successful send: logged only.
	fk.send = nil
	breakStore(t, b)
	if err := b.SendReaction(ctx, group, dm, "g1", "x"); err != nil {
		t.Fatalf("reaction store failure surfaced: %v", err)
	}
	if err := b.SetMessagePinned(ctx, group, dm, "g1", false, true); err != nil {
		t.Fatalf("pin store failure surfaced: %v", err)
	}
	if _, err := b.Send(ctx, dm, Outgoing{Text: "x"}); err != nil {
		t.Fatalf("send with a broken store: %v", err)
	}
}

func TestSendImageCacheFailureIsLogged(t *testing.T) {
	b, _ := newPairedFake(t)
	img := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(img, testPNG(t, 4, 3), 0o600); err != nil {
		t.Fatal(err)
	}
	// The image cache directory is replaced by a file: caching fails.
	imgDir := filepath.Join(b.paths.cache, "images")
	if err := os.RemoveAll(imgDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := b.Send(context.Background(), dm, Outgoing{Kind: OutImage, Path: img})
	if err != nil || m.Status != model.StatusSent {
		t.Fatalf("send %+v %v", m, err)
	}
	if b.CachedImagePath(m.ID) != "" {
		t.Fatal("image cached despite the broken cache dir")
	}
}

var _ = store.ErrNotFound

func TestEventsWithBrokenStoreAreLogged(t *testing.T) {
	withSettings(t)
	b, fk := newPairedFake(t)
	b.SetWindowFocused(false)
	// Not a chat JID: no notification.
	b.maybeNotify(model.Message{ChatID: "@@", Text: "x"}, true)
	waitTasks(b)
	b.applyChatPin(dm, true, time.Time{}) // zero time: pinned now
	if c := mustChat(t, b, dm); !c.Pinned {
		t.Fatal("pin without a timestamp not applied")
	}
	drain(b)
	breakStore(t, b)
	for _, evt := range []any{
		msgEvent(dm, dm, "m1", false, t0, text("x")),
		msgEvent(dm, dm, "e1", false, t0, &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: mkey("m1"), EditedMessage: text("y")}}),
		&events.Receipt{MessageSource: types.MessageSource{Chat: jid(dm)}, Type: types.ReceiptTypeReadSelf, MessageIDs: []string{"m1"}},
		&events.Receipt{MessageSource: types.MessageSource{Chat: jid(dm)}, Type: types.ReceiptTypeDelivered, MessageIDs: []string{"m1"}},
		&events.Mute{JID: jid(dm)},
		&events.Archive{JID: jid(dm)},
		&events.Pin{JID: jid(dm)},
		onDemand(group),
	} {
		fk.emit(evt)
	}
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("failed operations announced %+v", evs)
	}
	b.publishChatUpdate(dm)
	b.prepareChat(dm)
	b.prepareChat("")
	b.runLIDPass()
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("events %+v", evs)
	}
	b.lidPassRunning.Store(true)
	b.runLIDPass() // already running: returns at once
	b.lidPassRunning.Store(false)
}

func TestHistorySyncSkipsVotesAndSideData(t *testing.T) {
	b, _ := newPairedFake(t)
	vote := &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{PollCreationMessageKey: mkey("P1"), Vote: &waE2E.PollEncValue{}}}
	side := &waE2E.Message{SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{GroupID: proto.String(group)}}
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT.Enum(),
		Conversations: []*waHistorySync.Conversation{{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{
			webMsg("v1", dm, false, t0.Unix(), vote),
			webMsg("s1", dm, false, t0.Unix(), side),
		}}},
	}})
	if ok, _ := b.st().HasMessage(dm, "v1"); ok {
		t.Fatal("history vote stored as a message")
	}
	if evs := ofType(drain(b), model.EventChatListRefresh); len(evs) != 0 {
		t.Fatalf("nothing stored but refreshed: %+v", evs)
	}
	// Without a client only group names are taken from history.
	nb := newBare(b.paths, nil)
	nb.sess.Store(&session{store: b.st()})
	defer nb.cancel()
	if n := nb.storeConversation(jid(group), &waHistorySync.Conversation{ID: proto.String(group), Name: proto.String("G"),
		Messages: []*waHistorySync.HistorySyncMsg{webMsg("x", group, false, t0.Unix(), text("x"))}}); n != 0 {
		t.Fatalf("stored %d without a client", n)
	}
}

// Received history messages have no send state: an unset proto status
// (ERROR) must not store them as failed, while our own keep the web status.
func TestHistoryIncomingStatusIsSent(t *testing.T) {
	b, _ := newPairedFake(t)
	own := webMsg("o1", dm, true, t0.Unix(), text("mine"))
	own.Message.Status = waWeb.WebMessageInfo_READ.Enum()
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT.Enum(),
		Conversations: []*waHistorySync.Conversation{{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{
			webMsg("i1", dm, false, t0.Unix(), text("theirs")), own,
		}}},
	}})
	in, err := b.st().Message(dm, "i1")
	if err != nil || in.Status != model.StatusSent {
		t.Fatalf("incoming history status %v %v", in.Status, err)
	}
	if m, err := b.st().Message(dm, "o1"); err != nil || m.Status != model.StatusRead {
		t.Fatalf("own history status %v %v", m.Status, err)
	}
}
