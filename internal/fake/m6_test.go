package fake

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestPolls(t *testing.T) {
	b := newMB(t, "m6")
	p, err := b.PollDetails(bg, M6GroupID, M6MsgPollSingle)
	if err != nil || p.SelectableCount != 1 || len(p.Votes) != 4 || len(p.Options) != 4 {
		t.Fatalf("%+v %v", p, err)
	}
	ours := 0
	for _, v := range p.Votes {
		if v.FromMe {
			ours++
			if v.Options[0] != p.Options[1] || v.VoterID != selfJID {
				t.Fatalf("our vote %+v", v)
			}
		}
	}
	if ours != 1 {
		t.Fatal("our vote missing")
	}
	if m, _ := b.PollDetails(bg, M6GroupID, M6MsgPollMulti); m.SelectableCount != 0 || len(m.Votes) != 3 {
		t.Fatalf("multi %+v", m)
	}
	if n, _ := b.PollDetails(bg, M6GroupID, M6MsgPollNoVotes); len(n.Votes) != 0 {
		t.Fatalf("no votes %+v", n)
	}
	p.Options[0] = "mutated"
	if again, _ := b.PollDetails(bg, M6GroupID, M6MsgPollSingle); again.Options[0] == "mutated" {
		t.Fatal("options shared")
	}

	old := msgOf(t, b, M6GroupID, M6MsgPollSingle).Poll
	if err := b.SendPollVote(bg, M6GroupID, M6MsgPollSingle, []string{old.Options[0]}); err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, b, isType(model.EventMessageUpdate))
	if ev.Message == nil || ev.Message.Poll == old || ev.MessageIDs[0] != M6MsgPollSingle {
		t.Fatalf("event %+v", ev)
	}
	np := ev.Message.Poll
	if len(np.Votes) != 4 || np.Votes[3].VoterID != selfJID || np.Votes[3].Options[0] != old.Options[0] || !np.Votes[3].At.Equal(fixedNow) {
		t.Fatalf("new votes %+v", np.Votes)
	}
	if old.Votes[3].Options[0] != old.Options[1] {
		t.Fatal("old poll mutated")
	}
	// withdraw, multi-select
	if err := b.SendPollVote(bg, M6GroupID, M6MsgPollSingle, nil); err != nil {
		t.Fatal(err)
	}
	multi := msgOf(t, b, M6GroupID, M6MsgPollMulti).Poll
	if err := b.SendPollVote(bg, M6GroupID, M6MsgPollMulti, multi.Options); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{{"nope"}, {multi.Options[0], multi.Options[0]}} {
		wantErr(t, b.SendPollVote(bg, M6GroupID, M6MsgPollMulti, bad), model.ErrInvalid)
	}
	single := msgOf(t, b, M6GroupID, M6MsgPollSingle).Poll
	wantErr(t, b.SendPollVote(bg, M6GroupID, M6MsgPollSingle, single.Options[:2]), model.ErrInvalid)
	wantErr(t, b.SendPollVote(bg, M6GroupID, "m6-g-01", nil), model.ErrNotFound)
	wantErr(t, b.SendPollVote(bg, M6GroupID, "nope", nil), model.ErrNotFound)
	_, err = b.PollDetails(bg, M6GroupID, "m6-g-01")
	wantErr(t, err, model.ErrNotFound)
	_, err = b.PollDetails(bg, "nope", M6MsgPollSingle)
	wantErr(t, err, model.ErrNotFound)
	b.mu.Lock()
	i, _ := b.msgIndexLocked(M6GroupID, M6MsgPollNoVotes)
	b.msgs[M6GroupID][i].Deleted = true
	b.mu.Unlock()
	wantErr(t, b.SendPollVote(bg, M6GroupID, M6MsgPollNoVotes, nil), model.ErrNotAllowed)
}

