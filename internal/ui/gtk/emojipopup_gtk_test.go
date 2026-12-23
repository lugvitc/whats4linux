// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/emoji"
	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// emojiSuggestComposer is a composer on screen, focused, whose sent texts
// land in the returned slice.
func emojiSuggestComposer(t *testing.T) (*composer, *[]string) {
	t.Helper()
	testUI(t)
	isolateExtensions(t)
	k := newComposer(testRowContext())
	sent := &[]string{}
	k.onSend = func(text string) sendOutcome { *sent = append(*sent, text); return sendCleared }
	win := showInWindow(t, k.root)
	pumpFrames(t, win, 2) // GDK waits for ever for a popup of a window not on screen yet
	win.SetFocus(k.view)
	return k, sent
}

// emojiSuggestType inserts s at the caret one character at a time, as typing
// does.
func emojiSuggestType(k *composer, s string) {
	for _, r := range s {
		k.buf.InsertAtCursor(string(r))
	}
}

func emojiSuggestWant(t *testing.T, k *composer, what string, shown bool, text string) {
	t.Helper()
	if k.emojiPop.visible() != shown || k.displayText() != text {
		t.Fatalf("%s: list %v, text %q; want %v, %q", what, k.emojiPop.visible(), k.displayText(), shown, text)
	}
}

func TestEmojiSuggestPick(t *testing.T) {
	k, sent := emojiSuggestComposer(t)

	emojiSuggestType(k, "hi :he")
	emojiSuggestWant(t, k, "typed :he", true, "hi :he")
	k.key(gdk.KEY_Down, 0)
	if k.emojiPop.selected() != 1 {
		t.Fatalf("Down selected %d", k.emojiPop.selected())
	}
	emojiSuggestType(k, "a") // a changed query starts at the top again
	if k.emojiPop.selected() != 0 || k.emojiPop.items[0].seq != "❤️" {
		t.Fatalf(":hea selected %d of %v", k.emojiPop.selected(), k.emojiPop.items)
	}
	if !k.key(gdk.KEY_Up, 0) || k.emojiPop.selected() != len(k.emojiPop.items)-1 {
		t.Fatalf("Up from the top selected %d", k.emojiPop.selected())
	}
	if !k.key(gdk.KEY_Down, 0) || k.emojiPop.selected() != 0 {
		t.Fatalf("Down from the bottom selected %d", k.emojiPop.selected())
	}
	if !k.key(gdk.KEY_Return, 0) {
		t.Fatal("Enter not taken")
	}
	emojiSuggestWant(t, k, "Enter", false, "hi ❤️")
	if r := emojiState(k.c.host()).State().Recents; len(r) != 1 || r[0] != "❤️" {
		t.Fatalf("recents %v", r)
	}

	// One undo brings the typed text back, without the list.
	k.buf.Undo()
	emojiSuggestWant(t, k, "undo", false, "hi :hea")
	k.buf.Redo()
	emojiSuggestWant(t, k, "redo", false, "hi ❤️")

	// Right after an emoji, in the picker's skin tone; Tab picks too.
	emojiState(k.c.host()).SetTone(emoji.ToneDark)
	emojiSuggestType(k, ":thumbsup")
	emojiSuggestWant(t, k, "after an emoji", true, "hi ❤️:thumbsup")
	k.key(gdk.KEY_Tab, 0)
	emojiSuggestWant(t, k, "Tab", false, "hi ❤️👍🏿")

	// A click on a row.
	emojiSuggestType(k, " :tada")
	k.emojiPop.list.RowAtIndex(0).Activate()
	emojiSuggestWant(t, k, "click", false, "hi ❤️👍🏿 🎉")

	if !k.key(gdk.KEY_Return, 0) || len(*sent) != 1 || (*sent)[0] != "hi ❤️👍🏿 🎉" {
		t.Fatalf("sent %q", *sent)
	}
}

