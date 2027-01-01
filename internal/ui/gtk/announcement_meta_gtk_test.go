// GTK tests of who wrote an announcement: the sender's name, number and
// role in the header (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// annMetaBackend serves one announcement group and counts what is asked.
type annMetaBackend struct {
	*extBackend

	mmu     sync.Mutex
	admins  []string
	err     error
	people  map[string]model.ContactIdentity
	gate    chan struct{} // answers wait for it when set
	groups  []string      // groups whose members were asked for
	asked   map[string]int
	waiting int // answers at the gate
}

func newAnnMetaBackend(msgs ...model.Message) *annMetaBackend {
	b := &annMetaBackend{extBackend: newExtBackend(), people: map[string]model.ContactIdentity{}, asked: map[string]int{}}
	chat := annChat
	chat.LastAt = extT0.Add(time.Hour)
	b.chats = append(b.chats, chat)
	for i, m := range msgs {
		m.ChatID, m.Kind, m.Text, m.Status = annChat.ID, model.KindText, "post "+m.ID, model.StatusRead
		m.At = extT0.Add(time.Duration(i) * time.Minute)
		b.msgs[annChat.ID] = append(b.msgs[annChat.ID], m)
	}
	return b
}

func (b *annMetaBackend) set(f func()) {
	b.mmu.Lock()
	defer b.mmu.Unlock()
	f()
}

func (b *annMetaBackend) wait(gate chan struct{}) {
	if gate == nil {
		return
	}
	b.set(func() { b.waiting++ })
	<-gate
	b.set(func() { b.waiting-- })
}

func (b *annMetaBackend) GroupDetails(_ context.Context, id string) (info model.GroupInfo, err error) {
	var gate chan struct{}
	b.set(func() {
		b.groups = append(b.groups, id)
		info, err, gate = model.GroupInfo{JID: id, IsDefaultSub: true}, b.err, b.gate
		for _, jid := range b.admins {
			info.Members = append(info.Members, model.Member{JID: jid, IsAdmin: true})
		}
		info.Members = append(info.Members, model.Member{JID: "member@s.whatsapp.net"}, model.Member{IsAdmin: true})
	})
	b.wait(gate)
	return info, err
}

func (b *annMetaBackend) LeaveGroup(context.Context, string) error { return nil }

func (b *annMetaBackend) ContactIdentity(_ context.Context, jid string) (id model.ContactIdentity, err error) {
	var gate chan struct{}
	b.set(func() {
		b.asked[jid]++
		id, gate = b.people[jid], b.gate
		if strings.HasPrefix(jid, "broken") {
			err = errors.New("no such table")
		}
	})
	b.wait(gate)
	return id, err
}

func (b *annMetaBackend) groupCalls() (n int) {
	b.set(func() { n = len(b.groups) })
	return n
}

// annLine is the header of message id as it is read: "name|number|role",
// "" while its row is not on screen.
func annLine(u *ui, id string) string {
	w := u.chatView.bound["m_"+id]
	if w == nil || w.annHeader == nil {
		return ""
	}
	parts := []string{w.annName.Text(), "", ""}
	if w.annPhone.Visible() {
		parts[1] = w.annPhone.Text()
	}
	if w.annRole.Visible() {
		parts[2] = w.annRole.Text()
	}
	return strings.Join(parts, "|")
}

// stepAnnLines waits until the headers read as wanted ("id", "line", ...).
func stepAnnLines(name string, want ...string) uiStep {
	return uiStep{name, func(u *ui) bool {
		for i := 0; i < len(want); i += 2 {
			if annLine(u, want[i]) != want[i+1] {
				return false
			}
		}
		return true
	}}
}

func stepEvent(name string, ev model.Event) uiStep {
	return uiStep{name, func(u *ui) bool {
		dispatchEvent(extensions, u.c.host(), ev)
		return true
	}}
}

