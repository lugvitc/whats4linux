package gtkui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

func TestInfoKindOf(t *testing.T) {
	cases := []struct {
		chat model.Chat
		kind infoKind
		ok   bool
	}{
		{model.Chat{ID: "1@s.whatsapp.net", Kind: model.ChatDirect}, infoContact, true},
		{model.Chat{ID: "1@lid", Kind: model.ChatDirect}, infoContact, true},
		{model.Chat{ID: "g@g.us", Kind: model.ChatGroup}, infoGroup, true},
		{model.Chat{ID: "g@g.us", Kind: model.ChatGroup, ParentJID: "c@g.us"}, infoGroup, true},
		{model.Chat{ID: "g@g.us", Kind: model.ChatGroup, ParentJID: "c@g.us", IsDefaultSub: true}, infoGroup, true},
		{model.Chat{ID: "c@g.us", Kind: model.ChatGroup, IsParent: true}, 0, false},
		{model.Chat{ID: "c@g.us", Kind: model.ChatCommunity}, 0, false},
		{model.Chat{ID: "1@newsletter", Kind: model.ChatNewsletter}, infoChannel, true},
		{model.Chat{ID: "1@newsletter", Kind: model.ChatDirect}, infoChannel, true},
		// A channel opened by JID alone (no chat record: the zero kind), as
		// the transient list entry completes it, and whatever kind a stale
		// record may carry: the JID decides.
		{model.Chat{ID: "120363400000000001@newsletter"}, infoChannel, true},
		{transientChat(model.Chat{ID: "120363400000000001@newsletter"}), infoChannel, true},
		{model.Chat{ID: "1@newsletter", Kind: model.ChatGroup}, infoChannel, true},
		{model.Chat{ID: "1@newsletter", Kind: model.ChatGroup, IsParent: true}, infoChannel, true},
		{model.Chat{ID: "1@newsletter", Kind: model.ChatCommunity}, infoChannel, true},
		{model.Chat{ID: "1@newsletter", Kind: model.ChatBroadcast}, infoChannel, true},
		{model.Chat{ID: "1@newsletter", Kind: model.ChatKind(99)}, infoChannel, true},
		{model.Chat{ID: "odd", Kind: model.ChatNewsletter}, infoChannel, true},
		// Only the server part counts.
		{model.Chat{ID: "newsletter@s.whatsapp.net", Kind: model.ChatDirect}, infoContact, true},
		// A community's announcement group is a group; its parent has no panel.
		{model.Chat{ID: "ann@g.us", Kind: model.ChatGroup, ParentJID: "c@g.us", ParentName: "C", IsDefaultSub: true}, infoGroup, true},
		{model.Chat{ID: "c@g.us", Kind: model.ChatGroup, ParentJID: "c@g.us", IsParent: true, IsDefaultSub: true}, 0, false},
		{transientChat(model.Chat{ID: "g@g.us"}), infoGroup, true},
		{transientChat(model.Chat{ID: "1@s.whatsapp.net"}), infoContact, true},
		{transientChat(model.Chat{ID: "status@broadcast"}), 0, false},
		{model.Chat{ID: "list@broadcast", Kind: model.ChatBroadcast}, 0, false},
		{model.Chat{ID: strings.Repeat("9", 4096) + "@newsletter", Kind: model.ChatNewsletter}, infoChannel, true},
		{model.Chat{ID: "status@broadcast", Kind: model.ChatBroadcast}, 0, false},
		{model.Chat{ID: "status@broadcast", Kind: model.ChatDirect}, 0, false},
		{model.Chat{ID: "", Kind: model.ChatDirect}, 0, false},
		{model.Chat{ID: "  ", Kind: model.ChatGroup}, 0, false},
		{model.Chat{ID: "x", Kind: model.ChatKind(99)}, 0, false},
	}
	for _, c := range cases {
		k, ok := infoKindOf(c.chat)
		if ok != c.ok || (ok && k != c.kind) {
			t.Errorf("infoKindOf(%+v) = %v, %v", c.chat, k, ok)
		}
		if hasChatInfo(c.chat) != c.ok {
			t.Errorf("hasChatInfo(%q)", c.chat.ID)
		}
		// A timer exists exactly for the chats with contact or group info.
		if want := c.ok && c.kind != infoChannel; hasDisappearingTimer(c.chat) != want {
			t.Errorf("hasDisappearingTimer(%+v) = %v", c.chat, !want)
		}
	}
	if infoTitle(infoContact) != "Contact info" || infoTitle(infoGroup) != "Group info" || infoTitle(infoChannel) != "Channel info" {
		t.Error("titles")
	}
	if reportLabel(infoContact) != "Report contact" || reportLabel(infoGroup) != "Report group" || reportLabel(infoChannel) != "Report channel" {
		t.Error("report labels")
	}
}

