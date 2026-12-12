package backend

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// m6pTestImpl is one implementation of the M6 capabilities under test,
// with a chat it may send to.
type m6pTestImpl struct {
	name string
	chat string
	poll model.PollService
	card model.ContactShare
}

func m6pTestImpls(t *testing.T) []m6pTestImpl {
	t.Helper()
	b, _, _ := m6pTestPaired(t)
	fb, err := fake.New(fake.Options{Scenario: "m6", Seed: 1, MediaDir: t.TempDir(), AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fb.Close() })
	return []m6pTestImpl{
		{name: "backend", chat: group, poll: b, card: b},
		{name: "fake", chat: fake.M6GroupID, poll: fb, card: fb},
	}
}

// TestM6FakeParity runs the same table against the backend and the fake.
func TestM6FakeParity(t *testing.T) {
	ctx := context.Background()
	badPolls := []model.NewPoll{
		{Question: "q", Options: []string{"a"}},
		{Question: " ", Options: []string{"a", "b"}},
		{Question: "q", Options: []string{"a", " a"}},
		{Question: strings.Repeat("q", 256), Options: []string{"a", "b"}},
		{Question: "q", Options: []string{"a", "b"}, SelectableCount: 3},
	}
	cards := []model.Contact{
		{JID: "919845012345@s.whatsapp.net", FullName: "Ravi (Driver)"},
		{Phone: "+44 7700 900123"},
		{JID: "111@lid", Phone: "+1 202 555 0101", PushName: "Line\nBreak; semi"},
		{JID: "12345:4@s.whatsapp.net"},
	}
	badCards := []model.Contact{{}, {JID: "111@lid"}, {Phone: "1234"}, {Phone: "1234567890123456"},
		{Phone: "12345", FullName: strings.Repeat("n", 1025)}}

	var shapes [][]model.Message
	for _, im := range m6pTestImpls(t) {
		for i, p := range badPolls {
			if _, err := im.poll.SendPoll(ctx, im.chat, p); !errors.Is(err, model.ErrInvalid) {
				t.Errorf("%s: bad poll %d: %v", im.name, i, err)
			}
		}
		if _, err := im.poll.PollDetails(ctx, im.chat, "no-such-poll"); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("%s: unknown poll: %v", im.name, err)
		}
		m, err := im.poll.SendPoll(ctx, im.chat, model.NewPoll{Question: " Q ", Options: []string{"a ", "b"}, SelectableCount: 1})
		if err != nil || m.Kind != model.KindPoll || m.Text != "Q" || m.Poll == nil ||
			!reflect.DeepEqual(m.Poll.Options, []string{"a", "b"}) || m.Poll.SelectableCount != 1 {
			t.Errorf("%s: poll result %+v %v", im.name, m, err)
		}
		if p, err := im.poll.PollDetails(ctx, im.chat, m.ID); err != nil || p.Question != "Q" || len(p.Votes) != 0 {
			t.Errorf("%s: details %+v %v", im.name, p, err)
		}
		for i, c := range badCards {
			if _, err := im.card.SendContactCard(ctx, im.chat, c); !errors.Is(err, model.ErrInvalid) {
				t.Errorf("%s: bad card %d: %v", im.name, i, err)
			}
		}
		var got []model.Message
		for _, c := range cards {
			m, err := im.card.SendContactCard(ctx, im.chat, c)
			if err != nil || m.Contact == nil {
				t.Fatalf("%s: card %+v: %+v %v", im.name, c, m, err)
			}
			got = append(got, m)
		}
		shapes = append(shapes, got)
	}
	for i := range cards {
		be, fk := shapes[0][i], shapes[1][i]
		if be.Kind != fk.Kind || be.Text != fk.Text || !reflect.DeepEqual(*be.Contact, *fk.Contact) {
			t.Errorf("card %d differs:\nbackend %q %+v\n   fake %q %+v", i, be.Text, *be.Contact, fk.Text, *fk.Contact)
		}
	}
}
