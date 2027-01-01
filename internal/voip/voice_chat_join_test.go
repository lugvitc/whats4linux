package voip

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"
	"unsafe"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// joinTest is a Manager that was told of a voice chat with the ID "" (that of a
// zero Call), and a library that lets it in.
type joinTest struct {
	*groupTestSeams
	m     *Manager
	told  *groupTestNotices
	h     *endHistory
	call  *meowcaller.Call
	asked int
	join  func(ctx context.Context) (*meowcaller.Call, error)
}

// endHistory also keeps why calls ended.
type endHistory struct {
	groupHistoryStub
	reasons []string
	voice   []string
}

func (h *endHistory) CallEnded(id, state, reason string, connectedAt, endedAt int64) {
	h.groupHistoryStub.CallEnded(id, state, reason, connectedAt, endedAt)
	h.mu.Lock()
	h.reasons = append(h.reasons, state+" "+reason)
	h.mu.Unlock()
}
func (h *endHistory) MarkVoiceChat(id string) {
	h.mu.Lock()
	h.voice = append(h.voice, id)
	h.mu.Unlock()
}
func (h *endHistory) ends() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.reasons)
}

func joinTestInstall(t *testing.T) *joinTest {
	t.Helper()
	s := &joinTest{groupTestSeams: groupTestInstall(t), m: groupTestManager(), told: &groupTestNotices{}, h: &endHistory{}, call: &meowcaller.Call{}}
	pJoin, pRung, pUnheard := joinVoiceChatFn, rungMeanwhileFor, unheardEnd
	t.Cleanup(func() { joinVoiceChatFn, rungMeanwhileFor, unheardEnd = pJoin, pRung, pUnheard })
	noticeDelay = 0
	s.states[s.call] = groupTestState(1, groupTestAna, "connected", groupTestMe, "connected")
	s.join = func(context.Context) (*meowcaller.Call, error) { return s.call, nil }
	joinVoiceChatFn = func(ctx context.Context, _ *meowcaller.Client, id string) (*meowcaller.Call, error) {
		if id != "" {
			t.Errorf("asked for %q", id)
		}
		s.mu.Lock()
		s.asked++
		s.mu.Unlock()
		return s.join(ctx)
	}
	s.m.SetHistory(s.h)
	s.m.SetOnNotice(s.told.add)
	voipTestEnd(t, s.m, s.call)
	if voiceChatHeard(s.m, voiceChatOffer("", false)) {
		t.Fatal("the announcement rings")
	}
	voipTestWait(t, "the notice", func() bool { return len(s.told.all()) == 1 })
	return s
}

func TestJoinVoiceChat(t *testing.T) {
	s := joinTestInstall(t)
	if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); err != nil {
		t.Fatal(err)
	}
	i := s.m.Info()
	if i.Group == nil || !i.Group.VoiceChat || !i.Group.Open || i.Group.JID != groupTestJID || i.ChatJID != groupTestJID || i.Direction != "incoming" || i.Video {
		t.Fatalf("%+v %+v", i, i.Group)
	}
	if got := groupTestStates(i.Group); !slices.Equal(got, []string{groupTestAna + "=joined"}) {
		t.Fatalf("%v", got)
	}
	voipTestWait(t, "the audio", func() bool {
		s.m.mu.Lock()
		defer s.m.mu.Unlock()
		return s.m.mic != nil && s.m.speaker != nil
	})
	if got := s.h.started(); len(got) != 1 || got[0].chat != groupTestJID || got[0].direction != "incoming" || len(s.h.voice) != 1 {
		t.Fatalf("%+v, voice chats %v", got, s.h.voice)
	}
	// Once more, and somebody in it rings us: it is the call that we have.
	if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); err != nil || s.asked != 1 {
		t.Fatalf("%v, asked %d times", err, s.asked)
	}
	if voiceChatHeard(s.m, voiceChatOffer("", true)) {
		t.Fatal("it rings although we are in it")
	}
	if s.answers != 0 || s.hangups() != 0 || len(s.told.all()) != 1 {
		t.Fatalf("%d answers, %d hangups, %v", s.answers, s.hangups(), s.told.all())
	}
	// We leave, it goes on: it can be joined again.
	missedTestEnd(s.call, "hangup")
	if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); err != nil || s.asked != 2 {
		t.Fatalf("%v, asked %d times", err, s.asked)
	}
}

