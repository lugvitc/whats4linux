package gtkui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

var stNow = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

func stMsg(id, sender string, age time.Duration) model.Message {
	return model.Message{ID: id, ChatID: model.StatusBroadcastJID, SenderID: sender, SenderName: "push " + sender,
		At: stNow.Add(-age), Kind: model.KindText, Text: id}
}

func groupIDs(gs []model.StatusGroup) []string {
	var out []string
	for _, g := range gs {
		var ids []string
		for _, m := range g.Updates {
			ids = append(ids, m.ID)
		}
		out = append(out, g.SenderID+":"+strings.Join(ids, ","))
	}
	return out
}

func TestStatusDisplayOrder(t *testing.T) {
	gs := []model.StatusGroup{
		{SenderID: "a", Updates: []model.Message{{ID: "a1"}}, Viewed: []string{"a1"}},
		{SenderID: "b", Updates: []model.Message{{ID: "b1"}, {ID: "b2"}}, Viewed: []string{"b1"}},
		{SenderID: "c", Updates: []model.Message{{ID: "c1"}}},
		{SenderID: "d", Updates: []model.Message{{ID: "d1"}}, Viewed: []string{"d1"}},
	}
	ids := func(groups []model.StatusGroup) []string {
		var out []string
		for _, g := range groups {
			out = append(out, g.SenderID)
		}
		return out
	}
	if got := ids(statusDisplayOrder(gs, nil)); !slices.Equal(got, []string{"b", "c", "a", "d"}) {
		t.Fatalf("sections %v", got)
	}
	if got := ids(statusDisplayOrder(gs, map[string]bool{"b2": true})); !slices.Equal(got, []string{"c", "a", "b", "d"}) {
		t.Fatalf("viewed section %v", got)
	}
	if got := ids(gs); !slices.Equal(got, []string{"a", "b", "c", "d"}) {
		t.Fatalf("input reordered %v", got)
	}
}

