package voip

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow/types"
)

// statusTestLine plays a call second by second.
type statusTestLine struct {
	now    time.Time
	stats  meowcaller.MediaStats
	expect hearing
	watch  qualityWatch
}

func newStatusTestLine() *statusTestLine {
	return &statusTestLine{now: missedTestAt, expect: hearSomebody}
}

// run plays seconds in each of which came packets arrive and lost are lost,
// and returns what is shown after each.
func (l *statusTestLine) run(seconds int, relay bool, came, lost uint64) []string {
	var out []string
	for range seconds {
		l.now = l.now.Add(time.Second)
		if relay {
			l.stats.RelayBytes += 1000
			l.stats.LastRelay = l.now
		}
		if came > 0 {
			l.stats.AudioPackets += came
			l.stats.LastAudio = l.now
		}
		l.stats.AudioLost += lost
		out = append(out, l.watch.look(l.now, l.stats, l.expect))
	}
	return out
}

// statusTestFrom is the second (from 1) in which want first shows, 0 for never.
func statusTestFrom(states []string, want string) int { return slices.Index(states, want) + 1 }

func TestQualityReconnecting(t *testing.T) {
	l := newStatusTestLine()
	if got := l.run(10, true, 16, 0); statusTestFrom(got, "") != 1 || slices.ContainsFunc(got, func(s string) bool { return s != "" }) {
		t.Fatalf("a good call: %q", got)
	}
	got := l.run(30, false, 0, 0)
	if at := statusTestFrom(got, QualityReconnecting); at != int(relayQuietMax/time.Second) || got[len(got)-1] != QualityReconnecting || slices.Contains(got, QualitySilent) {
		t.Fatalf("since second %d: %q", at, got)
	}
	// It comes back: what was lost meanwhile is no weak connection.
	l.stats.AudioLost += 400
	got = l.run(10, true, 16, 0)
	if got[0] != QualityReconnecting || got[qualitySettle-1] != "" || slices.Contains(got, QualityWeak) {
		t.Fatalf("back again: %q", got)
	}
}

// Without a measurement there is nothing to warn of. Without any sound the time
// counts from the first look.
func TestQualityFromTheStart(t *testing.T) {
	l := newStatusTestLine()
	if got := l.run(60, false, 0, 0); slices.ContainsFunc(got, func(s string) bool { return s != "" }) {
		t.Errorf("nothing measured: %q", got)
	}
	if at := statusTestFrom(l.run(20, true, 0, 0), QualitySilent); at != 1+int(audioQuietMax/time.Second) {
		t.Errorf("silent since second %d", at)
	}
}

func TestQualitySilent(t *testing.T) {
	for name, tc := range map[string]struct {
		expect hearing
		after  int
	}{
		"somebody should be heard": {hearSomebody, int(audioQuietMax / time.Second)},
		"nobody told us":           {hearPerhaps, int(audioQuietUnsure / time.Second)},
		"all are muted":            {hearNobody, 0},
	} {
		l := newStatusTestLine()
		l.expect = tc.expect
		l.run(10, true, 16, 0)
		got := l.run(60, true, 0, 0)
		if at := statusTestFrom(got, QualitySilent); at != tc.after {
			t.Errorf("%s: silent since second %d, want %d", name, at, tc.after)
		}
	}

	// They unmute: from then on they should be heard.
	l := newStatusTestLine()
	l.expect = hearNobody
	l.run(60, true, 0, 0)
	l.expect = hearSomebody
	got := l.run(10, true, 0, 0)
	if at := statusTestFrom(got, QualitySilent); at != 1+int(audioQuietMax/time.Second) {
		t.Errorf("after unmuting: since second %d", at)
	}
	if got = l.run(5, true, 16, 0); got[0] != QualitySilent || got[qualitySettle-1] != "" {
		t.Errorf("heard again: %q", got)
	}

	// The connection is back before the sound: that takes its time too.
	l.run(20, false, 0, 0)
	got = l.run(6, true, 0, 0)
	if slices.Contains(got, QualitySilent) || got[5] != "" {
		t.Errorf("after reconnecting: %q", got)
	}
}