// callField is an unexported field of a library's call.
func callField[T any](c *meowcaller.Call, name string) *T {
	f := reflect.ValueOf(c).Elem().FieldByName(name)
	return (*T)(unsafe.Pointer(f.UnsafeAddr()))
}

// endLibraryCall ends c as the library does.
func endLibraryCall(c *meowcaller.Call, reason string) {
	mu := callField[sync.Mutex](c, "mu")
	mu.Lock()
	*callField[meowcaller.CallPhase](c, "phase") = meowcaller.CallPhaseEnded
	end := *callField[func(string)](c, "onEnd")
	mu.Unlock()
	end(reason)
}

func TestJoinVoiceChatThatIsNone(t *testing.T) {
	for name, spoil := range map[string]func(s *joinTest) (group, id string){
		"never heard of": func(*joinTest) (string, string) { return groupTestJID, "other" },
		"another group":  func(*joinTest) (string, string) { return "120363000000000002@g.us", "" },
		"over": func(s *joinTest) (string, string) {
			s.m.onCallEvent(&events.CallTerminate{BasicCallMeta: types.BasicCallMeta{Timestamp: time.Now()}})
			return groupTestJID, ""
		},
		"a group call": func(s *joinTest) (string, string) {
			s.m.onCallEvent(groupTestOffer("G", groupTestAna, groupTestJID, false))
			return groupTestJID, "G"
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := joinTestInstall(t)
			group, id := spoil(s)
			if err := s.m.JoinVoiceChat(t.Context(), group, id); !errors.Is(err, ErrVoiceChatOver) || s.asked != 0 {
				t.Errorf("%v, asked %d times", err, s.asked)
			}
		})
	}
	var none *Manager
	if none.JoinVoiceChat(t.Context(), groupTestJID, "") == nil {
		t.Error("joined without a manager")
	}
}

func TestJoinVoiceChatDuringACall(t *testing.T) {
	s := joinTestInstall(t)
	other := &meowcaller.Call{}
	*callField[string](other, "id") = "other"
	if err := s.m.adopt(other, "outgoing", groupTestAna); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, s.m, other)
	if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); err == nil || s.asked != 0 || groupTestCurrent(s.m) != other {
		t.Fatalf("%v, asked %d times", err, s.asked)
	}
	s.m.endCall(other)
	// The other call begins while we are asking.
	s.join = func(context.Context) (*meowcaller.Call, error) {
		return s.call, s.m.adopt(other, "incoming", groupTestAna)
	}
	if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); err == nil || groupTestCurrent(s.m) != other || s.hangups() != 1 {
		t.Fatalf("%v, %d hangups", err, s.hangups())
	}
}

func TestJoinVoiceChatRefused(t *testing.T) {
	for _, code := range []string{"401", "403", "405", "412", "500", "odd"} {
		t.Run(code, func(t *testing.T) {
			s := joinTestInstall(t)
			s.join = func(context.Context) (*meowcaller.Call, error) {
				return nil, &meowcaller.VoiceChatRefusedError{Code: code}
			}
			if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); !errors.Is(err, ErrVoiceChatRefused) {
				t.Fatalf("%s: %v", code, err)
			}
			if groupTestCurrent(s.m) != nil || len(s.h.started()) != 0 || s.hangups() != 0 {
				t.Fatalf("%s: something is left", code)
			}
			// It goes on, and somebody in it may still ring us.
			if s.m.heardLocked("").ended || !voiceChatHeard(s.m, voiceChatOffer("", true)) {
				t.Fatalf("%s: the invitation does not ring", code)
			}
		})
	}
}

