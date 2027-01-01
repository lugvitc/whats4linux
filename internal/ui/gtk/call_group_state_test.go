package gtkui

import (
	"errors"
	"slices"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func groupTestPeople() []model.CallPerson {
	return []model.CallPerson{
		{ID: "1", JID: "1@s.whatsapp.net", Name: "zoe", State: model.CallPersonJoined},
		{ID: "2", JID: "2@s.whatsapp.net", Name: "Ana", State: model.CallPersonLeft},
		{ID: "3", JID: "3@s.whatsapp.net", Name: "Ben", State: model.CallPersonRinging},
		{ID: "4", JID: "4@s.whatsapp.net", Name: "Eve", State: model.CallPersonJoined},
		{ID: "5", JID: "49301234567@s.whatsapp.net", State: model.CallPersonRinging},
	}
}

func TestCallGroupStatus(t *testing.T) {
	g := func(jid, caller string, people ...model.CallPerson) *model.CallGroup {
		return &model.CallGroup{JID: jid, Caller: caller, People: people}
	}
	in, out := model.CallIncoming, model.CallOutgoing
	for want, c := range map[string]model.Call{
		"Group call from Ana":       {State: model.CallStateRinging, Direction: in, Group: g("g@g.us", "Ana")},
		"Group video call from Ana": {State: model.CallStateRinging, Direction: in, Video: true, Group: g("g@g.us", "Ana")},
		"Incoming group call":       {State: model.CallStateRinging, Direction: in, Group: g("g@g.us", "")},
		"Incoming group video call": {State: model.CallStateRinging, Direction: in, Video: true, Group: g("", "Ana")}, // the title names Ana
		"Ringing":                   {State: model.CallStateRinging, Direction: out, Group: g("g@g.us", "")},
		"Waiting for others":        {State: model.CallStateActive, Group: g("g@g.us", "", model.CallPerson{State: model.CallPersonLeft})},
		"3 in the call":             {State: model.CallStateActive, Group: g("g@g.us", "", groupTestPeople()...)},
		"Ended":                     {State: model.CallStateEnded, Group: g("g@g.us", "", groupTestPeople()...)},
	} {
		if got := callStatusText(c); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestCallGroupName(t *testing.T) {
	people := groupTestPeople()
	for _, tc := range []struct {
		c          model.Call
		chat, want string
	}{
		{model.Call{Group: &model.CallGroup{JID: "g@g.us"}, PeerJID: "491701234567@s.whatsapp.net", ChatJID: "g@g.us"}, "", "Group call"}, // not the caller's number
		{model.Call{Group: &model.CallGroup{JID: "g@g.us"}, Name: "Hiking"}, "", "Hiking"},
		{model.Call{Group: &model.CallGroup{JID: "g@g.us", People: people}}, "Trips", "Trips"},
		// Hand-picked people: whoever called, and how many more (not those who left).
		{model.Call{Group: &model.CallGroup{People: people}, PeerJID: "1@s.whatsapp.net"}, "Zoe", "Zoe and 3 others"},
		{model.Call{Group: &model.CallGroup{People: people[2:4]}, PeerJID: "3@s.whatsapp.net"}, "Ben", "Ben and 1 other"},
		{model.Call{Group: &model.CallGroup{People: people[:1]}, PeerJID: "1@s.whatsapp.net"}, "Zoe", "Zoe"},
		// WhatsApp names the caller by another ID than the chat list.
		{model.Call{Group: &model.CallGroup{People: []model.CallPerson{{ID: "9@lid", JID: "1@s.whatsapp.net"}, {ID: "8@lid", JID: "3@s.whatsapp.net"}}}, PeerJID: "9:4@lid", ChatJID: "1@s.whatsapp.net"}, "Zoe", "Zoe and 1 other"},
	} {
		if got := callDisplayName(tc.c, tc.chat); got != tc.want {
			t.Errorf("%q, want %q", got, tc.want)
		}
	}
}

func TestCallPeople(t *testing.T) {
	g := &model.CallGroup{People: groupTestPeople()}
	before := slices.Clone(g.People)
	var ids []string
	for _, p := range callPeopleSorted(g) {
		ids = append(ids, p.ID)
	}
	if !slices.Equal(ids, []string{"4", "1", "3", "5", "2"}) || !slices.Equal(g.People, before) {
		t.Fatalf("order %v", ids)
	}
	slices.Reverse(g.People) // the server's order does not matter
	if got := callPeopleSorted(g); got[0].ID != "4" || got[4].ID != "2" {
		t.Fatalf("%+v", got)
	}
	if got, want := callPeopleLine(g), "Eve, zoe · Ringing: Ben, +49301234567"; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
	if got := callPeopleLine(&model.CallGroup{People: before[2:3]}); got != "Ringing: Ben" {
		t.Fatalf("%q", got)
	}
	if got := callPeopleLine(&model.CallGroup{People: before[1:2]}); got != "Nobody else is in the call" {
		t.Fatalf("%q", got)
	}
	if got := callPeopleSorted(nil); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	for want, p := range map[string]model.CallPerson{
		"In the call": {State: model.CallPersonJoined}, "Ringing…": {State: model.CallPersonRinging},
		"Not in the call": {State: model.CallPersonLeft}, "Can't show their video": {State: model.CallPersonJoined, Video: true, VideoError: true},
		"Camera on": {State: model.CallPersonJoined, Video: true},
	} {
		if got := callPersonState(p); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if got := callPersonName(model.CallPerson{JID: "9@lid"}); got != "Unknown" {
		t.Errorf("%q", got)
	}
}

func TestCallTileIDs(t *testing.T) {
	on := func(id string, broken bool) model.CallPerson {
		return model.CallPerson{ID: id, Name: id, State: model.CallPersonJoined, Video: true, VideoError: broken}
	}
	g := func(p ...model.CallPerson) *model.CallGroup { return &model.CallGroup{People: p} }
	off := on("x", false)
	off.Video = false
	waits := func(id string) model.CallPerson {
		p := on(id, false)
		p.VideoWaits = true
		return p
	}
	away := on("y", false)
	away.State = model.CallPersonLeft
	for _, tc := range []struct {
		name string
		prev []string
		g    *model.CallGroup
		want []string
	}{
		{"none", nil, nil, nil},
		{"only cameras", nil, g(on("b", false), off, away, on("a", false)), []string{"a", "b"}},
		{"nobody moves", []string{"c", "b"}, g(on("a", false), on("b", false), on("c", false)), []string{"c", "b", "a"}},
		{"gone", []string{"c", "b"}, g(on("a", false), on("b", false)), []string{"b", "a"}},
		{"four, those that can be shown first", nil, g(on("a", true), on("b", false), on("c", false), on("d", false), on("e", false)), []string{"b", "c", "d", "e"}},
		{"one that breaks makes room", []string{"a", "b", "c", "d"}, g(on("a", true), on("b", false), on("c", false), on("d", false), on("e", false)), []string{"b", "c", "d", "e"}},
		{"no tile without pictures", []string{"b"}, g(waits("a"), on("b", false), waits("c"), on("d", true)), []string{"b", "d"}},
		{"and stays without a need", []string{"a", "b"}, g(on("a", true), on("b", false), on("c", false)), []string{"a", "b", "c"}},
	} {
		if got := callTileIDs(tc.prev, tc.g); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCallPeopleNews(t *testing.T) {
	p := groupTestPeople()
	was, now := &model.CallGroup{People: p}, slices.Clone(p)
	now[0].State = model.CallPersonLeft                                                      // zoe left
	now[2].State = model.CallPersonJoined                                                    // Ben picked up
	now[4].State = model.CallPersonLeft                                                      // never was in it
	now = append(now, model.CallPerson{ID: "6", Name: "Fay", State: model.CallPersonJoined}) // added
	if got := callPeopleNews(was, &model.CallGroup{People: now}); !slices.Equal(got, []string{"Ben joined the call", "Fay joined the call", "zoe left the call"}) {
		t.Fatalf("%q", got)
	}
	if got := callPeopleNews(nil, was); len(got) != 0 {
		t.Fatalf("%q", got)
	}
}

func TestGroupCallPlaceError(t *testing.T) {
	for want, err := range map[string]error{
		"Fewer than 2 of them can be called right now": errors.Join(errors.New("x"), model.ErrTooFewReachable),
		"You're offline":          model.ErrOffline,
		"Calls aren't available":  model.ErrUnsupported,
		"Couldn't start the call": errors.New("x"),
	} {
		if got := callPlaceError(err); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestCallNoticeText(t *testing.T) {
	for _, tc := range []struct {
		n           model.CallNotice
		title, body string
	}{
		{model.CallNotice{Name: "Hiking", Group: true, Caller: "Ana"}, "Incoming group call", "Hiking · Ana · Answer on your phone"},
		{model.CallNotice{Name: "Ana", Caller: "Ana", Video: true}, "Incoming group video call", "Ana · Answer on your phone"},
		{model.CallNotice{Group: true}, "Incoming group call", "Answer on your phone"},
	} {
		if title, body := callNoticeText(tc.n, false); title != tc.title || body != tc.body {
			t.Errorf("%q %q, want %q %q", title, body, tc.title, tc.body)
		}
	}
}

// Without the group in the chat list the call says how it is called, and is not
// named after whoever called.
func TestGroupCallIsNotNamedAfterTheCaller(t *testing.T) {
	names := map[string]string{"1@s.whatsapp.net": "Ana"}
	find := func(jid string) string { return names[jid] }
	c := model.Call{Name: "Hiking", ChatJID: "g@g.us", PeerJID: "1@s.whatsapp.net", Group: &model.CallGroup{JID: "g@g.us"}}
	if got := callDisplayName(c, callNameOf(c, find)); got != "Hiking" {
		t.Errorf("%q", got)
	}
	c.Group = &model.CallGroup{}
	if got := callNameOf(c, find); got != "Ana" {
		t.Errorf("hand-picked: %q", got)
	}
	c.Group, c.ChatJID = nil, ""
	if got := callNameOf(c, find); got != "Ana" {
		t.Errorf("between two: %q", got)
	}
	if got := callNameOf(model.Call{}, find); got != "" {
		t.Errorf("%q", got)
	}
}

func TestVoiceChatTexts(t *testing.T) {
	g := &model.CallGroup{JID: "g@g.us", VoiceChat: true}
	in := model.Call{State: model.CallStateRinging, Direction: model.CallIncoming, Group: g}
	if got := callStatusText(in); got != "Voice chat invitation" {
		t.Errorf("%q", got)
	}
	if got := callDisplayName(in, ""); got != "Voice chat" {
		t.Errorf("%q", got)
	}
	for state, want := range map[string]string{
		model.CallStateCalling: "Starting the voice chat", model.CallStateRinging: "Starting the voice chat", model.CallStateConnecting: "Connecting",
		model.CallStateActive: "Waiting for others", model.CallStateEnded: "Ended",
	} {
		if got := callStatusText(model.Call{State: state, Direction: model.CallOutgoing, Group: g}); got != want {
			t.Errorf("%s: %q, want %q", state, got, want)
		}
	}
	open := &model.CallGroup{JID: "g@g.us", VoiceChat: true, Open: true}
	for state, want := range map[string]string{
		model.CallStateCalling: "Waiting for others", model.CallStateRinging: "Waiting for others", model.CallStateConnecting: "Connecting", model.CallStateEnded: "Ended",
	} {
		if got := callStatusText(model.Call{State: state, Direction: model.CallOutgoing, Group: open}); got != want {
			t.Errorf("open, %s: %q, want %q", state, got, want)
		}
	}
	if title, body := callNoticeText(model.CallNotice{Name: "Hiking", Caller: "Ana", Group: true, VoiceChat: true}, false); title != "Voice chat started" || body != "Hiking · Ana · Join on your phone" {
		t.Errorf("%q %q", title, body)
	}
	if _, body := callNoticeText(model.CallNotice{Name: "Hiking", Caller: "Ana", Group: true, VoiceChat: true}, true); body != "Hiking · Ana" {
		t.Errorf("to join here: %q", body)
	}
	if got := callEndReason("something new"); got != "" {
		t.Errorf("%q", got)
	}
	if n := (callNotice{}); n.answer() != "Answer" {
		t.Errorf("%q", n.answer())
	}
}
