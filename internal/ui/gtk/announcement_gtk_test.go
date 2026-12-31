// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"runtime"
	"strconv"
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
		{model.Message{ID: "5", SenderID: "d@s.whatsapp.net", SenderName: long}, false, true, long, false},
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
		groups: map[string]model.GroupInfo{annChat.ID: {JID: annChat.ID, SelfIsMember: true, Announce: true, IsDefaultSub: true}}}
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

// TestAnnouncementATSPI: the sender header and the lock line reach
// assistive technologies as labels.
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
		stepATSPI(probe, "lock text", func() []string { return []string{"exact", communityLockText, "label"} }, func(u *ui, r atspiReply) {
			if !r.Found {
				failf("lock text not exposed: %+v", r)
			}
		}),
	)...)
}

func TestAnnouncementIdentityLabel(t *testing.T) {
	const phone = "+91 79044 30970"
	cases := []struct {
		name      string
		id        model.ContactIdentity
		resolved  string
		want      string
		wantPhone string
	}{
		{"saved and phone", model.ContactIdentity{Name: "Meera Nambiar", PushName: "Meera", Phone: phone}, "Meera", "Meera Nambiar " + phone, phone},
		{"push and phone", model.ContactIdentity{PushName: "Krypton KK", Phone: phone}, "", "~ Krypton KK " + phone, phone},
		{"push already tilde", model.ContactIdentity{PushName: "~ Krypton", Phone: phone}, "", "~ Krypton " + phone, phone},
		{"saved without phone", model.ContactIdentity{Name: "Only Saved"}, "Resolved", "Only Saved", ""},
		{"resolved real name", model.ContactIdentity{}, "Sam & Co", "Sam & Co", ""},
		{"resolved already tilde", model.ContactIdentity{}, "~ Resolved", "~ Resolved", ""},
		{"resolved real name and phone", model.ContactIdentity{Phone: phone}, "Sam", "Sam " + phone, phone},
		{"lid only no phone", model.ContactIdentity{}, "LID Person", "LID Person", ""},
		{"phone only", model.ContactIdentity{Phone: phone}, "", phone, phone},
		{"resolved is same phone", model.ContactIdentity{Phone: phone}, phone, phone, phone},
		{"missing fallback", model.ContactIdentity{}, "", "~ Unknown", ""},
		{"resolved phone-like without identity phone", model.ContactIdentity{}, "+91 98000 00002", "~ Unknown", ""},
		{"whitespace resolved fallback", model.ContactIdentity{}, " \n\t ", "~ Unknown", ""},
		{"saved with phone equal", model.ContactIdentity{Name: phone, Phone: phone}, "", phone, phone},
		{"saved markup is plain", model.ContactIdentity{Name: "<b>Boss</b>"}, "", "<b>Boss</b>", ""},
		{
			"invalid utf8 and lines",
			model.ContactIdentity{Name: "  Al\xffice\nAdmin\x00  ", Phone: " +1\r\n555 "},
			"",
			"Al\uFFFDice Admin +1 555",
			"+1 555",
		},
		{
			"push newline and trailing",
			model.ContactIdentity{PushName: " Kr\nypton\x00 "},
			"",
			"~ Kr ypton",
			"",
		},
	}
	for _, c := range cases {
		got, gotPhone := announcementIdentityLabel(c.id, c.resolved)
		if got != c.want || gotPhone != c.wantPhone {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", c.name, got, gotPhone, c.want, c.wantPhone)
		}
	}
}

func TestAnnouncementHeaderLayout(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	w := annRow(annChat)
	bind := func(m model.Message) {
		t.Helper()
		m.Kind, m.Text = model.KindText, "post"
		w.bind(msgRow(m), true)
	}
	bind(model.Message{ID: "1", SenderID: "a@s.whatsapp.net", SenderName: "Ann"})
	if w.annHeader == nil || !w.annHeader.Visible() || w.annText == nil || w.annRole == nil {
		t.Fatal("header or text column missing")
	}
	first := w.annHeader.FirstChild()
	if first == nil || !sameWidget(first, w.annAvatar.root) {
		t.Fatal("avatar is not the header's first child")
	}
	second := gtk.BaseWidget(first).NextSibling()
	if second == nil || !sameWidget(second, w.annText) {
		t.Fatal("text column is not beside the avatar")
	}
	nameChild := w.annText.FirstChild()
	if nameChild == nil || !sameWidget(nameChild, w.annName) {
		t.Fatal("name is not the first column line")
	}
	roleChild := gtk.BaseWidget(nameChild).NextSibling()
	if roleChild == nil || !sameWidget(roleChild, w.annRole) {
		t.Fatal("role is not the second column line")
	}
	if !w.annName.HasCSSClass("announcement-sender") || !w.annRole.HasCSSClass("announcement-role") {
		t.Fatal("label classes")
	}
	if w.annName.Ellipsize() == 0 || w.annRole.Ellipsize() == 0 {
		t.Fatal("labels must ellipsize")
	}
	if w.annName.UseMarkup() || w.annRole.UseMarkup() {
		t.Fatal("labels must be plain text")
	}
	if w.annRole.Visible() || w.annRole.Text() != "" {
		t.Fatal("role must be hidden without metadata")
	}
	if w.annName.Attributes() == nil {
		t.Fatal("sender name lost its color attributes")
	}

	// Hiding the header clears both labels and the cache key so a recycled
	// row cannot show the previous sender's metadata.
	w.annName.SetText("Stale")
	w.annRole.SetText("Stale role")
	w.annRole.SetVisible(true)
	w.annShown = "stale"
	bind(model.Message{ID: "2", FromMe: true})
	if w.annHeader.Visible() || w.annName.Text() != "" || w.annRole.Text() != "" || w.annRole.Visible() || w.annShown != "" {
		t.Fatal("hidden header kept stale label state")
	}

	bind(model.Message{ID: "3", SenderID: "b@s.whatsapp.net", SenderName: "<b>Boss</b>\nLine"})
	if !w.annHeader.Visible() || w.annName.Text() != "<b>Boss</b> Line" || w.annName.UseMarkup() {
		t.Fatalf("recycled name %q markup=%v", w.annName.Text(), w.annName.UseMarkup())
	}
	if w.annRole.Visible() || w.annRole.Text() != "" {
		t.Fatal("recycled row kept a role")
	}
}