func TestQualityWeak(t *testing.T) {
	l := newStatusTestLine()
	l.run(10, true, 16, 0)
	if got := l.run(20, true, 15, 1); slices.Contains(got, QualityWeak) {
		t.Errorf("a few lost packets: %q", got)
	}
	got := l.run(20, true, 10, 6)
	if at := statusTestFrom(got, QualityWeak); at < 2 || at > lossTicks || got[19] != QualityWeak {
		t.Errorf("a third is lost: weak since second %d: %q", at, got)
	}
	// Between the two limits it stays as it is, in either state.
	if got := l.run(20, true, 14, 2); got[19] != QualityWeak {
		t.Errorf("still lossy: %q", got)
	}
	got = l.run(20, true, 16, 0)
	if at := statusTestFrom(got, ""); at < qualitySettle || got[19] != "" {
		t.Errorf("good again since second %d: %q", at, got)
	}
	if got := l.run(20, true, 14, 2); slices.Contains(got, QualityWeak) {
		t.Errorf("below the limit: %q", got)
	}
	// Too few packets to tell.
	l = newStatusTestLine()
	if got := l.run(20, true, 1, 1); slices.Contains(got, QualityWeak) {
		t.Errorf("hardly any sound: %q", got)
	}
	// A pause is no loss, whatever the numbers say after it.
	l = newStatusTestLine()
	l.run(10, true, 16, 0)
	l.run(6, true, 0, 0)
	l.stats.AudioLost += 100
	if got := l.run(10, true, 16, 0); slices.Contains(got, QualityWeak) {
		t.Errorf("after a pause: %q", got)
	}
}

