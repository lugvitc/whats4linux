package backend

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

const (
	testCallToken = "AbCdEfGhIjKlMnOpQr_-12"
	testVoiceLink = "https://call.whatsapp.com/voice/" + testCallToken
	testVideoLink = "https://call.whatsapp.com/video/" + testCallToken
)

// callLinkSeams stands in for the call manager.
type callLinkSeams struct {
	token string
	link  voip.Link
	err   error
	calls []string
}

func (s *callLinkSeams) note(what string, video bool) {
	if video {
		what += " video"
	}
	s.calls = append(s.calls, what)
}

func newCallLinkBackend(t *testing.T) (*Backend, *callLinkSeams) {
	t.Helper()
	s := &callLinkSeams{token: testCallToken}
	create, look, join, admit := createCallLink, lookAtCallLink, joinCallLink, admitToCall
	t.Cleanup(func() { createCallLink, lookAtCallLink, joinCallLink, admitToCall = create, look, join, admit })
	createCallLink = func(_ *voip.Manager, _ context.Context, video bool) (string, error) {
		s.note("create", video)
		return s.token, s.err
	}
	lookAtCallLink = func(_ *voip.Manager, _ context.Context, token string, video bool) (voip.Link, error) {
		s.note("look at "+token, video)
		return s.link, s.err
	}
	joinCallLink = func(_ *voip.Manager, _ context.Context, token string, video bool) error {
		s.note("join "+token, video)
		return s.err
	}
	admitToCall = func(_ *voip.Manager, _ context.Context, _, person string, admit bool) error {
		s.note(map[bool]string{true: "admit ", false: "decline "}[admit]+person, false)
		return s.err
	}
	b, _, _ := newGroupFake(t)
	b.cur().voip = &voip.Manager{}
	return b, s
}

func TestCallLinks(t *testing.T) {
	b, s := newCallLinkBackend(t)
	for video, want := range map[bool]string{false: testVoiceLink, true: testVideoLink} {
		if url, err := b.CreateCallLink(t.Context(), video); err != nil || url != want {
			t.Fatalf("%q, %v", url, err)
		}
	}
	s.calls = nil
	s.link = voip.Link{Video: true, Approval: true, Creator: "111@lid", Phone: "999@s.whatsapp.net"}
	info, err := b.CallLinkInfo(t.Context(), testVideoLink)
	if want := (model.CallLinkInfo{URL: testVideoLink, Video: true, Creator: "Nine Nine", Approval: true}); err != nil || info != want {
		t.Fatalf("%+v, %v", info, err)
	}
	s.link = voip.Link{} // ours, or somebody WhatsApp does not name
	if info, err = b.CallLinkInfo(t.Context(), testVoiceLink); err != nil || info != (model.CallLinkInfo{URL: testVoiceLink}) {
		t.Fatalf("%+v, %v", info, err)
	}
	if err := errors.Join(b.JoinCallLink(t.Context(), testVoiceLink), b.JoinCallLink(t.Context(), testVideoLink),
		b.AdmitToCall(t.Context(), "", "901@lid", true), b.AdmitToCall(t.Context(), "", "902@lid", false)); err != nil {
		t.Fatal(err)
	}
	want := []string{"look at " + testCallToken + " video", "look at " + testCallToken,
		"join " + testCallToken, "join " + testCallToken + " video", "admit 901@lid", "decline 902@lid"}
	if !slices.Equal(s.calls, want) {
		t.Fatalf("%q", s.calls)
	}
}

// Whatever is no call link stays here.
func TestBadCallLinks(t *testing.T) {
	b, s := newCallLinkBackend(t)
	for _, url := range []string{"", "http://call.whatsapp.com/voice/" + testCallToken, "https://call.whatsapp.com.evil.example/voice/" + testCallToken,
		testVoiceLink + "?x=1", testVoiceLink + strings.Repeat("a", 1<<16)} {
		if _, err := b.CallLinkInfo(t.Context(), url); !errors.Is(err, model.ErrCallLinkInvalid) {
			t.Errorf("look: %v", err)
		}
		if err := b.JoinCallLink(t.Context(), url); !errors.Is(err, model.ErrCallLinkInvalid) {
			t.Errorf("join: %v", err)
		}
	}
	if len(s.calls) != 0 {
		t.Fatalf("asked WhatsApp: %q", s.calls)
	}
	// What we could not follow ourselves is not handed out either.
	for _, token := range []string{"", "short", testCallToken + "x", "../../" + testCallToken[:16]} {
		s.token = token
		if url, err := b.CreateCallLink(t.Context(), false); url != "" || !errors.Is(err, model.ErrCallLinkRefused) {
			t.Errorf("token %q: %q, %v", token, url, err)
		}
	}
}