func TestAnnouncementRoleCSS(t *testing.T) {
	css := cssText(t, "chat.css")
	sender := cssRuleBody(t, css, ".announcement-sender")
	for _, want := range []string{"font-size: 12px", "font-weight: 600"} {
		if !strings.Contains(sender, want) {
			t.Errorf(".announcement-sender lacks %q: %s", want, sender)
		}
	}
	role := cssRuleBody(t, css, ".announcement-role")
	for _, want := range []string{"font-size: 11px", "color: #6b7280"} {
		if !strings.Contains(role, want) {
			t.Errorf(".announcement-role lacks %q: %s", want, role)
		}
	}
	dark := cssRuleBody(t, css, ".dark .announcement-role")
	if !strings.Contains(dark, "color: @muted") {
		t.Errorf(".dark .announcement-role lacks muted color: %s", dark)
	}
	header := cssRuleBody(t, css, ".announcement-header")
	if !strings.Contains(header, "padding-bottom: 8px") || !strings.Contains(header, "margin-bottom: 8px") {
		t.Errorf(".announcement-header spacing changed: %s", header)
	}
	darkHeader := cssRuleBody(t, css, ".dark .announcement-header")
	if !strings.Contains(darkHeader, "border-bottom-color: rgba(255, 255, 255, 0.1)") {
		t.Errorf(".dark .announcement-header border changed: %s", darkHeader)
	}
}

// annIdentityBackend is an announcement test backend that also serves
// ContactIdentity, with optional per-JID gates and call accounting.
type annIdentityBackend struct {
	*lockBackend

	imu     sync.Mutex
	ids     map[string]model.ContactIdentity
	errs    map[string]error
	gates   map[string]chan struct{}
	calls   map[string]int
	callers map[string][]uint64
	ctxs    map[string]context.Context
	done    map[string]int
}

func newAnnIdentityBackend() *annIdentityBackend {
	b := &annIdentityBackend{
		lockBackend: &lockBackend{
			extBackend: newExtBackend(),
			blocked:    map[string]bool{},
			groups: map[string]model.GroupInfo{
				annChat.ID: {JID: annChat.ID, SelfIsMember: true, Announce: true, IsDefaultSub: true},
			},
		},
		ids:     map[string]model.ContactIdentity{},
		errs:    map[string]error{},
		gates:   map[string]chan struct{}{},
		calls:   map[string]int{},
		callers: map[string][]uint64{},
		ctxs:    map[string]context.Context{},
		done:    map[string]int{},
	}
	chat := annChat
	chat.LastAt = extT0.Add(time.Hour)
	b.chats = append(b.chats, chat)
	return b
}

func (b *annIdentityBackend) setIdentity(jid string, id model.ContactIdentity, err error) {
	b.imu.Lock()
	defer b.imu.Unlock()
	b.ids[jid] = id
	if err != nil {
		b.errs[jid] = err
	} else {
		delete(b.errs, jid)
	}
}

func (b *annIdentityBackend) setGate(jid string, gate chan struct{}) {
	b.imu.Lock()
	defer b.imu.Unlock()
	b.gates[jid] = gate
}

func (b *annIdentityBackend) addAnnMsg(m model.Message) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.msgs[annChat.ID] = append(b.msgs[annChat.ID], m)
}

func (b *annIdentityBackend) ContactIdentity(ctx context.Context, jid string) (model.ContactIdentity, error) {
	gid := testGoroutineID()
	b.imu.Lock()
	b.calls[jid]++
	b.callers[jid] = append(b.callers[jid], gid)
	b.ctxs[jid] = ctx
	gate := b.gates[jid]
	b.imu.Unlock()
	if gate != nil {
		<-gate
	}
	b.imu.Lock()
	defer b.imu.Unlock()
	b.done[jid]++
	return b.ids[jid], b.errs[jid]
}

func (b *annIdentityBackend) callCount(jid string) int {
	b.imu.Lock()
	defer b.imu.Unlock()
	return b.calls[jid]
}

func (b *annIdentityBackend) callersOf(jid string) []uint64 {
	b.imu.Lock()
	defer b.imu.Unlock()
	return append([]uint64(nil), b.callers[jid]...)
}

func (b *annIdentityBackend) contextOf(jid string) context.Context {
	b.imu.Lock()
	defer b.imu.Unlock()
	return b.ctxs[jid]
}

func (b *annIdentityBackend) doneCount(jid string) int {
	b.imu.Lock()
	defer b.imu.Unlock()
	return b.done[jid]
}

func testGoroutineID() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	fields := strings.Fields(string(buf[:n]))
	if len(fields) < 2 {
		return 0
	}
	id, _ := strconv.ParseUint(fields[1], 10, 64)
	return id
}

