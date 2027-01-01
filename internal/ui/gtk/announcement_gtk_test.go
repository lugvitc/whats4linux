// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func annRow(chat model.Chat) *timelineRow {
	w := newTimelineRow(testRowContext())
	w.chat = func() model.Chat { return chat }
	return w
}

var annChat = model.Chat{ID: "ann@g.us", Kind: model.ChatGroup, IsDefaultSub: true, ParentJID: "par@g.us", Name: "Announcements"}

// TestAnnouncementBubblesCentred: in a community's announcement group every
// bubble (received or ours) is centred, without the avatar column; a
// recycled row bound in an ordinary group goes back to the sides.
func TestAnnouncementBubblesCentred(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	w := annRow(annChat)
	in := model.Message{ID: "1", Kind: model.KindText, Text: "Welcome", SenderID: "a@s.whatsapp.net", SenderName: "Ann"}
	out := model.Message{ID: "2", Kind: model.KindText, Text: "Update", FromMe: true}
	for _, m := range []model.Message{in, out} {
		w.bind(msgRow(m), true)
		if w.content.HAlign() != gtk.AlignCenter {
			t.Fatalf("%s: halign %v", m.ID, w.content.HAlign())
		}
		if w.avatarSlot.Visible() {
			t.Fatalf("%s: avatar column shown", m.ID)
		}
		if w.bubble.MarginStart() != bubbleMargin || w.bubble.MarginEnd() != bubbleMargin {
			t.Fatalf("%s: margins %d %d", m.ID, w.bubble.MarginStart(), w.bubble.MarginEnd())
		}
		if !w.row.HasCSSClass("announcement") {
			t.Fatalf("%s: no announcement class", m.ID)
		}
	}
	// The same row in an ordinary group.
	grp := annChat
	grp.IsDefaultSub = false
	w.chat = func() model.Chat { return grp }
	w.bind(msgRow(in), true)
	if w.content.HAlign() != gtk.AlignStart || !w.avatarSlot.Visible() || w.row.HasCSSClass("announcement") {
		t.Fatal("ordinary group row kept the announcement layout")
	}
	if w.annHeader != nil && w.annHeader.Visible() {
		t.Fatal("ordinary group row kept the header")
	}
	w.bind(msgRow(out), true)
	if w.content.HAlign() != gtk.AlignEnd {
		t.Fatal("own message not on the end side")
	}
	// No chat (detached row): the ordinary layout.
	w.chat = nil
	w.bind(msgRow(in), true)
	if w.content.HAlign() != gtk.AlignStart {
		t.Fatal("detached row")
	}
}

func TestGroupSenderMatchesQuoteAfterContactLookup(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	w := annRow(groupChat)
	m := model.Message{ID: "1", SenderID: dadJID, SenderName: "Sam", Kind: model.KindText, Text: "hello"}
	r := msgRow(m)
	r.FirstInGroup = true
	names := map[string]string{}
	w.names = func(jid string) (string, bool) { name, ok := names[jid]; return name, ok }
	w.bind(r, true)
	if got := w.sender.Text(); got != "Sam" {
		t.Fatalf("before lookup: %q", got)
	}
	names[dadJID] = "Sam & Co\nTeam"
	w.bind(r, true)
	want := replyLabel(model.Quote{SenderID: dadJID}, w.names)
	if got := w.sender.Text(); got != "Sam & Co Team" || got != want {
		t.Fatalf("sender %q, quote %q", got, want)
	}
	w.chat = func() model.Chat { return annChat }
	w.bind(r, true)
	if got := w.annName.Text(); got != want {
		t.Fatalf("announcement %q, quote %q", got, want)
	}
	w.chat = func() model.Chat { return groupChat }
	m.ID, m.SenderID, m.SenderName = "2", momJID, "Alex"
	r = msgRow(m)
	r.FirstInGroup = true
	w.bind(r, true)
	if got := w.sender.Text(); got != "Alex" {
		t.Fatalf("recycled sender: %q", got)
	}
}

