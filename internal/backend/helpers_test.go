package backend

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"github.com/lugvitc/whats4linux/internal/voip"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

func TestContactHelpers(t *testing.T) {
	cases := []struct {
		in   types.ContactInfo
		want string
	}{
		{types.ContactInfo{FullName: "F", FirstName: "a", PushName: "p", BusinessName: "b"}, "F"},
		{types.ContactInfo{FirstName: "a", PushName: "p"}, "a"},
		{types.ContactInfo{PushName: "p", BusinessName: "b"}, "p"},
		{types.ContactInfo{BusinessName: "b"}, "b"},
		{types.ContactInfo{}, ""},
	}
	for _, c := range cases {
		if got := contactName(c.in); got != c.want {
			t.Errorf("contactName(%+v) = %q", c.in, got)
		}
	}
	if fallbackName(jid("12@s.whatsapp.net")) != "+12" || fallbackName(jid("12@lid")) != "12" ||
		fallbackName(types.JID{Server: "x"}) != "x" {
		t.Error("fallbackName")
	}
	if formatPhone(jid("14155552671@s.whatsapp.net")) != "+1 415-555-2671" {
		t.Errorf("formatPhone = %q", formatPhone(jid("14155552671@s.whatsapp.net")))
	}
	if formatPhone(jid("1@lid")) != "" || formatPhone(jid(group)) != "" {
		t.Error("formatPhone of non-phone JIDs")
	}
	if got := formatPhone(jid("0@s.whatsapp.net")); got != "+0" {
		t.Errorf("unparsable phone: %q", got)
	}
	for c, want := range map[Contact]string{
		{FullName: "F", Phone: "+1"}: "F",
		{PushName: "P"}:              "P",
		{Phone: "+1"}:                "+1",
		{JID: "x@lid"}:               "x@lid",
	} {
		if got := c.DisplayName(); got != want {
			t.Errorf("%+v.DisplayName() = %q", c, got)
		}
	}
}

func TestContactLookup(t *testing.T) {
	b, _ := newTestBackend(t)
	c, err := b.Contact(context.Background(), "111@lid")
	if err != nil || c.JID != "999@s.whatsapp.net" || c.FullName != "Nine Nine" || c.Phone != "+999" {
		t.Fatalf("Contact %+v %v", c, err)
	}
	if _, err := b.Contact(context.Background(), "x@@"); err == nil {
		t.Fatal("invalid JID accepted")
	}
	if got := b.ProfileColor(dm); got == "" {
		t.Fatal("no profile colour")
	}
	b.contacts = nil
	if b.displayName("555@s.whatsapp.net", nil) != "+555" || b.displayName("", nil) != "" || b.displayName("@@x", nil) != "@@x" {
		t.Fatal("displayName fallbacks")
	}
	if c := b.contactFor(jid(dm)); c.FullName != "" || c.JID != dm {
		t.Fatalf("contactFor without store %+v", c)
	}
}