// TestAnnouncementIdentityAsyncGTK: sender identities load off the GTK
// thread, refine bound announcement headers in place, are cached per
// session, and are dropped (canceling pending lookups) at logout.
func TestAnnouncementIdentityAsyncGTK(t *testing.T) {
	isolateExtensions(t)
	registerAnnouncementMeta()

	const (
		pushJID     = "push@s.whatsapp.net"
		savedJID    = "saved@s.whatsapp.net"
		lidJID      = "123456789@lid"
		unknownJID  = "unknown@s.whatsapp.net"
		phoneJID    = "phone@s.whatsapp.net"
		resolvedJID = "resolved@s.whatsapp.net"
		errJID      = "err@s.whatsapp.net"
		lateJID     = "late@s.whatsapp.net"
	)
	const (
		pushWant  = "~ Krypton KK +91 79044 30970"
		savedWant = "Meera Nambiar +91 98765 43210"
		phoneWant = "+44 20 7946 0958"
		lateWant  = "Late Name +99 0000"
	)
	gate1, gate2 := make(chan struct{}), make(chan struct{})
	b := newAnnIdentityBackend()
	b.setIdentity(pushJID, model.ContactIdentity{PushName: "Krypton KK", Phone: "+91 79044 30970"}, nil)
	b.setIdentity(savedJID, model.ContactIdentity{Name: "Meera Nambiar", PushName: "Meera", Phone: "+91 98765 43210"}, nil)
	b.setIdentity(lidJID, model.ContactIdentity{}, nil)
	b.setIdentity(unknownJID, model.ContactIdentity{}, nil)
	b.setIdentity(phoneJID, model.ContactIdentity{Phone: phoneWant}, nil)
	b.setIdentity(resolvedJID, model.ContactIdentity{}, nil)
	b.setIdentity(errJID, model.ContactIdentity{}, errors.New("identity lookup failed"))
	b.setIdentity(lateJID, model.ContactIdentity{Name: "Late Name", Phone: "+99 0000"}, nil)
	gated := []string{pushJID, savedJID, lidJID, unknownJID, phoneJID, resolvedJID, errJID, lateJID}
	for _, jid := range gated {
		if jid == lateJID {
			b.setGate(jid, gate2)
		} else {
			b.setGate(jid, gate1)
		}
	}

	type spec struct {
		id, jid, sender string
		fromMe          bool
	}
	specs := []spec{
		{"push1", pushJID, "", false},
		{"push2", pushJID, "", false},
		{"saved", savedJID, "Meera", false},
		{"lid", lidJID, "LID Person", false},
		{"unknown", unknownJID, "", false},
		{"phone", phoneJID, "", false},
		{"resolved", resolvedJID, "Sam & Co", false},
		{"err", errJID, "Err Fallback", false},
		{"late", lateJID, "Late Fallback", false},
		{"me", "me@s.whatsapp.net", "", true},
	}
	for i, sp := range specs {
		b.addAnnMsg(model.Message{
			ID: sp.id, ChatID: annChat.ID, SenderID: sp.jid, SenderName: sp.sender,
			FromMe: sp.fromMe, At: extT0.Add(time.Duration(i) * time.Second),
			Kind: model.KindText, Text: "post " + sp.id, Status: model.StatusRead,
		})
	}
	pending := map[string]string{
		"push1": "~ Unknown", "push2": "~ Unknown", "saved": "Meera", "lid": "LID Person",
		"unknown": "~ Unknown", "phone": "~ Unknown", "resolved": "Sam & Co",
		"err": "Err Fallback", "late": "Late Fallback",
	}
	final := map[string]string{
		"push1": pushWant, "push2": pushWant, "saved": savedWant, "lid": "LID Person",
		"unknown": "~ Unknown", "phone": phoneWant, "resolved": "Sam & Co",
		"err": "Err Fallback", "late": "Late Fallback",
	}
	labelsMatch := func(u *ui, want map[string]string) bool {
		for id, text := range want {
			w := u.chatView.bound["m_"+id]
			if w == nil || w.annName == nil {
				return false
			}
			if w.annName.Text() != text {
				return false
			}
		}
		return true
	}

	var mainGID uint64
	var firstState *announcementMetaState
	var released1, released2 bool
	var lateTicks int
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(annChat.ID),
		uiStep{"pending identities", func(u *ui) bool {
			if !labelsMatch(u, pending) {
				return false
			}
			w := u.chatView.bound["m_me"]
			if w == nil {
				return false
			}
			if w.annHeader != nil && w.annHeader.Visible() {
				failf("FromMe announcement has a header")
				return true
			}
			for _, jid := range gated {
				if b.callCount(jid) == 0 {
					return false
				}
			}
			mainGID = testGoroutineID()
			for _, jid := range gated {
				if n := b.callCount(jid); n != 1 {
					failf("%s lookup count = %d, want 1", jid, n)
					return true
				}
				for _, gid := range b.callersOf(jid) {
					if gid == mainGID {
						failf("%s lookup ran on the GTK thread", jid)
						return true
					}
				}
			}
			s, ok := u.c.host().ext[announcementMetaExtKey].(*announcementMetaState)
			if !ok || s == nil {
				failf("no announcement metadata state")
				return true
			}
			firstState = s
			for _, jid := range gated {
				e := s.identities[jid]
				if e == nil || !e.pending || e.loaded {
					failf("%s cache entry = %+v, want pending", jid, e)
					return true
				}
			}
			for id := range pending {
				w := u.chatView.bound["m_"+id]
				if w.annRole.Visible() || w.annRole.Text() != "" {
					failf("%s has a role without metadata", id)
					return true
				}
			}
			return true
		}},
		uiStep{"release identities", func(u *ui) bool {
			if !released1 {
				close(gate1)
				released1 = true
			}
			return true
		}},
		uiStep{"identities applied", func(u *ui) bool {
			if !labelsMatch(u, final) {
				return false
			}
			for id := range final {
				w := u.chatView.bound["m_"+id]
				if w.annRole.Visible() || w.annRole.Text() != "" {
					failf("%s has a role", id)
					return true
				}
			}
			wantShown := pushWant + "\x00\x00+91 79044 30970\x00" + pushJID
			if got := u.chatView.bound["m_push1"].annShown; got != wantShown {
				failf("push header cache key = %q, want %q", got, wantShown)
				return true
			}
			if !strings.Contains(u.chatView.bound["m_saved"].annShown, "Meera Nambiar") ||
				!strings.Contains(u.chatView.bound["m_saved"].annShown, "+91 98765 43210") {
				failf("saved header cache key missing identity: %q", u.chatView.bound["m_saved"].annShown)
				return true
			}
			for _, jid := range gated {
				if n := b.callCount(jid); n != 1 {
					failf("%s relooked up: %d", jid, n)
					return true
				}
			}
			s, _ := u.c.host().ext[announcementMetaExtKey].(*announcementMetaState)
			if s != firstState {
				failf("metadata state replaced during session")
				return true
			}
			return true
		}},
		stepOpen("alice@s.whatsapp.net"),
		stepOpen(annChat.ID),
		uiStep{"cached after reopen", func(u *ui) bool {
			if !labelsMatch(u, final) {
				return false
			}
			s, _ := u.c.host().ext[announcementMetaExtKey].(*announcementMetaState)
			if s != firstState {
				failf("reopen replaced session metadata state")
				return true
			}
			for _, jid := range gated {
				if n := b.callCount(jid); n != 1 {
					failf("%s re-queried on reopen: %d", jid, n)
					return true
				}
			}
			return true
		}},
		uiStep{"logout clears metadata", func(u *ui) bool {
			h := u.c.host()
			ctx := b.contextOf(lateJID)
			if ctx == nil || ctx.Err() != nil {
				failf("late lookup context not live before logout")
				return true
			}
			dispatchEvent(extensions, h, model.Event{Type: model.EventLoggedOut})
			if _, ok := h.ext[announcementMetaExtKey]; ok {
				failf("announcement metadata survived logout")
				return true
			}
			if ctx.Err() == nil {
				failf("pending identity lookup not canceled at logout")
				return true
			}
			if w := u.chatView.bound["m_late"]; w == nil || w.annName.Text() != "Late Fallback" {
				failf("late header changed before its lookup returned")
				return true
			}
			return true
		}},
		uiStep{"late identity ignored", func(u *ui) bool {
			if !released2 {
				close(gate2)
				released2 = true
			}
			if b.doneCount(lateJID) == 0 {
				return false
			}
			if lateTicks < 5 {
				lateTicks++
				return false
			}
			w := u.chatView.bound["m_late"]
			if w == nil || w.annName == nil {
				failf("late announcement row disappeared")
				return true
			}
			if got := w.annName.Text(); got != "Late Fallback" {
				failf("late identity applied after logout: %q (would be %q)", got, lateWant)
				return true
			}
			if w.annRole.Visible() {
				failf("late role applied after logout")
				return true
			}
			if _, ok := u.c.host().ext[announcementMetaExtKey]; ok {
				failf("late result recreated metadata state")
				return true
			}
			if n := b.callCount(lateJID); n != 1 {
				failf("late sender queried %d times", n)
				return true
			}
			return true
		}},
	)...)
}

