// Excluded from -race builds; see sidebar_gtk_test.go for why.

//go:build !race

package gtkui

import (
	"context"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/emoji"
	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

// TestComposerMentionsGTK drives the composer against the fake backend: the
// "@" suggestions (keyboard and filtering), the inserted "@<digits>" token
// becoming a mention when sent, and typing presence. With
// W4L_MENTION_SHOT=<file.png> it also writes a screenshot of the open popup.
// Needs a display; skipped without.
func TestComposerMentionsGTK(t *testing.T) {
	if testing.Short() {
		t.Skip("GTK test skipped in -short mode")
	}
	testUI(t)

	fb, err := fake.New(fake.Options{Scenario: "default", Seed: 1, AvatarDir: t.TempDir(), StatusStep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := newMainLoopPoster()
	defer p.shutdown()
	c := &Context{Ctx: ctx, Backend: fb, Now: time.Now, Dark: func() bool { return false }, Post: p.post}

	assets, err := prepareAssets()
	if err != nil {
		t.Fatal(err)
	}
	css, err := embeddedCSS(dirURI(assets))
	if err != nil {
		t.Fatal(err)
	}
	prov := gtk.NewCSSProvider()
	if errs, _ := loadCSSChecked(prov, css); len(errs) > 0 {
		t.Fatalf("css errors: %v", errs)
	}
	win := gtk.NewWindow()
	win.AddCSSClass("main-window")
	gtk.StyleContextAddProviderForDisplay(gtk.BaseWidget(win).Display(), prov, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
	defer gtk.StyleContextRemoveProviderForDisplay(gtk.BaseWidget(win).Display(), prov) // the display outlives the test
	v := NewChatView(c)
	win.SetChild(v.Root)
	win.SetDefaultSize(900, 700)
	win.Present()
	defer win.Destroy()

	mc := glib.MainContextDefault()
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			mc.Iteration(false)
			time.Sleep(time.Millisecond)
		}
	}
	spin := func(d time.Duration) {
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			mc.Iteration(false)
			time.Sleep(time.Millisecond)
		}
	}
	k := v.input
	typeText := func(s string) {
		t.Helper()
		k.buf.InsertAtCursor(s) // as the text view does for typed text
		spin(20 * time.Millisecond)
	}
	labels := func() []string {
		var out []string
		for _, m := range k.popup.members {
			out = append(out, m.Label())
		}
		return out
	}
	presences := func() []fake.ChatPresence { return fb.Presences() }
	// lastPresence is the newest typing state sent for chat ("" = none).
	lastPresence := func(chat string) string {
		st := ""
		for _, p := range presences() {
			if p.ChatID == chat {
				st = "paused"
				if p.Typing {
					st = "composing"
				}
			}
		}
		return st
	}

	family := model.Chat{ID: fake.GroupChatID, Name: "Family \U0001F46A\U0001F3E1", Kind: model.ChatGroup}
	v.Open(family)
	waitFor("group page", v.Loaded)
	waitFor("members before first @", func() bool { return k.members.loaded })

	// "@" opens the member list: everyone but me, the unnamed member by number.
	typeText("Hi @")
	waitFor("suggestions", k.popup.visible)
	want := []string{"@all", "Dad", "Meera Aunty", "Rohit Bhaiya", "Sneha", "Dadi \U0001F64F", "+91 98000 99999"}
	if got := labels(); !equalStrings(got, want) {
		t.Fatalf("suggestions %v, want %v", got, want)
	}
	if k.popup.selected() != 0 {
		t.Fatalf("selected %d", k.popup.selected())
	}
	waitFor("composing", func() bool { return lastPresence(fake.GroupChatID) == "composing" })

	if shot := os.Getenv("W4L_MENTION_SHOT"); shot != "" {
		spin(400 * time.Millisecond) // avatars, popup placement
		if err := saveMentionShot(win, k.popup.popover, shot); err != nil {
			t.Fatalf("screenshot: %v", err)
		}
		t.Logf("wrote %s", shot)
	}

	// Keyboard: Down/Up wrap and move the selection.
	waitFor("scrollable mention results", func() bool {
		adj := k.popup.scroll.VAdjustment()
		return adj.PageSize() > 0 && adj.Upper() > adj.PageSize()
	})
	k.key(gdk.KEY_Up, 0)
	if k.popup.selected() != len(want)-1 {
		t.Fatalf("Up from the top selected %d", k.popup.selected())
	}
	if k.popup.scroll.VAdjustment().Value() == 0 {
		t.Fatal("last mention is off screen after wrapping up")
	}
	k.key(gdk.KEY_Down, 0)
	if k.popup.scroll.VAdjustment().Value() != 0 {
		t.Fatal("first mention is off screen after wrapping down")
	}
	k.key(gdk.KEY_Down, 0)
	if k.popup.selected() != 1 {
		t.Fatalf("Down selected %d", k.popup.selected())
	}

	// Filtering: word prefix, case-insensitive.
	typeText("me")
	if got := labels(); !equalStrings(got, []string{"Meera Aunty"}) {
		t.Fatalf("filtered %v", got)
	}
	// Picking shows a name while preserving the numeric outgoing token.
	if !k.key(gdk.KEY_Return, 0) {
		t.Fatal("Enter not consumed by the popup")
	}
	if got := k.displayText(); got != "Hi @Meera Aunty " || k.text() != "Hi @919800100101 " || k.cursor() != len([]rune(got)) {
		t.Fatalf("after pick %q cursor %d", got, k.cursor())
	}
	if k.popup.visible() {
		t.Fatal("popup still open after pick")
	}

	// Picking right before punctuation leaves the caret after the name
	// without reopening the list.
	k.buf.SetText("x ,")
	k.buf.PlaceCursor(k.buf.IterAtOffset(2))
	typeText("@ro")
	waitFor("suggestions for ro", k.popup.visible)
	k.key(gdk.KEY_Return, 0)
	if got := k.displayText(); got != "x @Rohit Bhaiya," || k.text() != "x @919800100102," || k.popup.visible() {
		t.Fatalf("pick before punctuation: %q visible %v", got, k.popup.visible())
	}
	spin(50 * time.Millisecond)
	if k.popup.visible() {
		t.Fatal("list reopened after the pick")
	}
	before := len(presences())
	k.buf.SetText("Hi @me") // an edit empties (paused), then refills (composing)
	waitFor("Meera before sending", k.popup.visible)
	k.key(gdk.KEY_Return, 0)
	if k.displayText() != "Hi @Meera Aunty " {
		t.Fatalf("draft: %q", k.displayText())
	}
	waitFor("paused+composing", func() bool {
		return len(presences()) >= before+2 && lastPresence(fake.GroupChatID) == "composing"
	})
	mark := len(presences())

	// Escape closes the list for this token, even while typing on.
	typeText("and @s")
	waitFor("suggestions for s", k.popup.visible)
	if got := labels(); !equalStrings(got, []string{"Sneha"}) {
		t.Fatalf("@s suggestions %v", got)
	}
	k.key(gdk.KEY_Escape, 0)
	typeText("n")
	if k.popup.visible() {
		t.Fatal("dismissed popup reopened for the same token")
	}
	// Tab picks too, on a new token; no match hides the list.
	typeText(" @zzz")
	if k.popup.visible() {
		t.Fatal("popup shown without matches")
	}
	typeText(" @99999")
	waitFor("number match", k.popup.visible)
	if got := labels(); !equalStrings(got, []string{"+91 98000 99999"}) {
		t.Fatalf("number suggestions %v", got)
	}
	k.key(gdk.KEY_Tab, 0)
	typeText("ok @al")
	waitFor("group-wide mention", k.popup.visible)
	if !k.popup.members[0].All || !k.key(gdk.KEY_Return, 0) || k.popup.visible() {
		t.Fatal("could not select @all")
	}
	text := k.text()
	if text != "Hi @919800100101 and @sn @zzz @919800099999 ok @all " {
		t.Fatalf("text %q", text)
	}

	// Enter (popup closed) sends; all three tokens arrive as mentions and typing
	// ends with "paused".
	if !k.key(gdk.KEY_Return, 0) {
		t.Fatal("Enter did not send")
	}
	waitFor("sent", func() bool {
		page, _ := fb.FetchMessages(ctx, fake.GroupChatID, 1, nil)
		return len(page) == 1 && page[0].FromMe && page[0].Text != "" && page[0].ID != ""
	})
	page, _ := fb.FetchMessages(ctx, fake.GroupChatID, 1, nil)
	var mentioned []string
	for _, e := range page[0].Entities {
		if e.Type == textfmt.Mention {
			mentioned = append(mentioned, e.Data)
		}
	}
	if !equalStrings(mentioned, []string{"919800100101@s.whatsapp.net", fake.UnnamedMemberJID, ""}) {
		t.Fatalf("mentions %v in %q", mentioned, page[0].Text)
	}
	waitFor("paused after send", func() bool { return lastPresence(fake.GroupChatID) == "paused" })
	// No further "composing" for the rest of the burst (throttled).
	n := 0
	for _, p := range presences()[mark:] {
		if p.ChatID == fake.GroupChatID && p.Typing {
			n++
		}
	}
	if n != 0 {
		t.Fatalf("%d extra composing presences in one burst: %v", n, presences()[mark:])
	}

	// Typing then switching chats pauses the old chat; direct chats get no
	// suggestions.
	typeText("@")
	waitFor("suggestions again", k.popup.visible)
	v.Open(model.Chat{ID: fake.AliceChatID, Name: "Alice Johnson", Kind: model.ChatDirect})
	if k.popup.visible() {
		t.Fatal("popup survived a chat switch")
	}
	waitFor("paused on switch", func() bool { return lastPresence(fake.GroupChatID) == "paused" })
	typeText("mail me @")
	spin(100 * time.Millisecond)
	if k.popup.visible() {
		t.Fatal("suggestions in a direct chat")
	}
	waitFor("composing in direct chat", func() bool { return lastPresence(fake.AliceChatID) == "composing" })
	// Deleting everything pauses.
	k.buf.SetText("")
	waitFor("paused on empty", func() bool { return lastPresence(fake.AliceChatID) == "paused" })
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// saveMentionShot writes the window with the popup drawn where the
// compositor placed it: the popover is its own surface, so it is rendered
// separately and composited using its popup position.
func saveMentionShot(win *gtk.Window, pop *gtk.Popover, path string) error {
	dir, err := os.MkdirTemp("", "w4l-shot")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	base, over := filepath.Join(dir, "win.png"), filepath.Join(dir, "pop.png")
	if err := saveWidgetPNG(win, win.Width(), win.Height(), base); err != nil {
		return err
	}
	if err := saveWidgetPNG(pop, pop.Width(), pop.Height(), over); err != nil {
		return err
	}
	popup := &gdk.Popup{Surface: *gdk.BaseSurface(pop.NativeSurface.Surface())}
	wx, wy := win.NativeSurface.SurfaceTransform()
	px, py := pop.NativeSurface.SurfaceTransform()
	x := popup.PositionX() + int(px) - int(wx)
	y := popup.PositionY() + int(py) - int(wy)

	a, err := readPNG(base)
	if err != nil {
		return err
	}
	b, err := readPNG(over)
	if err != nil {
		return err
	}
	out := image.NewRGBA(a.Bounds())
	draw.Draw(out, out.Bounds(), a, a.Bounds().Min, draw.Src)
	// Textures are at the surface scale; positions are logical.
	scale := float64(a.Bounds().Dx()) / float64(win.Width())
	at := image.Pt(int(float64(x)*scale), int(float64(y)*scale))
	draw.Draw(out, b.Bounds().Add(at), b, b.Bounds().Min, draw.Over)
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, out); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func readPNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

func TestEmojiSuggestions(t *testing.T) {
	testUI(t)
	k := newComposer(testRowContext())

	k.setText("hi :hea")
	k.refreshEmoji(k.text())
	if len(k.emojiPop.items) == 0 {
		t.Fatal("no suggestions for :hea")
	}
	first := k.emojiPop.items[0]
	if k.emojiPop.selected() != 0 {
		t.Fatalf("selected %d, want the first row", k.emojiPop.selected())
	}
	k.emojiPop.move(1)
	if len(k.emojiPop.items) > 1 && k.emojiPop.selected() != 1 {
		t.Fatalf("selected %d after Down", k.emojiPop.selected())
	}
	k.emojiPop.pick(0)
	if k.text() != "hi "+first.Char {
		t.Fatalf("after pick: %q", k.text())
	}
	if k.emojiPop.visible() {
		t.Fatal("popup still shown after a pick")
	}

	// A time is not a token.
	k.setText("12:30")
	k.refreshEmoji(k.text())
	if k.emojiPop.visible() {
		t.Fatal("a time opened suggestions")
	}

	// Escape dismisses the token until it is edited again.
	k.setText(":smi")
	k.refreshEmoji(k.text())
	if !k.emojiPop.visible() {
		t.Fatal("no suggestions for :smi")
	}
	k.dismissEmoji()
	k.refreshEmoji(k.text())
	if k.emojiPop.visible() {
		t.Fatal("a dismissed token reopened")
	}
	k.setText(":smil")
	k.refreshEmoji(k.text())
	if !k.emojiPop.visible() {
		t.Fatal("an edited token did not reopen")
	}

	// Picking with the caret inside the token replaces the whole token.
	k.setText(":heart_eyes: ok")
	k.buf.PlaceCursor(k.buf.IterAtOffset(5))
	k.emojiPop.hide()
	k.emojiPop.items = nil
	k.emojiPop.show([]emoji.Emoji{{Char: "X", Name: "x"}}, k.caretRect(0))
	k.insertEmoji(emoji.Emoji{Char: "X"})
	if k.text() != "X ok" {
		t.Fatalf("mid-token pick: %q", k.text())
	}
}

func TestMentionDraftIdentities(t *testing.T) {
	testUI(t)
	k := newComposer(testRowContext())
	a := view.Member{JID: "123@s.whatsapp.net", Name: "Sam 😄"}
	b := view.Member{JID: "456@lid", Name: a.Name}
	k.setText("☀ @s")
	k.insertMention(a)
	k.buf.InsertAtCursor("and @s")
	k.insertMention(b)
	if k.displayText() != "☀ @Sam 😄 and @Sam 😄 " || k.text() != "☀ @123 and @456 " {
		t.Fatalf("visible %q outgoing %q", k.displayText(), k.text())
	}
	k.buf.Insert(k.buf.StartIter(), "hi ")
	if k.text() != "hi ☀ @123 and @456 " {
		t.Fatalf("shift: %q", k.text())
	}
	k.buf.Delete(k.buf.IterAtOffset(6), k.buf.IterAtOffset(7))
	if k.text() != "hi ☀ @am 😄 and @456 " {
		t.Fatalf("edited: %q", k.text())
	}
	k.chat = model.Chat{ID: "123@g.us", Kind: model.ChatGroup}
	k.members.loaded = true
	k.members.members = []view.Member{a, b}
	k.setText("@456 and @123")
	if k.displayText() != "@Sam 😄 and @Sam 😄" || k.text() != "@456 and @123" {
		t.Fatalf("restored: %q outgoing %q", k.displayText(), k.text())
	}
	k.clear()
	if len(k.mentions) != 0 {
		t.Fatal("mentions leaked into next draft")
	}
}

// A blocked refresh must not keep the picker waiting for the network.
type slowMentionBackend struct {
	*extBackend
	release chan struct{}
}

func (b slowMentionBackend) CachedGroupMembers(context.Context, string) []model.Member {
	return []model.Member{{JID: "100@s.whatsapp.net", Name: "Ari"}, {JID: "200@s.whatsapp.net", Name: "Arun"}}
}
func (b slowMentionBackend) GroupMembers(ctx context.Context, _ string) ([]model.Member, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.release:
		return []model.Member{{JID: "200@s.whatsapp.net", Name: "Arun"}, {JID: "300@s.whatsapp.net", Name: "Arti"}}, nil
	}
}
func TestMentionPickerDuringRefresh(t *testing.T) {
	testUI(t)
	p := newMainLoopPoster()
	defer p.shutdown()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := slowMentionBackend{newExtBackend(), make(chan struct{})}
	k := newComposer(&Context{Ctx: ctx, Backend: b, Post: p.post, Now: time.Now, Dark: func() bool { return false }})
	win := gtk.NewWindow()
	win.SetChild(k.root)
	win.SetDefaultSize(450, 90)
	win.Present()
	defer win.Destroy()
	k.setChat(model.Chat{ID: "1@g.us", Kind: model.ChatGroup})
	if !iterate(func() bool { return k.members.loaded && k.members.loading }) {
		t.Fatal("no cached result on open")
	}
	k.buf.InsertAtCursor("Hey @ar")
	if !k.popup.visible() || len(k.popup.members) != 2 {
		t.Fatal("cached suggestions missing")
	}
	k.key(gdk.KEY_Down, 0)
	close(b.release)
	if !iterate(func() bool { return !k.members.loading }) {
		t.Fatal("refresh did not complete")
	}
	if k.popup.members[1].Name != "Arti" || k.popup.selected() != 0 {
		t.Fatal("fresh order/selection")
	}
	k.key(gdk.KEY_Return, 0)
	if k.displayText() != "Hey @Arun " || k.text() != "Hey @200 " {
		t.Fatalf("picked %q / %q", k.displayText(), k.text())
	}
}

func TestComposerRapidEdits(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	k := newComposer(&Context{})
	for range 4 {
		for _, s := range []string{"t", "yping ", "quickly", " 🙂"} {
			k.buf.InsertAtCursor(s)
			if k.placeholder.Visible() || !k.send.Visible() || k.mic.Visible() || k.hasAt {
				t.Fatalf("incorrect controls for %q", k.displayText())
			}
		}
		k.buf.SetText("  ")
		if k.placeholder.Visible() || k.send.Visible() || !k.mic.Visible() {
			t.Fatal("whitespace should only hide the placeholder")
		}
		k.clear()
		if !k.placeholder.Visible() || k.send.Visible() {
			t.Fatal("placeholder not restored")
		}
	}
}
