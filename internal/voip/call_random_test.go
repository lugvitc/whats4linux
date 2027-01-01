package voip

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"github.com/purpshell/meowcaller/signaling"
	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// Several goroutines do at random what the user, the people who call, the
// user's phone and the library can do, all at the same time. Whatever comes of
// it, some things are always true: see randomCalls.check.
//
// W4L_CALL_SEEDS=first-last runs other seeds than the usual ones, for as long as
// that takes.
func TestRandomCalls(t *testing.T) {
	first, last := seedsOf(t, 1, 150)
	for seed := first; seed <= last; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { randomCallsRun(t, seed) })
	}
}

// seedsOf returns the seeds to run, first to last unless W4L_CALL_SEEDS names others.
func seedsOf(t *testing.T, first, last uint64) (uint64, uint64) {
	t.Helper()
	if s := os.Getenv("W4L_CALL_SEEDS"); s != "" {
		from, to, _ := strings.Cut(s, "-")
		var err1, err2 error
		first, err1 = strconv.ParseUint(from, 10, 64)
		last, err2 = strconv.ParseUint(to, 10, 64)
		if err := errors.Join(err1, err2); err != nil {
			t.Fatal(err)
		}
	}
	return first, last
}

const (
	randomCallsHands = 5  // goroutines
	randomCallsSteps = 25 // of each
)

type randomCalls struct {
	*waitingTest
	seed  uint64
	quits bool // Leave is called in the middle of it

	mu       sync.Mutex
	calls    []*meowcaller.Call
	ids      int               // given out
	answered map[string]bool   // here
	declined map[string]bool   // here
	taken    map[string]bool   // by the phone
	hungUp   map[string]string // while it rang, by whom
	later    sync.WaitGroup    // what need not be done until the last call is over
}

func randomCallsRun(t *testing.T, seed uint64) {
	z := newRandomCalls(t, seed)
	stop := z.film()
	var hands sync.WaitGroup
	for hand := range randomCallsHands {
		hands.Go(func() {
			r := rand.New(rand.NewPCG(seed, uint64(hand)))
			for step := range randomCallsSteps {
				if z.quits && hand == 1 && step == randomCallsSteps/2 {
					_ = z.Leave()
				}
				z.step(r, hand)
				if r.IntN(4) == 0 {
					time.Sleep(time.Duration(r.IntN(200)) * time.Microsecond)
				}
			}
		})
	}
	z.within("what the user does", hands.Wait)
	for _, c := range z.all() {
		waitingTestEnd(c, "remote hangup")
	}
	z.within("what the user began", z.later.Wait)
	stop()
	z.check()
}

func newRandomCalls(t *testing.T, seed uint64) *randomCalls {
	s := screenTestInstall(t)
	z := &randomCalls{seed: seed, quits: seed%5 == 1,
		answered: map[string]bool{}, declined: map[string]bool{}, taken: map[string]bool{}, hungUp: map[string]string{}}
	z.waitingTest = newWaitingTest(t)
	s.voipTestSeams = z.seams // both use the same devices
	z.client, z.self = &meowcaller.Client{}, groupTestManager().self
	z.seams.video = seed%2 == 0

	pAsk, pJoin, pChat, pRing, pUnheard, pAlone, pLeave := askLinkFn, joinLinkFn, joinVoiceChatFn, groupRingMax, unheardEnd, groupAloneAfter, leaveMax
	pReach, pAdd, pAgain := reachableFn, addPersonFn, ringPersonFn
	t.Cleanup(func() {
		askLinkFn, joinLinkFn, joinVoiceChatFn, groupRingMax, unheardEnd, groupAloneAfter, leaveMax = pAsk, pJoin, pChat, pRing, pUnheard, pAlone, pLeave
		reachableFn, addPersonFn, ringPersonFn = pReach, pAdd, pAgain
	})
	if seed%3 == 0 {
		groupRingMax = 4 * time.Millisecond
	}
	unheardEnd, groupAloneAfter, leaveMax = 2*time.Millisecond, 2*time.Millisecond, time.Millisecond
	reachableFn = func(_ context.Context, _ *whatsmeow.Client, members []string) ([]string, error) { return members, nil }
	addPersonFn = func(context.Context, *meowcaller.Call, string) error { return nil }
	ringPersonFn = addPersonFn
	askLinkFn = func(context.Context, *whatsmeow.Client, func(string) (waBinary.Node, error)) (*waBinary.Node, error) {
		return linkTestAck("link_query", waBinary.Attrs{"token": linkTestToken, "media": "video"}, true), nil
	}
	joinLinkFn = func(context.Context, *meowcaller.Client, string, bool) (*meowcaller.Call, error) {
		return z.call("L", meowcaller.CallPhaseWaitingRoom), nil
	}
	joinVoiceChatFn = func(_ context.Context, _ *meowcaller.Client, id string) (*meowcaller.Call, error) {
		c := missedTestCall(id)
		z.add(c, meowcaller.CallPhaseConnecting)
		return c, nil
	}
	z.watchControls()
	return z
}

