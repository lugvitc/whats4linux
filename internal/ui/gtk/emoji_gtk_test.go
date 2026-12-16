// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/emoji"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// trayWindow shows a fresh tray in its own window (no popover: tests
// cannot pop popovers up on every compositor).
func trayWindow(t *testing.T, h *Host, width int, onPick func(string)) (*emojiTray, *gtk.Window) {
	t.Helper()
	tray := newEmojiTray(h, onPick)
	tray.prepare(width)
	win := gtk.NewWindow()
	win.SetDefaultSize(width, emojiTrayHeight)
	win.SetChild(tray.Root())
	win.Present()
	t.Cleanup(func() {
		win.Destroy()
		for i := 0; i < 10; i++ {
			glib.MainContextDefault().Iteration(false)
		}
	})
	if !iterate(func() bool { return len(tray.grid.bound) > 0 }) {
		t.Fatal("grid never bound a row")
	}
	return tray, win
}

func trayHost() *Host { return testRowContext().host() }

// emojisOf flattens the emoji rows of rows.
func emojisOf(rows []emoji.LayoutRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Emojis...)
	}
	return out
}

func TestEmojiTrayOpenCost(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	h := trayHost()
	emoji.All() // the dataset parse is shared, once per process

	// Main-thread CPU (the test thread is locked to the GTK thread), not
	// wall time: parallel builds on the machine must not fail the test.
	threadCPU := func() time.Duration {
		var ru syscall.Rusage
		if err := syscall.Getrusage(1 /* RUSAGE_THREAD */, &ru); err != nil {
			t.Fatal(err)
		}
		return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
	}
	// The tray opens inside the running window (a popover of it): the
	// window and the renderer exist before the measurement.
	win := gtk.NewWindow()
	win.SetDefaultSize(420, emojiTrayHeight)
	// The chat already shows emojis when the tray opens: the colour emoji
	// font is loaded (a one-time, per-process cost).
	placeholder := gtk.NewLabel("Hi 👍 😂 ❤️")
	win.SetChild(placeholder)
	win.Present()
	defer win.Destroy()
	if !iterate(func() bool { return placeholder.Mapped() }) {
		t.Fatal("window not mapped")
	}
	settle := time.Now().Add(300 * time.Millisecond)
	iterate(func() bool { return time.Now().After(settle) })
	start, cpu0 := time.Now(), threadCPU()
	tray := newEmojiTray(h, nil)
	tray.prepare(420)
	build, buildCPU := time.Since(start), threadCPU()-cpu0
	win.SetChild(tray.Root())
	if !iterate(func() bool { return len(tray.grid.bound) > 0 }) {
		t.Fatal("no rows bound")
	}
	shown, shownCPU := time.Since(start), threadCPU()-cpu0
	t.Logf("tray build+layout %v (CPU %v), first rows bound %v (CPU %v), rows created %d of %d layout rows",
		build, buildCPU, shown, shownCPU, tray.grid.created, len(tray.grid.rows))
	// Target: < 50 ms (measured 25–50 ms here, the upper end with
	// GSK_RENDERER=cairo, which paints on the main thread). The assertion
	// leaves room for a loaded machine; a regression to a widget per emoji
	// costs several hundred ms.
	if shownCPU > 120*time.Millisecond {
		t.Errorf("first open took %v of main-thread CPU", shownCPU)
	}
	n := len(emoji.All())
	if n < 1800 || len(emojisOf(tray.grid.rows)) != n {
		t.Fatalf("layout holds %d of %d emojis", len(emojisOf(tray.grid.rows)), n)
	}
	// Virtualised: one drawn widget per row the list keeps around the
	// viewport, never a widget per emoji.
	if tray.grid.created > n/4 || tray.grid.created == 0 {
		t.Fatalf("%d row widgets created for %d emojis", tray.grid.created, n)
	}
	if tray.cols != trayColumns(420-2*emojiHPad) || len(tray.grid.rows[1].Emojis) != tray.cols {
		t.Fatalf("cols %d, first row %d", tray.cols, len(tray.grid.rows[1].Emojis))
	}
	// A re-prepare with nothing changed does not relayout.
	rows := tray.grid.rows
	tray.prepare(420)
	if &rows[0] != &tray.grid.rows[0] {
		t.Fatal("unchanged prepare relaid out")
	}
	// A wider tray relayouts with more columns (capped at 12).
	tray.prepare(560)
	if tray.cols != 12 || len(tray.grid.rows[1].Emojis) != 12 {
		t.Fatalf("560 px: cols %d", tray.cols)
	}
}

