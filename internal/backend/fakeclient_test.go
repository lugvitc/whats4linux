package backend

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	wastore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// fakeWA is an in-memory waClient. Every method records its name; network
// methods call the matching hook when set and otherwise succeed with a
// zero result. Pure builders and ParseWebMessage delegate to a real,
// never-connected whatsmeow client over the same device, so their output
// is exactly what production builds.
type fakeWA struct {
	dev   *wastore.Device
	inner *whatsmeow.Client

	mu           sync.Mutex
	calls        []string
	receipts     []fakeReceipt // MarkRead calls with their final receipt types
	privacyReads int           // GetPrivacySettings calls MarkRead made
	getPrivacy   func(ctx context.Context) types.PrivacySettings
	onReceipt    func(final types.ReceiptType) // runs inside MarkRead (tests)
	connected    bool
	handlers     map[uint32]whatsmeow.EventHandler
	nextID       uint32

	qr                 func(ctx context.Context) (<-chan whatsmeow.QRChannelItem, error)
	connect            func(ctx context.Context) error
	logout             func(ctx context.Context) error
	send               func(ctx context.Context, to types.JID, msg *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error)
	sendPeer           func(ctx context.Context, msg *waE2E.Message) (whatsmeow.SendResponse, error)
	parseWeb           func(chat types.JID, web *waWeb.WebMessageInfo) (*events.Message, error)
	decryptVote        func(ctx context.Context, v *events.Message) (*waE2E.PollVoteMessage, error)
	decryptSecret      func(ctx context.Context, v *events.Message) (*waE2E.Message, error)
	markRead           func(ctx context.Context, ids []types.MessageID, chat, sender types.JID) error
	upload             func(ctx context.Context, data []byte, mt whatsmeow.MediaType) (whatsmeow.UploadResponse, error)
	download           func(ctx context.Context, msg whatsmeow.DownloadableMessage) ([]byte, error)
	downloadPath       func(ctx context.Context, directPath string) ([]byte, error)
	picture            func(ctx context.Context, jid types.JID, params *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error)
	presence           func(ctx context.Context, state types.Presence) error
	chatPresence       func(ctx context.Context, jid types.JID, state types.ChatPresence, media types.ChatPresenceMedia) error
	sendAppState       func(ctx context.Context, patch appstate.PatchInfo) error
	setStatusMessage   func(ctx context.Context, status types.SetStatusInput) error
	fetchAppState      func(ctx context.Context, name appstate.WAPatchName) error
	joinedGroups       func(ctx context.Context) ([]*types.GroupInfo, error)
	groupInfo          func(ctx context.Context, jid types.JID) (*types.GroupInfo, error)
	subGroups          func(ctx context.Context, jid types.JID) ([]*types.GroupLinkTarget, error)
	linkedParticipants func(ctx context.Context, jid types.JID) ([]types.JID, error)
	newsletter         func(ctx context.Context, jid types.JID) (*types.NewsletterMetadata, error)
}

var _ waClient = (*fakeWA)(nil)

// fakeReceipt is one MarkRead call.
type fakeReceipt struct {
	ids          []types.MessageID
	chat, sender types.JID
	rtype        types.ReceiptType // as sent (after the modelled downgrade)
}

// sentReceipts returns the MarkRead calls so far.
func (f *fakeWA) sentReceipts() []fakeReceipt {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeReceipt(nil), f.receipts...)
}

// fakeSecrets is an in-memory message secret store.
type fakeSecrets struct {
	mu      sync.Mutex
	secrets map[string][]byte
	err     error
}

func (s *fakeSecrets) key(chat, sender types.JID, id types.MessageID) string {
	return chat.ToNonAD().String() + "|" + sender.ToNonAD().String() + "|" + id
}

func (s *fakeSecrets) PutMessageSecrets(ctx context.Context, in []wastore.MessageSecretInsert) error {
	for _, i := range in {
		if err := s.PutMessageSecret(ctx, i.Chat, i.Sender, i.ID, i.Secret); err != nil {
			return err
		}
	}
	return nil
}

func (s *fakeSecrets) PutMessageSecret(_ context.Context, chat, sender types.JID, id types.MessageID, secret []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.secrets == nil {
		s.secrets = map[string][]byte{}
	}
	s.secrets[s.key(chat, sender, id)] = secret
	return nil
}