func TestMergeStatusEvent(t *testing.T) {
	a1, a2 := stMsg("a1", "a@s.whatsapp.net", 3*time.Hour), stMsg("a2", "a@s.whatsapp.net", 2*time.Hour)
	b1 := stMsg("b1", "b@s.whatsapp.net", time.Hour)
	gs := []model.StatusGroup{
		{SenderID: "b@s.whatsapp.net", Name: "Bea", Updates: []model.Message{b1}, LastAt: b1.At},
		{SenderID: "a@s.whatsapp.net", Name: "Al", Updates: []model.Message{a1, a2}, LastAt: a2.At},
	}
	orig := groupIDs(gs)

	// New sender: a new group first, named by name, else the push name,
	// else the number.
	c1 := stMsg("c1", "c@s.whatsapp.net", 0)
	got := mergeStatusEvent(gs, c1, "Cem", stNow)
	if want := []string{"c@s.whatsapp.net:c1", "b@s.whatsapp.net:b1", "a@s.whatsapp.net:a1,a2"}; !slices.Equal(groupIDs(got), want) {
		t.Fatalf("new sender %v", groupIDs(got))
	}
	if got[0].Name != "Cem" || !got[0].LastAt.Equal(c1.At) {
		t.Fatalf("new group %+v", got[0])
	}
	if g := mergeStatusEvent(gs, c1, "", stNow); g[0].Name != "push c@s.whatsapp.net" {
		t.Fatalf("push name fallback %q", g[0].Name)
	}
	noPush := c1
	noPush.SenderName = "  "
	if g := mergeStatusEvent(gs, noPush, " ", stNow); g[0].Name != "+c" {
		t.Fatalf("number fallback %q", g[0].Name)
	}

	// Existing sender: appended (time order), the group moves first, its
	// name kept.
	a3 := stMsg("a3", "a@s.whatsapp.net", 30*time.Minute)
	got = mergeStatusEvent(gs, a3, "ignored", stNow)
	if want := []string{"a@s.whatsapp.net:a1,a2,a3", "b@s.whatsapp.net:b1"}; !slices.Equal(groupIDs(got), want) {
		t.Fatalf("existing sender %v", groupIDs(got))
	}
	if got[0].Name != "Al" || !got[0].LastAt.Equal(a3.At) {
		t.Fatalf("existing group %+v", got[0])
	}
	// An update older than the newest (late delivery) is sorted in; the
	// group keeps its place and LastAt stays the newest.
	a0 := stMsg("a0", "a@s.whatsapp.net", 4*time.Hour)
	got = mergeStatusEvent(gs, a0, "", stNow)
	if want := []string{"b@s.whatsapp.net:b1", "a@s.whatsapp.net:a0,a1,a2"}; !slices.Equal(groupIDs(got), want) {
		t.Fatalf("late update %v", groupIDs(got))
	}
	if !got[1].LastAt.Equal(a2.At) {
		t.Fatal("LastAt moved back")
	}
	// Newer than its own LastAt but older than the group above: it moves up
	// only to its place by LastAt.
	c := model.StatusGroup{SenderID: "c@s.whatsapp.net", Name: "Cy", Updates: []model.Message{stMsg("c0", "c@s.whatsapp.net", 5*time.Hour)}}
	c.LastAt = c.Updates[0].At
	three := append(slices.Clone(gs), c)
	got = mergeStatusEvent(three, stMsg("c1", "c@s.whatsapp.net", 90*time.Minute), "", stNow)
	if want := []string{"b@s.whatsapp.net:b1", "c@s.whatsapp.net:c0,c1", "a@s.whatsapp.net:a1,a2"}; !slices.Equal(groupIDs(got), want) {
		t.Fatalf("moved up to its place %v", groupIDs(got))
	}
	// A new sender with an old (but live) update goes after newer groups.
	got = mergeStatusEvent(gs, stMsg("d1", "d@s.whatsapp.net", 20*time.Hour), "", stNow)
	if want := []string{"b@s.whatsapp.net:b1", "a@s.whatsapp.net:a1,a2", "d@s.whatsapp.net:d1"}; !slices.Equal(groupIDs(got), want) {
		t.Fatalf("old new sender %v", groupIDs(got))
	}
	// Updates 24 h old or older are dropped (exactly 24 h is gone).
	for _, age := range []time.Duration{view.StatusWindow, view.StatusWindow + time.Hour} {
		if g := mergeStatusEvent(gs, stMsg("old", "a@s.whatsapp.net", age), "", stNow); !slices.Equal(groupIDs(g), orig) {
			t.Fatalf("expired %v: %v", age, groupIDs(g))
		}
	}
	// Same instant: Seq then ID order.
	same := stMsg("a2b", "a@s.whatsapp.net", 2*time.Hour)
	got = mergeStatusEvent(gs, same, "", stNow)
	if want := "a@s.whatsapp.net:a1,a2,a2b"; groupIDs(got)[1] != want {
		t.Fatalf("same instant %v", groupIDs(got))
	}

	// Duplicates (one update announced twice) and updates that are not shown change nothing.
	for name, m := range map[string]model.Message{
		"duplicate":   a1,
		"dup other":   func() model.Message { m := a1; m.SenderID = "b@s.whatsapp.net"; return m }(),
		"own":         func() model.Message { m := c1; m.FromMe = true; return m }(),
		"deleted":     func() model.Message { m := c1; m.Deleted = true; return m }(),
		"kind del":    func() model.Message { m := c1; m.Kind = model.KindDeleted; return m }(),
		"unsupported": func() model.Message { m := c1; m.Kind = model.KindUnsupported; return m }(),
		"pin":         func() model.Message { m := c1; m.Kind = model.KindPinNotice; return m }(),
		"other chat":  func() model.Message { m := c1; m.ChatID = "c@s.whatsapp.net"; return m }(),
		"no sender":   func() model.Message { m := c1; m.SenderID = ""; return m }(),
		"no id":       func() model.Message { m := c1; m.ID = ""; return m }(),
	} {
		if g := mergeStatusEvent(gs, m, "x", stNow); !slices.Equal(groupIDs(g), orig) {
			t.Fatalf("%s: %v", name, groupIDs(g))
		}
	}
	// The input never changes.
	if !slices.Equal(groupIDs(gs), orig) || gs[1].Name != "Al" {
		t.Fatal("input mutated")
	}
	// Empty list.
	if g := mergeStatusEvent(nil, c1, "", stNow); len(g) != 1 || g[0].SenderID != c1.SenderID {
		t.Fatalf("nil list %v", groupIDs(g))
	}
}