// Text that only looks like a shortcode leaves Enter to Send.
func TestEmojiSuggestEnterSends(t *testing.T) {
	k, sent := emojiSuggestComposer(t)
	for _, text := range []string{
		":D", ":P", ":p", ":o", ":O", ":3", ":x", ":-D", ":-p", ":-3", ":DD", "ok :P", ":s",
		"note:this", "a :b c", "3:45", "at 5 :30", "::", "::joy", "std::heart", "fe80::1", "2001:db8", "https://heart",
		`{"a":true`, ":smile:", ":zzqq", "`:heart", "```\n:heart", "שלום:heart",
	} {
		*sent = nil
		emojiSuggestType(k, text)
		emojiSuggestWant(t, k, text, false, text)
		if !k.key(gdk.KEY_Return, 0) || len(*sent) != 1 || (*sent)[0] != text {
			t.Fatalf("%q: sent %q", text, *sent)
		}
	}
	emojiSuggestType(k, "שלום :hea")
	emojiSuggestWant(t, k, "right-to-left text", true, "שלום :hea")
	emojiSuggestType(k, " ")
	emojiSuggestWant(t, k, "space", false, "שלום :hea ")
	k.clear()
	emojiSuggestType(k, "`x` :hea")
	emojiSuggestWant(t, k, "after closed code", true, "`x` :hea")
	if k.key(gdk.KEY_Return, gdk.ShiftMask) {
		t.Fatal("Shift+Enter taken by the list")
	}
}

// A pick replaces the token under the caret, not more.
func TestEmojiSuggestPickInsideText(t *testing.T) {
	k, _ := emojiSuggestComposer(t)
	for _, c := range []struct {
		text  string // "|" is the caret, before the character typed
		typed string
		want  string
	}{
		{":h|art_eyes: ok", "e", "❤️ ok"},
		{":h|art_eyes:", "e", "❤️"},
		{"a :tad| b", "a", "a 🎉 b"},
		{"a :ta|a_x", "d", "a 🎉"},
		{":jo|:tada", "y", "😂:tada"},
		{":jo|: tada", "y", "😂 tada"},
		{":jo|::", "y", "😂:"},
	} {
		at := strings.IndexByte(c.text, '|')
		k.setText(c.text[:at] + c.text[at+1:])
		k.buf.PlaceCursor(k.buf.IterAtOffset(at))
		emojiSuggestType(k, c.typed)
		if !k.emojiPop.visible() {
			t.Fatalf("%q: no list", c.text)
		}
		k.key(gdk.KEY_KP_Enter, 0)
		emojiSuggestWant(t, k, c.text, false, c.want)
	}
}

// A picked mention shows a name but sends a number: offsets are those of the
// text shown.
func TestEmojiSuggestAfterMention(t *testing.T) {
	k, _ := emojiSuggestComposer(t)
	k.chat = model.Chat{ID: "1@g.us", Kind: model.ChatGroup}
	k.members.loaded = true
	k.members.members = []view.Member{{JID: "123@s.whatsapp.net", Name: "Sam Someone 😄"}, {JID: "9@s.whatsapp.net", Name: "Ann"}}
	emojiSuggestType(k, "@s")
	if !k.popup.visible() || k.emojiPop.visible() {
		t.Fatal("@ did not open the mention list alone")
	}
	k.key(gdk.KEY_Return, 0)
	emojiSuggestType(k, ":hea")
	emojiSuggestWant(t, k, "after a mention", true, "@Sam Someone 😄 :hea")
	if k.popup.visible() {
		t.Fatal("both lists shown")
	}
	k.key(gdk.KEY_Return, 0)
	if k.displayText() != "@Sam Someone 😄 ❤️" || k.text() != "@123 ❤️" {
		t.Fatalf("shown %q, outgoing %q", k.displayText(), k.text())
	}
	// Late member lists refresh the mentions while the emoji list is shown.
	emojiSuggestType(k, " :hea")
	k.updateMentions()
	if !k.emojiPop.visible() || k.popup.visible() {
		t.Fatalf("emoji %v, mentions %v", k.emojiPop.visible(), k.popup.visible())
	}
	emojiSuggestType(k, " @a")
	if k.emojiPop.visible() || !k.popup.visible() {
		t.Fatalf("emoji %v, mentions %v", k.emojiPop.visible(), k.popup.visible())
	}
	// A dismissed "@" does not stay dismissed in the next message.
	k.clear()
	emojiSuggestType(k, "@a")
	k.key(gdk.KEY_Escape, 0)
	k.key(gdk.KEY_Return, 0)
	emojiSuggestType(k, "@a")
	if !k.popup.visible() {
		t.Fatal("no mentions in the message after a dismissed one")
	}
	// Members that arrive once the focus has moved on open nothing.
	k.view.Root().Cast().(*gtk.Window).SetFocus(nil)
	k.updateMentions()
	if k.popup.visible() {
		t.Fatal("mentions shown without the focus")
	}
}

