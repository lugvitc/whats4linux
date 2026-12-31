package voip

import (
	"errors"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// ownVoiceChat is a voice chat that we started, with these people in it (jid,
// state, jid, ...).
func ownVoiceChat(t *testing.T, m *Manager, who ...string) *meowcaller.Call {
	t.Helper()
	if err := m.PlaceVoiceChat(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}); err != nil {
		t.Fatal(err)
	}
	call := groupTestCurrent(m)
	voipTestEnd(t, m, call)
	m.onGroupState(call, groupTestState(1, who...))
	return call
}

// leave ends call as hanging up does.
func leave(m *Manager, call *meowcaller.Call) {
	m.mu.Lock()
	r := m.recordOfLocked(call)
	m.mu.Unlock()
	if r != nil {
		m.callOver(r, endHangup)
	}
}

func voiceChatOver() *events.CallTerminate {
	return &events.CallTerminate{BasicCallMeta: types.BasicCallMeta{Timestamp: time.Now()}}
}

// A voice chat goes on when we leave it with others in it: that is told, so that
// the user can go back, and later that it is over.
func TestVoiceChatWeLeft(t *testing.T) {
	in, out := []string{groupTestAna, "connected", groupTestBen, "invited"}, []string{groupTestAna, "invited", groupTestBen, "invited"}
	for _, tc := range []struct {
		name string
		call func(t *testing.T, s *groupTestSeams, m *Manager) *meowcaller.Call
		told bool
	}{
		{"our own", func(t *testing.T, _ *groupTestSeams, m *Manager) *meowcaller.Call {
			return ownVoiceChat(t, m, in...)
		}, true},
		{"nobody came", func(t *testing.T, _ *groupTestSeams, m *Manager) *meowcaller.Call {
			return ownVoiceChat(t, m, out...)
		}, false},
		{"everybody else had left", func(t *testing.T, _ *groupTestSeams, m *Manager) *meowcaller.Call {
			call := ownVoiceChat(t, m, in...)
			m.onGroupState(call, groupTestState(2, groupTestAna, "terminated"))
			return call
		}, false},
		{"over for everybody", func(t *testing.T, _ *groupTestSeams, m *Manager) *meowcaller.Call {
			call := ownVoiceChat(t, m, in...)
			m.onCallEvent(voiceChatOver())
			return call
		}, false},
		{"the app quits", func(t *testing.T, _ *groupTestSeams, m *Manager) *meowcaller.Call {
			call := ownVoiceChat(t, m, in...)
			if err := m.Leave(); err != nil {
				t.Fatal(err)
			}
			return call
		}, false},
		{"an invitation we took", func(t *testing.T, s *groupTestSeams, m *Manager) *meowcaller.Call {
			voiceChatHeard(m, voiceChatOffer("", true))
			call := s.ring(t, m, in...)
			if err := m.Answer(""); err != nil {
				t.Fatal(err)
			}
			return call
		}, true},
		{"an invitation we did not take", func(t *testing.T, s *groupTestSeams, m *Manager) *meowcaller.Call {
			voiceChatHeard(m, voiceChatOffer("", true))
			return s.ring(t, m, in...)
		}, false},
		{"a group call", func(t *testing.T, _ *groupTestSeams, m *Manager) *meowcaller.Call {
			if err := m.PlaceGroup(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}, true, false); err != nil {
				t.Fatal(err)
			}
			call := groupTestCurrent(m)
			voipTestEnd(t, m, call)
			m.onGroupState(call, groupTestState(1, in...))
			return call
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, m, told := groupTestInstall(t), groupTestManager(), &groupTestNotices{}
			m.SetOnNotice(told.add)
			call := tc.call(t, s, m)
			if n := told.all(); len(n) != 0 {
				t.Fatalf("news while we are in it: %+v", n)
			}
			leave(m, call)
			if !tc.told {
				time.Sleep(20 * time.Millisecond)
				if n := told.all(); len(n) != 0 {
					t.Fatalf("%+v", n)
				}
				return
			}
			voipTestWait(t, "that it goes on", func() bool { return len(told.all()) == 1 })
			if n := told.all()[0]; !n.Left || n.Over || !n.VoiceChat || n.GroupJID != groupTestJID {
				t.Fatalf("%+v", n)
			}
			m.onCallEvent(voiceChatOver())
			voipTestWait(t, "the end", func() bool { return len(told.all()) == 2 })
			if n := told.all()[1]; !n.Over || n.Left || n.GroupJID != groupTestJID {
				t.Fatalf("%+v", n)
			}
		})
	}
}

