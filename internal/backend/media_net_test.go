package backend

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestRefreshAvatarLive(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	png := testPNG(t, 3, 3)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(png)
	}))
	defer srv.Close()
	var params []bool
	fk.picture = func(_ context.Context, j types.JID, p *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error) {
		params = append(params, p.IsCommunity)
		switch j.User {
		case "none":
			return nil, whatsmeow.ErrProfilePictureNotSet
		case "hidden":
			return nil, whatsmeow.ErrProfilePictureUnauthorized
		case "nil":
			return nil, nil
		case "err":
			return nil, errors.New("iq timeout")
		case "broken":
			return &types.ProfilePictureInfo{URL: srv.URL + "/missing"}, nil
		case "community":
			if !p.IsCommunity {
				return nil, errors.New("item-not-found")
			}
		}
		return &types.ProfilePictureInfo{URL: srv.URL + "/pic"}, nil
	}
	p, err := b.RefreshAvatar(ctx, dm)
	if err != nil || p == "" {
		t.Fatalf("avatar %q %v", p, err)
	}
	if cached, _ := b.AvatarPath(ctx, dm); cached != p {
		t.Fatalf("cached %q, fetched %q", cached, p)
	}
	// Community parents are retried with IsCommunity.
	params = nil
	if p, err := b.RefreshAvatar(ctx, "community@g.us"); err != nil || p == "" || len(params) != 2 || !params[1] {
		t.Fatalf("community avatar %q %v %v", p, err, params)
	}
	for _, who := range []string{"none@s.whatsapp.net", "hidden@s.whatsapp.net", "nil@s.whatsapp.net"} {
		if p, err := b.RefreshAvatar(ctx, who); err != nil || p != "" {
			t.Fatalf("%s: %q %v", who, p, err)
		}
	}
	if _, err := b.RefreshAvatar(ctx, "err@s.whatsapp.net"); err == nil {
		t.Fatal("lookup error swallowed")
	}
	if _, err := b.RefreshAvatar(ctx, "broken@s.whatsapp.net"); err == nil {
		t.Fatal("download error swallowed")
	}
	if _, err := b.RefreshAvatar(ctx, ""); err == nil {
		t.Fatal("empty JID accepted")
	}
	// The worker pool uses RefreshAvatar when no override is set.
	if _, err := b.AvatarPath(ctx, "555@g.us"); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	if evs := ofType(drain(b), model.EventPictureUpdate); len(evs) != 1 || evs[0].JID != "555@g.us" {
		t.Fatalf("picture events %+v", evs)
	}
}

func TestAvatarStoreErrorsAndClosedPool(t *testing.T) {
	b, _ := newPairedFake(t)
	ctx := context.Background()
	// The pool is not started once the backend is closing.
	markClosing(b)
	b.startAvatarWorkers()
	b.taskMu.Lock()
	b.closing = false
	b.taskMu.Unlock()
	breakStore(t, b)
	if _, err := b.AvatarPath(ctx, dm); err == nil {
		t.Fatal("store error swallowed")
	}
	b.refreshAvatar(dm, true) // delete fails: logged, still announced
	if evs := ofType(drain(b), model.EventPictureUpdate); len(evs) != 1 {
		t.Fatalf("events %+v", evs)
	}
}

func TestFetchURLBadRequest(t *testing.T) {
	if _, _, err := fetchURL(context.Background(), "http://[::1", 10); err == nil {
		t.Fatal("malformed URL accepted")
	}
}

func mediaMsg(kind string) *waE2E.Message {
	ref := func() (*string, []byte) { return proto.String("/d"), []byte{1} }
	switch kind {
	case "image":
		m := &waE2E.ImageMessage{Width: proto.Uint32(3), Height: proto.Uint32(3)}
		m.DirectPath, m.MediaKey = ref()
		return &waE2E.Message{ImageMessage: m}
	case "sticker":
		m := &waE2E.StickerMessage{} // no mime: image/jpeg is assumed
		m.DirectPath, m.MediaKey = ref()
		return &waE2E.Message{StickerMessage: m}
	default:
		m := &waE2E.DocumentMessage{Mimetype: proto.String("application/pdf"), FileName: proto.String("a.pdf")}
		m.DirectPath, m.MediaKey = ref()
		return &waE2E.Message{DocumentMessage: m}
	}
}