func TestAnnouncementIdentityStaleSession(t *testing.T) {
	h := &Host{chat: &ChatView{ctl: &chatController{}}}
	s := announcementMetaFor(h)
	if s == nil {
		t.Fatal("no metadata state")
	}
	e := &announcementIdentity{jid: "stale@s.whatsapp.net"}
	s.identities[e.jid] = e
	h.chat.ctl.session.Add(1)
	s.applyIdentity(e, model.ContactIdentity{Name: "Stale"})
	if e.loaded || e.identity.Name != "" {
		t.Fatal("result from an older session was applied")
	}
	s2 := announcementMetaFor(h)
	if s2 == s || !s.closed || s2 == nil {
		t.Fatal("stale state not replaced and closed")
	}
	s2.applyIdentity(e, model.ContactIdentity{Name: "Wrong entry"})
	if e.loaded || e.identity.Name != "" {
		t.Fatal("result for a replaced entry was applied")
	}
	closeAnnouncementMeta(h)
	if _, ok := h.ext[announcementMetaExtKey]; ok {
		t.Fatal("state survived close")
	}
	if s2.ctx.Err() == nil {
		t.Fatal("close did not cancel the session context")
	}
	s2.applyIdentity(e, model.ContactIdentity{Name: "Closed"})
	if e.loaded || e.identity.Name != "" {
		t.Fatal("result applied to a closed state")
	}
}

const wantCommunityAdmin = "Community admin"

func TestAnnouncementAdminRoleRules(t *testing.T) {
	const (
		adminJID = "919800050401@s.whatsapp.net"
		superJID = "919800050409@s.whatsapp.net"
		lidJID   = "123456789@lid"
		memberID = "919800050402@s.whatsapp.net"
	)
	info := model.GroupInfo{
		JID: annChat.ID, IsDefaultSub: true, Announce: true,
		Members: []model.Member{
			{JID: adminJID, IsAdmin: true},
			{JID: superJID, IsSuperAdmin: true},
			{JID: lidJID, IsAdmin: true},
			{JID: memberID},
		},
	}
	loaded := &announcementGroup{chatID: annChat.ID, info: info, loaded: true}
	pending := &announcementGroup{chatID: annChat.ID, info: info}
	msg := func(sender string, fromMe bool) *model.Message {
		return &model.Message{SenderID: sender, FromMe: fromMe}
	}
	cases := []struct {
		name string
		chat model.Chat
		m    *model.Message
		g    *announcementGroup
		want string
	}{
		{"admin", annChat, msg(adminJID, false), loaded, wantCommunityAdmin},
		{"superadmin", annChat, msg(superJID, false), loaded, wantCommunityAdmin},
		{"lid admin", annChat, msg(lidJID, false), loaded, wantCommunityAdmin},
		{"device suffix admin", annChat, msg("919800050401:7@s.whatsapp.net", false), loaded, wantCommunityAdmin},
		{"non-admin member", annChat, msg(memberID, false), loaded, ""},
		{"unknown sender", annChat, msg("919800050499@s.whatsapp.net", false), loaded, ""},
		{"other domain does not match", annChat, msg("919800050401@lid", false), loaded, ""},
		{"empty sender", annChat, msg("", false), loaded, ""},
		{"pending roster", annChat, msg(adminJID, false), pending, ""},
		{"missing roster", annChat, msg(adminJID, false), nil, ""},
		{"from me", annChat, msg(adminJID, true), loaded, ""},
		{"nil message", annChat, nil, loaded, ""},
		{"ordinary group", func() model.Chat { c := annChat; c.IsDefaultSub = false; return c }(), msg(adminJID, false), loaded, ""},
		{"direct chat", func() model.Chat { c := annChat; c.Kind = model.ChatDirect; return c }(), msg(adminJID, false), loaded, ""},
		{"community parent", func() model.Chat { c := annChat; c.Kind = model.ChatCommunity; return c }(), msg(adminJID, false), loaded, ""},
		{"newsletter", func() model.Chat { c := annChat; c.Kind = model.ChatNewsletter; return c }(), msg(adminJID, false), loaded, ""},
		{
			"announce flag never promotes",
			annChat,
			msg(memberID, false),
			&announcementGroup{chatID: annChat.ID, loaded: true, info: model.GroupInfo{
				JID: annChat.ID, Announce: true, Members: []model.Member{{JID: memberID}},
			}},
			"",
		},
	}
	for _, c := range cases {
		if got := announcementRoleLabel(c.chat, c.m, c.g); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}

	if !announcementChatUpdateRelevant(&model.Chat{ID: "x@g.us", Name: "X", Kind: model.ChatGroup}) {
		t.Error("group EventChatUpdate not relevant")
	}
	if !announcementChatUpdateRelevant(&model.Chat{ID: "x@g.us", IsDefaultSub: true}) {
		t.Error("default-sub EventChatUpdate not relevant")
	}
	if !announcementChatUpdateRelevant(&model.Chat{ID: "x@g.us", ParentJID: "par@g.us"}) {
		t.Error("parent EventChatUpdate not relevant")
	}
	for _, c := range []*model.Chat{
		nil,
		{ID: "x@g.us", Name: "Partial"},
		{ID: "x@s.whatsapp.net", Name: "Direct", Kind: model.ChatDirect},
	} {
		if announcementChatUpdateRelevant(c) {
			t.Errorf("partial/direct EventChatUpdate treated as relevant: %+v", c)
		}
	}

	jidCases := map[string]string{
		"":                                "",
		"not-a-jid":                       "",
		"+123@s.whatsapp.net":             "+123@s.whatsapp.net",
		" 123:4@s.whatsapp.net ":          "123@s.whatsapp.net",
		"123@LID":                         "123@lid",
		":4@s.whatsapp.net":               "",
		"123@":                            "",
		"123:4@S.WHATSAPP.NET":            "123@s.whatsapp.net",
		"919800050401@s.whatsapp.net:1:2": "919800050401@s.whatsapp.net:1:2",
		"919800050401:2:3@s.whatsapp.net": "919800050401@s.whatsapp.net",
	}
	for in, want := range jidCases {
		if got := announcementJID(in); got != want {
			t.Errorf("announcementJID(%q) = %q, want %q", in, got, want)
		}
	}
}

// annRoleBackend is an announcement test backend with a gated, call-
// accounting GroupService (in addition to ContactIdentity).
type annRoleBackend struct {
	*annIdentityBackend

	rmu      sync.Mutex
	rinfo    map[string]model.GroupInfo
	rerr     map[string]error
	rgates   map[string]chan struct{}
	rcalls   map[string]int
	rcallers map[string][]uint64
	rctxs    map[string]context.Context
	rdone    map[string]int
}

func newAnnRoleBackend() *annRoleBackend {
	return &annRoleBackend{
		annIdentityBackend: newAnnIdentityBackend(),
		rinfo:              map[string]model.GroupInfo{},
		rerr:               map[string]error{},
		rgates:             map[string]chan struct{}{},
		rcalls:             map[string]int{},
		rcallers:           map[string][]uint64{},
		rctxs:              map[string]context.Context{},
		rdone:              map[string]int{},
	}
}

func (b *annRoleBackend) setGroupInfo(chatID string, info model.GroupInfo, err error) {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	b.rinfo[chatID] = info
	if err != nil {
		b.rerr[chatID] = err
	} else {
		delete(b.rerr, chatID)
	}
}

