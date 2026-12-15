// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

// M3 integration (T12): display tests.

const lateJID = "4477001@s.whatsapp.net"

// A name that resolves after the rows were bound reaches the quote part
// and the pin notice pill (names generation in BubbleBinding / system rows).
func TestLateNamesReachQuoteAndNotice(t *testing.T) {
	isolateExtensions(t)
	registerQuoteExtensions()
	registerPinExtensions()
	b := newExtBackend()
	b.names[lateJID] = "Late Larry"
	const g = "grp@g.us"
	msgs := mkMsgs(g, 4, extT0.Add(-3*time.Hour), "gq")
	msgs = append(msgs,
		model.Message{ID: "notice", ChatID: g, Kind: model.KindPinNotice, SenderID: lateJID,
			ReplyToID: "gq0001", At: extT0.Add(-2 * time.Hour), Status: model.StatusRead},
		model.Message{ID: "reply", ChatID: g, Kind: model.KindText, Text: "agreed", FromMe: true, SenderID: "me@s.whatsapp.net",
			ReplyToID: "gone", At: extT0.Add(-time.Hour), Status: model.StatusRead,
			Quote: &model.Quote{MessageID: "gone", SenderID: lateJID, Kind: model.KindText, Text: "old words"}},
	)
	b.msgs[g] = msgs
	noticeText := func(u *ui) string {
		w := u.chatView.bound["m_notice"]
		if w == nil || w.system == nil {
			return ""
		}
		switch c := w.system.FirstChild().(type) {
		case *gtk.Button:
			if l, ok := c.Child().(*gtk.Label); ok {
				return l.Text()
			}
		case *gtk.Label:
			return c.Text()
		}
		return ""
	}
	quoteName := func(u *ui) string {
		w := u.chatView.bound["m_reply"]
		if w == nil || w.parts == nil || w.parts.slots[SlotQuote] == nil {
			return ""
		}
		p, ok := w.parts.slots[SlotQuote].parts["quote"].(*quotePart)
		if !ok {
			return ""
		}
		return p.view.name.Text()
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(g),
		uiStep{"names resolved", func(u *ui) bool {
			return noticeText(u) == "Late Larry pinned a message" && quoteName(u) == "Late Larry"
		}},
	)...)
}

// The chat list shows mentions in previews by name: a direct chat's name
// at once, a contact looked up later once it arrives.
func TestChatListPreviewMentionNames(t *testing.T) {
	isolateExtensions(t)
	b := newExtBackend()
	b.names[lateJID] = "Late Larry"
	text := "@4477001 meet @alice"
	for i := range b.chats {
		if b.chats[i].ID == "grp@g.us" {
			b.chats[i].LastMessage, b.chats[i].LastSender = text, "Kavya"
			b.chats[i].LastEntities = []model.Entity{
				{Type: textfmt.Mention, Offset: 0, Length: 8, Data: lateJID},
				{Type: textfmt.Mention, Offset: 14, Length: 6, Data: "alice@s.whatsapp.net"},
			}
		}
	}
	preview := func(u *ui) string {
		for _, r := range u.sidebar.rows {
			if r.id == "grp@g.us" {
				return r.preview.Text()
			}
		}
		return ""
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"names in preview", func(u *ui) bool {
			return preview(u) == "Kavya: @Late Larry meet @Alice"
		}},
	)...)
}

type selfMentionBackend struct {
	*extBackend
	profile model.Profile
}

func (b *selfMentionBackend) Self(context.Context) (model.Profile, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.profile, nil
}

