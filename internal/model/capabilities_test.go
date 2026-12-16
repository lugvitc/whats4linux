package model

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSendOptionsIsZero(t *testing.T) {
	if !(SendOptions{}).IsZero() {
		t.Fatal("zero options")
	}
	if (SendOptions{QuotedID: "q"}).IsZero() {
		t.Fatal("quoted options are not zero")
	}
}

func TestNewPollValidate(t *testing.T) {
	opts := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = string(rune('a' + i))
		}
		return out
	}
	bad := map[string]NewPoll{
		"empty question":      {Question: "", Options: opts(2), SelectableCount: 1},
		"blank question":      {Question: "  \t", Options: opts(2), SelectableCount: 1},
		"no options":          {Question: "q", SelectableCount: 1},
		"1 option":            {Question: "q", Options: opts(1), SelectableCount: 1},
		"13 options":          {Question: "q", Options: opts(13), SelectableCount: 1},
		"duplicate":           {Question: "q", Options: []string{"x", "y", "x"}, SelectableCount: 1},
		"empty option":        {Question: "q", Options: []string{"x", ""}, SelectableCount: 1},
		"blank option":        {Question: "q", Options: []string{"x", "  "}, SelectableCount: 1},
		"256-rune question":   {Question: strings.Repeat("é", 256), Options: opts(2), SelectableCount: 1},
		"101-rune option":     {Question: "q", Options: []string{"x", strings.Repeat("ß", 101)}, SelectableCount: 1},
		"negative selectable": {Question: "q", Options: opts(2), SelectableCount: -1},
		"selectable > opts":   {Question: "q", Options: opts(3), SelectableCount: 4},
		"invalid utf8":        {Question: "q\xff", Options: opts(2), SelectableCount: 1},
		"invalid utf8 option": {Question: "q", Options: []string{"a", "\xfe"}, SelectableCount: 1},
		"past end time":       {Question: "q", Options: opts(2), SelectableCount: 1, EndTime: time.Now().Add(-time.Minute)},
	}
	for name, p := range bad {
		if err := p.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: Validate = %v, want ErrInvalid", name, err)
		}
	}
	good := map[string]NewPoll{
		"2 options single":   {Question: "q", Options: opts(2), SelectableCount: 1},
		"12 options any":     {Question: "q", Options: opts(12), SelectableCount: 0},
		"up to n":            {Question: "q", Options: opts(5), SelectableCount: 3},
		"n equals options":   {Question: "q", Options: opts(5), SelectableCount: 5},
		"255-rune multibyte": {Question: strings.Repeat("😀", 255), Options: opts(2), SelectableCount: 1},
		"100-rune multibyte": {Question: "q", Options: []string{strings.Repeat("न", 100), "b"}, SelectableCount: 1},
		"case differs":       {Question: "q", Options: []string{"Yes", "yes"}, SelectableCount: 1},
		"future end time":    {Question: "q", Options: opts(2), SelectableCount: 1, HideVoterNames: true, EndTime: time.Now().Add(time.Hour)},
	}
	for name, p := range good {
		if err := p.Validate(); err != nil {
			t.Errorf("%s: Validate = %v", name, err)
		}
	}
}

func TestContactDisplayName(t *testing.T) {
	cases := []struct {
		c    Contact
		want string
	}{
		{Contact{JID: "1@s.whatsapp.net", Phone: "+1", FullName: "Ann", PushName: "ann"}, "Ann"},
		{Contact{JID: "1@s.whatsapp.net", Phone: "+1", PushName: "ann"}, "ann"},
		{Contact{JID: "1@s.whatsapp.net", Phone: "+1"}, "+1"},
		{Contact{JID: "1234@s.whatsapp.net"}, "1234"},
		{Contact{JID: "98765@lid"}, "98765"},
		{Contact{JID: "5:3@s.whatsapp.net"}, "5:3"},
		{Contact{JID: "plain"}, "plain"},
		{Contact{}, ""},
	}
	for _, c := range cases {
		if got := c.c.DisplayName(); got != c.want {
			t.Errorf("%+v: got %q want %q", c.c, got, c.want)
		}
	}
}

func TestCallConstants(t *testing.T) {
	got := []string{CallStateIdle, CallStateCalling, CallStateRinging, CallStateConnecting,
		CallStateActive, CallStateEnded, CallStateWaitingRoom, CallIncoming, CallOutgoing, StatusBroadcastJID}
	want := []string{"idle", "calling", "ringing", "connecting", "active", "ended", "waiting_room",
		"incoming", "outgoing", "status@broadcast"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("constant %d = %q want %q", i, got[i], want[i])
		}
	}
}

func TestCheckDisappearingTimer(t *testing.T) {
	for _, d := range []time.Duration{0, 24 * time.Hour, 7 * 24 * time.Hour, 90 * 24 * time.Hour} {
		if err := CheckDisappearingTimer(d); err != nil {
			t.Errorf("%v: %v", d, err)
		}
	}
	for _, d := range []time.Duration{-time.Second, time.Second, 23 * time.Hour, 30 * 24 * time.Hour, 1<<63 - 1} {
		if err := CheckDisappearingTimer(d); !errors.Is(err, ErrInvalid) {
			t.Errorf("%v: %v", d, err)
		}
	}
	g, c := GroupInfo{DisappearingTimer: time.Hour}, ContactInfo{DisappearingTimer: time.Hour}
	if g.DisappearingTimer != c.DisappearingTimer {
		t.Fatal("fields")
	}
}

type reconnectStub struct{ err error }

func (r reconnectStub) Reconnect(context.Context) error { return r.err }

func TestReconnectorContract(t *testing.T) {
	var r Reconnector = reconnectStub{}
	if err := r.Reconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
}
