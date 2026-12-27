package voip

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// voiceChatOffer is a voice chat as whatsmeow reports it: the announcement to
// everybody (the wave) or somebody in it ringing us (the invitation).
func voiceChatOffer(id string, invited bool) *events.CallOffer {
	ev := groupTestOffer(id, groupTestAna, groupTestJID, false)
	ev.Data.Attrs["lightweight"] = "1"
	if invited {
		ev.Data.Attrs["joinable"] = "1"
	}
	return ev
}

// offer runs an offer through the manager as Attach wires it, and reports
// whether the library takes it up.
func voiceChatHeard(m *Manager, ev *events.CallOffer) bool {
	m.onCallEvent(ev)
	return m.engage(meowcaller.IncomingOffer{CallID: ev.CallID, Group: true})
}

func TestPlaceVoiceChat(t *testing.T) {
	s, m := groupTestInstall(t), groupTestManager()
	var infos []Info
	var mu sync.Mutex
	m.SetOnChange(func(i Info) { mu.Lock(); infos = append(infos, i); mu.Unlock() })
	if err := m.PlaceVoiceChat(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen, groupTestCem}); err != nil {
		t.Fatal(err)
	}
	call := groupTestCurrent(m)
	voipTestEnd(t, m, call)
	if want := (meowcaller.GroupCallOptions{GroupJID: groupTestJID, VoiceChat: true}); len(s.placedFor) != 1 || s.placedFor[0] != want || len(s.placed[0]) != 3 {
		t.Fatalf("placed %v for %v", s.placed, s.placedFor)
	}
	i := m.Info()
	if i.Group == nil || !i.Group.VoiceChat || i.Group.JID != groupTestJID || i.ChatJID != groupTestJID || i.Video || i.Direction != "outgoing" {
		t.Fatalf("%+v %+v", i, i.Group)
	}
	// Nobody is rung in a voice chat, whatever the server calls it.
	m.onGroupState(call, groupTestState(1, groupTestAna, "connected", groupTestBen, "invited", groupTestCem, "ringing"))
	if got := groupTestStates(m.Info().Group); !slices.Equal(got, []string{groupTestAna + "=joined", groupTestBen + "=left", groupTestCem + "=left"}) {
		t.Fatalf("%v", got)
	}
	// Our own chat, announced to us as well, is no news and does not ring.
	told := &groupTestNotices{}
	noticeDelay = 0
	m.SetOnNotice(told.add)
	if voiceChatHeard(m, voiceChatOffer(call.ID(), false)) {
		t.Fatal("our own voice chat rings")
	}
	time.Sleep(20 * time.Millisecond)
	if n := told.all(); len(n) != 0 {
		t.Fatalf("%+v", n)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(infos) == 0 || infos[0].Group == nil || !infos[0].Group.VoiceChat {
		t.Fatalf("not a voice chat from the start: %+v", infos)
	}
}

// A group has more members than an offer may name: the first ones are asked.
func TestPlaceVoiceChatInALargeGroup(t *testing.T) {
	s, m := groupTestInstall(t), groupTestManager()
	var many []string
	for i := range 3 * MaxGroupPeople {
		many = append(many, fmt.Sprintf("%d@lid", 1000+i))
	}
	if err := m.PlaceVoiceChat(t.Context(), groupTestJID, many); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, groupTestCurrent(m))
	if !slices.Equal(s.placed[0], many[:MaxGroupPeople]) {
		t.Fatalf("%d asked", len(s.placed[0]))
	}
}

func TestPlaceVoiceChatFailures(t *testing.T) {
	s, m := groupTestInstall(t), groupTestManager()
	if err := m.PlaceVoiceChat(t.Context(), groupTestJID, []string{groupTestAna}); !errors.Is(err, ErrTooFewPeople) {
		t.Fatalf("%v", err)
	}
	s.placeErr = errors.New("offline")
	if err := m.PlaceVoiceChat(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}); !errors.Is(err, s.placeErr) {
		t.Fatalf("%v", err)
	}
	if groupTestCurrent(m) != nil || len(m.heard) != 0 {
		t.Fatal("something is left")
	}
	var none *Manager
	if none.PlaceVoiceChat(t.Context(), groupTestJID, nil) == nil {
		t.Fatal("placed without a manager")
	}
}

