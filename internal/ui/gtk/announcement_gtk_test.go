// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"strings"
	"sync"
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

func addAnnouncementFixture(b *extBackend, sender, msgID string) {
	chat := annChat
	chat.LastAt = extT0.Add(time.Hour)
	b.chats = append(b.chats, chat)
	b.msgs[annChat.ID] = append(b.msgs[annChat.ID], model.Message{
		ID: msgID, ChatID: annChat.ID, SenderID: sender, SenderName: "Meera Nambiar",
		At: extT0.Add(time.Minute), Kind: model.KindText, Text: "post", Status: model.StatusRead,
	})
}

// annAvatarBackend is an announcement test backend whose AvatarPath answers
// can be changed per JID and optionally gated.
type annAvatarBackend struct {
	*extBackend

	amu   sync.Mutex
	paths map[string]string
	errs  map[string]error
	gates map[string]chan struct{}
	calls map[string]int
	done  map[string]int
}

func newAnnAvatarBackend() *annAvatarBackend {
	return &annAvatarBackend{
		extBackend: newExtBackend(),
		paths:      map[string]string{},
		errs:       map[string]error{},
		gates:      map[string]chan struct{}{},
		calls:      map[string]int{},
		done:       map[string]int{},
	}
}

func (b *annAvatarBackend) setAvatar(jid, path string, err error) {
	b.amu.Lock()
	defer b.amu.Unlock()
	b.paths[jid] = path
	if err != nil {
		b.errs[jid] = err
	} else {
		delete(b.errs, jid)
	}
}

func (b *annAvatarBackend) setAvatarGate(jid string, gate chan struct{}) {
	b.amu.Lock()
	defer b.amu.Unlock()
	if gate == nil {
		delete(b.gates, jid)
	} else {
		b.gates[jid] = gate
	}
}

func (b *annAvatarBackend) AvatarPath(ctx context.Context, jid string) (path string, err error) {
	b.amu.Lock()
	b.calls[jid]++
	gate := b.gates[jid]
	b.amu.Unlock()
	defer func() {
		b.amu.Lock()
		b.done[jid]++
		b.amu.Unlock()
	}()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	b.amu.Lock()
	defer b.amu.Unlock()
	return b.paths[jid], b.errs[jid]
}

func (b *annAvatarBackend) avatarCallCount(jid string) int {
	b.amu.Lock()
	defer b.amu.Unlock()
	return b.calls[jid]
}

func (b *annAvatarBackend) avatarDoneCount(jid string) int {
	b.amu.Lock()
	defer b.amu.Unlock()
	return b.done[jid]
}

func (b *annAvatarBackend) waitAvatarCalls(t *testing.T, jid string, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for b.avatarCallCount(jid) < n {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d avatar lookups of %s (got %d)", n, jid, b.avatarCallCount(jid))
		}
		time.Sleep(time.Millisecond)
	}
}

func (b *annAvatarBackend) waitAvatarDone(t *testing.T, jid string, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for b.avatarDoneCount(jid) < n {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d avatar lookups of %s to finish (got %d)", n, jid, b.avatarDoneCount(jid))
		}
		time.Sleep(time.Millisecond)
	}
}

