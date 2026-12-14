package backend

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"go.mau.fi/whatsmeow/types"
)

// fakeLIDs is an in-memory LID<->PN map (users only, like whatsmeow's).
type fakeLIDs struct {
	pn  map[string]string // LID user -> PN user
	err error
}

func newFakeLIDs(pairs ...string) *fakeLIDs {
	f := &fakeLIDs{pn: map[string]string{}}
	for i := 0; i+1 < len(pairs); i += 2 {
		f.pn[pairs[i]] = pairs[i+1]
	}
	return f
}

func (f *fakeLIDs) GetPNForLID(_ context.Context, lid types.JID) (types.JID, error) {
	if f.err != nil {
		return types.JID{}, f.err
	}
	if lid.Server != types.HiddenUserServer {
		return types.JID{}, errors.New("not a LID")
	}
	if u, ok := f.pn[lid.User]; ok {
		return types.JID{User: u, Device: lid.Device, Server: types.DefaultUserServer}, nil
	}
	return types.JID{}, nil // whatsmeow: unknown mapping is (empty, nil)
}

func (f *fakeLIDs) GetLIDForPN(_ context.Context, pn types.JID) (types.JID, error) {
	if f.err != nil {
		return types.JID{}, f.err
	}
	if pn.Server != types.DefaultUserServer {
		return types.JID{}, errors.New("not a PN")
	}
	for l, p := range f.pn {
		if p == pn.User {
			return types.JID{User: l, Device: pn.Device, Server: types.HiddenUserServer}, nil
		}
	}
	return types.JID{}, nil
}

func jid(s string) types.JID {
	j, err := types.ParseJID(s)
	if err != nil {
		panic(err)
	}
	return j
}

func TestCanonicalJIDs(t *testing.T) {
	ctx := context.Background()
	lids := newFakeLIDs("111", "999")
	failing := &fakeLIDs{err: errors.New("db down")}
	cases := []struct {
		name string
		m    lidMapper
		in   types.JID
		want string
	}{
		{"LID with known PN", lids, jid("111@lid"), "999@s.whatsapp.net"},
		{"LID device with known PN", lids, jid("111:7@lid"), "999@s.whatsapp.net"},
		{"LID without PN stays LID", lids, jid("222@lid"), "222@lid"},
		{"LID device without PN loses device", lids, jid("222:3@lid"), "222@lid"},
		{"PN device", lids, jid("999:12@s.whatsapp.net"), "999@s.whatsapp.net"},
		{"group untouched", lids, jid("123-456@g.us"), "123-456@g.us"},
		{"newsletter untouched", lids, jid("1@newsletter"), "1@newsletter"},
		{"hosted LID untouched", lids, types.JID{User: "111", Server: types.HostedLIDServer}, "111@hosted.lid"},
		{"lookup error keeps LID", failing, jid("111@lid"), "111@lid"},
		{"nil mapper", nil, jid("111:2@lid"), "111@lid"},
		{"empty", lids, types.EmptyJID, ""},
	}
	for _, c := range cases {
		if got := canonicalJID(ctx, c.m, c.in).String(); got != c.want {
			t.Errorf("%s: canonicalJID(%s) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

func TestCanonicalString(t *testing.T) {
	cases := map[string]string{
		"111@lid":            "999@s.whatsapp.net",
		"222@lid":            "222@lid",
		"5:1@s.whatsapp.net": "5@s.whatsapp.net",
		"":                   "",
		"not a jid@@":        "not a jid@@",
	}
	for in, want := range cases {
		if got := canonJIDString(testCanon, in); got != want {
			t.Errorf("canonJIDString(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsLID(t *testing.T) {
	if !isLID(jid("1@lid")) || isLID(jid("1@s.whatsapp.net")) || isLID(types.EmptyJID) {
		t.Fatal("isLID misclassifies")
	}
}

func TestLIDForPN(t *testing.T) {
	ctx := context.Background()
	lids := newFakeLIDs("111", "999")
	if l, ok := lidForPN(ctx, lids, jid("999:4@s.whatsapp.net")); !ok || l.String() != "111@lid" {
		t.Fatalf("known PN: got %v %v", l, ok)
	}
	if _, ok := lidForPN(ctx, lids, jid("888@s.whatsapp.net")); ok {
		t.Fatal("unknown PN reported a LID")
	}
	if _, ok := lidForPN(ctx, lids, jid("1-2@g.us")); ok {
		t.Fatal("group reported a LID")
	}
	if _, ok := lidForPN(ctx, nil, jid("999@s.whatsapp.net")); ok {
		t.Fatal("nil mapper reported a LID")
	}
	if _, ok := lidForPN(ctx, &fakeLIDs{err: errors.New("x")}, jid("999@s.whatsapp.net")); ok {
		t.Fatal("failing mapper reported a LID")
	}
}

func TestPlanLIDMerges(t *testing.T) {
	ctx := context.Background()
	lids := newFakeLIDs("111", "999", "333", "777")
	chats := []string{"111@lid", "222@lid", "1-2@g.us", "999@s.whatsapp.net", "garbage@@", "111@lid"}
	senders := []string{"111@lid", "333:2@lid", "444@lid", "5@s.whatsapp.net", "bad@@"}
	gotChats, gotSenders := planLIDMerges(ctx, lids, chats, senders)
	wantChats := []lidMerge{{From: "111@lid", To: "999@s.whatsapp.net"}}
	wantSenders := []lidMerge{
		{From: "111@lid", To: "999@s.whatsapp.net"},
		{From: "333:2@lid", To: "777@s.whatsapp.net"},
	}
	if !reflect.DeepEqual(gotChats, wantChats) {
		t.Errorf("chats = %+v, want %+v", gotChats, wantChats)
	}
	if !reflect.DeepEqual(gotSenders, wantSenders) {
		t.Errorf("senders = %+v, want %+v", gotSenders, wantSenders)
	}
	if c, s := planLIDMerges(ctx, nil, chats, senders); c != nil || s != nil {
		t.Errorf("nil mapper planned merges: %v %v", c, s)
	}
}

func TestParseJID(t *testing.T) {
	if j, err := parseJID("1@s.whatsapp.net"); err != nil || j.User != "1" {
		t.Fatalf("valid: %v %v", j, err)
	}
	for _, s := range []string{"", "x@@", "1:x@s.whatsapp.net", "1.x:2@s.whatsapp.net"} {
		if _, err := parseJID(s); err == nil {
			t.Errorf("parseJID(%q) accepted", s)
		}
	}
}