// Only typing opens the list.
func TestEmojiSuggestOnlyTyping(t *testing.T) {
	k, sent := emojiSuggestComposer(t)
	k.setText("see :smi") // a restored draft
	emojiSuggestWant(t, k, "draft", false, "see :smi")
	k.buf.PlaceCursor(k.buf.IterAtOffset(7))
	k.buf.PlaceCursor(k.buf.EndIter())
	emojiSuggestWant(t, k, "caret moves", false, "see :smi")
	if !k.key(gdk.KEY_Return, 0) || len(*sent) != 1 {
		t.Fatal("Enter did not send the draft")
	}

	clip := k.view.Clipboard()
	clip.SetText("paste :smi")
	k.buf.PasteClipboard(clip, nil, true)
	pumpUntil(t, "paste", func() bool { return k.displayText() != "" })
	pumpFor(20 * time.Millisecond)
	emojiSuggestWant(t, k, "paste", false, "paste :smi")
	emojiSuggestType(k, " :smi")
	emojiSuggestWant(t, k, "typed after it", true, "paste :smi :smi")
	k.buf.Undo()
	if k.emojiPop.visible() {
		t.Fatal("undo opened or kept the list")
	}
}

func TestEmojiSuggestCloses(t *testing.T) {
	k, sent := emojiSuggestComposer(t)
	open := func(what string) {
		t.Helper()
		k.clear()
		emojiSuggestType(k, "a :smi")
		emojiSuggestWant(t, k, what, true, "a :smi")
	}
	closed := func(what string) {
		t.Helper()
		if k.emojiPop.visible() || k.emojiPop.selected() != -1 || k.emojiPop.popover.IsVisible() {
			t.Fatalf("list still shown after %s", what)
		}
	}

	open("Escape")
	if !k.key(gdk.KEY_Escape, 0) {
		t.Fatal("Escape not taken")
	}
	closed("Escape")
	emojiSuggestType(k, "l")
	closed("typing on after Escape")
	k.buf.Delete(k.buf.IterAtOffset(4), k.buf.EndIter()) // "a :s"
	emojiSuggestType(k, "mi")
	closed("editing the token after Escape")
	emojiSuggestType(k, " :smi")
	emojiSuggestWant(t, k, "the next token", true, "a :smi :smi")
	k.key(gdk.KEY_Escape, 0)
	if !k.key(gdk.KEY_Return, 0) || len(*sent) != 1 {
		t.Fatalf("Enter after Escape sent %q", *sent)
	}

	open("a sent text with a dismissed token at the same place")
	k.send.Activate() // the Send button, not Enter
	pumpUntil(t, "sent by the button", func() bool { return len(*sent) == 2 })
	closed("sending")

	open("caret moved out")
	k.buf.PlaceCursor(k.buf.IterAtOffset(1))
	closed("moving the caret out")

	open("held")
	k.setHeld(true)
	closed("a held send")
	k.buf.PlaceCursor(k.buf.IterAtOffset(5))
	closed("a caret move in a held text")
	k.setHeld(false)

	open("locked")
	k.setLocked(true)
	closed("locking")
	k.setLocked(false)
	k.view.GrabFocus()

	open("chat switch")
	k.setChat(model.Chat{ID: "2@s.whatsapp.net", Kind: model.ChatDirect})
	closed("a chat switch")

	open("focus leaves")
	win := k.view.Root().Cast().(*gtk.Window)
	win.SetFocus(nil)
	closed("the focus left")
	win.SetFocus(k.view)

	open("unmapped")
	k.root.SetVisible(false)
	closed("hiding the composer")
	emojiSuggestType(k, " :smi") // no window to show it over: must not crash
	closed("typing into a hidden composer")
	k.root.SetVisible(true)
}

// While an input method composes, its keys stay its own.
func TestEmojiSuggestPreedit(t *testing.T) {
	k, sent := emojiSuggestComposer(t)
	emojiSuggestType(k, ":hea")
	k.preedit = true
	for _, key := range []uint{gdk.KEY_Up, gdk.KEY_Down, gdk.KEY_Tab, gdk.KEY_Return, gdk.KEY_Escape} {
		if k.key(key, 0) {
			t.Fatalf("key %#x taken from the input method", key)
		}
	}
	emojiSuggestWant(t, k, "composing", true, ":hea")
	k.preedit = false
	if !k.key(gdk.KEY_Return, 0) || k.text() != "❤️" || len(*sent) != 0 {
		t.Fatalf("after composing: %q, sent %q", k.text(), *sent)
	}
}