func TestCommunityHelpers(t *testing.T) {
	chats := []model.Chat{
		{ID: "p2@g.us", IsParent: true},
		{ID: "p1@g.us", IsParent: true, Name: "alpha"},
		{ID: "a@g.us", ParentJID: "p1@g.us"},
		{ID: "b@g.us", ParentJID: "p1@g.us"},
		{ID: "c@g.us", ParentJID: "p2@g.us"},
		{ID: "ann@g.us", ParentJID: "p2@g.us", IsDefaultSub: true}, // announcements: not counted
		{ID: "d@g.us"},
	}
	got := summarizeCommunities(chats, nil)
	want := []CommunitySummary{{JID: "p1@g.us", Name: "alpha", GroupCount: 2}, {JID: "p2@g.us", Name: "Community", GroupCount: 1, AnnouncementJID: "ann@g.us"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("summarize = %+v", got)
	}
	// Live counts win (zero included); one for an unlisted community adds nothing.
	got = summarizeCommunities(chats, map[string]int{"p1@g.us": 0, "p2@g.us": 5, "x@g.us": 3})
	want = []CommunitySummary{{JID: "p1@g.us", Name: "alpha"}, {JID: "p2@g.us", Name: "Community", GroupCount: 5, AnnouncementJID: "ann@g.us"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("summarize live = %+v", got)
	}
	if g := communityGroup("x", "", "C", true, false); g.Name != "Announcements" {
		t.Error("unnamed announcement")
	}
	if g := communityGroup("x", "C", "C", true, false); g.Name != "Announcements" {
		t.Error("parent-named announcement")
	}
	if g := communityGroup("x", "News", "C", true, true); g.Name != "News" || !g.IsAnnouncement || !g.IsJoined {
		t.Error("named announcement")
	}
	if g := communityGroup("x", "", "C", false, false); g.Name != "" || g.IsAnnouncement || g.IsJoined {
		t.Error("plain group")
	}
}

func TestCallsOffline(t *testing.T) {
	b, _ := newTestBackend(t)
	c := b.callFrom(voip.Info{ID: "c1", Peer: "111:3@lid", Direction: "incoming", State: "ringing"})
	if c.ChatJID != "999@s.whatsapp.net" || c.Name != "Nine Nine" || c.PeerJID != "111:3@lid" {
		t.Fatalf("callFrom %+v", c)
	}
	// Name from the raw JID when the canonical one is unknown.
	b.contacts = fakeContacts{"222@lid": {PushName: "Lid Only"}}
	b.lids = newFakeLIDs("222", "333")
	if c := b.callFrom(voip.Info{ChatJID: "222@lid"}); c.Name != "Lid Only" || c.ChatJID != "333@s.whatsapp.net" {
		t.Fatalf("raw-name fallback %+v", c)
	}
	if c := b.callFrom(voip.Info{}); c.ChatJID != "" || c.Name != "" {
		t.Fatalf("empty info %+v", c)
	}
	b.emitCall(voip.Info{ID: "c2", State: "idle"})
	if evs := drain(b); len(evs) != 1 || evs[0].Type != model.EventCall || evs[0].Call.ID != "c2" {
		t.Fatalf("call events %+v", evs)
	}
	if st := b.CurrentCall().State; st != "idle" {
		t.Fatalf("current call state %q", st)
	}
	if err := b.HangUp(""); err != nil {
		t.Fatalf("HangUp without call: %v", err)
	}
	if err := b.AnswerCall(""); err == nil {
		t.Fatal("AnswerCall without call")
	}
	if err := b.RejectCall(""); err == nil {
		t.Fatal("RejectCall without call")
	}
	if err := b.PlaceCall(context.Background(), dm); err == nil {
		t.Fatal("PlaceCall offline")
	}

	h := callHistory{s: b.st(), log: b.log}
	h.CallStarted("c1", dm, dm, "incoming", "ringing", t0.Unix(), false)
	h.CallEnded("c1", "ended", "hangup", t0.Unix(), t0.Add(time.Minute).Unix())
	h.CallEnded("unknown", "ended", "", 0, t0.Unix()) // logged
	calls, err := b.CallHistory(dm, 10)
	if err != nil || len(calls) != 1 || calls[0].Reason != "hangup" || !calls[0].EndedAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("call history %+v %v", calls, err)
	}
	h.CallStarted("", "", "", "", "", 0, false) // invalid: logged

	nb := &Backend{}
	if nb.CurrentCall().State != "idle" || nb.HangUp("") != nil {
		t.Fatal("voip-less backend")
	}
	for _, err := range []error{nb.AnswerCall(""), nb.RejectCall(""), nb.PlaceCall(context.Background(), dm),
		nb.PlaceVideoCall(context.Background(), dm), nb.SetCallMuted("", true), nb.SetCallCamera("", true),
		nb.SetAudioInput("x"), nb.SetAudioOutput("x")} {
		if err != ErrNotReady {
			t.Fatalf("voip-less call op: %v", err)
		}
	}
}

func TestPollHelpers(t *testing.T) {
	opts := []string{"Pizza", "Sushi", "Tacos"}
	hashes := hashPollOptions([]string{"Tacos", "Nope", "Pizza"})
	if got := selectedOptions(opts, hashes); !reflect.DeepEqual(got, []string{"Tacos", "Pizza"}) {
		t.Fatalf("selectedOptions = %v", got)
	}
	if got := selectedOptions(opts, nil); got != nil {
		t.Fatalf("no selection = %v", got)
	}
	h := sha256.Sum256([]byte("Sushi"))
	if pollOptionHexIndex(opts)[string(hexBytes(h[:]))] != "Sushi" {
		t.Fatal("hex index")
	}
	info := &types.MessageInfo{MessageSource: types.MessageSource{Chat: jid(group), Sender: jid("5:2@s.whatsapp.net"), IsGroup: true}, ID: "P"}
	k := pollCreationMessageKey(info)
	if k.GetRemoteJID() != group || k.GetID() != "P" || k.GetParticipant() != "5:2@s.whatsapp.net" || k.GetFromMe() {
		t.Fatalf("key %+v", k)
	}
	info.IsGroup = false
	if pollCreationMessageKey(info).Participant != nil {
		t.Fatal("participant on a direct poll")
	}
	k1, ad1 := generatePollVoteSecretKey(jid("1:2@lid"), "P", jid("5:3@s.whatsapp.net"), []byte("secret"))
	k2, ad2 := generatePollVoteSecretKey(jid("1@lid"), "P", jid("5@s.whatsapp.net"), []byte("secret"))
	if len(k1) != 32 || !reflect.DeepEqual(k1, k2) || string(ad1) != "P\x001@lid" || !reflect.DeepEqual(ad1, ad2) {
		t.Fatalf("secret key not device-independent: %x %q", k1, ad1)
	}
	if k3, _ := generatePollVoteSecretKey(jid("1@lid"), "Q", jid("5@s.whatsapp.net"), []byte("secret")); reflect.DeepEqual(k1, k3) {
		t.Fatal("key ignores the message ID")
	}
}

func hexBytes(b []byte) []byte {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, 2*len(b))
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return out
}

