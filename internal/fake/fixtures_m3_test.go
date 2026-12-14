package fake

import (
	"reflect"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func TestM3FixturesDeterministic(t *testing.T) {
	dir := t.TempDir() // media paths are part of the fixtures
	snap := func() map[string]any {
		b := newTB(t, Options{Scenario: "m3", Seed: 1, MediaDir: dir, StatusStep: 5 * time.Millisecond})
		chats, _ := b.ListChats(bg)
		out := map[string]any{"chats": chats}
		for _, id := range []string{M3DirectID, M3GroupID, M3MarkedUnreadID} {
			out[id] = allMessages(t, b, id)
		}
		out["members"], _ = b.GroupMembers(bg, M3GroupID)
		info, _ := b.MessageInfoOf(bg, M3GroupID, M3MsgReceipts)
		out["info"] = info
		return out
	}
	if a, c := snap(), snap(); !reflect.DeepEqual(a, c) {
		t.Fatal("m3 fixtures differ between builds")
	}
}

func TestM3ExtraFixtures(t *testing.T) {
	b := newMB(t, "m3")
	chats, _ := b.ListChats(bg)
	mu := chatByID(t, chats, M3MarkedUnreadID)
	if !mu.MarkedUnread || mu.Unread != 0 || mu.Kind != model.ChatDirect {
		t.Fatalf("marked unread chat %+v", mu)
	}
	if g := chatByID(t, chats, M3GroupID); g.Unread != 2 || g.LastKind == model.KindPinNotice {
		t.Fatalf("group %+v", g)
	}
	n := msgOf(t, b, M3GroupID, M3MsgPinNotice)
	if n.Kind != model.KindPinNotice || n.ReplyToID != M3MsgPinnedB || n.Text != "" || n.Quote != nil || !n.FromMe {
		t.Fatalf("notice %+v", n)
	}
	mem, _ := b.GroupMembers(bg, M3GroupID)
	var lid *model.Member
	for i := range mem {
		if mem[i].JID == M3LIDMemberJID {
			lid = &mem[i]
		}
	}
	if lid == nil || lid.Name != "" || lid.Phone != "" || len(mem) != 8 {
		t.Fatalf("lid member %+v of %d", lid, len(mem))
	}
	if o := msgOf(t, b, M3GroupID, M3MsgOwnOtherGroup); o.FromMe || time.Since(o.At) < 0 {
		t.Fatalf("other %+v", o)
	}
	if r := msgOf(t, b, M3DirectID, M3MsgReceiptsDirect); !r.FromMe || r.Status != model.StatusRead {
		t.Fatalf("direct receipts %+v", r)
	}
	// the new messages keep every chat sorted and consistent with its summary
	for _, id := range []string{M3DirectID, M3GroupID, M3MarkedUnreadID} {
		msgs := allMessages(t, b, id)
		for i := 1; i < len(msgs); i++ {
			if !model.CursorOf(msgs[i-1]).Before(model.CursorOf(msgs[i])) {
				t.Errorf("%s unsorted at %d", id, i)
			}
		}
	}
}

func TestMarkRead_ClearsMarkedUnread(t *testing.T) {
	b := newMB(t, "m3")
	if err := b.MarkRead(bg, M3MarkedUnreadID, nil); err != nil {
		t.Fatal(err)
	}
	chats, _ := b.ListChats(bg)
	if chatByID(t, chats, M3MarkedUnreadID).MarkedUnread {
		t.Fatal("mark kept")
	}
}

func TestRevokeWindowMatchesView(t *testing.T) {
	if revokeWindow != view.RevokeWindow {
		t.Fatalf("revokeWindow = %v, view = %v", revokeWindow, view.RevokeWindow)
	}
}

func TestDefaultScenarioHasNoM3Fixtures(t *testing.T) {
	b := newMB(t, "default")
	chats, _ := b.ListChats(bg)
	for _, id := range []string{M3DirectID, M3GroupID, M3MarkedUnreadID} {
		for _, c := range chats {
			if c.ID == id {
				t.Fatalf("default scenario has %s", id)
			}
		}
	}
	if _, err := b.MessageInfoOf(bg, M3GroupID, M3MsgReceipts); err == nil {
		t.Fatal("m3 message in default")
	}
}