// A voice chat that is no longer there is over for the user, too.
func TestJoinVoiceChatThatIsOver(t *testing.T) {
	for name, over := range map[string]error{
		"empty": meowcaller.ErrVoiceChatOver, "gone": &meowcaller.VoiceChatRefusedError{Code: "404"},
	} {
		t.Run(name, func(t *testing.T) {
			s := joinTestInstall(t)
			s.join = func(context.Context) (*meowcaller.Call, error) { return nil, over }
			if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); !errors.Is(err, ErrVoiceChatOver) {
				t.Fatalf("%s: %v", name, err)
			}
			voipTestWait(t, "the end", func() bool { return len(s.told.all()) == 2 })
			if n := s.told.all()[1]; !n.Over || !n.VoiceChat {
				t.Fatalf("%s: %+v", name, n)
			}
			// Unless somebody rings us from it later.
			later := voiceChatOffer("", true)
			later.Timestamp = time.Now().Add(time.Second)
			if !voiceChatHeard(s.m, later) {
				t.Fatalf("%s: does not ring later", name)
			}
		})
	}
}

func TestJoinVoiceChatFails(t *testing.T) {
	s := joinTestInstall(t)
	broken := errors.New("offline")
	s.join = func(context.Context) (*meowcaller.Call, error) { return nil, broken }
	if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); !errors.Is(err, broken) {
		t.Fatal(err)
	}
	// Called off when we were in it already.
	ctx, cancel := context.WithCancel(t.Context())
	s.join = func(context.Context) (*meowcaller.Call, error) { cancel(); return s.call, nil }
	if err := s.m.JoinVoiceChat(ctx, groupTestJID, ""); !errors.Is(err, context.Canceled) || s.hangups() != 1 {
		t.Fatalf("%v, %d hangups", err, s.hangups())
	}
	if groupTestCurrent(s.m) != nil || len(s.h.started()) != 0 {
		t.Fatal("something is left")
	}
}

// It rings here already: joining is answering.
func TestJoinVoiceChatThatRings(t *testing.T) {
	s := joinTestInstall(t)
	if !voiceChatHeard(s.m, voiceChatOffer("", true)) {
		t.Fatal("does not ring")
	}
	s.m.onIncoming(s.call)
	if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); err != nil || s.answers != 1 || s.asked != 0 {
		t.Fatalf("%v, %d answers, asked %d times", err, s.answers, s.asked)
	}
}

// It begins to ring while we ask: the library has that call and says so.
func TestJoinVoiceChatThatBeginsToRing(t *testing.T) {
	s := joinTestInstall(t)
	rung := make(chan struct{})
	s.join = func(context.Context) (*meowcaller.Call, error) {
		time.AfterFunc(30*time.Millisecond, func() {
			defer close(rung)
			s.m.onIncoming(s.call)
		})
		return nil, meowcaller.ErrVoiceChatJoined
	}
	err := s.m.JoinVoiceChat(t.Context(), groupTestJID, "")
	<-rung
	if err != nil || s.answers != 1 {
		t.Fatalf("%v, %d answers", err, s.answers)
	}
	s.m.endCall(s.call)
	// It never does.
	rungMeanwhileFor = 30 * time.Millisecond
	s.join = func(context.Context) (*meowcaller.Call, error) { return nil, meowcaller.ErrVoiceChatJoined }
	if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); err == nil {
		t.Fatal("joined nothing")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	rungMeanwhileFor = time.Hour
	if err := s.m.JoinVoiceChat(ctx, groupTestJID, ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// What the user is told when it ends right after we were let in, and what the
// history says. It was no call that we missed.
func TestJoinedVoiceChatEnds(t *testing.T) {
	for _, tc := range []struct{ reason, want, history string }{
		{"server:403", EndJoinRefused, "ended server:403"},
		{"server:412", EndJoinRefused, "ended server:412"},
		{"join_timeout", EndNoReply, "ended " + EndNoReply},
		{"hangup", "", "ended hangup"},
		{"remote", "", "ended remote"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			s := joinTestInstall(t)
			var mu sync.Mutex
			var reasons []string
			s.m.SetOnChange(func(i Info) { mu.Lock(); reasons = append(reasons, i.EndReason); mu.Unlock() })
			if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); err != nil {
				t.Fatal(err)
			}
			endLibraryCall(s.call, tc.reason)
			if got := s.h.ends(); !slices.Equal(got, []string{tc.history}) {
				t.Errorf("%s: history %q", tc.reason, got)
			}
			// Another goroutine may be telling the listener something: it tells
			// this, too, when it gets there.
			voipTestWait(t, "the listener", func() bool { s.m.mu.Lock(); defer s.m.mu.Unlock(); return !s.m.notifying })
			mu.Lock()
			if tc.want != "" && !slices.Contains(reasons, tc.want) || tc.want == "" && slices.ContainsFunc(reasons, func(r string) bool { return r != "" }) {
				t.Errorf("%s: %q", tc.reason, reasons)
			}
			mu.Unlock()
			if groupTestCurrent(s.m) != nil {
				t.Errorf("%s: the call is left", tc.reason)
			}
		})
	}
}