// senderAvatar.Reload keeps the shown picture until the new outcome, a
// removed picture falls back to the silhouette, an error keeps the picture,
// and a load for a recycled JID is discarded.
func TestSenderAvatarReloadGTK(t *testing.T) {
	testUI(t)
	const (
		xJID = "x@s.whatsapp.net"
		yJID = "y@s.whatsapp.net"
	)
	pic1 := writePNG(t, 16, 16, func(int, int) color.Color { return color.RGBA{200, 40, 40, 255} })
	pic2 := writePNG(t, 16, 16, func(int, int) color.Color { return color.RGBA{40, 120, 200, 255} })
	b := newAnnAvatarBackend()
	q := make(postQueue, 16)
	c := &Context{
		Ctx: context.Background(), Backend: b, Now: func() time.Time { return extT0 },
		Dark: func() bool { return false }, Post: q.post,
	}
	a := newSenderAvatar(c)
	b.setAvatar(xJID, pic1, nil)
	a.set(xJID)
	q.runOne(t)
	b.waitAvatarDone(t, xJID, 1)
	if a.image == nil || a.icon.Visible() || a.image.Paintable() == nil {
		t.Fatal("initial picture not shown")
	}
	shown := a.image

	// A reload keeps the picture until the new one arrives and replaces it
	// in place.
	b.setAvatar(xJID, pic2, nil)
	a.Reload()
	if a.image != shown || a.icon.Visible() {
		t.Fatal("reload flashed the silhouette")
	}
	q.runOne(t)
	if a.image != shown || a.icon.Visible() || a.image.Paintable() == nil {
		t.Fatal("reloaded picture not shown in place")
	}
	b.waitAvatarDone(t, xJID, 2)

	// A failed lookup keeps the shown picture.
	b.setAvatar(xJID, "", errors.New("offline"))
	a.Reload()
	b.waitAvatarDone(t, xJID, 3)
	select {
	case <-q:
		t.Fatal("a failed lookup posted a change")
	case <-time.After(50 * time.Millisecond):
	}
	if a.image != shown || a.icon.Visible() {
		t.Fatal("failed lookup dropped the picture")
	}

	// A removed picture falls back to the silhouette after the outcome.
	b.setAvatar(xJID, "", nil)
	a.Reload()
	if a.image == nil {
		t.Fatal("cleared before the outcome")
	}
	q.runOne(t)
	if a.image != nil || !a.icon.Visible() {
		t.Fatal("removed picture still shown")
	}
	b.waitAvatarDone(t, xJID, 4)

	// A load still in flight for the old JID is dropped after recycling;
	// no stale picture appears for the new JID.
	gate := make(chan struct{})
	b.setAvatarGate(xJID, gate)
	b.setAvatar(xJID, pic1, nil)
	a.Reload()
	b.waitAvatarCalls(t, xJID, 5)
	a.set(yJID)
	if a.id != yJID || a.image != nil || !a.icon.Visible() {
		t.Fatal("recycled avatar kept the old picture")
	}
	close(gate)
	q.runOne(t) // x's picture arrives late and must be discarded
	if a.id != yJID || a.image != nil || !a.icon.Visible() {
		t.Fatal("stale picture from the recycled JID applied")
	}
}