// watchControls notes what the library is asked to do to a call.
func (z *randomCalls) watchControls() {
	note := func(in map[string]bool, do func(*meowcaller.Call) error, c *meowcaller.Call) error {
		z.mu.Lock()
		in[c.ID()] = true
		z.mu.Unlock()
		if !waitsForAnswer(c) {
			return errors.New("does not ring")
		}
		return do(c)
	}
	answer, reject, hangup := answerFn, rejectFn, hangupFn
	answerFn = func(c *meowcaller.Call) error { return note(z.answered, answer, c) }
	rejectFn = func(c *meowcaller.Call) error { return note(z.declined, reject, c) }
	hangupFn = func(c *meowcaller.Call) error {
		z.mu.Lock()
		if waitsForAnswer(c) && c.ID()[0] == 'R' {
			// The user may have meant the call before.
			if by := randomCallsStack(); !strings.Contains(by, " < Hangup < user ") {
				z.hungUp[c.ID()] = by
			}
		}
		z.mu.Unlock()
		err := hangup(c)
		if z.seed%4 == 0 {
			time.Sleep(2 * time.Millisecond) // the library ends a call before it says so to WhatsApp
		}
		return err
	}
}

func randomCallsStack() string {
	var pcs [6]uintptr
	frames, out := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs[:])]), ""
	for more := true; more; {
		var f runtime.Frame
		f, more = frames.Next()
		out += " < " + f.Function[strings.LastIndex(f.Function, ".")+1:]
	}
	return out
}

// call is a new call of the library, which can end from now on.
func (z *randomCalls) call(kind string, phase meowcaller.CallPhase) *meowcaller.Call {
	c := missedTestCall(z.id(kind))
	z.add(c, phase)
	return c
}

func (z *randomCalls) id(kind string) string {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.ids++
	return kind + strconv.Itoa(z.ids)
}

func (z *randomCalls) add(c *meowcaller.Call, phase meowcaller.CallPhase) {
	*missedTestField[meowcaller.CallPhase](c, "phase") = phase
	z.mu.Lock()
	z.calls = append(z.calls, c)
	z.mu.Unlock()
}

func (z *randomCalls) all() []*meowcaller.Call {
	z.mu.Lock()
	defer z.mu.Unlock()
	return slices.Clone(z.calls)
}

// film has the open camera, or the screen, give pictures until stop.
func (z *randomCalls) film() (stop func()) {
	over, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-over:
				return
			case <-time.After(50 * time.Microsecond):
			}
			z.seams.mu.Lock()
			if n := len(z.seams.cameras); n > 0 {
				select {
				case z.seams.cameras[n-1].frames <- []byte("x"):
				default:
				}
			}
			z.seams.mu.Unlock()
		}
	}()
	return func() { close(over); <-done }
}

func (z *randomCalls) within(what string, wait func()) {
	done := make(chan struct{})
	go func() { defer close(done); wait() }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		buf := make([]byte, 1<<20)
		panic(fmt.Sprintf("seed %d: %s never ends\n%s", z.seed, what, buf[:runtime.Stack(buf, true)]))
	}
}