func TestContactDisplayName(t *testing.T) {
	cases := []struct {
		ci       model.ContactInfo
		fallback string
		display  string
		action   string
	}{
		{model.ContactInfo{Name: "Alice", PushName: "Ali", Phone: "+1"}, "Chat", "Alice", "Alice"},
		{model.ContactInfo{PushName: " Ali ", Phone: "+1"}, "Chat", "~ Ali", "+1"},
		{model.ContactInfo{Phone: "+1"}, "Chat", "Chat", "+1"},
		{model.ContactInfo{Phone: "+1"}, " ", "+1", "+1"},
		{model.ContactInfo{}, "", "", "contact"},
		{model.ContactInfo{}, "Chat", "Chat", "Chat"},
		{model.ContactInfo{Name: "  "}, "", "", "contact"},
		{model.ContactInfo{Name: "अनन्या 🌸"}, "", "अनन्या 🌸", "अनन्या 🌸"},
	}
	for _, c := range cases {
		if got := contactDisplayName(c.ci, c.fallback); got != c.display {
			t.Errorf("contactDisplayName(%+v, %q) = %q, want %q", c.ci, c.fallback, got, c.display)
		}
		if got := contactActionName(c.ci, c.fallback); got != c.action {
			t.Errorf("contactActionName(%+v, %q) = %q, want %q", c.ci, c.fallback, got, c.action)
		}
	}
	if got := contactPhone(model.ContactInfo{Phone: " +1 555 "}, "x"); got != "+1 555" {
		t.Errorf("phone %q", got)
	}
	if got := contactPhone(model.ContactInfo{}, "15551234@s.whatsapp.net"); got != "+15551234" {
		t.Errorf("phone from jid %q", got)
	}
	for _, jid := range []string{"123@lid", "", "garbage", "g@g.us"} {
		if got := contactPhone(model.ContactInfo{}, jid); got != "" {
			t.Errorf("phone of %q = %q", jid, got)
		}
	}
	if aboutText(model.ContactInfo{About: " Hi "}) != "Hi" || aboutText(model.ContactInfo{About: "  "}) != "No about info" {
		t.Error("about")
	}
	if blockLabel("Al", false) != "Block Al" || blockLabel("Al", true) != "Unblock Al" {
		t.Error("block labels")
	}
}

func TestDisappearingLabel(t *testing.T) {
	cases := map[time.Duration]string{
		0: "Off", -time.Hour: "Off",
		24 * time.Hour: "24 hours", 7 * 24 * time.Hour: "7 days", 90 * 24 * time.Hour: "90 days",
		time.Hour: "1 hour", 2 * time.Hour: "2 hours", time.Minute: "1 hour", 90 * time.Minute: "2 hours",
		48 * time.Hour: "2 days", 25 * time.Hour: "25 hours",
	}
	for d, want := range cases {
		if got := disappearingLabel(d); got != want {
			t.Errorf("disappearingLabel(%v) = %q, want %q", d, got, want)
		}
	}
	for _, d := range model.DisappearingTimers {
		if disappearingLabel(d) == "" {
			t.Errorf("no label for %v", d)
		}
	}
}

func TestConfirmSpecs(t *testing.T) {
	b := blockConfirm("Alice", false)
	if b.Title != "Block Alice?" || !strings.Contains(b.Body, "no longer be able") || !b.Danger || b.Check != "" || b.Confirm != "Block" {
		t.Errorf("block %+v", b)
	}
	u := blockConfirm("Alice", true)
	if u.Title != "Unblock Alice?" || u.Danger || u.Confirm != "Unblock" {
		t.Errorf("unblock %+v", u)
	}
	e := exitConfirm("Team 🚀")
	if e.Title != `Exit "Team 🚀"?` || !strings.Contains(e.Body, "Only group admins") || !e.Danger {
		t.Errorf("exit %+v", e)
	}
	long := strings.Repeat("x", 10<<10)
	if got := blockConfirm(long, false).Title; len(got) != len(long)+len("Block ?") {
		t.Error("long name")
	}
}