// The end can come before we listen for it.
func TestJoinedVoiceChatEndsUnheard(t *testing.T) {
	s := joinTestInstall(t)
	unheardEnd = 10 * time.Millisecond
	ended := callEndedFn
	t.Cleanup(func() { callEndedFn = ended })
	var over sync.Map
	callEndedFn = func(c *meowcaller.Call) bool { _, is := over.Load(c); return is }
	s.join = func(context.Context) (*meowcaller.Call, error) { over.Store(s.call, true); return s.call, nil }
	if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); err != nil {
		t.Fatal(err)
	}
	voipTestWait(t, "the end", func() bool { return groupTestCurrent(s.m) == nil })
	voipTestWait(t, "the history", func() bool { return slices.Equal(s.h.ends(), []string{"ended "}) })
}

// Any size of group: all its members are named to the library, nobody is looked
// up or left out.
func TestPlaceVoiceChatInALargeGroup(t *testing.T) {
	s, m := groupTestInstall(t), groupTestManager()
	s.reach = func([]string) ([]string, error) { return nil, errors.New("looked up") }
	var many []string
	for i := range 3 * MaxGroupPeople {
		many = append(many, fmt.Sprintf("%d@lid", 1000+i))
	}
	place := placeGroupFn
	placeGroupFn = func(ctx context.Context, c *meowcaller.Client, targets []string, opts meowcaller.GroupCallOptions) (*meowcaller.Call, error) {
		call, err := place(ctx, c, targets, opts)
		s.mu.Lock()
		delete(s.states, call) // the library lists nobody: nobody is asked
		s.mu.Unlock()
		return call, err
	}
	if err := m.PlaceVoiceChat(t.Context(), groupTestJID, many); err != nil {
		t.Fatal(err)
	}
	call := groupTestCurrent(m)
	voipTestEnd(t, m, call)
	if !slices.Equal(s.placed[0], many) || s.placedFor[0] != (meowcaller.GroupCallOptions{GroupJID: groupTestJID, VoiceChat: true}) {
		t.Fatalf("%d named, %+v", len(s.placed[0]), s.placedFor[0])
	}
	i := m.Info()
	if i.Group == nil || !i.Group.VoiceChat || i.Group.Open || i.Group.JID != groupTestJID || len(i.Group.People) != 0 || i.Peer != groupTestJID {
		t.Fatalf("%+v %+v", i, i.Group)
	}
	m.onGroupState(call, groupTestState(0, groupTestMe, "connected"))
	if g := m.Info().Group; !g.Open || len(g.People) != 0 {
		t.Fatalf("%+v", g)
	}
	m.noteEndReason(call, "server:412")
	if got := m.Info().EndReason; got != EndGroupTooLarge {
		t.Fatalf("reason %q", got)
	}
	m.endCall(call)

	s.placeErr = errors.New("a member has no LID")
	if err := m.PlaceVoiceChat(t.Context(), groupTestJID, many); !errors.Is(err, s.placeErr) || groupTestCurrent(m) != nil {
		t.Fatal(err)
	}
	s.placeErr = nil
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := m.PlaceVoiceChat(ctx, groupTestJID, many); !errors.Is(err, context.Canceled) || s.hangups() != 1 {
		t.Fatalf("%v, %d hangups", err, s.hangups())
	}
}