func TestSendPoll(t *testing.T) {
	b := newMB(t, "m6")
	np := model.NewPoll{Question: "Lunch?", Options: []string{"Pizza", "Dosa"}, SelectableCount: 1}
	m, err := b.SendPoll(bg, M6GroupID, np)
	if err != nil || m.Kind != model.KindPoll || m.Text != "Lunch?" || m.Poll == nil || len(m.Poll.Options) != 2 || m.Poll.Votes != nil {
		t.Fatalf("%+v %v", m, err)
	}
	np.Options[0] = "mutated"
	if m.Poll.Options[0] != "Pizza" {
		t.Fatal("options shared with the caller")
	}
	if ev := waitFor(t, b, isType(model.EventNewMessage)); ev.Message.Poll != m.Poll {
		t.Fatal("echo")
	}
	if p, err := b.PollDetails(bg, M6GroupID, m.ID); err != nil || p.Question != "Lunch?" {
		t.Fatalf("details %+v %v", p, err)
	}
	_, err = b.SendPoll(bg, M6GroupID, model.NewPoll{Question: "q", Options: []string{"one"}})
	wantErr(t, err, model.ErrInvalid)
	_, err = b.SendPoll(bg, M6GroupID, model.NewPoll{Question: "q", Options: []string{"a", " a "}})
	wantErr(t, err, model.ErrInvalid)
	m, err = b.SendPoll(bg, M6GroupID, model.NewPoll{Question: " Trim? ", Options: []string{" x", "y "}})
	if err != nil || m.Text != "Trim?" || m.Poll.Question != "Trim?" || m.Poll.Options[0] != "x" || m.Poll.Options[1] != "y" {
		t.Fatalf("trimmed %+v %v", m.Poll, err)
	}
	_, err = b.SendPoll(bg, "nope", model.NewPoll{Question: "q", Options: []string{"a", "b"}})
	wantErr(t, err, model.ErrNotFound)
}

func TestShareableContacts(t *testing.T) {
	b := newMB(t, "m6")
	cs, err := b.ShareableContacts(bg)
	if err != nil || len(cs) != M6ShareableCount {
		t.Fatalf("%d %v", len(cs), err)
	}
	var deva, arabic, emoji, phoneOnly, business bool
	for i, c := range cs {
		if i > 0 && strings.ToLower(cs[i-1].DisplayName()) > strings.ToLower(c.DisplayName()) {
			t.Errorf("order %q > %q", cs[i-1].DisplayName(), c.DisplayName())
		}
		for _, r := range c.DisplayName() {
			switch {
			case r >= 0x0900 && r <= 0x097F:
				deva = true
			case r >= 0x0600 && r <= 0x06FF:
				arabic = true
			case r >= 0x1F300 || r == '☕':
				emoji = true
			}
		}
		if c.FullName == "" && c.PushName == "" && c.DisplayName() == c.Phone {
			phoneOnly = true
		}
		business = business || c.IsBusiness
	}
	if !deva || !arabic || !emoji || !phoneOnly || !business {
		t.Fatalf("variety deva=%v arabic=%v emoji=%v phone=%v business=%v", deva, arabic, emoji, phoneOnly, business)
	}
	if n, _ := b.ContactName(bg, cs[0].JID); n == "" && cs[0].FullName != "" {
		t.Error("contact names not registered")
	}
	// other scenarios: one per direct chat
	d := newMB(t, "default")
	dc, err := d.ShareableContacts(bg)
	if err != nil || len(dc) != 19 || dc[0].FullName == "" {
		t.Fatalf("default %d %v", len(dc), err)
	}
	e := newMB(t, "empty")
	if ec, err := e.ShareableContacts(bg); err != nil || ec == nil || len(ec) != 0 {
		t.Fatalf("empty %+v %v", ec, err)
	}
}

