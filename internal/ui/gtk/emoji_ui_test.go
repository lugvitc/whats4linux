package gtkui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/emoji"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
)

func TestTrayColumns(t *testing.T) {
	for _, c := range []struct{ w, want int }{
		{-5, 6}, {0, 6}, {239, 6}, {240, 6}, {279, 6}, {280, 7}, {388, 9},
		{400, 10}, {479, 11}, {480, 12}, {528, 12}, {10000, 12},
	} {
		if got := trayColumns(c.w); got != c.want {
			t.Errorf("trayColumns(%d) = %d, want %d", c.w, got, c.want)
		}
	}
}

func TestReactionPickerChoice(t *testing.T) {
	for _, c := range []struct{ mine, picked, want string }{
		{"", "👍", "👍"},
		{"👍", "👍", ""},
		{"❤", "❤️", ""}, // stored unqualified, picked qualified
		{"❤️", "❤", ""}, // and the other way round
		{"👍🏽", "👍", ""}, // any tone of our reaction removes it (as highlighted)
		{"👍", "👍🏽", ""},
		{"👍🏽", "😂", "😂"},
		{"😂", "👍", "👍"},
		{"", "", ""},
	} {
		if got := reactionPickerChoice(c.mine, c.picked); got != c.want {
			t.Errorf("reactionPickerChoice(%q, %q) = %q, want %q", c.mine, c.picked, got, c.want)
		}
	}
}