// TestAnnouncementAvatarRefreshGTK: a sender without an AvatarPath shows
// the silhouette, an EventPictureUpdate after the picture becomes available
// reloads the announcement header avatar and the regular group sender
// avatar, and a removed picture falls back to the silhouette while errors
// keep the shown image.
func TestAnnouncementAvatarRefreshGTK(t *testing.T) {
	isolateExtensions(t)
	const (
		adminJID = "919800050401@s.whatsapp.net"
		grpJID   = "919800050402@s.whatsapp.net"
		otherJID = "919800050403@s.whatsapp.net"
	)
	pic := writePNG(t, 16, 16, func(int, int) color.Color { return color.RGBA{40, 120, 220, 255} })
	b := newAnnAvatarBackend()
	addAnnouncementFixture(b.extBackend, adminJID, "post1")
	b.msgs["grp@g.us"] = []model.Message{{
		ID: "g1", ChatID: "grp@g.us", SenderID: grpJID, SenderName: "Group Sender",
		At: extT0.Add(time.Minute), Kind: model.KindText, Text: "hi", Status: model.StatusRead,
	}}

	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(annChat.ID),
		uiStep{"announcement avatar shows silhouette without picture", func(u *ui) bool {
			w := u.chatView.bound["m_post1"]
			if w == nil || w.annHeader == nil || !w.annHeader.Visible() || w.annAvatar == nil {
				return false
			}
			if b.avatarCallCount(adminJID) < 1 {
				return false
			}
			if w.annAvatar.id != adminJID || w.annAvatar.image != nil || !w.annAvatar.icon.Visible() ||
				!w.annAvatar.root.Visible() {
				failf("announcement avatar not a silhouette before the picture: id=%q image=%v icon=%v",
					w.annAvatar.id, w.annAvatar.image != nil, w.annAvatar.icon.Visible())
				return true
			}
			return true
		}},
		uiStep{"announcement picture becomes available", func(u *ui) bool {
			b.setAvatar(adminJID, pic, nil)
			u.handle(model.Event{Type: model.EventPictureUpdate, JID: adminJID})
			return true
		}},
		uiStep{"announcement avatar reloaded with image", func(u *ui) bool {
			w := u.chatView.bound["m_post1"]
			if w == nil || w.annAvatar == nil {
				return false
			}
			if w.annAvatar.image == nil {
				return false
			}
			if w.annAvatar.icon.Visible() || w.annAvatar.image.Paintable() == nil {
				failf("announcement avatar image not shown")
				return true
			}
			if got := b.avatarCallCount(adminJID); got != 2 {
				failf("announcement picture update looked up avatar %d times, want 2", got)
				return true
			}
			return true
		}},
		uiStep{"unrelated picture update", func(u *ui) bool {
			u.handle(model.Event{Type: model.EventPictureUpdate, JID: otherJID})
			return true
		}},
		uiStep{"unrelated picture update ignored", func(u *ui) bool {
			if got := b.avatarCallCount(adminJID); got != 2 || b.avatarCallCount(otherJID) != 0 {
				failf("unrelated picture update reloaded announcement avatar: admin=%d other=%d",
					got, b.avatarCallCount(otherJID))
				return true
			}
			w := u.chatView.bound["m_post1"]
			if w == nil || w.annAvatar == nil || w.annAvatar.image == nil || w.annAvatar.icon.Visible() {
				failf("unrelated picture update changed announcement avatar")
				return true
			}
			return true
		}},
		uiStep{"avatar lookup starts failing", func(u *ui) bool {
			b.setAvatar(adminJID, "", errors.New("offline"))
			u.handle(model.Event{Type: model.EventPictureUpdate, JID: adminJID})
			return true
		}},
		uiStep{"failed picture update keeps image", func(u *ui) bool {
			w := u.chatView.bound["m_post1"]
			if w == nil || w.annAvatar == nil {
				return false
			}
			if b.avatarDoneCount(adminJID) < 3 {
				return false
			}
			if w.annAvatar.image == nil || w.annAvatar.icon.Visible() {
				failf("failed avatar lookup dropped the shown image")
				return true
			}
			return true
		}},
		uiStep{"announcement picture removed", func(u *ui) bool {
			b.setAvatar(adminJID, "", nil)
			u.handle(model.Event{Type: model.EventPictureUpdate, JID: adminJID})
			return true
		}},
		uiStep{"announcement avatar back to silhouette", func(u *ui) bool {
			w := u.chatView.bound["m_post1"]
			if w == nil || w.annAvatar == nil {
				return false
			}
			if b.avatarDoneCount(adminJID) < 4 {
				return false
			}
			if w.annAvatar.image != nil || !w.annAvatar.icon.Visible() {
				failf("removed picture did not fall back to the silhouette")
				return true
			}
			return true
		}},
		stepOpen("grp@g.us"),
		uiStep{"group sender avatar shows silhouette without picture", func(u *ui) bool {
			w := u.chatView.bound["m_g1"]
			if w == nil || w.avatar == nil {
				return false
			}
			if b.avatarCallCount(grpJID) < 1 {
				return false
			}
			if w.avatar.id != grpJID || w.avatar.image != nil || !w.avatar.icon.Visible() {
				failf("group sender avatar not a silhouette before the picture")
				return true
			}
			return true
		}},
		uiStep{"group picture becomes available", func(u *ui) bool {
			b.setAvatar(grpJID, pic, nil)
			u.handle(model.Event{Type: model.EventPictureUpdate, JID: grpJID})
			return true
		}},
		uiStep{"group sender avatar reloaded with image", func(u *ui) bool {
			w := u.chatView.bound["m_g1"]
			if w == nil || w.avatar == nil {
				return false
			}
			if w.avatar.image == nil {
				return false
			}
			if w.avatar.icon.Visible() || w.avatar.image.Paintable() == nil {
				failf("group sender avatar image not shown")
				return true
			}
			if got := b.avatarCallCount(grpJID); got != 2 {
				failf("group picture update looked up avatar %d times, want 2", got)
				return true
			}
			return true
		}},
	)...)
}