func (z *randomCalls) step(r *rand.Rand, hand int) {
	ctx := z.t.Context()
	var c *meowcaller.Call
	if all := z.all(); len(all) > 0 {
		c = all[r.IntN(len(all))]
	}
	switch op := r.IntN(24); {
	case op < 3 && hand == 0: // offers come one after the other
		z.onIncoming(z.call("R", meowcaller.CallPhaseRinging))
	case op == 3:
		_ = z.start(ctx, "peer@s.whatsapp.net", z.seed%2 == 0, func() (*meowcaller.Call, error) {
			return z.call("P", meowcaller.CallPhaseCalling), nil
		})
	case op == 4:
		_ = z.JoinLink(ctx, linkTestToken, true)
	case op == 5:
		z.joinVoiceChat(ctx)
	case op < 12:
		z.user(r, op)
	case op < 14:
		on, screen := r.IntN(2) == 0, op == 12
		z.later.Go(func() {
			if screen {
				_ = z.SetScreen("", on, false)
			} else {
				_ = z.SetCamera("", on)
			}
		})
	case c != nil:
		z.others(r, op, c)
	}
}

// user is what the user does to the calls that they see. Meanwhile others can
// take their places.
func (z *randomCalls) user(r *rand.Rand, op int) {
	i := z.Info()
	switch {
	case i.ID == "":
	case op == 6:
		_ = z.Answer(i.ID)
	case op == 7:
		_ = z.Reject(i.ID)
	case op < 10 && i.Second != nil:
		_ = z.Answer(i.Second.ID)
	case op == 10 && i.Second != nil:
		_ = z.Reject(i.Second.ID)
	case op == 10 && (i.State != "ringing" || i.Direction != "incoming"):
		_ = z.Hangup(i.ID)
	case op == 11:
		_ = z.SetMuted(i.ID, r.IntN(2) == 0)
	}
}

// others is what everybody else does in call c, or the library.
func (z *randomCalls) others(r *rand.Rand, op int, c *meowcaller.Call) {
	switch op {
	case 14, 15, 16:
		waitingTestEnd(c, []string{"remote hangup", "timeout", ""}[r.IntN(3)])
	case 17, 18:
		if s := c.State(); s == meowcaller.CallPhaseCalling || s == meowcaller.CallPhaseWaitingRoom {
			waitingTestPhase(c, meowcaller.CallPhaseConnecting)
		}
		z.connects(c)
	case 19:
		word := []string{"connected", "left", "outgoing"}
		z.group(c, groupTestState(uint32(r.IntN(1000)), groupTestAna, word[r.IntN(3)], groupTestBen, word[r.IntN(3)], groupTestMe, "connected"))
	case 20:
		_ = z.AddPeople(z.t.Context(), "", []string{groupTestCem})
	case 21, 22:
		st := []int{int(signaling.VideoStateUpgradeCancel), int(signaling.VideoStateUpgradeReject), int(signaling.VideoStateUpgradeAccept), int(signaling.VideoStateEnabled)}[r.IntN(4)]
		waitingTestVideo(c, meowcaller.VideoState{Raw: st, Active: st == int(signaling.VideoStateEnabled)})
	case 23:
		if c.ID()[0] == 'R' && r.IntN(2) == 0 {
			z.phoneTakes(c)
		}
	}
}

func (z *randomCalls) joinVoiceChat(ctx context.Context) {
	id := z.id("V")
	z.onCallEvent(voiceChatOffer(id, false))
	_ = z.JoinVoiceChat(ctx, groupTestJID, id)
}

// connects has the media of c flow, if it was answered.
func (z *randomCalls) connects(c *meowcaller.Call) {
	if c.State() != meowcaller.CallPhaseConnecting {
		return
	}
	waitingTestPhase(c, meowcaller.CallPhaseActive)
	mu := missedTestField[sync.Mutex](c, "mu")
	mu.Lock()
	ready := *missedTestField[func()](c, "onReady")
	mu.Unlock()
	if ready != nil {
		ready()
	}
}

func (z *randomCalls) group(c *meowcaller.Call, st meowcaller.GroupCallState) {
	mu := missedTestField[sync.Mutex](c, "mu")
	mu.Lock()
	tell := *missedTestField[func(meowcaller.GroupCallState)](c, "onGroupState")
	mu.Unlock()
	if tell != nil && c.State() != meowcaller.CallPhaseEnded {
		tell(st)
	}
}