func (s *fakeSecrets) GetMessageSecret(_ context.Context, chat, sender types.JID, id types.MessageID) ([]byte, types.JID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, types.EmptyJID, s.err
	}
	return s.secrets[s.key(chat, sender, id)], sender, nil
}

// newFakeWA returns an unpaired fake client (Store.ID nil).
func newFakeWA() *fakeWA {
	dev := &wastore.Device{MsgSecrets: &fakeSecrets{}}
	return &fakeWA{dev: dev, inner: whatsmeow.NewClient(dev, nil), handlers: map[uint32]whatsmeow.EventHandler{}}
}

// pair makes the device look paired as PN 777 (device 3), LID 778, "Me".
func (f *fakeWA) pair() *fakeWA {
	id := types.JID{User: "777", Device: 3, Server: types.DefaultUserServer}
	f.dev.ID = &id
	f.dev.LID = types.JID{User: "778", Device: 3, Server: types.HiddenUserServer}
	f.dev.PushName = "Me"
	return f
}

func (f *fakeWA) record(name string) {
	f.mu.Lock()
	f.calls = append(f.calls, name)
	f.mu.Unlock()
}

// count returns how often method name was called.
func (f *fakeWA) count(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == name {
			n++
		}
	}
	return n
}

func (f *fakeWA) setConnected(c bool) {
	f.mu.Lock()
	f.connected = c
	f.mu.Unlock()
}

// emit delivers evt to every registered handler, like whatsmeow does.
func (f *fakeWA) emit(evt any) {
	f.mu.Lock()
	hs := make([]whatsmeow.EventHandler, 0, len(f.handlers))
	for _, h := range f.handlers {
		hs = append(hs, h)
	}
	f.mu.Unlock()
	for _, h := range hs {
		h(evt)
	}
}

func (f *fakeWA) handlerCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.handlers)
}

func (f *fakeWA) DeviceStore() *wastore.Device { return f.dev }

func (f *fakeWA) AddEventHandler(h whatsmeow.EventHandler) uint32 {
	f.record("AddEventHandler")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	f.handlers[f.nextID] = h
	return f.nextID
}

func (f *fakeWA) RemoveEventHandler(id uint32) bool {
	f.record("RemoveEventHandler")
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.handlers[id]
	delete(f.handlers, id)
	return ok
}

func (f *fakeWA) GetQRChannel(ctx context.Context) (<-chan whatsmeow.QRChannelItem, error) {
	f.record("GetQRChannel")
	if f.qr != nil {
		return f.qr(ctx)
	}
	return make(chan whatsmeow.QRChannelItem), nil
}

func (f *fakeWA) ConnectContext(ctx context.Context) error {
	f.record("ConnectContext")
	if f.connect != nil {
		if err := f.connect(ctx); err != nil {
			return err
		}
	}
	f.setConnected(true)
	return nil
}

func (f *fakeWA) IsConnected() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.connected
}

func (f *fakeWA) Disconnect() {
	f.record("Disconnect")
	f.setConnected(false)
}

func (f *fakeWA) Logout(ctx context.Context) error {
	f.record("Logout")
	if f.logout != nil {
		return f.logout(ctx)
	}
	return nil
}

func (f *fakeWA) GenerateMessageID() types.MessageID { return f.inner.GenerateMessageID() }

func (f *fakeWA) SendMessage(ctx context.Context, to types.JID, msg *waE2E.Message, extra ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
	f.record("SendMessage")
	var ex whatsmeow.SendRequestExtra
	if len(extra) > 0 {
		ex = extra[0]
	}
	if f.send != nil {
		return f.send(ctx, to, msg, ex)
	}
	return whatsmeow.SendResponse{ID: ex.ID, Timestamp: t0}, nil
}

func (f *fakeWA) SendPeerMessage(ctx context.Context, msg *waE2E.Message) (whatsmeow.SendResponse, error) {
	f.record("SendPeerMessage")
	if f.sendPeer != nil {
		return f.sendPeer(ctx, msg)
	}
	return whatsmeow.SendResponse{}, nil
}

func (f *fakeWA) BuildReaction(chat, sender types.JID, id types.MessageID, reaction string) *waE2E.Message {
	return f.inner.BuildReaction(chat, sender, id, reaction)
}

