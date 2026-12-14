// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// pinUIBackend is the extension test backend with pins.
type pinUIBackend struct {
	*extBackend
	pmu   sync.Mutex
	pins  map[string][]model.PinnedMessage
	lists []string
}

func (b *pinUIBackend) SendTextWith(context.Context, string, string, model.SendOptions) (model.Message, error) {
	return model.Message{}, nil
}
func (b *pinUIBackend) React(context.Context, string, string, string) error    { return nil }
func (b *pinUIBackend) PinMessage(context.Context, string, string, bool) error { return nil }
func (b *pinUIBackend) ListPinned(_ context.Context, chatID string) ([]model.PinnedMessage, error) {
	b.pmu.Lock()
	defer b.pmu.Unlock()
	b.lists = append(b.lists, chatID)
	return slices.Clone(b.pins[chatID]), nil
}
func (b *pinUIBackend) DeleteForMe(context.Context, string, []string) error { return nil }
func (b *pinUIBackend) Revoke(context.Context, string, string) error        { return nil }
func (b *pinUIBackend) MessageInfoOf(context.Context, string, string) (model.MessageInfo, error) {
	return model.MessageInfo{}, nil
}

func (b *pinUIBackend) setPins(chatID string, p []model.PinnedMessage) {
	b.pmu.Lock()
	defer b.pmu.Unlock()
	b.pins[chatID] = p
}

func (b *pinUIBackend) listCount(chatID string) int {
	b.pmu.Lock()
	defer b.pmu.Unlock()
	n := 0
	for _, id := range b.lists {
		if id == chatID {
			n++
		}
	}
	return n
}

func pinBannerOf(u *ui) *pinBanner {
	for _, b := range u.chatView.banners {
		if pb, ok := b.(*pinBanner); ok {
			return pb
		}
	}
	return nil
}

func TestPinBanner(t *testing.T) {
	isolateExtensions(t)
	registerPinExtensions()
	b := &pinUIBackend{extBackend: newExtBackend(), pins: map[string][]model.PinnedMessage{}}
	b.msgs["grp@g.us"] = mkMsgs("grp@g.us", 10, extT0.Add(-2*time.Hour), "gr")
	var pb *pinBanner
	var pins []model.PinnedMessage
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("grp@g.us"),
		uiStep{"hidden without pins", func(u *ui) bool {
			pb = pinBannerOf(u)
			if pb == nil {
				failf("no pin banner")
				return true
			}
			if b.listCount("grp@g.us") == 0 {
				return false // the load is still running
			}
			if pb.root.Visible() {
				failf("banner shown without pins")
			}
			pins = []model.PinnedMessage{
				{MessageID: "gr0002", Text: "oldest"},
				{MessageID: "gone", Text: "not loadable"},
				{MessageID: "gr0008", Text: "newest\npin", Kind: model.KindText},
			}
			b.setPins("grp@g.us", pins)
			b.events <- model.Event{Type: model.EventPinsChanged, ChatID: "grp@g.us"}
			return true
		}},
		uiStep{"shown on EventPinsChanged", func(u *ui) bool { return pb.root.Visible() }},
		uiStep{"text and count", func(u *ui) bool {
			if pb.text.Text() != "newest pin" || pb.count.Text() != "3" || !pb.count.Visible() {
				failf("banner %q count %q", pb.text.Text(), pb.count.Text())
			}
			if ids := pinnedIDs(u.c.host(), "grp@g.us"); !ids["gr0002"] || !ids["gone"] || len(ids) != 3 {
				failf("pinned IDs %v", ids)
			}
			pb.root.Emit("clicked") // newest first
			return true
		}},
		uiStep{"jumped to newest", func(u *ui) bool { return u.chatView.Highlighted() == "m_gr0008" }},
		uiStep{"next pin is not loadable", func(u *ui) bool {
			pb.root.Emit("clicked")
			return true
		}},
		uiStep{"toast", func(u *ui) bool { return u.toastLabel.Text() == "Message not available" }},
		uiStep{"third click: oldest", func(u *ui) bool {
			pb.root.Emit("clicked")
			return true
		}},
		uiStep{"jumped to oldest", func(u *ui) bool { return u.chatView.Highlighted() == "m_gr0002" }},
		uiStep{"switch chat", func(u *ui) bool {
			n := b.listCount("grp@g.us")
			u.sidebar.Select("alice@s.whatsapp.net")
			if pb.root.Visible() || pb.chat != "alice@s.whatsapp.net" {
				failf("banner kept for another chat")
			}
			b.setPins("grp@g.us", pins[2:])
			// A change in a chat that is not open only invalidates it.
			b.events <- model.Event{Type: model.EventPinsChanged, ChatID: "grp@g.us"}
			u.sidebar.Select("grp@g.us")
			if pb.cycle != 0 {
				failf("cycle not restarted")
			}
			if b.listCount("grp@g.us") > n+1 {
				failf("closed chat reloaded on EventPinsChanged")
			}
			return true
		}},
		uiStep{"reloaded on reopen", func(u *ui) bool { return pb.root.Visible() && !pb.count.Visible() }},
		uiStep{"one pin", func(u *ui) bool {
			if pb.text.Text() != "newest pin" {
				failf("banner %q", pb.text.Text())
			}
			b.setPins("grp@g.us", nil)
			b.events <- model.Event{Type: model.EventPinsChanged, ChatID: "grp@g.us"}
			return true
		}},
		uiStep{"hidden after the last unpin", func(u *ui) bool { return !pb.root.Visible() }},
		uiStep{"logout hides", func(u *ui) bool {
			u.chatView.Close()
			if pb.root.Visible() || pb.chat != "" {
				failf("banner after close")
			}
			pb.activate() // no chat: nothing happens
			return true
		}},
		uiStep{"hiding the window (close to tray) keeps the banners", func(u *ui) bool {
			h := u.c.host()
			u.window.SetVisible(false)
			if len(pinBanners[h]) == 0 {
				failf("banners dropped when the window was hidden")
			}
			u.window.SetVisible(true)
			return true
		}},
		uiStep{"a closed window drops its banners", func(u *ui) bool {
			h := u.c.host()
			u.window.Unrealize()
			if _, ok := pinBanners[h]; ok {
				failf("banners kept after the window was unrealized")
			}
			return true
		}},
	)...)
}

