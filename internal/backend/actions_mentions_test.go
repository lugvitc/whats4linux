package backend

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

func TestResolveMentions(t *testing.T) {
	lids := map[string]string{"4242": "4242@lid", "111": "111@lid", "empty": ""}
	cases := []struct {
		name, markup string
		lids         map[string]string
		want         []string
	}{
		{"LID member", "hi @4242", lids, []string{"4242@lid"}},
		{"PN member", "hi @999", lids, []string{"999@s.whatsapp.net"}},
		{"unknown digits", "@12345 x", lids, []string{"12345@s.whatsapp.net"}},
		{"glued to letters", "mail a@4242 @4242x @4242", lids, []string{"4242@lid"}},
		{"duplicates", "@4242 @4242 @999 @999", lids, []string{"4242@lid", "999@s.whatsapp.net"}},
		{"order kept", "@999 @111 @4242", lids, []string{"999@s.whatsapp.net", "111@lid", "4242@lid"}},
		{"no map", "@4242", nil, []string{"4242@s.whatsapp.net"}},
		{"none", "no mentions @ here", lids, nil},
		{"empty", "", lids, nil},
		{"invalid utf8", "\xff@4242\xfe", lids, []string{"4242@lid"}},
	}
	for _, c := range cases {
		got := resolveMentions(c.markup, c.lids)
		if len(got) == 0 && len(c.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// 10 000 tokens, half LID members: linear and deduplicated.
	var sb strings.Builder
	big := map[string]string{}
	for i := range 10000 {
		d := fmt.Sprintf("%d", 100000+i)
		if i%2 == 0 {
			big[d] = d + "@lid"
		}
		fmt.Fprintf(&sb, "@%s ", d)
	}
	sb.WriteString("@100000")
	start := time.Now()
	got := resolveMentions(sb.String(), big)
	if len(got) != 10000 || got[0] != "100000@lid" || got[1] != "100001@s.whatsapp.net" {
		t.Fatalf("10k tokens: %d %v", len(got), got[:2])
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("10k tokens took %v", d)
	}
}

func TestMentionLIDs(t *testing.T) {
	r := groupRoster{
		Members: []model.Member{{JID: "999@s.whatsapp.net"}, {JID: "4242@lid"}, {JID: "5000@s.whatsapp.net"}},
		// 5000 is both a member's phone number and (by chance) a LID user.
		LIDUsers: map[string]string{"111": "111@lid", "4242": "4242@lid", "5000": "5000@lid"},
	}
	got := mentionLIDs(r)
	if !reflect.DeepEqual(got, map[string]string{"111": "111@lid", "4242": "4242@lid"}) {
		t.Fatalf("mentionLIDs = %v", got)
	}
	if mentionLIDs(groupRoster{}) != nil {
		t.Fatal("empty roster")
	}
}

func TestMarkupOf(t *testing.T) {
	for want, m := range map[string]*waE2E.Message{
		"conv":  text("conv"),
		"ext":   {ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("ext")}},
		"img":   {ImageMessage: &waE2E.ImageMessage{Caption: proto.String("img")}},
		"vid":   {VideoMessage: &waE2E.VideoMessage{Caption: proto.String("vid")}},
		"doc":   {DocumentMessage: &waE2E.DocumentMessage{Caption: proto.String("doc")}},
		"eph":   {EphemeralMessage: &waE2E.FutureProofMessage{Message: text("eph")}},
		"":      {StickerMessage: &waE2E.StickerMessage{}},
		"<nil>": nil,
	} {
		if want == "<nil>" {
			want = ""
		}
		if got := markupOf(m); got != want {
			t.Errorf("markupOf = %q, want %q", got, want)
		}
	}
}

// mentionFake is a paired group backend whose sends are recorded.
type mentionFake struct {
	b       *Backend
	g       *groupFakeWA
	clk     *fakeClock
	mu      sync.Mutex
	sent    []*waE2E.Message
	fetches atomic.Int32
	info    func() (*types.GroupInfo, error)
}

func newMentionFake(t *testing.T) *mentionFake {
	b, g, clk := newGroupFake(t)
	f := &mentionFake{b: b, g: g, clk: clk, info: func() (*types.GroupInfo, error) { return lidGroupInfo(false), nil }}
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		f.fetches.Add(1)
		f.mu.Lock()
		info := f.info
		f.mu.Unlock()
		return info()
	}
	g.send = func(_ context.Context, _ types.JID, msg *waE2E.Message, ex whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		f.mu.Lock()
		f.sent = append(f.sent, msg)
		f.mu.Unlock()
		return whatsmeow.SendResponse{ID: ex.ID, Timestamp: time.Now()}, nil
	}
	return f
}

func (f *mentionFake) setInfo(fn func() (*types.GroupInfo, error)) {
	f.mu.Lock()
	f.info = fn
	f.mu.Unlock()
}

// send sends out to chat and returns the MentionedJID that went out.
func (f *mentionFake) send(t *testing.T, chat string, out Outgoing) ([]string, model.Message) {
	t.Helper()
	if out.Kind == 0 {
		out.Kind = OutText
	}
	m, err := f.b.Send(context.Background(), chat, out)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	last := f.sent[len(f.sent)-1]
	return anyContextInfo(last).GetMentionedJID(), m
}

