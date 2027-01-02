package view

import (
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestRevokeWindowConstant(t *testing.T) {
	if RevokeWindow != 60*time.Hour {
		t.Fatal("window")
	}
}

func TestCanRevoke(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	own := model.Message{ID: "1", FromMe: true, At: now.Add(-(RevokeWindow - time.Second)), Status: model.StatusSent}
	grp := model.Chat{Kind: model.ChatGroup}
	dir := model.Chat{Kind: model.ChatDirect}
	cases := []struct {
		name  string
		m     model.Message
		chat  model.Chat
		admin bool
		want  bool
	}{
		{"own 59:59:59", own, dir, false, true},
		{"own 60:00:01", func() model.Message { m := own; m.At = now.Add(-RevokeWindow - time.Second); return m }(), dir, false, false},
		{"own exactly 60h", func() model.Message { m := own; m.At = now.Add(-RevokeWindow); return m }(), dir, false, false},
		{"future clock skew", func() model.Message { m := own; m.At = now.Add(time.Hour); return m }(), dir, false, true},
		{"others non-admin group", func() model.Message { m := own; m.FromMe = false; return m }(), grp, false, false},
		{"others admin group", func() model.Message { m := own; m.FromMe = false; return m }(), grp, true, true},
		{"others admin direct", func() model.Message { m := own; m.FromMe = false; return m }(), dir, true, false},
		{"others admin community", func() model.Message { m := own; m.FromMe = false; return m }(), model.Chat{Kind: model.ChatCommunity}, true, false},
		{"deleted flag", func() model.Message { m := own; m.Deleted = true; return m }(), dir, false, false},
		{"deleted kind", func() model.Message { m := own; m.Kind = model.KindDeleted; return m }(), dir, false, false},
		{"notice", func() model.Message { m := own; m.Kind = model.KindPinNotice; return m }(), dir, false, false},
		{"pending", func() model.Message { m := own; m.Status = model.StatusPending; return m }(), dir, false, false},
		{"failed", func() model.Message { m := own; m.Status = model.StatusFailed; return m }(), dir, false, false},
		{"read", func() model.Message { m := own; m.Status = model.StatusRead; return m }(), dir, false, true},
	}
	for _, c := range cases {
		if got := CanRevoke(c.m, c.chat, c.admin, now); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestCanReplyReactPinInfo(t *testing.T) {
	ok := model.Message{ID: "1", Status: model.StatusRead}
	with := func(f func(*model.Message)) model.Message { m := ok; f(&m); return m }
	kinds := []model.ChatKind{model.ChatDirect, model.ChatGroup, model.ChatCommunity, model.ChatNewsletter, model.ChatBroadcast}
	type row struct {
		name                       string
		m                          model.Message
		kind                       model.ChatKind
		reply, react, pin, infoOwn bool
	}
	rows := []row{}
	for _, k := range kinds {
		rp := k == model.ChatDirect || k == model.ChatGroup
		rows = append(rows, row{"normal", ok, k, rp, rp, rp, false})
	}
	rows = append(rows,
		row{"deleted", with(func(m *model.Message) { m.Deleted = true }), model.ChatDirect, false, false, false, false},
		row{"deleted kind", with(func(m *model.Message) { m.Kind = model.KindDeleted }), model.ChatDirect, false, false, false, false},
		row{"notice", with(func(m *model.Message) { m.Kind = model.KindPinNotice }), model.ChatGroup, false, false, false, false},
		row{"pending", with(func(m *model.Message) { m.Status, m.FromMe = model.StatusPending, true }), model.ChatDirect, false, false, false, false},
		row{"failed", with(func(m *model.Message) { m.Status, m.FromMe = model.StatusFailed, true }), model.ChatDirect, false, false, false, false},
		// Incoming messages carry no send state: a history import with an
		// unset (failed/pending) status is still a normal message.
		row{"incoming failed", with(func(m *model.Message) { m.Status = model.StatusFailed }), model.ChatDirect, true, true, true, false},
		row{"incoming pending", with(func(m *model.Message) { m.Status = model.StatusPending }), model.ChatGroup, true, true, true, false},
		row{"unsupported", with(func(m *model.Message) { m.Kind = model.KindUnsupported }), model.ChatDirect, true, false, true, false},
	)
	for _, r := range rows {
		c := model.Chat{Kind: r.kind}
		if CanReply(r.m, c, false) != r.reply || CanReact(r.m, c, SendLockNone) != r.react || CanPin(r.m, c, false) != r.pin {
			t.Errorf("%s kind %d: reply=%v react=%v pin=%v", r.name, r.kind, CanReply(r.m, c, false), CanReact(r.m, c, SendLockNone), CanPin(r.m, c, false))
		}
		if CanReply(r.m, c, true) {
			t.Errorf("%s kind %d: reply offered in a send-locked chat", r.name, r.kind)
		}
		if CanPin(r.m, c, true) {
			t.Errorf("%s kind %d: pin offered in a send-locked chat", r.name, r.kind)
		}
		own := r.m
		own.FromMe = true
		wantInfo := r.name == "normal" || r.name == "unsupported"
		if CanInfo(own) != wantInfo {
			t.Errorf("%s: info %v", r.name, CanInfo(own))
		}
		if CanInfo(r.m) {
			t.Errorf("%s: info for incoming", r.name)
		}
	}
}

// A send-locked chat (admins-only group, left group, blocked contact)
// offers no Reply: the composer cannot send it.
func TestCanReplyLocked(t *testing.T) {
	m := model.Message{ID: "1", Kind: model.KindText, Status: model.StatusRead}
	for _, chat := range []model.Chat{
		{Kind: model.ChatGroup},
		{Kind: model.ChatGroup, IsDefaultSub: true, ParentJID: "p@g.us"},
		{Kind: model.ChatDirect},
	} {
		if !CanReply(m, chat, false) {
			t.Errorf("%+v: reply hidden when unlocked", chat)
		}
		if CanReply(m, chat, true) {
			t.Errorf("%+v: reply offered when locked", chat)
		}
	}
}

// A send-locked chat offers no Pin/Unpin (whatsmeow refuses a pin from a
// non-admin in an admins-only group; a left group or blocked contact
// cannot take it either) and no Edit (an edit is a protocol message,
// refused the same way).
func TestCanPinEditLocked(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	m := model.Message{ID: "1", Kind: model.KindText, Text: "hi", Status: model.StatusRead, At: now.Add(-time.Minute)}
	own := m
	own.FromMe = true
	for _, chat := range []model.Chat{
		{Kind: model.ChatGroup},
		{Kind: model.ChatGroup, IsDefaultSub: true, ParentJID: "p@g.us"},
		{Kind: model.ChatDirect},
	} {
		if !CanPin(m, chat, false) || !CanEdit(own, chat, false, now) {
			t.Errorf("%+v: pin/edit hidden when unlocked", chat)
		}
		if CanPin(m, chat, true) || CanPin(own, chat, true) {
			t.Errorf("%+v: pin offered when locked", chat)
		}
		if CanEdit(own, chat, true, now) {
			t.Errorf("%+v: edit offered when locked", chat)
		}
	}
}

// Reactions do not depend on the send lock: members react to posts in a
// community's announcement group where only admins send, and WhatsApp
// lets reactions through admins-only groups.
func TestCanReactInLockedAnnouncement(t *testing.T) {
	m := model.Message{ID: "1", SenderID: "a@s.whatsapp.net", Kind: model.KindText, Status: model.StatusRead}
	announce := model.Chat{ID: "ann@g.us", Kind: model.ChatGroup, IsDefaultSub: true, ParentJID: "p@g.us"}
	if CanReply(m, announce, true) || !CanReact(m, announce, SendLockAdminsOnly) {
		t.Fatalf("announcement: reply=%v react=%v", CanReply(m, announce, true), CanReact(m, announce, SendLockAdminsOnly))
	}
	own := m
	own.FromMe = true
	if !CanReact(own, announce, SendLockAdminsOnly) {
		t.Fatal("own post not reactable")
	}
	// Still no reactions where there were none.
	for _, k := range []model.ChatKind{model.ChatCommunity, model.ChatNewsletter, model.ChatBroadcast} {
		if CanReact(m, model.Chat{Kind: k}, SendLockNone) {
			t.Errorf("kind %d reactable", k)
		}
	}
	for name, bad := range map[string]model.Message{
		"deleted":     {ID: "1", Deleted: true},
		"unsupported": {ID: "1", Kind: model.KindUnsupported},
		"notice":      {ID: "1", Kind: model.KindPinNotice},
		"unsent":      {ID: "1", FromMe: true, Status: model.StatusPending},
	} {
		if CanReact(bad, announce, SendLockNone) {
			t.Errorf("%s reactable", name)
		}
	}
}

// Reactions follow the send lock's reason: an admins-only group (or
// community announcement group) keeps them, while a group we left and a
// contact we blocked cannot take them (WhatsApp refuses those sends).
func TestCanReactByLockReason(t *testing.T) {
	m := model.Message{ID: "1", SenderID: "a@s.whatsapp.net", Kind: model.KindText, Status: model.StatusRead}
	own := m
	own.FromMe = true
	cases := []struct {
		lock SendLock
		chat model.Chat
		want bool
	}{
		{SendLockNone, model.Chat{Kind: model.ChatGroup}, true},
		{SendLockNone, model.Chat{Kind: model.ChatDirect}, true},
		{SendLockAdminsOnly, model.Chat{Kind: model.ChatGroup}, true},
		{SendLockAdminsOnly, model.Chat{Kind: model.ChatGroup, IsDefaultSub: true, ParentJID: "p@g.us"}, true},
		{SendLockLeft, model.Chat{Kind: model.ChatGroup}, false},
		{SendLockLeft, model.Chat{Kind: model.ChatGroup, IsDefaultSub: true, ParentJID: "p@g.us"}, false},
		{SendLockBlocked, model.Chat{Kind: model.ChatDirect}, false},
		{SendLock(99), model.Chat{Kind: model.ChatGroup}, true}, // unknown reasons do not hide
	}
	for _, c := range cases {
		if got := CanReact(m, c.chat, c.lock); got != c.want {
			t.Errorf("lock %d chat %+v: react %v", c.lock, c.chat, got)
		}
		if got := CanReact(own, c.chat, c.lock); got != c.want {
			t.Errorf("lock %d chat %+v: own react %v", c.lock, c.chat, got)
		}
	}
	// The reason never brings reactions to chats without them.
	if CanReact(m, model.Chat{Kind: model.ChatNewsletter}, SendLockAdminsOnly) {
		t.Fatal("newsletter reactable")
	}
}

func TestPinNoticeText(t *testing.T) {
	if PinNoticeText(model.Message{}, true, "Amy") != "You pinned a message" {
		t.Fatal("self")
	}
	if PinNoticeText(model.Message{FromMe: true}, false, "") != "You pinned a message" {
		t.Fatal("fromMe")
	}
	if got := PinNoticeText(model.Message{}, false, " Amy\nB "); got != "Amy B pinned a message" {
		t.Fatalf("%q", got)
	}
	if got := PinNoticeText(model.Message{}, false, "  "); got != "Someone pinned a message" {
		t.Fatalf("%q", got)
	}
	// A name made only of bidi controls isolates to empty -> generic label,
	// never a leading-space " pinned a message".
	if got := PinNoticeText(model.Message{}, false, "\u202e\u2066\u2069"); got != "Someone pinned a message" {
		t.Fatalf("bidi-only name: %q", got)
	}
	got := PinNoticeText(model.Message{}, false, strings.Repeat("é", 500)+"\xff")
	if !strings.HasSuffix(got, "… pinned a message") || len(got) > maxNoticeName+40 {
		t.Fatalf("long: %d", len(got))
	}
	if !strings.HasPrefix(got, "é") || strings.ContainsRune(got, 0xFFFD) {
		t.Fatalf("cut on rune boundary: %q", got)
	}
}

func TestPinnedPreview(t *testing.T) {
	cases := []struct {
		p    model.PinnedMessage
		want string
	}{
		{model.PinnedMessage{Text: "hi"}, "hi"},
		{model.PinnedMessage{}, "Pinned message"},
		{model.PinnedMessage{Text: "  "}, "Pinned message"},
		{model.PinnedMessage{Kind: model.KindImage}, "📷 Photo"},
		{model.PinnedMessage{Kind: model.KindImage, Text: "cap"}, "cap"},
		{model.PinnedMessage{Kind: model.KindPoll, Text: "Q?"}, "📊 Q?"},
		{model.PinnedMessage{Kind: model.KindDeleted}, "This message was deleted"},
		{model.PinnedMessage{Kind: model.KindSticker}, "Sticker"},
	}
	for _, c := range cases {
		if got := PinnedPreview(c.p); got != c.want {
			t.Errorf("%+v: %q", c.p, got)
		}
	}
}

func TestInteractiveChat(t *testing.T) {
	for _, c := range []struct {
		chat model.Chat
		want bool
	}{
		{model.Chat{Kind: model.ChatDirect}, true},
		{model.Chat{Kind: model.ChatGroup}, true},
		{model.Chat{Kind: model.ChatGroup, IsDefaultSub: true}, true},
		{model.Chat{Kind: model.ChatGroup, IsParent: true}, false},
		{model.Chat{Kind: model.ChatCommunity}, false},
		{model.Chat{Kind: model.ChatNewsletter}, false},
		{model.Chat{Kind: model.ChatBroadcast, ID: "status@broadcast"}, false},
		{model.Chat{Kind: model.ChatBroadcast}, false},
	} {
		if got := InteractiveChat(c.chat); got != c.want {
			t.Errorf("%+v: %v, want %v", c.chat, got, c.want)
		}
	}
}