// A line that changes every second makes no flicker.
func TestQualitySettles(t *testing.T) {
	w := qualityWatch{}
	var got []string
	for _, q := range []string{"", QualityWeak, "", QualityWeak, "", QualityReconnecting, QualityWeak, "", QualitySilent, "", ""} {
		got = append(got, w.settle(q))
	}
	want := []string{"", QualityWeak, QualityWeak, QualityWeak, QualityWeak, QualityReconnecting, QualityReconnecting, "", QualitySilent, QualitySilent, ""}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

// statusTestSeams scripts what the library measures.
type statusTestSeams struct {
	mu     sync.Mutex
	stats  meowcaller.MediaStats
	levels map[types.JID]float32
	mute   func(types.JID, bool)
	hold   func(types.JID, bool)
}

func (s *statusTestSeams) set(f func()) { s.mu.Lock(); defer s.mu.Unlock(); f() }

func statusTestInstall(t *testing.T) *statusTestSeams {
	t.Helper()
	groupTestInstall(t)
	s := &statusTestSeams{}
	pStats, pLevels, pMute, pHold := callStatsFn, callLevelsFn, watchMutesFn, watchHoldsFn
	t.Cleanup(func() { callStatsFn, callLevelsFn, watchMutesFn, watchHoldsFn = pStats, pLevels, pMute, pHold })
	callStatsFn = func(*meowcaller.Call) meowcaller.MediaStats { s.mu.Lock(); defer s.mu.Unlock(); return s.stats }
	callLevelsFn = func(*meowcaller.Call) map[types.JID]float32 { s.mu.Lock(); defer s.mu.Unlock(); return s.levels }
	watchMutesFn = func(_ *meowcaller.Call, fn func(types.JID, bool)) { s.set(func() { s.mute = fn }) }
	watchHoldsFn = func(_ *meowcaller.Call, fn func(types.JID, bool)) { s.set(func() { s.hold = fn }) }
	return s
}

func statusTestJID(s string) types.JID {
	j, err := types.ParseJID(s)
	if err != nil {
		panic(err)
	}
	return j
}

func statusTestGroup(who ...string) {
	callGroupStateFn = func(*meowcaller.Call) (meowcaller.GroupCallState, bool) { return groupTestState(1, who...), true }
}

func TestPeerMuted(t *testing.T) {
	s := statusTestInstall(t)
	m, states := groupTestManager(), &missedTestStates{}
	m.SetOnChange(states.add)
	call := missedTestCall(missedTestID)
	if err := m.adopt(call, "outgoing", groupTestAna); err != nil {
		t.Fatal(err)
	}
	first := s.mute
	n := states.count()
	first(statusTestJID(groupTestAna), false) // nothing new to show
	if states.count() != n || m.Info().PeerMuted {
		t.Errorf("%d states, %+v", states.count()-n, m.Info())
	}
	first(statusTestJID(groupTestAna), true)
	first(statusTestJID(groupTestAna), true)
	if states.count() != n+1 || !states.last().PeerMuted {
		t.Errorf("%d states, last %+v", states.count()-n, states.last())
	}
	missedTestEnd(call, "hangup")
	first(statusTestJID(groupTestAna), true) // the call is over
	if states.last() != (Info{State: "idle"}) {
		t.Errorf("%+v", states.last())
	}
	if err := m.adopt(missedTestCall("next"), "outgoing", groupTestAna); err != nil {
		t.Fatal(err)
	}
	if first(statusTestJID(groupTestAna), true); m.Info().PeerMuted {
		t.Error("the next call has the last one's state")
	}
}

func TestPeopleMuted(t *testing.T) {
	s := statusTestInstall(t)
	statusTestGroup(groupTestAna, "connected", groupTestBen, "connected", groupTestCem, "ringing")
	m := groupTestManager()
	if err := m.adopt(missedTestCall(missedTestID), "incoming", groupTestJID); err != nil {
		t.Fatal(err)
	}
	s.mute(statusTestJID(groupTestBen), true)
	s.mute(statusTestJID(groupTestCem), true) // ahead of joining
	muted := func() (out []string) {
		for _, p := range m.Info().Group.People {
			if p.Muted {
				out = append(out, p.JID)
			}
		}
		return out
	}
	if got := muted(); !slices.Equal(got, []string{groupTestBen}) || m.Info().PeerMuted {
		t.Errorf("muted %q", got)
	}
	m.onGroupState(m.call, groupTestState(2, groupTestAna, "connected", groupTestCem, "connected"))
	if got := muted(); !slices.Equal(got, []string{groupTestCem}) {
		t.Errorf("after joining %q", got)
	}
}

// Nobody is to be heard from a phone that holds the call.
func TestOnHold(t *testing.T) {
	s := statusTestInstall(t)
	m, states := groupTestManager(), &missedTestStates{}
	m.SetOnChange(states.add)
	expect := func(name string, want hearing) {
		t.Helper()
		m.mu.Lock()
		defer m.mu.Unlock()
		if got := m.hearingLocked(); got != want {
			t.Errorf("%s: %d, want %d", name, got, want)
		}
	}
	ana, ben := statusTestJID(groupTestAna), statusTestJID(groupTestBen)
	call := missedTestCall(missedTestID)
	if err := m.adopt(call, "outgoing", groupTestAna); err != nil {
		t.Fatal(err)
	}
	s.hold(ana, true)
	expect("on hold, not told of the microphone", hearNobody)
	s.mute(ana, false)
	expect("on hold", hearNobody)
	if !states.last().PeerOnHold || states.last().PeerMuted {
		t.Errorf("%+v", states.last())
	}
	s.hold(ana, false)
	expect("taken up again", hearSomebody)
	if states.last().PeerOnHold {
		t.Errorf("%+v", states.last())
	}
	missedTestEnd(call, "")

	statusTestGroup(groupTestAna, "connected", groupTestBen, "connected")
	if err := m.adopt(missedTestCall("group"), "incoming", groupTestJID); err != nil {
		t.Fatal(err)
	}
	s.mute(ana, false)
	s.mute(ben, true)
	expect("group", hearSomebody)
	s.hold(ana, true)
	expect("group, the only one to hear holds", hearNobody)
	if m.Info().PeerOnHold {
		t.Error("a group has no other side")
	}
}

func TestWhoShouldBeHeard(t *testing.T) {
	ana, ben := statusTestJID(groupTestAna), statusTestJID(groupTestBen)
	joined, ringing := "connected", "ringing"
	for name, tc := range map[string]struct {
		group []string // nil: a call between two
		mutes map[types.JID]bool
		want  hearing
	}{
		"two, not told":            {nil, nil, hearPerhaps},
		"two, not muted":           {nil, map[types.JID]bool{ana: false}, hearSomebody},
		"two, muted":               {nil, map[types.JID]bool{ana: true}, hearNobody},
		"nobody joined":            {[]string{groupTestAna, ringing}, map[types.JID]bool{ana: false}, hearNobody},
		"group, not told":          {[]string{groupTestAna, joined, groupTestBen, joined}, map[types.JID]bool{ana: true}, hearPerhaps},
		"group, one not muted":     {[]string{groupTestAna, joined, groupTestBen, joined}, map[types.JID]bool{ben: false}, hearSomebody},
		"group, everybody muted":   {[]string{groupTestAna, joined, groupTestBen, joined}, map[types.JID]bool{ana: true, ben: true}, hearNobody},
		"group, others called yet": {[]string{groupTestAna, joined, groupTestBen, ringing}, map[types.JID]bool{ana: true}, hearNobody},
	} {
		t.Run(name, func(t *testing.T) {
			s := statusTestInstall(t)
			m := groupTestManager()
			if tc.group != nil {
				statusTestGroup(tc.group...)
			}
			if err := m.adopt(missedTestCall(missedTestID), "incoming", groupTestAna); err != nil {
				t.Fatal(err)
			}
			for who, muted := range tc.mutes {
				s.mute(who, muted)
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			if got := m.hearingLocked(); got != tc.want {
				t.Errorf("%d, want %d", got, tc.want)
			}
		})
	}
}

// The watch runs from the first sound to the end of the call, once, and tells
// changes only.
func TestQualityWatch(t *testing.T) {
	s := statusTestInstall(t)
	synctest.Test(t, func(t *testing.T) {
		m, states := groupTestManager(), &missedTestStates{}
		m.SetOnChange(states.add)
		var looks atomic.Int32
		stats := callStatsFn
		callStatsFn = func(c *meowcaller.Call) meowcaller.MediaStats { looks.Add(1); return stats(c) }
		call := missedTestCall(missedTestID)
		if err := m.adopt(call, "outgoing", groupTestAna); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Second)
		if looks.Load() != 0 {
			t.Fatal("watches a call that rings")
		}
		s.set(func() { s.stats.LastRelay, s.stats.LastAudio = time.Now(), time.Now() })
		m.mediaFlows(call)
		m.mediaFlows(call)
		n := states.count()
		time.Sleep(3*time.Second + time.Millisecond)
		synctest.Wait()
		if looks.Load() != 3 || states.count() != n {
			t.Fatalf("%d looks, %d news", looks.Load(), states.count()-n)
		}
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if states.count() != n+1 || states.last().Quality != QualityReconnecting {
			t.Fatalf("%d news, last %+v", states.count()-n, states.last())
		}
		missedTestEnd(call, "")
		synctest.Wait()
		at := looks.Load()
		time.Sleep(10 * time.Second)
		if looks.Load() != at || states.last() != (Info{State: "idle"}) {
			t.Fatalf("goes on after the call: %+v", states.last())
		}
	})
}

// A look that began before the call ended changes nothing.
func TestQualityOfAnotherCall(t *testing.T) {
	statusTestInstall(t)
	m := groupTestManager()
	if m.checkQuality(missedTestCall("old"), &qualityWatch{}, time.Now(), meowcaller.MediaStats{}) {
		t.Error("news of no call")
	}
}

func TestSpeaking(t *testing.T) {
	s := statusTestInstall(t)
	if (*Manager)(nil).Speaking() != nil {
		t.Error("without a manager")
	}
	m := groupTestManager()
	statusTestGroup(groupTestAna, "connected", groupTestBen, "connected", groupTestCem, "ringing")
	call := missedTestCall(missedTestID)
	if err := m.adopt(call, "outgoing", groupTestJID); err != nil {
		t.Fatal(err)
	}
	ana, ben, cem := statusTestJID(groupTestAna), statusTestJID(groupTestBen), statusTestJID(groupTestCem)
	level := func(who types.JID, v float32) { s.set(func() { s.levels = map[types.JID]float32{who: v, cem: 1} }) }
	level(ana, 1)
	if got := m.Speaking(); got != nil {
		t.Errorf("before any sound: %q", got)
	}
	m.mediaFlows(call)
	if got := m.Speaking(); !slices.Equal(got, []string{groupTestAna}) {
		t.Errorf("speaks %q", got)
	}
	now := missedTestAt
	for i, step := range []struct {
		who   types.JID
		level float32
		after time.Duration
		want  []string
	}{
		{ana, speakStart, 0, []string{groupTestAna}},
		{ana, 0, speakHold / 2, []string{groupTestAna}},                        // between two words
		{ana, speakKeep, speakHold / 4, []string{groupTestAna}},                // softly, but goes on
		{ben, speakStart, speakHold / 2, []string{groupTestAna, groupTestBen}}, // both
		{ben, speakKeep / 2, speakHold / 2, []string{groupTestBen}},            // only the second is recent
		{ben, speakKeep, speakHold, nil},                                       // too soft to begin with
		{ben, 1, time.Second, []string{groupTestBen}},
	} {
		now = now.Add(step.after)
		level(step.who, step.level)
		if got := m.speakingAt(now); !slices.Equal(got, step.want) {
			t.Errorf("step %d: %q, want %q", i, got, step.want)
		}
	}
	s.mute(ben, true)
	if got := m.speakingAt(now); got != nil {
		t.Errorf("speaks while muted: %q", got)
	}
}

func TestPeerSpeaking(t *testing.T) {
	s := statusTestInstall(t)
	m := groupTestManager()
	call := missedTestCall(missedTestID)
	*missedTestField[types.JID](call, "peer") = types.JID{User: "101", Device: 3, Server: types.HiddenUserServer}
	if err := m.adopt(call, "incoming", groupTestAna); err != nil {
		t.Fatal(err)
	}
	m.mediaFlows(call)
	if got := m.Speaking(); got != nil {
		t.Errorf("quiet: %q", got)
	}
	s.set(func() { s.levels = map[types.JID]float32{types.NewJID("101", types.HiddenUserServer): 0.2} })
	if got := m.Speaking(); !slices.Equal(got, []string{m.Info().Peer}) || got[0] == "" {
		t.Errorf("%q, the peer is %q", got, m.Info().Peer)
	}
	// The call ends while its levels are read.
	levels := callLevelsFn
	callLevelsFn = func(c *meowcaller.Call) map[types.JID]float32 { missedTestEnd(call, ""); return levels(c) }
	if got := m.Speaking(); got != nil {
		t.Errorf("after the call: %q", got)
	}
}

// Everything at once.
func TestCallStatusRaces(t *testing.T) {
	s := statusTestInstall(t)
	prev := qualityTick
	t.Cleanup(func() { qualityTick = prev })
	qualityTick = time.Millisecond
	m := groupTestManager()
	m.SetOnChange(func(Info) {})
	call := missedTestCall(missedTestID)
	if err := m.adopt(call, "outgoing", groupTestAna); err != nil {
		t.Fatal(err)
	}
	mute := s.mute
	m.mediaFlows(call)
	var wg sync.WaitGroup
	for _, f := range []func(){
		func() { mute(statusTestJID(groupTestAna), true) },
		func() { mute(statusTestJID(groupTestAna), false) },
		func() { m.Speaking() },
		func() { m.Info() },
		func() { m.mediaFlows(call) },
		func() { time.Sleep(3 * time.Millisecond); missedTestEnd(call, "") },
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 5 {
				f()
			}
		}()
	}
	wg.Wait()
	if got := m.Info(); got != (Info{State: "idle"}) {
		t.Errorf("%+v", got)
	}
}