func TestMentionAllWireAndEcho(t *testing.T) {
	for _, tc := range []struct {
		name        string
		count       int
		admin, want bool
	}{
		{"small group", 32, false, true},
		{"large group member", 33, false, false},
		{"large group admin", 33, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMentionFake(t)
			f.setInfo(func() (*types.GroupInfo, error) {
				info := lidGroupInfo(tc.admin)
				info.ParticipantCount = tc.count
				return info, nil
			})
			ids, m := f.send(t, rosterGroup, Outgoing{Text: "Hi @all and @4242"})
			f.mu.Lock()
			ci := anyContextInfo(f.sent[0])
			f.mu.Unlock()
			if (ci.GetNonJIDMentions() == 1) != tc.want || !reflect.DeepEqual(ids, []string{"4242@lid"}) {
				t.Fatalf("flags %d, individual mentions %v", ci.GetNonJIDMentions(), ids)
			}
			all := false
			for _, e := range m.Entities {
				if e.Type == textfmt.Mention && e.Data == "" && m.Text[e.Offset:e.Offset+e.Length] == "@all" {
					all = true
				}
			}
			if all != tc.want {
				t.Fatalf("echo %+v", m.Entities)
			}
		})
	}
	f := newMentionFake(t)
	for _, chat := range []string{"999@s.whatsapp.net", rosterGroup} {
		_, m := f.send(t, chat, Outgoing{Text: "@all"})
		f.mu.Lock()
		msg := f.sent[len(f.sent)-1]
		f.mu.Unlock()
		group := chat == rosterGroup
		if (anyContextInfo(msg).GetNonJIDMentions() == 1) != group || (len(m.Entities) == 1) != group {
			t.Fatalf("standalone @all in %q: %+v", chat, m.Entities)
		}
	}
}

func TestMentionResolverRosterFallback(t *testing.T) {
	f := newMentionFake(t)
	b := f.b
	// No roster cached yet (offline cache cold): phone-number JIDs, and a
	// refresh starts for the next send.
	got, _ := f.send(t, rosterGroup, Outgoing{Text: "hi @4242 and @999"})
	if !reflect.DeepEqual(got, []string{"4242@s.whatsapp.net", "999@s.whatsapp.net"}) {
		t.Fatalf("cold: %v", got)
	}
	b.tasks.Wait()
	if _, ok := b.cachedRoster(rosterGroup); !ok || f.fetches.Load() != 1 {
		t.Fatalf("roster not primed (fetches %d)", f.fetches.Load())
	}
	// Cached: the LID-only member is mentioned by LID, the PN member by PN,
	// a member's LID digits by LID, unknown digits by PN.
	got, m := f.send(t, rosterGroup, Outgoing{Text: "hi @4242 @999 @111 @12345 @4242"})
	want := []string{"4242@lid", "999@s.whatsapp.net", "111@lid", "12345@s.whatsapp.net"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cached: %v", got)
	}
	var mentions int
	for _, e := range m.Entities {
		if e.Type == textfmt.Mention {
			mentions++
		}
	}
	if mentions != 5 {
		t.Fatalf("stored mention entities %+v", m.Entities)
	}
	if f.fetches.Load() != 1 {
		t.Fatalf("fresh roster refetched: %d", f.fetches.Load())
	}
	// Explicit mentions: kept unless a token rewrites the same JID; merged
	// duplicates collapse.
	got, _ = f.send(t, rosterGroup, Outgoing{Text: "@4242", Mentions: []string{"4242@lid", "555@s.whatsapp.net"}})
	if !reflect.DeepEqual(got, []string{"4242@lid", "555@s.whatsapp.net"}) {
		t.Fatalf("explicit: %v", got)
	}
	got, _ = f.send(t, rosterGroup, Outgoing{Text: "no token", Mentions: []string{"4242@s.whatsapp.net"}})
	if !reflect.DeepEqual(got, []string{"4242@s.whatsapp.net"}) {
		t.Fatalf("explicit without token: %v", got)
	}

	// Stale roster and offline: the stale roster is still used; one refresh
	// is attempted (and then backs off).
	f.setInfo(func() (*types.GroupInfo, error) { return nil, errors.New("offline") })
	f.clk.add(rosterMaxAge + time.Minute)
	got, _ = f.send(t, rosterGroup, Outgoing{Text: "@4242"})
	if !reflect.DeepEqual(got, []string{"4242@lid"}) {
		t.Fatalf("stale: %v", got)
	}
	b.tasks.Wait()
	got, _ = f.send(t, rosterGroup, Outgoing{Text: "@4242"})
	b.tasks.Wait()
	if !reflect.DeepEqual(got, []string{"4242@lid"}) || f.fetches.Load() != 2 {
		t.Fatalf("stale after failure: %v (fetches %d)", got, f.fetches.Load())
	}

	// Phone-number-addressed group: no rewrite, even for LID digits.
	f.setInfo(func() (*types.GroupInfo, error) { return pnGroupInfo(), nil })
	if _, err := b.roster(context.Background(), rosterGroup, 0); err == nil {
		t.Fatal("backoff should still refuse")
	}
	f.clk.add(rosterRetryAfter)
	if _, err := b.roster(context.Background(), rosterGroup, 0); err != nil {
		t.Fatal(err)
	}
	got, _ = f.send(t, rosterGroup, Outgoing{Text: "@111"})
	if !reflect.DeepEqual(got, []string{"111@s.whatsapp.net"}) {
		t.Fatalf("PN group: %v", got)
	}

	// No longer a member: sends are refused locally, and the mutator
	// does not rewrite.
	f.setInfo(func() (*types.GroupInfo, error) { return nil, whatsmeow.ErrNotInGroup })
	if r, err := b.roster(context.Background(), rosterGroup, 0); err != nil || r.SelfMember {
		t.Fatalf("not member: %+v %v", r, err)
	}
	if _, err := b.Send(context.Background(), rosterGroup, Outgoing{Kind: OutText, Text: "@4242"}); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("send when not a member: %v", err)
	}
	got = mentionsOf(b.mutateSend(rosterGroup, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("@4242"),
		ContextInfo: &waE2E.ContextInfo{MentionedJID: []string{"4242@s.whatsapp.net"}}}}))
	if !reflect.DeepEqual(got, []string{"4242@s.whatsapp.net"}) {
		t.Fatalf("not member: %v", got)
	}

	// Direct chats keep phone-number mentions; the group's LID users are
	// not applied outside the group.
	f.setInfo(func() (*types.GroupInfo, error) { return lidGroupInfo(false), nil })
	if _, err := b.roster(context.Background(), rosterGroup, 0); err != nil {
		t.Fatal(err)
	}
	got, _ = f.send(t, dm, Outgoing{Text: "@4242"})
	if !reflect.DeepEqual(got, []string{"4242@s.whatsapp.net"}) {
		t.Fatalf("direct: %v", got)
	}
	got, _ = f.send(t, "120363000000000002@g.us", Outgoing{Text: "@4242"})
	b.tasks.Wait()
	if !reflect.DeepEqual(got, []string{"4242@s.whatsapp.net"}) {
		t.Fatalf("other group: %v", got)
	}
	// Captions are resolved too.
	got = mentionsOf(b.mutateSend(rosterGroup, &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("@4242"),
		ContextInfo: &waE2E.ContextInfo{MentionedJID: []string{"4242@s.whatsapp.net"}}}}))
	if !reflect.DeepEqual(got, []string{"4242@lid"}) {
		t.Fatalf("caption: %v", got)
	}
}