func TestEmojiSearch(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	tray, _ := trayWindow(t, trayHost(), 420, nil)
	all := len(tray.grid.rows)

	tray.search("heart")
	got := emojisOf(tray.grid.rows)
	if len(got) == 0 || !slices.Contains(got, "❤️") || tray.empty.IsVisible() || !tray.grid.scroll.IsVisible() {
		t.Fatalf("heart: %d results, empty %v", len(got), tray.empty.IsVisible())
	}
	want := emojisOf(emoji.Layout(emoji.SearchGroups("heart"), tray.cols, emoji.ToneNone))
	if !slices.Equal(got, want) {
		t.Fatal("search rows differ from emoji.SearchGroups")
	}
	tray.search("zzqqxx")
	if len(tray.grid.rows) != 0 || !tray.empty.IsVisible() || tray.grid.scroll.IsVisible() {
		t.Fatal("no-match state not shown")
	}
	// Oversized / garbage queries: no panic, no results.
	tray.search(strings.Repeat("a", 1<<20))
	tray.search("\xff\xfe")
	if len(tray.grid.rows) != 0 {
		t.Fatal("garbage query matched")
	}
	tray.search("")
	if len(tray.grid.rows) != all || tray.empty.IsVisible() {
		t.Fatalf("clear restored %d of %d rows", len(tray.grid.rows), all)
	}
	// Typing goes through the entry (search-changed is debounced).
	tray.entry.SetText("thumbs")
	if !iterate(func() bool { return tray.query == "thumbs" }) {
		t.Fatal("entry did not search")
	}
	if first := emojisOf(tray.grid.rows); len(first) == 0 || first[0] != "👍" {
		t.Fatalf("thumbs: %v", first)
	}
	// Escape: first clears the text, then asks the owner to close.
	escaped := 0
	tray.onEscape = func() { escaped++ }
	tray.entry.Emit("stop-search")
	if tray.entry.Text() != "" || tray.query != "" || escaped != 0 {
		t.Fatalf("first Escape: text %q escaped %d", tray.entry.Text(), escaped)
	}
	tray.entry.Emit("stop-search")
	if escaped != 1 {
		t.Fatal("second Escape did not close")
	}
	// Reset clears the search.
	tray.search("cat")
	tray.Reset()
	if tray.query != "" || len(tray.grid.rows) != all {
		t.Fatal("Reset kept the search")
	}
}

func TestEmojiNavFollowsScroll(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	h := trayHost()
	emojiState(h).Use("😂") // a Recent group (and its tab)
	tray, _ := trayWindow(t, h, 420, nil)
	if !tray.navTabs[emoji.Recent].IsVisible() || tray.active != emoji.Recent {
		t.Fatalf("recent tab visible %v, active %d", tray.navTabs[emoji.Recent].IsVisible(), tray.active)
	}
	isActive := func(c emoji.Category) bool { return tray.navTabs[c].HasCSSClass("active") && tray.active == c }
	// Nav click scrolls the category label to the top.
	tray.navTabs[emoji.Flags].Emit("clicked")
	if !isActive(emoji.Flags) {
		t.Fatal("clicked tab not active")
	}
	if !iterate(func() bool {
		pos := tray.grid.topRow()
		return pos >= 0 && emoji.CategoryAt(tray.grid.rows, pos) == emoji.Flags
	}) {
		t.Fatalf("Flags not at the top (top row %d)", tray.grid.topRow())
	}
	// The jump target got its glyphs before being drawn; rows far from
	// every visible row are not shaped yet.
	target := emoji.CategoryRow(tray.grid.rows, emoji.Flags) + 1
	if r := tray.grid.bound[target]; r == nil || r.glyphs.Text() == "" || r.glyphs.Text() != r.want {
		t.Fatal("jump target has no glyphs")
	}
	lazy := 0
	for _, r := range tray.grid.bound {
		if r.want != "" && r.glyphs.Text() != r.want {
			lazy++
		}
	}
	if lazy == 0 {
		t.Fatal("every bound row shaped: glyph shaping is not lazy")
	}
	t.Logf("%d bound rows not shaped yet", lazy)
	// A drawn row with unshaped neighbours shapes them in one idle
	// callback (repeat requests in the same turn share it).
	far := -1
	for pos, r := range tray.grid.bound {
		if r.want != "" && r.glyphs.Text() != r.want && pos > glyphAhead {
			far = pos
			break
		}
	}
	if far < 0 {
		t.Fatal("no unshaped row to fill")
	}
	tray.grid.glyphsNear(far)
	tray.grid.glyphsNear(far)
	if len(tray.grid.nearQueue) != 2 {
		t.Fatalf("queue %d", len(tray.grid.nearQueue))
	}
	if !iterate(func() bool { return len(tray.grid.nearQueue) == 0 }) {
		t.Fatal("idle glyph fill did not run")
	}
	if r := tray.grid.bound[far]; r.glyphs.Text() != r.want {
		t.Fatal("drawn row not shaped by the idle fill")
	}
	tray.navTabs[emoji.FoodDrink].Emit("clicked")
	if !iterate(func() bool {
		return tray.grid.topRow() == emoji.CategoryRow(tray.grid.rows, emoji.FoodDrink)
	}) {
		t.Fatalf("Food label not at the top: top %d want %d", tray.grid.topRow(), emoji.CategoryRow(tray.grid.rows, emoji.FoodDrink))
	}
	// Scrolling moves the active tab with it.
	tray.grid.scroll.VAdjustment().SetValue(0)
	if !iterate(func() bool { return isActive(emoji.Recent) }) {
		t.Fatalf("scroll to top: active %d", tray.active)
	}
	tray.grid.scroll.VAdjustment().SetValue(tray.grid.scroll.VAdjustment().Upper())
	if !iterate(func() bool { return isActive(emoji.Flags) }) {
		t.Fatalf("scroll to end: active %d", tray.active)
	}
	// Scrolling shapes the rows it brings on screen.
	top := tray.grid.topRow()
	for pos := top; pos < top+4 && pos < len(tray.grid.rows); pos++ {
		if r := tray.grid.bound[pos]; r != nil && r.glyphs.Text() != r.want {
			t.Fatalf("row %d on screen after scrolling has no glyphs", pos)
		}
	}
	// Searching then clicking a tab clears the search first.
	tray.search("heart")
	tray.navTabs[emoji.SmileysPeople].Emit("clicked")
	if tray.query != "" || !isActive(emoji.SmileysPeople) {
		t.Fatal("tab click during a search")
	}
	// A category absent from the layout does nothing.
	tray.search("")
	tray.grid.rows = tray.grid.rows[:1]
	tray.scrollToCategory(emoji.Flags)
}

