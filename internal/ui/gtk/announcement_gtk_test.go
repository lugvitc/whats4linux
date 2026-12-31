// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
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