func TestSameBase(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"👍", "👍🏽", true}, {"❤", "❤️", true}, {"👍", "😂", false},
		{"", "👍", false}, {"👍", "", false}, {"x", "x", true}, {"x", "y", false},
		{strings.Repeat("👍", 20), strings.Repeat("👍", 20), true}, // ≥ 64 bytes: no lookup
	} {
		if got := sameBase(c.a, c.b); got != c.want {
			t.Errorf("sameBase(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestReactionSetsEqual(t *testing.T) {
	a := &model.ReactionSet{Items: []model.Reaction{{SenderID: "a", Emoji: "👍"}}}
	b := &model.ReactionSet{Items: []model.Reaction{{SenderID: "a", Emoji: "👍"}}}
	c := &model.ReactionSet{Items: []model.Reaction{{SenderID: "a", Emoji: "😂"}}}
	d := &model.ReactionSet{Items: append(slices.Clone(a.Items), model.Reaction{SenderID: "b", Emoji: "👍"})}
	for _, tc := range []struct {
		x, y *model.ReactionSet
		want bool
	}{
		{nil, nil, true}, {nil, &model.ReactionSet{}, true}, {&model.ReactionSet{}, nil, true},
		{a, b, true}, {a, c, false}, {a, d, false}, {nil, a, false}, {a, nil, false},
	} {
		if got := reactionSetsEqual(tc.x, tc.y); got != tc.want {
			t.Errorf("reactionSetsEqual(%v, %v) = %v", tc.x, tc.y, got)
		}
	}
}

func TestRollbackReactions(t *testing.T) {
	const self = "me@s.whatsapp.net"
	other := model.Reaction{SenderID: "bob@s.whatsapp.net", Emoji: "😂"}
	prev := &model.ReactionSet{Items: []model.Reaction{other, {SenderID: self, Emoji: "👍", FromMe: true}}}
	optimistic := &model.ReactionSet{Items: []model.Reaction{other, {SenderID: self, Emoji: "❤️", FromMe: true}}}

	// Unchanged since (even another pointer with equal content): prev back.
	same := &model.ReactionSet{Items: slices.Clone(optimistic.Items)}
	if got := rollbackReactions(same, optimistic, prev, self, "❤️", "👍", true); got != prev {
		t.Fatalf("unchanged set: got %v, want prev", got)
	}
	// A newer reaction from someone else: only our entry is restored.
	newer := &model.ReactionSet{Items: append(slices.Clone(optimistic.Items), model.Reaction{SenderID: "cy@s.whatsapp.net", Emoji: "🙏"})}
	got := rollbackReactions(newer, optimistic, prev, self, "❤️", "👍", true)
	want := []model.Reaction{other, {SenderID: self, Emoji: "👍", FromMe: true}, {SenderID: "cy@s.whatsapp.net", Emoji: "🙏"}}
	if !slices.Equal(got.Items, want) {
		t.Fatalf("newer event: got %v, want %v", got.Items, want)
	}
	if len(newer.Items) != 3 || newer.Items[1].Emoji != "❤️" {
		t.Fatal("input mutated")
	}
	// Our reaction changed since (from the phone): kept.
	phone := &model.ReactionSet{Items: []model.Reaction{other, {SenderID: self, Emoji: "😮", FromMe: true}}}
	if got := rollbackReactions(phone, optimistic, prev, self, "❤️", "👍", true); got != phone {
		t.Fatalf("own change kept: got %v", got)
	}
	// Failed removal with another newer reaction: our old one comes back.
	removed := &model.ReactionSet{Items: []model.Reaction{other, {SenderID: "cy@s.whatsapp.net", Emoji: "🙏"}}}
	got = rollbackReactions(removed, &model.ReactionSet{Items: []model.Reaction{other}}, prev, self, "", "👍", true)
	if view := got.Items; len(view) != 3 || view[2].Emoji != "👍" || !view[2].FromMe {
		t.Fatalf("failed removal: got %v", got.Items)
	}
	// Failed first reaction (prev nil) on an untouched set: nil back.
	opt := &model.ReactionSet{Items: []model.Reaction{{SenderID: self, Emoji: "👍", FromMe: true}}}
	if got := rollbackReactions(opt, opt, nil, self, "👍", "", true); got != nil {
		t.Fatalf("first reaction: got %v, want nil", got)
	}
	// prev not replaced by this call (an earlier call's confirmed set,
	// older than Bob's reaction): an unchanged set keeps Bob, only our
	// entry returns to prevMine.
	confirmed := &model.ReactionSet{Items: []model.Reaction{{SenderID: self, Emoji: "👍", FromMe: true}}}
	withBob := &model.ReactionSet{Items: []model.Reaction{{SenderID: self, Emoji: "😮", FromMe: true}, other}}
	got = rollbackReactions(withBob, withBob, confirmed, self, "😮", "👍", false)
	if want := []model.Reaction{{SenderID: self, Emoji: "👍", FromMe: true}, other}; !slices.Equal(got.Items, want) {
		t.Fatalf("not own prev: got %v, want %v", got.Items, want)
	}
}

func TestGridMove(t *testing.T) {
	groups := []emoji.Group{
		{Category: emoji.Recent, Emojis: emoji.ByCategory(emoji.Flags)[:3]},
		{Category: emoji.SmileysPeople, Emojis: emoji.ByCategory(emoji.SmileysPeople)[:7]},
	}
	rows := emoji.Layout(groups, 3, emoji.ToneNone)
	// rows: 0 label, 1 [3], 2 label, 3 [3], 4 [3], 5 [1]
	for _, c := range []struct {
		pos, col, dr, dc int
		wp, wc           int
		ok               bool
	}{
		{1, 0, 0, 1, 1, 1, true},
		{1, 2, 0, 1, 3, 0, true},  // wraps across the label row
		{3, 0, 0, -1, 1, 2, true}, // wraps back
		{1, 0, 0, -1, 0, 0, false},
		{5, 0, 0, 1, 0, 0, false},
		{1, 2, 1, 0, 3, 2, true},
		{4, 2, 1, 0, 5, 0, true}, // column clamped to the shorter row
		{5, 0, -1, 0, 4, 0, true},
		{3, 1, -1, 0, 1, 1, true},
		{1, 1, -1, 0, 0, 0, false},
		{5, 0, 1, 0, 0, 0, false},
		{0, 0, 1, 0, 0, 0, false},  // a label row has no cells
		{-1, 0, 1, 0, 0, 0, false}, // out of range
		{6, 0, 1, 0, 0, 0, false},
		{1, 0, 0, 0, 0, 0, false}, // no step
	} {
		p, col, ok := gridMove(rows, c.pos, c.col, c.dr, c.dc)
		if ok != c.ok || ok && (p != c.wp || col != c.wc) {
			t.Errorf("gridMove(%d,%d,%d,%d) = %d,%d,%v want %d,%d,%v", c.pos, c.col, c.dr, c.dc, p, col, ok, c.wp, c.wc, c.ok)
		}
	}
	if _, _, ok := gridMove(nil, 0, 0, 1, 0); ok {
		t.Fatal("empty rows moved")
	}
}

func TestEmojiCellAt(t *testing.T) {
	for _, c := range []struct {
		x    float64
		n    int
		want int
	}{
		{0, 9, -1}, {15.9, 9, -1}, {16, 9, 0}, {55.9, 9, 0}, {56, 9, 1},
		{16 + 8*40, 9, 8}, {16 + 9*40, 9, -1}, {16 + 2*40, 2, -1}, {20, 0, -1},
	} {
		if got := emojiCellAt(c.x, c.n); got != c.want {
			t.Errorf("emojiCellAt(%v, %d) = %d, want %d", c.x, c.n, got, c.want)
		}
	}
}

func TestGlyphText(t *testing.T) {
	if glyphText(nil) != "" || glyphText([]string{"😀", "👍🏽"}) != "\t😀\t👍🏽" {
		t.Fatal("glyphText")
	}
}

func TestRowAtOffset(t *testing.T) {
	rows := []emoji.LayoutRow{{Kind: emoji.RowLabel}, {Kind: emoji.RowEmojis}, {Kind: emoji.RowEmojis}, {Kind: emoji.RowLabel}, {Kind: emoji.RowEmojis}}
	// heights 28, 40, 40, 28, 40 (+pad each)
	for _, c := range []struct {
		pad  int
		y    float64
		want int
	}{
		{0, 0, 0}, {0, 27.9, 0}, {0, 28, 1}, {0, 107.9, 2}, {0, 108, 3}, {0, 136, 4}, {0, 1e6, 4},
		{4, 31.9, 0}, {4, 32, 1}, {4, 120, 3},
	} {
		if got := rowAtOffset(rows, c.pad, c.y); got != c.want {
			t.Errorf("rowAtOffset(pad %d, %v) = %d, want %d", c.pad, c.y, got, c.want)
		}
	}
	if rowAtOffset(nil, 0, 0) != -1 {
		t.Fatal("no rows")
	}
	if rowHeight(rowBlank) != 0 {
		t.Fatal("blank rows have no height")
	}
}

// TestRowAtOffsetPrefixEquivalence ensures the cached prefix binary search
// returns the same row as the linear scan for every offset and pad.
func TestRowAtOffsetPrefixEquivalence(t *testing.T) {
	rows := []emoji.LayoutRow{
		{Kind: emoji.RowLabel}, {Kind: emoji.RowEmojis}, {Kind: emoji.RowEmojis},
		{Kind: emoji.RowLabel}, {Kind: emoji.RowEmojis}, {Kind: emoji.RowEmojis},
		{Kind: emoji.RowLabel}, {Kind: emoji.RowEmojis},
	}
	base := make([]int, len(rows)+1)
	for i, r := range rows {
		base[i+1] = base[i] + rowHeight(r.Kind)
	}
	for _, pad := range []int{0, 2, 4, 12} {
		for y := -1.0; y <= 400; y += 0.5 {
			want := rowAtOffset(rows, pad, y)
			got := rowAtOffsetPrefix(base, pad, y)
			if got != want {
				t.Fatalf("pad=%d y=%.1f prefix=%d linear=%d", pad, y, got, want)
			}
		}
	}
	if rowAtOffsetPrefix(nil, 0, 0) != -1 {
		t.Fatal("empty prefix must return -1")
	}
}

func TestGridKeyStep(t *testing.T) {
	for _, c := range []struct {
		key    uint
		dr, dc int
		ok     bool
	}{
		{0xff52, -1, 0, true}, {0xff54, 1, 0, true}, {0xff51, 0, -1, true}, {0xff53, 0, 1, true},
		{0xff97, -1, 0, true}, {0xff99, 1, 0, true}, {0xff96, 0, -1, true}, {0xff98, 0, 1, true},
		{'a', 0, 0, false},
	} {
		dr, dc, ok := gridKeyStep(c.key)
		if dr != c.dr || dc != c.dc || ok != c.ok {
			t.Errorf("gridKeyStep(%#x) = %d,%d,%v", c.key, dr, dc, ok)
		}
	}
}

func TestEmojiCategoryMsgids(t *testing.T) {
	var labels []string
	for _, c := range emoji.Categories() {
		labels = append(labels, c.Label)
		if categoryLabel(c.ID) != c.Label {
			t.Errorf("categoryLabel(%d) = %q", c.ID, categoryLabel(c.ID))
		}
		if ops, err := parseSVGPath(categoryIcon(c.ID).d); err != nil || len(ops) == 0 {
			t.Errorf("icon of %q: %v", c.Label, err)
		}
	}
	if !slices.Equal(labels, emojiCategoryMsgids) {
		t.Fatalf("emojiCategoryMsgids = %q, want %q", emojiCategoryMsgids, labels)
	}
	if categoryLabel(emoji.Category(99)) != "" {
		t.Fatal("unknown category has a label")
	}
	if ops, err := parseSVGPath(iconEmojiMore.d); err != nil || len(ops) == 0 {
		t.Fatal("more icon")
	}
}

func TestToneHelpers(t *testing.T) {
	seen := map[string]bool{}
	for _, tone := range emoji.Tones() {
		l := toneLabel(tone)
		if l == "" || seen[l] {
			t.Fatalf("toneLabel(%d) = %q", tone, l)
		}
		seen[l] = true
	}
	if got := toneRGB("#ff8000"); got != [3]float64{1, 128.0 / 255, 0} {
		t.Fatalf("toneRGB = %v", got)
	}
	grey := [3]float64{0.6, 0.6, 0.6}
	for _, bad := range []string{"", "ff8000", "#ff80", "#gg8000", "#ff80zz", "#ff8000ff"} {
		if got := toneRGB(bad); got != grey {
			t.Errorf("toneRGB(%q) = %v", bad, got)
		}
	}
}

func TestBetterReactTarget(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	reacted := &model.ReactionSet{Items: []model.Reaction{{SenderID: "a", Emoji: "👍"}}}
	old := model.Message{ID: "a", At: t0, Reactions: reacted}
	newer := model.Message{ID: "b", At: t0.Add(time.Minute)}
	newest := model.Message{ID: "c", At: t0.Add(2 * time.Minute), Reactions: reacted}
	if !betterReactTarget(old, newer) || betterReactTarget(newer, old) {
		t.Fatal("reactions should win")
	}
	if !betterReactTarget(newest, old) || betterReactTarget(old, newest) {
		t.Fatal("newer should win")
	}
	if !betterReactTarget(model.Message{ID: "d", At: t0.Add(time.Hour)}, newer) {
		t.Fatal("newer without reactions")
	}
}

func TestEmojiStatePath(t *testing.T) {
	if emojiStatePath(nil) != "" || emojiStatePath(&Host{}) != "" {
		t.Fatal("no UI: memory only")
	}
	h := &Host{u: &ui{}}
	if got := emojiStatePath(h); got != filepath.Join(misc.ConfigDir, emojiStateFile) {
		t.Fatalf("path = %q", got)
	}
	h.u.opts.Screenshot = "x.png"
	if emojiStatePath(h) != "" {
		t.Fatal("screenshot runs must not touch the user's file")
	}
	h.u.opts.Screenshot = ""
	prev := misc.ConfigDir
	misc.ConfigDir = ""
	defer func() { misc.ConfigDir = prev }()
	if emojiStatePath(h) != "" {
		t.Fatal("no config dir")
	}
}

// stateHarness drives an emojiStateHolder with a queued main thread and a
// manual timer.
type stateHarness struct {
	posted chan func()
	timers []func()
	delays []time.Duration
	mu     sync.Mutex
	loads  int
	saves  []emoji.State
	saved  chan struct{}
}

func newStateHarness(t *testing.T, path string) (*emojiStateHolder, *stateHarness) {
	t.Helper()
	sh := &stateHarness{posted: make(chan func(), 16), saved: make(chan struct{}, 16)}
	s := newEmojiStateHolder(path, func(f func()) { sh.posted <- f }, func(d time.Duration, f func()) {
		sh.delays = append(sh.delays, d)
		sh.timers = append(sh.timers, f)
	})
	load := s.load
	s.load = func(p string) (emoji.State, error) {
		sh.mu.Lock()
		sh.loads++
		sh.mu.Unlock()
		return load(p)
	}
	save := s.save
	s.save = func(p string, st emoji.State) error {
		err := save(p, st)
		sh.mu.Lock()
		sh.saves = append(sh.saves, st)
		sh.mu.Unlock()
		sh.saved <- struct{}{}
		return err
	}
	return s, sh
}

func (sh *stateHarness) runPosted(t *testing.T) {
	t.Helper()
	select {
	case f := <-sh.posted:
		f()
	case <-time.After(5 * time.Second):
		t.Fatal("no posted callback")
	}
}

func (sh *stateHarness) fire(t *testing.T) {
	t.Helper()
	if len(sh.timers) == 0 {
		t.Fatal("no save scheduled")
	}
	f := sh.timers[0]
	sh.timers = sh.timers[1:]
	f()
	select {
	case <-sh.saved:
	case <-time.After(5 * time.Second):
		t.Fatal("save did not run")
	}
}

func TestEmojiStateLoadOnce(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg", emojiStateFile)
	if err := emoji.SaveState(path, emoji.State{Recents: []string{"😂"}, Tone: emoji.ToneDark}); err != nil {
		t.Fatal(err)
	}
	s, sh := newStateHarness(t, path)
	changes := 0
	s.onChange(func() { changes++ })
	s.onChange(nil) // ignored
	s.onChange(func() { panic("listener") })
	s.start()
	s.start() // once
	if s.Loaded() {
		t.Fatal("loaded before the posted result")
	}
	// A pick and a tone change before the load finishes are replayed.
	s.Use("👍🏽")
	s.SetTone(emoji.ToneMedium)
	if got := s.State(); !slices.Equal(got.Recents, []string{"👍"}) || got.Tone != emoji.ToneMedium {
		t.Fatalf("early state = %+v", got)
	}
	if len(sh.timers) != 0 {
		t.Fatal("saved before the load")
	}
	sh.runPosted(t)
	if !s.Loaded() || sh.loads != 1 {
		t.Fatalf("loaded=%v loads=%d", s.Loaded(), sh.loads)
	}
	if got := s.State(); !slices.Equal(got.Recents, []string{"👍", "😂"}) || got.Tone != emoji.ToneMedium {
		t.Fatalf("replayed state = %+v", got)
	}
	if changes != 3 {
		t.Fatalf("changes = %d, want 3", changes)
	}
	v := s.Version()
	// Coalesced: several picks, one timer, one write of the newest state.
	s.Use("❤️")
	s.Use("🙏")
	s.SetTone(emoji.ToneMedium) // unchanged: no-op
	s.SetTone(emoji.Tone(9))    // invalid: ignored
	s.Use("not an emoji")       // unknown: no change
	if len(sh.timers) != 1 || sh.delays[0] != emojiSaveDelay {
		t.Fatalf("timers = %d delays = %v", len(sh.timers), sh.delays)
	}
	if s.Version() != v+2 {
		t.Fatalf("version %d → %d", v, s.Version())
	}
	sh.fire(t)
	sh.mu.Lock()
	nSaves, last := len(sh.saves), sh.saves[len(sh.saves)-1]
	sh.mu.Unlock()
	if nSaves != 1 || !slices.Equal(last.Recents, []string{"🙏", "❤️", "👍", "😂"}) {
		t.Fatalf("saves = %d last = %+v", nSaves, last)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v %v", fi, err)
	}
	if got, _ := emoji.LoadState(path); got.Tone != emoji.ToneMedium || len(got.Recents) != 4 {
		t.Fatalf("file = %+v", got)
	}
	// The next change arms a new timer.
	s.Use("😮")
	if len(sh.timers) != 1 {
		t.Fatal("no new save after the first one")
	}
	sh.fire(t)
	// A second loadedState is ignored.
	s.loadedState(emoji.State{})
	if len(s.State().Recents) != 5 {
		t.Fatal("late load overwrote the state")
	}
}

func TestEmojiStateCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), emojiStateFile)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, sh := newStateHarness(t, path)
	s.start()
	sh.runPosted(t)
	if st := s.State(); len(st.Recents) != 0 || st.Tone != emoji.ToneNone {
		t.Fatalf("corrupt file state = %+v", st)
	}
	if len(sh.timers) != 0 {
		t.Fatal("nothing to save after a clean load")
	}
}