func TestOwnMentionProfileName(t *testing.T) {
	isolateExtensions(t)
	const group = "grp@g.us"
	b := &selfMentionBackend{newExtBackend(), model.Profile{JID: "123@s.whatsapp.net", LID: "456@lid", Name: "Sam Lee"}}
	m := model.Message{ID: "ping", ChatID: group, SenderID: lateJID, Kind: model.KindText, At: extT0,
		Text: "@123 @456", Entities: []model.Entity{
			{Type: textfmt.Mention, Offset: 0, Length: 4, Data: "123:2@s.whatsapp.net"},
			{Type: textfmt.Mention, Offset: 5, Length: 4, Data: "456@lid"},
		}}
	b.msgs[group] = []model.Message{m}
	b.names["456@lid"] = "Old contact"
	shown := func(u *ui, name string) bool {
		row := u.chatView.bound["m_ping"]
		preview, ok := u.sidebar.mentionName("456@lid")
		return ok && preview == name && row != nil && row.text.Text() == "@"+name+" @"+name
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded, stepOpen(group),
		uiStep{"profile name in both mentions", func(u *ui) bool {
			if !shown(u, "Sam Lee") {
				return false
			}
			b.mu.Lock()
			b.profile.Name = "Sam"
			b.mu.Unlock()
			u.sidebar.RefreshAvatar("123@s.whatsapp.net")
			return true
		}},
		uiStep{"renamed without switching chats", func(u *ui) bool { return shown(u, "Sam") }},
	)...)
}

// lockBackend adds a model.Blocker and a model.GroupService.
type lockBackend struct {
	*extBackend
	lmu     sync.Mutex
	blocked map[string]bool
	groups  map[string]model.GroupInfo
	gerr    error
}

func (b *lockBackend) IsBlocked(_ context.Context, jid string) (bool, error) {
	b.lmu.Lock()
	defer b.lmu.Unlock()
	return b.blocked[jid], nil
}
func (b *lockBackend) SetBlocked(context.Context, string, bool) error { return nil }
func (b *lockBackend) ReportChat(context.Context, string) error       { return model.ErrUnsupported }
func (b *lockBackend) GroupDetails(_ context.Context, id string) (model.GroupInfo, error) {
	b.lmu.Lock()
	defer b.lmu.Unlock()
	return b.groups[id], b.gerr
}

func (b *lockBackend) setGroups(info model.GroupInfo, err error) {
	b.lmu.Lock()
	defer b.lmu.Unlock()
	b.groups[info.JID], b.gerr = info, err
}
func (b *lockBackend) LeaveGroup(context.Context, string) error { return nil }