func TestMessageBuilders(t *testing.T) {
	m := model.Message{Text: "cap", SenderID: dm}
	if q := quotedMessage(m, nil); q.GetConversation() != "cap" {
		t.Fatal("text quote")
	}
	media := &store.Media{URL: "u", Mimetype: "m", DirectPath: "/d", FileSHA256: []byte{1}, FileEncSHA256: []byte{2},
		Width: 3, Height: -4, FileName: "f.pdf"}
	check := func(typ mtypes.MediaType, get func(*waE2E.Message) bool) {
		t.Helper()
		media.Type = int(typ)
		if !get(quotedMessage(m, media)) {
			t.Errorf("quote of media type %d", typ)
		}
	}
	check(mtypes.MediaTypeImage, func(q *waE2E.Message) bool {
		return q.GetImageMessage().GetCaption() == "cap" && q.GetImageMessage().GetHeight() == 0 && q.GetImageMessage().GetDirectPath() == "/d"
	})
	check(mtypes.MediaTypeVideo, func(q *waE2E.Message) bool { return q.GetVideoMessage().GetURL() == "u" })
	check(mtypes.MediaTypeAudio, func(q *waE2E.Message) bool { return q.GetAudioMessage().GetMimetype() == "m" })
	check(mtypes.MediaTypeDocument, func(q *waE2E.Message) bool { return q.GetDocumentMessage().GetFileName() == "f.pdf" })
	check(mtypes.MediaTypeSticker, func(q *waE2E.Message) bool { return q.GetStickerMessage() != nil })
	check(mtypes.MediaTypeNone, func(q *waE2E.Message) bool { return q.GetConversation() == "cap" })

	msg, err := contactCardMessage("  Bob\nEvil  ", "+1 (555) 0100")
	if err != nil {
		t.Fatal(err)
	}
	card := msg.GetContactMessage()
	if card.GetDisplayName() != "Bob Evil" || !strings.Contains(card.GetVcard(), "waid=15550100:+15550100") ||
		strings.Count(card.GetVcard(), "\n") != 5 {
		t.Fatalf("vcard %q", card.GetVcard())
	}
	for _, in := range [][2]string{{"", "1"}, {"A", "abc"}, {" ", ""}} {
		if _, err := contactCardMessage(in[0], in[1]); err == nil {
			t.Errorf("contact %v accepted", in)
		}
	}
	for k, want := range map[OutgoingKind]string{OutImage: "image/jpeg", OutVideo: "video/mp4",
		OutAudio: "audio/ogg; codecs=opus", OutSticker: "image/webp", OutDocument: "application/octet-stream"} {
		if got := defaultMime(k); got != want {
			t.Errorf("defaultMime(%d) = %q", k, got)
		}
	}
	if fileBase("/a/b/c.txt") != "c.txt" || fileBase("c.txt") != "c.txt" || fileBase("/a/b/") != "b" {
		t.Error("fileBase")
	}
}