// TestAnnouncementAvatarRecycledRowGTK: a bound announcement row recycled to
// another sender drops the old sender's pending load; the late picture from
// the old JID never appears on the new sender.
func TestAnnouncementAvatarRecycledRowGTK(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	const (
		oldJID = "old@s.whatsapp.net"
		newJID = "new@s.whatsapp.net"
	)
	pic := writePNG(t, 16, 16, func(int, int) color.Color { return color.RGBA{20, 160, 80, 255} })
	gate := make(chan struct{})
	b := newAnnAvatarBackend()
	b.setAvatar(oldJID, pic, nil)
	b.setAvatarGate(oldJID, gate)
	q := make(postQueue, 16)
	c := &Context{
		Ctx: context.Background(), Backend: b, Now: func() time.Time { return extT0 },
		Dark: func() bool { return false }, Post: q.post,
	}
	w := newTimelineRow(c)
	w.chat = func() model.Chat { return annChat }
	bind := func(id, jid, name string) {
		m := model.Message{
			ID: id, ChatID: annChat.ID, SenderID: jid, SenderName: name,
			Kind: model.KindText, Text: "post",
		}
		w.bind(msgRow(m), true)
	}
	bind("1", oldJID, "Old Sender")
	if w.annAvatar == nil || w.annAvatar.id != oldJID || w.annAvatar.image != nil || !w.annAvatar.icon.Visible() {
		t.Fatal("old sender avatar not a silhouette before the picture")
	}
	b.waitAvatarCalls(t, oldJID, 1)

	bind("2", newJID, "New Sender")
	if w.annAvatar.id != newJID || w.annAvatar.image != nil || !w.annAvatar.icon.Visible() {
		t.Fatal("recycled row kept the old sender state")
	}
	close(gate)
	q.runOne(t) // the old sender's picture arrives late and must be discarded
	if w.annAvatar.id != newJID || w.annAvatar.image != nil || !w.annAvatar.icon.Visible() {
		t.Fatal("stale picture from the recycled JID applied")
	}
}