// Joins, invitations and ends in any order leave no call behind.
func TestJoinVoiceChatRaces(t *testing.T) {
	s := joinTestInstall(t)
	s.join = func(context.Context) (*meowcaller.Call, error) { return &meowcaller.Call{}, nil }
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _ = s.m.JoinVoiceChat(t.Context(), groupTestJID, "") })
		wg.Go(func() { voiceChatHeard(s.m, voiceChatOffer("", true)) })
		wg.Go(func() {
			if c := groupTestCurrent(s.m); c != nil {
				s.m.noteEndReason(c, "server:403")
				s.m.endCall(c)
			}
		})
		wg.Go(func() { s.m.Info() })
	}
	wg.Wait()
	if c := groupTestCurrent(s.m); c != nil {
		voipTestEnd(t, s.m, c)
	}
}

// Nobody rings us in a voice chat that we joined, from its first moment: to
// quit is to hang up, or the others would see us in it for a while.
func TestLeaveAJoinedVoiceChatAtOnce(t *testing.T) {
	s := joinTestInstall(t)
	var once sync.Once
	s.m.SetOnChange(func(i Info) {
		if i.Group != nil {
			once.Do(func() {
				done := make(chan struct{})
				go func() { defer close(done); _ = s.m.Leave() }()
				<-done
			})
		}
	})
	_ = s.m.JoinVoiceChat(t.Context(), groupTestJID, "")
	if s.hangups() != 1 || groupTestCurrent(s.m) != nil {
		t.Errorf("%d hangups, in a call %v", s.hangups(), groupTestCurrent(s.m) != nil)
	}
	if got := s.h.ends(); !slices.Equal(got, []string{"ended hangup"}) {
		t.Errorf("history %q", got)
	}
	time.Sleep(10 * time.Millisecond)
	if mics, speakers := s.opened(); len(mics)+len(speakers) != 0 {
		t.Errorf("opened %q and %q after quitting", mics, speakers)
	}
}

// Somebody rings us from the voice chat while we join it. That is news no more
// once we are in it.
func TestJoinedVoiceChatIsNotAnnounced(t *testing.T) {
	s := joinTestInstall(t)
	noticeDelay = 30 * time.Millisecond
	s.join = func(context.Context) (*meowcaller.Call, error) {
		ring := voiceChatOffer("", true)
		ring.Timestamp = time.Now().Add(2 * groupRingMax)
		s.m.onCallEvent(ring)
		wave := voiceChatOffer("", false)
		wave.Timestamp = ring.Timestamp
		s.m.onCallEvent(wave)
		return s.call, nil
	}
	if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * noticeDelay)
	if got := s.told.all(); len(got) != 1 {
		t.Errorf("told of it %d times: %+v", len(got), got)
	}
	// We leave: it can be news again, and can be joined again.
	waitingTestTell(s.call, "hangup")
	s.m.onCallEvent(voiceChatOffer("", false))
	if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); err != nil || s.asked != 2 {
		t.Errorf("%v, asked %d times", err, s.asked)
	}
}

// Not let in after all, as another call began meanwhile: then it is announced.
func TestVoiceChatNotJoinedIsAnnounced(t *testing.T) {
	s := joinTestInstall(t)
	noticeDelay = 30 * time.Millisecond
	other := &meowcaller.Call{}
	*callField[string](other, "id") = "other"
	s.join = func(context.Context) (*meowcaller.Call, error) {
		if err := s.m.adopt(other, "incoming", groupTestAna); err != nil {
			t.Error(err)
		}
		voipTestEnd(t, s.m, other)
		ring := voiceChatOffer("", true)
		ring.Timestamp = time.Now().Add(2 * groupRingMax)
		s.m.onCallEvent(ring)
		s.m.engage(meowcaller.IncomingOffer{CallID: "", Group: true})
		return s.call, nil
	}
	if err := s.m.JoinVoiceChat(t.Context(), groupTestJID, ""); err == nil {
		t.Fatal("joined during a call")
	}
	voipTestWait(t, "a notice", func() bool { return len(s.told.all()) == 2 })
}