func TestReportNotice(t *testing.T) {
	c := reportNotice(infoContact, "Bob", true)
	if c.Title != "Reporting isn't available" || c.Cancel != "OK" || c.Confirm != "Block contact" || !c.Danger ||
		!c.SafeDefault || c.Check != "" || !strings.Contains(c.Body, "can't report chats") ||
		!strings.Contains(c.Body, "Bob") || !strings.Contains(c.Body, "WhatsApp on your phone") {
		t.Errorf("contact notice %+v", c)
	}
	g := reportNotice(infoGroup, "Team 🚀", true)
	if g.Confirm != "Exit group" || !g.Danger || !strings.Contains(g.Body, `"Team 🚀"`) {
		t.Errorf("group notice %+v", g)
	}
	// A channel has no alternative to offer: never a confirm button.
	for _, alt := range []bool{false, true} {
		ch := reportNotice(infoChannel, "Tech Daily 📰", alt)
		if ch.Title != "Reporting isn't available" || ch.Confirm != "" || ch.Danger || ch.Cancel != "OK" || !ch.SafeDefault ||
			!strings.Contains(ch.Body, `"Tech Daily 📰"`) || !strings.Contains(ch.Body, "open the channel in WhatsApp on your phone") {
			t.Errorf("channel notice (alt %v) %+v", alt, ch)
		}
	}
	for _, k := range []infoKind{infoContact, infoGroup, infoChannel} {
		n := reportNotice(k, "X", false)
		if n.Confirm != "" || n.Danger || n.Cancel != "OK" {
			t.Errorf("notice without an alternative %+v", n)
		}
		// Reporting is never promised.
		for _, bad := range []string{"last 5 messages", "will be sent", "Report"} {
			if strings.Contains(n.Body, bad) || n.Confirm == bad {
				t.Errorf("notice promises a report: %+v", n)
			}
		}
	}
}

func TestInfoStateApply(t *testing.T) {
	s := newInfoState()
	ev := model.Event{Type: model.EventBlockChanged, JID: "a@s.whatsapp.net", Enabled: true}
	if id, ch := s.apply(ev); id != "a@s.whatsapp.net" || !ch || !s.blocked[id] {
		t.Fatalf("block: %q %v", id, ch)
	}
	if _, ch := s.apply(ev); ch {
		t.Fatal("repeat block changed")
	}
	ev.Enabled = false
	if _, ch := s.apply(ev); !ch || s.blocked["a@s.whatsapp.net"] {
		t.Fatal("unblock")
	}
	// Unknown → false is still a change (first knowledge).
	if _, ch := s.apply(model.Event{Type: model.EventBlockChanged, JID: "b@s.whatsapp.net"}); !ch {
		t.Fatal("first unblock not a change")
	}
	if _, ch := s.apply(model.Event{Type: model.EventBlockChanged}); ch {
		t.Fatal("empty JID changed")
	}

	g := model.GroupInfo{JID: "g@g.us", SelfIsMember: false}
	if id, ch := s.apply(model.Event{Type: model.EventGroupUpdate, ChatID: "g@g.us", Group: &g}); id != "g@g.us" || !ch || !s.left["g@g.us"] {
		t.Fatalf("left: %q %v", id, ch)
	}
	if id, ch := s.apply(model.Event{Type: model.EventGroupUpdate, Group: &g}); id != "g@g.us" || ch {
		t.Fatalf("Group.JID fallback: %q %v", id, ch)
	}
	g.SelfIsMember = true
	if _, ch := s.apply(model.Event{Type: model.EventGroupUpdate, ChatID: "g@g.us", Group: &g}); !ch || s.left["g@g.us"] {
		t.Fatal("rejoin")
	}
	if id, ch := s.apply(model.Event{Type: model.EventGroupUpdate, ChatID: "h@g.us"}); id != "h@g.us" || ch {
		t.Fatal("no Group changed")
	}
	if id, ch := s.apply(model.Event{Type: model.EventGroupUpdate, Group: &model.GroupInfo{}}); id != "" || ch {
		t.Fatal("no id changed")
	}
	if id, ch := s.apply(model.Event{Type: model.EventChatMuted, ChatID: "x"}); id != "" || ch {
		t.Fatal("other event")
	}
	if s.setLeft("", true) || s.setBlocked("", true) {
		t.Fatal("empty IDs recorded")
	}
	// Host.Ext keeps one state per Host; nil Host gets a fresh one.
	h := &Host{}
	if infoStateOf(h) != infoStateOf(h) {
		t.Fatal("state not kept")
	}
	if infoStateOf(nil) == nil {
		t.Fatal("nil host state")
	}
}