func TestEmojiStateLoadError(t *testing.T) {
	s, sh := newStateHarness(t, "/x")
	s.load = func(string) (emoji.State, error) { return emoji.State{Tone: emoji.ToneDark}, errors.New("eacces") }
	s.start()
	sh.runPosted(t)
	if s.State().Tone != emoji.ToneNone || !s.Loaded() {
		t.Fatalf("error state = %+v", s.State())
	}
	// A failing save is logged, not fatal.
	s.save = func(string, emoji.State) error {
		defer func() { sh.saved <- struct{}{} }()
		return errors.New("disk full")
	}
	s.Use("👍")
	sh.fire(t)
}

func TestEmojiStateMemoryOnly(t *testing.T) {
	s, sh := newStateHarness(t, "")
	s.start()
	if !s.Loaded() {
		t.Fatal("memory-only holder must be loaded at once")
	}
	s.Use("👍")
	s.SetTone(emoji.ToneLight)
	if len(sh.timers) != 0 || len(sh.posted) != 0 {
		t.Fatal("memory-only holder scheduled I/O")
	}
	if !stateEqual(s.State(), emoji.State{Recents: []string{"👍"}, Tone: emoji.ToneLight}) {
		t.Fatalf("state = %+v", s.State())
	}
}

func TestStateEqual(t *testing.T) {
	a := emoji.State{Recents: []string{"a", "b"}, Tone: 1}
	for _, c := range []struct {
		b    emoji.State
		want bool
	}{
		{emoji.State{Recents: []string{"a", "b"}, Tone: 1}, true},
		{emoji.State{Recents: []string{"a", "b"}, Tone: 2}, false},
		{emoji.State{Recents: []string{"a"}, Tone: 1}, false},
		{emoji.State{Recents: []string{"a", "c"}, Tone: 1}, false},
	} {
		if stateEqual(a, c.b) != c.want {
			t.Errorf("stateEqual(%v, %v) != %v", a, c.b, c.want)
		}
	}
}