func TestPinNoticeRow(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerPinExtensions()
	c := testRowContext()
	var toasts []string
	c.Toast = func(s string) { toasts = append(toasts, s) }
	w := newTimelineRow(c)

	notice := model.Message{ID: "n1", ChatID: "g@g.us", Kind: model.KindPinNotice, FromMe: true, ReplyToID: "target", At: extT0}
	w.bind(msgRow(notice), true)
	btn, ok := w.system.FirstChild().(*gtk.Button)
	if !ok || !w.system.Visible() {
		t.Fatalf("notice child %T", w.system.FirstChild())
	}
	if !btn.HasCSSClass("pin-notice") || !btn.HasCSSClass("system-pill") {
		t.Fatal("notice classes")
	}
	if got := btn.Child().(*gtk.Label).Text(); got != "You pinned a message" {
		t.Fatalf("own notice %q", got)
	}
	// A lone row has no chat view: the jump reports "not available".
	btn.Emit("clicked")
	if !slices.Equal(toasts, []string{"Message not available"}) {
		t.Fatalf("toasts %v", toasts)
	}

	other := model.Message{ID: "n2", ChatID: "g@g.us", Kind: model.KindPinNotice, SenderID: "911@s.whatsapp.net",
		SenderName: "Kavya", ReplyToID: "target", At: extT0}
	w.bind(msgRow(other), true)
	if got := w.system.FirstChild().(*gtk.Button).Child().(*gtk.Label).Text(); got != "Kavya pinned a message" {
		t.Fatalf("other notice %q", got)
	}
	// Without a target: a plain label, not clickable.
	plain := other
	plain.ID, plain.ReplyToID, plain.SenderName = "n3", "", ""
	w.bind(msgRow(plain), true)
	l, ok := w.system.FirstChild().(*gtk.Label)
	if !ok || l.Text() != "+911 pinned a message" || !l.HasCSSClass("pin-notice") {
		t.Fatalf("plain notice %T", w.system.FirstChild())
	}
	// A revoked notice keeps a bubble (C3 rule); a normal message has no pill.
	w.bind(msgRow(model.Message{ID: "x", ChatID: "g@g.us", Text: "hi", At: extT0}), true)
	if w.system.Visible() {
		t.Fatal("pill on a normal message")
	}
}

// The notice click in a full UI jumps to the pinned message.
func TestPinNoticeJumpGTK(t *testing.T) {
	isolateExtensions(t)
	registerPinExtensions()
	b := &pinUIBackend{extBackend: newExtBackend(), pins: map[string][]model.PinnedMessage{}}
	msgs := mkMsgs("grp@g.us", 6, extT0.Add(-2*time.Hour), "gr")
	msgs = append(msgs, model.Message{ID: "notice", ChatID: "grp@g.us", Kind: model.KindPinNotice, FromMe: true,
		SenderID: "me@s.whatsapp.net", ReplyToID: "gr0001", At: extT0.Add(-time.Hour), Status: model.StatusRead})
	b.msgs["grp@g.us"] = msgs
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("grp@g.us"),
		uiStep{"click notice", func(u *ui) bool {
			w := u.chatView.bound["m_notice"]
			if w == nil {
				return false
			}
			btn, ok := w.system.FirstChild().(*gtk.Button)
			if !ok {
				failf("notice is %T", w.system.FirstChild())
				return true
			}
			btn.Emit("clicked")
			return true
		}},
		uiStep{"jumped", func(u *ui) bool { return u.chatView.Highlighted() == "m_gr0001" }},
	)...)
}

func TestPinShotIDsMatchFake(t *testing.T) {
	if m3ShotGroupID != fake.M3GroupID || m3ShotDirectID != fake.M3DirectID {
		t.Fatal("screenshot fixture IDs drifted from the fake")
	}
	if !strings.HasSuffix(m3ShotGroupID, "@g.us") {
		t.Fatal("group ID")
	}
}

// The m3-pins and m3-linkpreview screenshot actions finish on the m3 fake.
func TestM3ShotActions(t *testing.T) {
	isolateExtensions(t)
	registerPinExtensions()
	registerLinkPreviewExtensions()
	b, err := fake.New(fake.Options{Scenario: "m3", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	var errs []error
	finished := 0
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"m3-pins", func(u *ui) bool {
			extensions.shots["m3-pins"](u.c.host(), func(err error) { errs = append(errs, err); finished++ })
			return true
		}},
		uiStep{"pins done", func(u *ui) bool { return finished == 1 }},
		uiStep{"banner", func(u *ui) bool {
			pb := pinBannerOf(u)
			if pb == nil || !pb.root.Visible() || pb.count.Text() != "2" {
				failf("m3 pins banner")
			}
			extensions.shots["m3-linkpreview"](u.c.host(), func(err error) { errs = append(errs, err); finished++ })
			return true
		}},
		uiStep{"link done", func(u *ui) bool { return finished == 2 }},
		uiStep{"posters", func(u *ui) bool {
			if errs[0] != nil || errs[1] != nil {
				failf("shot errors %v", errs)
			}
			if u.chatView.ChatID() != fake.M3DirectID {
				failf("chat %q", u.chatView.ChatID())
			}
			return true
		}},
	)...)
}