func mentionsOf(m *waE2E.Message) []string { return anyContextInfo(m).GetMentionedJID() }

func TestMentionMutatorNoOps(t *testing.T) {
	b, _ := newTestBackend(t)
	for name, c := range map[string]struct {
		chat string
		msg  *waE2E.Message
	}{
		"no context":                 {rosterGroup, text("@4242")},
		"no mentions":                {rosterGroup, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("x"), ContextInfo: &waE2E.ContextInfo{}}}},
		"bad chat":                   {"@@", &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("@1"), ContextInfo: &waE2E.ContextInfo{MentionedJID: []string{"1@s.whatsapp.net"}}}}},
		"direct":                     {dm, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("@1"), ContextInfo: &waE2E.ContextInfo{MentionedJID: []string{"1@s.whatsapp.net"}}}}},
		"group, no roster, unpaired": {rosterGroup, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("@1"), ContextInfo: &waE2E.ContextInfo{MentionedJID: []string{"1@s.whatsapp.net"}}}}},
	} {
		before := proto.Clone(c.msg)
		mentionMutator(b, c.chat, c.msg)
		if !proto.Equal(before, c.msg) {
			t.Errorf("%s: modified to %v", name, c.msg)
		}
	}
	// A LID-addressed roster without LID users (or none matching) changes
	// nothing.
	c, _ := b.rosters()
	c.put(rosterGroup, groupRoster{SelfMember: true, LIDAddressed: true, FetchedAt: b.clock(),
		Members: []model.Member{{JID: "1@s.whatsapp.net"}}, LIDUsers: map[string]string{}})
	m := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("@1"),
		ContextInfo: &waE2E.ContextInfo{MentionedJID: []string{"1@s.whatsapp.net"}}}}
	mentionMutator(b, rosterGroup, m)
	if got := mentionsOf(m); !reflect.DeepEqual(got, []string{"1@s.whatsapp.net"}) {
		t.Fatalf("no LID users: %v", got)
	}
	c.put(rosterGroup, groupRoster{SelfMember: true, LIDAddressed: true, FetchedAt: b.clock(),
		LIDUsers: map[string]string{"9": "9@lid"}})
	mentionMutator(b, rosterGroup, m)
	if got := mentionsOf(m); !reflect.DeepEqual(got, []string{"1@s.whatsapp.net"}) {
		t.Fatalf("no matching LID user: %v", got)
	}
}