// The composer is disabled, with the reason above it, for a blocked
// contact and a group we left, and works again when that changes.
func TestSendLockGTK(t *testing.T) {
	isolateExtensions(t)
	registerSendLock()
	b := &lockBackend{extBackend: newExtBackend(),
		blocked: map[string]bool{"alice@s.whatsapp.net": true},
		groups:  map[string]model.GroupInfo{"grp@g.us": {JID: "grp@g.us"}}} // not a member
	state := func(u *ui) (bool, string) {
		l := sendLockOf(u.c.host())
		if l == nil {
			return false, "?"
		}
		text := ""
		if l.label.Visible() {
			text = l.label.Text()
		}
		return u.c.host().composerLocked(), text
	}
	is := func(locked bool, text string) func(u *ui) bool {
		return func(u *ui) bool {
			l, tx := state(u)
			row := u.chatView.input.row
			return l == locked && tx == text && row.Sensitive() == !locked && row.Visible() == !locked
		}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("alice@s.whatsapp.net"),
		uiStep{"blocked", is(true, sendLockText(lockBlocked))},
		uiStep{"submit refused", func(u *ui) bool {
			u.chatView.input.setText("hello")
			u.chatView.input.submit()
			return u.chatView.input.text() == "hello"
		}},
		uiStep{"unblock", func(u *ui) bool {
			b.events <- model.Event{Type: model.EventBlockChanged, JID: "alice@s.whatsapp.net", Enabled: false}
			return true
		}},
		uiStep{"unblocked", is(false, "")},
		stepOpen("grp@g.us"),
		uiStep{"left", is(true, sendLockText(lockLeft))},
		uiStep{"rejoined", func(u *ui) bool {
			b.events <- model.Event{Type: model.EventGroupUpdate, ChatID: "grp@g.us",
				Group: &model.GroupInfo{JID: "grp@g.us", SelfIsMember: true, Announce: true}}
			return true
		}},
		uiStep{"admins only", is(true, sendLockText(lockAdminsOnly))},
		uiStep{"promoted", func(u *ui) bool {
			b.events <- model.Event{Type: model.EventGroupUpdate, ChatID: "grp@g.us",
				Group: &model.GroupInfo{JID: "grp@g.us", SelfIsMember: true, Announce: true, SelfIsAdmin: true}}
			return true
		}},
		uiStep{"admin can send", is(false, "")},
		stepOpen("bob@s.whatsapp.net"),
		uiStep{"bob writable", is(false, "")},
		// Offline lookup: enabled, retried when the connection is back.
		uiStep{"offline", func(u *ui) bool {
			b.setGroups(model.GroupInfo{JID: "grp@g.us"}, fmt.Errorf("x: %w", model.ErrOffline))
			return true
		}},
		stepOpen("grp@g.us"),
		uiStep{"lookup failed", func(u *ui) bool { l := sendLockOf(u.c.host()); return l != nil && l.failed }},
		uiStep{"enabled while unknown", is(false, "")},
		uiStep{"reconnect", func(u *ui) bool {
			b.setGroups(model.GroupInfo{JID: "grp@g.us"}, nil) // not a member
			b.events <- model.Event{Type: model.EventStatus, Status: model.LoginConnected}
			return true
		}},
		uiStep{"retried: left", is(true, sendLockText(lockLeft))},
		// The server no longer knows the group: left.
		stepOpen("bob@s.whatsapp.net"),
		uiStep{"not found", func(u *ui) bool {
			b.setGroups(model.GroupInfo{JID: "grp@g.us", SelfIsMember: true}, fmt.Errorf("x: %w", model.ErrNotFound))
			return true
		}},
		stepOpen("grp@g.us"),
		uiStep{"gone: left", is(true, sendLockText(lockLeft))},
	)...)
}

// A jump that a newer jump supersedes (from another caller: pin banner vs
// quote) shows no "Message not available"; the newer one completes.
func TestSupersededJumpNoToast(t *testing.T) {
	isolateExtensions(t)
	b := newExtBackend()
	const a = "alice@s.whatsapp.net"
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(a),
		uiStep{"two jumps", func(u *ui) bool {
			h := u.c.host()
			jumpToPinned(h, a, "never-stored") // pages back, then superseded
			jumpOrToast(h, a, "al0000")        // the oldest message: found
			return true
		}},
		uiStep{"second found", func(u *ui) bool { return u.chatView.Highlighted() == "m_al0000" }},
		uiStep{"no toast", func(u *ui) bool {
			if u.toastLabel.Text() == "Message not available" {
				failf("superseded jump toasted")
			}
			return true
		}},
		uiStep{"lone not found", func(u *ui) bool {
			jumpOrToast(u.c.host(), a, "never-stored")
			return true
		}},
		uiStep{"toast", func(u *ui) bool { return u.toastLabel.Text() == "Message not available" }},
	)...)
}