func TestDownloadMediaLive(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	png := testPNG(t, 3, 3)
	pdf := []byte("%PDF-1.4 test")
	b.handleEvent(msgEvent(dm, dm, "img", false, t0, mediaMsg("image")))
	b.handleEvent(msgEvent(dm, dm, "stk", false, t0, mediaMsg("sticker")))
	b.handleEvent(msgEvent(dm, dm, "doc", false, t0, mediaMsg("document")))
	fk.download = func(_ context.Context, m whatsmeow.DownloadableMessage) ([]byte, error) {
		if m.GetDirectPath() != "/d" {
			t.Errorf("direct path %q", m.GetDirectPath())
		}
		if _, ok := m.(interface{ GetFileName() string }); ok {
			return pdf, nil
		}
		return png, nil
	}
	f, err := b.DownloadMedia(ctx, dm, "img")
	if err != nil || f.Path == "" || f.Width != 3 {
		t.Fatalf("image %+v %v", f, err)
	}
	if again, err := b.DownloadMedia(ctx, dm, "img"); err != nil || again.Path != f.Path || fk.count("Download") != 1 {
		t.Fatalf("cached image re-downloaded: %+v %v (%d)", again, err, fk.count("Download"))
	}
	if f, err := b.DownloadMedia(ctx, dm, "stk"); err != nil || f.Mime != "image/jpeg" {
		t.Fatalf("sticker %+v %v", f, err)
	}
	d, err := b.DownloadMedia(ctx, dm, "doc")
	if err != nil || filepath.Dir(d.Path) != b.paths.media || d.Mime != "application/pdf" {
		t.Fatalf("document %+v %v", d, err)
	}
	// SaveImageTo copies the image; documents are refused.
	dst := filepath.Join(t.TempDir(), "out.png")
	if err := b.SaveImageTo(ctx, dm, "img", dst); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); len(got) == 0 {
		t.Fatal("saved image empty")
	}
	if err := b.SaveImageTo(ctx, dm, "doc", dst); err == nil {
		t.Fatal("document saved as an image")
	}
	if err := b.SaveImageTo(ctx, dm, "img", " "); err == nil {
		t.Fatal("empty destination accepted")
	}
	// The destination cannot be written.
	if err := b.SaveImageTo(ctx, dm, "img", filepath.Join(dst, "sub")); err == nil {
		t.Fatal("unwritable destination accepted")
	}
	// Download and cache failures.
	fk.download = func(context.Context, whatsmeow.DownloadableMessage) ([]byte, error) {
		return nil, errors.New("410 gone")
	}
	b.handleEvent(msgEvent(dm, dm, "doc2", false, t0, mediaMsg("document")))
	if _, err := b.DownloadMedia(ctx, dm, "doc2"); err == nil {
		t.Fatal("download error swallowed")
	}
	fk.download = func(context.Context, whatsmeow.DownloadableMessage) ([]byte, error) { return []byte("other"), nil }
	if err := os.RemoveAll(b.paths.media); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.paths.media, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.DownloadMedia(ctx, dm, "doc2"); err == nil {
		t.Fatal("cache error swallowed")
	}
	// Unpaired: the download needs a client.
	nb, _ := newFakeBackend(t, newFakeWA())
	nb.handleEvent(msgEvent(dm, dm, "doc", false, t0, mediaMsg("document")))
	if _, err := nb.DownloadMedia(ctx, dm, "doc"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired download: %v", err)
	}
}

func TestLinkPreviewUpgradesInlineThumbnailOnce(t *testing.T) {
	b, fk := newPairedFake(t)
	thumb, poster := testPNG(t, 8, 4), testPNG(t, 330, 173)
	hash := sha256.Sum256(poster)
	b.handleEvent(msgEvent(dm, dm, "upgrade", false, t0, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("https://example.com"), JPEGThumbnail: thumb,
		ThumbnailDirectPath: proto.String("/poster"), MediaKey: []byte{2}, ThumbnailSHA256: hash[:],
	}}))
	fk.downloadPath = func(context.Context, string) ([]byte, error) { return poster, nil }
	check := func(want []byte, upgrade bool) {
		t.Helper()
		msgs := []model.Message{{ID: "upgrade", ChatID: dm, Kind: model.KindText}}
		enrichLinkPreviews(b, dm, msgs)
		lp := msgs[0].LinkPreview
		if lp == nil || !lp.HasPoster || lp.HasLargerPoster != upgrade {
			t.Fatalf("unexpected preview %+v", lp)
		}
		if data, err := os.ReadFile(lp.ThumbPath); err != nil || !bytes.Equal(data, want) {
			t.Fatalf("wrong cached image (upgrade pending %v): %v", upgrade, err)
		}
	}
	check(thumb, true)
	for range 2 {
		if _, err := b.LinkPreviewImagePath(context.Background(), dm, "upgrade"); err != nil {
			t.Fatal(err)
		}
		check(poster, false)
	}
	if n := fk.count("DownloadMediaWithPath"); n != 1 {
		t.Fatalf("got %d poster downloads, want 1", n)
	}
}