func TestReadUpload(t *testing.T) {
	dir := t.TempDir()
	ok := filepath.Join(dir, "ok.bin")
	if err := os.WriteFile(ok, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.bin")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(dir, "big.bin")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxUploadBytes + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if data, err := readUpload(ok); err != nil || string(data) != "data" {
		t.Fatalf("readUpload: %q %v", data, err)
	}
	for _, p := range []string{"", "  ", filepath.Join(dir, "missing"), dir, empty, big} {
		if _, err := readUpload(p); err == nil {
			t.Errorf("readUpload(%q) accepted", p)
		}
	}
}

func TestFilesHelpers(t *testing.T) {
	for in, want := range map[string]bool{"image/png": true, " IMAGE/JPEG ": true, "image/svg+xml": false, "video/mp4": false, "": false} {
		if isImageMime(in) != want {
			t.Errorf("isImageMime(%q)", in)
		}
	}
	for in, want := range map[string]string{"image/png": ".png", "image/gif": ".gif", "image/webp": ".webp", "image/jpeg": ".jpg", "x": ".jpg"} {
		if getFileExtension(in) != want {
			t.Errorf("getFileExtension(%q)", in)
		}
	}
	for in, want := range map[string]string{"video/mp4": ".mp4", "video/3gpp": ".3gp", "audio/ogg; codecs=opus": ".ogg",
		"audio/mpeg": ".mp3", "audio/mp4": ".m4a", "audio/aac": ".m4a", "application/pdf": ".pdf", "image/png": ".png", "x/y": ".bin"} {
		if got := mediaExtension(in); got != want {
			t.Errorf("mediaExtension(%q) = %q", in, got)
		}
	}
	if safeDownloadName("..", "image/png", "") != "image.png" || safeDownloadName("a\x01b", "image/png", "/x/..") != "a_b.png" {
		t.Errorf("safeDownloadName edge cases: %q %q", safeDownloadName("..", "image/png", ""), safeDownloadName("a\x01b", "image/png", "/x/.."))
	}

	dir := filepath.Join(t.TempDir(), "sub")
	p1, err := writeCacheFile(dir, []byte("abc"), ".jpg")
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p1)
	if err != nil || st.Mode().Perm() != 0o600 || !filepath.IsAbs(p1) || !strings.HasSuffix(p1, ".jpg") {
		t.Fatalf("cache file %s %v %v", p1, st.Mode(), err)
	}
	if dst, _ := os.Stat(dir); dst.Mode().Perm() != 0o700 {
		t.Fatalf("cache dir mode %v", dst.Mode())
	}
	p2, err := writeCacheFile(dir, []byte("abc"), ".jpg")
	if err != nil || p2 != p1 {
		t.Fatalf("same content not reused: %s %v", p2, err)
	}
	// A truncated file with the right name is rewritten.
	if err := os.WriteFile(p1, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeCacheFile(dir, []byte("abc"), ".jpg"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(p1); string(data) != "abc" {
		t.Fatalf("not repaired: %q", data)
	}
	if _, err := writeCacheFile(dir, nil, ".jpg"); err == nil {
		t.Fatal("empty data accepted")
	}
	if _, err := writeCacheFile("", []byte("x"), ".jpg"); err == nil {
		t.Fatal("empty dir accepted")
	}
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeCacheFile(filepath.Join(blocker, "x"), []byte("x"), ".jpg"); err == nil {
		t.Fatal("dir under a file accepted")
	}
	ro := filepath.Join(t.TempDir(), "ro")
	if err := os.MkdirAll(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	if os.Geteuid() != 0 {
		if _, err := writeCacheFile(ro, []byte("x"), ".jpg"); err == nil {
			t.Fatal("read-only dir accepted")
		}
	}
	// Only regular files are reused: a directory with the target name fails.
	d2 := t.TempDir()
	sum := sha256.Sum256([]byte("q"))
	if err := os.Mkdir(filepath.Join(d2, string(hexBytes(sum[:]))+".jpg"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := writeCacheFile(d2, []byte("q"), ".jpg"); err == nil {
		t.Fatal("directory at the target path accepted")
	}
}

func TestDataDir(t *testing.T) {
	if _, err := resolvePaths(Options{ConfigDir: "c"}); err == nil {
		t.Fatal("missing cache dir")
	}
	p, err := resolvePaths(Options{ConfigDir: "rel/cfg", CacheDir: "/abs/cache"})
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(p.config) || p.session != filepath.Join(p.config, "session.db") || p.data != filepath.Join(p.config, "data.db") ||
		p.thumbs != "/abs/cache/thumbs" || p.media != "/abs/cache/media" {
		t.Fatalf("paths %+v", p)
	}
	const odd = "/tmp/a b#c?d%e/session.db"
	dsn := sessionDSN(odd)
	path, query, ok := strings.Cut(strings.TrimPrefix(dsn, "file:"), "?")
	if un, err := url.PathUnescape(path); !ok || err != nil || un != odd || !strings.Contains(query, "_foreign_keys=1") {
		t.Fatalf("dsn %q", dsn)
	}
	// Paths with URL metacharacters open fine.
	dir := filepath.Join(t.TempDir(), "odd #?% dir")
	b, err := New(Options{ConfigDir: dir, CacheDir: filepath.Join(dir, "cache")})
	if err != nil {
		t.Fatalf("odd path: %v", err)
	}
	_ = b.Close()
	if _, err := os.Stat(filepath.Join(dir, "session.db")); err != nil {
		t.Fatalf("session.db not at the odd path: %v", err)
	}
}

func TestFetchURLAndSniff(t *testing.T) {
	png := testPNG(t, 2, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/png":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(png)
		case "/typed":
			w.Header().Set("Content-Type", "image/webp; q=1")
			_, _ = w.Write([]byte("x"))
		case "/big":
			_, _ = w.Write(make([]byte, 100))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	if data, mime, err := fetchURL(ctx, srv.URL+"/png", 1<<20); err != nil || mime != "image/png" || len(data) != len(png) {
		t.Fatalf("png: %q %v", mime, err)
	}
	if _, mime, err := fetchURL(ctx, srv.URL+"/typed", 10); err != nil || mime != "image/webp" {
		t.Fatalf("typed: %q %v", mime, err)
	}
	if _, _, err := fetchURL(ctx, srv.URL+"/big", 10); err == nil {
		t.Fatal("oversized body accepted")
	}
	if _, _, err := fetchURL(ctx, srv.URL+"/missing", 10); err == nil {
		t.Fatal("404 accepted")
	}
	for _, u := range []string{"file:///etc/passwd", "ftp://x", ""} {
		if _, _, err := fetchURL(ctx, u, 10); err == nil {
			t.Errorf("%q accepted", u)
		}
	}
	if _, _, err := fetchURL(ctx, "http://127.0.0.1:1/x", 10); err == nil {
		t.Fatal("unreachable host accepted")
	}
	if _, _, err := fetchURL(ctx, "http://bad host/", 10); err == nil {
		t.Fatal("malformed URL accepted")
	}
	for data, want := range map[string]string{"GIF89a": "image/gif", "RIFF0000WEBPVP8": "image/webp", "\xff\xd8": "image/jpeg", "": "image/jpeg"} {
		if got := sniffImageMime("", []byte(data)); got != want {
			t.Errorf("sniff(%q) = %q", data, got)
		}
	}
}