func TestCallLinkErrors(t *testing.T) {
	b, s := newCallLinkBackend(t)
	boom := errors.New("boom")
	for in, want := range map[error]error{
		boom:                 boom,
		voip.ErrLinkUnknown:  model.ErrCallLinkInvalid,
		voip.ErrLinkFull:     model.ErrCallFull,
		voip.ErrLinkRefused:  model.ErrCallLinkRefused,
		voip.ErrInCall:       model.ErrNotAllowed,
		voip.ErrNoActiveCall: model.ErrNotAllowed,
		voip.ErrNotWaiting:   model.ErrNotFound,
		voip.ErrLinkOver:     model.ErrCallLinkOver,
		voip.ErrAdmitBusy:    model.ErrNotAllowed,
		voip.ErrAdmitRefused: model.ErrCallLinkRefused,
		// Whatever the reason, it is not clear that nothing was done.
		fmt.Errorf("%w: %w", voip.ErrAdmitUnclear, whatsmeow.ErrNotConnected): model.ErrCallUnclear,
		whatsmeow.ErrNotConnected: model.ErrOffline,
		context.DeadlineExceeded:  model.ErrOffline,
		context.Canceled:          context.Canceled,
	} {
		s.err = in
		_, create := b.CreateCallLink(t.Context(), false)
		_, look := b.CallLinkInfo(t.Context(), testVoiceLink)
		for what, err := range map[string]error{"create": create, "look": look,
			"join": b.JoinCallLink(t.Context(), testVoiceLink), "admit": b.AdmitToCall(t.Context(), "", "901@lid", true)} {
			if !errors.Is(err, want) || !errors.Is(err, in) {
				t.Errorf("%s, %v: %v, want %v", what, in, err, want)
			}
		}
	}
}