func (f *fakeWA) BuildPollCreation(name string, options []string, selectable int) *waE2E.Message {
	return f.inner.BuildPollCreation(name, options, selectable)
}

func (f *fakeWA) BuildHistorySyncRequest(info *types.MessageInfo, count int) *waE2E.Message {
	f.record("BuildHistorySyncRequest")
	return f.inner.BuildHistorySyncRequest(info, count)
}

func (f *fakeWA) ParseWebMessage(chat types.JID, web *waWeb.WebMessageInfo) (*events.Message, error) {
	if f.parseWeb != nil {
		return f.parseWeb(chat, web)
	}
	return f.inner.ParseWebMessage(chat, web)
}

func (f *fakeWA) DecryptPollVote(ctx context.Context, v *events.Message) (*waE2E.PollVoteMessage, error) {
	f.record("DecryptPollVote")
	if f.decryptVote != nil {
		return f.decryptVote(ctx, v)
	}
	return &waE2E.PollVoteMessage{}, nil
}

func (f *fakeWA) DecryptSecretEncryptedMessage(ctx context.Context, v *events.Message) (*waE2E.Message, error) {
	f.record("DecryptSecretEncryptedMessage")
	if f.decryptSecret != nil {
		return f.decryptSecret(ctx, v)
	}
	return nil, whatsmeow.ErrOriginalMessageSecretNotFound
}

// MarkRead models whatsmeow's: the type defaults to "read" and is
// downgraded to "read-self" only when GetPrivacySettings says read
// receipts are "none". GetPrivacySettings is f.getPrivacy, by default a
// zero value, which is what whatsmeow returns when the fetch fails, so an
// implicit "read" goes out as "read". The final type is recorded.
func (f *fakeWA) MarkRead(ctx context.Context, ids []types.MessageID, _ time.Time, chat, sender types.JID, rt ...types.ReceiptType) error {
	f.record("MarkRead")
	final := types.ReceiptTypeRead
	if len(rt) == 1 {
		final = rt[0]
	}
	f.mu.Lock()
	f.privacyReads++
	gp, onReceipt := f.getPrivacy, f.onReceipt
	f.mu.Unlock()
	var p types.PrivacySettings
	if gp != nil {
		p = gp(ctx)
	}
	if p.ReadReceipts == types.PrivacySettingNone && final == types.ReceiptTypeRead {
		final = types.ReceiptTypeReadSelf
	}
	if onReceipt != nil {
		onReceipt(final)
	}
	f.mu.Lock()
	f.receipts = append(f.receipts, fakeReceipt{ids: ids, chat: chat, sender: sender, rtype: final})
	f.mu.Unlock()
	if f.markRead != nil {
		return f.markRead(ctx, ids, chat, sender)
	}
	return nil
}

func (f *fakeWA) Upload(ctx context.Context, data []byte, mt whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	f.record("Upload")
	if f.upload != nil {
		return f.upload(ctx, data, mt)
	}
	return whatsmeow.UploadResponse{URL: "https://mmg.example/x", DirectPath: "/x", MediaKey: []byte{1},
		FileEncSHA256: []byte{2}, FileSHA256: []byte{3}, FileLength: uint64(len(data))}, nil
}

func (f *fakeWA) Download(ctx context.Context, msg whatsmeow.DownloadableMessage) ([]byte, error) {
	f.record("Download")
	if f.download != nil {
		return f.download(ctx, msg)
	}
	return nil, whatsmeow.ErrNotConnected
}

func (f *fakeWA) DownloadMediaWithPath(ctx context.Context, directPath string, _, _, _ []byte, _ whatsmeow.MediaType, _ string, _ bool) ([]byte, error) {
	f.record("DownloadMediaWithPath")
	if f.downloadPath != nil {
		return f.downloadPath(ctx, directPath)
	}
	return nil, whatsmeow.ErrNotConnected
}

func (f *fakeWA) GetProfilePictureInfo(ctx context.Context, jid types.JID, params *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error) {
	f.record("GetProfilePictureInfo")
	if f.picture != nil {
		return f.picture(ctx, jid, params)
	}
	return nil, whatsmeow.ErrProfilePictureNotSet
}

func (f *fakeWA) SendPresence(ctx context.Context, state types.Presence) error {
	f.record("SendPresence")
	if f.presence != nil {
		return f.presence(ctx, state)
	}
	return nil
}