func TestShotFixtureIDs(t *testing.T) {
	if shotGroupID != fake.M5GroupID || shotContactID != fake.M5ContactID || shotBlockedID != fake.M5BlockedID ||
		shotChannelID != fake.M5ChannelIDs[0] {
		t.Fatal("screenshot fixture IDs differ from the fake m5 scenario")
	}
}

// avatarPathBackend records AvatarPath calls.
type avatarPathBackend struct {
	model.Backend
	calls chan string
}

func (b avatarPathBackend) AvatarPath(_ context.Context, id string) (string, error) {
	b.calls <- id
	return "/p/" + id, nil
}

func TestAvatarJobs(t *testing.T) {
	calls := make(chan string, 10)
	c := limitedAvatarContext(&Context{Backend: avatarPathBackend{calls: calls}}, context.Background())
	j := jobsOf(c)
	if j == nil || jobsOf(nil) != nil || jobsOf(&Context{}) != nil {
		t.Fatal("jobsOf")
	}
	// Not wanted: skipped without a backend call.
	if p, err := c.Backend.AvatarPath(context.Background(), "a"); p != "" || err != nil || len(calls) != 0 {
		t.Fatalf("unwanted load ran: %q %v", p, err)
	}
	j.add("a")
	j.add("a")
	j.add("")
	if p, err := c.Backend.AvatarPath(context.Background(), "a"); p != "/p/a" || err != nil || <-calls != "a" {
		t.Fatalf("wanted load: %q %v", p, err)
	}
	j.remove("a")
	if !j.wanted("a") {
		t.Fatal("refcount dropped too early")
	}
	j.remove("a")
	j.remove("a")
	j.remove("")
	if j.wanted("a") {
		t.Fatal("still wanted")
	}
	var nilJobs *avatarJobs
	nilJobs.add("x")
	nilJobs.remove("x")
	if !nilJobs.wanted("x") {
		t.Fatal("nil jobs must allow every load")
	}
	// A full semaphore honours the context.
	l := c.Backend.(limitedAvatars)
	for range cap(l.sem) {
		l.sem <- struct{}{}
	}
	j.add("b")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := l.AvatarPath(ctx, "b"); !errors.Is(err, context.Canceled) {
		t.Fatalf("blocked wait: %v", err)
	}
	// Released while waiting: skipped after the wait.
	done := make(chan string)
	go func() { p, _ := l.AvatarPath(context.Background(), "b"); done <- p }()
	j.remove("b")
	<-l.sem
	if p := <-done; p != "" {
		t.Fatalf("stale load ran: %q", p)
	}
	if limitedAvatarContext(nil, context.Background()) != nil {
		t.Fatal("nil context")
	}
	if lc := limitedAvatarContext(&Context{}, context.Background()); lc.Backend != nil {
		t.Fatal("nil backend wrapped")
	}
}

func TestRunInfoCallSession(t *testing.T) {
	posted := make(chan func(), 4)
	h := &Host{c: &Context{Ctx: context.Background(), Post: func(f func()) { posted <- f }}}
	got := 0
	runInfoCall(h, func(context.Context) int { return 7 }, func(v int) { got = v })
	(<-posted)()
	if got != 7 {
		t.Fatalf("result %d", got)
	}
	// Logout (Ext reset) before the result lands: dropped.
	got = 0
	runInfoCall(h, func(context.Context) int { return 8 }, func(v int) { got = v })
	f := <-posted
	h.resetExt()
	f()
	if got != 0 {
		t.Fatal("result of the old session applied")
	}
	// No poster: zero value at once.
	runInfoCall(&Host{}, func(context.Context) int { return 9 }, func(v int) { got = v + 1 })
	if got != 1 {
		t.Fatalf("no poster: %d", got)
	}
}
