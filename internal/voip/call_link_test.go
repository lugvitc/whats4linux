package voip

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unsafe"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
)

const linkTestToken = "AbCdEfGhIjKlMnOpQr_-12"

// linkTestSeams stands in for WhatsApp and for the library's call links.
type linkTestSeams struct {
	*groupTestSeams
	asked    []waBinary.Node
	answer   func(what string) (*waBinary.Node, error)
	phase    meowcaller.CallPhase // of the calls that are joined
	joinErr  error
	onJoin   func(context.Context) // before the answer
	joins    []bool                // with video?
	joined   []*meowcaller.Call
	admitted []string
	admitErr error
	onAdmit  func() // before the answer
}

// linkTestInstall answers every request: the link is Ana's, and one is let in
// at once.
func linkTestInstall(t *testing.T) *linkTestSeams {
	t.Helper()
	s := &linkTestSeams{groupTestSeams: groupTestInstall(t), phase: meowcaller.CallPhaseConnecting}
	pAsk, pJoin, pAdmit, pTimeout := askLinkFn, joinLinkFn, admitFn, linkTimeout
	t.Cleanup(func() {
		askLinkFn, joinLinkFn, admitFn, linkTimeout = pAsk, pJoin, pAdmit, pTimeout
	})
	askLinkFn = func(ctx context.Context, _ *whatsmeow.Client, build func(string) (waBinary.Node, error)) (*waBinary.Node, error) {
		node, err := build("REQ1")
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.asked = append(s.asked, node)
		answer := s.answer
		s.mu.Unlock()
		what := node.GetChildren()[0].Tag
		if answer != nil {
			return answer(what)
		}
		return linkTestAck(what, waBinary.Attrs{"token": linkTestToken, "media": "audio"}, false), nil
	}
	joinLinkFn = func(ctx context.Context, _ *meowcaller.Client, token string, video bool) (*meowcaller.Call, error) {
		s.mu.Lock()
		s.joins = append(s.joins, video)
		s.video = video
		hook, err, call := s.onJoin, s.joinErr, &meowcaller.Call{}
		linkTestField[string](call, "id").set("LINK1")
		linkTestField[meowcaller.CallPhase](call, "phase").set(s.phase)
		s.mu.Unlock()
		if token != linkTestToken {
			t.Errorf("joined %q", token)
		}
		if hook != nil {
			hook(ctx)
		}
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.joined = append(s.joined, call)
		s.mu.Unlock()
		return call, nil
	}
	admitFn = func(_ context.Context, _ *meowcaller.Call, person string, admit bool) error {
		s.mu.Lock()
		s.admitted = append(s.admitted, fmt.Sprint(person, " ", admit))
		hook, err := s.onAdmit, s.admitErr
		s.mu.Unlock()
		if hook != nil {
			hook()
		}
		return err
	}
	return s
}

func linkTestAck(what string, attrs waBinary.Attrs, approval bool) *waBinary.Node {
	if what == "link_query" {
		attrs["link_creator"] = types.NewJID("100000000000001", types.HiddenUserServer)
		attrs["link_creator_pn"] = types.NewJID("15550100", types.DefaultUserServer)
	}
	room := waBinary.Node{Tag: "waiting_room", Attrs: waBinary.Attrs{"enabled": map[bool]string{true: "1", false: "0"}[approval]}}
	return &waBinary.Node{Tag: "ack", Attrs: waBinary.Attrs{"class": "call", "type": what},
		Content: []waBinary.Node{{Tag: what, Attrs: attrs, Content: []waBinary.Node{room}}}}
}

func linkTestRefusal(code string) func(string) (*waBinary.Node, error) {
	return func(what string) (*waBinary.Node, error) {
		return &waBinary.Node{Tag: "ack", Attrs: waBinary.Attrs{"class": "call", "type": what, "error": code}}, nil
	}
}

// linkTestField is an unexported field of the library's call.
type linkTestFieldOf[T any] struct{ p *T }

func linkTestField[T any](call *meowcaller.Call, name string) linkTestFieldOf[T] {
	f := reflect.ValueOf(call).Elem().FieldByName(name)
	return linkTestFieldOf[T]{(*T)(unsafe.Pointer(f.UnsafeAddr()))}
}

func (f linkTestFieldOf[T]) set(v T) { *f.p = v }

// linkTestPhase moves call to a phase as the library does.
func linkTestPhase(call *meowcaller.Call, phase meowcaller.CallPhase) {
	mu := linkTestField[sync.Mutex](call, "mu").p
	mu.Lock()
	linkTestField[meowcaller.CallPhase](call, "phase").set(phase)
	fn := *linkTestField[func(meowcaller.CallPhase)](call, "onState").p
	mu.Unlock()
	if fn != nil {
		fn(phase)
	}
}