func TestEmojiGridKeyboard(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	var picked []string
	tray, win := trayWindow(t, trayHost(), 420, func(s string) { picked = append(picked, s) })
	win.Present()
	if !tray.grid.focusFirst() {
		t.Fatal("no first cell")
	}
	if !iterate(func() bool { _, _, ok := tray.grid.focusedCell(); return ok }) {
		t.Fatal("first cell not focused")
	}
	pos, col, _ := tray.grid.focusedCell()
	if tray.grid.rows[pos].Kind != emoji.RowEmojis || col != 0 {
		t.Fatalf("focus at %d,%d", pos, col)
	}
	// The focused row's accessible label names the emoji under the cursor
	// (CLDR short name), and follows the cursor.
	a11y := func(p, c int) {
		t.Helper()
		seq := tray.grid.rows[p].Emojis[c]
		e, ok := emoji.Lookup(seq)
		if !ok || e.Name == "" {
			t.Fatalf("no CLDR name for %q", seq)
		}
		if r := tray.grid.bound[p]; r == nil || r.a11yLabel != e.Name {
			t.Fatalf("accessible label at %d,%d = %q, want %q", p, c, r.a11yLabel, e.Name)
		}
	}
	a11y(pos, 0)
	if first := tray.grid.rows[pos].Emojis[0]; first == "😀" && tray.grid.bound[pos].a11yLabel != "grinning face" {
		t.Fatalf("😀 named %q", tray.grid.bound[pos].a11yLabel)
	}
	tray.grid.moveFocus(0, 1)
	a11y(pos, 1)
	tray.grid.moveFocus(1, 0)
	if !iterate(func() bool { p, c, ok := tray.grid.focusedCell(); return ok && p == pos+1 && c == 1 }) {
		p, c, _ := tray.grid.focusedCell()
		t.Fatalf("after right+down focus at %d,%d", p, c)
	}
	a11y(pos+1, 1)
	// Up from the first emoji row returns to the search field (the label
	// row above has no cells).
	tray.grid.moveFocus(-1, 0)
	if p, _, _ := tray.grid.focusedCell(); p != pos {
		t.Fatalf("up: %d", p)
	}
	inEntry := func() bool {
		f := win.Focus()
		if f == nil {
			return false
		}
		fw := gtk.BaseWidget(f)
		return coreglib.InternObject(fw).Native() == coreglib.InternObject(tray.entry).Native() || fw.IsAncestor(tray.entry)
	}
	if !tray.grid.moveFocus(-1, 0) || !iterate(inEntry) {
		t.Fatal("up from the first row did not return to the search field")
	}
	if !tray.grid.focusFirst() || !iterate(func() bool { p, _, ok := tray.grid.focusedCell(); return ok && p == pos }) {
		t.Fatal("grid not refocused")
	}
	// Enter picks the emoji under the cursor; a click picks the one under
	// the pointer.
	p, c, _ := tray.grid.focusedCell()
	want := tray.grid.rows[p].Emojis
	if !tray.grid.activateCursor() || len(picked) != 1 || picked[0] != want[c] {
		t.Fatalf("picked %v", picked)
	}
	r := tray.grid.bound[p]
	r.clickAt(emojiHPad + 2*emojiCellSize + 5)
	r.clickAt(1) // the side padding: nothing
	if len(picked) != 2 || picked[1] != want[2] {
		t.Fatalf("click picked %v", picked)
	}
	r.setHover(3)
	r.setHover(3)
	if r.hover != 3 {
		t.Fatal("hover not tracked")
	}
	// The glyph label holds the row, tab-separated.
	if got := r.glyphs.Text(); got != glyphText(want) || !strings.HasPrefix(got, "\t") {
		t.Fatalf("glyphs %q", got)
	}
	r.da.QueueDraw()
	if got := emojiState(tray.h).State().Recents; len(got) == 0 {
		t.Fatal("pick not in the recents")
	}
	// Without a focused cell, arrows and Enter are not consumed.
	tray.entry.GrabFocus()
	if tray.grid.moveFocus(1, 0) || tray.grid.activateCursor() {
		t.Fatal("key consumed without a focused cell")
	}
	// Focusing a row far away binds it first.
	last := len(tray.grid.rows) - 1
	tray.grid.focusCell(last, 0)
	if !iterate(func() bool { p, _, ok := tray.grid.focusedCell(); return ok && p == last }) {
		t.Fatal("far row not focused")
	}
}

