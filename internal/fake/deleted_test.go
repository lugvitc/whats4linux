package fake

import (
	"context"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// I2: the fake uses the store's representation of a revoked message:
// Kind == KindDeleted exactly when Deleted, with no text.
func TestFakeDeletedRepresentation(t *testing.T) {
	ctx := context.Background()
	for _, sc := range []string{"default", "huge"} {
		b := newTB(t, Options{Scenario: sc, Seed: 3})
		chats, err := b.ListChats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, c := range chats {
			msgs, err := b.FetchMessages(ctx, c.ID, 200, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range msgs {
				if m.Deleted != (m.Kind == model.KindDeleted) {
					t.Fatalf("%s %s/%s: Deleted=%v Kind=%v", sc, c.ID, m.ID, m.Deleted, m.Kind)
				}
				if m.Deleted {
					seen++
					if m.Text != "" || m.Entities != nil {
						t.Fatalf("deleted message with content %+v", m)
					}
				}
			}
		}
		if seen == 0 {
			t.Fatalf("%s: no deleted message in the fixture", sc)
		}
	}
}