func TestSendContactCard(t *testing.T) {
	b := newMB(t, "m6")
	m, err := b.SendContactCard(bg, M6GroupID, model.Contact{JID: LongURLChatID, FullName: "Alice"})
	if err != nil || m.Kind != model.KindContact || m.Text != "Alice\n+14155550123" || m.Contact == nil {
		t.Fatalf("%+v %v", m, err)
	}
	sc := m.Contact.Contacts[0]
	if len(m.Contact.Contacts) != 1 || sc != (model.SharedContact{Name: "Alice", Phone: "+14155550123", JID: LongURLChatID}) ||
		m.Contact.DisplayName != "Alice" {
		t.Fatalf("card %+v", m.Contact)
	}
	if ev := waitFor(t, b, isType(model.EventNewMessage)); ev.Message.Contact != m.Contact {
		t.Fatal("echo")
	}
	m, err = b.SendContactCard(bg, M6GroupID, model.Contact{Phone: "+1 555 0100"})
	if err != nil || m.Text != "+1 555 0100\n+15550100" || m.Contact.Contacts[0].JID != "15550100@s.whatsapp.net" {
		t.Fatalf("phone only %+v %v", m.Contact, err)
	}
	m, err = b.SendContactCard(bg, M6GroupID, model.Contact{JID: "77@lid", Phone: "+7 700 900 1234", PushName: "Lid\nName"})
	if err != nil || m.Text != "Lid Name\n+77009001234" || m.Contact.Contacts[0].JID != "77009001234@s.whatsapp.net" {
		t.Fatalf("lid %+v %v", m.Contact, err)
	}
	m, err = b.SendContactCard(bg, M6GroupID, model.Contact{JID: "12345:2@s.whatsapp.net"})
	if err != nil || m.Text != "+12345\n+12345" {
		t.Fatalf("nameless %+v %v", m, err)
	}
	for _, bad := range []model.Contact{{}, {FullName: "No Number"}, {JID: GroupChatID}, {Phone: "12345", FullName: strings.Repeat("a", maxContactField+1)},
		{Phone: "\xff"}, {JID: "77@lid"}, {JID: AliceChatID}, {Phone: "1234"}, {Phone: "1234567890123456"}} {
		_, err := b.SendContactCard(bg, M6GroupID, bad)
		wantErr(t, err, model.ErrInvalid)
	}
	_, err = b.SendContactCard(bg, "nope", model.Contact{Phone: "12345"})
	wantErr(t, err, model.ErrNotFound)
}

func TestM6Fixtures(t *testing.T) {
	b := newMB(t, "m6")
	one := msgOf(t, b, M6GroupID, M6MsgContact).Contact
	if len(one.Contacts) != 1 || one.Contacts[0].JID == "" {
		t.Fatalf("one card %+v", one)
	}
	three := msgOf(t, b, M6GroupID, M6MsgContacts).Contact
	waid := 0
	for _, c := range three.Contacts {
		if c.JID != "" {
			waid++
		}
	}
	if len(three.Contacts) != 3 || waid != 1 {
		t.Fatalf("three cards %+v", three)
	}
	s, _ := b.LoadSettings(bg)
	if s.Theme == model.DefaultSettings().Theme || s.FontScale == 100 || s.ThemeColors == nil || s.Validate() != nil {
		t.Fatalf("settings %+v", s)
	}
	if css, _ := b.CustomCSS(bg); css == "" {
		t.Fatal("no css")
	}
	d, _ := b.ListAudioDevices(bg)
	if len(d.Inputs) != 2 || len(d.Outputs) != 3 || d.OutputID != M6OutputID {
		t.Fatalf("devices %+v", d)
	}
	if c := b.CurrentCall(); c.State != model.CallStateIdle {
		t.Fatalf("m6 call %+v", c)
	}
	if n, _ := b.ContactName(bg, M6CallPeerID); n == "" {
		t.Fatal("call peer without a name")
	}
}

func TestM6CallScenario(t *testing.T) {
	b := newMB(t, "m6-call")
	ev := waitFor(t, b, isType(model.EventCall))
	c := ev.Call
	if c.State != model.CallStateRinging || c.Direction != model.CallIncoming || c.PeerJID != M6CallPeerID || c.Name == "" || c.OutputID != M6OutputID {
		t.Fatalf("call %+v", c)
	}
	if !reflect.DeepEqual(b.CurrentCall(), *c) {
		t.Fatal("current call")
	}
}