func TestSkinTone(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	path := filepath.Join(t.TempDir(), "cfg", emojiStateFile)
	prev := emojiStatePath
	emojiStatePath = func(*Host) string { return path }
	defer func() { emojiStatePath = prev }()
	c := testRowContext()
	c.Post = func(f func()) { glib.IdleAdd(f) }
	h := c.host()
	tray, _ := trayWindow(t, h, 420, nil)
	if !iterate(func() bool { return emojiState(h).Loaded() }) {
		t.Fatal("state never loaded")
	}
	tray.toneBtn.Emit("clicked")
	if !tray.toneRow.IsVisible() || tray.toneBtn.IsVisible() || !tray.tones[0].HasCSSClass("selected") {
		t.Fatal("tone row not expanded")
	}
	tray.tones[emoji.ToneMedium].Emit("clicked")
	if tray.toneRow.IsVisible() || emojiState(h).State().Tone != emoji.ToneMedium {
		t.Fatal("tone not applied")
	}
	if got := tray.toneBtn.Label(); got != "👋🏽" {
		t.Fatalf("skin tone preview: %q", got)
	}
	got := emojisOf(tray.grid.rows)
	if !slices.Contains(got, "👍🏽") || slices.Contains(got, "👍") || !slices.Contains(got, "😂") {
		t.Fatal("tone not applied to the grid (or applied to non-toneable)")
	}
	tray.search("thumbs")
	if first := emojisOf(tray.grid.rows); first[0] != "👍🏽" {
		t.Fatalf("search ignores the tone: %v", first[:1])
	}
	// Persisted (coalesced save after 1 s), 0600.
	if !iterate(func() bool { st, _ := emoji.LoadState(path); return st.Tone == emoji.ToneMedium }) {
		t.Fatal("tone not saved")
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", fi, err)
	}
	// Another tray of the same Host follows the shared state at prepare.
	other := newEmojiTray(h, nil)
	other.prepare(420)
	if !slices.Contains(emojisOf(other.grid.rows), "👍🏽") {
		t.Fatal("second tray ignores the tone")
	}
	// Folding again.
	tray.showTones(true)
	tray.toneBtn.Emit("clicked") // hidden button: no-op, row stays
	tray.showTones(false)
	if tray.toneRow.IsVisible() {
		t.Fatal("tone row stuck")
	}
	// A logout drops the state; the tray follows the new holder.
	h.resetExt()
	tray.Reset()
	if tray.state != emojiState(h) {
		t.Fatal("tray kept the old holder")
	}
}

// memoryEmojiState keeps full-UI tests away from the user's emoji state
// file (a real UI would persist under the config dir).
func memoryEmojiState(t *testing.T) {
	t.Helper()
	prev := emojiStatePath
	emojiStatePath = func(*Host) string { return "" }
	t.Cleanup(func() { emojiStatePath = prev })
}

// stubPopups replaces popupPopover for the test and counts popups.
func stubPopups(t *testing.T) *[]*gtk.Popover {
	t.Helper()
	var popped []*gtk.Popover
	prev := popupPopover
	popupPopover = func(p *gtk.Popover) { popped = append(popped, p) }
	t.Cleanup(func() { popupPopover = prev })
	return &popped
}