// Our phone changes our reaction while our own React call is in flight:
// once the call finished, the newer (by time) phone change shows; an
// untimed stale echo never does.
func TestPhoneReactionDuringInFlightCall(t *testing.T) {
	isolateExtensions(t)
	memoryEmojiState(t)
	registerReactions()
	registerReactionPills()
	stubPopups(t)
	b := &reactUIBackend{extBackend: newExtBackend(), gate: make(chan struct{})}
	ev := func(emoji string, at time.Time) model.Event {
		return model.Event{Type: model.EventReaction, ChatID: reactChat, MessageIDs: []string{reactMsg},
			SenderID: "me@s.whatsapp.net", Emoji: emoji, At: at}
	}
	mineNow := func(u *ui) string {
		m, _ := u.c.Host().Message(reactChat, reactMsg)
		return view.MyReaction(m.Reactions)
	}
	t1 := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(reactChat),
		uiStep{"react, phone changes it meanwhile", func(u *ui) bool {
			h := u.c.Host()
			sendReaction(h, reactChat, reactMsg, "😂")
			dispatchEvent(extensions, h, ev("😂", t1))                  // our call's echo
			dispatchEvent(extensions, h, ev("🔥", t1.Add(time.Second))) // the phone, later
			dispatchEvent(extensions, h, ev("👍", time.Time{}))         // untimed: unordered
			dispatchEvent(extensions, h, ev("😮", t1.Add(-time.Hour)))  // older than the stash
			if mineNow(u) != "😂" {
				failf("echo applied while in flight: %q", mineNow(u))
			}
			close(b.gate)
			return true
		}},
		uiStep{"phone change shows after the call", func(u *ui) bool {
			return !reactInFlight(u.c.Host(), reactChat, reactMsg) && mineNow(u) == "🔥"
		}},
	)...)
}

// A reaction that fails because we are offline says so.
func TestReactOfflineToast(t *testing.T) {
	isolateExtensions(t)
	memoryEmojiState(t)
	registerReactions()
	registerReactionPills()
	stubPopups(t)
	b := &reactUIBackend{extBackend: newExtBackend(), err: fmt.Errorf("react: %w", model.ErrOffline)}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(reactChat),
		uiStep{"react", func(u *ui) bool {
			sendReaction(u.c.Host(), reactChat, reactMsg, "👍")
			return true
		}},
		uiStep{"offline toast", func(u *ui) bool { return u.toastLabel.Text() == i18n.T(settingsErrOffline) }},
	)...)
}

// countPart counts its Bind and Unbind calls.
type countPart struct {
	root          *gtk.Label
	binds, unbind *int
}

func (p *countPart) Root() gtk.Widgetter         { return p.root }
func (p *countPart) Bind(b BubbleBinding) bool   { *p.binds++; return true }
func (p *countPart) Unbind()                     { *p.unbind++ }
func newCountPart(binds, unbind *int) BubblePart { return &countPart{gtk.NewLabel("x"), binds, unbind} }

// A names change rebinds only the parts that show names (UsesNames): an
// image or link-preview part keeps its binding (no re-decode, no restarted
// download).
func TestNamesRebindOnlyNameParts(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	var nameBinds, nameUnbinds, imgBinds, imgUnbinds int
	registerBubblePart(BubblePartSpec{ID: "names", Slot: SlotQuote, UsesNames: true,
		New: func(*Host) BubblePart { return newCountPart(&nameBinds, &nameUnbinds) }})
	registerBubblePart(BubblePartSpec{ID: "image", Slot: SlotBelowText,
		New: func(*Host) BubblePart { return newCountPart(&imgBinds, &imgUnbinds) }})
	h := testRowContext().host()
	rp := newRowParts(h, extensions)
	bubble := gtk.NewBox(gtk.OrientationVertical, 0)
	b := BubbleBinding{Host: h, Chat: model.Chat{ID: "g@g.us"}, Msg: model.Message{ID: "m", ChatID: "g@g.us", Text: "x"}}
	rp.bind(bubble, b)
	rp.bind(bubble, b) // unchanged: nothing
	b.Names++
	rp.bind(bubble, b) // names changed: only the names part
	rp.bind(bubble, b)
	if nameBinds != 2 || nameUnbinds != 1 || imgBinds != 1 || imgUnbinds != 0 {
		t.Fatalf("names %d/%d, image %d/%d", nameBinds, nameUnbinds, imgBinds, imgUnbinds)
	}
	// A real message change still rebinds everything.
	b.Msg.Text = "y"
	rp.bind(bubble, b)
	if nameBinds != 3 || imgBinds != 2 {
		t.Fatalf("message change: names %d, image %d", nameBinds, imgBinds)
	}
}