// TestAnnouncementSenderLine: only a name from the address book stands
// alone; one the sender chose is marked and has the number beside it, and
// no name can change how the line reads.
func TestAnnouncementSenderLine(t *testing.T) {
	const phone = "+91 79044 30970"
	for _, c := range []struct {
		what  string
		id    *model.ContactIdentity
		shown string
		name  string
		phone string
	}{
		{"not looked up yet", nil, "Meera", "Meera", ""},
		{"not looked up yet, no name", nil, "", "~ Unknown", ""},
		{"saved", &model.ContactIdentity{Name: "Meera Nambiar", PushName: "M", Phone: phone}, "M", "Meera Nambiar", ""},
		{"own name of a stranger", &model.ContactIdentity{PushName: "Krypton KK", Phone: phone}, "", "~ Krypton KK", phone},
		{"stranger calls himself Mom", &model.ContactIdentity{PushName: "Mom", Phone: phone}, "Mom", "~ Mom", phone},
		{"name only in the message", &model.ContactIdentity{Phone: phone}, "Sam", "~ Sam", phone},
		{"name only in the message, no number", &model.ContactIdentity{}, "Sam", "~ Sam", ""},
		{"number only", &model.ContactIdentity{Phone: phone}, "", phone, ""},
		{"number is also the name shown", &model.ContactIdentity{Phone: phone}, phone, phone, ""},
		{"number known only to the chat", &model.ContactIdentity{}, phone, phone, ""},
		{"a number as the own name", &model.ContactIdentity{PushName: "+44 20 7946 0958", Phone: phone}, "", "~ +44 20 7946 0958", phone},
		{"nothing", &model.ContactIdentity{}, " \n\t ", "~ Unknown", ""},
		{"blank saved name", &model.ContactIdentity{Name: " \u200e ", PushName: "Kim", Phone: phone}, "", "~ Kim", phone},
		{"markup", &model.ContactIdentity{Name: "<b>Boss</b>"}, "", "<b>Boss</b>", ""},
		{"lines and controls", &model.ContactIdentity{PushName: " Kr\r\nyp\x00t\u2028o\u2029n\x1b "}, "", "~ Kr  yp t o n", ""},
		{"turned round", &model.ContactIdentity{PushName: "Eve\u202e gnp\u2066.exe\u2069", Phone: phone}, "", "~ Eve gnp.exe", phone},
		{"right to left", &model.ContactIdentity{PushName: "\u200fفاطمة", Phone: phone}, "", "~ فاطمة", phone},
		{"broken text", &model.ContactIdentity{Name: "Al\xffice"}, "", "Al\uFFFDice", ""},
		{"emoji kept whole", &model.ContactIdentity{Name: "👩\u200d🚀"}, "", "👩\u200d🚀", ""},
	} {
		if name, phone := announcementSender(c.id, c.shown); name != c.name || phone != c.phone {
			t.Errorf("%s: %q %q, want %q %q", c.what, name, phone, c.name, c.phone)
		}
	}
}

// TestAnnouncementSenders: a sender is looked up once, off the main
// thread, however many posts they wrote; the headers follow.
func TestAnnouncementSenders(t *testing.T) {
	isolateExtensions(t)
	registerAnnouncementMeta()
	post := func(id, sender, name string) model.Message {
		return model.Message{ID: id, SenderID: sender + "@s.whatsapp.net", SenderName: name}
	}
	b := newAnnMetaBackend(post("1", "a", "Ann"), post("2", "a", "Ann"), post("3", "b", "Bo"), post("4", "broken", "Cy"),
		model.Message{ID: "5", FromMe: true})
	b.people["a@s.whatsapp.net"] = model.ContactIdentity{Name: "Ann (work)", PushName: "Ann", Phone: "+1 555 0100"}
	b.people["b@s.whatsapp.net"] = model.ContactIdentity{PushName: "Bo", Phone: "+1 555 0101"}
	gate := make(chan struct{})
	b.gate = gate
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(annChat.ID),
		stepAnnLines("before the answers", "1", "Ann||", "2", "Ann||", "3", "Bo||", "4", "Cy||"),
		uiStep{"answers", func(*ui) bool { close(gate); return true }},
		stepAnnLines("names", "1", "Ann (work)||", "2", "Ann (work)||", "3", "~ Bo|+1 555 0101|", "4", "~ Cy||"),
		uiStep{"own post", func(u *ui) bool {
			if w := u.chatView.bound["m_5"]; w != nil && w.annHeader != nil && w.annHeader.Visible() {
				failf("our own post has a sender")
			}
			return true
		}},
		stepOpen("grp@g.us"),
		stepOpen(annChat.ID),
		stepAnnLines("names after opening again", "1", "Ann (work)||", "3", "~ Bo|+1 555 0101|", "4", "~ Cy||"),
	)...)
	for jid, n := range b.asked {
		if n != 1 {
			t.Errorf("%s looked up %d times", jid, n)
		}
	}
	if len(b.asked) != 3 {
		t.Errorf("looked up %v", b.asked)
	}
}

