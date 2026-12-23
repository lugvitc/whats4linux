package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func TestPollEndStatus(t *testing.T) {
	now := time.Date(2026, 12, 16, 14, 0, 0, 0, time.Local)
	if got := pollEndStatus(now.Add(30*time.Minute), now); got != "Ends in less than 1h" {
		t.Fatal(got)
	}
	if got := pollEndStatus(now, now); got != "Poll ended" {
		t.Fatal(got)
	}
	if got := pollEndStatus(now.Add(2*time.Hour), now); got != "Ends on 16/12/2026, "+view.Clock(now.Add(2*time.Hour)) {
		t.Fatal(got)
	}
}

func TestPollStatusIconsParse(t *testing.T) {
	for _, icon := range []iconDef{iconPollMulti, iconPollHidden, iconPollSchedule} {
		if _, err := parseSVGPath(icon.d); err != nil {
			t.Fatal(err)
		}
	}
}

// pollTestBackend is a stub backend with optional poll and group
// capabilities for the pure poll tests.
type pollTestBackend struct {
	stubBackend
	details    func(chatID, id string) (model.Poll, error)
	group      *model.GroupInfo
	groupErr   error
	members    []model.Member
	membersErr error
}

func (b *pollTestBackend) SendPoll(context.Context, string, model.NewPoll) (model.Message, error) {
	return model.Message{}, nil
}
func (b *pollTestBackend) SendPollVote(context.Context, string, string, []string) error { return nil }
func (b *pollTestBackend) PollDetails(_ context.Context, chatID, id string) (model.Poll, error) {
	if b.details == nil {
		return model.Poll{}, model.ErrNotFound
	}
	return b.details(chatID, id)
}

// pollTestGroups adds GroupService and GroupMembers.
type pollTestGroups struct{ *pollTestBackend }

func (b pollTestGroups) GroupDetails(context.Context, string) (model.GroupInfo, error) {
	if b.group == nil {
		return model.GroupInfo{}, b.groupErr
	}
	return *b.group, b.groupErr
}
func (b pollTestGroups) LeaveGroup(context.Context, string) error { return nil }
func (b pollTestGroups) GroupMembers(context.Context, string) ([]model.Member, error) {
	return b.members, b.membersErr
}

// pollTestMembersOnly has GroupMembers but no GroupService.
type pollTestMembersOnly struct{ *pollTestBackend }

func (b pollTestMembersOnly) GroupMembers(context.Context, string) ([]model.Member, error) {
	return b.members, b.membersErr
}

func TestPollVoteError(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{fmt.Errorf("x: %w", model.ErrNotFound), "This poll is no longer available"},
		{fmt.Errorf("backend: not ready: %w", model.ErrOffline), "You're offline"},
		{model.ErrOffline, "You're offline"},
		{fmt.Errorf("vote: %w", context.DeadlineExceeded), "You're offline"},
		// Text is never matched: only model.ErrOffline means offline.
		{errors.New("send: websocket not connected"), "Couldn't send your vote"},
		{errors.New("You are OFFLINE"), "Couldn't send your vote"},
		{errors.New("server said no"), "Couldn't send your vote"},
		{model.ErrUnsupported, "Couldn't send your vote"},
	}
	for _, c := range cases {
		if got := pollVoteError(c.err); got != c.want {
			t.Errorf("%v: %q", c.err, got)
		}
	}
	if isOffline(nil) {
		t.Fatal("nil is offline")
	}
}

func TestPollSendError(t *testing.T) {
	if got := pollSendError(fmt.Errorf("x: %w", model.ErrInvalid)); got != "Check the question and the options" {
		t.Fatal(got)
	}
	if got := pollSendError(fmt.Errorf("send: %w", model.ErrOffline)); got != "You're offline" {
		t.Fatal(got)
	}
	if got := pollSendError(errors.New("boom")); got != "Couldn't send the poll" {
		t.Fatal(got)
	}
}

