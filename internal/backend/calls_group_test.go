package backend

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/voip"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

const (
	groupCallBen = "15550123456" // only a number
	groupCallLID = "777000777"   // only a LID
)

func groupCallBackend(t *testing.T) *Backend {
	t.Helper()
	b, _ := newTestBackend(t)
	b.contacts = fakeContacts{dm: {FullName: "Ana"}}
	name := "Hiking"
	if err := b.st().UpsertChat(store.ChatPatch{JID: group, Name: &name}); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCallFromGroup(t *testing.T) {
	b := groupCallBackend(t)
	c := b.callFrom(voip.Info{
		ID: "g1", Peer: dm, ChatJID: group, Direction: model.CallIncoming, State: model.CallStateRinging, Video: true,
		Group: &voip.Group{JID: group, People: []voip.Person{
			{JID: "901@lid", Phone: dm, State: voip.PersonJoined, Video: true, VideoWaits: true},
			{JID: "902@lid", Phone: groupCallBen + "@s.whatsapp.net", State: voip.PersonRinging, VideoError: true},
			{JID: groupCallLID + "@lid", State: voip.PersonLeft},
		}},
	})
	if c.Name != "Hiking" || c.ChatJID != group || c.PeerJID != dm || c.Group == nil || c.Group.JID != group || c.Group.Caller != "Ana" {
		t.Fatalf("%+v, group %+v", c, c.Group)
	}
	want := []model.CallPerson{
		{ID: "901@lid", JID: dm, Name: "Ana", State: model.CallPersonJoined, Video: true, VideoWaits: true},
		{ID: "902@lid", JID: groupCallBen + "@s.whatsapp.net", Name: formatPhone(types.NewJID(groupCallBen, types.DefaultUserServer)), State: model.CallPersonRinging, VideoError: true},
		{ID: groupCallLID + "@lid", JID: groupCallLID + "@lid", State: model.CallPersonLeft},
	}
	if !slices.Equal(c.Group.People, want) {
		t.Fatalf("people %+v\nwant   %+v", c.Group.People, want)
	}
}

// Our own call has no caller to name, a group we do not know no name, and a
// call among hand-picked people the name of whoever called.
func TestCallFromGroupNames(t *testing.T) {
	b := groupCallBackend(t)
	out := b.callFrom(voip.Info{Peer: group, ChatJID: group, Direction: model.CallOutgoing, Group: &voip.Group{JID: group}})
	if out.Name != "Hiking" || out.Group.Caller != "" {
		t.Fatalf("%+v %+v", out, out.Group)
	}
	const unknown = "999@g.us"
	if c := b.callFrom(voip.Info{Peer: dm, ChatJID: unknown, Direction: model.CallIncoming, Group: &voip.Group{JID: unknown}}); c.Name != "" || c.ChatJID != unknown {
		t.Fatalf("%+v", c)
	}
	if c := b.callFrom(voip.Info{Peer: dm, ChatJID: dm, Direction: model.CallIncoming, Group: &voip.Group{}}); c.Name != "Ana" || c.Group.JID != "" || c.Group.Caller != "Ana" {
		t.Fatalf("%+v %+v", c, c.Group)
	}
	if c := b.callFrom(voip.Info{Peer: "rubbish@@", ChatJID: group, Direction: model.CallIncoming, Group: &voip.Group{JID: group, People: []voip.Person{{JID: "also@@rubbish"}}}}); c.Group.Caller != "" || c.Group.People[0].Name != "" {
		t.Fatalf("%+v", c.Group)
	}
}

// A group call is a row in the group's chat and in the Calls tab.
func TestGroupCallHistory(t *testing.T) {
	b := groupCallBackend(t)
	h := callHistory{b: b, s: b.st(), log: b.log}
	h.CallStarted("g1", dm, group, model.CallIncoming, model.CallStateRinging, t0.Unix(), false)
	h.CallEnded("g1", "missed", "timeout", 0, t0.Add(time.Minute).Unix())
	m, err := b.st().Message(group, "call-log:g1")
	if err != nil || m.Text != "Missed voice call\nClick to call back" {
		t.Fatalf("%+v, %v", m, err)
	}
	calls, err := b.st().Calls("", 10)
	if err != nil || len(calls) != 1 || calls[0].ChatJID != group || calls[0].PeerJID != dm {
		t.Fatalf("%+v, %v", calls, err)
	}
}

func TestPlaceGroupCallChecks(t *testing.T) {
	ctx := context.Background()
	two := []string{dm, groupCallBen + "@s.whatsapp.net"}
	b, _ := newFakeBackend(t, newFakeWA()) // unpaired
	m6fixOffline(t, "PlaceGroupCall", b.PlaceGroupCall(ctx, group, two, false))
	b.cur().voip = &voip.Manager{}
	m6fixOffline(t, "PlaceGroupCall with a call manager", b.PlaceGroupCall(ctx, group, two, true))
	many := make([]string, model.MaxGroupCall+1)
	for i := range many {
		many[i] = dm
	}
	for name, c := range map[string]struct {
		group   string
		members []string
	}{
		"no group":   {"", two},
		"a person":   {dm, two},
		"nobody":     {group, nil},
		"one person": {group, two[:1]},
		"too many":   {group, many},
		"a group":    {group, []string{dm, group}},
		"rubbish":    {group, []string{dm, "x"}},
	} {
		if err := b.PlaceGroupCall(ctx, c.group, c.members, false); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_ = b.Close()
	if err := b.PlaceGroupCall(ctx, group, two, false); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

// WhatsApp takes a call as the group's own only if everybody in it has a place in
// the call. In a larger group, or one whose size is unknown, it is a call among
// those who were chosen.
func TestPlaceGroupCallTiesOnlySmallGroups(t *testing.T) {
	type placed struct {
		group       string
		members     []string
		video, tied bool
	}
	var got []placed
	old := placeGroupCall
	placeGroupCall = func(_ *voip.Manager, _ context.Context, g string, members []string, video, tied bool) error {
		got = append(got, placed{g, members, video, tied})
		return nil
	}
	t.Cleanup(func() { placeGroupCall = old })
	two := []string{"1001@s.whatsapp.net", "1002@s.whatsapp.net"}
	of := func(n int) func(context.Context, types.JID) (*types.GroupInfo, error) {
		return func(ctx context.Context, j types.JID) (*types.GroupInfo, error) {
			info, err := threeGroup()(ctx, j)
			for i := len(info.Participants); err == nil && i < n; i++ {
				info.Participants = append(info.Participants, types.GroupParticipant{JID: types.NewJID(fmt.Sprint(2000+i), types.DefaultUserServer)})
			}
			return info, err
		}
	}
	for name, c := range map[string]struct {
		info func(context.Context, types.JID) (*types.GroupInfo, error)
		tied bool
	}{
		"three":           {of(3), true},
		"all have room":   {of(model.MaxGroupCall + 1), true},
		"one too many":    {of(model.MaxGroupCall + 2), false},
		"unknown number":  {func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, errors.New("boom") }, false},
		"we were removed": {func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, whatsmeow.ErrNotInGroup }, false},
		"not all are listed": {func(ctx context.Context, j types.JID) (*types.GroupInfo, error) {
			info, err := threeGroup()(ctx, j)
			info.ParticipantCount = model.MaxGroupCall + 2
			return info, err
		}, false},
	} {
		got = nil
		b, g, _ := newGroupFake(t)
		g.groupInfo = c.info
		b.cur().voip = &voip.Manager{}
		if err := b.PlaceGroupCall(t.Context(), rosterGroup, two, true); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(got) != 1 || got[0].group != rosterGroup || !slices.Equal(got[0].members, two) || !got[0].video || got[0].tied != c.tied {
			t.Errorf("%s: placed %+v", name, got)
		}
	}
}

func TestGroupCallErrors(t *testing.T) {
	boom := errors.New("boom")
	for in, want := range map[error]error{
		nil: nil, boom: boom,
		voip.ErrTooFewPeople:     model.ErrTooFewReachable,
		voip.ErrTooManyPeople:    model.ErrInvalid,
		context.DeadlineExceeded: model.ErrOffline,
	} {
		if got := groupCallError(in); !errors.Is(got, want) {
			t.Errorf("%v: %v, want %v", in, got, want)
		}
	}
	if err := cameraError(voip.ErrGroupVoice); !errors.Is(err, model.ErrUnsupported) {
		t.Fatal(err)
	}
}

func TestCallPersonVideo(t *testing.T) {
	b, _ := newTestBackend(t)
	if f, seq := b.CallPersonVideo("901@lid"); seq != 0 || f.Data != nil {
		t.Fatal("a picture without a call manager")
	}
	b.cur().voip = &voip.Manager{}
	if f, seq := b.CallPersonVideo("901@lid"); seq != 0 || f.Data != nil {
		t.Fatal("a picture without a call")
	}
}

// A group call that cannot be answered here is announced. The row in the chat
// is the phone's to write: it knows how the call went.
func TestCallNotice(t *testing.T) {
	b := groupCallBackend(t)
	b.now = func() time.Time { return t0.Add(20 * time.Second) }
	next := func() *model.CallNotice {
		t.Helper()
		for {
			select {
			case ev := <-b.Events():
				if ev.Type == model.EventCallNotice {
					return ev.CallNotice
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no event")
			}
		}
	}
	b.emitCallNotice(voip.Notice{CallID: "n", GroupJID: group, Caller: dm, Video: true, At: t0})
	if n := next(); *n != (model.CallNotice{CallID: "n", ChatJID: group, Name: "Hiking", Group: true, Caller: "Ana", Video: true, At: t0}) {
		t.Fatalf("%+v", n)
	}
	b.emitCallNotice(voip.Notice{CallID: "n", Caller: dm, At: t0, Over: true})
	if n := next(); *n != (model.CallNotice{CallID: "n", ChatJID: dm, Name: "Ana", Caller: "Ana", At: t0, Over: true}) {
		t.Fatalf("%+v", n)
	}
	if ms, err := b.st().Message(group, "call-log:n"); err == nil {
		t.Fatalf("a row: %+v", ms)
	}
}

// Calls that rang while we were offline are announced again on connecting.
func TestOldCallNotice(t *testing.T) {
	b := groupCallBackend(t)
	b.now = func() time.Time { return t0.Add(2 * callNoticeMaxAge) }
	drain(b)
	b.emitCallNotice(voip.Notice{CallID: "old", GroupJID: group, Caller: dm, At: t0})
	if evs := ofType(drain(b), model.EventCallNotice); len(evs) != 0 {
		t.Fatalf("%+v", evs)
	}
}

// What whatsmeow reports gets all the way to the UI.
func TestCallNoticeFromWhatsApp(t *testing.T) {
	t.Parallel() // it waits whether the call rings here after all
	b := groupCallBackend(t)
	c, ok := b.client().(waAdapter)
	if !ok {
		t.Fatalf("%T", b.client())
	}
	g, _ := types.ParseJID(group)
	from, _ := types.ParseJID(dm)
	c.Client.DangerousInternals().DispatchEvent(&events.CallOfferNotice{Type: "group", Media: "audio",
		BasicCallMeta: types.BasicCallMeta{CallID: "w", From: from, CallCreator: from, GroupJID: g, Timestamp: time.Now()}})
	for deadline := time.After(20 * time.Second); ; {
		select {
		case ev := <-b.Events():
			if ev.Type != model.EventCallNotice {
				continue
			}
			if n := ev.CallNotice; n.CallID != "w" || n.Name != "Hiking" || n.Caller != "Ana" {
				t.Fatalf("%+v", n)
			}
			return
		case <-deadline:
			t.Fatal("no notice")
		}
	}
}

// Quitting and logging out leave the call; they do not simply hang up, which
// would end a group call's ringing on the phone.
func TestAccountThatGoesAwayLeavesItsCall(t *testing.T) {
	prev := leaveCall
	t.Cleanup(func() { leaveCall = prev })
	var left []*voip.Manager
	leaveCall = func(m *voip.Manager) error { left = append(left, m); return nil }
	b, _ := newTestBackend(t)
	m := &voip.Manager{}
	b.cur().voip = m
	if err := b.resetSession(); err != nil {
		t.Log(err)
	}
	if !slices.Equal(left, []*voip.Manager{m}) {
		t.Fatalf("logout: left %v", left)
	}
	next := &voip.Manager{}
	b.cur().voip = next
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(left, []*voip.Manager{m, next}) {
		t.Fatalf("quit: left %v", left)
	}
}