// linkTestOver ends call as the library does.
func linkTestOver(call *meowcaller.Call, reason string) {
	linkTestPhase(call, meowcaller.CallPhaseEnded)
	mu := linkTestField[sync.Mutex](call, "mu").p
	mu.Lock()
	fn := *linkTestField[func(string)](call, "onEnd").p
	mu.Unlock()
	if fn != nil {
		fn(reason)
	}
}

// linkTestAsk changes the waiting room of call as the library does.
func linkTestAsk(call *meowcaller.Call, st meowcaller.WaitingRoomState) {
	mu := linkTestField[sync.Mutex](call, "mu").p
	mu.Lock()
	fn := *linkTestField[func(meowcaller.WaitingRoomState)](call, "onWaitingRoomState").p
	mu.Unlock()
	if fn != nil {
		fn(st)
	}
}

func linkTestManager(t *testing.T) (*Manager, *linkTestHistory, func() []Info) {
	t.Helper()
	m, h := groupTestManager(), &linkTestHistory{}
	m.SetHistory(h)
	var mu sync.Mutex
	var infos []Info
	m.SetOnChange(func(i Info) { mu.Lock(); infos = append(infos, i); mu.Unlock() })
	return m, h, func() []Info { mu.Lock(); defer mu.Unlock(); return slices.Clone(infos) }
}

// linkTestHistory also keeps why calls ended.
type linkTestHistory struct {
	groupHistoryStub
	reasons []string
}

func (h *linkTestHistory) CallEnded(id, state, reason string, connected, ended int64) {
	h.groupHistoryStub.CallEnded(id, state, reason, connected, ended)
	h.mu.Lock()
	h.reasons = append(h.reasons, reason)
	h.mu.Unlock()
}

func (h *linkTestHistory) ends() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.reasons)
}

func linkTestRoom(who ...string) meowcaller.WaitingRoomState {
	st := meowcaller.WaitingRoomState{Enabled: true, IsAdmin: true}
	for _, id := range who {
		j, err := types.ParseJID(id)
		if err != nil {
			panic(err)
		}
		st.Users = append(st.Users, meowcaller.WaitingRoomUser{JID: j, State: "waiting_room_joined"})
	}
	return st
}

func linkTestWaiting(m *Manager) []string {
	var out []string
	if l := m.Info().Link; l != nil {
		for _, p := range l.Waiting {
			out = append(out, p.JID)
		}
	}
	return out
}

func TestCreateLink(t *testing.T) {
	s := linkTestInstall(t)
	m, _, _ := linkTestManager(t)
	for _, video := range []bool{false, true} {
		if token, err := m.CreateLink(t.Context(), video); err != nil || token != linkTestToken {
			t.Fatalf("%q, %v", token, err)
		}
	}
	for i, media := range []string{"audio", "video"} {
		if ask := s.asked[i].GetChildren()[0]; s.asked[i].Attrs["id"] != "REQ1" || ask.Tag != "link_create" || ask.Attrs["media"] != media {
			t.Fatalf("asked %v", s.asked[i])
		}
	}
	s.answer = func(what string) (*waBinary.Node, error) { return linkTestAck(what, waBinary.Attrs{}, false), nil }
	if token, err := m.CreateLink(t.Context(), false); token != "" || !errors.Is(err, ErrLinkRefused) {
		t.Fatalf("an answer without a token: %q, %v", token, err)
	}
}

