package fake

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// capabilityCalls calls every M3–M6 capability method with ctx; each
// returns its error (non-ctx methods ignore ctx).
func capabilityCalls(b *Backend) map[string]func(context.Context) error {
	e1 := func(_ any, err error) error { return err }
	return map[string]func(context.Context) error{
		"SendTextWith": func(c context.Context) error {
			return e1(b.SendTextWith(c, M3DirectID, "x", model.SendOptions{}))
		},
		"React":     func(c context.Context) error { return b.React(c, M3GroupID, M3MsgReacted, "x") },
		"Pin":       func(c context.Context) error { return b.PinMessage(c, M3GroupID, M3MsgReacted, true) },
		"ListPin":   func(c context.Context) error { return e1(b.ListPinned(c, M3GroupID)) },
		"Delete":    func(c context.Context) error { return b.DeleteForMe(c, M3GroupID, []string{M3MsgReacted}) },
		"Revoke":    func(c context.Context) error { return b.Revoke(c, M3DirectID, M3MsgOwnRecent) },
		"Info":      func(c context.Context) error { return e1(b.MessageInfoOf(c, M3GroupID, M3MsgReceipts)) },
		"LinkThumb": func(c context.Context) error { return e1(b.LinkPreviewImagePath(c, M3DirectID, M3MsgLink)) },
		"Fetch":     func(c context.Context) error { return e1(b.FetchMedia(c, M3DirectID, M3MsgLink)) },
		"Thumb":     func(c context.Context) error { return e1(b.MediaThumbnail(c, M3DirectID, M3MsgLink)) },
		"SaveAs": func(c context.Context) error {
			return b.SaveMediaAs(c, M3DirectID, M3MsgLink, filepath.Join(os.TempDir(), "w4l-fake-never-written"))
		},
		"FileName": func(c context.Context) error { return e1(b.MediaFileName(c, M3DirectID, M3MsgLink)) },
		"SendMedia": func(c context.Context) error {
			return e1(b.SendMedia(c, M3DirectID, model.Attachment{Kind: model.KindDocument, Path: "scenarios_m_test.go"}, model.SendOptions{}))
		},
		"Group":     func(c context.Context) error { return e1(b.GroupDetails(c, M3GroupID)) },
		"Leave":     func(c context.Context) error { return b.LeaveGroup(c, M3GroupID) },
		"Contact":   func(c context.Context) error { return e1(b.ContactDetails(c, M3DirectID)) },
		"Block":     func(c context.Context) error { return b.SetBlocked(c, M3DirectID, true) },
		"IsBlocked": func(c context.Context) error { return e1(b.IsBlocked(c, M3DirectID)) },
		"Report":    func(c context.Context) error { return b.ReportChat(c, M3DirectID) },
		"Gallery":   func(c context.Context) error { return e1(b.ChatGallery(c, M3GroupID, model.GalleryMedia, 5, nil)) },
		"Comms":     func(c context.Context) error { return e1(b.ListCommunities(c)) },
		"CommInfo":  func(c context.Context) error { return e1(b.CommunityInfo(c, M5CommunityID)) },
		"Channels":  func(c context.Context) error { return e1(b.ListChannels(c)) },
		"Status":    func(c context.Context) error { return e1(b.StatusUpdates(c)) },
		"SendPoll": func(c context.Context) error {
			return e1(b.SendPoll(c, M3GroupID, model.NewPoll{Question: "q", Options: []string{"a", "b"}}))
		},
		"Vote":       func(c context.Context) error { return b.SendPollVote(c, M3GroupID, M3MsgReacted, nil) },
		"Poll":       func(c context.Context) error { return e1(b.PollDetails(c, M3GroupID, M3MsgReacted)) },
		"Shareable":  func(c context.Context) error { return e1(b.ShareableContacts(c)) },
		"Card":       func(c context.Context) error { return e1(b.SendContactCard(c, M3GroupID, model.Contact{Phone: "1"})) },
		"PlaceCall":  func(c context.Context) error { return b.PlaceCall(c, M3DirectID) },
		"Devices":    func(c context.Context) error { return e1(b.ListAudioDevices(c)) },
		"Load":       func(c context.Context) error { return e1(b.LoadSettings(c)) },
		"Save":       func(c context.Context) error { return b.SaveSettings(c, model.DefaultSettings()) },
		"CSS":        func(c context.Context) error { return e1(b.CustomCSS(c)) },
		"SetCSS":     func(c context.Context) error { return b.SetCustomCSS(c, "") },
		"ContactNm":  func(c context.Context) error { return e1(b.ContactName(c, M3DirectID)) },
		"Answer":     func(context.Context) error { return b.AnswerCall("") },
		"Reject":     func(context.Context) error { return b.RejectCall("") },
		"HangUp":     func(context.Context) error { return b.HangUp("") },
		"AudioIn":    func(context.Context) error { return b.SetAudioInput("") },
		"AudioOut":   func(context.Context) error { return b.SetAudioOutput("") },
		"MarkRead":   func(c context.Context) error { return b.MarkRead(c, M3DirectID, nil) },
		"FetchMsgs":  func(c context.Context) error { return e1(b.FetchMessages(c, M3DirectID, 5, nil)) },
		"SendText":   func(c context.Context) error { return e1(b.SendText(c, M3DirectID, "x")) },
		"GroupMembs": func(c context.Context) error { return e1(b.GroupMembers(c, M3GroupID)) },
	}
}

