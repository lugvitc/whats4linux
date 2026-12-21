package backend

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

// m6pTestSent records the messages a fake client sent.
type m6pTestSent struct {
	mu   sync.Mutex
	msgs []*waE2E.Message
}

func (s *m6pTestSent) hook(fk *fakeWA) {
	fk.send = func(_ context.Context, _ types.JID, msg *waE2E.Message, ex whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		s.mu.Lock()
		s.msgs = append(s.msgs, msg)
		s.mu.Unlock()
		return whatsmeow.SendResponse{ID: ex.ID, Timestamp: t0}, nil
	}
}

func (s *m6pTestSent) last(t *testing.T) *waE2E.Message {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.msgs) == 0 {
		t.Fatal("nothing sent")
	}
	return s.msgs[len(s.msgs)-1]
}

// m6pTestPaired is a paired, connected fake backend recording sends.
func m6pTestPaired(t *testing.T) (*Backend, *fakeWA, *m6pTestSent) {
	t.Helper()
	b, fk := newPairedFake(t)
	s := &m6pTestSent{}
	s.hook(fk)
	return b, fk, s
}

func TestSendPollValidates(t *testing.T) {
	b, fk, _ := m6pTestPaired(t)
	twelve := make([]string, 13)
	for i := range twelve {
		twelve[i] = string(rune('a' + i))
	}
	cases := map[string]model.NewPoll{
		"one option":     {Question: "q", Options: []string{"a"}},
		"no options":     {Question: "q"},
		"13 options":     {Question: "q", Options: twelve},
		"duplicate":      {Question: "q", Options: []string{"a", "a"}},
		"dup after trim": {Question: "q", Options: []string{"a", " a "}},
		"empty question": {Question: "", Options: []string{"a", "b"}},
		"blank question": {Question: " \t\n", Options: []string{"a", "b"}},
		"blank option":   {Question: "q", Options: []string{"a", "  "}},
		"256 runes":      {Question: strings.Repeat("é", 256), Options: []string{"a", "b"}},
		"101-rune opt":   {Question: "q", Options: []string{strings.Repeat("ü", 101), "b"}},
		"bad utf8":       {Question: "q\xff", Options: []string{"a", "b"}},
		"selectable -1":  {Question: "q", Options: []string{"a", "b"}, SelectableCount: -1},
		"selectable 3":   {Question: "q", Options: []string{"a", "b"}, SelectableCount: 3},
	}
	for name, p := range cases {
		if _, err := b.SendPoll(context.Background(), group, p); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := fk.count("SendMessage"); n != 0 {
		t.Fatalf("SendMessage called %d times", n)
	}
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("events on invalid polls: %+v", evs)
	}
	// 255 runes and 12 options are fine.
	ok := model.NewPoll{Question: strings.Repeat("é", 255), Options: twelve[:12]}
	if _, err := b.SendPoll(context.Background(), group, ok); err != nil {
		t.Fatalf("limits: %v", err)
	}
}