func TestRemoveStatusUpdates(t *testing.T) {
	a1, a2 := stMsg("a1", "a", 3*time.Hour), stMsg("a2", "a", 2*time.Hour)
	b1 := stMsg("b1", "b", time.Hour)
	gs := []model.StatusGroup{
		{SenderID: "b", Updates: []model.Message{b1}, LastAt: b1.At},
		{SenderID: "a", Updates: []model.Message{a1, a2}, LastAt: a2.At},
	}
	got, changed := removeStatusUpdates(gs, []string{"a2", "b1", "zz"})
	if !changed || !slices.Equal(groupIDs(got), []string{"a:a1"}) || !got[0].LastAt.Equal(a1.At) {
		t.Fatalf("removed %v %v", groupIDs(got), changed)
	}
	if len(gs) != 2 || len(gs[1].Updates) != 2 {
		t.Fatal("input mutated")
	}
	if g, changed := removeStatusUpdates(gs, []string{"nope"}); changed || len(g) != 2 {
		t.Fatal("unknown id changed the list")
	}
	if _, changed := removeStatusUpdates(gs, nil); changed {
		t.Fatal("no ids")
	}
}

func TestStatusEventMessage(t *testing.T) {
	m := stMsg("x", "a", 0)
	cases := []struct {
		ev   model.Event
		want bool
	}{
		{model.Event{Type: model.EventStatusUpdate, ChatID: model.StatusBroadcastJID, Message: &m}, true},
		{model.Event{Type: model.EventStatusUpdate, Message: &m}, true}, // ChatID from the message
		// A plain new message is not a status update: it skips the
		// backend's blocklist filter.
		{model.Event{Type: model.EventNewMessage, ChatID: model.StatusBroadcastJID, Message: &m}, false},
		{model.Event{Type: model.EventNewMessage, ChatID: "a@s.whatsapp.net", Message: &m}, false},
		{model.Event{Type: model.EventStatusUpdate, ChatID: model.StatusBroadcastJID}, false},
		{model.Event{Type: model.EventChatUpdate, ChatID: model.StatusBroadcastJID, Message: &m}, false},
	}
	for i, c := range cases {
		got, ok := statusEventMessage(c.ev)
		if ok != c.want || (ok && got.ID != "x") {
			t.Errorf("%d: %v %v", i, got.ID, ok)
		}
	}
	other := m
	other.ChatID = "x@s.whatsapp.net"
	if _, ok := statusEventMessage(model.Event{Type: model.EventStatusUpdate, ChatID: model.StatusBroadcastJID, Message: &other}); ok {
		t.Fatal("message of another chat")
	}
}

func TestStatusDisplayName(t *testing.T) {
	cases := []struct{ jid, name, push, want string }{
		{"919800050301@s.whatsapp.net", "Maya", "m", "Maya"},
		{"919800050301@s.whatsapp.net", "", "push", "push"},
		{"919800050301@s.whatsapp.net", " ", "\t", "+919800050301"},
		{"919800050301:12@s.whatsapp.net", "", "", "+919800050301"},
		{"lid123@lid", "", "", "+lid123"},
		{"", "", "", ""},
		{"@s.whatsapp.net", "", "", ""},
		{"x", "bad\xffname", "", "bad�name"},
		{"x", "two\nlines", "", "two lines"},
	}
	for _, c := range cases {
		if got := statusDisplayName(c.jid, c.name, c.push); got != c.want {
			t.Errorf("%q %q %q → %q, want %q", c.jid, c.name, c.push, got, c.want)
		}
	}
}

func TestStoryCaption(t *testing.T) {
	text, ents := textfmt.Parse("Stockholm is *cold* @919800050301", []string{"919800050301@s.whatsapp.net"})
	m := model.Message{Kind: model.KindText, Text: text, Entities: ents}
	got, spans := storyCaption(m, func(jid string) (string, bool) { return "Maya", jid == "919800050301@s.whatsapp.net" })
	if got != "Stockholm is cold @Maya" || len(spans) == 0 {
		t.Fatalf("caption %q %v", got, spans)
	}
	if got, _ := storyCaption(m, nil); !strings.Contains(got, "@919800050301") {
		t.Fatalf("nil names %q", got)
	}
	if got, spans := storyCaption(model.Message{Kind: model.KindImage}, nil); got != "" || spans != nil {
		t.Fatal("no caption")
	}
	if got, _ := storyCaption(model.Message{Kind: model.KindImage, Text: "x", Deleted: true}, nil); got != "" {
		t.Fatalf("deleted %q", got)
	}
}