// Somebody else's voice chat never rings: the user is told of it. It rings once
// somebody in it asks for us, and is a voice chat then.
func TestVoiceChatOfOthers(t *testing.T) {
	s := groupTestInstall(t)
	noticeDelay = time.Millisecond
	m := groupTestManager()
	told := &groupTestNotices{}
	m.SetOnNotice(told.add)
	if voiceChatHeard(m, voiceChatOffer("", false)) || voiceChatHeard(m, voiceChatOffer("", false)) {
		t.Fatal("the announcement rings")
	}
	voipTestWait(t, "the notice", func() bool { return len(told.all()) == 1 })
	if n := told.all()[0]; !n.VoiceChat || n.GroupJID != groupTestJID || n.Caller != groupTestAna || n.Over || n.Video {
		t.Fatalf("%+v", n)
	}
	if !voiceChatHeard(m, voiceChatOffer("", true)) {
		t.Fatal("the invitation does not ring")
	}
	call := s.ring(t, m, groupTestAna, "connected", groupTestBen, "invited")
	i := m.Info()
	if i.Group == nil || !i.Group.VoiceChat || i.ChatJID != groupTestJID || i.Direction != "incoming" {
		t.Fatalf("%+v %+v", i, i.Group)
	}
	m.endCall(call)
	// Announced once more, also after an invitation: still no ringing, and no
	// second notice.
	if voiceChatHeard(m, voiceChatOffer("", false)) {
		t.Fatal("the announcement rings after an invitation")
	}
	m.onCallEvent(&events.CallTerminate{BasicCallMeta: types.BasicCallMeta{Timestamp: time.Now()}})
	voipTestWait(t, "the end", func() bool { return len(told.all()) == 2 })
	if n := told.all()[1]; !n.Over || !n.VoiceChat {
		t.Fatalf("%+v", n)
	}
	if voiceChatHeard(m, voiceChatOffer("over", false)) || s.rejected != 0 || s.hangups() != 0 {
		t.Fatal("answered on our own initiative")
	}
}

// Only the mark makes a voice chat: an ordinary group call that can be joined
// rings as before.
func TestJoinableGroupCallRings(t *testing.T) {
	groupTestInstall(t)
	m := groupTestManager()
	ev := groupTestOffer("G", groupTestAna, groupTestJID, false)
	ev.Data.Attrs["joinable"] = "1"
	if !voiceChatHeard(m, ev) {
		t.Fatal("does not ring")
	}
	ev = groupTestOffer("H", groupTestAna, groupTestJID, false)
	ev.Data.Attrs["lightweight"] = "0"
	if !voiceChatHeard(m, ev) {
		t.Fatal("does not ring")
	}
}

// An invitation can ring before the library knows anybody in the chat.
func TestVoiceChatOfUnknownPeople(t *testing.T) {
	groupTestInstall(t)
	m := groupTestManager()
	if !voiceChatHeard(m, voiceChatOffer("", true)) {
		t.Fatal("does not ring")
	}
	call := &meowcaller.Call{}
	m.onIncoming(call)
	voipTestEnd(t, m, call)
	m.onGroupState(call, groupTestState(1, groupTestAna, "connected"))
	if g := m.Info().Group; g == nil || !g.VoiceChat || g.JID != groupTestJID {
		t.Fatalf("%+v", g)
	}
}

// During a call a voice chat is told of like any other, and its announcement
// may come as a notice only.
func TestVoiceChatDuringACall(t *testing.T) {
	groupTestInstall(t)
	noticeDelay = 0
	m := groupTestManager()
	told := &groupTestNotices{}
	m.SetOnNotice(told.add)
	if err := m.PlaceVoiceChat(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, groupTestCurrent(m))
	if voiceChatHeard(m, voiceChatOffer("V1", false)) || voiceChatHeard(m, voiceChatOffer("V2", true)) {
		t.Fatal("rings during a call")
	}
	n := groupTestNotice("V3")
	n.Data.Attrs["lightweight"], n.Media = "1", "audio"
	m.onCallEvent(n)
	voipTestWait(t, "all three", func() bool { return len(told.all()) == 3 })
	for _, n := range told.all() {
		if !n.VoiceChat {
			t.Fatalf("%+v", n)
		}
	}
}