func TestLinkPreviewImageLive(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	lp := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("x"), Title: proto.String("T"),
		ThumbnailDirectPath: proto.String("/z"), MediaKey: []byte{2}}}
	b.handleEvent(msgEvent(dm, dm, "lp", false, t0, lp))
	b.handleEvent(msgEvent(dm, dm, "lp2", false, t0, lp))
	poster := testPNG(t, 2, 2)
	fk.downloadPath = func(_ context.Context, p string) ([]byte, error) {
		if p != "/z" {
			t.Errorf("path %q", p)
		}
		return poster, nil
	}
	p, err := b.LinkPreviewImagePath(ctx, dm, "lp")
	if err != nil || p == "" {
		t.Fatalf("poster %q %v", p, err)
	}
	// Cached on the preview: the second call does not download.
	if p2, err := b.LinkPreviewImagePath(ctx, dm, "lp"); err != nil || p2 != p || fk.count("DownloadMediaWithPath") != 1 {
		t.Fatalf("poster again %q %v", p2, err)
	}
	if prev, err := b.LinkPreview(dm, "lp"); err != nil || prev.ThumbnailPath == "" {
		t.Fatalf("preview %+v %v", prev, err)
	}
	// An empty download is "nothing to show".
	fk.downloadPath = func(context.Context, string) ([]byte, error) { return nil, nil }
	if p, err := b.LinkPreviewImagePath(ctx, dm, "lp2"); err != nil || p != "" {
		t.Fatalf("empty poster %q %v", p, err)
	}
	nb, _ := newFakeBackend(t, newFakeWA())
	nb.handleEvent(msgEvent(dm, dm, "lp", false, t0, lp))
	if _, err := nb.LinkPreviewImagePath(ctx, dm, "lp"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired poster: %v", err)
	}
	// Caching the poster may fail: it is still served.
	fk.downloadPath = func(context.Context, string) ([]byte, error) { return poster, nil }
	b.handleEvent(msgEvent(dm, dm, "lp3", false, t0, lp))
	if _, err := b.st().LinkPreview(dm, "lp3"); err != nil {
		t.Fatal(err)
	}
}

func TestThumbnailPathCacheFailures(t *testing.T) {
	b, _ := newPairedFake(t)
	img := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/png"), DirectPath: proto.String("/x"), MediaKey: []byte{1}}}
	b.handleEvent(msgEvent(dm, dm, "i1", false, t0, img))
	path, err := b.st().SaveImage("i1", testPNG(t, 8, 8), "image/png", 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	// The cached image was evicted: no thumbnail yet.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if p, err := b.ThumbnailPath(dm, "i1"); err != nil || p != "" {
		t.Fatalf("evicted %q %v", p, err)
	}
}

func TestPollVotesLive(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	poll := &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{Name: proto.String("Q"),
		Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("a")}, {OptionName: proto.String("b")}}}}
	b.handleEvent(msgEvent(group, dm, "P1", false, t0, poll))
	drain(b)
	// Incoming vote: decrypted, mapped to names, stored, announced.
	fk.decryptVote = func(context.Context, *events.Message) (*waE2E.PollVoteMessage, error) {
		return &waE2E.PollVoteMessage{SelectedOptions: hashPollOptions([]string{"b", "zzz"})}, nil
	}
	vote := &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{PollCreationMessageKey: mkey("P1"),
		Vote: &waE2E.PollEncValue{EncPayload: []byte{1}, EncIV: []byte{2}}}}
	b.handleEvent(msgEvent(group, "999@s.whatsapp.net", "v1", false, t0.Add(time.Second), vote))
	if evs := ofType(drain(b), model.EventMessageUpdate); len(evs) != 1 || evs[0].MessageIDs[0] != "P1" {
		t.Fatalf("vote events %+v", evs)
	}
	p, err := b.Poll(group, "P1")
	if err != nil || len(p.Votes) != 1 || len(p.Votes[0].Options) != 1 || p.Votes[0].Options[0] != "b" {
		t.Fatalf("poll %+v %v", p, err)
	}
	// Our own vote from another device (by LID) lands on our PN row.
	b.handleEvent(msgEvent(group, "778:2@lid", "v2", false, t0.Add(2*time.Second), vote))
	if p, _ := b.Poll(group, "P1"); len(p.Votes) != 2 {
		t.Fatalf("own vote %+v", p.Votes)
	}
	// Votes for unknown polls are ignored before decrypting.
	n := fk.count("DecryptPollVote")
	b.handleEvent(msgEvent(group, dm, "v3", false, t0, &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{
		PollCreationMessageKey: mkey("nope"), Vote: &waE2E.PollEncValue{}}}))
	if fk.count("DecryptPollVote") != n {
		t.Fatal("vote for an unknown poll decrypted")
	}

	// Outgoing vote: encrypted with the poll's secret, stored after sending.
	secrets := fk.dev.MsgSecrets.(*fakeSecrets)
	if err := secrets.PutMessageSecret(ctx, jid(group), jid(dm), "P1", make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	var sent *waE2E.Message
	fk.send = func(_ context.Context, _ types.JID, m *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		sent = m
		return whatsmeow.SendResponse{ID: "x", Timestamp: t0.Add(time.Hour)}, nil
	}
	if err := b.SendPollVote(ctx, group, "P1", []string{"a"}); err != nil {
		t.Fatal(err)
	}
	pu := sent.GetPollUpdateMessage()
	if pu.GetPollCreationMessageKey().GetID() != "P1" || pu.GetPollCreationMessageKey().GetParticipant() != dm ||
		len(pu.GetVote().GetEncIV()) != 12 || len(pu.GetVote().GetEncPayload()) == 0 {
		t.Fatalf("vote %+v", pu)
	}
	if p, _ := b.Poll(group, "P1"); len(p.Votes) != 2 {
		t.Fatalf("votes after own vote %+v", p.Votes)
	}
	// Without a LID the PN is the modification sender.
	fk.dev.LID = types.EmptyJID
	if err := b.SendPollVote(ctx, group, "P1", nil); err != nil {
		t.Fatal(err)
	}
	// Send failure and secret lookup failure.
	fk.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{}, errors.New("down")
	}
	if err := b.SendPollVote(ctx, group, "P1", []string{"a"}); err == nil {
		t.Fatal("send error swallowed")
	}
	secrets.err = errors.New("db")
	if err := b.SendPollVote(ctx, group, "P1", []string{"a"}); err == nil {
		t.Fatal("secret error swallowed")
	}
	secrets.err = nil
	if err := b.SendPollVote(ctx, "@@", "P1", nil); err == nil {
		t.Fatal("bad chat accepted")
	}
	// Storing an outgoing vote fails after sending.
	fk.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		breakStore(t, b)
		return whatsmeow.SendResponse{}, nil
	}
	if err := b.SendPollVote(ctx, group, "P1", []string{"a"}); err == nil {
		t.Fatal("store error swallowed")
	}
}