var noCtx = map[string]bool{"Answer": true, "Reject": true, "HangUp": true, "AudioIn": true, "AudioOut": true}

// openOK lists calls that never report ErrClosed (they read no state that
// Close invalidates, or only check ctx).
var openOK = map[string]bool{"MarkRead": true, "FetchMsgs": true}

func TestCapabilitiesClosed(t *testing.T) {
	b, err := New(Options{Scenario: "m3", MediaDir: t.TempDir(), AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
	for name, call := range capabilityCalls(b) {
		if openOK[name] {
			continue
		}
		if err := call(bg); !errors.Is(err, ErrClosed) {
			t.Errorf("%s after Close: %v", name, err)
		}
	}
	b.SimulateIncomingCall(M3DirectID)
	if c := b.CurrentCall(); c.State != model.CallStateIdle {
		t.Fatalf("call after close %+v", c)
	}
}

func TestCapabilitiesCancelled(t *testing.T) {
	b := newMB(t, "m3")
	for name, call := range capabilityCalls(b) {
		if noCtx[name] {
			continue
		}
		if err := call(cancelled()); !errors.Is(err, context.Canceled) {
			t.Errorf("%s with a cancelled ctx: %v", name, err)
		}
	}
	noEvent(t, b)
}

func TestMilestoneScenarios(t *testing.T) {
	want := map[string][]string{
		"m3":      {M3DirectID, M3GroupID, M3MarkedUnreadID},
		"m4":      {M4ChatID, M4GroupID},
		"m5":      {M5GroupID, M5ContactID, M5BlockedID, "120363025550050101@g.us", "120363025550050102@g.us", "120363025550050103@g.us", "120363025550050104@g.us"},
		"m6":      {M6GroupID, M6CallPeerID},
		"m6-call": {M6GroupID, M6CallPeerID},
	}
	for name, ids := range want {
		b := newMB(t, name)
		chats, err := b.ListChats(bg)
		if err != nil || len(chats) != 25+len(ids) {
			t.Fatalf("%s: %d chats %v", name, len(chats), err)
		}
		for _, id := range ids {
			c := chatByID(t, chats, id)
			msgs, err := b.FetchMessages(bg, id, 200, nil)
			if err != nil || len(msgs) == 0 || !msgs[len(msgs)-1].At.Equal(c.LastAt) {
				t.Errorf("%s/%s: %d msgs %v", name, id, len(msgs), err)
			}
			for i := 1; i < len(msgs); i++ {
				if !model.CursorOf(msgs[i-1]).Before(model.CursorOf(msgs[i])) {
					t.Errorf("%s/%s unsorted at %d", name, id, i)
				}
			}
			for _, m := range msgs {
				if m.ChatID != id || m.Deleted != (m.Kind == model.KindDeleted) {
					t.Errorf("%s/%s/%s: %+v", name, id, m.ID, m)
				}
				if m.Kind == model.KindPoll && m.Poll == nil || m.Kind == model.KindContact && m.Contact == nil {
					t.Errorf("%s/%s/%s: aux missing", name, id, m.ID)
				}
				if m.ReplyToID != "" && m.Kind != model.KindPinNotice && (m.Quote == nil || m.Quote.MessageID != m.ReplyToID) {
					t.Errorf("%s/%s/%s: quote", name, id, m.ID)
				}
			}
			if c.Kind == model.ChatGroup {
				if _, err := b.GroupDetails(bg, id); err != nil {
					t.Errorf("%s/%s group: %v", name, id, err)
				}
			}
		}
	}
}

func TestM4Fixtures(t *testing.T) {
	b := newMB(t, "m4")
	states := map[string]model.MediaState{
		M4MsgRemote: model.MediaRemote, M4MsgDownloading: model.MediaDownloading,
		M4MsgFailed: model.MediaFailed, M4MsgExpired: model.MediaExpired,
	}
	for id, st := range states {
		md := msgOf(t, b, M4GroupID, id).Media
		if md.State != st || md.LocalPath != "" || md.ThumbPath == "" {
			t.Errorf("%s: %+v", id, md)
		}
	}
	if md := msgOf(t, b, M4GroupID, M4MsgDownloading).Media; md.Progress != 40 {
		t.Errorf("progress %d", md.Progress)
	}
	img := msgOf(t, b, M4ChatID, M4MsgImage)
	if img.Media.Width <= img.Media.Height || len(img.Entities) == 0 {
		t.Errorf("landscape %+v", img)
	}
	if md := msgOf(t, b, M4ChatID, M4MsgImagePortrait).Media; md.Width >= md.Height {
		t.Errorf("portrait %+v", md)
	}
	if md := msgOf(t, b, M4ChatID, M4MsgImageTiny).Media; md.Width != 8 || md.Height != 8 {
		t.Errorf("tiny %+v", md)
	}
	if md := msgOf(t, b, M4ChatID, M4MsgVoice).Media; !md.Voice || md.Duration.Seconds() != 7 {
		t.Errorf("voice %+v", md)
	}
	if md := msgOf(t, b, M4ChatID, M4MsgAudio).Media; md.Voice || md.Duration.Seconds() != 192 {
		t.Errorf("audio %+v", md)
	}
	if md := msgOf(t, b, M4ChatID, M4MsgGIF).Media; !md.GIF || md.Mime != "video/webm" {
		t.Errorf("gif %+v", md)
	}
	if m := msgOf(t, b, M4ChatID, M4MsgDocLongName); m.FileName != M4DocLongName || m.Media.State != model.MediaRemote {
		t.Errorf("long doc %+v", m)
	}
	if md := msgOf(t, b, M4ChatID, M4MsgStickerAnimated).Media; md.Mime != "image/webp" || md.State != model.MediaReady ||
		md.Width != 160 || md.LocalPath == "" || !bytes.Equal(readFile(t, md.LocalPath), stickerAnimWebP) {
		t.Errorf("animated sticker %+v", md)
	}
	if m := msgOf(t, b, M4GroupID, M4MsgImageNoThumb); m.Kind != model.KindImage || m.Media.State != model.MediaRemote || m.Media.ThumbPath != "" {
		t.Errorf("no-thumb image %+v", m.Media)
	} else if p, err := b.MediaThumbnail(bg, M4GroupID, M4MsgImageNoThumb); err != nil || p != "" {
		t.Errorf("no-thumb thumbnail %q %v", p, err)
	} else if md, err := b.FetchMedia(bg, M4GroupID, M4MsgImageNoThumb); err != nil || md.State != model.MediaReady {
		t.Errorf("no-thumb fetch %+v %v", md, err)
	}
	if m := msgOf(t, b, M4ChatID, "m4-reply-image"); m.Quote == nil || m.Quote.ThumbPath == "" || m.Quote.Kind != model.KindImage {
		t.Errorf("reply %+v", m.Quote)
	}
}

func TestNewMediaDir(t *testing.T) {
	cache := t.TempDir()
	orig := userCacheDir
	t.Cleanup(func() { userCacheDir = orig })
	userCacheDir = func() (string, error) { return cache, nil }
	b, err := New(Options{Scenario: "m4"})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	want := filepath.Join(cache, "whats4linux", "fake", "m4", "media")
	if b.opts.MediaDir != want {
		t.Fatalf("media dir %q", b.opts.MediaDir)
	}
	if _, err := os.Stat(filepath.Join(want, "m4-image.png")); err != nil {
		t.Fatal(err)
	}
	if d, _ := defaultMediaDir("", userCacheDir); d != filepath.Join(cache, "whats4linux", "fake", "default", "media") {
		t.Fatalf("default %q", d)
	}
	// the default scenario creates no media dir
	d, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	if _, err := os.Stat(filepath.Join(cache, "whats4linux", "fake", "default", "media")); err == nil {
		t.Fatal("default media dir created")
	}
	userCacheDir = func() (string, error) { return "", errors.New("no home") }
	if _, err := New(Options{Scenario: "m3"}); err == nil {
		t.Fatal("no cache dir accepted")
	}
	// media dir cannot be written
	file := filepath.Join(t.TempDir(), "f")
	os.WriteFile(file, nil, 0o600)
	if _, err := New(Options{Scenario: "m3", MediaDir: file, AvatarDir: t.TempDir()}); err == nil {
		t.Fatal("unwritable media dir accepted")
	}
}

func TestTimersSeeded(t *testing.T) {
	b := newMB(t, "m5")
	if g, _ := b.GroupDetails(bg, M5GroupID); g.DisappearingTimer == 0 {
		t.Fatal("m5 timer not seeded")
	}
	d := newMB(t, "m3")
	if g, _ := d.GroupDetails(bg, M3GroupID); g.DisappearingTimer != 0 {
		t.Fatal("m3 timer set")
	}
}