func (b *annRoleBackend) setGroupGate(chatID string, gate chan struct{}) {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	b.rgates[chatID] = gate
}

func (b *annRoleBackend) GroupDetails(ctx context.Context, id string) (model.GroupInfo, error) {
	gid := testGoroutineID()
	b.rmu.Lock()
	b.rcalls[id]++
	b.rcallers[id] = append(b.rcallers[id], gid)
	b.rctxs[id] = ctx
	gate := b.rgates[id]
	b.rmu.Unlock()
	if gate != nil {
		<-gate
	}
	b.rmu.Lock()
	defer b.rmu.Unlock()
	b.rdone[id]++
	return b.rinfo[id], b.rerr[id]
}

func (b *annRoleBackend) groupCallCount(id string) int {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	return b.rcalls[id]
}

func (b *annRoleBackend) groupCallersOf(id string) []uint64 {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	return append([]uint64(nil), b.rcallers[id]...)
}

func (b *annRoleBackend) groupContextOf(id string) context.Context {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	return b.rctxs[id]
}

func (b *annRoleBackend) groupDoneCount(id string) int {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	return b.rdone[id]
}

// TestAnnouncementAdminRoleAsyncGTK: the admin role line loads the group
// roster asynchronously per announcement chat, is cached per session,
// refreshes bound rows, and is invalidated/canceled on group/chat updates
// and logout.
func TestAnnouncementAdminRoleAsyncGTK(t *testing.T) {
	isolateExtensions(t)
	registerAnnouncementMeta()

	const (
		adminJID   = "919800050401@s.whatsapp.net"
		deviceJID  = "919800050401:7@s.whatsapp.net"
		superJID   = "919800050409@s.whatsapp.net"
		lidJID     = "123456789@lid"
		memberJID  = "919800050402@s.whatsapp.net"
		unknownJID = "919800050499@s.whatsapp.net"
		meJID      = "me@s.whatsapp.net"
		otherChat  = "ordinary@g.us"
	)
	info1 := model.GroupInfo{
		JID: annChat.ID, SelfIsMember: true, Announce: true, IsDefaultSub: true,
		Members: []model.Member{
			{JID: adminJID, Name: "Meera Nambiar", IsAdmin: true, IsSuperAdmin: true},
			{JID: superJID, Name: "Super Only", IsSuperAdmin: true},
			{JID: lidJID, Name: "LID Admin", IsAdmin: true},
			{JID: memberJID, Name: "Joseph D'Souza"},
		},
	}
	info2 := model.GroupInfo{
		JID: annChat.ID, SelfIsMember: true, Announce: true, IsDefaultSub: true,
		Members: []model.Member{
			{JID: adminJID, Name: "Meera Nambiar"},
			{JID: superJID, Name: "Super Only", IsAdmin: true, IsSuperAdmin: true},
			{JID: lidJID, Name: "LID Former Admin"},
			{JID: memberJID, Name: "Joseph D'Souza", IsAdmin: true},
		},
	}

	gate1, gate2, gate3, gate4, gate5 := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	b := newAnnRoleBackend()
	b.setGroupInfo(annChat.ID, info1, nil)
	b.setGroupGate(annChat.ID, gate1)
	b.setGroupInfo(otherChat, info1, nil)
	b.chats = append(b.chats, model.Chat{
		ID: otherChat, Name: "Ordinary Group", Kind: model.ChatGroup,
		LastAt: extT0.Add(30 * time.Minute),
	})
	b.msgs[otherChat] = []model.Message{{
		ID: "other1", ChatID: otherChat, SenderID: adminJID, SenderName: "Meera Nambiar",
		At: extT0.Add(30 * time.Minute), Kind: model.KindText, Text: "hello", Status: model.StatusRead,
	}}

	type msgSpec struct {
		id, jid, sender string
		fromMe          bool
	}
	specs := []msgSpec{
		{"admin1", adminJID, "Meera Nambiar", false},
		{"admin2", adminJID, "Meera Nambiar", false},
		{"device", deviceJID, "Meera Nambiar", false},
		{"super", superJID, "Super Only", false},
		{"lid", lidJID, "LID Admin", false},
		{"member", memberJID, "Joseph D'Souza", false},
		{"unknown", unknownJID, "Mystery Sender", false},
		{"me", meJID, "", true},
	}
	for i, sp := range specs {
		b.addAnnMsg(model.Message{
			ID: sp.id, ChatID: annChat.ID, SenderID: sp.jid, SenderName: sp.sender,
			FromMe: sp.fromMe, At: extT0.Add(time.Duration(i) * time.Second),
			Kind: model.KindText, Text: "post " + sp.id, Status: model.StatusRead,
		})
	}

	checkRole := func(u *ui, id string, want bool) bool {
		w := u.chatView.bound["m_"+id]
		if w == nil {
			return false
		}
		visible := w.annRole != nil && w.annRole.Visible()
		text := ""
		if w.annRole != nil {
			text = w.annRole.Text()
		}
		if want {
			return visible && text == wantCommunityAdmin
		}
		return !visible && text == ""
	}
	rolesMatch := func(u *ui, want map[string]bool) bool {
		for id, r := range want {
			if !checkRole(u, id, r) {
				return false
			}
		}
		return true
	}
	allFalse := map[string]bool{
		"admin1": false, "admin2": false, "device": false, "super": false,
		"lid": false, "member": false, "unknown": false,
	}
	pendingFalse := map[string]bool{
		"admin1": false, "super": false, "lid": false, "member": false,
	}
	afterInfo1 := map[string]bool{
		"admin1": true, "admin2": true, "device": true, "super": true,
		"lid": true, "member": false, "unknown": false,
	}
	afterInfo2 := map[string]bool{
		"admin1": false, "admin2": false, "device": false, "super": true,
		"lid": false, "member": true, "unknown": false,
	}
	received := []string{"admin1", "admin2", "device", "super", "lid", "member", "unknown"}

	var (
		mainGID      uint64
		firstState   *announcementMetaState
		firstGroup   *announcementGroup
		g3, g4, g5   *announcementGroup
		call3Ctx     context.Context
		partialSent  bool
		partialTicks int
		started2     bool
		started3     bool
		started4     bool
		staleTicks   int
		started5     bool
		lateTicks    int
		released     [5]bool
		openedOther  bool
	)
	checkCallers := func(label string) bool {
		for _, gid := range b.groupCallersOf(annChat.ID) {
			if gid == mainGID {
				failf("%s roster lookup ran on the GTK thread", label)
				return false
			}
		}
		return true
	}
	stateOf := func(u *ui) *announcementMetaState {
		s, _ := u.c.host().ext[announcementMetaExtKey].(*announcementMetaState)
		return s
	}
	closeGate := func(i int, ch chan struct{}) {
		if !released[i] {
			close(ch)
			released[i] = true
		}
	}

	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(annChat.ID),
		uiStep{"pending roster", func(u *ui) bool {
			for _, id := range append(append([]string(nil), received...), "me") {
				if u.chatView.bound["m_"+id] == nil {
					return false
				}
			}
			if got := b.groupCallCount(annChat.ID); got < 1 {
				return false
			}
			if got := b.groupCallCount(annChat.ID); got != 1 {
				failf("initial roster lookup count = %d, want 1", got)
				return true
			}
			mainGID = testGoroutineID()
			if !checkCallers("initial") {
				return true
			}
			s := stateOf(u)
			if s == nil {
				failf("no announcement metadata state")
				return true
			}
			firstState = s
			firstGroup = s.groups[annChat.ID]
			if firstGroup == nil || !firstGroup.pending || firstGroup.loaded || firstGroup.cancel == nil {
				failf("roster cache entry = %+v, want pending", firstGroup)
				return true
			}
			if len(s.groups) != 1 {
				failf("looked up %d chats before roster result: %+v", len(s.groups), s.groups)
				return true
			}
			if !rolesMatch(u, pendingFalse) {
				failf("role shown while roster lookup is pending")
				return true
			}
			w := u.chatView.bound["m_me"]
			if w.annHeader != nil && w.annHeader.Visible() {
				failf("FromMe announcement had a header")
			}
			return true
		}},
		uiStep{"release initial roster", func(u *ui) bool {
			closeGate(0, gate1)
			return true
		}},
		uiStep{"roles applied", func(u *ui) bool {
			if !rolesMatch(u, afterInfo1) {
				return false
			}
			for _, id := range []string{"admin1", "admin2", "device", "super", "lid"} {
				w := u.chatView.bound["m_"+id]
				if w.annRole == nil || !w.annRole.Visible() || w.annRole.Text() != wantCommunityAdmin ||
					w.annRole.UseMarkup() || w.annRole.Ellipsize() == 0 || !w.annRole.HasCSSClass("announcement-role") {
					failf("%s role label not shown/plain/ellipsized: %+v", id, w.annRole)
					return true
				}
				if !strings.Contains(w.annShown, "\x00"+wantCommunityAdmin+"\x00") {
					failf("%s header key lacks role: %q", id, w.annShown)
					return true
				}
			}
			for _, id := range []string{"member", "unknown"} {
				w := u.chatView.bound["m_"+id]
				if w.annRole != nil && (w.annRole.Visible() || w.annRole.Text() != "") {
					failf("%s non-admin got a role", id)
					return true
				}
				if strings.Contains(w.annShown, wantCommunityAdmin) {
					failf("%s header key kept a role: %q", id, w.annShown)
					return true
				}
			}
			w := u.chatView.bound["m_me"]
			if w.annHeader != nil && w.annHeader.Visible() {
				failf("FromMe announcement had a header")
				return true
			}
			s := stateOf(u)
			g := s.groups[annChat.ID]
			if g != firstGroup || !g.loaded || g.pending {
				failf("roster entry after result = %+v", g)
				return true
			}
			if got := b.groupCallCount(annChat.ID); got != 1 {
				failf("roster lookup repeated after result: %d", got)
				return true
			}
			return true
		}},
		uiStep{"partial chat update and unrelated group update ignored", func(u *ui) bool {
			if !partialSent {
				h := u.c.host()
				dispatchEvent(extensions, h, model.Event{Type: model.EventChatUpdate,
					Chat: &model.Chat{ID: annChat.ID, Name: "Announcements"}})
				dispatchEvent(extensions, h, model.Event{Type: model.EventChatUpdate,
					ChatID: annChat.ID, Chat: &model.Chat{ID: annChat.ID, Name: "Announcements"}})
				dispatchEvent(extensions, h, model.Event{Type: model.EventGroupUpdate, ChatID: "unrelated@g.us"})
				partialSent = true
			}
			if partialTicks++; partialTicks < 6 {
				return false
			}
			if got := b.groupCallCount(annChat.ID); got != 1 {
				failf("partial/unrelated event invalidated roster: %d calls", got)
				return true
			}
			if s := stateOf(u); s != firstState || s.groups[annChat.ID] != firstGroup {
				failf("partial/unrelated event replaced roster state")
				return true
			}
			if !rolesMatch(u, afterInfo1) {
				failf("partial/unrelated event changed roles")
				return true
			}
			if !checkCallers("initial") {
				return true
			}
			return true
		}},
		uiStep{"group update invalidates roster", func(u *ui) bool {
			if !started2 {
				b.setGroupInfo(annChat.ID, info2, nil)
				b.setGroupGate(annChat.ID, gate2)
				dispatchEvent(extensions, u.c.host(), model.Event{Type: model.EventGroupUpdate, ChatID: annChat.ID})
				started2 = true
			}
			if got := b.groupCallCount(annChat.ID); got < 2 {
				return false
			}
			if got := b.groupCallCount(annChat.ID); got != 2 {
				failf("group update roster lookup count = %d, want 2", got)
				return true
			}
			if !checkCallers("reloaded") {
				return true
			}
			s := stateOf(u)
			g := s.groups[annChat.ID]
			if g == nil || g == firstGroup || !g.pending || g.loaded {
				failf("group update did not start a fresh pending roster: %+v", g)
				return true
			}
			if s != firstState {
				failf("group update replaced session state")
				return true
			}
			if !rolesMatch(u, allFalse) {
				failf("roles not cleared while reloaded roster is pending")
				return true
			}
			return true
		}},
		uiStep{"release reloaded roster", func(u *ui) bool {
			closeGate(1, gate2)
			return true
		}},
		uiStep{"reloaded roles applied", func(u *ui) bool {
			if !rolesMatch(u, afterInfo2) {
				return false
			}
			s := stateOf(u)
			g := s.groups[annChat.ID]
			if g == nil || g == firstGroup || !g.loaded || g.pending {
				failf("reloaded roster cache entry = %+v", g)
				return true
			}
			if got := b.groupCallCount(annChat.ID); got != 2 {
				failf("roster lookup count after reload = %d", got)
				return true
			}
			w := u.chatView.bound["m_admin1"]
			if w.annRole != nil && (w.annRole.Visible() || w.annRole.Text() != "") {
				failf("demoted admin kept a role")
				return true
			}
			if strings.Contains(w.annShown, wantCommunityAdmin) {
				failf("demoted admin key kept a role: %q", w.annShown)
				return true
			}
			return true
		}},
		uiStep{"open ordinary group", func(u *ui) bool {
			if !openedOther {
				u.sidebar.Select(otherChat)
				openedOther = true
			}
			return u.chatView.ChatID() == otherChat && u.chatView.Loaded()
		}},
		uiStep{"ordinary group does not query roster", func(u *ui) bool {
			w := u.chatView.bound["m_other1"]
			if w == nil {
				return false
			}
			if got := b.groupCallCount(otherChat); got != 0 {
				failf("ordinary group queried GroupDetails %d times", got)
				return true
			}
			if w.row.HasCSSClass("announcement") || (w.annRole != nil && w.annRole.Visible()) {
				failf("ordinary group row got announcement role")
				return true
			}
			if s := stateOf(u); s != firstState || len(s.groups) != 1 {
				failf("ordinary group changed roster cache: %+v", s.groups)
				return true
			}
			return true
		}},
		stepOpen(annChat.ID),
		uiStep{"reopen uses cached roster", func(u *ui) bool {
			if !rolesMatch(u, afterInfo2) {
				return false
			}
			s := stateOf(u)
			if s != firstState || s.groups[annChat.ID] == nil || !s.groups[annChat.ID].loaded {
				failf("reopen lost cached roster")
				return true
			}
			if got := b.groupCallCount(annChat.ID); got != 2 {
				failf("reopen re-queried roster: %d calls", got)
				return true
			}
			return true
		}},
		uiStep{"start pending roster before stale result", func(u *ui) bool {
			if !started3 {
				b.setGroupInfo(annChat.ID, info1, nil)
				b.setGroupGate(annChat.ID, gate3)
				dispatchEvent(extensions, u.c.host(), model.Event{Type: model.EventGroupUpdate, ChatID: annChat.ID})
				started3 = true
			}
			if got := b.groupCallCount(annChat.ID); got < 3 {
				return false
			}
			if got := b.groupCallCount(annChat.ID); got != 3 {
				failf("pending roster lookup count = %d, want 3", got)
				return true
			}
			s := stateOf(u)
			g3 = s.groups[annChat.ID]
			if g3 == nil || !g3.pending || g3.loaded {
				failf("roster not pending: %+v", g3)
				return true
			}
			call3Ctx = b.groupContextOf(annChat.ID)
			if call3Ctx == nil || call3Ctx.Err() != nil {
				return false
			}
			if !rolesMatch(u, allFalse) {
				failf("roles not cleared for pending roster")
				return true
			}
			return true
		}},
		uiStep{"relevant chat update cancels pending roster", func(u *ui) bool {
			if !started4 {
				b.setGroupInfo(annChat.ID, info1, nil)
				b.setGroupGate(annChat.ID, gate4)
				dispatchEvent(extensions, u.c.host(), model.Event{Type: model.EventChatUpdate, Chat: &model.Chat{
					ID: annChat.ID, Name: "Announcements", Kind: model.ChatGroup,
					IsDefaultSub: true, ParentJID: "par@g.us",
				}})
				started4 = true
			}
			if got := b.groupCallCount(annChat.ID); got < 4 {
				return false
			}
			if got := b.groupCallCount(annChat.ID); got != 4 {
				failf("chat update roster lookup count = %d, want 4", got)
				return true
			}
			if !checkCallers("chat update") {
				return true
			}
			s := stateOf(u)
			g4 = s.groups[annChat.ID]
			if g4 == nil || g4 == g3 || !g4.pending || g4.loaded {
				failf("chat update did not replace pending roster: %+v", g4)
				return true
			}
			if call3Ctx == nil || call3Ctx.Err() == nil {
				failf("chat update did not cancel old roster lookup")
				return true
			}
			ctx4 := b.groupContextOf(annChat.ID)
			if ctx4 == nil || ctx4.Err() != nil {
				failf("new roster lookup context not live")
				return true
			}
			if !rolesMatch(u, allFalse) {
				failf("roles shown while roster pending")
				return true
			}
			return true
		}},
		uiStep{"release stale roster", func(u *ui) bool {
			closeGate(2, gate3)
			return true
		}},
		uiStep{"stale roster ignored", func(u *ui) bool {
			if b.groupDoneCount(annChat.ID) < 3 {
				return false
			}
			if staleTicks++; staleTicks < 6 {
				return false
			}
			s := stateOf(u)
			if s.groups[annChat.ID] != g4 || !g4.pending || g4.loaded {
				failf("stale roster result changed cache: %+v", s.groups[annChat.ID])
				return true
			}
			if !rolesMatch(u, allFalse) {
				failf("stale roster result applied roles")
				return true
			}
			if got := b.groupCallCount(annChat.ID); got != 4 {
				failf("stale result restarted roster lookup: %d", got)
				return true
			}
			return true
		}},
		uiStep{"release final roster", func(u *ui) bool {
			closeGate(3, gate4)
			return true
		}},
		uiStep{"chat update roster applied", func(u *ui) bool {
			if !rolesMatch(u, afterInfo1) {
				return false
			}
			s := stateOf(u)
			g := s.groups[annChat.ID]
			if g != g4 || !g.loaded || g.pending {
				failf("final roster not applied: %+v", g)
				return true
			}
			if got := b.groupCallCount(annChat.ID); got != 4 {
				failf("roster lookup count after chat update = %d", got)
				return true
			}
			return true
		}},
		uiStep{"start pending roster before logout", func(u *ui) bool {
			if !started5 {
				b.setGroupInfo(annChat.ID, info1, nil)
				b.setGroupGate(annChat.ID, gate5)
				dispatchEvent(extensions, u.c.host(), model.Event{Type: model.EventGroupUpdate, ChatID: annChat.ID})
				started5 = true
			}
			if got := b.groupCallCount(annChat.ID); got < 5 {
				return false
			}
			if got := b.groupCallCount(annChat.ID); got != 5 {
				failf("pre-logout roster lookup count = %d, want 5", got)
				return true
			}
			s := stateOf(u)
			g5 = s.groups[annChat.ID]
			if g5 == nil || g5 == g4 || !g5.pending || g5.loaded {
				failf("pre-logout roster not pending: %+v", g5)
				return true
			}
			ctx := b.groupContextOf(annChat.ID)
			if ctx == nil || ctx.Err() != nil {
				return false
			}
			if !rolesMatch(u, allFalse) {
				failf("roles not cleared before logout")
				return true
			}
			return true
		}},
		uiStep{"logout cancels roster and clears metadata", func(u *ui) bool {
			h := u.c.host()
			ctx := b.groupContextOf(annChat.ID)
			if ctx == nil || ctx.Err() != nil {
				failf("roster lookup not live before logout")
				return true
			}
			dispatchEvent(extensions, h, model.Event{Type: model.EventLoggedOut})
			if _, ok := h.ext[announcementMetaExtKey]; ok {
				failf("announcement metadata survived logout")
				return true
			}
			if ctx.Err() == nil {
				failf("pending roster lookup not canceled at logout")
				return true
			}
			if !rolesMatch(u, allFalse) {
				failf("roles survived logout")
				return true
			}
			return true
		}},
		uiStep{"late roster ignored", func(u *ui) bool {
			closeGate(4, gate5)
			if b.groupDoneCount(annChat.ID) < 5 {
				return false
			}
			if lateTicks++; lateTicks < 6 {
				return false
			}
			if _, ok := u.c.host().ext[announcementMetaExtKey]; ok {
				failf("late roster recreated metadata state")
				return true
			}
			if !rolesMatch(u, allFalse) {
				failf("late roster result applied roles after logout")
				return true
			}
			if got := b.groupCallCount(annChat.ID); got != 5 {
				failf("late roster lookup count = %d", got)
				return true
			}
			return true
		}},
	)...)
}