// A composer outside any window, and a window closed under an open list,
// neither crash nor upset GTK.
func TestEmojiSuggestWindowless(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	logs := captureGLibLog(t)
	k := newComposer(testRowContext())
	emojiSuggestType(k, ":hea")
	k.popup.show([]view.Member{{JID: "1@s.whatsapp.net"}}, k.caretRect(0))
	if k.suggesting() || k.key(gdk.KEY_Up, 0) {
		t.Fatal("a list shown without a window")
	}
	win := gtk.NewWindow()
	win.SetChild(k.root)
	win.Present()
	pumpUntil(t, "mapped", k.view.Mapped)
	pumpFrames(t, win, 2)
	k.clear()
	emojiSuggestType(k, ":hea")
	if !k.emojiPop.visible() {
		t.Fatal("no list in the window")
	}
	pumpFor(100 * time.Millisecond)
	win.Destroy()
	pumpFor(100 * time.Millisecond)
	if n := logs.since(0, ""); n != 0 {
		t.Fatalf("GTK complained: %q", logs.msgs)
	}
}

// An ordinary key does not look the emojis up twice (the text change and the
// caret move it makes are two signals).
func TestEmojiSuggestSelectionKept(t *testing.T) {
	k, _ := emojiSuggestComposer(t)
	emojiSuggestType(k, ":hea")
	k.key(gdk.KEY_Down, 0)
	k.refreshEmoji() // as a caret notification without a change
	if k.emojiPop.selected() != 1 {
		t.Fatalf("selection moved to %d", k.emojiPop.selected())
	}
}

// Every row fits, with its name, without scrolling.
func TestEmojiSuggestRows(t *testing.T) {
	k, _ := emojiSuggestComposer(t)
	emojiSuggestType(k, ":man")
	if len(k.emojiPop.items) != emojiSuggestMax {
		t.Fatalf("%d rows", len(k.emojiPop.items))
	}
	adj := k.emojiPop.scroll.VAdjustment()
	pumpUntil(t, "laid out", func() bool { return adj.PageSize() > 1 })
	if adj.Upper() > adj.PageSize() {
		t.Errorf("rows need %v px, shown %v", adj.Upper(), adj.PageSize())
	}
	for i, s := range k.emojiPop.items {
		if row := k.emojiPop.list.RowAtIndex(i); s.name == "" || labelTextUnder(&row.Widget) != s.seq || row.TooltipText() != s.name {
			t.Errorf("row %d: %q, tooltip %q, want %v", i, labelTextUnder(&row.Widget), row.TooltipText(), s)
		}
	}
}

// The whole UI with real key presses (Hyprland send_shortcut, W4L_REAL_KEYS=1,
// see TestListBoxRealKeysDoNotSelect).
func TestEmojiSuggestRealKeys(t *testing.T) {
	if os.Getenv("W4L_REAL_KEYS") != "1" || os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		t.Skip("set W4L_REAL_KEYS=1 on Hyprland to send real keys")
	}
	prev := emojiStatePath
	emojiStatePath = func(*Host) string { return "" }
	t.Cleanup(func() { emojiStatePath = prev })
	b, err := fake.New(fake.Options{Scenario: "default", Seed: 1, AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	keys := func(keys ...string) uiStep {
		return uiStep{"keys", func(u *ui) bool {
			for _, key := range keys {
				mods := ""
				if m, k, ok := strings.Cut(key, "+"); ok {
					mods, key = m, k
				}
				cmd := fmt.Sprintf("hl.dsp.send_shortcut({ mods = '%s', key = '%s', window = 'class:%s' })", mods, key, u.app.ApplicationID())
				if out, err := exec.CommandContext(t.Context(), "hyprctl", "dispatch", cmd).CombinedOutput(); err != nil {
					failf("hyprctl: %v: %s", err, out)
				}
			}
			return true
		}}
	}
	want := func(shown bool, text string) uiStep {
		return uiStep{fmt.Sprintf("list %v, text %q", shown, text), func(u *ui) bool {
			k := u.chatView.input
			return k.emojiPop.visible() == shown && k.emojiPop.popover.Mapped() == shown && k.displayText() == text
		}}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(fake.AliceChatID),
		uiStep{"window active", func(u *ui) bool { u.chatView.input.focus(); return u.window.IsActive() }},
		keys("SHIFT+semicolon", "h", "e", "a"), want(true, ":hea"),
		keys("Down", "Up", "Return"), want(false, "❤️"),
		keys("CTRL+z"), want(false, ":hea"),
		keys("space", "SHIFT+semicolon", "j", "o", "y"), want(true, ":hea :joy"),
		keys("Escape"), want(false, ":hea :joy"),
		keys("space", "SHIFT+semicolon", "t", "a", "d", "Tab"), want(false, ":hea :joy 🎉"),
		keys("Return"), want(false, ""),
	)...)
}
