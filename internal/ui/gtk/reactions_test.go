package gtkui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Pure helpers of the reactions pill, reactor list and live events (M3
// Task 9). Race-safe: no widgets.

const (
	rtSelf  = "me@s.whatsapp.net"
	rtAlice = "alice@s.whatsapp.net"
	rtBob   = "bob@s.whatsapp.net"
	rtCy    = "cy@s.whatsapp.net"
	rtLID   = "123456789@lid"
)

func rset(items ...model.Reaction) *model.ReactionSet { return &model.ReactionSet{Items: items} }

func rr(sender, emoji string) model.Reaction { return model.Reaction{SenderID: sender, Emoji: emoji} }

func mine(sender, emoji string) model.Reaction {
	return model.Reaction{SenderID: sender, Emoji: emoji, FromMe: true}
}

func TestReactorLabel(t *testing.T) {
	for _, c := range []struct {
		jid   string
		self  bool
		name  string
		known bool
		want  string
	}{
		{rtSelf, true, "Me", true, "You"},
		{rtSelf, true, "", false, "You"},
		{rtAlice, false, "Alice", true, "Alice"},
		{rtAlice, false, "  Alice\nSmith  ", true, "Alice Smith"}, // one line
		{rtAlice, false, "", true, "+alice"},                      // known but empty
		{rtAlice, false, "Alice", false, "+alice"},                // not known: fallback
		{"919800030001:12@s.whatsapp.net", false, "", false, "+919800030001"},
		{rtLID, false, "", false, "~123456789"},
		{"", false, "", false, "Unknown"},
		{"@s.whatsapp.net", false, "", false, "Unknown"},
	} {
		if got := reactorLabel(c.jid, c.self, c.name, c.known); got != c.want {
			t.Errorf("reactorLabel(%q, %v, %q, %v) = %q, want %q", c.jid, c.self, c.name, c.known, got, c.want)
		}
	}
}

func TestDetailsMaxHeight(t *testing.T) {
	for _, c := range []struct{ h, want int }{
		{-1, detailsFallbackHeight}, {0, detailsFallbackHeight},
		{100, detailsMinHeight}, {200, detailsMinHeight},
		{750, 450}, {800, 480}, {1001, 600}, {4000, 2400},
	} {
		if got := detailsMaxHeight(c.h); got != c.want {
			t.Errorf("detailsMaxHeight(%d) = %d, want %d", c.h, got, c.want)
		}
	}
}

func TestPillGroups(t *testing.T) {
	if pillGroups(nil) != nil || pillGroups(&model.ReactionSet{}) != nil {
		t.Fatal("empty set has groups")
	}
	// FE0F variants are one group (first form kept); tones stay apart;
	// sorted by count, ties in first-appearance order.
	set := rset(rr(rtAlice, "❤"), rr(rtBob, "👍🏽"), mine(rtSelf, "❤️"), rr(rtCy, "👍"), rr("d@s.whatsapp.net", "😂"),
		rr("e@s.whatsapp.net", "😂"), rr("f@s.whatsapp.net", "😂"))
	before := slices.Clone(set.Items)
	gs := pillGroups(set)
	var got []string
	for _, g := range gs {
		got = append(got, g.Emoji+":"+strings.Join(g.Senders, ","))
	}
	want := []string{
		"😂:d@s.whatsapp.net,e@s.whatsapp.net,f@s.whatsapp.net",
		"❤:" + rtAlice + "," + rtSelf,
		"👍🏽:" + rtBob,
		"👍:" + rtCy,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("groups %v, want %v", got, want)
	}
	if !gs[1].Mine || gs[0].Mine || gs[2].Mine {
		t.Fatal("mine flag")
	}
	if !slices.Equal(set.Items, before) {
		t.Fatal("input mutated")
	}
	// Malformed emojis (invalid UTF-8, oversized) never reach the pill.
	big := strings.Repeat("😀", 20) // 80 bytes
	gs = pillGroups(rset(rr(rtAlice, "\xff\xfe"), rr(rtBob, big), rr(rtCy, "👍")))
	if len(gs) != 1 || gs[0].Emoji != "👍" {
		t.Fatalf("malformed kept: %v", gs)
	}
	if pillGroups(rset(rr(rtAlice, "\xff"))) != nil {
		t.Fatal("all malformed gives groups")
	}
}

func TestPillItems(t *testing.T) {
	mk := func(n int) []view.ReactionGroup {
		var gs []view.ReactionGroup
		for i := 0; i < n; i++ {
			senders := []string{rtAlice}
			if i == 0 {
				senders = append(senders, rtBob)
			}
			gs = append(gs, view.ReactionGroup{Emoji: string(rune('😀' + i)), Senders: senders})
		}
		return gs
	}
	if l, more := pillItems(nil); len(l) != 0 || more != 0 {
		t.Fatal("empty")
	}
	l, more := pillItems(mk(1))
	if !slices.Equal(l, []string{"😀 2"}) || more != 0 {
		t.Fatalf("one group: %v %d", l, more)
	}
	l, more = pillItems(mk(pillMaxKinds))
	if len(l) != pillMaxKinds || more != 0 {
		t.Fatalf("max groups: %v %d", l, more)
	}
	l, more = pillItems(mk(pillMaxKinds + 1))
	if len(l) != pillMaxKinds-1 || more != 2 || l[0] != "😀 2" {
		t.Fatalf("overflow: %v +%d", l, more)
	}
	l, more = pillItems(mk(60))
	if len(l) != pillMaxKinds-1 || more != 60-(pillMaxKinds-1) {
		t.Fatalf("many kinds: %v +%d", l, more)
	}
	if moreLabel(0) != "" || moreLabel(3) != "+3" {
		t.Fatal("moreLabel")
	}
}

func TestPillAccessibleLabel(t *testing.T) {
	if got := pillAccessibleLabel(nil); got != "" {
		t.Fatalf("empty: %q", got)
	}
	gs := pillGroups(rset(rr(rtAlice, "👍"), rr(rtBob, "❤️"), mine(rtSelf, "👍")))
	if got, want := pillAccessibleLabel(gs), "3 reactions: 👍 2, ❤️ 1"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got, want := pillAccessibleLabel(pillGroups(rset(rr(rtAlice, "👍")))), "1 reaction: 👍 1"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestReactionsSameValue(t *testing.T) {
	a := rset(rr(rtAlice, "👍"), mine(rtSelf, "❤️"))
	for _, c := range []struct {
		name string
		x, y *model.ReactionSet
		want bool
	}{
		{"nil nil", nil, nil, true},
		{"nil empty", nil, &model.ReactionSet{}, true},
		{"same pointer", a, a, true},
		{"equal copy", a, rset(rr(rtAlice, "👍"), mine(rtSelf, "❤️")), true},
		{"own JID form differs", a, rset(rr(rtAlice, "👍"), mine(rtLID, "❤️")), true},
		{"other JID differs", a, rset(rr(rtBob, "👍"), mine(rtSelf, "❤️")), false},
		{"emoji differs", a, rset(rr(rtAlice, "👍"), mine(rtSelf, "😂")), false},
		{"fromMe differs", a, rset(rr(rtAlice, "👍"), rr(rtSelf, "❤️")), false},
		{"order differs", a, rset(mine(rtSelf, "❤️"), rr(rtAlice, "👍")), false},
		{"length differs", a, rset(rr(rtAlice, "👍")), false},
	} {
		if got := reactionsSameValue(c.x, c.y); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestIsSelfReactor(t *testing.T) {
	set := rset(rr(rtAlice, "👍"), mine(rtLID, "❤️"))
	for _, c := range []struct {
		sender, self string
		aliases      []string
		set          *model.ReactionSet
		want         bool
	}{
		{rtSelf, rtSelf, nil, nil, true},
		{"me:7@s.whatsapp.net", rtSelf, nil, nil, true}, // device suffix
		{rtLID, rtSelf, nil, set, true},                 // our entry's JID form
		{rtLID, rtSelf, []string{rtLID}, nil, true},     // learned alias
		{rtAlice, rtSelf, nil, set, false},
		{rtAlice, "", nil, nil, false},
		{"", rtSelf, nil, set, false},
	} {
		var aliases func() []string
		if c.aliases != nil {
			aliases = func() []string { return c.aliases }
		}
		if got := isSelfReactor(c.sender, c.self, aliases, c.set); got != c.want {
			t.Errorf("isSelfReactor(%q, %q, %v) = %v", c.sender, c.self, c.aliases, got)
		}
	}
}

func TestSelfAliases(t *testing.T) {
	msgs := []model.Message{
		{ID: "1", FromMe: true, SenderID: rtLID},
		{ID: "2", FromMe: false, SenderID: rtAlice},
		{ID: "3", FromMe: true, SenderID: rtSelf},
		{ID: "4", FromMe: true, SenderID: rtLID},
		{ID: "5", Reactions: rset(mine("555@lid", "👍"), rr(rtBob, "😂"))},
		{ID: "6", FromMe: true},
	}
	got := selfAliases(msgs)
	if !slices.Equal(got, []string{rtLID, rtSelf, "555@lid"}) {
		t.Fatalf("aliases %v", got)
	}
	if selfAliases(nil) != nil {
		t.Fatal("nil window")
	}
	var many []model.Message
	for i := 0; i < 100; i++ {
		many = append(many, model.Message{FromMe: true, SenderID: string(rune('a'+i%26)) + string(rune('a'+i/26)) + "@lid"})
	}
	if n := len(selfAliases(many)); n != maxSelfAliases {
		t.Fatalf("aliases not bounded: %d", n)
	}
}

func TestApplyReactionEvent(t *testing.T) {
	opt := rset(rr(rtAlice, "👍"), mine(rtSelf, "❤️"))
	// Own echo in another JID form after the optimistic set: no change.
	next, changed := applyReactionEvent(opt, rtLID, "❤️", true)
	if changed || next != opt {
		t.Fatal("own echo changed the set")
	}
	// Same echo in the same form.
	if _, changed := applyReactionEvent(opt, rtSelf, "❤️", true); changed {
		t.Fatal("identical echo changed the set")
	}
	// Add, replace, remove.
	next, changed = applyReactionEvent(opt, rtBob, "😂", false)
	if !changed || len(next.Items) != 3 || len(opt.Items) != 2 {
		t.Fatalf("add: %v", next)
	}
	next, changed = applyReactionEvent(next, rtAlice, "🙏", false)
	if !changed || next.Items[0].Emoji != "🙏" {
		t.Fatalf("replace: %v", next)
	}
	next, changed = applyReactionEvent(rset(rr(rtAlice, "👍")), rtAlice, "", false)
	if !changed || next == nil || len(next.Items) != 0 {
		t.Fatalf("remove last: %v", next)
	}
	// Removing an absent reaction, an empty sender.
	if _, changed := applyReactionEvent(opt, rtCy, "", false); changed {
		t.Fatal("absent removal changed")
	}
	if _, changed := applyReactionEvent(opt, "", "👍", false); changed {
		t.Fatal("empty sender changed")
	}
	// Malformed emoji from the network is ignored.
	if _, changed := applyReactionEvent(opt, rtBob, "\xff", false); changed {
		t.Fatal("invalid UTF-8 applied")
	}
	if _, changed := applyReactionEvent(opt, rtBob, strings.Repeat("a", maxReactionBytes+1), false); changed {
		t.Fatal("oversized emoji applied")
	}
	// Own removal echo when another JID form is stored.
	next, changed = applyReactionEvent(opt, rtLID, "", true)
	if !changed || len(next.Items) != 1 || next.Items[0].SenderID != rtAlice {
		t.Fatalf("own removal: %v", next)
	}
}

func TestReactionClock(t *testing.T) {
	var c reactionClock
	t0 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	k := reactionClockKey("c", "m", "bob:3@s.whatsapp.net")
	if k != reactionClockKey("c", "m", rtBob) {
		t.Fatal("device suffix not folded")
	}
	if !c.admit(k, time.Time{}) {
		t.Fatal("zero time refused")
	}
	if !c.admit(k, t0) || !c.admit(k, t0.Add(time.Second)) {
		t.Fatal("newer refused")
	}
	if c.admit(k, t0) {
		t.Fatal("older admitted")
	}
	if !c.admit(k, t0.Add(time.Second)) {
		t.Fatal("same time refused")
	}
	if !c.admit(k, time.Time{}) {
		t.Fatal("zero time after a stamped one refused")
	}
	// Other keys are independent; the map stays bounded.
	for i := 0; i < reactionClockMax+10; i++ {
		c.admit(reactionClockKey("c", string(rune(i)), rtBob), t0)
	}
	if len(c.at) > reactionClockMax {
		t.Fatalf("clock grew to %d", len(c.at))
	}
	c.reset()
	if len(c.at) != 0 || !c.admit(k, t0) {
		t.Fatal("reset")
	}
}

func TestReactorItems(t *testing.T) {
	if reactorItems(nil) != nil {
		t.Fatal("nil set")
	}
	set := rset(rr(rtAlice, "👍"), rr(rtBob, "❤️"), mine(rtSelf, "👍"), rr(rtCy, "👍"))
	items := reactorItems(set)
	var got []string
	for _, it := range items {
		if it.header {
			got = append(got, "H"+it.emoji+string(rune('0'+it.count)))
		} else {
			s := it.jid
			if it.self {
				s = "self"
			}
			got = append(got, s)
		}
	}
	want := []string{"H👍3", "self", rtAlice, rtCy, "H❤️1", rtBob}
	if !slices.Equal(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	keys := map[string]bool{}
	for _, it := range items {
		if keys[it.key()] {
			t.Fatalf("duplicate key %q", it.key())
		}
		keys[it.key()] = true
	}
	// An optimistic own entry without a JID yet is still listed.
	items = reactorItems(rset(mine("", "👍")))
	if len(items) != 2 || !items[1].self {
		t.Fatalf("self without JID: %v", items)
	}
	// 1500 reactors: one header plus every reactor.
	var many []model.Reaction
	for i := 0; i < 1500; i++ {
		many = append(many, rr(strings.Repeat("1", 1+i%7)+string(rune('a'+i%26))+string(rune('a'+i/26%26))+string(rune('a'+i/676))+"@s.whatsapp.net", "🔥"))
	}
	if n := len(reactorItems(rset(many...))); n != 1501 {
		t.Fatalf("large group: %d items", n)
	}
}

func TestSpliceRange(t *testing.T) {
	it := func(keys ...string) []reactorItem {
		var out []reactorItem
		for _, k := range keys {
			out = append(out, reactorItem{jid: k, emoji: "👍"})
		}
		return out
	}
	for _, c := range []struct {
		name            string
		old, new        []reactorItem
		pos, rem, added int
	}{
		{"same", it("a", "b"), it("a", "b"), 2, 0, 0},
		{"empty to some", nil, it("a"), 0, 0, 1},
		{"some to empty", it("a", "b"), nil, 0, 2, 0},
		{"insert middle", it("a", "c"), it("a", "b", "c"), 1, 0, 1},
		{"remove middle", it("a", "b", "c"), it("a", "c"), 1, 1, 0},
		{"replace end", it("a", "b"), it("a", "x"), 1, 1, 1},
		{"append", it("a"), it("a", "b"), 1, 0, 1},
		{"prepend", it("b"), it("a", "b"), 0, 0, 1},
		{"repeated", it("a", "a"), it("a", "a", "a"), 2, 0, 1},
	} {
		pos, rem, added := spliceRange(c.old, c.new)
		if pos != c.pos || rem != c.rem || added != c.added {
			t.Errorf("%s: got (%d,%d,%d), want (%d,%d,%d)", c.name, pos, rem, added, c.pos, c.rem, c.added)
		}
	}
	// A header whose count changed is replaced (with what follows up to
	// the common tail).
	old := []reactorItem{{header: true, emoji: "👍", count: 1}, {jid: "a", emoji: "👍"}, {header: true, emoji: "😂", count: 1}}
	nw := []reactorItem{{header: true, emoji: "👍", count: 2}, {jid: "a", emoji: "👍"}, {jid: "b", emoji: "👍"}, {header: true, emoji: "😂", count: 1}}
	if pos, rem, added := spliceRange(old, nw); pos != 0 || rem != 2 || added != 3 {
		t.Fatalf("header count: (%d,%d,%d)", pos, rem, added)
	}
}

func TestDetailsText(t *testing.T) {
	if got := detailsText(model.Message{Text: "hello\nworld"}); got != "hello world" {
		t.Fatalf("text: %q", got)
	}
	if got := detailsText(model.Message{Kind: model.KindImage}); got != "📷 Photo" {
		t.Fatalf("photo: %q", got)
	}
	long := strings.Repeat("x", 10000)
	if got := detailsText(model.Message{Text: long}); len(got) > detailsTextMax+len("…") {
		t.Fatalf("long text not capped: %d", len(got))
	}
	if got := detailsText(model.Message{Text: "a\xffb"}); !strings.Contains(got, "a") || strings.Contains(got, "\xff") {
		t.Fatalf("invalid UTF-8: %q", got)
	}
}

func TestReactorA11yLabels(t *testing.T) {
	if got := reactorRowA11y(reactorItem{jid: rtAlice, emoji: "👍"}, "Alice", false); got != "Alice reacted with 👍" {
		t.Fatalf("other: %q", got)
	}
	if got := reactorRowA11y(reactorItem{self: true, emoji: "👍"}, "You", true); got != "You reacted with 👍. Activate to remove" {
		t.Fatalf("self removable: %q", got)
	}
	if got := reactorRowA11y(reactorItem{self: true, emoji: "👍"}, "You", false); got != "You reacted with 👍" {
		t.Fatalf("self fixed: %q", got)
	}
	if got := reactorRowA11y(reactorItem{header: true, emoji: "👍", count: 2}, "", false); got != "👍 2 reactions" {
		t.Fatalf("header: %q", got)
	}
	if got := reactorRowA11y(reactorItem{header: true, emoji: "👍", count: 1}, "", false); got != "👍 1 reaction" {
		t.Fatalf("header one: %q", got)
	}
}

func TestPillCountStart(t *testing.T) {
	for _, c := range []struct {
		item string
		want int
	}{
		{"👍", -1}, {"👍 2", 5}, {"❤️ 12", 7}, {"", -1}, {" 2", -1}, {"👍 ", -1},
	} {
		if got := pillCountStart(c.item); got != c.want {
			t.Errorf("pillCountStart(%q) = %d, want %d", c.item, got, c.want)
		}
	}
}

func TestReactorItemKeyNoNUL(t *testing.T) {
	for _, it := range []reactorItem{{header: true, emoji: "👍"}, {self: true, emoji: "👍"}, {jid: rtAlice, emoji: "👍"}} {
		if strings.ContainsRune(it.key(), 0) {
			t.Fatalf("key %q holds NUL (GtkStringList truncates it)", it.key())
		}
	}
}

func TestDetailsOffset(t *testing.T) {
	for _, c := range []struct {
		w      int
		fromMe bool
		want   int
	}{
		{0, false, 0}, {-3, true, 0}, {detailsWidth, false, 0}, {500, true, 0},
		{100, false, 110}, {100, true, -110}, {41, false, 139},
	} {
		if got := detailsOffset(c.w, c.fromMe); got != c.want {
			t.Errorf("detailsOffset(%d, %v) = %d, want %d", c.w, c.fromMe, got, c.want)
		}
	}
}

func TestDetailsHeight(t *testing.T) {
	base := detailsHeaderHeight + detailsListPadding
	if got := detailsHeight(nil, 1000); got != base {
		t.Fatalf("empty: %d", got)
	}
	items := reactorItems(rset(rr(rtAlice, "👍"), rr(rtBob, "👍"), rr(rtCy, "😂")))
	want := base + 2*detailsGroupRowHeight + 3*detailsPersonHeight
	if got := detailsHeight(items, 1000); got != want {
		t.Fatalf("got %d, want %d", got, want)
	}
	if got := detailsHeight(items, 100); got != 100 {
		t.Fatalf("not capped: %d", got)
	}
	var many []model.Reaction
	for i := 0; i < 5000; i++ {
		many = append(many, rr(strings.Repeat("9", i%9+1)+string(rune('a'+i%26))+string(rune('a'+i/26%26))+string(rune('a'+i/676))+"@s.whatsapp.net", "👍"))
	}
	if got := detailsHeight(reactorItems(rset(many...)), 480); got != 480 {
		t.Fatalf("large not capped: %d", got)
	}
}

func TestDetailsPosition(t *testing.T) {
	const top, bottom = gtk.PosTop, gtk.PosBottom
	for _, c := range []struct {
		y, h, winH, popH int
		want             gtk.PositionType
		room             int
	}{
		{100, 24, 800, 400, bottom, 668}, // fits below
		{600, 24, 800, 400, top, 592},    // not below, more room above
		{300, 24, 800, 480, bottom, 468}, // fits neither: below has more room
		{500, 24, 800, 480, top, 492},    // fits neither: above has more room
		{600, 24, 0, 400, bottom, 0},     // window height unknown
		{700, 24, 800, 50, bottom, 68},   // small list fits below
		{0, 24, 100, 400, bottom, 68},    // tiny window: below beats above
		{-50, 24, 800, 400, bottom, 818}, // pill scrolled off the top
		{2000, 24, 800, 400, top, 1992},  // pill below the window
		{790, 24, 800, 10, top, 782},     // pill at the bottom edge: above
		{-40, 900, 800, 10, top, 0},      // taller than the window: room clamps to 0
		{-40, 2000, 800, 10, top, 0},
	} {
		got, room := detailsPosition(c.y, c.h, c.winH, c.popH)
		if got != c.want || room != c.room {
			t.Errorf("detailsPosition(%d,%d,%d,%d) = %v/%d, want %v/%d", c.y, c.h, c.winH, c.popH, got, room, c.want, c.room)
		}
	}
}

func TestDetailsListCap(t *testing.T) {
	chrome := detailsHeaderHeight + detailsListPadding
	for _, c := range []struct{ maxH, room, want int }{
		{480, 0, 480 - chrome},
		{480, 1000, 480 - chrome},
		{480, 300, 300 - chrome},
		{480, 50, 2 * detailsPersonHeight}, // never under two rows
		{100, 0, 2 * detailsPersonHeight},
	} {
		if got := detailsListCap(c.maxH, c.room); got != c.want {
			t.Errorf("detailsListCap(%d, %d) = %d, want %d", c.maxH, c.room, got, c.want)
		}
	}
}

func TestPureEdges(t *testing.T) {
	// The cap falls inside a multi-byte rune: cut back to its start.
	s := strings.Repeat("x", detailsTextMax-1) + "é" + "tail"
	got := detailsText(model.Message{Text: s})
	if !strings.HasSuffix(got, "…") || !utf8Valid(got) || len(got) != detailsTextMax-1+len("…") {
		t.Fatalf("cut inside a rune: %d %q", len(got), got[len(got)-8:])
	}
	if userOf("garbage") != "garbage" || userOf("1:2") != "1" || userOf("1:2@lid") != "1@lid" {
		t.Fatal("userOf")
	}
	// Aliases from reactions also stop at the bound.
	var rs []model.Reaction
	for i := 0; i < maxSelfAliases+3; i++ {
		rs = append(rs, mine(string(rune('a'+i))+"@lid", "👍"))
	}
	if got := selfAliases([]model.Message{{Reactions: rset(rs...)}}); len(got) != maxSelfAliases {
		t.Fatalf("reaction aliases not bounded: %d", len(got))
	}
	if !containsID([]string{"a", "b"}, "b") || containsID(nil, "a") {
		t.Fatal("containsID")
	}
}

func utf8Valid(s string) bool { return strings.ToValidUTF8(s, "") == s }

func TestIsSelfReactorAliasesLazy(t *testing.T) {
	calls := 0
	aliases := func() []string { calls++; return []string{rtLID} }
	if !isSelfReactor(rtSelf, rtSelf, aliases, nil) || calls != 0 {
		t.Fatalf("own JID scanned the window (%d calls)", calls)
	}
	if !isSelfReactor(rtLID, rtSelf, aliases, rset(mine(rtLID, "👍"))) || calls != 0 {
		t.Fatalf("own set entry scanned the window (%d calls)", calls)
	}
	if !isSelfReactor(rtLID, rtSelf, aliases, nil) || calls != 1 {
		t.Fatalf("alias not consulted once (%d calls)", calls)
	}
	if isSelfReactor(rtAlice, rtSelf, aliases, nil) || calls != 2 {
		t.Fatalf("other sender (%d calls)", calls)
	}
}

func TestOtherSurface(t *testing.T) {
	for _, c := range []struct {
		ev, own uintptr
		want    bool
	}{{0, 0, false}, {1, 0, false}, {0, 1, false}, {1, 1, false}, {1, 2, true}} {
		if got := otherSurface(c.ev, c.own); got != c.want {
			t.Errorf("otherSurface(%d, %d) = %v", c.ev, c.own, got)
		}
	}
	if eventFromPopover(nil, nil) {
		t.Fatal("nil controller")
	}
}

func TestPillAccessibleLabelFormat(t *testing.T) {
	// One msgid per plural form holding both parts (translators reorder).
	gs := pillGroups(rset(rr(rtAlice, "👍"), rr(rtBob, "👍")))
	if got := pillAccessibleLabel(gs); got != "2 reactions: 👍 2" {
		t.Fatalf("got %q", got)
	}
}