// TestAnnouncementSenderHeaderEveryBubble: each received announcement
// bubble starts with the sender's avatar and name, also inside a run
// (not only on its first bubble); our own bubbles have none, and the
// plain sender line stays hidden.
func TestAnnouncementSenderHeaderEveryBubble(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	w := annRow(annChat)
	header := func() (bool, string) {
		if w.annHeader == nil || !w.annHeader.Visible() {
			return false, ""
		}
		return true, w.annName.Text()
	}
	long := strings.Repeat("Very long admin name ", 20)
	cases := []struct {
		m          model.Message
		first      bool
		shown      bool
		name       string
		senderLine bool
	}{
		{model.Message{ID: "1", SenderID: "a@s.whatsapp.net", SenderName: "Ann"}, true, true, "Ann", false},
		{model.Message{ID: "2", SenderID: "a@s.whatsapp.net", SenderName: "Ann"}, false, true, "Ann", false},
		{model.Message{ID: "3", SenderID: "b@s.whatsapp.net", SenderName: "فاطمة 🎉"}, false, true, "فاطمة 🎉", false},
		{model.Message{ID: "4", SenderID: "c@s.whatsapp.net"}, true, true, "~ Unknown", false},
		{model.Message{ID: "5", SenderID: "d@s.whatsapp.net", SenderName: long}, false, true, strings.TrimSpace(long), false},
		{model.Message{ID: "6", FromMe: true}, true, false, "", false},
	}
	for _, c := range cases {
		c.m.Kind, c.m.Text = model.KindText, "post "+c.m.ID
		r := msgRow(c.m)
		r.FirstInGroup = c.first
		w.bind(r, true)
		shown, name := header()
		if shown != c.shown || name != c.name {
			t.Errorf("%s: header shown=%v name=%q, want %v %q", c.m.ID, shown, name, c.shown, c.name)
		}
		if w.sender.Visible() != c.senderLine {
			t.Errorf("%s: sender line visible", c.m.ID)
		}
		if c.shown && (w.annAvatar == nil || w.annAvatar.id != c.m.SenderID || !w.annAvatar.root.Visible()) {
			t.Errorf("%s: header avatar", c.m.ID)
		}
	}
	// The header is the bubble's first child, created once and reused.
	if w.bubble.FirstChild() == nil || !sameWidget(w.bubble.FirstChild(), w.annHeader) {
		t.Fatal("header not at the top of the bubble")
	}
	hdr := w.annHeader
	w.bind(msgRow(model.Message{ID: "7", Kind: model.KindText, Text: "x", SenderID: "a@s.whatsapp.net", SenderName: "Ann"}), true)
	if w.annHeader != hdr {
		t.Fatal("header rebuilt")
	}
	// The name is plain text: markup in a name is not interpreted.
	w.bind(msgRow(model.Message{ID: "8", Kind: model.KindText, Text: "x", SenderID: "e@s.whatsapp.net", SenderName: "<b>Boss</b>"}), true)
	if w.annName.Text() != "<b>Boss</b>" || w.annName.UseMarkup() {
		t.Fatalf("name %q markup=%v", w.annName.Text(), w.annName.UseMarkup())
	}
	if !w.annName.HasCSSClass("announcement-sender") || w.annName.Ellipsize() == 0 {
		t.Fatal("name label style")
	}
	// A separator in between and back: still the header.
	w.bind(view.Row{Kind: view.RowSeparator, Key: "d", Label: "Today"}, true)
	w.bind(msgRow(model.Message{ID: "9", Kind: model.KindText, Text: "x", SenderID: "a@s.whatsapp.net", SenderName: "Ann"}), true)
	if shown, _ := header(); !shown {
		t.Fatal("header lost after a separator")
	}
}

// announcementBackend serves annChat (an announcement group we may not
// post in) with a run of two posts by one admin and one by another.
func announcementBackend() *lockBackend {
	b := &lockBackend{extBackend: newExtBackend(),
		groups: map[string]model.GroupInfo{annChat.ID: {JID: annChat.ID, SelfIsMember: true, Announce: true, IsDefaultSub: true,
			Members: []model.Member{{JID: "y@s.whatsapp.net", IsAdmin: true}}}}}
	chat := annChat
	chat.LastAt = extT0.Add(time.Hour)
	b.chats = append(b.chats, chat)
	for i, name := range []string{"Zed Admin", "Zed Admin", "Yara Admin"} {
		b.msgs[annChat.ID] = append(b.msgs[annChat.ID], model.Message{
			ID: fmt.Sprintf("an%d", i), ChatID: annChat.ID, SenderID: strings.ToLower(name[:1]) + "@s.whatsapp.net",
			SenderName: name, At: extT0.Add(time.Duration(i) * time.Minute), Kind: model.KindText, Text: "post", Status: model.StatusRead,
		})
	}
	return b
}

const communityLockText = "Only community admins can send messages."

// TestAnnouncementTimelineGTK: opening an announcement group we cannot
// post in centres its bubbles, heads every received one with its sender
// and explains the lock.
func TestAnnouncementTimelineGTK(t *testing.T) {
	isolateExtensions(t)
	registerSendLock()
	runUISteps(t, announcementBackend(), Options{}, steps(
		stepLoaded,
		stepOpen(annChat.ID),
		uiStep{"lock text", func(u *ui) bool {
			l := sendLockOf(u.c.host())
			return l != nil && l.label.Visible() && l.label.Text() == communityLockText &&
				u.c.host().composerLocked() && !u.chatView.input.row.Visible()
		}},
		uiStep{"bubbles", func(u *ui) bool {
			for _, id := range []string{"an0", "an1", "an2"} {
				w := u.chatView.bound["m_"+id]
				if w == nil {
					return false
				}
				if w.content.HAlign() != gtk.AlignCenter || w.annHeader == nil || !w.annHeader.Visible() {
					failf("%s not an announcement bubble", id)
				}
			}
			if u.chatView.bound["m_an1"].annName.Text() != "Zed Admin" {
				failf("second bubble of the run has no sender")
			}
			return true
		}},
		stepOpen("grp@g.us"),
		uiStep{"ordinary group", func(u *ui) bool {
			l := sendLockOf(u.c.host())
			return l != nil && l.label.Text() != communityLockText
		}},
	)...)
}

// TestAnnouncementATSPI: the sender header with the role and the lock line
// reach assistive technologies as labels.
func TestAnnouncementATSPI(t *testing.T) {
	isolateExtensions(t)
	registerSendLock()
	probe := newATSPIProbe(t)
	runUISteps(t, announcementBackend(), Options{}, steps(
		stepLoaded,
		stepOpen(annChat.ID),
		uiStep{"locked", func(u *ui) bool { return u.c.host().composerLocked() }},
		stepATSPI(probe, "sender name", func() []string { return []string{"exact", "Yara Admin", "label"} }, func(u *ui, r atspiReply) {
			if !r.Found || !r.has("showing") {
				failf("sender name not exposed: %+v", r)
			}
		}),
		stepATSPI(probe, "role", func() []string { return []string{"exact", "Community admin", "label"} }, func(u *ui, r atspiReply) {
			if !r.Found || !r.has("showing") {
				failf("role not exposed: %+v", r)
			}
		}),
		stepATSPI(probe, "lock text", func() []string { return []string{"exact", communityLockText, "label"} }, func(u *ui, r atspiReply) {
			if !r.Found {
				failf("lock text not exposed: %+v", r)
			}
		}),
	)...)
}