func TestEmojiStateHostExt(t *testing.T) {
	isolateExtensions(t)
	posted := 0
	h := &Host{c: &Context{Post: func(f func()) { posted++; f() }}}
	s := emojiState(h)
	if s != emojiState(h) || !s.Loaded() || s.path != "" {
		t.Fatal("one memory-only holder per Host")
	}
	h.resetExt()
	if emojiState(h) == s {
		t.Fatal("logout keeps the holder")
	}
	// Without a Context.Post the holder still works.
	if emojiState(&Host{}) == nil {
		t.Fatal("nil post")
	}
}

// reactBackend is a model.Backend + model.MessageActions whose React the
// test controls.
type reactBackend struct {
	model.Backend
	mu    sync.Mutex
	calls []string
	err   error
	block chan struct{}
}

func (b *reactBackend) React(_ context.Context, chatID, msgID, emoji string) error {
	if b.block != nil {
		<-b.block
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, chatID+"/"+msgID+"/"+emoji)
	return b.err
}
func (b *reactBackend) SendTextWith(context.Context, string, string, model.SendOptions) (model.Message, error) {
	return model.Message{}, nil
}
func (b *reactBackend) PinMessage(context.Context, string, string, bool) error { return nil }
func (b *reactBackend) ListPinned(context.Context, string) ([]model.PinnedMessage, error) {
	return nil, nil
}
func (b *reactBackend) DeleteForMe(context.Context, string, []string) error { return nil }
func (b *reactBackend) Revoke(context.Context, string, string) error        { return nil }
func (b *reactBackend) MessageInfoOf(context.Context, string, string) (model.MessageInfo, error) {
	return model.MessageInfo{}, nil
}