func TestCallLinksWithoutAConnection(t *testing.T) {
	ctx := context.Background()
	b, _ := newFakeBackend(t, newFakeWA()) // unpaired
	all := func(what string) {
		t.Helper()
		_, create := b.CreateCallLink(ctx, false)
		_, look := b.CallLinkInfo(ctx, testVoiceLink)
		m6fixOffline(t, "CreateCallLink "+what, create)
		m6fixOffline(t, "CallLinkInfo "+what, look)
		m6fixOffline(t, "JoinCallLink "+what, b.JoinCallLink(ctx, testVoiceLink))
		m6fixOffline(t, "AdmitToCall "+what, b.AdmitToCall(ctx, "", "901@lid", true))
	}
	all("without a call manager")
	b.cur().voip = &voip.Manager{}
	all("with a call manager")
	_ = b.Close()
	if err := b.JoinCallLink(ctx, testVoiceLink); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

// The call of a link has no chat, and the UI never sees the address that
// WhatsApp gives the call itself.
func TestCallFromLink(t *testing.T) {
	b := groupCallBackend(t)
	info := voip.Info{ID: "L1", Peer: "L1@call", Direction: model.CallOutgoing, State: model.CallStateActive,
		Group: &voip.Group{People: []voip.Person{{JID: "901@lid", Phone: dm, State: voip.PersonJoined}}},
		Link: &voip.LinkCall{Creator: "901@lid", Phone: dm, Waiting: []voip.Person{
			{JID: "901@lid", Phone: dm}, {JID: "902@lid", Phone: groupCallBen + "@s.whatsapp.net"}, {JID: groupCallLID + "@lid"}}}}
	c := b.callFrom(info)
	if c.ID != "L1" || c.ChatJID != "" || c.PeerJID != dm || c.Name != "Ana" || c.State != model.CallStateActive ||
		!c.Group.Link || c.Group.JID != "" || c.Group.Caller != "" || len(c.Group.People) != 1 {
		t.Fatalf("%+v, group %+v", c, c.Group)
	}
	want := []model.CallPerson{
		{ID: "901@lid", JID: dm, Name: "Ana"},
		{ID: "902@lid", JID: groupCallBen + "@s.whatsapp.net", Name: formatPhone(types.NewJID(groupCallBen, types.DefaultUserServer))},
		{ID: groupCallLID + "@lid", JID: groupCallLID + "@lid"},
	}
	if !slices.Equal(c.Waiting, want) {
		t.Fatalf("waiting %+v\nwant    %+v", c.Waiting, want)
	}
	info.Link = &voip.LinkCall{}
	if c := b.callFrom(info); c.PeerJID != "" || c.ChatJID != "" || c.Name != "" || len(c.Waiting) != 0 || !c.Group.Link {
		t.Fatalf("%+v", c)
	}
}

// What strangers call themselves is anybody's guess, and not to be trusted.
func TestStrangersInACall(t *testing.T) {
	const lid = "903@lid"
	long := strings.Repeat("å", 100)
	for name, c := range map[string]struct {
		in   voip.Person
		want model.CallPerson
	}{
		"guest":           {voip.Person{Guest: true, Name: "Elin"}, model.CallPerson{Name: "Elin", Guest: true}},
		"no name":         {voip.Person{Guest: true}, model.CallPerson{Guest: true}},
		"empty name":      {voip.Person{Guest: true, Name: "\u2800 \u200b"}, model.CallPerson{Guest: true}},
		"several lines":   {voip.Person{Guest: true, Name: " El\nin\t \x00 B "}, model.CallPerson{Name: "El in B", Guest: true}},
		"turned around":   {voip.Person{Guest: true, Name: "\u202e)tseug( anA\u2066"}, model.CallPerson{Name: ")tseug( anA", Guest: true}},
		"broken":          {voip.Person{Guest: true, Name: "A\xffB"}, model.CallPerson{Name: "A\uFFFDB", Guest: true}},
		"long":            {voip.Person{Guest: true, Name: long}, model.CallPerson{Name: long[:2*39] + "…", Guest: true}},
		"just fits":       {voip.Person{Guest: true, Name: long[:2*40]}, model.CallPerson{Name: long[:2*40], Guest: true}},
		"known as a user": {voip.Person{Name: "Mum"}, model.CallPerson{JID: lid, Name: "~ Mum"}},
		"unnamed user":    {voip.Person{}, model.CallPerson{JID: lid}},
		"a contact":       {voip.Person{JID: "901@lid", Phone: dm, Name: "Mum"}, model.CallPerson{ID: "901@lid", JID: dm, Name: "Ana"}},
		"a guest is no contact": {voip.Person{JID: "901@lid", Phone: dm, Name: "Mum", Guest: true},
			model.CallPerson{ID: "901@lid", Name: "Mum", Guest: true}},
	} {
		t.Run(name, func(t *testing.T) {
			b := groupCallBackend(t)
			if c.in.JID == "" {
				c.in.JID, c.want.ID = lid, lid
			}
			waits := c.in
			c.in.State = voip.PersonJoined
			got := b.callFrom(voip.Info{ID: "L1", Group: &voip.Group{People: []voip.Person{c.in}}, Link: &voip.LinkCall{Waiting: []voip.Person{waits}}})
			if got.Waiting[0] != c.want {
				t.Errorf("waiting %+v, want %+v", got.Waiting[0], c.want)
			}
			c.want.State = model.CallPersonJoined
			if got.Group.People[0] != c.want {
				t.Errorf("in the call %+v, want %+v", got.Group.People[0], c.want)
			}
		})
	}
}

// It is in the call history, and in no chat.
func TestLinkCallHistory(t *testing.T) {
	b := groupCallBackend(t)
	h := callHistory{b: b, s: b.st(), log: b.log}
	drain(b)
	h.CallStarted("L1", "L1@call", "", model.CallOutgoing, model.CallStateWaitingRoom, t0.Unix(), true)
	h.SetCallVideo("L1", false)
	h.CallEnded("L1", model.CallStateEnded, "hangup", t0.Unix(), t0.Add(time.Minute).Unix())
	calls, err := b.st().Calls("", 10)
	if err != nil || len(calls) != 1 || calls[0].ChatJID != "" || calls[0].PeerJID != "L1@call" || calls[0].Direction != model.CallOutgoing {
		t.Fatalf("%+v, %v", calls, err)
	}
	if evs := drain(b); len(ofType(evs, model.EventNewMessage))+len(ofType(evs, model.EventMessageUpdate)) != 0 {
		t.Fatalf("a row in a chat: %+v", evs)
	}
}