// TestAnnouncementRoleKeptOnChatUpdate: every message, receipt and
// reaction in the chat publishes EventChatUpdate. It says nothing about the
// admins: the role stays and nobody is asked again.
func TestAnnouncementRoleKeptOnChatUpdate(t *testing.T) {
	isolateExtensions(t)
	registerAnnouncementMeta()
	b := newAnnMetaBackend(model.Message{ID: "1", SenderID: "a@s.whatsapp.net", SenderName: "Ann"})
	b.admins = []string{"a@s.whatsapp.net"}
	sent := 0
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(annChat.ID),
		stepAnnLines("role", "1", "~ Ann||Community admin"),
		uiStep{"chat updates", func(u *ui) bool {
			if got := annLine(u, "1"); got != "~ Ann||Community admin" {
				failf("%q after chat update %d", got, sent)
			}
			if sent++; sent > 20 {
				return true
			}
			chat := annChat
			dispatchEvent(extensions, u.c.host(), model.Event{Type: model.EventChatUpdate, ChatID: chat.ID, Chat: &chat})
			return false
		}},
	)...)
	if n := b.groupCalls(); n != 1 {
		t.Fatalf("the member list was asked for %d times, want once", n)
	}
}

// TestAnnouncementAdminsFollowGroup: who is an admin follows the member
// list. What was known stays while it is read again, the newest answer
// wins, and a change of the community counts as well.
func TestAnnouncementAdminsFollowGroup(t *testing.T) {
	isolateExtensions(t)
	registerAnnouncementMeta()
	b := newAnnMetaBackend(
		model.Message{ID: "1", SenderID: "a@s.whatsapp.net", SenderName: "Ann"},
		model.Message{ID: "2", SenderID: "b@s.whatsapp.net", SenderName: "Bo"},
		model.Message{ID: "3", SenderID: "member@s.whatsapp.net", SenderName: "Cy"},
		model.Message{ID: "4", SenderID: "a@lid", SenderName: "Di"}, // not known to be the same person
		model.Message{ID: "5", SenderName: "Nobody"},
	)
	b.admins = []string{"a@s.whatsapp.net"}
	const admin = "||Community admin"
	slow := make(chan struct{})
	waiting := func(n int) uiStep {
		return uiStep{fmt.Sprintf("%d asked", n), func(*ui) (ok bool) {
			b.set(func() { ok = b.waiting == n })
			return ok
		}}
	}
	settle := 0
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(annChat.ID),
		stepAnnLines("roles", "1", "~ Ann"+admin, "2", "~ Bo||", "3", "~ Cy||", "4", "~ Di||", "5", "Nobody||"),
		stepEvent("another group", model.Event{Type: model.EventGroupUpdate, ChatID: "grp@g.us"}),
		stepEvent("no group", model.Event{Type: model.EventGroupUpdate}),
		stepEvent("connected", model.Event{Type: model.EventStatus, Status: model.LoginConnected}),
		uiStep{"nobody asked", func(*ui) bool {
			if n := b.groupCalls(); n != 1 {
				failf("asked %d times", n)
			}
			b.set(func() { b.gate = slow })
			return true
		}},
		stepEvent("group changed", model.Event{Type: model.EventGroupUpdate, ChatID: annChat.ID}),
		waiting(1), // the slow answer still has Ann
		uiStep{"Bo takes over", func(u *ui) bool {
			if got := annLine(u, "1"); got != "~ Ann"+admin {
				failf("while asking again: %q", got)
			}
			b.set(func() { b.gate, b.admins = nil, []string{"b@s.whatsapp.net"} })
			return true
		}},
		stepEvent("community changed", model.Event{Type: model.EventGroupUpdate, ChatID: annChat.ParentJID}),
		stepAnnLines("new admin", "1", "~ Ann||", "2", "~ Bo"+admin, "3", "~ Cy||"),
		uiStep{"slow answer", func(*ui) bool { close(slow); return true }},
		waiting(0),
		uiStep{"too late", func(u *ui) bool {
			if got := annLine(u, "1") + " " + annLine(u, "2"); got != "~ Ann|| ~ Bo"+admin {
				failf("an old answer replaced a newer one: %q", got)
			}
			settle++
			return settle > 5
		}},
	)...)
	if !slices.Equal(b.groups, []string{annChat.ID, annChat.ID, annChat.ID}) {
		t.Fatalf("asked for %v", b.groups)
	}
}

// TestAnnouncementAdminsUnknown: without a member list nobody is called an
// admin. A failed lookup is repeated when connected, not by every row.
func TestAnnouncementAdminsUnknown(t *testing.T) {
	isolateExtensions(t)
	registerAnnouncementMeta()
	b := newAnnMetaBackend(model.Message{ID: "1", SenderID: "a@s.whatsapp.net", SenderName: "Ann"})
	b.admins, b.err = []string{"a@s.whatsapp.net"}, errors.New("offline")
	asked := func(n int) uiStep {
		return uiStep{fmt.Sprintf("asked %d times", n), func(u *ui) bool {
			a := announcementMetaOf(u.c.host())
			return b.groupCalls() == n && a.admins[annChat.ID].failed
		}}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(annChat.ID),
		asked(1),
		stepAnnLines("no role", "1", "~ Ann||"),
		uiStep{"rows bound again", func(u *ui) bool {
			for range 10 {
				u.chatView.restyle()
			}
			if n := b.groupCalls(); n != 1 {
				failf("asked %d times", n)
			}
			b.set(func() { b.err = nil })
			return true
		}},
		stepEvent("connecting", model.Event{Type: model.EventStatus, Status: model.LoginConnecting}),
		stepEvent("connected", model.Event{Type: model.EventStatus, Status: model.LoginConnected}),
		stepAnnLines("role", "1", "~ Ann||Community admin"),
		uiStep{"offline again", func(*ui) bool { b.set(func() { b.err = errors.New("offline") }); return true }},
		stepEvent("group changed", model.Event{Type: model.EventGroupUpdate, ChatID: annChat.ID}),
		asked(3),
		stepAnnLines("nobody is sure to be one", "1", "~ Ann||"),
	)...)
}