func TestCalls(t *testing.T) {
	b := newMB(t, "m6")
	if err := b.PlaceCall(bg, M6CallPeerID); err != nil {
		t.Fatal(err)
	}
	var states []string
	for len(states) < 3 {
		states = append(states, waitFor(t, b, isType(model.EventCall)).Call.State)
	}
	if strings.Join(states, ",") != "calling,ringing,active" {
		t.Fatalf("states %v", states)
	}
	c := b.CurrentCall()
	if c.Direction != model.CallOutgoing || c.ID == "" || c.Name == "" || c.ChatJID != M6CallPeerID {
		t.Fatalf("call %+v", c)
	}
	wantErr(t, b.PlaceCall(bg, AliceChatID), model.ErrNotAllowed)
	wantErr(t, b.AnswerCall(""), model.ErrNotAllowed)
	wantErr(t, b.RejectCall(""), model.ErrNotAllowed)
	b.SimulateIncomingCall(AliceChatID) // ignored while busy
	if b.CurrentCall().ID != c.ID {
		t.Fatal("incoming replaced a call in progress")
	}
	// switching devices during the call announces the call
	if err := b.SetAudioInput("bluez_input.80_C3_BA_12_34_56.headset-head-unit"); err != nil {
		t.Fatal(err)
	}
	if ev := waitFor(t, b, isType(model.EventCall)); ev.Call.InputID == "" || ev.Call.State != model.CallStateActive {
		t.Fatalf("device switch %+v", ev.Call)
	}
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	if s := waitFor(t, b, isType(model.EventCall)).Call.State; s != model.CallStateEnded {
		t.Fatal(s)
	}
	if s := waitFor(t, b, isType(model.EventCall)).Call.State; s != model.CallStateIdle {
		t.Fatal(s)
	}
	if err := b.HangUp(""); err != nil { // no call: no-op
		t.Fatal(err)
	}
	noEvent(t, b)

	// incoming: answer
	b.SimulateIncomingCall(AliceChatID)
	if ev := waitFor(t, b, isType(model.EventCall)); ev.Call.State != model.CallStateRinging || ev.Call.Name != "Alice Johnson" {
		t.Fatalf("ringing %+v", ev.Call)
	}
	if err := b.AnswerCall(""); err != nil {
		t.Fatal(err)
	}
	if s := waitFor(t, b, isType(model.EventCall)).Call.State; s != model.CallStateConnecting {
		t.Fatal(s)
	}
	if s := waitFor(t, b, isType(model.EventCall)).Call.State; s != model.CallStateActive {
		t.Fatal(s)
	}
	_ = b.HangUp("")
	waitFor(t, b, func(ev model.Event) bool { return ev.Type == model.EventCall && ev.Call.State == model.CallStateIdle })

	// incoming: reject
	b.SimulateIncomingCall(AliceChatID)
	waitFor(t, b, isType(model.EventCall))
	if err := b.RejectCall(""); err != nil {
		t.Fatal(err)
	}
	if s := waitFor(t, b, isType(model.EventCall)).Call.State; s != model.CallStateEnded {
		t.Fatal(s)
	}
	if s := waitFor(t, b, isType(model.EventCall)).Call.State; s != model.CallStateIdle {
		t.Fatal(s)
	}

	wantErr(t, b.PlaceCall(bg, GroupChatID), model.ErrUnsupported)
	for _, bad := range []string{"", "x", selfJID} {
		wantErr(t, b.PlaceCall(bg, bad), model.ErrInvalid)
	}
	_ = b.SetBlocked(bg, AliceChatID, true)
	wantErr(t, b.PlaceCall(bg, AliceChatID), model.ErrNotAllowed)
}

