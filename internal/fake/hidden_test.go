package fake

import (
	"context"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestHidden(t *testing.T) {
	for _, c := range []struct {
		m    model.Message
		want bool
	}{
		{model.Message{Kind: model.KindUnsupported}, true},
		{model.Message{Kind: model.KindUnsupported, Deleted: true}, false},
		{model.Message{Kind: model.KindText}, false},
		{model.Message{Kind: model.KindDeleted, Deleted: true}, false},
	} {
		if got := hidden(c.m); got != c.want {
			t.Errorf("hidden(%+v) = %v, want %v", c.m, got, c.want)
		}
	}
}

// Like the real backend (store.Hidden), the fake never serves legacy
// unsupported rows: the fixture chat whose newest message is one previews
// and pages its visible messages instead.
func TestFixturesHideUnsupported(t *testing.T) {
	ctx := context.Background()
	for _, scenario := range []string{"", "m3", "m6"} {
		b := newTB(t, Options{Seed: 7, Scenario: scenario})
		chats, err := b.ListChats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range chats {
			if c.LastKind == model.KindUnsupported {
				t.Errorf("%s: chat %s previews an unsupported message", scenario, c.ID)
			}
			msgs, err := b.FetchMessages(ctx, c.ID, 200, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range msgs {
				if hidden(m) {
					t.Errorf("%s: chat %s serves hidden %s", scenario, c.ID, m.ID)
				}
			}
			if c.ID == direct(8) && (len(msgs) == 0 || !c.LastAt.Equal(msgs[len(msgs)-1].At) ||
				c.LastMessage != msgs[len(msgs)-1].Text) {
				t.Errorf("%s: chat %s preview %+v, newest visible %+v", scenario, c.ID, c, msgs[len(msgs)-1])
			}
		}
	}
}