func (b *reactBackend) callList() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.calls)
}

func TestSendReactionWithoutTimeline(t *testing.T) {
	isolateExtensions(t)
	posted := make(chan func(), 8)
	var toasts []string
	b := &reactBackend{err: errors.New("offline")}
	h := &Host{c: &Context{Backend: b, Post: func(f func()) { posted <- f }, Toast: func(s string) { toasts = append(toasts, s) }}}
	// Nothing to do: no chat, no message, no emoji, removing nothing.
	sendReaction(h, "", "m", "👍")
	sendReaction(h, "c", "", "👍")
	sendReaction(h, "c", "m", "")
	// No MessageActions: nothing.
	sendReaction(&Host{c: &Context{}}, "c", "m", "👍")
	if len(b.callList()) != 0 {
		t.Fatal("sent without a target")
	}
	sendReaction(h, "c", "m", "👍")
	select {
	case f := <-posted:
		f()
	case <-time.After(5 * time.Second):
		t.Fatal("no failure callback")
	}
	if got := b.callList(); !slices.Equal(got, []string{"c/m/👍"}) {
		t.Fatalf("calls = %v", got)
	}
	if len(toasts) != 1 || toasts[0] != reactFailedToast {
		t.Fatalf("toasts = %v", toasts)
	}
	// Success: calls stay in order; completions post without a toast.
	b.mu.Lock()
	b.err = nil
	b.mu.Unlock()
	sendReaction(h, "c", "m", "❤️")
	sendReaction(h, "c", "m", "😂")
	for i := 0; i < 2; i++ {
		select {
		case f := <-posted:
			f()
		case <-time.After(5 * time.Second):
			t.Fatal("no completion")
		}
	}
	if got := b.callList(); !slices.Equal(got, []string{"c/m/👍", "c/m/❤️", "c/m/😂"}) {
		t.Fatalf("calls = %v", got)
	}
	if len(toasts) != 1 {
		t.Fatalf("success toasted: %v", toasts)
	}
	rs := reactStateOf(h)
	// Nothing in flight: both maps are pruned (they do not grow per message).
	if len(rs.gens) != 0 || len(rs.inflight) != 0 {
		t.Fatalf("gens = %v inflight = %d", rs.gens, len(rs.inflight))
	}
	// A completion after a logout (state dropped) is ignored.
	reactDone(&Host{c: h.c}, "c", "m", 1, nil, "", "👍", errors.New("x"))
	if len(toasts) != 1 {
		t.Fatal("completion after logout toasted")
	}
}