// Somebody in a voice chat rings us while we are in another call: that is news,
// also if we knew of the chat or were in it before. The offer repeated while
// it rings is none.
func TestVoiceChatInvitationDuringACall(t *testing.T) {
	groupTestInstall(t)
	noticeDelay = 0
	m := groupTestManager()
	told := &groupTestNotices{}
	m.SetOnNotice(told.add)
	at := time.Now().Add(-10 * time.Minute)
	heard := func(id string, invited bool, after time.Duration) bool {
		ev := voiceChatOffer(id, invited)
		ev.Timestamp = at.Add(after)
		return voiceChatHeard(m, ev)
	}
	heard("known", false, 0)
	voipTestWait(t, "the announcement", func() bool { return len(told.all()) == 1 })
	if !heard("joined", true, 0) {
		t.Fatal("does not ring")
	}
	if err := m.PlaceVoiceChat(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, groupTestCurrent(m))
	for i, id := range []string{"known", "joined"} {
		for _, after := range []time.Duration{9 * time.Minute, 9*time.Minute + 5*time.Second} {
			if heard(id, true, after) {
				t.Fatal("rings during a call")
			}
			voipTestWait(t, "the invitation", func() bool { return len(told.all()) == i+2 })
		}
		if n := told.all()[i+1]; n.CallID != id || !n.VoiceChat || !n.At.Equal(at.Add(9*time.Minute)) {
			t.Fatalf("%+v", n)
		}
	}
	time.Sleep(20 * time.Millisecond)
	if n := len(told.all()); n != 3 {
		t.Fatalf("%d notices", n)
	}
	// Over before that news is out: the earlier notice goes too.
	noticeDelay = time.Minute
	heard("known", true, 10*time.Minute+30*time.Second)
	m.noteEnd("known", at.Add(11*time.Minute))
	voipTestWait(t, "the end", func() bool { return len(told.all()) == 4 })
	if n := told.all()[3]; !n.Over || n.CallID != "known" {
		t.Fatalf("%+v", n)
	}
}

// The server can also say with an offer that it is over.
func TestVoiceChatOverByOffer(t *testing.T) {
	groupTestInstall(t)
	noticeDelay = 0
	m := groupTestManager()
	told := &groupTestNotices{}
	m.SetOnNotice(told.add)
	voiceChatHeard(m, voiceChatOffer("V", false))
	voipTestWait(t, "the notice", func() bool { return len(told.all()) == 1 })
	for range 2 {
		ev := voiceChatOffer("V", false)
		ev.Data.Attrs["is_call_ended"] = "1"
		if voiceChatHeard(m, ev) {
			t.Fatal("rings")
		}
	}
	voipTestWait(t, "the end", func() bool { return len(told.all()) == 2 })
	time.Sleep(20 * time.Millisecond)
	if all := told.all(); len(all) != 2 || !all[1].Over || all[1].CallID != "V" {
		t.Fatalf("%+v", all)
	}
}

// An announcement that lists nobody is still no call that rings.
func TestVoiceChatAnnouncedWithoutPeople(t *testing.T) {
	groupTestInstall(t)
	noticeDelay = 0
	m := groupTestManager()
	told := &groupTestNotices{}
	m.SetOnNotice(told.add)
	ev := voiceChatOffer("V", false)
	ev.Data.Content = nil
	m.onCallEvent(ev)
	if m.engage(meowcaller.IncomingOffer{CallID: "V"}) {
		t.Fatal("rings like a call of two")
	}
	voipTestWait(t, "the notice", func() bool { return len(told.all()) == 1 })
	if n := told.all()[0]; !n.VoiceChat || n.CallID != "V" {
		t.Fatalf("%+v", n)
	}
	// Nor does one that does not name its group either.
	bare := voiceChatOffer("B", false)
	bare.Data.Content, bare.GroupJID = nil, types.EmptyJID
	m.onCallEvent(bare)
	voipTestWait(t, "the second notice", func() bool { return len(told.all()) == 2 })
	if n := told.all()[1]; !n.VoiceChat || n.GroupJID != "" || m.engage(meowcaller.IncomingOffer{CallID: "B"}) {
		t.Fatalf("%+v", n)
	}
	// A call of two is none of this.
	two := voiceChatOffer("T", false)
	two.Data.Content = nil
	delete(two.Data.Attrs, "lightweight")
	m.onCallEvent(two)
	if !m.engage(meowcaller.IncomingOffer{CallID: "T"}) || m.heardLocked("T") != nil {
		t.Fatal("does not ring")
	}
}

