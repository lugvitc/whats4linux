package voip

import (
	"bytes"
	"log"
	"strings"
	"testing"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// voipTestLog returns what run logs.
func voipTestLog(t *testing.T, run func()) string {
	t.Helper()
	var out bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&out)
	defer log.SetOutput(prev)
	run()
	return out.String()
}

func TestGroupOffersAreRefused(t *testing.T) {
	for name, c := range map[string]struct {
		offer  meowcaller.IncomingOffer
		engage bool
	}{
		"voice":       {meowcaller.IncomingOffer{CallID: "1"}, true},
		"video":       {meowcaller.IncomingOffer{CallID: "2", Video: true}, true},
		"group voice": {meowcaller.IncomingOffer{CallID: "3", Group: true}, false},
		"group video": {meowcaller.IncomingOffer{CallID: "4", Group: true, Video: true}, false},
	} {
		if got := engageOffer(c.offer); got != c.engage {
			t.Errorf("%s: engage %v, want %v", name, got, c.engage)
		}
	}
}

// voipTestOffer is a call offer as whatsmeow reports it.
func voipTestOffer(id string, children ...waBinary.Node) *events.CallOffer {
	peer := types.NewJID("15550100", types.DefaultUserServer)
	return &events.CallOffer{
		BasicCallMeta: types.BasicCallMeta{CallID: id, From: peer, CallCreator: peer},
		Data: &waBinary.Node{Tag: "offer", Content: children,
			Attrs: waBinary.Attrs{"call-id": id, "call-creator": peer}},
	}
}

// Offers that arrive at the whatsmeow client are put to engageOffer before
// anything else happens to them.
func TestAttachAsksBeforeEngaging(t *testing.T) {
	voipTestInstall(t)
	prev := engageFn
	t.Cleanup(func() { engageFn = prev })
	var asked []meowcaller.IncomingOffer
	engageFn = func(o meowcaller.IncomingOffer) bool {
		asked = append(asked, o)
		return false
	}
	wa := whatsmeow.NewClient(&store.Device{}, nil)
	var m *Manager
	if out := voipTestLog(t, func() { m = Attach(wa) }); out != "" {
		t.Fatalf("logged %q", out)
	}
	// A whatsmeow update that breaks outgoing calls shows here.
	if err := m.client.HookError(); err != nil {
		t.Fatalf("calls do not work with this whatsmeow: %v", err)
	}
	for _, ev := range []*events.CallOffer{
		voipTestOffer("voice"),
		voipTestOffer("video", waBinary.Node{Tag: "video"}),
		voipTestOffer("group", waBinary.Node{Tag: "group_info", Attrs: waBinary.Attrs{
			"media": "audio", "transaction-id": "1", "connected-limit": "32"}}),
	} {
		wa.DangerousInternals().DispatchEvent(ev)
	}
	if len(asked) != 3 {
		t.Fatalf("asked about %+v", asked)
	}
	for i, want := range []meowcaller.IncomingOffer{{CallID: "voice"}, {CallID: "video", Video: true}, {CallID: "group", Group: true}} {
		got := asked[i]
		if got.CallID != want.CallID || got.Group != want.Group || got.Video != want.Video {
			t.Errorf("offer %d: %+v, want %+v", i, got, want)
		}
	}
	if st := m.Info().State; st != "idle" {
		t.Fatalf("a refused offer rings: %s", st)
	}
}

// Without its hook into whatsmeow the library places no calls. It has no
// logger, so we say it.
func TestAttachReportsABrokenHook(t *testing.T) {
	broken := &whatsmeow.Client{Store: &store.Device{}} // has no node handlers to hook into
	var m *Manager
	out := voipTestLog(t, func() { m = Attach(broken) })
	if m == nil || m.client.HookError() == nil {
		t.Fatal("the hook was installed into a client without handlers")
	}
	if !strings.Contains(out, "voip: ") || !strings.Contains(out, m.client.HookError().Error()) {
		t.Fatalf("logged %q", out)
	}
	if Attach(nil) != nil {
		t.Fatal("attached to nothing")
	}
}
