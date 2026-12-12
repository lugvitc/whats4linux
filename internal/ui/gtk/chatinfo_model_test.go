package gtkui

import (
	"errors"
	"fmt"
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
		{model.Chat{ID: "1@newsletter", Kind: model.ChatNewsletter}, 0, false},
		{model.Chat{ID: "1@newsletter", Kind: model.ChatDirect}, 0, false},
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
	}
	if infoTitle(infoContact) != "Contact info" || infoTitle(infoGroup) != "Group info" {
		t.Error("titles")
	}
	if reportLabel(infoContact) != "Report contact" || reportLabel(infoGroup) != "Report group" {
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
	r := reportConfirm(infoContact, "Bob", false)
	if r.Title != "Report Bob?" || r.Check != "Also block contact" || !strings.Contains(r.Body, "last 5 messages") {
		t.Errorf("report contact %+v", r)
	}
	if r := reportConfirm(infoGroup, "G", true); r.Check != "Also exit group" {
		t.Errorf("report group %+v", r)
	}
	if r := reportConfirm(infoGroup, "G", false); r.Check != "" {
		t.Errorf("report left group %+v", r)
	}
	long := strings.Repeat("x", 10<<10)
	if got := blockConfirm(long, false).Title; len(got) != len(long)+len("Block ?") {
		t.Error("long name")
	}
}

func TestReportOutcome(t *testing.T) {
	unsup := fmt.Errorf("x: %w", model.ErrUnsupported)
	boom := errors.New("boom")
	cases := []struct {
		report   error
		extra    string
		extraErr error
		want     string
	}{
		{nil, "", nil, "Report sent."},
		{unsup, "", nil, "Reporting isn't available."},
		{boom, "", nil, "Couldn't report. Try again."},
		{unsup, extraBlock, nil, "Reporting isn't available. Contact blocked."},
		{unsup, extraBlock, boom, "Reporting isn't available. Couldn't block the contact."},
		{nil, extraExit, nil, "Report sent. You left the group."},
		{unsup, extraExit, boom, "Reporting isn't available. Couldn't exit the group."},
	}
	for _, c := range cases {
		if got := reportOutcome(c.report, c.extra, c.extraErr); got != c.want {
			t.Errorf("reportOutcome(%v, %q, %v) = %q, want %q", c.report, c.extra, c.extraErr, got, c.want)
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
	if shotGroupID != fake.M5GroupID || shotContactID != fake.M5ContactID || shotBlockedID != fake.M5BlockedID {
		t.Fatal("screenshot fixture IDs differ from the fake m5 scenario")
	}
}