func (f *fakeWA) SendChatPresence(ctx context.Context, jid types.JID, state types.ChatPresence, media types.ChatPresenceMedia) error {
	f.record("SendChatPresence")
	if f.chatPresence != nil {
		return f.chatPresence(ctx, jid, state, media)
	}
	return nil
}

func (f *fakeWA) SendAppState(ctx context.Context, patch appstate.PatchInfo) error {
	f.record("SendAppState")
	if f.sendAppState != nil {
		return f.sendAppState(ctx, patch)
	}
	return nil
}

func (f *fakeWA) FetchAppState(ctx context.Context, name appstate.WAPatchName, _, _ bool) error {
	f.record("FetchAppState")
	if f.fetchAppState != nil {
		return f.fetchAppState(ctx, name)
	}
	return nil
}

func (f *fakeWA) SetStatusMessage(ctx context.Context, status types.SetStatusInput) error {
	f.record("SetStatusMessage")
	if f.setStatusMessage != nil {
		return f.setStatusMessage(ctx, status)
	}
	return nil
}

func (f *fakeWA) GetJoinedGroups(ctx context.Context) ([]*types.GroupInfo, error) {
	f.record("GetJoinedGroups")
	if f.joinedGroups != nil {
		return f.joinedGroups(ctx)
	}
	return nil, nil
}

func (f *fakeWA) GetGroupInfo(ctx context.Context, jid types.JID) (*types.GroupInfo, error) {
	f.record("GetGroupInfo")
	if f.groupInfo != nil {
		return f.groupInfo(ctx, jid)
	}
	return nil, whatsmeow.ErrGroupNotFound
}

func (f *fakeWA) GetSubGroups(ctx context.Context, jid types.JID) ([]*types.GroupLinkTarget, error) {
	f.record("GetSubGroups")
	if f.subGroups != nil {
		return f.subGroups(ctx, jid)
	}
	return nil, whatsmeow.ErrNotConnected
}

func (f *fakeWA) GetLinkedGroupsParticipants(ctx context.Context, jid types.JID) ([]types.JID, error) {
	f.record("GetLinkedGroupsParticipants")
	if f.linkedParticipants != nil {
		return f.linkedParticipants(ctx, jid)
	}
	return nil, whatsmeow.ErrNotConnected
}

func (f *fakeWA) GetNewsletterInfo(ctx context.Context, jid types.JID) (*types.NewsletterMetadata, error) {
	f.record("GetNewsletterInfo")
	if f.newsletter != nil {
		return f.newsletter(ctx, jid)
	}
	return nil, whatsmeow.ErrNotConnected
}

// newFakeBackend builds a backend around fk (newBackendWithClient) in temp
// dirs, with the same fake LID map, contacts and notifier as newTestBackend.
func newFakeBackend(t *testing.T, fk *fakeWA) (*Backend, *notifyRecorder) {
	t.Helper()
	dir := t.TempDir()
	b, err := newBackendWithClient(Options{ConfigDir: filepath.Join(dir, "config"), CacheDir: filepath.Join(dir, "cache"), Log: waLog.Noop}, fk)
	if err != nil {
		t.Fatalf("newBackendWithClient: %v", err)
	}
	t.Cleanup(func() { _ = b.Close() })
	b.lids = newFakeLIDs("111", "999")
	b.contacts = fakeContacts{
		"999@s.whatsapp.net": {FullName: "Nine Nine"},
		"555@s.whatsapp.net": {PushName: "Five"},
	}
	rec := &notifyRecorder{}
	b.notify = rec.notify
	return b, rec
}

// newPairedFake is a backend on a paired, connected fake client.
func newPairedFake(t *testing.T) (*Backend, *fakeWA) {
	t.Helper()
	fk := newFakeWA().pair()
	fk.setConnected(true)
	b, _ := newFakeBackend(t, fk)
	return b, fk
}

// setClient swaps the current session's client in place (the handler
// stays registered on the old one, like a field swap would leave it).
// Call it before anything runs concurrently.
func setClient(b *Backend, c waClient) { b.cur().wa = c }

// backendWithClient is a bare Backend whose session holds only client c.
func backendWithClient(c waClient) *Backend {
	b := &Backend{}
	b.sess.Store(&session{wa: c})
	return b
}