func TestLink(t *testing.T) {
	s := linkTestInstall(t)
	m, h, infos := linkTestManager(t)
	got, err := m.Link(t.Context(), linkTestToken, false)
	if want := (Link{Creator: groupTestAna, Phone: "15550100@s.whatsapp.net"}); err != nil || got != want {
		t.Fatalf("%+v, %v", got, err)
	}
	if ask := s.asked[0].GetChildren()[0]; ask.Tag != "link_query" || ask.Attrs["token"] != linkTestToken || ask.Attrs["media"] != "audio" {
		t.Fatalf("asked %v", s.asked[0])
	}
	// Looking is not joining.
	if len(s.joins) != 0 || len(infos()) != 0 || len(h.started()) != 0 || groupTestCurrent(m) != nil {
		t.Fatal("something began")
	}
	for name, c := range map[string]struct {
		node waBinary.Node
		want Link
	}{
		"nothing but the element": {waBinary.Node{}, Link{Video: true}},
		"it is a voice link": {waBinary.Node{Attrs: waBinary.Attrs{"media": "audio"},
			Content: []waBinary.Node{{Tag: "waiting_room", Attrs: waBinary.Attrs{"enabled": "1"}}}}, Link{Approval: true}},
		"ours": {waBinary.Node{Attrs: waBinary.Attrs{"media": "video", "link_creator": types.NewJID("100000000000009", types.HiddenUserServer),
			"link_creator_pn": types.NewJID("15550199", types.DefaultUserServer)}}, Link{Video: true}},
		"somebody without a number": {waBinary.Node{Attrs: waBinary.Attrs{"link_creator": types.NewADJID("100000000000002", types.LIDDomain, 7)}},
			Link{Video: true, Creator: groupTestBen}},
	} {
		s.answer = func(what string) (*waBinary.Node, error) {
			c.node.Tag = what
			return &waBinary.Node{Tag: "ack", Content: []waBinary.Node{c.node}}, nil
		}
		if got, err := m.Link(t.Context(), linkTestToken, true); err != nil || got != c.want {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}

func TestLinkRefusals(t *testing.T) {
	for code, want := range map[string]error{"404": ErrLinkUnknown, "428": ErrLinkFull, "434": ErrLinkFull, "400": ErrLinkRefused, "427": ErrLinkRefused, "x": ErrLinkRefused} {
		s := linkTestInstall(t)
		m, h, infos := linkTestManager(t)
		s.answer = linkTestRefusal(code)
		_, create := m.CreateLink(t.Context(), false)
		_, look := m.Link(t.Context(), linkTestToken, false)
		for what, err := range map[string]error{"create": create, "look": look, "join": m.JoinLink(t.Context(), linkTestToken, false)} {
			if !errors.Is(err, want) || !strings.Contains(err.Error(), code) {
				t.Errorf("%s, code %s: %v", what, code, err)
			}
		}
		if len(s.joins) != 0 || len(infos()) != 0 || len(h.started()) != 0 || groupTestCurrent(m) != nil {
			t.Errorf("code %s left something behind", code)
		}
	}
	for _, code := range []string{"0", "207"} { // no refusals
		s := linkTestInstall(t)
		m, _, _ := linkTestManager(t)
		s.answer = func(what string) (*waBinary.Node, error) {
			return &waBinary.Node{Tag: "ack", Attrs: waBinary.Attrs{"error": code}, Content: []waBinary.Node{{Tag: what}}}, nil
		}
		if _, err := m.Link(t.Context(), linkTestToken, false); err != nil {
			t.Errorf("code %s: %v", code, err)
		}
	}
	s := linkTestInstall(t)
	m, _, _ := linkTestManager(t)
	s.answer = func(what string) (*waBinary.Node, error) { return &waBinary.Node{Tag: "ack"}, nil }
	if _, err := m.Link(t.Context(), linkTestToken, false); !errors.Is(err, ErrLinkRefused) {
		t.Errorf("empty answer: %v", err)
	}
	s.answer = func(string) (*waBinary.Node, error) { return nil, whatsmeow.ErrNotConnected }
	if _, err := m.Link(t.Context(), linkTestToken, false); !errors.Is(err, whatsmeow.ErrNotConnected) {
		t.Errorf("offline: %v", err)
	}
	if _, err := m.Link(t.Context(), "", false); err == nil {
		t.Error("asked without a token")
	}
	var none *Manager
	if _, err := none.Link(t.Context(), linkTestToken, false); err == nil {
		t.Error("asked without a manager")
	}
	if none.JoinLink(t.Context(), linkTestToken, false) == nil || none.Admit(t.Context(), "", groupTestAna, true) == nil {
		t.Error("joined without a manager")
	}
}

// The answer to a request comes on whatsmeow's channel, or does not.
func TestAwaitAnswer(t *testing.T) {
	ch := make(chan *waBinary.Node, 1)
	ack := &waBinary.Node{Tag: "ack"}
	ch <- ack
	if got, err := awaitAnswer(t.Context(), ch); got != ack || err != nil {
		t.Fatalf("%v, %v", got, err)
	}
	for _, lost := range []*waBinary.Node{nil, {Tag: "xmlstreamend"}, {Tag: "stream:error"}} {
		ch <- lost
		if got, err := awaitAnswer(t.Context(), ch); got != nil || !errors.Is(err, whatsmeow.ErrNotConnected) {
			t.Fatalf("%v, %v", got, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := awaitAnswer(ctx, ch); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestAskLinkWithoutAConnection(t *testing.T) {
	wa := whatsmeow.NewClient(&store.Device{}, nil)
	node := func(id string) (waBinary.Node, error) {
		return waBinary.Node{Tag: "call", Attrs: waBinary.Attrs{"id": id}}, nil
	}
	if _, err := askLink(t.Context(), wa, node); !errors.Is(err, whatsmeow.ErrNotConnected) {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	if _, err := askLink(t.Context(), wa, func(string) (waBinary.Node, error) { return waBinary.Node{}, boom }); !errors.Is(err, boom) {
		t.Fatal(err)
	}
}

func TestLinkTimeout(t *testing.T) {
	linkTestInstall(t)
	m, _, _ := linkTestManager(t)
	synctest.Test(t, func(t *testing.T) {
		askLinkFn = func(ctx context.Context, _ *whatsmeow.Client, _ func(string) (waBinary.Node, error)) (*waBinary.Node, error) {
			return awaitAnswer(ctx, make(chan *waBinary.Node))
		}
		began := time.Now()
		if _, err := m.Link(t.Context(), linkTestToken, false); !errors.Is(err, context.DeadlineExceeded) || time.Since(began) != linkTimeout {
			t.Fatalf("%v after %v", err, time.Since(began))
		}
	})
}

// A joined call is a group call that belongs to no chat.
func TestJoinLink(t *testing.T) {
	s := linkTestInstall(t)
	m, h, infos := linkTestManager(t)
	if err := m.JoinLink(t.Context(), linkTestToken, false); err != nil {
		t.Fatal(err)
	}
	call := groupTestCurrent(m)
	voipTestEnd(t, m, call)
	i := m.Info()
	if i.Group == nil || i.Group.JID != "" || i.Group.VoiceChat || i.ChatJID != "" || i.Peer != "LINK1@call" || i.Direction != "outgoing" || i.State != "connecting" || i.Video {
		t.Fatalf("%+v, group %+v", i, i.Group)
	}
	if i.Link == nil || i.Link.Creator != groupTestAna || i.Link.Phone != "15550100@s.whatsapp.net" || len(i.Link.Waiting) != 0 {
		t.Fatalf("link %+v", i.Link)
	}
	if all := infos(); len(all) == 0 || all[0].Group == nil || all[0].Link == nil {
		t.Fatalf("not a link call from the start: %+v", all)
	}
	if got := h.started(); len(got) != 1 || got[0] != (groupHistoryCall{"LINK1", "LINK1@call", "", "outgoing"}) {
		t.Fatalf("history %+v", got)
	}
	voipTestWait(t, "microphone and speaker", func() bool { mics, spk := s.opened(); return len(mics) == 1 && len(spk) == 1 })
	m.onGroupState(call, groupTestState(1, groupTestAna, "connected", groupTestMe, "connected"))
	if got := groupTestStates(m.Info().Group); !slices.Equal(got, []string{groupTestAna + "=joined"}) {
		t.Fatalf("people %v", got)
	}
	// Once more, and any other call: one at a time.
	if err := m.JoinLink(t.Context(), linkTestToken, false); !errors.Is(err, ErrInCall) || len(s.joins) != 1 {
		t.Fatalf("%v, joined %d times", err, len(s.joins))
	}
	if m.PlaceGroup(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}, false, true) == nil {
		t.Fatal("placed a second call")
	}
	linkTestOver(call, "hangup")
	if i := m.Info(); i.State != "idle" || i.Link != nil || i.Group != nil {
		t.Fatalf("%+v is left", i)
	}
	if got := h.ends(); !slices.Equal(got, []string{"hangup"}) {
		t.Fatalf("ended %v", got)
	}
	// The same call again: WhatsApp gives it the same ID.
	if err := m.JoinLink(t.Context(), linkTestToken, false); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, groupTestCurrent(m))
	if m.Info().Link == nil || m.PlaceGroup(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}, false, true) == nil {
		t.Fatal("not in the call again")
	}
}

// Somebody who follows a link is not seen by everybody unless they say so.
func TestJoinVideoLinkKeepsTheCameraOff(t *testing.T) {
	s := linkTestInstall(t)
	m, _, _ := linkTestManager(t)
	s.answer = func(what string) (*waBinary.Node, error) {
		return linkTestAck(what, waBinary.Attrs{"media": "video"}, false), nil
	}
	if err := m.JoinLink(t.Context(), linkTestToken, false); err != nil { // the URL says voice, WhatsApp video
		t.Fatal(err)
	}
	call := groupTestCurrent(m)
	voipTestEnd(t, m, call)
	if !m.Info().Video || !slices.Equal(s.joins, []bool{true}) {
		t.Fatalf("%+v, joined %v", m.Info(), s.joins)
	}
	m.mediaFlows(call)
	voipTestWait(t, "microphone", func() bool { mics, _ := s.opened(); return len(mics) == 1 })
	time.Sleep(20 * time.Millisecond)
	if n, _ := s.opens(); n != 0 || m.Info().CameraOn {
		t.Fatal("the camera opened by itself")
	}
	on := setCamera(m, true)
	voipTestWait(t, "the camera", func() bool { n, _ := s.opens(); return n == 1 })
	s.camera(t, 0).push("frame")
	wantResult(t, "camera on", on, nil)
	wantCamera(t, m, true, false)
}

func TestJoinLinkNeedsNoSpeaker(t *testing.T) {
	s := linkTestInstall(t)
	m, _, _ := linkTestManager(t)
	openSpeakerFn = func(string) (meowcaller.AudioSink, error) { return nil, errors.New("no speaker") }
	if err := m.JoinLink(t.Context(), linkTestToken, false); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, groupTestCurrent(m))
	voipTestWait(t, "microphone", func() bool { mics, _ := s.opened(); return len(mics) == 1 })
	time.Sleep(20 * time.Millisecond)
	if s.hangups() != 0 || m.Info().EndReason != "" {
		t.Fatal("left the call")
	}
}

func TestJoinLinkFails(t *testing.T) {
	boom := errors.New("the answer makes no sense")
	for name, c := range map[string]struct{ err, want error }{
		"refused": {boom, ErrLinkRefused},
		"offline": {whatsmeow.ErrNotConnected, whatsmeow.ErrNotConnected},
		"over":    {fmt.Errorf("replay: %w", meowcaller.ErrCallLinkJoinEnded), ErrLinkOver},
		"unknown": {&meowcaller.CallLinkRefusedError{Request: "link_join", Code: "404"}, ErrLinkUnknown},
		"full":    {fmt.Errorf("join: %w", &meowcaller.CallLinkRefusedError{Request: "link_join", Code: "428"}), ErrLinkFull},
		"version": {&meowcaller.CallLinkRefusedError{Request: "link_join", Code: "427"}, ErrLinkRefused},
	} {
		t.Run(name, func(t *testing.T) {
			s := linkTestInstall(t)
			m, h, infos := linkTestManager(t)
			s.joinErr = c.err
			if err := m.JoinLink(t.Context(), linkTestToken, false); !errors.Is(err, c.want) || !errors.Is(err, c.err) {
				t.Error(err)
			}
			if groupTestCurrent(m) != nil || len(infos()) != 0 || len(h.started()) != 0 || s.hangups() != 0 {
				t.Error("something is left")
			}
			s.joinErr = nil
			if err := m.JoinLink(t.Context(), linkTestToken, false); err != nil {
				t.Errorf("once more: %v", err)
			}
			voipTestEnd(t, m, groupTestCurrent(m))
		})
	}
}

func TestJoinLinkWithoutAnAnswer(t *testing.T) {
	s := linkTestInstall(t)
	m, _, _ := linkTestManager(t)
	linkTimeout = 5 * time.Millisecond
	s.onJoin = func(ctx context.Context) { <-ctx.Done() }
	s.joinErr = context.DeadlineExceeded
	if err := m.JoinLink(t.Context(), linkTestToken, false); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrLinkRefused) {
		t.Fatal(err)
	}
}

// Called off while WhatsApp takes its time: we must not stay in the call.
func TestJoinLinkCalledOff(t *testing.T) {
	for name, joinErr := range map[string]error{"joined all the same": nil, "refused": errors.New("boom")} {
		s := linkTestInstall(t)
		m, h, infos := linkTestManager(t)
		ctx, cancel := context.WithCancel(t.Context())
		s.joinErr = joinErr
		s.onJoin = func(ctx context.Context) {
			cancel()
			if ctx.Err() != nil {
				t.Error("the answer is not awaited")
			}
		}
		err := m.JoinLink(ctx, linkTestToken, false)
		if joinErr == nil && (!errors.Is(err, context.Canceled) || s.hangups() != 1) {
			t.Errorf("%s: %v, hung up %d times", name, err, s.hangups())
		}
		if err == nil || groupTestCurrent(m) != nil || len(infos()) != 0 || len(h.started()) != 0 {
			t.Errorf("%s: something is left", name)
		}
	}
	// Before it even begins.
	s := linkTestInstall(t)
	m, _, _ := linkTestManager(t)
	ctx, cancel := context.WithCancel(t.Context())
	s.answer = func(what string) (*waBinary.Node, error) {
		cancel()
		return linkTestAck(what, waBinary.Attrs{}, false), nil
	}
	if err := m.JoinLink(ctx, linkTestToken, false); !errors.Is(err, context.Canceled) || len(s.joins) != 0 {
		t.Fatalf("%v, joined %d times", err, len(s.joins))
	}
}

// Somebody calls us while WhatsApp takes its time.
func TestJoinLinkWhileAnotherCallBegins(t *testing.T) {
	s := linkTestInstall(t)
	m, _, _ := linkTestManager(t)
	s.onJoin = func(context.Context) { s.ring(t, m, groupTestBen, "connected") }
	if err := m.JoinLink(t.Context(), linkTestToken, false); !errors.Is(err, ErrInCall) || s.hangups() != 1 || s.hungUp[0] != s.joined[0] {
		t.Fatalf("%v, hung up %d", err, s.hangups())
	}
	if i := m.Info(); i.Link != nil || i.Direction != "incoming" || m.joining != nil {
		t.Fatalf("%+v", i)
	}
}

// The call is over before we even follow it.
func TestJoinLinkOfACallThatEnds(t *testing.T) {
	s := linkTestInstall(t)
	m, h, _ := linkTestManager(t)
	s.phase = meowcaller.CallPhaseEnded
	prev := unheardEnd
	defer func() { unheardEnd = prev }()
	unheardEnd = 5 * time.Millisecond
	if err := m.JoinLink(t.Context(), linkTestToken, false); err != nil {
		t.Fatal(err)
	}
	voipTestWait(t, "the end", func() bool { return len(h.ends()) > 0 })
	time.Sleep(20 * time.Millisecond)
	if mics, spk := s.opened(); len(mics)+len(spk) != 0 {
		t.Fatalf("opened %v %v", mics, spk)
	}
	if len(h.started()) != 1 || len(h.ends()) != 1 || m.Info().State != "idle" || groupTestCurrent(m) != nil {
		t.Fatalf("history %v %v, %+v", h.started(), h.ends(), m.Info())
	}
}

func TestJoinLinkTwiceAtOnce(t *testing.T) {
	s := linkTestInstall(t)
	m, _, _ := linkTestManager(t)
	errs := make(chan error, 8)
	for range cap(errs) {
		go func() { errs <- m.JoinLink(context.Background(), linkTestToken, false) }()
	}
	ok := 0
	for range cap(errs) {
		if err := <-errs; err == nil {
			ok++
		} else if !errors.Is(err, ErrInCall) {
			t.Error(err)
		}
	}
	voipTestEnd(t, m, groupTestCurrent(m))
	if ok != 1 || len(s.joins) != 1 || s.hangups() != 0 {
		t.Fatalf("%d calls, joined %d, hung up %d", ok, len(s.joins), s.hangups())
	}
}

// linkTestWait joins a call whose people have to let us in.
func linkTestWait(t *testing.T, s *linkTestSeams, m *Manager) *meowcaller.Call {
	t.Helper()
	s.phase = meowcaller.CallPhaseWaitingRoom
	s.answer = func(what string) (*waBinary.Node, error) { return linkTestAck(what, waBinary.Attrs{}, true), nil }
	if err := m.JoinLink(t.Context(), linkTestToken, false); err != nil {
		t.Fatal(err)
	}
	call := groupTestCurrent(m)
	voipTestEnd(t, m, call)
	if i := m.Info(); i.State != "waiting_room" || i.Group == nil || i.Link == nil {
		t.Fatalf("%+v", i)
	}
	return call
}

// Nothing of ours is open before somebody lets us in.
func TestWaitToBeLetIn(t *testing.T) {
	s := linkTestInstall(t)
	m, h, _ := linkTestManager(t)
	call := linkTestWait(t, s, m)
	if err := m.SetInput("mic-2"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetMuted("", true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if mics, spk := s.opened(); len(mics)+len(spk) != 0 {
		t.Fatalf("opened %v %v", mics, spk)
	}
	linkTestPhase(call, meowcaller.CallPhaseConnecting)
	voipTestWait(t, "microphone and speaker", func() bool { mics, spk := s.opened(); return len(mics) == 1 && len(spk) == 1 })
	if mics, _ := s.opened(); mics[0] != "mic-2" || !m.Info().Muted {
		t.Fatalf("microphone %v, muted %v", mics, m.Info().Muted)
	}
	linkTestPhase(call, meowcaller.CallPhaseActive)
	linkTestPhase(call, meowcaller.CallPhaseConnecting) // the relay changes
	time.Sleep(20 * time.Millisecond)
	if mics, _ := s.opened(); len(mics) != 1 {
		t.Fatalf("the microphone opened %d times", len(mics))
	}
	linkTestOver(call, "terminated")
	if i := m.Info(); i.State != "idle" || i.EndReason != "" {
		t.Fatalf("%+v", i)
	}
	if got := h.ends(); !slices.Equal(got, []string{"terminated"}) {
		t.Fatalf("%v", got)
	}
}

func TestWaitToBeLetInIsOver(t *testing.T) {
	for reason, want := range map[string]string{"terminated": EndNotLetIn, "": EndNotLetIn, "waiting_room_heartbeat_failed": EndNoReply, "hangup": "", "server:434": EndRefused} {
		t.Run("ends by "+reason, func(t *testing.T) {
			s := linkTestInstall(t)
			m, h, infos := linkTestManager(t)
			linkTestOver(linkTestWait(t, s, m), reason)
			said := ""
			for _, i := range infos() {
				if i.EndReason != "" {
					said = i.EndReason
				}
			}
			if said != want {
				t.Errorf("the user is told %q, want %q", said, want)
			}
			if mics, spk := s.opened(); len(mics)+len(spk) != 0 || m.Info().State != "idle" || len(h.ends()) != 1 {
				t.Error("something is left")
			}
		})
	}
}

// The user gives up waiting.
func TestHangUpWhileWaiting(t *testing.T) {
	s := linkTestInstall(t)
	m, _, _ := linkTestManager(t)
	call := linkTestWait(t, s, m)
	hangupFn = func(c *meowcaller.Call) error { linkTestOver(c, "hangup"); return nil }
	if err := m.Hangup(""); err != nil {
		t.Fatal(err)
	}
	if i := m.Info(); i.State != "idle" || i.Link != nil || m.link != nil {
		t.Fatalf("%+v", i)
	}
	// Let in after all, too late.
	linkTestPhase(call, meowcaller.CallPhaseConnecting)
	m.onWaitingRoom(call, linkTestRoom(groupTestBen))
	time.Sleep(20 * time.Millisecond)
	if mics, _ := s.opened(); len(mics) != 0 {
		t.Fatal("the microphone opened")
	}
}

func TestGuestInACall(t *testing.T) {
	linkTestInstall(t)
	m, _, _ := linkTestManager(t)
	if err := m.JoinLink(t.Context(), linkTestToken, false); err != nil {
		t.Fatal(err)
	}
	call := groupTestCurrent(m)
	voipTestEnd(t, m, call)
	st := groupTestState(1, groupTestMe, "connected", groupTestBen, "connected")
	st.Participants[1].Guest, st.Participants[1].Name = true, "Ben"
	m.onGroupState(call, st)
	if got := m.Info().Group.People; len(got) != 1 || got[0] != (Person{JID: groupTestBen, State: PersonJoined, Guest: true, Name: "Ben"}) {
		t.Fatalf("%+v", got)
	}
}

// Nobody is called by a link: the others come when they like, so we wait for
// them as long as in a voice chat.
func TestAloneInALinkCall(t *testing.T) {
	s := linkTestInstall(t)
	synctest.Test(t, func(t *testing.T) {
		groupAloneAfter = time.Minute
		m, _, _ := linkTestManager(t)
		if err := m.JoinLink(t.Context(), linkTestToken, false); err != nil {
			t.Fatal(err)
		}
		call := groupTestCurrent(m)
		time.Sleep(2 * groupAloneAfter) // WhatsApp has not even said who is in it
		m.onGroupState(call, groupTestState(1, groupTestMe, "connected"))
		time.Sleep(voiceChatAloneAfter - 2*groupAloneAfter - time.Second)
		synctest.Wait()
		if s.hangups() != 0 {
			t.Fatal("left too early")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if s.hangups() != 1 {
			t.Fatal("stays for ever")
		}
		m.endCall(call)
		synctest.Wait()
	})
}

func TestPeopleAskToBeLetIn(t *testing.T) {
	s := linkTestInstall(t)
	m, _, infos := linkTestManager(t)
	if err := m.JoinLink(t.Context(), linkTestToken, false); err != nil {
		t.Fatal(err)
	}
	call := groupTestCurrent(m)
	voipTestEnd(t, m, call)
	st := linkTestRoom(groupTestBen, groupTestCem, groupTestMe)
	st.Users[0].PN = types.NewJID("15550102", types.DefaultUserServer)
	st.Users[1].Guest, st.Users[1].Name = true, "Cem"
	st.Users = append(st.Users, meowcaller.WaitingRoomUser{State: "waiting_room_joined"}, // nobody
		meowcaller.WaitingRoomUser{JID: types.NewADJID("100000000000002", types.LIDDomain, 3), State: "waiting_room_joined"}, // Ben's other device
		meowcaller.WaitingRoomUser{JID: types.NewJID("77", types.HiddenUserServer), State: "waiting_room_something"})
	linkTestAsk(call, st)
	want := []Person{{JID: groupTestBen, Phone: "15550102@s.whatsapp.net"}, {JID: groupTestCem, Guest: true, Name: "Cem"}}
	voipTestWait(t, "the app is told who waits", func() bool {
		all := infos()
		last := all[len(all)-1].Link
		return last != nil && slices.Equal(last.Waiting, want)
	})
	if err := m.Admit(t.Context(), "", groupTestBen, true); err != nil {
		t.Fatal(err)
	}
	if got := linkTestWaiting(m); !slices.Equal(got, []string{groupTestCem}) {
		t.Fatalf("%v", got)
	}
	if err := m.Admit(t.Context(), "", groupTestCem, false); err != nil {
		t.Fatal(err)
	}
	if want := []string{groupTestBen + " true", groupTestCem + " false"}; !slices.Equal(s.admitted, want) {
		t.Fatalf("%v, want %v", s.admitted, want)
	}
	linkTestAsk(call, linkTestRoom())
	if err := m.Admit(t.Context(), "", groupTestBen, true); !errors.Is(err, ErrNotWaiting) {
		t.Fatal(err)
	}
	// Whoever was declined can ask again, and is listed again if WhatsApp says so.
	linkTestAsk(call, linkTestRoom(groupTestCem))
	if got := linkTestWaiting(m); !slices.Equal(got, []string{groupTestCem}) {
		t.Fatalf("%v", got)
	}
	s.admitErr = whatsmeow.ErrNotConnected
	if err := m.Admit(t.Context(), "", groupTestCem, true); !errors.Is(err, whatsmeow.ErrNotConnected) {
		t.Fatal(err)
	}
	if got := linkTestWaiting(m); !slices.Equal(got, []string{groupTestCem}) {
		t.Fatalf("gone although nothing was confirmed: %v", got)
	}
}

// WhatsApp has five seconds to confirm that somebody was let in. Until then they
// wait, and cannot be answered a second time.
func TestAdmissionTakesAWhile(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		left []string
	}{
		"confirmed": {nil, []string{groupTestCem}},
		"unclear":   {ErrAdmitUnclear, []string{groupTestBen, groupTestCem}},
		"refused":   {ErrAdmitRefused, []string{groupTestBen, groupTestCem}},
	} {
		t.Run(name, func(t *testing.T) {
			s := linkTestInstall(t)
			m, _, infos := linkTestManager(t)
			if err := m.JoinLink(t.Context(), linkTestToken, false); err != nil {
				t.Fatal(err)
			}
			call := groupTestCurrent(m)
			voipTestEnd(t, m, call)
			m.onWaitingRoom(call, linkTestRoom(groupTestBen, groupTestCem))
			asked, answer := make(chan struct{}), make(chan struct{})
			s.admitErr = map[string]error{ // what the library says
				"unclear": fmt.Errorf("%w: %w", meowcaller.ErrWaitingRoomControlUnknown, context.DeadlineExceeded),
				"refused": &meowcaller.WaitingRoomControlError{Code: 403},
			}[name]
			s.onAdmit = func() { close(asked); <-answer }
			done := make(chan error)
			go func() { done <- m.Admit(t.Context(), "", groupTestBen, true) }()
			<-asked
			if got := linkTestWaiting(m); !slices.Equal(got, []string{groupTestBen, groupTestCem}) {
				t.Errorf("not confirmed yet: %v", got)
			}
			if err := m.Admit(t.Context(), "", groupTestBen, false); !errors.Is(err, ErrAdmitBusy) {
				t.Errorf("a second answer: %v", err)
			}
			close(answer)
			if err := <-done; !errors.Is(err, c.err) {
				t.Error(err)
			}
			if got := linkTestWaiting(m); !slices.Equal(got, c.left) {
				t.Errorf("%v wait, want %v", got, c.left)
			}
			voipTestWait(t, "the app knows who still waits", func() bool {
				all := infos()
				return len(all[len(all)-1].Link.Waiting) == len(c.left)
			})
			if len(s.admitted) != 1 {
				t.Errorf("sent %v", s.admitted)
			}
			// The user may try again.
			s.admitErr, s.onAdmit = nil, nil
			if err := m.Admit(t.Context(), "", c.left[0], true); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestCallEndsWhileSomebodyIsLetIn(t *testing.T) {
	s := linkTestInstall(t)
	m, _, _ := linkTestManager(t)
	if err := m.JoinLink(t.Context(), linkTestToken, false); err != nil {
		t.Fatal(err)
	}
	call := groupTestCurrent(m)
	m.onWaitingRoom(call, linkTestRoom(groupTestBen))
	s.onAdmit = func() { linkTestOver(call, "ended") }
	if err := m.Admit(t.Context(), "", groupTestBen, true); err != nil {
		t.Fatal(err)
	}
	if i := m.Info(); i.State != "idle" || i.Link != nil {
		t.Fatalf("%+v", i)
	}
}

func TestAdmitWithoutACall(t *testing.T) {
	s := linkTestInstall(t)
	m, _, _ := linkTestManager(t)
	if err := m.Admit(t.Context(), "", groupTestBen, true); !errors.Is(err, ErrNoActiveCall) {
		t.Fatal(err)
	}
	call := linkTestWait(t, s, m)
	m.onWaitingRoom(call, linkTestRoom(groupTestBen)) // others who wait are not our business
	if got := linkTestWaiting(m); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	if err := m.Admit(t.Context(), "", groupTestBen, true); !errors.Is(err, ErrNoActiveCall) || len(s.admitted) != 0 {
		t.Fatal(err)
	}
	m.endCall(call)
	// A call of another kind has nobody who waits.
	call = s.ring(t, m, groupTestAna, "connected")
	m.onWaitingRoom(call, linkTestRoom(groupTestBen))
	if err := m.Admit(t.Context(), "", groupTestBen, true); !errors.Is(err, ErrNoActiveCall) || m.Info().Link != nil {
		t.Fatal(err)
	}
}