type announcementOnlyIdentityBackend struct{ *extBackend }

func (b *announcementOnlyIdentityBackend) ContactIdentity(context.Context, string) (model.ContactIdentity, error) {
	return model.ContactIdentity{}, nil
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

// TestAnnouncementAdminRoleUnavailableGTK: failed, empty and unsupported
// roster lookups show no role line and are cached (no retry on reopen).
func TestAnnouncementAdminRoleUnavailableGTK(t *testing.T) {
	const adminJID = "919800050401@s.whatsapp.net"
	cases := []struct {
		name string
		info model.GroupInfo
		err  error
	}{
		{"offline error", model.GroupInfo{}, errors.New("offline")},
		{"empty roster", model.GroupInfo{JID: annChat.ID, IsDefaultSub: true}, nil},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			isolateExtensions(t)
			registerAnnouncementMeta()
			b := newAnnRoleBackend()
			b.setGroupInfo(annChat.ID, tc.info, tc.err)
			b.addAnnMsg(model.Message{
				ID: "post1", ChatID: annChat.ID, SenderID: adminJID, SenderName: "Meera Nambiar",
				At: extT0.Add(time.Minute), Kind: model.KindText, Text: "post", Status: model.StatusRead,
			})
			var ticks int
			runUISteps(t, b, Options{}, steps(
				stepLoaded,
				stepOpen(annChat.ID),
				uiStep{"no role after failed roster", func(u *ui) bool {
					w := u.chatView.bound["m_post1"]
					if w == nil || b.groupCallCount(annChat.ID) < 1 || b.groupDoneCount(annChat.ID) < 1 {
						return false
					}
					s, _ := u.c.host().ext[announcementMetaExtKey].(*announcementMetaState)
					if s == nil {
						failf("no announcement metadata state")
						return true
					}
					g := s.groups[annChat.ID]
					if g == nil || g.pending || !g.loaded {
						return false
					}
					if w.annRole != nil && (w.annRole.Visible() || w.annRole.Text() != "") {
						failf("role shown for %s", tc.name)
						return true
					}
					if strings.Contains(w.annShown, wantCommunityAdmin) {
						failf("role in header key for %s: %q", tc.name, w.annShown)
						return true
					}
					return true
				}},
				uiStep{"cached after failure", func(u *ui) bool {
					if ticks++; ticks < 5 {
						return false
					}
					if got := b.groupCallCount(annChat.ID); got != 1 {
						failf("failed roster re-queried %d times", got)
						return true
					}
					return true
				}},
			)...)
		})
	}

	t.Run("unsupported backend", func(t *testing.T) {
		isolateExtensions(t)
		registerAnnouncementMeta()
		b := &announcementOnlyIdentityBackend{extBackend: newExtBackend()}
		addAnnouncementFixture(b.extBackend, adminJID, "post1")
		runUISteps(t, b, Options{}, steps(
			stepLoaded,
			stepOpen(annChat.ID),
			uiStep{"no group service", func(u *ui) bool {
				w := u.chatView.bound["m_post1"]
				if w == nil {
					return false
				}
				s, _ := u.c.host().ext[announcementMetaExtKey].(*announcementMetaState)
				if s == nil {
					failf("no announcement metadata state")
					return true
				}
				g := s.groups[annChat.ID]
				if g == nil || g.pending || !g.loaded {
					failf("unsupported roster not cached: %+v", g)
					return true
				}
				if w.annRole != nil && (w.annRole.Visible() || w.annRole.Text() != "") {
					failf("role shown without group service")
					return true
				}
				return true
			}},
		)...)
	})
}