// The card can say that the chat is open before anybody has come.
func TestVoiceChatOpen(t *testing.T) {
	groupTestInstall(t)
	m := groupTestManager()
	if err := m.PlaceVoiceChat(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}); err != nil {
		t.Fatal(err)
	}
	call := groupTestCurrent(m)
	voipTestEnd(t, m, call)
	m.onGroupState(call, groupTestState(0, groupTestAna, "outgoing", groupTestBen, "outgoing"))
	if m.Info().Group.Open {
		t.Fatal("open before WhatsApp said so")
	}
	m.onGroupState(call, groupTestState(1, groupTestMe, "connected", groupTestAna, "invited"))
	if !m.Info().Group.Open {
		t.Fatal("not open")
	}
}

// Nobody has to come at once: a voice chat stays open for an hour, for its
// first and for its last person. A group call does not.
func TestAloneInAVoiceChat(t *testing.T) {
	for _, place := range []bool{true, false} {
		t.Run(fmt.Sprint("placed ", place), func(t *testing.T) {
			s := groupTestInstall(t)
			groupAloneAfter = time.Minute
			synctest.Test(t, func(t *testing.T) {
				m := groupTestManager()
				start := m.PlaceVoiceChat
				if !place {
					start = func(ctx context.Context, g string, who []string) error { return m.PlaceGroup(ctx, g, who, false, true) }
				}
				if err := start(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}); err != nil {
					t.Fatal(err)
				}
				call := groupTestCurrent(m)
				time.Sleep(time.Second)
				m.onGroupState(call, groupTestState(1, groupTestAna, "invited", groupTestBen, "invited")) // the server's answer
				limit := map[bool]time.Duration{true: time.Hour, false: time.Minute}[place]
				if !place {
					limit -= time.Second // counts from the start
				}
				time.Sleep(limit - time.Second)
				synctest.Wait()
				if s.hangups() != 0 {
					t.Fatal("left too early")
				}
				time.Sleep(2 * time.Second)
				synctest.Wait()
				if s.hangups() != 1 || m.Info().EndReason != "" {
					t.Fatalf("%d hangups, reason %q", s.hangups(), m.Info().EndReason)
				}
				m.endCall(call)
				synctest.Wait()
			})
		})
	}
}

// Without an answer from the server there is no voice chat to wait in.
func TestVoiceChatWithoutAnAnswer(t *testing.T) {
	s := groupTestInstall(t)
	groupAloneAfter = time.Minute
	synctest.Test(t, func(t *testing.T) {
		m := groupTestManager()
		if err := m.PlaceVoiceChat(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}); err != nil {
			t.Fatal(err)
		}
		call := groupTestCurrent(m)
		// The library repeats whom we asked for, as soon as somebody listens.
		m.onGroupState(call, groupTestState(0, groupTestAna, "outgoing", groupTestBen, "outgoing"))
		time.Sleep(time.Minute - time.Second)
		synctest.Wait()
		if s.hangups() != 0 || m.Info().EndReason != "" {
			t.Fatal("gave up too early")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if s.hangups() != 1 || m.Info().EndReason != EndNoReply {
			t.Fatalf("%d hangups, reason %q", s.hangups(), m.Info().EndReason)
		}
		m.endCall(call)
		synctest.Wait()
	})
}

// Whom somebody in the chat has rung, the server has told who is in it: they
// may stay after the others.
func TestAloneInAJoinedVoiceChat(t *testing.T) {
	groupTestInstall(t)
	m := groupTestManager()
	if !voiceChatHeard(m, voiceChatOffer("", true)) {
		t.Fatal("does not ring")
	}
	s := &meowcaller.Call{}
	m.onIncoming(s)
	voipTestEnd(t, m, s)
	m.onGroupState(s, groupTestState(1, groupTestAna, "left"))
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.group.answered {
		t.Fatal("would leave after a minute")
	}
}

