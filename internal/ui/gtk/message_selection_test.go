package gtkui

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func TestMessageRange(t *testing.T) {
	a, b, c, d, e := model.Message{ID: "a"}, model.Message{ID: "b"}, model.Message{ID: "c"}, model.Message{ID: "d"}, model.Message{ID: "e"}
	rows := []view.Row{{Msg: &a}, {Kind: view.RowSeparator}, {Msg: &b, Album: []model.Message{b, c}}, {Msg: &model.Message{ID: "gone", Deleted: true}}, {Msg: &d}, {Msg: &e}}
	base := map[string]bool{"e": true}
	for _, tc := range []struct {
		from, to, want string
		add            bool
	}{
		{"d", "a", "abcde", true}, {"d", "c", "bcde", true}, {"d", "d", "de", true}, {"e", "b", "", false}, {"b", "b", "bce", true}, {"old", "a", "ae", true},
	} {
		got := messageRange(rows, base, tc.from, tc.to, tc.add)
		want := map[string]bool{}
		for _, id := range tc.want {
			want[string(id)] = true
		}
		if !maps.Equal(got, want) {
			t.Errorf("%s to %s = %v, want %v", tc.from, tc.to, got, want)
		}
	}
	if len(base) != 1 || !base["e"] {
		t.Fatal("drag changed the starting selection")
	}
	if any, all := rowSelection(rows[2], map[string]bool{"c": true}); !any || all {
		t.Fatal("partial album is not indeterminate")
	}
}

func TestRecipientRange(t *testing.T) {
	rows := []model.Chat{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}}
	base := []string{"x", "c"}
	for _, tc := range []struct {
		from, to, limit int
		want            []string
	}{
		{0, 3, 3, []string{"x", "c", "a"}}, {3, 0, 5, []string{"x", "c", "d", "b", "a"}}, {2, 0, 5, []string{"x"}}, {0, 0, 5, []string{"x", "c", "a"}},
	} {
		if got := recipientRange(rows, base, tc.from, tc.to, tc.limit); !slices.Equal(got, tc.want) {
			t.Errorf("got %v want %v", got, tc.want)
		}
	}
	if got := recipientRange(rows, nil, 2, 0, 1); !slices.Equal(got, []string{"c"}) {
		t.Fatal(got)
	}
}

func TestForwardPhoneAndContacts(t *testing.T) {
	rows, phones := withForwardContacts([]model.Chat{{ID: "11@s.whatsapp.net", Kind: model.ChatDirect}}, []model.Contact{{JID: "11@s.whatsapp.net"}, {JID: "other@lid", Phone: "+1 555-1234", FullName: "Ada"}})
	if len(rows) != 2 || rows[1].Name != "Ada" {
		t.Fatalf("contacts %+v", rows)
	}
	if got := searchForwardChats(rows, phones, "(555) 12-34"); len(got) != 1 || got[0].ID != "other@lid" {
		t.Fatalf("number search %+v", got)
	}
}

type forwardBatchProbe struct{ ids []string }

func (p *forwardBatchProbe) ForwardMessage(_ context.Context, chat, id string, to []string) ([]model.Message, error) {
	p.ids = append(p.ids, id)
	if id == "second" {
		return nil, model.ErrExpired
	}
	return []model.Message{{ID: "copy", ChatID: to[0]}}, nil
}

func TestForwardBatchStopsAtError(t *testing.T) {
	p := &forwardBatchProbe{}
	d := &forwardDialog{batch: []model.Message{{ID: "first"}, {ID: "second"}, {ID: "third"}}}
	n, err := d.sendForwardBatch(context.Background(), p, []string{"dst"})
	if n != 1 || !errors.Is(err, model.ErrExpired) || !slices.Equal(p.ids, []string{"first", "second"}) {
		t.Fatalf("%d %v %v", n, err, p.ids)
	}
}