func TestRefreshPollIgnores(t *testing.T) {
	msgs := map[string]model.Message{
		"p1": {ID: "p1", Kind: model.KindPoll},
		"p2": {ID: "p2", Kind: model.KindPoll},
		"t1": {ID: "t1", Kind: model.KindText},
	}
	loaded := func(chatID, id string) (model.Message, bool) {
		if chatID != "c" {
			return model.Message{}, false
		}
		m, ok := msgs[id]
		return m, ok
	}
	ev := func(chat string, ids ...string) model.Event {
		return model.Event{Type: model.EventMessageUpdate, ChatID: chat, MessageIDs: ids}
	}
	withMsg := ev("c", "p1")
	withMsg.Message = &model.Message{ID: "p1", ChatID: "c", Kind: model.KindPoll}
	cases := []struct {
		name               string
		ev                 model.Event
		panelChat, panelID string
		want               []string
	}{
		{"message set", withMsg, "", "", nil},
		{"unknown message", ev("c", "zz"), "", "", nil},
		{"non-poll", ev("c", "t1"), "", "", nil},
		{"other chat", ev("d", "p1"), "", "", nil},
		{"no chat", ev("", "p1"), "", "", nil},
		{"polls dedup", ev("c", "p1", "", "t1", "p2", "p1"), "", "", []string{"p1", "p2"}},
		{"open panel not loaded", ev("c", "old"), "c", "old", []string{"old"}},
		{"panel other chat", ev("c", "old"), "d", "old", nil},
	}
	for _, c := range cases {
		if got := pollRefreshIDs(c.ev, loaded, c.panelChat, c.panelID); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestPollResultsVisible(t *testing.T) {
	poll := func(votes ...model.PollVote) *model.Poll {
		return &model.Poll{Options: []string{"a", "b"}, Votes: votes}
	}
	cases := []struct {
		name string
		m    model.Message
		want bool
	}{
		{"text", model.Message{Kind: model.KindText}, false},
		{"nil poll", model.Message{Kind: model.KindPoll}, false},
		{"no votes", model.Message{Kind: model.KindPoll, Poll: poll()}, false},
		{"withdrawn only", model.Message{Kind: model.KindPoll, Poll: poll(model.PollVote{VoterID: "x"})}, false},
		{"other voted", model.Message{Kind: model.KindPoll, Poll: poll(model.PollVote{VoterID: "x", Options: []string{"a"}})}, true},
		{"we voted", model.Message{Kind: model.KindPoll, Poll: poll(model.PollVote{VoterID: "me", FromMe: true, Options: []string{"b"}})}, true},
	}
	for _, c := range cases {
		if got := pollResultsVisible(c.m); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestPollAttachVisible(t *testing.T) {
	withPolls := (&Context{Backend: &pollTestBackend{}}).Host()
	without := (&Context{Backend: &stubBackend{}}).Host()
	cases := []struct {
		h    *Host
		chat string
		want bool
	}{
		{withPolls, "1@g.us", true},
		{withPolls, "1@s.whatsapp.net", true},
		{withPolls, "1@newsletter", false},
		{withPolls, "status@broadcast", false},
		{without, "1@g.us", false},
	}
	for _, c := range cases {
		if got := pollAttachVisible(c.h, c.chat); got != c.want {
			t.Errorf("%s: %v", c.chat, got)
		}
	}
	if c := pollChatFor(withPolls, "x@g.us"); c.Kind != model.ChatGroup || c.ID != "x@g.us" {
		t.Fatalf("%+v", c)
	}
}

func TestPollMemberCount(t *testing.T) {
	ctx := context.Background()
	base := &pollTestBackend{}
	grp := model.Chat{ID: "g@g.us", Kind: model.ChatGroup}
	if n := pollMemberCount(ctx, base, model.Chat{ID: "a@s.whatsapp.net"}); n != 2 {
		t.Fatalf("direct %d", n)
	}
	if n := pollMemberCount(ctx, base, model.Chat{ID: "a@lid"}); n != 2 {
		t.Fatalf("lid %d", n)
	}
	if n := pollMemberCount(ctx, base, model.Chat{ID: "n@newsletter", Kind: model.ChatNewsletter}); n != 0 {
		t.Fatalf("channel %d", n)
	}
	if n := pollMemberCount(ctx, base, grp); n != 0 {
		t.Fatalf("no capability %d", n)
	}
	// A group given only by its JID is still a group.
	g := pollTestGroups{&pollTestBackend{group: &model.GroupInfo{ParticipantCount: 7}}}
	if n := pollMemberCount(ctx, g, model.Chat{ID: "g@g.us"}); n != 7 {
		t.Fatalf("participant count %d", n)
	}
	g = pollTestGroups{&pollTestBackend{group: &model.GroupInfo{Members: make([]model.Member, 3)}}}
	if n := pollMemberCount(ctx, g, grp); n != 3 {
		t.Fatalf("members %d", n)
	}
	g = pollTestGroups{&pollTestBackend{groupErr: errors.New("offline"), members: make([]model.Member, 4)}}
	if n := pollMemberCount(ctx, g, grp); n != 4 {
		t.Fatalf("fallback %d", n)
	}
	g = pollTestGroups{&pollTestBackend{group: &model.GroupInfo{}, membersErr: errors.New("x")}}
	if n := pollMemberCount(ctx, g, model.Chat{ID: "c@g.us", Kind: model.ChatCommunity}); n != 0 {
		t.Fatalf("all failed %d", n)
	}
	m := pollTestMembersOnly{&pollTestBackend{members: make([]model.Member, 5)}}
	if n := pollMemberCount(ctx, m, grp); n != 5 {
		t.Fatalf("members only %d", n)
	}
}

func TestPollStateKeys(t *testing.T) {
	if pollKey("a", "b") == pollKey("a\x00b", "") {
		t.Fatal("keys collide")
	}
	h := (&Context{Backend: &stubBackend{}}).Host()
	if pollStateOf(h) != pollStateOf(h) {
		t.Fatal("state not kept")
	}
	pollReset(h, model.Event{Type: model.EventLoggedOut}) // no dialog: no-op
	closed := 0
	pollStateOf(h).dialog = func() { closed++ }
	pollReset(h, model.Event{Type: model.EventLoggedOut})
	if closed != 1 {
		t.Fatal("dialog not closed on logout")
	}
}

func TestPollRegistrations(t *testing.T) {
	isolateExtensions(t)
	registerPollExtensions()
	r := extensions
	if len(r.bubbleParts) != 1 || r.bubbleParts[0].ID != "poll" || r.bubbleParts[0].Caption != CaptionHidden ||
		!slices.Equal(r.bubbleParts[0].Kinds, []model.MessageKind{model.KindPoll}) {
		t.Fatalf("bubble part %+v", r.bubbleParts)
	}
	if len(r.msgActions) != 1 || r.msgActions[0].ID != "poll-results" || r.msgActions[0].Order != 60 {
		t.Fatalf("actions %+v", r.msgActions)
	}
	if len(r.attachItems) != 1 || r.attachItems[0].ID != "poll" || r.attachItems[0].Order != 30 {
		t.Fatalf("attach %+v", r.attachItems)
	}
	for _, name := range []string{"poll-dialog", "poll-votes"} {
		if r.shots[name] == nil {
			t.Fatalf("screenshot action %s missing", name)
		}
	}
	if _, err := parseSVGPath(iconPollAttach); err != nil {
		t.Fatal(err)
	}
	if _, err := parseSVGPath(iconPollCheck.d); err != nil {
		t.Fatal(err)
	}
}

func TestPollShotFixtureIDs(t *testing.T) {
	if pollShotGroupID != fake.M6GroupID || pollShotPollID != fake.M6MsgPollSingle {
		t.Fatal("screenshot fixture IDs out of date with the fake")
	}
}

func TestPollReads(t *testing.T) {
	var r pollReads
	s1, ok := r.start("k")
	if !ok || s1 != 1 {
		t.Fatalf("first read %d %v", s1, ok)
	}
	// A second request while one is in flight is coalesced.
	if _, ok := r.start("k"); ok {
		t.Fatal("two reads in flight")
	}
	if _, ok := r.start("other"); !ok {
		t.Fatal("keys are independent")
	}
	apply, again := r.finish("k", s1, true)
	if !apply || !again {
		t.Fatalf("finish 1: apply %v again %v", apply, again)
	}
	s2, ok := r.start("k") // the coalesced re-read
	if !ok || s2 != 2 {
		t.Fatalf("re-read %d %v", s2, ok)
	}
	// Out-of-order completions: s2 lands, then a late duplicate of s1.
	if apply, again := r.finish("k", s2, true); !apply || again {
		t.Fatalf("finish 2: %v %v", apply, again)
	}
	if apply, _ := r.finish("k", s1, true); apply {
		t.Fatal("older result applied after a newer one")
	}
	// A newer state applied from elsewhere (an update carrying the
	// message) makes the read in flight stale.
	s3, _ := r.start("k")
	r.supersede("k")
	if apply, _ := r.finish("k", s3, true); apply {
		t.Fatal("read older than the superseding state applied")
	}
	if _, ok := r.start("k"); !ok {
		t.Fatal("in-flight flag not cleared by a stale finish")
	}
	// A failed read is not applied but clears the flight.
	var f pollReads
	s, _ := f.start("k")
	if apply, again := f.finish("k", s, false); apply || again {
		t.Fatal("failed read applied")
	}
	if _, ok := f.start("k"); !ok {
		t.Fatal("failed read left the flight set")
	}
}

func TestPollModalKeys(t *testing.T) {
	m := &pollModal{}
	cases := []struct {
		key   uint
		state gdk.ModifierType
		stop  bool
	}{
		{gdk.KEY_Tab, 0, false},
		{gdk.KEY_ISO_Left_Tab, gdk.ShiftMask, false},
		{gdk.KEY_Down, 0, false},
		{gdk.KEY_KP_Left, 0, false},
		{gdk.KEY_a, 0, true},
		{gdk.KEY_Return, 0, true},
		{gdk.KEY_Tab, gdk.ControlMask, true},
		{gdk.KEY_d, gdk.ControlMask | gdk.ShiftMask, true}, // the theme toggle
		{gdk.KEY_comma, gdk.ControlMask, true},
		{gdk.KEY_F4, gdk.AltMask, true},
		{gdk.KEY_Up, gdk.SuperMask, true},
	}
	for _, c := range cases {
		if got := m.scrimKey(c.key, c.state); got != c.stop {
			t.Errorf("key %#x state %v: stop %v", c.key, c.state, got)
		}
	}
	// An Escape nothing inside took closes the modal (close is a no-op
	// on a closed one) and stops there, with or without modifiers.
	closed := &pollModal{closed: true}
	for _, st := range []gdk.ModifierType{0, gdk.ShiftMask, gdk.ControlMask} {
		if !closed.scrimKey(gdk.KEY_Escape, st) {
			t.Errorf("escape state %v not handled", st)
		}
	}
}

func TestPollHasResults(t *testing.T) {
	h := (&Context{Backend: &stubBackend{}}).Host()
	poll := &model.Poll{Options: []string{"a", "b"}}
	m := model.Message{ID: "p", ChatID: "c", Kind: model.KindPoll, Poll: poll}
	if pollHasResults(h, m) || pollHasResults(nil, m) || pollHasResults(h, model.Message{Kind: model.KindPoll}) {
		t.Fatal("results without votes")
	}
	st := pollStateOf(h)
	st.settled[pollKey("c", "p")] = pollSent{sel: []int{1}, poll: poll}
	if !pollHasResults(h, m) {
		t.Fatal("confirmed vote not counted")
	}
	m2 := m
	m2.Poll = &model.Poll{Options: []string{"a", "b"}}
	if pollHasResults(h, m2) {
		t.Fatal("confirmation of an older poll counted")
	}
	st.settled[pollKey("c", "p")] = pollSent{poll: poll} // withdrawn
	if pollHasResults(h, m) {
		t.Fatal("withdrawal counted as a vote")
	}
}
