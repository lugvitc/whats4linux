package gtkui

import (
	"sync"
	"testing"

	"github.com/lugvitc/whats4linux/internal/i18n"

	"github.com/lugvitc/whats4linux/internal/model"
)

// M3 integration (T12): pure UI fixes.

// A name resolved later bumps the names generation, so bubble parts that
// show names (quotes, notices) rebind on the restyle that follows; an
// unchanged name does not.
func TestNamesGenerationBumps(t *testing.T) {
	h, _ := newLiveHarness(t, &stubBackend{})
	g0 := h.k.namesGen
	h.k.gotName("1@s.whatsapp.net", "One")
	if h.k.namesGen == g0 {
		t.Fatal("a resolved name did not bump the generation")
	}
	g1 := h.k.namesGen
	h.k.gotName("1@s.whatsapp.net", "One")
	if h.k.namesGen != g1 {
		t.Fatal("the same name bumped the generation")
	}
	// A sender name learned from a message is new information too; seeing
	// it again is not.
	msgs := []model.Message{{SenderID: "2@s.whatsapp.net", SenderName: "Two"}}
	h.k.learnNames(msgs)
	g2 := h.k.namesGen
	if g2 == g1 {
		t.Fatal("a learned sender name did not bump the generation")
	}
	h.k.learnNames(msgs)
	h.k.learnNames([]model.Message{{SenderID: "3@s.whatsapp.net", SenderName: "+91 98000"}}) // not a name
	if h.k.namesGen != g2 {
		t.Fatal("known or number-only names bumped the generation")
	}
	var nilHost *Host
	if nilHost.namesGen() != 0 || (&Host{}).namesGen() != 0 {
		t.Fatal("names generation without a chat")
	}
}

func TestSendLockReason(t *testing.T) {
	for _, c := range []struct {
		info model.GroupInfo
		want sendLockReason
	}{
		{model.GroupInfo{SelfIsMember: true}, lockNone},
		{model.GroupInfo{SelfIsMember: true, Announce: true, SelfIsAdmin: true}, lockNone},
		{model.GroupInfo{SelfIsMember: true, Announce: true}, lockAdminsOnly},
		{model.GroupInfo{}, lockLeft},
		{model.GroupInfo{Announce: true, SelfIsAdmin: true}, lockLeft},
	} {
		if got := groupLockReason(c.info); got != c.want {
			t.Errorf("%+v: %v, want %v", c.info, got, c.want)
		}
	}
	if sendLockText(lockNone) != "" {
		t.Fatal("text without a lock")
	}
	for _, r := range []sendLockReason{lockBlocked, lockLeft, lockAdminsOnly} {
		if sendLockText(r) == "" {
			t.Errorf("no text for %v", r)
		}
	}
}

var replyCatalog sync.Once

// A contact literally named "Unknown" keeps its name in other languages;
// only a quote without a sender reads the translated "Unknown".
func TestReplyLabelUnknownSentinel(t *testing.T) {
	replyCatalog.Do(func() {
		i18n.Register("x-m3t12", "M3 T12 test", map[string]string{"Unknown": "Inconnu", "You": "Vous"})
	})
	prev := i18n.Current()
	if err := i18n.SetLanguage("x-m3t12"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = i18n.SetLanguage(prev) })
	named := func(string) (string, bool) { return "Unknown", true }
	if got := replyLabel(model.Quote{SenderID: "1@s.whatsapp.net"}, named); got != "Unknown" {
		t.Fatalf("contact named Unknown: %q", got)
	}
	if got := replyLabel(model.Quote{}, named); got != "Inconnu" {
		t.Fatalf("no sender: %q", got)
	}
	if got := replyLabel(model.Quote{FromMe: true}, named); got != "Vous" {
		t.Fatalf("self: %q", got)
	}
}