func TestComposerEmojiInsert(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerEmojiComposer()
	popped := stubPopups(t)
	c := testRowContext()
	v := NewChatView(c)
	h := c.host()
	k := v.input
	pill := gtk.BaseWidget(k.root).FirstChild().(*gtk.Box)
	if got := childNames(pill); got[1] != "GtkButton" {
		t.Fatalf("emoji button did not replace the icon: %v", got)
	}
	b := composerEmojiButton(h)
	if b == nil {
		t.Fatal("no emoji accessory")
	}
	// No chat: nothing opens.
	b.btn.Emit("clicked")
	if len(*popped) != 0 {
		t.Fatal("opened without a chat")
	}
	win := gtk.NewWindow()
	win.SetDefaultSize(800, 600)
	win.SetChild(v.Root)
	win.Present()
	defer win.Destroy()
	v.Open(chatA)
	iterate(func() bool { return k.root.Width() > 0 })
	b.btn.Emit("clicked")
	if len(*popped) != 1 || b.tray == nil || b.pop == nil {
		t.Fatal("picker not opened")
	}
	if w, _ := gtk.BaseWidget(b.tray.Root()).SizeRequest(); w != min(k.root.Width(), emojiPopoverMaxWidth) {
		t.Fatalf("tray width %d, composer %d", w, k.root.Width())
	}
	// Insert at the caret.
	k.buf.SetText("ab")
	k.buf.PlaceCursor(k.buf.IterAtOffset(1))
	b.tray.pick("😂")
	if got := k.text(); got != "a😂b" {
		t.Fatalf("composer text %q", got)
	}
	if r := emojiState(h).State().Recents; len(r) == 0 || r[0] != "😂" {
		t.Fatalf("recents %v", r)
	}
	// The next open shows the new recent (state changed: relayout).
	b.btn.Emit("clicked")
	if b.tray.grid.rows[0].Category != emoji.Recent {
		t.Fatal("recents not shown after a pick")
	}
	// A held (read-only) composer gets nothing.
	k.view.SetEditable(false)
	b.picked("🙏")
	k.view.SetEditable(true)
	if strings.Contains(k.text(), "🙏") {
		t.Fatal("inserted into a held composer")
	}
	// Escape in the empty search asks to close; a chat switch closes too.
	b.tray.onEscape()
	b.SetChat(model.Chat{})
	if b.chatID != "" || b.open() {
		t.Fatal("opened after the chat closed")
	}
	// Outside a composer the popover points at the button.
	lone := newEmojiButton(h).(*emojiButton)
	lone.SetChat(chatA)
	if !lone.open() {
		t.Fatal("lone button did not open")
	}
	lone.close()
	if composerEmojiButton(nil) != nil || composerEmojiButton(&Host{}) != nil {
		t.Fatal("composerEmojiButton without a chat view")
	}
}

// reactUIBackend is the in-test extBackend with MessageActions; React
// can block (gate) and fail (err, or errFor by emoji when set).
type reactUIBackend struct {
	*extBackend
	rmu    sync.Mutex
	calls  []string
	err    error
	errFor func(emoji string) error
	gate   chan struct{}
}

func (b *reactUIBackend) React(_ context.Context, chatID, msgID, emoji string) error {
	b.rmu.Lock()
	gate := b.gate
	b.rmu.Unlock()
	if gate != nil {
		<-gate
	}
	b.rmu.Lock()
	defer b.rmu.Unlock()
	b.calls = append(b.calls, msgID+":"+emoji)
	if b.errFor != nil {
		return b.errFor(emoji)
	}
	return b.err
}
func (b *reactUIBackend) reacts() []string {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	return slices.Clone(b.calls)
}
func (b *reactUIBackend) SendTextWith(context.Context, string, string, model.SendOptions) (model.Message, error) {
	return model.Message{}, nil
}
func (b *reactUIBackend) PinMessage(context.Context, string, string, bool) error { return nil }
func (b *reactUIBackend) ListPinned(context.Context, string) ([]model.PinnedMessage, error) {
	return nil, nil
}
func (b *reactUIBackend) DeleteForMe(context.Context, string, []string) error { return nil }
func (b *reactUIBackend) Revoke(context.Context, string, string) error        { return nil }
func (b *reactUIBackend) MessageInfoOf(context.Context, string, string) (model.MessageInfo, error) {
	return model.MessageInfo{}, nil
}

const (
	reactChat = "bob@s.whatsapp.net"
	reactMsg  = "bo0002"
	reactKeyB = "m_bo0002"
)