// phoneTakes: the news comes, and the end of the call, in any order.
func (z *randomCalls) phoneTakes(c *meowcaller.Call) {
	z.Manager.mu.Lock()
	known := z.recordLocked(c.ID()) != nil
	z.Manager.mu.Unlock()
	if !known { // yet, or any more
		return
	}
	z.mu.Lock()
	z.taken[c.ID()] = true
	z.mu.Unlock()
	z.onCallEvent(&events.CallAccept{BasicCallMeta: types.BasicCallMeta{CallID: c.ID(), From: types.NewJID("100000000000009", types.HiddenUserServer)}})
	waitingTestEnd(c, "remote hangup")
}

// check looks at what is left when everybody is done and every call is over.
func (z *randomCalls) check() {
	t, m := z.t, z.Manager
	voipTestWait(t, fmt.Sprintf("seed %d: no call to be left", z.seed), func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.call == nil && len(m.waiting) == 0 && m.taking == nil && !m.muteSending && !m.notifying
	})
	for _, busy := range []*sync.Mutex{&m.micMu, &m.speakerMu, &m.wireMu} {
		busy.Lock()
		busy.Unlock() //nolint:staticcheck // barrier
	}
	voipTestWait(t, fmt.Sprintf("seed %d: every device to be closed", z.seed), func() bool {
		z.seams.mu.Lock()
		films := z.seams.camerasNow
		z.seams.mu.Unlock()
		return len(z.seams.open(true))+len(z.seams.open(false))+films == 0
	})
	voipTestWait(t, fmt.Sprintf("seed %d: the history to be complete", z.seed), func() bool {
		for _, c := range z.all() {
			starts, ends := z.entries(c.ID())
			if starts > 0 && len(ends) == 0 {
				return false
			}
			if z.taken[c.ID()] && len(ends) == 1 && strings.HasPrefix(ends[0], "missed") {
				return false // to be corrected
			}
		}
		return true
	})
	for id, by := range z.hungUp {
		if !z.answered[id] { // nor about to be
			t.Errorf("seed %d: %s only rang and was hung up%s", z.seed, id, by)
		}
	}
	for _, c := range z.all() {
		z.checkCall(c.ID())
	}
}

// entries is what the history has of a call: how often it begins, and its ends.
func (z *randomCalls) entries(id string) (starts int, ends []string) {
	for _, h := range z.history() {
		if strings.HasPrefix(h, "start "+id+" ") {
			starts++
		} else if end, ok := strings.CutPrefix(h, "end "+id+" "); ok {
			ends = append(ends, end)
		}
	}
	return starts, ends
}

// checkCall: the call begins and ends once, and it was missed only if nobody
// took or declined it; then the user hears of it once.
func (z *randomCalls) checkCall(id string) {
	starts, ends := z.entries(id)
	told := 0
	for _, i := range z.states.missed() {
		if i.ID == id {
			told++
		}
	}
	for _, i := range z.missedIDs() {
		if i == id {
			told++
		}
	}
	z.mu.Lock()
	defer z.mu.Unlock()
	fail := func(what string) {
		z.t.Errorf("seed %d: %s %s: begins %d times, ends %q, told as missed %d times; answered %v, declined %v, taken by the phone %v",
			z.seed, id, what, starts, ends, told, z.answered[id], z.declined[id], z.taken[id])
	}
	if len(ends) == 2 && z.taken[id] && strings.HasPrefix(ends[0], "missed") && ends[1] == "ended "+EndAcceptedElsewhere {
		ends = ends[:1] // it was corrected
	}
	if starts > 1 || starts != len(ends) {
		fail("does not begin and end once")
		return
	}
	missed := starts == 1 && strings.HasPrefix(ends[0], "missed")
	switch {
	case missed && (z.answered[id] || z.declined[id] || id[0] != 'R'):
		fail("was not missed")
	case told > 1, !missed && told > 0:
		fail("is told wrongly")
	case missed && told == 0 && !z.quits && ends[0] != "missed "+endLeft: // the user took another one instead
		fail("is not told")
	}
}