func TestSendReactionCancelledContext(t *testing.T) {
	isolateExtensions(t)
	ctx, cancel := context.WithCancel(context.Background())
	posted := make(chan func(), 8)
	b := &reactBackend{err: context.Canceled}
	h := &Host{c: &Context{Ctx: ctx, Backend: b, Post: func(f func()) { posted <- f }}}
	cancel()
	sendReaction(h, "c", "m", "👍")
	deadline := time.Now().Add(5 * time.Second)
	for len(b.callList()) < 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	if len(posted) != 0 {
		t.Fatal("shutdown cancellation must not toast")
	}
}

func TestCanReactIn(t *testing.T) {
	m := model.Message{ID: "m", ChatID: "c@s.whatsapp.net", Kind: model.KindText, Text: "hi", Status: model.StatusSent, At: time.Now()}
	chat := model.Chat{ID: "c@s.whatsapp.net"}
	if canReactIn(&Host{c: &Context{}}, chat, m) {
		t.Fatal("no MessageActions: no reactions")
	}
	h := &Host{c: &Context{Backend: &reactBackend{}}}
	if !canReactIn(h, chat, m) {
		t.Fatal("plain text message should be reactable")
	}
	m.Deleted = true
	if canReactIn(h, chat, m) {
		t.Fatal("deleted message is not reactable")
	}
}