// quickPartOf is the bound quick-react part of the row showing key.
func quickPartOf(u *ui, key string) (*quickReactPart, bool) {
	w := u.chatView.bound[key]
	if w == nil || w.parts == nil || w.parts.slots[SlotSide] == nil {
		return nil, false
	}
	p, ok := w.parts.slots[SlotSide].parts[quickReactPartID].(*quickReactPart)
	return p, ok && w.parts.slots[SlotSide].bound[quickReactPartID]
}

func myReactionOf(u *ui) string {
	m, _ := u.c.Host().Message(reactChat, reactMsg)
	return view.MyReaction(m.Reactions)
}

func TestQuickReact(t *testing.T) {
	isolateExtensions(t)
	memoryEmojiState(t)
	registerReactions()
	var replied int
	registerMessageAction(MessageAction{ID: "reply", Label: "Reply", Order: 10, DoubleClick: true,
		Activate: func(MessageActionCtx) { replied++ }})
	popped := stubPopups(t)
	b := &reactUIBackend{extBackend: newExtBackend()}
	var p *quickReactPart
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(reactChat),
		uiStep{"part bound", func(u *ui) bool {
			var ok bool
			p, ok = quickPartOf(u, reactKeyB)
			if !ok {
				return false
			}
			if _, ok := gtk.BaseWidget(p.btn.Child()).Cast().(*gtk.DrawingArea); !ok {
				failf("quick react must use a theme-colored icon")
			}
			side := gtk.BaseWidget(p.Root()).Parent()
			if side == nil || !gtk.BaseWidget(side).HasCSSClass("bubble-slot-side") {
				failf("quick react not in the hover side slot")
			}
			return true
		}},
		uiStep{"double click on quick react is not a reply", func(u *ui) bool {
			w := u.chatView.bound[reactKeyB]
			qb, ok := gtk.BaseWidget(p.btn).ComputeBounds(w.row)
			if !ok || qb.Width() == 0 {
				return false // not laid out yet
			}
			cx, cy := float64(qb.X()+qb.Width()/2), float64(qb.Y()+qb.Height()/2)
			if w.menu.doubleClick(cx, cy) || replied != 0 {
				failf("double click on the quick-react button ran Reply")
			}
			// Beside the bubble, on the side away from the button, it
			// still replies.
			bb, _ := w.bubble.ComputeBounds(w.row)
			x := float64(bb.X() + bb.Width() + 2)
			if qb.X() >= bb.X() {
				x = float64(bb.X() - 2)
			}
			if !w.menu.doubleClick(x, float64(bb.Y()+2)) || replied != 1 {
				failf("double click beside the bubble: replied %d", replied)
			}
			return true
		}},
		uiStep{"open and pick", func(u *ui) bool {
			p.btn.Emit("clicked")
			rp := reactionPickerOf(u.c.Host())
			if len(*popped) != 1 || rp.msgID != reactMsg || rp.anchor == nil {
				failf("picker not opened for the message")
				return true
			}
			var labels []string
			for _, q := range rp.quick {
				labels = append(labels, q.Child().(*gtk.Label).Text())
			}
			if !slices.Equal(labels, emoji.QuickReactions) {
				failf("quick bar %v", labels)
			}
			rp.quick[0].Emit("clicked")
			if myReactionOf(u) != "👍" {
				failf("no optimistic reaction")
			}
			return true
		}},
		uiStep{"sent", func(u *ui) bool { return len(b.reacts()) == 1 }},
		uiStep{"same emoji removes", func(u *ui) bool {
			if got := b.reacts(); got[0] != reactMsg+":👍" {
				failf("sent %v", got)
			}
			p.btn.Emit("clicked")
			rp := reactionPickerOf(u.c.Host())
			if !rp.quick[0].HasCSSClass("selected") || rp.quick[1].HasCSSClass("selected") {
				failf("own reaction not highlighted")
			}
			rp.quick[0].Emit("clicked")
			if myReactionOf(u) != "" {
				failf("reaction not removed")
			}
			return true
		}},
		uiStep{"removal sent", func(u *ui) bool { return len(b.reacts()) == 2 }},
		uiStep{"full picker", func(u *ui) bool {
			if got := b.reacts(); got[1] != reactMsg+":" {
				failf("removal sent %v", got)
			}
			m, _ := u.c.Host().Message(reactChat, reactMsg)
			chat, _ := u.c.Host().OpenChat()
			openReactionPicker(u.c.Host(), p.btn, chat, m)
			rp := reactionPickerOf(u.c.Host())
			rp.more.Emit("clicked")
			if rp.tray == nil || !gtk.BaseWidget(rp.tray.Root()).Visible() || rp.more.Visible() {
				failf("tray not expanded")
				return true
			}
			rp.tray.pick("🎉")
			if myReactionOf(u) != "🎉" {
				failf("tray pick not applied")
			}
			// Unbinding the anchoring row closes the picker; reopening
			// starts folded.
			openReactionPicker(u.c.Host(), p.btn, chat, m)
			p.Unbind()
			if p.ok || rp.isOpen() {
				failf("unbind kept the binding")
			}
			closeReactionPicker(u.c.Host())
			return true
		}},
		uiStep{"tray pick sent", func(u *ui) bool { return len(b.reacts()) == 3 }},
		uiStep{"message action", func(u *ui) bool {
			w := u.chatView.bound[reactKeyB]
			a, _ := w.actionCtx()
			a.Anchor = w.bubble
			var react *MessageAction
			for _, act := range visibleMessageActions(extensions.msgActions, a) {
				if act.ID == reactActionID {
					act := act
					react = &act
				}
			}
			if react == nil || react.Order != 30 || react.Label != "React" {
				failf("react action missing")
				return true
			}
			n := len(*popped)
			react.Activate(a)
			if len(*popped) != n+1 || reactionPickerOf(u.c.Host()).anchor == nil {
				failf("action did not open the picker")
			}
			// Without an anchor nothing opens.
			openReactionPicker(u.c.Host(), nil, a.Chat, a.Msg)
			if len(*popped) != n+1 {
				failf("opened without an anchor")
			}
			// A logout takes the popover off the bubble.
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventLoggedOut})
			if reactionPickerOf(u.c.Host()).pop != nil {
				failf("picker still parented after logout")
			}
			closeReactionPicker(u.c.Host())
			return true
		}},
	)...)
}