// What the user started on the phone is no news to them.
func TestOwnCallIsNoNews(t *testing.T) {
	groupTestInstall(t)
	noticeDelay = 0
	m := groupTestManager()
	self, _ := types.ParseJID(groupTestAna)
	m.self = func() []types.JID { return []types.JID{self} }
	told := &groupTestNotices{}
	m.SetOnNotice(told.add)
	if voiceChatHeard(m, voiceChatOffer("mine", false)) {
		t.Fatal("rings")
	}
	n := groupTestNotice("mine too")
	n.CallCreator = types.JID{User: self.User, Server: self.Server, Device: 3}
	m.onCallEvent(n)
	other := groupTestNotice("theirs")
	other.CallCreator = types.NewJID("15550199", types.HiddenUserServer)
	m.onCallEvent(other)
	voipTestWait(t, "the other call", func() bool { return len(told.all()) > 0 })
	time.Sleep(20 * time.Millisecond)
	if all := told.all(); len(all) != 1 || all[0].CallID != "theirs" {
		t.Fatalf("%+v", all)
	}
}

// Why a call that we placed was over at once reaches the user, before it is
// forgotten.
func TestCallEndReasons(t *testing.T) {
	for _, tc := range []struct {
		reason string
		voice  bool
		want   string
	}{
		{"server:412", true, EndGroupTooLarge},
		{"server:412", false, EndRefused},
		{"server:403", true, EndRefused},
		{"hangup", true, ""},
		{"remote", false, ""},
	} {
		groupTestInstall(t)
		m := groupTestManager()
		var mu sync.Mutex
		var reasons []string
		m.SetOnChange(func(i Info) { mu.Lock(); reasons = append(reasons, i.EndReason); mu.Unlock() })
		var err error
		if tc.voice {
			err = m.PlaceVoiceChat(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen})
		} else {
			err = m.PlaceGroup(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}, false, true)
		}
		if err != nil {
			t.Fatal(err)
		}
		call := groupTestCurrent(m)
		voipTestWait(t, "the audio", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.speaker != nil })
		m.noteEndReason(call, tc.reason)
		m.noteEndReason(&meowcaller.Call{}, "server:500") // another call
		if got := m.Info().EndReason; got != tc.want {
			t.Errorf("%s, voice chat %v: %q, want %q", tc.reason, tc.voice, got, tc.want)
		}
		m.endCall(call)
		if got := m.Info().EndReason; got != "" {
			t.Errorf("%s: kept after the call: %q", tc.reason, got)
		}
		// Another goroutine may be the one that tells it.
		voipTestWait(t, "the user to be told of "+tc.reason, func() bool {
			mu.Lock()
			defer mu.Unlock()
			return slices.Contains(reasons, tc.want)
		})
	}
}

// The history knows a voice chat before its row is written.
type voiceChatHistory struct {
	groupHistoryStub
	order []string
}

func (h *voiceChatHistory) MarkVoiceChat(id string) { h.order = append(h.order, "mark "+id) }
func (h *voiceChatHistory) CallStarted(id, peer, chat, direction, state string, at int64, video bool) {
	h.order = append(h.order, "start "+id)
	h.groupHistoryStub.CallStarted(id, peer, chat, direction, state, at, video)
}

func TestVoiceChatHistory(t *testing.T) {
	groupTestInstall(t)
	h := &voiceChatHistory{}
	m := groupTestManager()
	m.SetHistory(h)
	who := []string{groupTestAna, groupTestBen}
	if err := m.PlaceVoiceChat(t.Context(), groupTestJID, who); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, groupTestCurrent(m))
	if !slices.Equal(h.order, []string{"mark ", "start "}) {
		t.Fatalf("%q", h.order)
	}
	h.order, m = nil, groupTestManager()
	m.SetHistory(h)
	if err := m.PlaceGroup(t.Context(), groupTestJID, who, false, true); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, groupTestCurrent(m))
	if !slices.Equal(h.order, []string{"start "}) {
		t.Fatalf("%q", h.order)
	}
}