func TestSendPollStoresAndEnriches(t *testing.T) {
	b, _, sent := m6pTestPaired(t)
	in := model.NewPoll{Question: "  Lunch? ", Options: []string{" Pizza", "Dosa 🍛 ", "Sushi"}, SelectableCount: 1}
	m, err := b.SendPoll(context.Background(), group, in)
	if err != nil {
		t.Fatal(err)
	}
	if in.Question != "  Lunch? " || in.Options[0] != " Pizza" {
		t.Fatal("caller's poll modified")
	}
	if m.Kind != model.KindPoll || m.Text != "Lunch?" || m.Status != model.StatusSent || !m.FromMe {
		t.Fatalf("result %+v", m)
	}
	if m.Poll == nil || m.Poll.Question != "Lunch?" || strings.Join(m.Poll.Options, "|") != "Pizza|Dosa 🍛|Sushi" ||
		m.Poll.SelectableCount != 1 || len(m.Poll.Votes) != 0 {
		t.Fatalf("poll %+v", m.Poll)
	}
	stored, err := b.st().Poll(group, m.ID)
	if err != nil || stored.Name != "Lunch?" || len(stored.Options) != 3 || stored.SelectableCount != 1 {
		t.Fatalf("stored poll %+v %v", stored, err)
	}
	pc := pollFromMessage(sent.last(t))
	if pc == nil || pc.GetName() != "Lunch?" || len(pc.GetOptions()) != 3 || pc.GetOptions()[0].GetOptionName() != "Pizza" {
		t.Fatalf("sent %+v", sent.last(t))
	}
	evs := drain(b)
	news := ofType(evs, model.EventNewMessage)
	if len(news) != 1 || news[0].Message.Status != model.StatusPending || news[0].Message.Poll == nil ||
		news[0].Message.Poll != m.Poll {
		t.Fatalf("pending echo %+v", news)
	}
	if st := ofType(evs, model.EventMessageStatus); len(st) == 0 {
		t.Fatalf("no status event: %+v", evs)
	}
	// Re-read through FetchMessages: the enricher attaches the poll.
	page, err := b.FetchMessages(context.Background(), group, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, pm := range page {
		if pm.ID == m.ID {
			found = pm.Poll != nil && pm.Poll.Question == "Lunch?" && len(pm.Poll.Options) == 3
		}
	}
	if !found {
		t.Fatalf("fetched page lacks the poll: %+v", page)
	}
}

func TestSendExtendedPoll(t *testing.T) {
	b, _, sent := m6pTestPaired(t)
	end := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	m, err := b.SendPoll(context.Background(), group, model.NewPoll{Question: "Q?", Options: []string{"a", "b"}, SelectableCount: 1, HideVoterNames: true, EndTime: end})
	if err != nil {
		t.Fatal(err)
	}
	msg := sent.last(t)
	if msg.GetPollCreationMessage() != nil || msg.GetPollCreationMessageV6().GetEndTime() != end.UnixMilli() || !msg.GetPollCreationMessageV6().GetHideParticipantName() {
		t.Fatalf("sent poll: %+v", msg)
	}
	stored, err := b.st().Poll(group, m.ID)
	if err != nil || !stored.HideVoterNames || !stored.EndTime.Equal(end) || m.Poll == nil || !m.Poll.HideVoterNames {
		t.Fatalf("stored poll: %+v %+v %v", stored, m.Poll, err)
	}
}

func TestSendPollSingleVsMulti(t *testing.T) {
	b, _, sent := m6pTestPaired(t)
	for _, n := range []int{1, 0, 2} {
		m, err := b.SendPoll(context.Background(), group, model.NewPoll{Question: "q", Options: []string{"a", "b", "c"}, SelectableCount: n})
		if err != nil {
			t.Fatal(err)
		}
		if got := int(pollFromMessage(sent.last(t)).GetSelectableOptionsCount()); got != n {
			t.Fatalf("selectable %d sent as %d", n, got)
		}
		if m.Poll.SelectableCount != n {
			t.Fatalf("result selectable %d", m.Poll.SelectableCount)
		}
	}
}

func TestSendPollErrors(t *testing.T) {
	p := model.NewPoll{Question: "q", Options: []string{"a", "b"}}
	// Not logged in.
	nb, _ := newFakeBackend(t, newFakeWA())
	if _, err := nb.SendPoll(context.Background(), group, p); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired: %v", err)
	}
	b, fk, _ := m6pTestPaired(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.SendPoll(ctx, group, p); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	if _, err := b.SendPoll(context.Background(), "not a jid@@", p); err == nil {
		t.Fatal("bad chat accepted")
	}
	fk.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{}, errors.New("boom")
	}
	m, err := b.SendPoll(context.Background(), group, p)
	if err == nil || m.Status != model.StatusFailed || m.Poll == nil {
		t.Fatalf("send failure %+v %v", m, err)
	}
	// A poll row that cannot be stored must never be sent.
	breakStore(t, b)
	fk.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		t.Fatal("sent poll without a local copy")
		return whatsmeow.SendResponse{}, nil
	}
	m, err = b.SendPoll(context.Background(), group, p)
	if err == nil || m.Poll == nil || m.Poll.Question != "q" || len(m.Poll.Options) != 2 {
		t.Fatalf("unstored %+v %v", m, err)
	}
	_ = b.Close() // the broken store may report its second close
	if _, err := b.SendPoll(context.Background(), group, p); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestPollDetails(t *testing.T) {
	b, _, _ := m6pTestPaired(t)
	m, err := b.SendPoll(context.Background(), group, model.NewPoll{Question: "Q", Options: []string{"a", "b", "c"}})
	if err != nil {
		t.Fatal(err)
	}
	own := b.ownJID()
	if own != "777@s.whatsapp.net" {
		t.Fatalf("own %q", own)
	}
	st := b.st()
	for _, v := range []struct {
		who  string
		opts []string
		at   time.Duration
	}{{"555@s.whatsapp.net", []string{"a", "c"}, 1}, {own, []string{"b"}, 2}, {"999@s.whatsapp.net", nil, 3}} {
		if err := st.UpsertPollVote(group, m.ID, v.who, v.opts, t0.Add(v.at*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	p, err := b.PollDetails(context.Background(), group, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Question != "Q" || len(p.Options) != 3 || len(p.Votes) != 3 {
		t.Fatalf("poll %+v", p)
	}
	v0, v1, v2 := p.Votes[0], p.Votes[1], p.Votes[2]
	if v0.VoterID != "555@s.whatsapp.net" || v0.FromMe || strings.Join(v0.Options, ",") != "a,c" || !v0.At.Equal(t0.Add(time.Minute)) {
		t.Fatalf("vote 0 %+v", v0)
	}
	if v1.VoterID != own || !v1.FromMe || v1.Options[0] != "b" {
		t.Fatalf("our vote %+v", v1)
	}
	if v2.FromMe || len(v2.Options) != 0 {
		t.Fatalf("withdrawn vote %+v", v2)
	}
	_, err = b.PollDetails(context.Background(), group, "missing")
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown poll: %v", err)
	}
	// A plain text message is not a poll either.
	txt, err := b.SendText(context.Background(), group, "hi")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.PollDetails(context.Background(), group, txt.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("text message: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.PollDetails(ctx, group, m.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	breakStore(t, b)
	if _, err := b.PollDetails(context.Background(), group, m.ID); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Fatalf("broken store: %v", err)
	}
	_ = b.Close()
	if _, err := b.PollDetails(context.Background(), group, m.ID); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestPollDetailsBeforeLogin(t *testing.T) {
	b, _ := newTestBackend(t)
	if _, err := b.PollDetails(context.Background(), group, "x"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("before login: %v", err)
	}
	nb := &Backend{}
	nb.sess.Store(&session{})
	if _, err := nb.PollDetails(context.Background(), group, "x"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("no store: %v", err)
	}
}

func TestPollFromStoreCopies(t *testing.T) {
	sp := store.Poll{Name: "N", Options: []string{"a", "b"}, SelectableCount: 2, Votes: []store.PollVote{
		{SenderJID: "1@s.whatsapp.net", Options: []string{"a"}, UpdatedAt: t0},
		{SenderJID: "me@s.whatsapp.net", Options: []string{}, UpdatedAt: t0.Add(time.Second)},
	}}
	p := pollFromStore(sp, "me@s.whatsapp.net")
	if p.Question != "N" || p.SelectableCount != 2 || len(p.Votes) != 2 || p.Votes[0].FromMe || !p.Votes[1].FromMe ||
		!p.Votes[0].At.Equal(t0) || p.Votes[0].VoterID != "1@s.whatsapp.net" || len(p.Votes[1].Options) != 0 {
		t.Fatalf("converted %+v", p)
	}
	p.Options[0], p.Votes[0].Options[0] = "x", "x"
	if sp.Options[0] != "a" || sp.Votes[0].Options[0] != "a" {
		t.Fatal("slices shared with the store value")
	}
	if q := pollFromStore(sp, ""); q.Votes[1].FromMe {
		t.Fatal("FromMe without an own JID")
	}
	if z := pollFromStore(store.Poll{}, "x"); z.Options != nil || z.Votes != nil || z.Question != "" {
		t.Fatalf("zero %+v", z)
	}
}

func TestPollServiceAssertion(t *testing.T) {
	var b any = &Backend{}
	if _, ok := b.(model.PollService); !ok {
		t.Fatal("not a PollService")
	}
}