func TestReactRollback(t *testing.T) {
	isolateExtensions(t)
	memoryEmojiState(t)
	registerReactions()
	stubPopups(t)
	b := &reactUIBackend{extBackend: newExtBackend(), err: context.DeadlineExceeded, gate: make(chan struct{})}
	const bobJID = "bob@s.whatsapp.net"
	var before *model.ReactionSet
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(reactChat),
		uiStep{"react, then a newer event", func(u *ui) bool {
			h := u.c.Host()
			m, ok := h.Message(reactChat, reactMsg)
			if !ok {
				return false
			}
			before = m.Reactions
			sendReaction(h, reactChat, reactMsg, "❤️")
			if myReactionOf(u) != "❤️" {
				failf("no optimistic set")
			}
			// Bob reacts meanwhile (newer event, applied like T9 does).
			h.UpdateMessage(reactChat, reactMsg, func(m model.Message) model.Message {
				m.Reactions = view.ApplyReaction(m.Reactions, bobJID, "😂", false)
				return m
			})
			close(b.gate)
			return true
		}},
		uiStep{"rolled back", func(u *ui) bool { return u.toastLabel.Text() == reactFailedToast }},
		uiStep{"check", func(u *ui) bool {
			m, _ := u.c.Host().Message(reactChat, reactMsg)
			if view.MyReaction(m.Reactions) != "" {
				failf("own reaction not rolled back: %v", m.Reactions)
			}
			if g := view.GroupReactions(m.Reactions); len(g) != 1 || g[0].Emoji != "😂" {
				failf("newer event overwritten: %v", m.Reactions)
			}
			// Untouched since: the previous set comes back as it was.
			b.rmu.Lock()
			b.gate = nil
			b.rmu.Unlock()
			u.toastLabel.SetText("")
			h := u.c.Host()
			cur, _ := h.Message(reactChat, reactMsg)
			before = cur.Reactions
			sendReaction(h, reactChat, reactMsg, "🙏")
			return true
		}},
		uiStep{"second rollback", func(u *ui) bool { return u.toastLabel.Text() == reactFailedToast }},
		uiStep{"restored", func(u *ui) bool {
			m, _ := u.c.Host().Message(reactChat, reactMsg)
			if m.Reactions != before {
				failf("previous set not restored: %v", m.Reactions)
			}
			// A newer local reaction supersedes a failing older one.
			b.rmu.Lock()
			b.gate = make(chan struct{})
			b.rmu.Unlock()
			u.toastLabel.SetText("")
			h := u.c.Host()
			sendReaction(h, reactChat, reactMsg, "👍")
			sendReaction(h, reactChat, reactMsg, "😮")
			close(b.gate)
			return true
		}},
		uiStep{"both failed", func(u *ui) bool { return len(b.reacts()) == 4 && u.toastLabel.Text() == reactFailedToast }},
		uiStep{"newest rolled back to the last confirmed state", func(u *ui) bool {
			// Both failed, so nothing was confirmed since "restored" (no
			// reaction of ours): the newest failure (😮) rolls back to
			// that; the superseded 👍 does nothing.
			m, _ := u.c.Host().Message(reactChat, reactMsg)
			if got := view.MyReaction(m.Reactions); got != "" {
				failf("own reaction %q, want none", got)
			}
			if rs := reactStateOf(u.c.Host()); len(rs.gens) != 0 || len(rs.inflight) != 0 {
				failf("sender state not pruned: gens %v inflight %v", rs.gens, rs.inflight)
			}
			// Overlapping reactions with a newer one from Bob between
			// them: 👍 (succeeds), Bob 😂, 😮 (fails). The rollback
			// restores 👍 and keeps Bob's 😂 (the confirmed 👍 set predates
			// it).
			b.rmu.Lock()
			b.gate = make(chan struct{})
			b.errFor = func(e string) error {
				if e == "😮" {
					return context.DeadlineExceeded
				}
				return nil
			}
			b.rmu.Unlock()
			u.toastLabel.SetText("")
			h := u.c.Host()
			h.UpdateMessage(reactChat, reactMsg, func(m model.Message) model.Message {
				m.Reactions = nil
				return m
			})
			sendReaction(h, reactChat, reactMsg, "👍")
			h.UpdateMessage(reactChat, reactMsg, func(m model.Message) model.Message {
				m.Reactions = view.ApplyReaction(m.Reactions, bobJID, "😂", false)
				return m
			})
			sendReaction(h, reactChat, reactMsg, "😮")
			close(b.gate)
			return true
		}},
		uiStep{"overlap failed", func(u *ui) bool { return len(b.reacts()) == 6 && u.toastLabel.Text() == reactFailedToast }},
		uiStep{"bob kept", func(u *ui) bool {
			m, _ := u.c.Host().Message(reactChat, reactMsg)
			if got := view.MyReaction(m.Reactions); got != "👍" {
				failf("own reaction %q, want the confirmed 👍", got)
			}
			g := view.GroupReactions(m.Reactions)
			if !slices.ContainsFunc(g, func(r view.ReactionGroup) bool { return r.Emoji == "😂" }) {
				failf("Bob's reaction erased by the rollback: %v", m.Reactions)
			}
			return true
		}},
	)...)
}