func TestAnnouncementGroupStaleSession(t *testing.T) {
	h := &Host{chat: &ChatView{ctl: &chatController{}}}
	s := announcementMetaFor(h)
	if s == nil {
		t.Fatal("no metadata state")
	}
	g := &announcementGroup{chatID: annChat.ID}
	s.groups[annChat.ID] = g
	h.chat.ctl.session.Add(1)
	s.applyGroup(g, model.GroupInfo{Members: []model.Member{{JID: "a@s.whatsapp.net", IsAdmin: true}}})
	if g.loaded || len(g.info.Members) != 0 {
		t.Fatal("result from an older session was applied")
	}
	s2 := announcementMetaFor(h)
	if s2 == s || !s.closed || s2 == nil {
		t.Fatal("stale state not replaced and closed")
	}
	s2.applyGroup(g, model.GroupInfo{Members: []model.Member{{JID: "b@s.whatsapp.net", IsAdmin: true}}})
	if g.loaded || len(g.info.Members) != 0 {
		t.Fatal("result for a replaced entry was applied")
	}
	child, cancel := context.WithCancel(s2.ctx)
	defer cancel()
	g2 := &announcementGroup{chatID: annChat.ID, cancel: cancel}
	s2.groups[annChat.ID] = g2
	s2.applyGroup(g2, model.GroupInfo{Members: []model.Member{{JID: "c@s.whatsapp.net", IsAdmin: true}}})
	if !g2.loaded || len(g2.info.Members) != 1 {
		t.Fatal("current entry result not applied")
	}
	closeAnnouncementMeta(h)
	if _, ok := h.ext[announcementMetaExtKey]; ok {
		t.Fatal("state survived close")
	}
	if s2.ctx.Err() == nil || child.Err() == nil {
		t.Fatal("close did not cancel group lookups/context")
	}
	s2.applyGroup(g2, model.GroupInfo{})
	if len(g2.info.Members) != 1 {
		t.Fatal("result applied to a closed state")
	}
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
		if w.annAvatar.id != "" || w.annAvatar.image != nil || !w.annAvatar.icon.Visible() {
			t.Fatal("released announcement row kept stale avatar state")
		}
		v := newView(annChat, w, false) // unbound but still pooled by the list
		b.setAvatar(senderJID, "", nil) // the picture was removed
		v.pictureChanged(senderJID)
		w.bind(msgRow(annMsg("2", senderJID, false)), true)
		b.waitAvatarCalls(t, senderJID, 2)
		b.waitAvatarDone(t, senderJID, 2)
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
		if w.avatar.id != "" || w.avatar.image != nil || !w.avatar.icon.Visible() {
			t.Fatal("released group row kept stale avatar state")
		}
		v := newView(groupChat, w, false)
		b.setAvatar(senderJID, "", nil) // picture removed while released
		v.pictureChanged(senderJID)
		grpMsg.ID = "2"
		w.bind(msgRow(grpMsg), true)
		b.waitAvatarCalls(t, senderJID, 2)
		b.waitAvatarDone(t, senderJID, 2)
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