// The end can also look like an offer.
func TestVoiceChatWeLeftOverByOffer(t *testing.T) {
	groupTestInstall(t)
	m, told := groupTestManager(), &groupTestNotices{}
	m.SetOnNotice(told.add)
	leave(m, ownVoiceChat(t, m, groupTestAna, "connected"))
	voipTestWait(t, "that it goes on", func() bool { return len(told.all()) == 1 })
	ev := voiceChatOffer("", false)
	ev.Data.Attrs["is_call_ended"] = "1"
	if voiceChatHeard(m, ev) {
		t.Fatal("it rings")
	}
	voipTestWait(t, "the end", func() bool { return len(told.all()) == 2 && told.all()[1].Over })
}

// We go back into our own voice chat. It is still ours: not one that somebody
// else started.
func TestJoinOurVoiceChatAgain(t *testing.T) {
	s := joinTestInstall(t) // the announcement of another one, over by now
	s.m.onCallEvent(voiceChatOver())
	voipTestWait(t, "the end", func() bool { return len(s.told.all()) == 2 })
	s.m.mu.Lock()
	s.m.heard = nil
	s.m.mu.Unlock()

	call := ownVoiceChat(t, s.m, groupTestAna, "connected")
	leave(s.m, call)
	voipTestWait(t, "that it goes on", func() bool { return len(s.told.all()) == 3 })
	*callField[types.JID](s.call, "peer"), _ = types.ParseJID(groupTestMe)
	if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); err != nil {
		t.Fatal(err)
	}
	i := s.m.Info()
	if i.Direction != "outgoing" || i.Peer != groupTestJID || i.ChatJID != groupTestJID || i.Group == nil || !i.Group.VoiceChat || !i.Group.Open {
		t.Fatalf("%+v %+v", i, i.Group)
	}
	if got := s.h.started(); len(got) != 2 || got[1].direction != "outgoing" || got[1].chat != groupTestJID {
		t.Fatalf("%+v", got)
	}
	leave(s.m, s.call)
	voipTestWait(t, "that it still goes on", func() bool { return len(s.told.all()) == 4 && s.told.all()[3].Left })
}

// Nobody is in the voice chat of another any more when we leave it: it is over,
// even if the server does not say so. While we do not know who is in it, we say
// nothing.
func TestLeaveEmptyVoiceChat(t *testing.T) {
	for _, known := range []bool{true, false} {
		s := joinTestInstall(t)
		if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); err != nil {
			t.Fatal(err)
		}
		if known {
			s.m.onGroupState(s.call, groupTestState(2, groupTestAna, "terminated", groupTestMe, "connected"))
		} else {
			s.m.mu.Lock()
			s.m.group.people = nil
			s.m.mu.Unlock()
		}
		leave(s.m, s.call)
		if !known {
			time.Sleep(20 * time.Millisecond)
			if n := s.told.all(); len(n) != 1 {
				t.Fatalf("%+v", n)
			}
			continue
		}
		voipTestWait(t, "the end", func() bool { return len(s.told.all()) == 2 })
		if n := s.told.all()[1]; !n.Over || n.Left {
			t.Fatalf("%+v", n)
		}
		if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); !errors.Is(err, ErrVoiceChatOver) {
			t.Fatal(err)
		}
	}
}