func TestNoMessageActionsNoPicker(t *testing.T) {
	isolateExtensions(t)
	memoryEmojiState(t)
	registerReactions()
	popped := stubPopups(t)
	b := newExtBackend()
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(reactChat),
		uiStep{"no picker", func(u *ui) bool {
			w := u.chatView.bound[reactKeyB]
			if w == nil {
				return false
			}
			if _, ok := quickPartOf(u, reactKeyB); ok {
				failf("quick react bound without MessageActions")
			}
			a, _ := w.actionCtx()
			for _, act := range visibleMessageActions(extensions.msgActions, a) {
				if act.ID == reactActionID {
					failf("react action offered without MessageActions")
				}
			}
			openReactionPicker(u.c.Host(), w.bubble, a.Chat, a.Msg)
			sendReaction(u.c.Host(), reactChat, reactMsg, "👍")
			if len(*popped) != 0 || myReactionOf(u) != "" {
				failf("picker or reaction without MessageActions")
			}
			return true
		}},
	)...)
}

func TestEmojiIdleCPU(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	// Main-thread CPU while the main loop idles for d (the loop blocks,
	// waking every 100 ms only to check the clock).
	idle := func(d time.Duration) time.Duration {
		cpu := func() time.Duration {
			var ru syscall.Rusage
			if err := syscall.Getrusage(1 /* RUSAGE_THREAD */, &ru); err != nil {
				t.Fatal(err)
			}
			return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
		}
		before := cpu()
		end := time.Now().Add(d)
		ctx := glib.MainContextDefault()
		for time.Now().Before(end) {
			fired := false
			src := coreglib.TimeoutAdd(100, func() bool { fired = true; return false })
			ctx.Iteration(true)
			if !fired {
				coreglib.SourceRemove(src)
			}
		}
		return cpu() - before
	}
	const window = 2 * time.Second
	// Baseline: whatever earlier tests of this process left running.
	base := idle(window)

	tray, win := trayWindow(t, trayHost(), 420, nil)
	tray.search("heart")
	tray.Reset()
	tray.navTabs[emoji.Flags].Emit("clicked")
	tray.showTones(true)
	tray.showTones(false)
	tray.grid.pointerAt(30, 30)
	idle(500 * time.Millisecond)
	win.SetVisible(false)
	idle(300 * time.Millisecond)

	used := idle(window)
	t.Logf("main-thread CPU over %v: baseline %v, after closing the tray %v", window, base, used)
	if used-base > 120*time.Millisecond { // 0.3 s / 5 s
		t.Fatalf("idle CPU after closing the tray: %v (baseline %v) over %v", used, base, window)
	}
}