// TestSenderAvatarRefreshHiddenAndReleasedGTK: EventPictureUpdate reaches
// sender avatars cached by hidden rows (announcement header off or regular
// group gutter hidden) and recycled rows after release, so rebinding the
// same JID shows the new picture or the silhouette, never the old picture.
func TestSenderAvatarRefreshHiddenAndReleasedGTK(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	const (
		senderJID = "919800050501@s.whatsapp.net"
		otherJID  = "919800050502@s.whatsapp.net"
	)
	pic1 := writePNG(t, 16, 16, func(int, int) color.Color { return color.RGBA{200, 40, 40, 255} })
	pic2 := writePNG(t, 16, 16, func(int, int) color.Color { return color.RGBA{40, 120, 200, 255} })
	newRow := func(t *testing.T, b *annAvatarBackend, q postQueue, chat model.Chat) *timelineRow {
		t.Helper()
		c := &Context{
			Ctx: context.Background(), Backend: b, Now: func() time.Time { return extT0 },
			Dark: func() bool { return false }, Post: q.post,
		}
		w := newTimelineRow(c)
		w.chat = func() model.Chat { return chat }
		return w
	}
	newView := func(chat model.Chat, w *timelineRow, bound bool) *ChatView {
		v := &ChatView{
			ctl:   &chatController{chat: chat, isOpen: true},
			bound: map[string]*timelineRow{}, items: map[uintptr]*timelineRow{1: w},
		}
		if bound {
			v.bound["m"] = w
		}
		return v
	}
	waitShown := func(t *testing.T, b *annAvatarBackend, q postQueue, jid string, n int) {
		t.Helper()
		b.waitAvatarCalls(t, jid, n)
		b.waitAvatarDone(t, jid, n)
		q.runOne(t)
	}
	annMsg := func(id, jid string, fromMe bool) model.Message {
		return model.Message{
			ID: id, ChatID: annChat.ID, SenderID: jid, SenderName: "Sender", FromMe: fromMe,
			At: extT0.Add(time.Minute), Kind: model.KindText, Text: "post", Status: model.StatusRead,
		}
	}

	t.Run("hidden announcement row", func(t *testing.T) {
		b := newAnnAvatarBackend()
		q := make(postQueue, 8)
		w := newRow(t, b, q, annChat)
		b.setAvatar(senderJID, pic1, nil)
		w.bind(msgRow(annMsg("1", senderJID, false)), true)
		waitShown(t, b, q, senderJID, 1)
		if w.annAvatar == nil || w.annAvatar.image == nil || w.annAvatar.icon.Visible() {
			t.Fatal("initial announcement picture not shown")
		}

		// Recycle the bound row's header to our own (hidden) announcement;
		// its avatar stays cached while hidden.
		w.bind(msgRow(annMsg("2", "", true)), true)
		if w.annHeader.Visible() || w.annAvatar == nil || w.annAvatar.id != senderJID ||
			w.annAvatar.image == nil || !w.annAvatar.root.Visible() {
			t.Fatalf("hidden announcement avatar state lost: id=%q image=%v",
				w.annAvatar.id, w.annAvatar.image != nil)
		}
		v := newView(annChat, w, true)
		b.setAvatar(senderJID, "", nil) // the picture was removed
		v.pictureChanged(senderJID)
		b.waitAvatarCalls(t, senderJID, 2)
		b.waitAvatarDone(t, senderJID, 2)
		q.runOne(t)
		if w.annAvatar.image != nil || !w.annAvatar.icon.Visible() {
			t.Fatal("hidden announcement avatar not refreshed")
		}

		// Rebinding the same JID shows the refreshed (empty) picture, not
		// the old one.
		w.bind(msgRow(annMsg("3", senderJID, false)), true)
		if !w.annHeader.Visible() || w.annAvatar.image != nil || !w.annAvatar.icon.Visible() {
			t.Fatal("rebound announcement row kept the old picture")
		}
		if got := b.avatarCallCount(senderJID); got != 2 {
			t.Fatalf("same-JID rebind looked up avatar again: %d", got)
		}
	})

	t.Run("released announcement row", func(t *testing.T) {
		b := newAnnAvatarBackend()
		q := make(postQueue, 8)
		w := newRow(t, b, q, annChat)
		b.setAvatar(senderJID, pic1, nil)
		w.bind(msgRow(annMsg("1", senderJID, false)), true)
		waitShown(t, b, q, senderJID, 1)
		if w.annAvatar == nil || w.annAvatar.image == nil || w.annAvatar.icon.Visible() {
			t.Fatal("initial announcement picture not shown")
		}

		w.release()
		v := newView(annChat, w, false) // unbound but still pooled by the list
		b.setAvatar(senderJID, "", nil) // the picture was removed
		v.pictureChanged(senderJID)
		waitShown(t, b, q, senderJID, 2)
		w.bind(msgRow(annMsg("2", senderJID, false)), true)
		if w.annAvatar.id != senderJID || w.annAvatar.image != nil || !w.annAvatar.icon.Visible() ||
			!w.annAvatar.root.Visible() {
			t.Fatal("released announcement row showed a stale picture after rebind")
		}
		if got := b.avatarCallCount(senderJID); got != 2 {
			t.Fatalf("released announcement row lookups = %d, want 2", got)
		}
	})

	t.Run("released regular group row", func(t *testing.T) {
		b := newAnnAvatarBackend()
		q := make(postQueue, 8)
		w := newRow(t, b, q, groupChat)
		b.setAvatar(senderJID, pic1, nil)
		grpMsg := model.Message{
			ID: "1", ChatID: groupChat.ID, SenderID: senderJID, SenderName: "Sender",
			At: extT0.Add(time.Minute), Kind: model.KindText, Text: "hi", Status: model.StatusRead,
		}
		w.bind(msgRow(grpMsg), true)
		waitShown(t, b, q, senderJID, 1)
		if w.avatar == nil || w.avatar.image == nil || w.avatar.icon.Visible() {
			t.Fatal("initial group picture not shown")
		}

		w.release()
		v := newView(groupChat, w, false)
		b.setAvatar(senderJID, "", nil) // picture removed while released
		v.pictureChanged(senderJID)
		waitShown(t, b, q, senderJID, 2)
		grpMsg.ID = "2"
		w.bind(msgRow(grpMsg), true)
		if w.avatar.id != senderJID || w.avatar.image != nil || !w.avatar.icon.Visible() ||
			!w.avatar.root.Visible() {
			t.Fatal("released group row showed a stale picture after rebind")
		}
		if got := b.avatarCallCount(senderJID); got != 2 {
			t.Fatalf("released group row lookups = %d, want 2", got)
		}
	})

	t.Run("hidden regular group row", func(t *testing.T) {
		b := newAnnAvatarBackend()
		q := make(postQueue, 8)
		w := newRow(t, b, q, groupChat)
		b.setAvatar(senderJID, pic1, nil)
		grpMsg := model.Message{
			ID: "1", ChatID: groupChat.ID, SenderID: senderJID, SenderName: "Sender",
			At: extT0.Add(time.Minute), Kind: model.KindText, Text: "hi", Status: model.StatusRead,
		}
		r := msgRow(grpMsg)
		r.FirstInGroup = true
		w.bind(r, true)
		waitShown(t, b, q, senderJID, 1)
		if w.avatar == nil || w.avatar.image == nil || w.avatar.icon.Visible() {
			t.Fatal("initial group picture not shown")
		}

		// The next bubble of the run hides the group gutter avatar.
		r = msgRow(grpMsg)
		r.Key, r.Msg.ID, r.FirstInGroup = "m_2", "2", false
		w.bind(r, true)
		if w.avatar.root.Visible() || w.avatar.id != senderJID || w.avatar.image == nil {
			t.Fatal("hidden group avatar state lost")
		}
		v := newView(groupChat, w, true)
		b.setAvatar(senderJID, "", nil)
		v.pictureChanged(senderJID)
		b.waitAvatarCalls(t, senderJID, 2)
		b.waitAvatarDone(t, senderJID, 2)
		q.runOne(t)
		if got := b.avatarCallCount(senderJID); got != 2 {
			t.Fatalf("hidden group avatar lookups = %d, want 2", got)
		}
		r = msgRow(grpMsg)
		r.Key, r.Msg.ID, r.FirstInGroup = "m_3", "3", true
		w.bind(r, true)
		if !w.avatar.root.Visible() || w.avatar.image != nil || !w.avatar.icon.Visible() {
			t.Fatal("re-shown group avatar kept the removed picture")
		}
		if got := b.avatarCallCount(senderJID); got != 2 {
			t.Fatalf("same-JID re-show looked up avatar again: %d", got)
		}
	})

	t.Run("recycled to another sender", func(t *testing.T) {
		b := newAnnAvatarBackend()
		q := make(postQueue, 8)
		w := newRow(t, b, q, annChat)
		b.setAvatar(senderJID, pic1, nil)
		b.setAvatar(otherJID, pic2, nil)
		w.bind(msgRow(annMsg("1", senderJID, false)), true)
		waitShown(t, b, q, senderJID, 1)

		w.release()
		w.bind(msgRow(annMsg("2", otherJID, false)), true)
		waitShown(t, b, q, otherJID, 1)
		if w.annAvatar.id != otherJID || w.annAvatar.image == nil || w.annAvatar.icon.Visible() {
			t.Fatal("recycled row did not show the new sender's picture")
		}
		shown := w.annAvatar.image

		// An update for the previous sender must not touch the recycled row.
		v := newView(annChat, w, true)
		b.setAvatar(senderJID, "", nil)
		v.pictureChanged(senderJID)
		select {
		case <-q:
			t.Fatal("picture update for the previous sender posted a change")
		case <-time.After(50 * time.Millisecond):
		}
		if got := b.avatarCallCount(senderJID); got != 1 {
			t.Fatalf("previous sender lookups = %d, want 1", got)
		}
		if w.annAvatar.id != otherJID || w.annAvatar.image != shown ||
			w.annAvatar.image.Paintable() == nil || w.annAvatar.icon.Visible() {
			t.Fatal("picture update for the previous sender changed the recycled row")
		}
	})
}