// TestAnnouncementAnswersAfterLogout: what was asked for one account does
// not reach the next.
func TestAnnouncementAnswersAfterLogout(t *testing.T) {
	isolateExtensions(t)
	registerAnnouncementMeta()
	b := newAnnMetaBackend(model.Message{ID: "1", SenderID: "a@s.whatsapp.net", SenderName: "Ann"})
	b.admins = []string{"a@s.whatsapp.net"}
	b.people["a@s.whatsapp.net"] = model.ContactIdentity{Name: "Ann (work)"}
	gate := make(chan struct{})
	b.gate = gate
	settle := 0
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(annChat.ID),
		stepAnnLines("asked", "1", "Ann||"),
		uiStep{"both wait", func(*ui) (ok bool) { b.set(func() { ok = b.waiting == 2 }); return ok }},
		uiStep{"logout", func(u *ui) bool {
			u.c.host().resetExt()
			close(gate)
			return true
		}},
		uiStep{"answers", func(u *ui) (ok bool) {
			if b.set(func() { ok = b.waiting == 0 }); !ok {
				return false
			}
			if got := annLine(u, "1"); got != "Ann||" {
				failf("%q after logout", got)
			}
			settle++
			return settle > 5
		}},
	)...)
}

// TestAnnouncementSendersBounded: the senders remembered do not grow
// without end.
func TestAnnouncementSendersBounded(t *testing.T) {
	q := make(postQueue, 1)
	h := (&Context{Ctx: context.Background(), Backend: newAnnMetaBackend(), Post: q.post}).host()
	a := announcementMetaOf(h)
	for i := range maxNames {
		a.people[fmt.Sprint(i)] = nil
	}
	if a.person("") != nil || a.person("1") != nil || len(a.people) != maxNames {
		t.Fatal("a known sender was looked up")
	}
	if a.person("new@s.whatsapp.net"); len(a.people) != 1 {
		t.Fatalf("%d senders remembered", len(a.people))
	}
	q.runOne(t)
	if a.person("new@s.whatsapp.net") == nil {
		t.Fatal("answer not kept")
	}
}

// TestAnnouncementHeaderRecycled: a row shows nothing of the sender it had
// before, in an announcement group or an ordinary one.
func TestAnnouncementHeaderRecycled(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	w := annRow(annChat)
	a := announcementMetaOf(w.c.host())
	a.people["a@s.whatsapp.net"] = &model.ContactIdentity{PushName: "Ann", Phone: "+1 555 0100"}
	a.people["b@s.whatsapp.net"] = &model.ContactIdentity{Name: "Bo"}
	a.admins[annChat.ID] = &communityAdmins{jids: map[string]bool{"a@s.whatsapp.net": true}}
	bind := func(chat model.Chat, sender string) {
		w.chat = func() model.Chat { return chat }
		w.bind(msgRow(model.Message{ID: sender, Kind: model.KindText, Text: "x", SenderID: sender + "@s.whatsapp.net", SenderName: sender}), true)
	}
	bind(annChat, "a")
	if w.annName.Text() != "~ Ann" || w.annPhone.Text() != "+1 555 0100" || !w.annPhone.Visible() || !w.annRole.Visible() {
		t.Fatalf("admin: %q %q role %v", w.annName.Text(), w.annPhone.Text(), w.annRole.Visible())
	}
	if w.annRole.Text() != "Community admin" || w.annRole.UseMarkup() || w.annPhone.UseMarkup() {
		t.Fatalf("role %q", w.annRole.Text())
	}
	bind(annChat, "b")
	if w.annName.Text() != "Bo" || w.annPhone.Visible() || w.annRole.Visible() {
		t.Fatalf("contact: %q number %v role %v", w.annName.Text(), w.annPhone.Visible(), w.annRole.Visible())
	}
	bind(annChat, "a")
	bind(groupChat, "a")
	if w.annHeader.Visible() {
		t.Fatal("an ordinary group shows the header")
	}
}