func TestPollVoteDecryptAndStoreFailures(t *testing.T) {
	b, fk := newPairedFake(t)
	poll := &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{Name: proto.String("Q"),
		Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("a")}}}}
	b.handleEvent(msgEvent(group, dm, "P1", false, t0, poll))
	drain(b)
	vote := &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{PollCreationMessageKey: mkey("P1"),
		Vote: &waE2E.PollEncValue{EncPayload: []byte{1}, EncIV: []byte{2}}}}
	fk.decryptVote = func(context.Context, *events.Message) (*waE2E.PollVoteMessage, error) {
		return nil, errors.New("bad mac")
	}
	b.handleEvent(msgEvent(group, dm, "v1", false, t0, vote))
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("undecryptable vote announced %+v", evs)
	}
	// The store fails while storing the vote.
	fk.decryptVote = func(context.Context, *events.Message) (*waE2E.PollVoteMessage, error) {
		breakStore(t, b)
		return &waE2E.PollVoteMessage{}, nil
	}
	b.handleVote(msgEvent(group, dm, "v2", false, t0, vote))
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("failed vote announced %+v", evs)
	}
}

// handleVote runs the poll vote path directly (the store may be broken by
// the time the event would be dispatched).
func (b *Backend) handleVote(v *events.Message) {
	b.handlePollVote(v, convert(v.Info, v.Message, b.canon))
}

func TestCallsGlueWithManager(t *testing.T) {
	b, _ := newTestBackend(t) // New attaches a real (idle) call manager
	if b.vp() == nil {
		t.Fatal("no call manager")
	}
	if err := b.SetAudioInput("mic-1"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetAudioOutput("spk-1"); err != nil {
		t.Fatal(err)
	}
	evs := ofType(drain(b), model.EventCall)
	if len(evs) != 2 || evs[1].Call.InputID != "mic-1" || evs[1].Call.OutputID != "spk-1" || evs[1].Call.State != "idle" {
		t.Fatalf("call events %+v", evs)
	}
	if c := b.CurrentCall(); c.InputID != "mic-1" {
		t.Fatalf("current %+v", c)
	}
	// Device listing goes to the audio backend; only the selection is ours.
	if d, err := b.AudioDevices(); err == nil && (d.InputID != "mic-1" || d.OutputID != "spk-1") {
		t.Fatalf("devices %+v", d)
	}
	nb, _ := newFakeBackend(t, newFakeWA())
	_, _ = nb.AudioDevices()
	if err := nb.SetAudioInput("x"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("SetAudioInput without voip: %v", err)
	}
	if err := nb.SetAudioOutput("x"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("SetAudioOutput without voip: %v", err)
	}
}