func TestEmojiA11yName(t *testing.T) {
	for _, c := range []struct{ seq, want string }{
		{"😀", "grinning face"},
		{"👍🏽", "thumbs up"}, // a tone variant reads as its base name
		{"x", "x"},          // unknown: the sequence itself
		{"", ""},
	} {
		if got := emojiA11yName(c.seq); got != c.want {
			t.Errorf("emojiA11yName(%q) = %q, want %q", c.seq, got, c.want)
		}
	}
}

// savedState reads the state file back.
func savedState(t *testing.T, path string) emoji.State {
	t.Helper()
	st, err := emoji.LoadState(path)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestEmojiStateFlushAndStop(t *testing.T) {
	path := filepath.Join(t.TempDir(), emojiStateFile)
	s, sh := newStateHarness(t, path)
	s.flush() // not loaded yet: nothing to write
	s.start()
	sh.runPosted(t)
	s.flush() // just loaded, unchanged: no write
	if len(sh.saves) != 0 {
		t.Fatalf("clean flush wrote %v", sh.saves)
	}
	// Shutdown before the delayed save runs: flush writes at once.
	s.Use("😂")
	if len(sh.timers) != 1 {
		t.Fatal("no delayed save armed")
	}
	s.flush()
	<-sh.saved
	if got := savedState(t, path); !slices.Equal(got.Recents, []string{"😂"}) {
		t.Fatalf("flushed %v", got.Recents)
	}
	s.flush()
	if len(sh.saves) != 1 {
		t.Fatalf("second flush wrote again: %d saves", len(sh.saves))
	}
	// Logout: stop flushes the newest state, then the holder never writes
	// again (its armed timer does nothing, new edits arm none).
	s.SetTone(emoji.ToneDark)
	s.stop()
	<-sh.saved
	if got := savedState(t, path); got.Tone != emoji.ToneDark {
		t.Fatalf("stop did not flush the tone: %v", got.Tone)
	}
	pending := sh.timers
	sh.timers = nil
	for _, f := range pending {
		f()
	}
	s.Use("🙏")
	s.flush()
	if len(sh.timers) != 0 || len(sh.saves) != 2 {
		t.Fatalf("stopped holder wrote: timers %d, saves %v", len(sh.timers), sh.saves)
	}
	if got := savedState(t, path); slices.Contains(got.Recents, "🙏") {
		t.Fatal("edit after stop reached the file")
	}
	// Memory-only holders never write.
	m, msh := newStateHarness(t, "")
	m.start()
	m.Use("😂")
	m.flush()
	m.stop()
	if len(msh.saves) != 0 {
		t.Fatal("memory-only holder wrote")
	}
}

func TestLatestRunNowBarrier(t *testing.T) {
	var l latest
	var mu sync.Mutex
	var order []string
	add := func(s string) {
		mu.Lock()
		order = append(order, s)
		mu.Unlock()
	}
	started, release := make(chan struct{}), make(chan struct{})
	l.run(func() {
		close(started)
		<-release
		add("running")
	})
	<-started
	l.run(func() { add("queued older") }) // superseded by runNow
	done := make(chan struct{})
	go func() {
		l.runNow(func() { add("now") })
		close(done)
	}()
	time.Sleep(20 * time.Millisecond) // let runNow block on the running save
	select {
	case <-done:
		t.Fatal("runNow did not wait for the running save")
	default:
	}
	close(release)
	<-done
	l.runNow(func() {}) // the queued goroutine has had the lock or skipped
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(order, []string{"running", "now"}) {
		t.Fatalf("order %v", order)
	}
}

func TestEmojiStateHooks(t *testing.T) {
	isolateExtensions(t)
	registerEmojiStateHooks()
	path := filepath.Join(t.TempDir(), emojiStateFile)
	h := &Host{}
	runStartup(extensions, h) // no window: nothing connected, no panic
	flushEmojiState(h)        // no holder: nothing
	s, sh := newStateHarness(t, path)
	s.start()
	sh.runPosted(t)
	h.ext = map[string]any{emojiStateKey: s}
	s.Use("😂")
	flushEmojiState(h)
	<-sh.saved
	s.Use("😮")
	dispatchEvent(extensions, h, model.Event{Type: model.EventLoggedOut})
	<-sh.saved
	if !s.stopped {
		t.Fatal("logout did not stop the holder")
	}
	if got := savedState(t, path); !slices.Equal(got.Recents, []string{"😮", "😂"}) {
		t.Fatalf("logout flush %v", got.Recents)
	}
}

func TestQuickReactVisibleOnFocus(t *testing.T) {
	data, err := cssFS.ReadFile("css/message-features-emoji.css")
	if err != nil {
		t.Fatal(err)
	}
	// The hover side slot (opacity 0) also shows under keyboard focus.
	rule := regexp.MustCompile(`\.message-row:focus-within \.bubble-slot-side \{\s*opacity: 1;\s*\}`)
	if !rule.Match(data) {
		t.Fatal("no focus-within rule for the quick-react slot")
	}
}