func TestStoryZone(t *testing.T) {
	cases := []struct {
		x, w float64
		want int
	}{
		{0, 300, -1}, {99.9, 300, -1}, {100, 300, 0}, {199.9, 300, 0}, {200, 300, 1}, {300, 300, 1},
		{-5, 300, -1}, {500, 300, 1}, {10, 0, 0}, {10, -1, 0},
	}
	for _, c := range cases {
		if got := storyZone(c.x, c.w); got != c.want {
			t.Errorf("x %v w %v → %d, want %d", c.x, c.w, got, c.want)
		}
	}
}

func TestStoryBarLayout(t *testing.T) {
	segs := storyBarLayout(3, 308, 4)
	if len(segs) != 3 || segs[0] != (barSeg{0, 100}) || segs[1] != (barSeg{104, 100}) || segs[2] != (barSeg{208, 100}) {
		t.Fatalf("layout %v", segs)
	}
	if s := storyBarLayout(1, 50, 4); len(s) != 1 || s[0] != (barSeg{0, 50}) {
		t.Fatalf("single %v", s)
	}
	// Too narrow for the gaps: segments never go negative.
	for _, s := range storyBarLayout(10, 20, 4) {
		if s.w < 0 {
			t.Fatalf("negative width %v", s)
		}
	}
	if storyBarLayout(0, 100, 4) != nil || storyBarLayout(-1, 100, 4) != nil || storyBarLayout(3, 0, 4) != nil {
		t.Fatal("empty layouts")
	}
	if s := storyBarLayout(500, 1000, 4); len(s) != 500 {
		t.Fatal("many segments")
	}
}

func TestStatusKeyAction(t *testing.T) {
	_ = view.StoryDuration
	for key, want := range map[string]storyKey{
		"Escape": storyKeyClose, "Left": storyKeyPrev, "Right": storyKeyNext, "space": storyKeyPause,
		"KP_Left": storyKeyPrev, "KP_Right": storyKeyNext, "a": storyKeyNone, "": storyKeyNone,
	} {
		if got := storyKeyFor(key); got != want {
			t.Errorf("%q → %d, want %d", key, got, want)
		}
	}
}

func TestStatusShotIDsMatchFake(t *testing.T) {
	if shotStatusText != fake.M5StatusIDs[0] || shotStatusImage != fake.M5StatusIDs[1] {
		t.Fatal("status screenshot senders out of step with fake.M5StatusIDs")
	}
	g, ok := statusGroupOf([]model.StatusGroup{{SenderID: "a"}, {SenderID: "b"}}, "b")
	if !ok || g.SenderID != "b" {
		t.Fatal("statusGroupOf")
	}
	if _, ok := statusGroupOf(nil, "b"); ok {
		t.Fatal("found in nil")
	}
}

func TestStatusModelEdges(t *testing.T) {
	// A status event without any chat ID is a status update.
	m := stMsg("x", "a", 0)
	m.ChatID = ""
	if got, ok := statusEventMessage(model.Event{Type: model.EventStatusUpdate, Message: &m}); !ok || got.ChatID != model.StatusBroadcastJID {
		t.Fatalf("no chat id: %v %q", ok, got.ChatID)
	}
	// Removing one of three keeps LastAt at the newest remaining.
	a1, a2, a3 := stMsg("a1", "a", 3*time.Hour), stMsg("a2", "a", time.Hour), stMsg("a3", "a", 2*time.Hour)
	gs := []model.StatusGroup{{SenderID: "a", Updates: []model.Message{a1, a2, a3}, LastAt: a2.At}}
	got, changed := removeStatusUpdates(gs, []string{"a1"})
	if !changed || !got[0].LastAt.Equal(a2.At) || len(got[0].Updates) != 2 {
		t.Fatalf("LastAt %v", got[0].LastAt)
	}
}

func TestStatusViewersSkipDeliveredOnly(t *testing.T) {
	now := time.Now()
	rs := statusViewers(model.MessageInfo{Recipients: []model.RecipientStatus{
		{JID: "a", DeliveredAt: now},
		{JID: "b", ReadAt: now},
		{JID: "c", PlayedAt: now},
	}})
	if len(rs) != 2 || rs[0].JID != "b" || rs[1].JID != "c" {
		t.Fatalf("viewers: %+v", rs)
	}
}