func TestCallWalkStops(t *testing.T) {
	b := newTB(t, Options{Scenario: "m6", Seed: 1, StatusStep: 30 * time.Millisecond})
	if err := b.PlaceCall(bg, M6CallPeerID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, b, isType(model.EventCall)) // calling
	_ = b.HangUp("")                       // before ringing: the outgoing walk stops
	var states []string
	timeout := time.After(300 * time.Millisecond)
loop:
	for {
		select {
		case ev := <-b.Events():
			if ev.Type == model.EventCall {
				states = append(states, ev.Call.State)
			}
		case <-timeout:
			break loop
		}
	}
	if strings.Join(states, ",") != "ended,idle" {
		t.Fatalf("states %v", states)
	}
	// a new call before the idle step: the old idle step is dropped
	_ = b.PlaceCall(bg, M6CallPeerID)
	_ = b.HangUp("")
	_ = b.PlaceCall(bg, M6CallPeerID)
	time.Sleep(100 * time.Millisecond)
	if c := b.CurrentCall(); c.State != model.CallStateActive {
		t.Fatalf("second call %+v", c)
	}
	// Close stops a walk
	_ = b.HangUp("")
	b.Close()
}

func TestAudioDevices(t *testing.T) {
	b := newMB(t, "default")
	d, err := b.ListAudioDevices(bg)
	if err != nil || d.InputID != "" || d.OutputID != "" || len(d.Outputs) != 3 {
		t.Fatalf("%+v %v", d, err)
	}
	d.Inputs[0].Name = "mutated"
	if again, _ := b.ListAudioDevices(bg); again.Inputs[0].Name == "mutated" {
		t.Fatal("devices shared")
	}
	if err := b.SetAudioOutput("alsa_output.pci-0000_01_00.1.hdmi-stereo"); err != nil {
		t.Fatal(err)
	}
	noEvent(t, b) // no call
	if d, _ := b.ListAudioDevices(bg); d.OutputID != "alsa_output.pci-0000_01_00.1.hdmi-stereo" {
		t.Fatalf("%+v", d)
	}
	if err := b.SetAudioOutput(""); err != nil {
		t.Fatal(err)
	}
	wantErr(t, b.SetAudioInput("nope"), model.ErrNotFound)
	wantErr(t, b.SetAudioOutput("alsa_input.pci-0000_00_1f.3.analog-stereo"), model.ErrNotFound)
}

func TestSettings(t *testing.T) {
	b := newMB(t, "default")
	s, err := b.LoadSettings(bg)
	if err != nil || s.Theme != model.DefaultSettings().Theme {
		t.Fatalf("%+v %v", s, err)
	}
	s.Theme = "dark"
	s.ThemeColors = model.ThemeColors{"Button": {"toggle bg": "#123456"}}
	if err := b.SaveSettings(bg, s); err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, b, isType(model.EventSettingsChanged))
	if ev.Settings == nil || ev.Settings.Theme != "dark" {
		t.Fatalf("event %+v", ev.Settings)
	}
	s.ThemeColors["Button"]["toggle bg"] = "#000000" // caller's map: not stored
	ev.Settings.ThemeColors["Button"]["toggle bg"] = "#111111"
	got, _ := b.LoadSettings(bg)
	if got.ThemeColors["Button"]["toggle bg"] != "#123456" {
		t.Fatal("ThemeColors shared")
	}
	got.ThemeColors["Button"]["toggle bg"] = "#222222"
	if again, _ := b.LoadSettings(bg); again.ThemeColors["Button"]["toggle bg"] != "#123456" {
		t.Fatal("loaded ThemeColors shared")
	}
	bad := model.DefaultSettings()
	bad.FontScale = 85
	wantErr(t, b.SaveSettings(bg, bad), model.ErrInvalid)
	noEvent(t, b)

	if css, _ := b.CustomCSS(bg); css != "" {
		t.Fatalf("default css %q", css)
	}
	if err := b.SetCustomCSS(bg, "window { color: red; }"); err != nil {
		t.Fatal(err)
	}
	if css, _ := b.CustomCSS(bg); css != "window { color: red; }" {
		t.Fatal(css)
	}
	if err := b.SetCustomCSS(bg, strings.Repeat("a", model.MaxCustomCSS)); err != nil {
		t.Fatalf("at the limit: %v", err)
	}
	for _, bad := range []string{strings.Repeat("a", model.MaxCustomCSS+1), "\xff", "a\x00b"} {
		wantErr(t, b.SetCustomCSS(bg, bad), model.ErrInvalid)
	}
	if err := b.SetCustomCSS(bg, ""); err != nil {
		t.Fatal(err)
	}
}
